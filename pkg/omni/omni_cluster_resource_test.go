// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	cosiresource "github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	"github.com/go-jose/go-jose/v4/testutils/require"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	omnires "github.com/siderolabs/omni/client/pkg/omni/resources/omni"

	"github.com/siderolabs/terraform-provider-omni/pkg/omni"
)

const (
	talosVersion      = "1.13.5"
	kubernetesVersion = "1.36.2"
)

func TestAccOmniClusterResource(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { waitForVersionsReady(t, talosVersion, kubernetesVersion) },
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckClusterDestroy,
		Steps: []resource.TestStep{
			{ // create
				Config: testAccClusterConfig(name, talosVersion, kubernetesVersion, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "name", name),
					resource.TestCheckResourceAttr("omni_cluster.test", "kubernetes_version", kubernetesVersion),
					resource.TestCheckResourceAttr("omni_cluster.test", "talos_version", talosVersion),
					resource.TestCheckResourceAttr("omni_cluster.test", "features.enable_workload_proxy", "true"),
					testAccCheckClusterVersions(name, kubernetesVersion, talosVersion),
				),
			},
			{ // import by name
				ResourceName:                         "omni_cluster.test",
				ImportState:                          true,
				ImportStateId:                        name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{ // toggle a feature in place
				Config: testAccClusterConfig(name, talosVersion, kubernetesVersion, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "features.enable_workload_proxy", "false"),
				),
			},
		},
	})
}

func TestAccOmniClusterResourceLocked(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { waitForVersionsReady(t, talosVersion, kubernetesVersion) },
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckClusterDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccClusterConfigLocked(name, "", true),
				ExpectError: regexp.MustCompile(`cannot be created\s+locked`),
			},
			{
				Config: testAccClusterConfigLocked(name, "", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "locked", "false"),
					testAccCheckClusterLocked(name, false),
				),
			},
			{
				Config: testAccClusterConfigLocked(name, "", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "locked", "true"),
					testAccCheckClusterLocked(name, true),
				),
			},
			{ // import by name
				ResourceName:                         "omni_cluster.test",
				ImportState:                          true,
				ImportStateId:                        name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{
				Config:      testAccClusterConfigLocked(name, "", true),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`deletion is not allowed`),
			},
			{ // Omni refuses spec changes while the cluster stays locked
				Config:      testAccClusterConfigLocked(name, "1h", true),
				ExpectError: regexp.MustCompile(`is\s+locked`),
			},
			{ // unlocking and changing the spec in one apply
				Config: testAccClusterConfigLocked(name, "1h", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "locked", "false"),
					resource.TestCheckResourceAttr("omni_cluster.test", "backup_interval", "1h"),
					testAccCheckClusterLocked(name, false),
				),
			},
		},
	})
}

func testAccClusterConfigLocked(name, backupInterval string, locked bool) string {
	backupIntervalLine := ""
	if backupInterval != "" {
		backupIntervalLine = fmt.Sprintf("backup_interval = %q", backupInterval)
	}

	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

resource "omni_cluster" "test" {
  name               = %q
  kubernetes_version = %q
  talos_version      = %q
  locked             = %t
  %s
}
`, name, kubernetesVersion, talosVersion, locked, backupIntervalLine)
}

// testAccCheckClusterLocked asserts, via the live Omni API, that the cluster is locked or unlocked.
func testAccCheckClusterLocked(name string, locked bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClient()
		if err != nil {
			return err
		}
		defer client.Close() //nolint:errcheck

		cluster, err := safe.ReaderGetByID[*omnires.Cluster](context.Background(), client.Omni().State(), name)
		if err != nil {
			return fmt.Errorf("failed to read cluster %q: %w", name, err)
		}

		if _, got := cluster.Metadata().Annotations().Get(omnires.ClusterLocked); got != locked {
			return fmt.Errorf("unexpected lock for %q: got %t, want %t", name, got, locked)
		}

		return nil
	}
}

func TestAccOmniClusterResourceTalosConfigContract(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { waitForVersionsReady(t, talosVersion, kubernetesVersion) },
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckClusterDestroy,
		Steps: []resource.TestStep{
			{ // a contract newer than the Talos version is refused
				Config:      testAccClusterConfigWithContract(name, "v1.14", false),
				ExpectError: regexp.MustCompile(`cannot be newer\s+than`),
			},
			{ // create with a contract
				PreConfig: func() { require.NoError(t, testAccCheckClusterConfigContract(name, "")(nil)) },
				Config:    testAccClusterConfigWithContract(name, "v1.12", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "talos_config_contract", "v1.12"),
					testAccCheckClusterConfigContract(name, "v1.12"),
				),
			},
			{ // import by name
				ResourceName:                         "omni_cluster.test",
				ImportState:                          true,
				ImportStateId:                        name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{ // lock and update, Omni accepts a contract update on a cluster without machines only when it is locked
				PreConfig: func() { waitForInitialConfigContract(t, name) },
				Config:    testAccClusterConfigWithContract(name, "v1.13", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omni_cluster.test", "talos_config_contract", "v1.13"),
					testAccCheckClusterConfigContract(name, "v1.13"),
				),
			},
			{ // remove
				Config: testAccClusterConfigWithContract(name, "", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("omni_cluster.test", "talos_config_contract"),
					testAccCheckClusterConfigContract(name, ""),
				),
			},
			{
				Config: testAccClusterConfigWithContract(name, "", false),
			},
		},
	})
}

func TestAccOmniClusterResourceTalosConfigContractExistingCluster(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")

	var st cosistate.State

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			waitForVersionsReady(t, talosVersion, kubernetesVersion)

			client, err := newTestClient()
			require.NoError(t, err)

			t.Cleanup(func() { client.Close() }) //nolint:errcheck

			st = client.Omni().State()

			cluster := omnires.NewCluster(name)
			cluster.TypedSpec().Value.TalosVersion = talosVersion
			cluster.TypedSpec().Value.KubernetesVersion = kubernetesVersion

			require.NoError(t, st.Create(t.Context(), cluster))

			t.Cleanup(func() {
				if destroyErr := st.TeardownAndDestroy(context.Background(), cluster.Metadata()); destroyErr != nil && !cosistate.IsNotFoundError(destroyErr) {
					t.Errorf("failed to destroy cluster %q: %v", name, destroyErr)
				}
			})
		},
		ProtoV6ProviderFactories: omni.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccClusterConfigWithContract(name, "v1.13", false),
				ExpectError: regexp.MustCompile(`already exists`),
			},
		},
	})

	_, err := st.Get(t.Context(), omnires.NewClusterConfigVersionContract(name).Metadata())
	if !cosistate.IsNotFoundError(err) {
		t.Fatalf("the existing cluster got a Talos config contract: %v", err)
	}
}

func testAccClusterConfigWithContract(name, talosConfigContract string, locked bool) string {
	contractLine := ""
	if talosConfigContract != "" {
		contractLine = fmt.Sprintf("talos_config_contract = %q", talosConfigContract)
	}

	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

resource "omni_cluster" "test" {
  name               = %q
  kubernetes_version = %q
  talos_version      = %q
  locked             = %t
  %s
}
`, name, kubernetesVersion, talosVersion, locked, contractLine)
}

// waitForInitialConfigContract waits until Omni records the initial Talos config contract of the cluster, as it refuses a contract update before.
func waitForInitialConfigContract(t *testing.T, name string) {
	t.Helper()

	client, err := newTestClient()
	require.NoError(t, err)

	defer client.Close() //nolint:errcheck

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err = client.Omni().State().WatchFor(ctx, omnires.NewClusterConfigVersion(name).Metadata(), cosistate.WithCondition(func(r cosiresource.Resource) (bool, error) {
		version, ok := r.(*omnires.ClusterConfigVersion)

		return ok && version.TypedSpec().Value.GetInitialVersion() != "", nil
	}))
	require.NoError(t, err)
}

// testAccCheckClusterConfigContract asserts, via the live Omni API, that the cluster has the expected Talos config contract.
func testAccCheckClusterConfigContract(name, talosConfigContract string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClient()
		if err != nil {
			return err
		}
		defer client.Close() //nolint:errcheck

		contract, err := safe.ReaderGetByID[*omnires.ClusterConfigVersionContract](context.Background(), client.Omni().State(), name)
		if talosConfigContract == "" && cosistate.IsNotFoundError(err) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("failed to read the Talos config contract of cluster %q: %w", name, err)
		}

		if got := contract.TypedSpec().Value.GetVersion(); got != talosConfigContract {
			return fmt.Errorf("unexpected Talos config contract for %q: got %q, want %q", name, got, talosConfigContract)
		}

		return nil
	}
}

func testAccClusterConfig(name, talosVersion, kubernetesVersion string, workloadProxy bool) string {
	return fmt.Sprintf(`
provider "omni" {
  insecure_skip_tls_verify = true
}

resource "omni_cluster" "test" {
  name               = %q
  kubernetes_version = %q
  talos_version      = %q

  features = {
    enable_workload_proxy = %t
  }
}
`, name, kubernetesVersion, talosVersion, workloadProxy)
}

// testAccCheckClusterVersions asserts, via the live Omni API, that the cluster exists with the
// expected versions.
func testAccCheckClusterVersions(name, kubernetesVersion, talosVersion string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClient()
		if err != nil {
			return err
		}
		defer client.Close() //nolint:errcheck

		cluster, err := safe.ReaderGetByID[*omnires.Cluster](context.Background(), client.Omni().State(), name)
		if err != nil {
			return fmt.Errorf("failed to read cluster %q: %w", name, err)
		}

		if got := cluster.TypedSpec().Value.GetKubernetesVersion(); got != kubernetesVersion {
			return fmt.Errorf("unexpected Kubernetes version for %q: got %q, want %q", name, got, kubernetesVersion)
		}

		if got := cluster.TypedSpec().Value.GetTalosVersion(); got != talosVersion {
			return fmt.Errorf("unexpected Talos version for %q: got %q, want %q", name, got, talosVersion)
		}

		return nil
	}
}

// testAccCheckClusterDestroy asserts, via the live Omni API, that every managed cluster is gone.
func testAccCheckClusterDestroy(s *terraform.State) error {
	client, err := newTestClient()
	if err != nil {
		return err
	}
	defer client.Close() //nolint:errcheck

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "omni_cluster" {
			continue
		}

		_, err := safe.ReaderGetByID[*omnires.Cluster](context.Background(), client.Omni().State(), rs.Primary.Attributes["name"])
		if err == nil {
			return fmt.Errorf("omni cluster %q still exists", rs.Primary.Attributes["name"])
		}

		if !cosistate.IsNotFoundError(err) {
			return fmt.Errorf("unexpected error checking cluster %q: %w", rs.Primary.Attributes["name"], err)
		}
	}

	return nil
}

func waitForVersionsReady(t *testing.T, expectedTalosVersion, expectedKubernetesVersion string) { //nolint:unparam
	t.Helper()

	client, err := newTestClient()
	require.NoError(t, err)

	defer client.Close() //nolint:errcheck

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err = client.Omni().State().WatchFor(ctx, omnires.NewTalosVersion(expectedTalosVersion).Metadata(), cosistate.WithEventTypes(cosistate.Created, cosistate.Updated))
	require.NoError(t, err)

	_, err = client.Omni().State().WatchFor(ctx, omnires.NewKubernetesVersion(expectedKubernetesVersion).Metadata(), cosistate.WithEventTypes(cosistate.Created, cosistate.Updated))
	require.NoError(t, err)
}
