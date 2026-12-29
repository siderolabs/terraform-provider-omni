data "omni_access_policy" "current" {}

output "access_policy_rule_count" {
  value = length(coalesce(data.omni_access_policy.current.rules, []))
}
