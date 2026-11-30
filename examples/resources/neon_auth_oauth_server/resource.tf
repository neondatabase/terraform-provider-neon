resource "neon_project" "example" {
  name      = "app"
  region_id = "aws-us-east-2"
}

resource "neon_auth" "example" {
  project_id = neon_project.example.id
  branch_id  = neon_project.example.branch.id
}

resource "neon_auth_trusted_domain" "app" {
  project_id = neon_auth.example.project_id
  branch_id  = neon_auth.example.branch_id
  domain     = "https://app.example.com"
}

resource "neon_auth_oauth_server" "example" {
  project_id   = neon_auth.example.project_id
  branch_id    = neon_auth.example.branch_id
  login_page   = "https://app.example.com/login"
  consent_page = "https://app.example.com/consent"
  resources    = ["https://api.example.com"]

  # Neon accepts the pages only on a trusted origin.
  depends_on = [neon_auth_trusted_domain.app]
}
