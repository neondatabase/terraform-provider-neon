variable "project_id" { type = string }
variable "branch_id" { type = string }

resource "neon_auth_public_oauth_client" "browser" {
  project_id    = var.project_id
  branch_id     = var.branch_id
  name          = "Browser app"
  redirect_uris = ["https://app.example.com/callback"]
  resources     = ["https://api.example.com"]
}
