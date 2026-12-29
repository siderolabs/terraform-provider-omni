// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/siderolabs/terraform-provider-omni/pkg/omni"
)

// The access policy is a singleton, so this test is not run in parallel.
func TestAccOmniAccessPolicyDataSource(t *testing.T) {
	pairs := []string{
		"id",
		"user_groups.%",
		"user_groups.admins.users.#",
		"cluster_groups.%",
		"cluster_groups.prod.clusters.#",
		"rules.#",
		"rules.0.role",
		"rules.0.kubernetes.impersonate.groups.#",
		"rules.2.kubernetes.impersonate.groups.#",
		"tests.#",
		"tests.1.user.labels.%",
		"tests.2.expected.kubernetes.impersonate.groups.#",
	}

	checks := make([]resource.TestCheckFunc, 0, len(pairs))
	for _, attribute := range pairs {
		checks = append(checks, resource.TestCheckResourceAttrPair(
			"data.omni_access_policy.test", attribute,
			"omni_access_policy.test", attribute,
		))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAccessPolicyDestroy,
		Steps: []resource.TestStep{
			{
				Config: accessPolicyFullConfig + `
data "omni_access_policy" "test" {
  depends_on = [omni_access_policy.test]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(checks...),
			},
		},
	})
}
