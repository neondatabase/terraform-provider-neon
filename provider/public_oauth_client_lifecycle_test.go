package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	fw "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

const publicClientPath = "/api/v2/projects/test-project/branches/br-test/auth/oauth-provider/clients"

type publicClientFixture struct {
	mu      sync.Mutex
	client  map[string]any
	deletes int
}

func (f *publicClientFixture) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.NewReplacer("/other-project/", "/test-project/", "/br-other/", "/br-test/").Replace(req.URL.Path)
	result := f.client
	status := 200
	switch {
	case req.Method == "POST" && path == publicClientPath:
		var m map[string]any
		if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
			return nil, err
		}
		if _, ok := m["disabled"]; ok || m["type"] != "public" || m["skip_consent"] != nil {
			return nil, fmt.Errorf("unexpected create: %v", m)
		}
		m["disabled"] = true
		m["client_id"] = "client-1"
		m["skip_consent"] = false
		f.client = m
		result = m
		status = 201
	case req.Method == "GET" && path == publicClientPath+"/client-1":
		if result == nil {
			status = 404
			result = map[string]any{"message": "Client not found"}
		}
	case req.Method == "PATCH" && path == publicClientPath+"/client-1":
		var p map[string]any
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		if len(p) != 1 || p["redirect_uris"] == nil {
			return nil, fmt.Errorf("unexpected patch: %v", p)
		}
		f.client["redirect_uris"] = p["redirect_uris"]
	case req.Method == "DELETE" && path == publicClientPath+"/client-1":
		f.deletes++
		f.client = nil
		status = 204
	default:
		return nil, fmt.Errorf("unexpected %s %s", req.Method, req.URL.Path)
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}
func publicClientConfig(redirects string) string {
	return fmt.Sprintf(`resource "neon_auth_public_oauth_client" "app" {
 project_id = "test-project"
 branch_id = "br-test"
 name = "Example"
 resources = ["https://api.example.com"]
 redirect_uris = [%s]
}`, redirects)
}
func TestPublicOAuthClientLifecycle(t *testing.T) {
	f := &publicClientFixture{}
	sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
	require.NoError(t, err)
	const address = "neon_auth_public_oauth_client.app"
	const redirects = `"https://example.com/one", "https://example.com/two"`
	const remaining = `"https://example.com/two"`
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{
		{Config: publicClientConfig(redirects), Check: resource.TestCheckResourceAttr(address, "disabled", "true")},
		{Config: publicClientConfig(remaining), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(address, "redirect_uris.#", "1"), resource.TestCheckResourceAttr(address, "redirect_uris.0", "https://example.com/two"), resource.TestCheckResourceAttr(address, "client_id", "client-1"))},
		{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: "test-project/br-test/client-1"},
		{Config: publicClientConfig(remaining), PlanOnly: true},
		{Config: strings.Replace(publicClientConfig(remaining), "test-project", "other-project", 1), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionReplace)}}},
		{Config: strings.NewReplacer("test-project", "other-project", "br-test", "br-other").Replace(publicClientConfig(remaining)), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionReplace)}}},
	}})
	require.Equal(t, 3, f.deletes)
}
func TestPublicOAuthClientImportErrors(t *testing.T) {
	for _, tc := range []struct {
		status  int
		message string
	}{{403, "Access denied"}, {404, "Client not found"}} {
		t.Run(tc.message, func(t *testing.T) {
			sdk := newBranchDataSourceTestClient(t, publicClientPath+"/missing", tc.status, fmt.Sprintf(`{"message":%q}`, tc.message))
			r := publicOAuthClient{sdk: sdk}
			var resp fw.ImportStateResponse
			r.ImportState(context.Background(), fw.ImportStateRequest{ID: "test-project/br-test/missing"}, &resp)
			require.Len(t, resp.Diagnostics.Errors(), 1)
			require.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tc.message)
		})
	}
}

func TestPublicOAuthClientRejectsConfidentialImport(t *testing.T) {
	sdk := newBranchDataSourceTestClient(t, publicClientPath+"/confidential", 200, `{"client_id":"confidential","type":"confidential"}`)
	r := publicOAuthClient{sdk: sdk}
	var resp fw.ImportStateResponse
	r.ImportState(context.Background(), fw.ImportStateRequest{ID: "test-project/br-test/confidential"}, &resp)
	require.Len(t, resp.Diagnostics.Errors(), 1)
	require.Equal(t, "Expected a public OAuth client", resp.Diagnostics.Errors()[0].Summary())
}
