package provider

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hc-install/product"
	"github.com/hashicorp/hc-install/releases"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

// lowestTerraform is the first version with write-only arguments. It is installed where there is none, as in CI.
const lowestTerraform = "1.11.0"

func TestMain(m *testing.M) {
	code, err := withTerraform(m.Run)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

func withTerraform(run func() int) (int, error) {
	if os.Getenv(resource.EnvTfAcc) != "" {
		return 0, fmt.Errorf("%s is set: these tests are for the fake server only", resource.EnvTfAcc)
	}
	path, err := exec.LookPath("terraform")
	if err != nil {
		dir, err := os.MkdirTemp("", "terraform")
		if err != nil {
			return 0, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		installer := releases.ExactVersion{Product: product.Terraform, Version: version.Must(version.NewVersion(lowestTerraform)), InstallDir: dir}
		if path, err = installer.Install(context.Background()); err != nil {
			return 0, fmt.Errorf("terraform %s: %w", lowestTerraform, err)
		}
	}
	// The user's own settings must not reach the tests.
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); strings.HasPrefix(name, "DSM_") {
			if err := os.Unsetenv(name); err != nil {
				return 0, err
			}
		}
	}
	for name, value := range map[string]string{"TF_ACC_TERRAFORM_PATH": path, "TF_CLI_CONFIG_FILE": os.DevNull, "CHECKPOINT_DISABLE": "1", resource.EnvTfAccProviderNamespace: strings.Split(Address, "/")[1]} {
		if err := os.Setenv(name, value); err != nil {
			return 0, err
		}
	}
	restartPause = time.Millisecond
	return run(), nil
}

func settings(s *fakedsm.Server) string {
	return fmt.Sprintf(`terraform {
  required_providers {
    dsm = { source = %q }
  }
}

provider "dsm" {
  host           = %q
  username       = %q
  password       = %q
  ca_certificate = %q
}
`, Address, s.URL, fakedsm.Username, fakedsm.Password, s.CACertificate)
}

// runTerraform runs the steps with a real Terraform against the fake server, beside other tests: the settings are in
// the configuration, since an environment is shared.
func runTerraform(t *testing.T, s *fakedsm.Server, steps ...resource.TestStep) {
	t.Helper()
	t.Parallel()
	factories := map[string]func() (tfprotov6.ProviderServer, error){
		typeName: providerserver.NewProtocol6WithError(New("test")()),
	}
	test := resource.TestCase{Steps: steps}
	for i := range steps {
		if steps[i].ConfigDirectory != nil { // it holds a provider block, which the library refuses beside the test case's factories
			steps[i].ProtoV6ProviderFactories = factories
			continue
		}
		test.ProtoV6ProviderFactories = factories
		if steps[i].Config != "" {
			steps[i].Config = settings(s) + steps[i].Config
		}
	}
	resource.UnitTest(t, test)
}

func TestTerraformLoadsTheProvider(t *testing.T) {
	runTerraform(t, fakedsm.New(t), resource.TestStep{
		Config:      `resource "dsm_no_such_type" "x" {}`,
		ExpectError: regexp.MustCompile(`does not support resource type`),
	})
}
