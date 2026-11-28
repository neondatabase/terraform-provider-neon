variable "project_id" { type = string }
variable "branch_id" { type = string }

resource "neon_branch_masking_rules" "example" {
  project_id = var.project_id
  branch_id  = var.branch_id
  rules = [{
    database_name    = "neondb"
    schema_name      = "public"
    table_name       = "users"
    column_name      = "email"
    masking_function = "anon.fake_email()"
  }]
}
