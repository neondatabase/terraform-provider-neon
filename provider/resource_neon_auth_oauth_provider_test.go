package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestOAuthProviderDeferredFieldConflictPlan(t *testing.T) {
	const address = "neon_auth_oauth_provider.probe"
	for _, tc := range []struct {
		name           string
		attrs          string
		unknownSibling string
		conflict       bool
	}{
		{
			name: "apple key conflicts with tenant",
			attrs: `apple_key_id = "fixture-key"
  microsoft_tenant_id = "fixture-tenant"`,
			conflict: true,
		},
		{
			name: "apple team conflicts with tenant",
			attrs: `apple_team_id = "fixture-team"
  microsoft_tenant_id = "fixture-tenant"`,
			conflict: true,
		},
		{
			name: "known key and tenant still conflict with unknown team",
			attrs: `apple_key_id = "fixture-key"
  apple_team_id = terraform_data.sibling.output == "omit" ? null : "fixture-team"
  microsoft_tenant_id = "fixture-tenant"`,
			conflict: true,
		},
		{
			name: "apple fields with tenant omitted",
			attrs: `apple_key_id = "fixture-key"
  apple_team_id = "fixture-team"`,
		},
		{
			name: "apple fields with null tenant",
			attrs: `apple_key_id = "fixture-key"
  apple_team_id = "fixture-team"
  microsoft_tenant_id = null`,
		},
		{
			name:  "tenant with apple fields omitted",
			attrs: `microsoft_tenant_id = "fixture-tenant"`,
		},
		{
			name: "tenant with null apple fields",
			attrs: `microsoft_tenant_id = "fixture-tenant"
  apple_key_id = null
  apple_team_id = null`,
		},
		{
			name: "tenant with unknown apple key",
			attrs: `microsoft_tenant_id = "fixture-tenant"
  apple_key_id = terraform_data.sibling.output == "omit" ? null : "fixture-key"`,
			unknownSibling: "apple_key_id",
		},
		{
			name: "apple fields with unknown tenant",
			attrs: `apple_key_id = "fixture-key"
  apple_team_id = "fixture-team"
  microsoft_tenant_id = terraform_data.sibling.output == "omit" ? null : "fixture-tenant"`,
			unknownSibling: "microsoft_tenant_id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := neon.NewClient(neon.Config{
				Key:        "unused",
				HTTPClient: &HTTPClientMock{Err: fmt.Errorf("unexpected Neon API call during plan")},
			})
			require.NoError(t, err)
			step := resource.TestStep{
				Config:   deferredOAuthProviderConfig(tc.attrs),
				PlanOnly: true,
			}
			if tc.conflict {
				step.ExpectError = regexp.MustCompile(`(?s)Conflicting OAuth provider settings.*?\n\s*\d+:\s*microsoft_tenant_id\s*=`)
			} else {
				step.ExpectNonEmptyPlan = true
				checks := []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("provider_id")),
				}
				if tc.unknownSibling != "" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, tfjsonpath.New(tc.unknownSibling)))
				}
				step.ConfigPlanChecks.PostApplyPreRefresh = checks
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}),
				Steps:                    []resource.TestStep{step},
			})
		})
	}
}

func deferredOAuthProviderConfig(attrs string) string {
	return fmt.Sprintf(`resource "terraform_data" "selector" {
  input = "apple"
}

resource "terraform_data" "sibling" {
  input = "omit"
}

resource "neon_auth_oauth_provider" "probe" {
  project_id    = "project-example"
  branch_id     = "br-example"
  provider_id   = terraform_data.selector.output
  client_id     = "fixture-client"
  client_secret = "dummy-not-a-key"
  %s
}`, attrs)
}
