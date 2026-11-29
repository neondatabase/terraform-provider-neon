variable "project_id" { type = string }
variable "parent_id" { type = string }

resource "neon_anonymized_branch" "example" {
  project_id = var.project_id
  parent_id  = var.parent_id
  name       = "masking-workspace"
}
