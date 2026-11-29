package provider

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAnonymizedBranchStatusLookup(t *testing.T) {
	const addr = "data.neon_anonymized_branch_status.probe"
	const config = `data "neon_anonymized_branch_status" "probe" {
 project_id = "p"
 branch_id = "br-child"
}`
	for _, tc := range []struct {
		name             string
		code             int
		body, diagnostic string
	}{
		{name: "unfamiliar state", code: http.StatusOK, body: `{"project_id":"p","branch_id":"br-child","state":"future-state","created_at":"2026-01-01T01:00:00+01:00","updated_at":"2026-01-01T00:01:00Z"}`},
		{name: "permission denied", code: http.StatusForbidden, body: `{"message":"Access denied"}`, diagnostic: "Access denied"},
		{name: "different project", code: http.StatusOK, body: `{"project_id":"other","branch_id":"br-child","state":"initialized","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:01:00Z"}`, diagnostic: "Invalid anonymization status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sdk := newBranchDataSourceTestClient(t, "/api/v2/projects/p/branches/br-child/anonymized_status", tc.code, tc.body)
			step := resource.TestStep{Config: config}
			if tc.diagnostic != "" {
				step.ExpectError = regexp.MustCompile(tc.diagnostic)
			} else {
				step.Check = resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "p/br-child"),
					resource.TestCheckResourceAttr(addr, "state", "future-state"),
					resource.TestCheckResourceAttr(addr, "created_at", "2026-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr(addr, "updated_at", "2026-01-01T00:01:00Z"),
				)
			}
			resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{step}})
		})
	}
}
