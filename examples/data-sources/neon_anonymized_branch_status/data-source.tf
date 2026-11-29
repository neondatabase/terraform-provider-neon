variable "project_id" { type = string }
variable "branch_id" { type = string }

data "neon_anonymized_branch_status" "example" {
  project_id = var.project_id
  branch_id  = var.branch_id
}
