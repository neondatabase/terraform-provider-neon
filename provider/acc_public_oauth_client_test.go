//go:build acceptance

package provider

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestAccPublicOAuthClientSiblings(t *testing.T) {
	p, b, a := os.Getenv("OAUTH_TEST_PROJECT_ID"), os.Getenv("OAUTH_TEST_BRANCH_ID"), os.Getenv("OAUTH_TEST_AUDIENCE")
	if os.Getenv("TF_ACC") != "1" || p == "" || b == "" || a == "" {
		t.Skip("requires an isolated branch with the OAuth provider plugin and OAUTH_TEST_PROJECT_ID, OAUTH_TEST_BRANCH_ID, OAUTH_TEST_AUDIENCE")
	}
	sdk, err := neon.NewClient(neon.Config{Key: os.Getenv("NEON_API_KEY"), HTTPClient: lockRetryingHTTPClient{}})
	require.NoError(t, err)
	var ids []string
	config := func(redirects string) string {
		return fmt.Sprintf(`resource "neon_auth_public_oauth_client" "sibling" {
 count = 3
 project_id = %q
 branch_id = %q
 name = "tf-acc-public-${count.index}"
 resources = [%q]
 redirect_uris = [%s]
}`, p, b, a, redirects)
	}
	check := func(want []string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			seen := map[string]bool{}
			for i := range 3 {
				addr := fmt.Sprintf("neon_auth_public_oauth_client.sibling.%d", i)
				item := s.RootModule().Resources[addr]
				if item == nil || item.Primary == nil {
					return fmt.Errorf("missing state for %s", addr)
				}
				id := item.Primary.Attributes["client_id"]
				if id == "" || seen[id] {
					return fmt.Errorf("missing or duplicate client ID for %s", addr)
				}
				seen[id] = true
				if len(ids) <= i {
					ids = append(ids, id)
				} else if ids[i] != id {
					return fmt.Errorf("%s changed client ID", addr)
				}
				c, e := sdk.GetNeonAuthOAuthClient(p, b, id)
				if e != nil {
					return fmt.Errorf("read sibling %s: %w", id, e)
				}
				if c.Type != neon.NeonAuthOAuthClientTypePublic || !slices.Equal(c.RedirectURIs, want) || !slices.Equal(c.Resources, []string{a}) {
					return fmt.Errorf("unexpected registration for %s", id)
				}
			}
			return nil
		}
	}
	const one = "https://example.com/one"
	const two = "https://example.com/two"
	updated := config(fmt.Sprintf("%q", two))
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: newProviderFactories(), Steps: []resource.TestStep{{Config: config(fmt.Sprintf("%q,%q", one, two)), Check: check([]string{one, two})}, {Config: updated, Check: check([]string{two})}, {Config: updated, PlanOnly: true}}, CheckDestroy: func(_ *terraform.State) error {
		for _, id := range ids {
			_, err := sdk.GetNeonAuthOAuthClient(p, b, id)
			if !isNotFoundError(err) {
				return fmt.Errorf("expected 404 after deleting %s, got %v", id, err)
			}
		}
		return nil
	}})
}
