// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/siderolabs/omni/client/pkg/omni/resources/auth"

	"github.com/siderolabs/terraform-provider-omni/pkg/omni"
)

const accessPolicyProvider = `
provider "omni" {
  insecure_skip_tls_verify = true
}
`

const accessPolicyFullConfig = accessPolicyProvider + `
resource "omni_access_policy" "test" {
  user_groups = {
    admins = {
      users = [
        { name = "alice@example.com" },
        { match = "*@admins.example.com" },
        { label_selectors = ["team=ops"] },
      ]
    }
  }

  cluster_groups = {
    prod = {
      clusters = [
        { name = "tf-acc-prod" },
        { match = "tf-acc-staging-*" },
      ]
    }
  }

  rules = [
    {
      users    = ["group/admins"]
      clusters = ["group/prod"]
      role     = "Operator"
      kubernetes = {
        impersonate = {
          groups = ["my-app-read-only"]
        }
      }
    },
    {
      users    = ["carol@example.com"]
      clusters = ["tf-acc-dev"]
      role     = "Reader"
    },
    {
      users    = ["dave@example.com"]
      clusters = ["tf-acc-dev"]
      kubernetes = {
        impersonate = {
          groups = []
        }
      }
    },
  ]

  tests = [
    {
      name    = "alice operates prod"
      user    = { name = "alice@example.com" }
      cluster = { name = "tf-acc-prod" }
      expected = {
        role = "Operator"
        kubernetes = {
          impersonate = {
            groups = ["my-app-read-only"]
          }
        }
      }
    },
    {
      name    = "ops labeled users operate staging"
      user    = { name = "erin@example.com", labels = { team = "ops", empty = "" } }
      cluster = { name = "tf-acc-staging-1" }
      expected = {
        role = "Operator"
        kubernetes = {
          impersonate = {
            groups = ["my-app-read-only"]
          }
        }
      }
    },
    {
      name    = "dave impersonates nothing"
      user    = { name = "dave@example.com" }
      cluster = { name = "tf-acc-dev" }
      expected = {
        kubernetes = {
          impersonate = {
            groups = []
          }
        }
      }
    },
  ]
}
`

const accessPolicySimpleConfig = accessPolicyProvider + `
resource "omni_access_policy" "test" {
  rules = [
    {
      users    = ["carol@example.com"]
      clusters = ["tf-acc-dev"]
      role     = "Admin"
    },
  ]
}
`

// The access policy is an Omni-wide singleton, so these tests are not run in parallel with each
// other: a second instance would collide on the same resource ID.
func TestAccOmniAccessPolicyResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAccessPolicyDestroy,
		Steps: []resource.TestStep{
			{ // create the full policy
				Config: accessPolicyFullConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_access_policy.test", "id", auth.AccessPolicyID),
					resource.TestCheckResourceAttr("omni_access_policy.test", "user_groups.admins.users.#", "3"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "user_groups.admins.users.0.name", "alice@example.com"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "user_groups.admins.users.1.match", "*@admins.example.com"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "user_groups.admins.users.2.label_selectors.0", "team=ops"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "cluster_groups.prod.clusters.#", "2"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "cluster_groups.prod.clusters.1.match", "tf-acc-staging-*"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.#", "3"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.0.role", "Operator"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.0.kubernetes.impersonate.groups.0", "my-app-read-only"),
					resource.TestCheckNoResourceAttr("omni_access_policy.test", "rules.1.kubernetes"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.2.kubernetes.impersonate.groups.#", "0"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "tests.#", "3"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "tests.1.user.labels.empty", ""),
					resource.TestCheckResourceAttr("omni_access_policy.test", "tests.2.expected.kubernetes.impersonate.groups.#", "0"),
					testAccCheckAccessPolicy(func(policy *auth.AccessPolicy) error {
						spec := policy.TypedSpec().Value

						switch {
						case len(spec.UserGroups["admins"].GetUsers()) != 3:
							return fmt.Errorf("unexpected user group users: %v", spec.UserGroups)
						case len(spec.ClusterGroups["prod"].GetClusters()) != 2:
							return fmt.Errorf("unexpected cluster group clusters: %v", spec.ClusterGroups)
						case len(spec.Rules) != 3 || len(spec.Tests) != 3:
							return fmt.Errorf("unexpected rules or tests: %d rules, %d tests", len(spec.Rules), len(spec.Tests))
						case spec.Rules[0].GetRole() != "Operator":
							return fmt.Errorf("unexpected role %q", spec.Rules[0].GetRole())
						case spec.Rules[2].GetKubernetes().GetImpersonate() == nil:
							return fmt.Errorf("rule 2 lost its impersonation")
						case spec.Tests[1].GetUser().GetLabels()["team"] != "ops":
							return fmt.Errorf("unexpected test labels %v", spec.Tests[1].GetUser().GetLabels())
						}

						return nil
					}),
				),
			},
			{ // the singleton ID is enough to import
				ResourceName:                         "omni_access_policy.test",
				ImportState:                          true,
				ImportStateId:                        auth.AccessPolicyID,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "id",
			},
			{ // update in place to a simpler policy, clearing the removed sections
				Config: accessPolicySimpleConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("omni_access_policy.test", "user_groups.%"),
					resource.TestCheckNoResourceAttr("omni_access_policy.test", "cluster_groups.%"),
					resource.TestCheckNoResourceAttr("omni_access_policy.test", "tests.#"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.#", "1"),
					resource.TestCheckResourceAttr("omni_access_policy.test", "rules.0.role", "Admin"),
					testAccCheckAccessPolicy(func(policy *auth.AccessPolicy) error {
						spec := policy.TypedSpec().Value

						if len(spec.UserGroups) != 0 || len(spec.ClusterGroups) != 0 || len(spec.Tests) != 0 {
							return fmt.Errorf("removed sections were not cleared: %v", spec)
						}

						if len(spec.Rules) != 1 || spec.Rules[0].GetRole() != "Admin" {
							return fmt.Errorf("unexpected rules: %v", spec.Rules)
						}

						return nil
					}),
				),
			},
		},
	})
}

// TestAccOmniAccessPolicyResourceFailingTest asserts that Omni rejects a policy whose inline tests fail.
func TestAccOmniAccessPolicyResourceFailingTest(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAccessPolicyDestroy,
		Steps: []resource.TestStep{
			{
				Config: accessPolicyProvider + `
resource "omni_access_policy" "test" {
  rules = [
    {
      users    = ["carol@example.com"]
      clusters = ["tf-acc-dev"]
      role     = "Reader"
    },
  ]

  tests = [
    {
      name     = "carol is expected to be admin"
      user     = { name = "carol@example.com" }
      cluster  = { name = "tf-acc-dev" }
      expected = { role = "Admin" }
    },
  ]
}
`,
				ExpectError: regexp.MustCompile("Failed to create Omni access policy"),
			},
		},
	})
}

// TestAccOmniAccessPolicyResourceValidation asserts that invalid policies are rejected at plan time.
func TestAccOmniAccessPolicyResourceValidation(t *testing.T) {
	rule := func(extra string) string {
		return accessPolicyProvider + fmt.Sprintf(`
resource "omni_access_policy" "test" {
  %s

  rules = [
    {
      users    = ["%s"]
      clusters = ["tf-acc-dev"]
      role     = "%s"
    },
  ]
}
`, extra, "carol@example.com", "Reader")
	}

	for name, tc := range map[string]struct {
		config string
		err    string
	}{
		"name and match": {
			config: rule(`user_groups = { g = { users = [{ name = "a", match = "*" }] } }`),
			err:    "Invalid Attribute Combination",
		},
		"match and label selectors": {
			config: rule(`user_groups = { g = { users = [{ match = "*", label_selectors = ["a=b"] }] } }`),
			err:    "Invalid Attribute Combination",
		},
		"neither name nor match": {
			config: rule(`user_groups = { g = { users = [{}] } }`),
			err:    "Invalid Attribute Combination",
		},
		"cluster name and match": {
			config: rule(`cluster_groups = { g = { clusters = [{ name = "a", match = "*" }] } }`),
			err:    "Invalid Attribute Combination",
		},
		"invalid role": {
			config: accessPolicyProvider + `
resource "omni_access_policy" "test" {
  rules = [
    {
      users    = ["carol@example.com"]
      clusters = ["tf-acc-dev"]
      role     = "Auditor"
    },
  ]
}
`,
			err: "Invalid Attribute Value Match",
		},
		"undefined group": {
			config: accessPolicyProvider + `
resource "omni_access_policy" "test" {
  rules = [
    {
      users    = ["group/missing"]
      clusters = ["tf-acc-dev"]
    },
  ]
}
`,
			err: "Undefined user group",
		},
	} {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config:      tc.config,
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(tc.err),
					},
				},
			})
		})
	}
}

// testAccCheckAccessPolicy runs check against the live access policy.
func testAccCheckAccessPolicy(check func(*auth.AccessPolicy) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClient()
		if err != nil {
			return err
		}
		defer client.Close() //nolint:errcheck

		policy, err := safe.ReaderGetByID[*auth.AccessPolicy](context.Background(), client.Omni().State(), auth.AccessPolicyID)
		if err != nil {
			return fmt.Errorf("failed to read access policy: %w", err)
		}

		return check(policy)
	}
}

func testAccCheckAccessPolicyDestroy(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "omni_access_policy" {
			continue
		}

		client, err := newTestClient()
		if err != nil {
			return err
		}
		defer client.Close() //nolint:errcheck

		_, err = safe.ReaderGetByID[*auth.AccessPolicy](context.Background(), client.Omni().State(), auth.AccessPolicyID)
		if err == nil {
			return fmt.Errorf("access policy %q still exists", auth.AccessPolicyID)
		}

		if !cosistate.IsNotFoundError(err) {
			return fmt.Errorf("unexpected error checking access policy: %w", err)
		}
	}

	return nil
}
