package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestPublicOAuthClientPlan(t *testing.T) {
	t.Setenv("NEON_API_KEY", "offline-test")
	for _, tc := range []struct {
		name      string
		extra     string
		wantError *regexp.Regexp
	}{
		{name: "public client"},
		{name: "disabled is read only", extra: "disabled = true", wantError: regexp.MustCompile(`(?is)(read.only|unconfigurable).*disabled`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: newProviderFactories(),
				Steps: []resource.TestStep{{
					Config: `resource "neon_auth_public_oauth_client" "app" {
  project_id = "test-project"
  branch_id = "br-test"
  name = "Browser app"
  redirect_uris = ["https://example.com/callback"]
  resources = ["https://api.example.com"]
  ` + tc.extra + `
}`,
					PlanOnly:           true,
					ExpectNonEmptyPlan: tc.wantError == nil,
					ExpectError:        tc.wantError,
				}},
			})
		})
	}
}
