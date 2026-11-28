variable "org_id" {
  type = string
}

data "neon_organization" "current" {
  id = var.org_id
}

output "plan" {
  value = data.neon_organization.current.plan
}
