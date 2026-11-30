package provider

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	neon "github.com/kislerdm/neon-sdk-go"
)

func TestAccNeonAuthOAuthServerAndClients(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("TF_ACC must be set to 1")
	}
	orgID := os.Getenv("ORG_ID")
	if orgID == "" {
		t.Skip("ORG_ID must be set")
	}
	client, err := neon.NewClient(neon.Config{Key: os.Getenv("NEON_API_KEY"), HTTPClient: lockRetryingHTTPClient{}})
	if err != nil {
		t.Fatal(err)
	}
	projectName := newProjectName("neonAuthOAuthServer")

	base := fmt.Sprintf(`resource "neon_project" "this" {
  name      = %q
  org_id    = %q
  region_id = "aws-us-east-2"
}

resource "neon_auth" "this" {
  project_id             = neon_project.this.id
  branch_id              = neon_project.this.branch.id
  delete_data_on_destroy = true
}

resource "neon_auth_trusted_domain" "app" {
  project_id = neon_auth.this.project_id
  branch_id  = neon_auth.this.branch_id
  domain     = "https://app.example.com"
}
`, projectName, orgID)
	server := func(resources string) string {
		return fmt.Sprintf(`
resource "neon_auth_oauth_server" "this" {
  project_id   = neon_auth.this.project_id
  branch_id    = neon_auth.this.branch_id
  login_page   = "https://app.example.com/login"
  consent_page = "https://app.example.com/consent"
  resources    = %s

  depends_on = [neon_auth_trusted_domain.app]
}
`, resources)
	}
	clients := func(publicType, publicSettings, confidentialResources string) string {
		return fmt.Sprintf(`
resource "neon_auth_oauth_client" "browser" {
  project_id    = neon_auth_oauth_server.this.project_id
  branch_id     = neon_auth_oauth_server.this.branch_id
  type          = %q
  name          = "Browser app"
  resources     = ["https://api.example.com"]
%s
}

resource "neon_auth_oauth_client" "backend" {
  project_id    = neon_auth_oauth_server.this.project_id
  branch_id     = neon_auth_oauth_server.this.branch_id
  type          = "confidential"
  name          = "Backend"
  redirect_uris = ["https://app.example.com/backend/callback"]
  resources     = %s
}
`, publicType, publicSettings, confidentialResources)
	}
	initial := base + server(`["https://api.example.com"]`) +
		clients("public", `  redirect_uris = ["https://app.example.com/callback"]`, `["https://api.example.com"]`)
	updated := base + server(`["https://api.example.com", "https://reports.example.com"]`) +
		clients("public", `  redirect_uris = ["https://app.example.com/callback", "https://app.example.com/other"]
  skip_consent  = true
  disabled      = true`, `["https://api.example.com", "https://reports.example.com"]`)
	replaced := base + server(`["https://api.example.com", "https://reports.example.com"]`) +
		clients("confidential", `  redirect_uris = ["https://app.example.com/callback", "https://app.example.com/other"]
  skip_consent  = true
  disabled      = true`, `["https://api.example.com", "https://reports.example.com"]`)

	var projectID, branchID, browserClientID string
	ids := func(state *terraform.State) {
		p := state.RootModule().Resources["neon_project.this"].Primary
		projectID, branchID = p.ID, p.Attributes["branch.id"]
	}
	clientID := func(state *terraform.State, name string) string {
		return state.RootModule().Resources["neon_auth_oauth_client."+name].Primary.Attributes["client_id"]
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: newProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: initial,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("neon_auth_oauth_server.this", "resources.#", "1"),
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "type", "public"),
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "disabled", "false"),
					resource.TestCheckNoResourceAttr("neon_auth_oauth_client.browser", "client_secret"),
					resource.TestCheckResourceAttrSet("neon_auth_oauth_client.backend", "client_secret"),
					func(state *terraform.State) error {
						ids(state)
						cfg, err := client.GetNeonAuthOAuthProviderPlugin(projectID, branchID)
						if err != nil {
							return err
						}
						if !cfg.Enabled || len(cfg.Resources) != 1 || cfg.Resources[0].Identifier != "https://api.example.com" {
							return fmt.Errorf("Neon has a different OAuth server: %+v", cfg)
						}
						for _, name := range []string{"browser", "backend"} {
							if _, err := client.GetNeonAuthOAuthClient(projectID, branchID, clientID(state, name)); err != nil {
								return fmt.Errorf("client %s: %w", name, err)
							}
						}
						return nil
					},
				),
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("neon_auth_oauth_server.this", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("neon_auth_oauth_client.browser", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("neon_auth_oauth_client.backend", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "redirect_uris.#", "2"),
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "disabled", "true"),
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "skip_consent", "true"),
					resource.TestCheckResourceAttrSet("neon_auth_oauth_client.backend", "client_secret"),
					func(state *terraform.State) error {
						browser, err := client.GetNeonAuthOAuthClient(projectID, branchID, clientID(state, "browser"))
						if err != nil {
							return err
						}
						browserClientID = browser.ClientID
						if !browser.Disabled || !browser.SkipConsent || len(browser.RedirectURIs) != 2 {
							return fmt.Errorf("Neon has a different browser client: %+v", browser)
						}
						backend, err := client.GetNeonAuthOAuthClient(projectID, branchID, clientID(state, "backend"))
						if err != nil {
							return err
						}
						if !slices.Contains(backend.Resources, "https://reports.example.com") {
							return fmt.Errorf("backend client is not linked to the new resource: %+v", backend)
						}
						return nil
					},
				),
			},
			{
				Config:   updated,
				PlanOnly: true,
			},
			{
				Config:            updated,
				ResourceName:      "neon_auth_oauth_server.this",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:            updated,
				ResourceName:      "neon_auth_oauth_client.browser",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:            updated,
				ResourceName:      "neon_auth_oauth_client.backend",
				ImportState:       true,
				ImportStateVerify: true,
				// Neon returns the secret only when the client is created.
				ImportStateVerifyIgnore: []string{"client_secret"},
			},
			{
				// Neon keeps the clients while the server is off, so the next apply only enables the server again.
				PreConfig: func() {
					disabled := false
					if _, err := client.UpdateNeonAuthOAuthProviderPlugin(projectID, branchID,
						neon.NeonAuthOAuthProviderConfigUpdate{Enabled: &disabled}); err != nil {
						t.Fatal(err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("neon_auth_oauth_server.this", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction("neon_auth_oauth_client.browser", plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction("neon_auth_oauth_client.backend", plancheck.ResourceActionNoop),
					},
				},
				Check: func(state *terraform.State) error {
					cfg, err := client.GetNeonAuthOAuthProviderPlugin(projectID, branchID)
					if err != nil {
						return err
					}
					if !cfg.Enabled {
						return errors.New("the OAuth server is still disabled")
					}
					_, err = client.GetNeonAuthOAuthClient(projectID, branchID, clientID(state, "browser"))
					return err
				},
			},
			{
				PreConfig: func() {
					if err := client.DeleteNeonAuthOAuthClient(projectID, branchID, browserClientID); err != nil {
						t.Fatal(err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("neon_auth_oauth_client.browser", plancheck.ResourceActionCreate),
					},
				},
				Check: func(state *terraform.State) error {
					if clientID(state, "browser") == browserClientID {
						return errors.New("the deleted client was not recreated")
					}
					return nil
				},
			},
			{
				Config: replaced,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("neon_auth_oauth_client.browser", plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "type", "confidential"),
					resource.TestCheckResourceAttrSet("neon_auth_oauth_client.browser", "client_secret"),
					resource.TestCheckResourceAttr("neon_auth_oauth_client.browser", "disabled", "true"),
				),
			},
			{
				Config: base,
				Check: func(*terraform.State) error {
					cfg, err := client.GetNeonAuthOAuthProviderPlugin(projectID, branchID)
					if err != nil {
						return err
					}
					if cfg.Enabled {
						return errors.New("the OAuth server is still enabled after destroy")
					}
					return nil
				},
			},
		},
	})
}
