package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func newOrganizationConfig(orgID string) string {
	return fmt.Sprintf(`data "neon_organization" "this" {
  id = %q
}
`, orgID)
}

func TestOrganizationDataSource(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("TF_ACC must be set to 1")
	}
	orgID := os.Getenv("ORG_ID")
	if orgID == "" {
		t.Skip("ORG_ID must be set")
	}

	client, err := neon.NewClient(neon.Config{Key: os.Getenv("NEON_API_KEY"), HTTPClient: lockRetryingHTTPClient{}})
	require.NoError(t, err)
	org, err := client.GetOrganization(orgID)
	require.NoError(t, err)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: newProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: newOrganizationConfig(orgID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.neon_organization.this", "id", orgID),
					resource.TestCheckResourceAttr("data.neon_organization.this", "name", org.Name),
					resource.TestCheckResourceAttr("data.neon_organization.this", "handle", org.Handle),
					resource.TestCheckResourceAttr("data.neon_organization.this", "plan", org.Plan),
				),
			},
			{
				Config:      newOrganizationConfig("org-does-not-exist-00000000"),
				ExpectError: regexp.MustCompile("(Neon resource not found|Neon API key not allowed)"),
			},
		},
	})
}
