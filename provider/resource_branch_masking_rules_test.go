package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

const maskingPath = "/api/v2/projects/p/branches/b/masking_rules"
const maskingAddress = "neon_branch_masking_rules.test"
const maskRule = `{ database_name="neondb", schema_name="public", table_name="users", column_name="email", masking_value="hidden" }`

func maskingConfig(rules string) string {
	return `resource "neon_branch_masking_rules" "test" {
 project_id="p"
 branch_id="b"
 rules=[` + rules + `]
}`
}

type maskingFixture struct {
	mu     sync.Mutex
	rules  []neon.MaskingRule
	writes int
}

func (f *maskingFixture) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.URL.Path != maskingPath {
		return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
	}
	switch req.Method {
	case http.MethodGet:
	case http.MethodPatch:
		var body neon.MaskingRulesUpdateRequest
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		if body.MaskingRules == nil {
			return nil, fmt.Errorf("PATCH must send an array")
		}
		f.rules = body.MaskingRules
		f.writes++
	default:
		return nil, fmt.Errorf("unexpected %s", req.Method)
	}
	b, err := json.Marshal(neon.MaskingRulesResponse{MaskingRules: f.rules})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}
func TestBranchMaskingRulesLifecycle(t *testing.T) {
	f := &maskingFixture{rules: []neon.MaskingRule{}}
	sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
	require.NoError(t, err)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{
		{Config: maskingConfig(maskRule), Check: resource.TestCheckResourceAttr(maskingAddress, "rules.#", "1")},
		{ResourceName: maskingAddress, ImportState: true, ImportStateVerify: true, ImportStateId: "p/b"},
		{PreConfig: func() { f.mu.Lock(); defer f.mu.Unlock(); f.rules = []neon.MaskingRule{} }, Config: maskingConfig(maskRule), PlanOnly: true, ExpectNonEmptyPlan: true},
		{Config: maskingConfig(maskRule)},
		{Config: maskingConfig(""), Check: resource.TestCheckResourceAttr(maskingAddress, "rules.#", "0")},
		{Config: maskingConfig(maskRule)},
	}})
	require.Len(t, f.rules, 1)
	require.Equal(t, 4, f.writes)
}
func TestBranchMaskingRulesRefuseTakeover(t *testing.T) {
	f := &maskingFixture{rules: []neon.MaskingRule{{DatabaseName: "neondb", SchemaName: "public", TableName: "users", ColumnName: "email"}}}
	sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
	require.NoError(t, err)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{{Config: maskingConfig(""), ExpectError: regexp.MustCompile(`(?is)import.*p/b`)}}})
	require.Zero(t, f.writes)
}
