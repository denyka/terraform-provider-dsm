package provider

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const certificateAddress = "dsm_certificate.test"

type certificateFixture struct {
	s     *fakedsm.Server
	store *fakedsm.Certificates
	ca    *fakedsm.Authority
}

func newCertificateFixture(t *testing.T) certificateFixture {
	t.Helper()
	s := fakedsm.New(t)
	return certificateFixture{s, s.Certificates(t), fakedsm.NewAuthority(t, "test authority")}
}

func certificateConfig(i fakedsm.Issued, more string) string {
	return fmt.Sprintf(`
resource "dsm_certificate" "test" {
  description    = "nas"
  certificate    = %q
  private_key_wo = %q
  %s
}`, i.Certificate, i.Key, more)
}

func (f certificateFixture) issue(t *testing.T, valid time.Duration) fakedsm.Issued {
	t.Helper()
	return f.ca.Issue(t, "nas.example.com", time.Now().Add(valid))
}

func (f certificateFixture) edit(change func(e map[string]any)) func() {
	return func() {
		f.store.Edit(func(entries []map[string]any) []map[string]any {
			for _, e := range entries {
				if e["desc"] == "nas" {
					change(e)
				}
			}
			return entries
		})
	}
}

func (f certificateFixture) imports(want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(f.store.Imports()); got != want {
			return fmt.Errorf("%d imports, want %d", got, want)
		}
		return nil
	}
}

func TestCertificateLifecycle(t *testing.T) {
	f := newCertificateFixture(t)
	first, second := f.issue(t, time.Hour), f.issue(t, 2*time.Hour)
	intermediate := fmt.Sprintf("intermediate = %q", f.ca.Certificate)
	var id string
	noKey := func(s *terraform.State) error {
		id = s.RootModule().Resources[certificateAddress].Primary.ID
		for name, v := range s.RootModule().Resources[certificateAddress].Primary.Attributes {
			if strings.Contains(v, "PRIVATE KEY") {
				return fmt.Errorf("%s holds the key", name)
			}
		}
		return nil
	}
	sameID := func(s *terraform.State) error {
		if got := s.RootModule().Resources[certificateAddress].Primary.ID; got != id {
			return fmt.Errorf("the id changed from %s to %s", id, got)
		}
		return nil
	}
	runTerraform(t, f.s,
		resource.TestStep{Config: certificateConfig(first, intermediate), Check: resource.ComposeTestCheckFunc(noKey, f.imports(1)),
			ConfigStateChecks: []statecheck.StateCheck{attribute(certificateAddress, "set_as_default", knownvalue.Bool(false)),
				attribute(certificateAddress, "expires_at", knownvalue.NotNull())}},
		resource.TestStep{ResourceName: certificateAddress, ImportState: true, ImportStateVerify: true, ImportStateId: "nas",
			ImportStateVerifyIgnore: []string{"certificate", "intermediate", "private_key_wo"}},
		resource.TestStep{ // renewed in place
			Config: certificateConfig(second, intermediate), ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(sameID, f.imports(2))},
		resource.TestStep{ // another layout of the same PEM
			Config: certificateConfig(fakedsm.Issued{Certificate: "# comment\n" + second.Certificate, Key: second.Key}, intermediate),
			Check:  f.imports(2)},
		resource.TestStep{ // replaced in DSM
			PreConfig: f.edit(func(e map[string]any) { e["valid_till"] = "May  6 00:00:00 2034 GMT" }),
			Config:    certificateConfig(second, intermediate), ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(sameID, f.imports(3))},
		resource.TestStep{ // deleted in DSM
			PreConfig: func() {
				f.store.Edit(func(e []map[string]any) []map[string]any {
					return slices.DeleteFunc(e, func(e map[string]any) bool { return e["desc"] == "nas" })
				})
			},
			Config: certificateConfig(second, intermediate), ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionCreate)},
	)
	if f.store.Entry("nas") != nil || f.store.Entry("desc-13") == nil {
		t.Error("destroy removed something else")
	}
}

func TestCertificateDefault(t *testing.T) {
	f := newCertificateFixture(t)
	i := f.issue(t, time.Hour)
	handBack := func() { // or the test could not clean up
		f.store.Edit(func(entries []map[string]any) []map[string]any {
			for _, e := range entries {
				e["is_default"] = e["desc"] == "desc-13"
			}
			return entries
		})
	}
	runTerraform(t, f.s,
		resource.TestStep{Config: certificateConfig(i, "set_as_default = true"),
			ConfigStateChecks: []statecheck.StateCheck{attribute(certificateAddress, "set_as_default", knownvalue.Bool(true))}},
		resource.TestStep{Config: certificateConfig(i, "set_as_default = false"),
			ExpectError: regexp.MustCompile(`(?s)another\s+certificate\s+the\s+default`)},
		resource.TestStep{Config: certificateConfig(i, ""), ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionNoop)},
		resource.TestStep{Config: `output "none" { value = 1 }`, ExpectError: regexp.MustCompile(`(?s)default certificate.*removed`)},
		resource.TestStep{PreConfig: f.edit(func(e map[string]any) {
			handBackLocked(e)
			e["services"] = []any{map[string]any{"display_name": "photos", "service": "s"}}
		}), Config: `output "none" { value = 1 }`, ExpectError: regexp.MustCompile(`photos`)},
		resource.TestStep{PreConfig: f.edit(func(e map[string]any) { delete(e, "services") }),
			Config: `output "none" { value = 1 }`, ExpectError: regexp.MustCompile(`(?s)does\s+not\s+say`)},
		resource.TestStep{PreConfig: func() { handBack(); f.edit(func(e map[string]any) { e["services"] = []any{} })() },
			Config: `output "none" { value = 1 }`},
	)
	if f.store.Entry("nas") != nil {
		t.Error("the unused certificate is still there")
	}
}

func handBackLocked(e map[string]any) { e["is_default"] = false }

func TestCertificateImport(t *testing.T) {
	t.Parallel() // like its parts: the tests that count sessions run before every parallel one
	for name, tt := range map[string]struct {
		intermediate bool
		imports      int
	}{"the leaf can be compared": {false, 1}, "the intermediate cannot": {true, 2}} {
		t.Run(name, func(t *testing.T) {
			f := newCertificateFixture(t)
			i := f.issue(t, time.Hour)
			more := ""
			if tt.intermediate {
				more = fmt.Sprintf("intermediate = %q", f.ca.Certificate)
			}
			block := "\nimport {\n  to = dsm_certificate.test\n  id = \"nas\"\n}\n"
			forget := "removed {\n  from = dsm_certificate.test\n  lifecycle { destroy = false }\n}\n"
			runTerraform(t, f.s,
				resource.TestStep{Config: certificateConfig(i, more), Check: f.imports(1)},
				resource.TestStep{Config: forget},
				resource.TestStep{Config: certificateConfig(i, more) + block, Check: f.imports(tt.imports)},
			)
		})
	}
}

func TestCertificateRefusesInThePlan(t *testing.T) {
	f := newCertificateFixture(t)
	i, other := f.issue(t, time.Hour), f.issue(t, time.Hour)
	refused := func(config, want string) resource.TestStep {
		return resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(want)}
	}
	runTerraform(t, f.s,
		refused(certificateConfig(fakedsm.Issued{Certificate: i.Certificate, Key: other.Key}, ""), `(?s)does\s+not\s+belong`),
		refused(certificateConfig(fakedsm.Issued{Certificate: i.Certificate + i.Key, Key: i.Key}, ""), `(?s)private\s+key\s+never`),
		refused(certificateConfig(i, `intermediate = "x"`), `(?s)intermediate\s+holds\s+no`),
	)
	if f.store.Writes() != 0 {
		t.Error("a write was sent")
	}
}

func TestCertificateIgnoredDefaultKeepsTheState(t *testing.T) {
	f := newCertificateFixture(t)
	f.store.IgnoreDefault = true
	i := f.issue(t, time.Hour)
	runTerraform(t, f.s,
		resource.TestStep{Config: certificateConfig(i, "set_as_default = true"), ExpectError: regexp.MustCompile(`(?s)not\s+the\s+default`)},
		resource.TestStep{Config: certificateConfig(i, "")}, // in state: replaced, not refused as already there
	)
}

func TestCertificateFromUnknownValues(t *testing.T) {
	f := newCertificateFixture(t)
	i := f.issue(t, time.Hour)
	runTerraform(t, f.s, resource.TestStep{Config: fmt.Sprintf(`
resource "terraform_data" "pem" { input = %q }
resource "dsm_certificate" "test" {
  description    = "nas"
  certificate    = terraform_data.pem.output
  private_key_wo = %q
}`, i.Certificate, i.Key)})
}
