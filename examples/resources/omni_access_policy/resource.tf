resource "omni_access_policy" "this" {
  user_groups = {
    platform = {
      users = [
        { name = "alice@example.com" },
        { match = "*@platform.example.com" },
        { label_selectors = ["team=platform"] },
      ]
    }
  }

  cluster_groups = {
    production = {
      clusters = [
        { name = "prod" },
        { match = "prod-*" },
      ]
    }
  }

  rules = [
    {
      users    = ["group/platform"]
      clusters = ["group/production"]
      role     = "Reader"
      kubernetes = {
        impersonate = {
          groups = ["read-only"]
        }
      }
    },
    {
      users    = ["group/platform"]
      clusters = ["staging"]
      role     = "Operator"
    },
  ]

  tests = [
    {
      name    = "alice reads prod"
      user    = { name = "alice@example.com" }
      cluster = { name = "prod" }
      expected = {
        role = "Reader"
        kubernetes = {
          impersonate = {
            groups = ["read-only"]
          }
        }
      }
    },
    {
      name     = "alice operates staging"
      user     = { name = "alice@example.com" }
      cluster  = { name = "staging" }
      expected = { role = "Operator" }
    },
  ]
}
