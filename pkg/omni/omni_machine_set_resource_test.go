// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/siderolabs/terraform-provider-omni/pkg/omni"
)

// TestAccOmniMachineSetResource exercises a cluster plus its control plane and worker machine sets,
// a cluster-scoped config patch, and the single-control-plane guard.
func TestAccOmniMachineSetResource(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { waitForVersionsReady(t, talosVersion, kubernetesVersion) },
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckClusterDestroy,
		Steps: []resource.TestStep{
			{ // create cluster + machine sets + config patch
				Config: testAccMachineSetConfig(name, talosVersion, kubernetesVersion),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_machine_set.cp", "role", "controlplane"),
					resource.TestCheckResourceAttr("omni_machine_set.cp", "name", "control-planes"),
					resource.TestCheckResourceAttr("omni_machine_set.cp", "id", name+"-control-planes"),
					resource.TestCheckResourceAttr("omni_machine_set.default-workers", "role", "workers"),
					resource.TestCheckResourceAttr("omni_machine_set.default-workers", "name", "workers"),
					resource.TestCheckResourceAttr("omni_machine_set.default-workers", "id", name+"-workers"),
					// The strategy names come from the generated enum, so the spelling a
					// configuration uses has to survive the round trip through Omni untouched.
					resource.TestCheckResourceAttr("omni_machine_set.default-workers", "update_strategy.type", "Rolling"),
					resource.TestCheckResourceAttr("omni_machine_set.default-workers", "update_strategy.max_parallelism", "2"),
					// A named machine set keeps the configured name and exposes the cluster-prefixed
					// Omni resource ID separately.
					resource.TestCheckResourceAttr("omni_machine_set.extra-workers", "name", "extra-workers"),
					resource.TestCheckResourceAttr("omni_machine_set.extra-workers", "id", name+"-extra-workers"),
					resource.TestCheckResourceAttr("omni_config_patch.kubelet", "id", "400-"+name+"-kubelet"),
				),
			},
			{ // the named machine set imports by its Omni resource ID without drift
				ResourceName:                         "omni_machine_set.extra-workers",
				ImportState:                          true,
				ImportStateId:                        name + "-extra-workers",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "id",
			},
			{ // a second control plane machine set is rejected
				Config:      testAccMachineSetConfigSecondControlPlane(name, talosVersion, kubernetesVersion),
				ExpectError: regexp.MustCompile("AlreadyExists"),
			},
			{ // a second default worker machine set is rejected
				Config:      testAccMachineSetConfigSecondDefaultWorkers(name, talosVersion, kubernetesVersion),
				ExpectError: regexp.MustCompile("AlreadyExists"),
			},
			{ // a malformed control plane machine set is rejected
				Config:      testAccMachineSetConfigMalformedCP(name, talosVersion, kubernetesVersion),
				ExpectError: regexp.MustCompile("cannot be set when"),
			},
			{ // reset back to the initial state
				Config: testAccMachineSetConfig(name, talosVersion, kubernetesVersion),
			},
		},
	})
}

// TestAccOmniMachineSetResourceFromVariables sets every nested object of a machine set from an input
// variable, as in https://github.com/siderolabs/terraform-provider-omni/issues/29: Terraform
// validates the configuration with input variables unknown, which the provider has to accept.
func TestAccOmniMachineSetResourceFromVariables(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { waitForVersionsReady(t, talosVersion, kubernetesVersion) },
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckClusterDestroy,
		Steps: []resource.TestStep{
			{ // the variable's defaults leave every nested object null, the configuration in the issue
				Config: testAccMachineSetConfigFromVariables(name, talosVersion, kubernetesVersion),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("omni_machine_set.cp", "machine_class.name"),
					resource.TestCheckNoResourceAttr("omni_machine_set.workers", "update_strategy.type"),
					resource.TestCheckNoResourceAttr("omni_machine_set.workers", "delete_strategy.type"),
					resource.TestCheckNoResourceAttr("omni_machine_set.workers", "upgrade_strategy.type"),
				),
			},
			{ // the variable sets the nested objects, which then reach Omni
				Config: testAccMachineSetConfigFromVariables(name, talosVersion, kubernetesVersion),
				ConfigVariables: config.Variables{
					"controlplane": config.ObjectVariable(map[string]config.Variable{
						"machine_class": config.ObjectVariable(map[string]config.Variable{
							"name":            config.StringVariable(name),
							"allocation_type": config.StringVariable("Unlimited"),
						}),
					}),
					"workers": config.ObjectVariable(map[string]config.Variable{
						"update_strategy": config.ObjectVariable(map[string]config.Variable{
							"type":            config.StringVariable("Rolling"),
							"max_parallelism": config.IntegerVariable(2),
						}),
						"delete_strategy": config.ObjectVariable(map[string]config.Variable{
							"type": config.StringVariable("Rolling"),
						}),
						"upgrade_strategy": config.ObjectVariable(map[string]config.Variable{
							"type": config.StringVariable("Rolling"),
						}),
					}),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_machine_set.cp", "machine_class.name", name),
					resource.TestCheckResourceAttr("omni_machine_set.cp", "machine_class.allocation_type", "Unlimited"),
					resource.TestCheckNoResourceAttr("omni_machine_set.cp", "machine_class.size"),
					resource.TestCheckResourceAttr("omni_machine_set.workers", "update_strategy.type", "Rolling"),
					resource.TestCheckResourceAttr("omni_machine_set.workers", "update_strategy.max_parallelism", "2"),
					resource.TestCheckResourceAttr("omni_machine_set.workers", "delete_strategy.type", "Rolling"),
					resource.TestCheckResourceAttr("omni_machine_set.workers", "upgrade_strategy.type", "Rolling"),
				),
			},
		},
	})
}

// testAccMachineSetConfigFromVariables is the configuration of TestAccOmniMachineSetResourceFromVariables.
// Its machine class matches no machine, so allocating from it adds none to the cluster.
func testAccMachineSetConfigFromVariables(name, talosVersion, kubernetesVersion string) string {
	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

variable "controlplane" {
  type = object({
    machine_class = optional(object({
      name            = string
      size            = optional(number)
      allocation_type = optional(string, "Unlimited")
    }))
    bootstrap_spec = optional(object({
      cluster_uuid = string
      snapshot     = string
    }))
  })
  default = {}
}

variable "workers" {
  type = object({
    update_strategy = optional(object({
      type            = string
      max_parallelism = optional(number)
    }))
    delete_strategy = optional(object({
      type            = string
      max_parallelism = optional(number)
    }))
    upgrade_strategy = optional(object({
      type            = string
      max_parallelism = optional(number)
    }))
  })
  default = {}
}

resource "omni_machine_class" "pool" {
  name         = %[1]q
  match_labels = ["%[1]s-matches-nothing"]
}

resource "omni_cluster" "test" {
  name               = %[1]q
  kubernetes_version = %[2]q
  talos_version      = %[3]q
}

resource "omni_machine_set" "cp" {
  cluster        = omni_cluster.test.name
  role           = "controlplane"
  machine_class  = var.controlplane.machine_class
  bootstrap_spec = var.controlplane.bootstrap_spec

  depends_on = [omni_machine_class.pool]
}

resource "omni_machine_set" "workers" {
  cluster          = omni_cluster.test.name
  role             = "workers"
  update_strategy  = var.workers.update_strategy
  delete_strategy  = var.workers.delete_strategy
  upgrade_strategy = var.workers.upgrade_strategy
}
`, name, kubernetesVersion, talosVersion)
}

func testAccMachineSetConfigSecondDefaultWorkers(name, talosVersion, kubernetesVersion string) string {
	return testAccMachineSetConfig(name, talosVersion, kubernetesVersion) + `
resource "omni_machine_set" "workers2" {
  cluster = omni_cluster.test.name
  role    = "workers"
}
`
}

func testAccMachineSetConfigSecondControlPlane(name, talosVersion, kubernetesVersion string) string {
	return testAccMachineSetConfig(name, talosVersion, kubernetesVersion) + `
resource "omni_machine_set" "cp2" {
  cluster = omni_cluster.test.name
  role    = "controlplane"
}
`
}

func testAccMachineSetConfig(name, talosVersion, kubernetesVersion string) string {
	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

resource "omni_cluster" "test" {
  name               = %q
  kubernetes_version = %q
  talos_version      = %q
}

resource "omni_machine_set" "cp" {
  cluster = omni_cluster.test.name
  role    = "controlplane"
}

resource "omni_machine_set" "default-workers" {
  cluster = omni_cluster.test.name
  role    = "workers"

  update_strategy = {
    type            = "Rolling"
    max_parallelism = 2
  }
}

resource "omni_machine_set" "extra-workers" {
  name    = "extra-workers"
  cluster = omni_cluster.test.name
  role    = "workers"
}

resource "omni_config_patch" "kubelet" {
  name    = "kubelet"
  cluster = omni_cluster.test.name

  data = yamlencode({
    machine = {
      kubelet = {
        extraArgs = {
          "max-pods" = "150"
        }
      }
    }
  })
}
`, name, kubernetesVersion, talosVersion)
}

func testAccMachineSetConfigMalformedCP(name, talosVersion, kubernetesVersion string) string {
	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

resource "omni_cluster" "test" {
  name               = %q
  kubernetes_version = %q
  talos_version      = %q
}

resource "omni_machine_set" "cp" {
  name    = "control-planes"
  cluster = omni_cluster.test.name
  role    = "controlplane"
}

resource "omni_machine_set" "workers" {
  cluster = omni_cluster.test.name
  role    = "workers"
}
`, name, kubernetesVersion, talosVersion)
}
