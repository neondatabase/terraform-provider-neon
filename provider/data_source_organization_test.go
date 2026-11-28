package provider

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const organizationLookupConfig = `data "neon_organization" "test" { id = "org-test" }`

func TestOrganizationDataSource(t *testing.T) {
	const address = "data.neon_organization.test"
	for _, tc := range []struct {
		name             string
		status           int
		body, diagnostic string
	}{
		{"future plan", http.StatusOK, `{"id":"org-test","name":"Example Org","handle":"example-org","plan":"future-plan"}`, ""},
		{"forbidden", http.StatusForbidden, `{"code":"FORBIDDEN","message":"Access denied to this organization"}`, "Access denied to this organization"},
		{"not found", http.StatusNotFound, `{"code":"NOT_FOUND","message":"Organization does not exist"}`, "Organization does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := newBranchDataSourceTestClient(t, "/api/v2/organizations/org-test", tc.status, tc.body)
			step := resource.TestStep{Config: organizationLookupConfig}
			if tc.diagnostic != "" {
				step.ExpectError = regexp.MustCompile(tc.diagnostic)
			} else {
				step.Check = resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(address, "id", "org-test"), resource.TestCheckResourceAttr(address, "name", "Example Org"), resource.TestCheckResourceAttr(address, "handle", "example-org"), resource.TestCheckResourceAttr(address, "plan", "future-plan"))
			}
			resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}), Steps: []resource.TestStep{step}})
		})
	}
}
