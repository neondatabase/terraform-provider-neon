package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

const anonConfig = `resource "neon_anonymized_branch" "test" {
 project_id="p"
 parent_id="br-parent"
 name="masked"
}
data "neon_anonymized_branch_status" "test" {
 project_id="p"
 branch_id=neon_anonymized_branch.test.branch_id
}`

type anonFixture struct {
	name           string
	posts, deletes int
	createStatus   int
}

func (f *anonFixture) Do(req *http.Request) (*http.Response, error) {
	const base = "/api/v2/projects/p"
	const branch = base + "/branches/br-child"
	code := 200
	body := ""
	switch {
	case req.Method == "POST" && req.URL.Path == base+"/branch_anonymized":
		f.posts++
		var p neon.BranchAnonymizedCreateRequest
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		if p.StartAnonymization == nil || *p.StartAnonymization || p.BranchCreate == nil || p.BranchCreate.Branch == nil || p.BranchCreate.Branch.ParentID == nil || *p.BranchCreate.Branch.ParentID != "br-parent" || len(p.MaskingRules) > 0 {
			return nil, fmt.Errorf("unexpected create request")
		}
		f.name = *p.BranchCreate.Branch.Name
		if f.createStatus != 0 {
			code = f.createStatus
			body = `{"message":"ambiguous create"}`
		}
	case req.Method == "GET" && req.URL.Path == branch+"/anonymized_status":
		body = `{"project_id":"p","branch_id":"br-child","state":"initialized","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:01Z"}`
	case req.Method == "GET" && strings.HasPrefix(req.URL.Path, base+"/branches/br-ordinary"):
		if strings.HasSuffix(req.URL.Path, "/anonymized_status") {
			code = 404
			body = `{"message":"no anonymization status"}`
		} else {
			body = `{"branch":{"project_id":"p","id":"br-ordinary","name":"ordinary","parent_id":"br-parent"}}`
		}
	case req.Method == "GET" && req.URL.Path == branch:
	case req.Method == "PATCH" && req.URL.Path == branch:
		var p neon.BranchUpdateRequest
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		f.name = *p.Branch.Name
	case req.Method == "DELETE" && req.URL.Path == branch:
		f.deletes++
	default:
		return nil, fmt.Errorf("unexpected %s %s", req.Method, req.URL.Path)
	}
	if body == "" {
		body = fmt.Sprintf(`{"branch":{"id":"br-child","project_id":"p","parent_id":"br-parent","name":%q},"operations":[]}`, f.name)
	}
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func TestAnonymizedBranchLifecycle(t *testing.T) {
	f := &anonFixture{}
	sdk, e := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
	require.NoError(t, e)
	const addr = "neon_anonymized_branch.test"
	config := strings.Replace(anonConfig, `name="masked"`, `name="renamed"`, 1)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{{Config: anonConfig, Check: resource.TestCheckResourceAttr("data.neon_anonymized_branch_status.test", "state", "initialized")}, {Config: config, Check: resource.TestCheckResourceAttr(addr, "name", "renamed")}, {ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateId: "p/br-child"}, {ResourceName: addr, ImportState: true, ImportStateId: "p/br-ordinary", ExpectError: regexp.MustCompile("no anonymization status")}, {Config: config, PlanOnly: true}}})
	require.Equal(t, 1, f.posts)
	require.Equal(t, 1, f.deletes)
}
func TestAnonymizedBranchAmbiguousCreate(t *testing.T) {
	f := &anonFixture{createStatus: 500}
	sdk, e := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
	require.NoError(t, e)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{{Config: anonConfig, ExpectError: regexp.MustCompile("Neon may have created the resource")}}})
	require.Equal(t, 1, f.posts)
}
