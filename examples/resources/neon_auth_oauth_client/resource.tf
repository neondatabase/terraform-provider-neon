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

  depends_on = [neon_auth_trusted_domain.app]
}

# A browser app has no secret.
resource "neon_auth_oauth_client" "browser" {
  project_id    = neon_auth_oauth_server.example.project_id
  branch_id     = neon_auth_oauth_server.example.branch_id
  type          = "public"
  name          = "Browser app"
  redirect_uris = ["https://app.example.com/callback"]
  resources     = ["https://api.example.com"]
}

# A backend authenticates with the secret Neon returns when the client is created.
resource "neon_auth_oauth_client" "backend" {
  project_id    = neon_auth_oauth_server.example.project_id
  branch_id     = neon_auth_oauth_server.example.branch_id
  type          = "confidential"
  name          = "Backend"
  redirect_uris = ["https://app.example.com/backend/callback"]
  resources     = ["https://api.example.com"]
}

output "backend_client_secret" {
  value     = neon_auth_oauth_client.backend.client_secret
  sensitive = true
}
