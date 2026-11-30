data "neon_organization" "this" {
  id = var.org_id
}

variable "org_id" {
  type = string
}

output "plan" {
  value = data.neon_organization.this.plan
}
