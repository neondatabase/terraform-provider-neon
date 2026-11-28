package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

type publicClientDriftFixture struct {
	mu        sync.Mutex
	client    map[string]any
	patches   []map[string]any
	deletes   int
	delete404 bool
}

func (f *publicClientDriftFixture) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status := 200
	var result any = f.client
	switch req.Method {
	case http.MethodPost:
		var m map[string]any
		if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
			return nil, err
		}
		m["client_id"] = "client-1"
		m["disabled"] = false
		if m["skip_consent"] == nil {
			m["skip_consent"] = false
		}
		f.client = m
		result = m
		status = 201
	case http.MethodGet:
		if f.client == nil {
			status, result = 404, map[string]any{"message": "Client not found"}
		}
	case http.MethodPatch:
		var p map[string]any
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		f.patches = append(f.patches, p)
		for k, v := range p {
			f.client[k] = v
		}
		result = f.client
	case http.MethodDelete:
		f.deletes++
		if f.delete404 {
			status, result = 404, map[string]any{"message": "Client not found"}
		} else {
			status, result = 204, nil
		}
		f.client = nil
	default:
		return nil, fmt.Errorf("unexpected %s", req.Method)
	}
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}

func publicClientDriftConfig(name, res, skip string) string {
	return fmt.Sprintf(`resource "neon_auth_public_oauth_client" "app" {
 project_id = "p"
 branch_id = "b"
 name = %q
 resources = [%s]
 redirect_uris = ["https://example.com/one"]
 %s
}`, name, res, skip)
}

func TestPublicOAuthClientUpdatesAndDrift(t *testing.T) {
	f := &publicClientDriftFixture{}
	sdk, err := neon.NewClient(neon.Config{Key: "t", HTTPClient: f})
	require.NoError(t, err)
	addr := "neon_auth_public_oauth_client.app"
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{
		{Config: publicClientDriftConfig("a", `"r1"`, "")},
		{Config: publicClientDriftConfig("b", `"r1","r2"`, "skip_consent = true"), Check: resource.TestCheckResourceAttr(addr, "skip_consent", "true")},
		{Config: publicClientDriftConfig("b", `"r1","r2"`, ""), PlanOnly: true},
		{Config: publicClientDriftConfig("b", "", ""), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(addr, "resources.#", "0"), resource.TestCheckResourceAttr(addr, "client_id", "client-1"), resource.TestCheckResourceAttr(addr, "skip_consent", "true"))},
		{Config: publicClientDriftConfig("b", "", ""), PlanOnly: true},

		{PreConfig: func() { f.mu.Lock(); f.client["disabled"] = true; f.mu.Unlock() }, Config: publicClientDriftConfig("b", `"r1","r2"`, "skip_consent = true"), Check: resource.TestCheckResourceAttr(addr, "disabled", "true")},

		{PreConfig: func() { f.mu.Lock(); f.client = nil; f.mu.Unlock() }, Config: publicClientDriftConfig("b", `"r1","r2"`, "skip_consent = true"), PlanOnly: true, ExpectNonEmptyPlan: true},
		{Config: publicClientDriftConfig("b", `"r1","r2"`, "skip_consent = true"), PreConfig: func() { f.mu.Lock(); defer f.mu.Unlock(); f.delete404 = true }},
	}})
	require.GreaterOrEqual(t, len(f.patches), 2)
	require.Equal(t, map[string]any{"resources": []any{}}, f.patches[1])
	require.Equal(t, 1, f.deletes)
}
