package provider

import (
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const repository = "../.."

var updateDocs = flag.Bool("update", false, "write the documentation instead of comparing it")

func TestDocumentationIsCurrent(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(repository)
	if err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "docs")
	out := docs
	if !*updateDocs {
		out = t.TempDir()
	}
	relative, err := filepath.Rel(root, out) // the generator joins it to the repository's path
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "-modfile=tools/go.mod", "tfplugindocs", "generate", //nolint:gosec // the test's own directory
		"--provider-name", typeName, "--rendered-website-dir", relative)
	cmd.Dir = root
	// The Terraform of these tests: without one on the PATH the generator downloads the newest.
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(os.Getenv("TF_ACC_TERRAFORM_PATH"))+string(os.PathListSeparator)+os.Getenv("PATH"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	want, got := pages(t, out), pages(t, docs)
	if len(want) == 0 {
		t.Fatal("the generator wrote no page")
	}
	all := maps.Clone(want)
	maps.Copy(all, got)
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if want[name] != got[name] {
			t.Errorf("docs/%s is stale: run make docs", name)
		}
	}
}

// pages holds the generated files of a documentation directory: its index and everything in its subdirectories. The
// other files beside the index are written by hand.
func pages(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if name == filepath.Base(name) && name != "index.md" {
			return nil
		}
		found[name] = read(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // a file of the repository or of the test
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExamplesAreFormatted(t *testing.T) {
	t.Parallel()
	out, err := exec.CommandContext(t.Context(), os.Getenv("TF_ACC_TERRAFORM_PATH"), //nolint:gosec // the tests' own Terraform
		"fmt", "-check", "-diff", "-recursive", filepath.Join(repository, "examples")).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The example names no password. The provider refuses that only after Terraform has accepted every argument, and
// Terraform looks at a provider block only where a resource uses it.
func TestProviderExample(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"provider.tf": read(t, filepath.Join(repository, "examples", "provider", "provider.tf")),
		"resource.tf": read(t, filepath.Join(repository, "examples", "resources", "dsm_reverse_proxy", "resource.tf")),
	})
	runTerraform(t, fakedsm.New(t), resource.TestStep{
		ConfigDirectory: config.StaticDirectory(dir), ExpectError: regexp.MustCompile(`provider's\s+password\s+is\s+not\s+set`),
	})
}

var (
	releaseHeading    = regexp.MustCompile(`(?m)^## \[(\d+\.\d+)\.\d+\]`)
	exampleConstraint = regexp.MustCompile(`version\s*=\s*"~> (\d+\.\d+)\.0"`)
)

func TestDocumentedVersionsAgree(t *testing.T) {
	t.Parallel()
	example := read(t, filepath.Join(repository, "examples", "provider", "provider.tf"))
	constraint := exampleConstraint.FindStringSubmatch(example)
	if constraint == nil {
		t.Fatal("the provider example does not stay within one minor version")
	}
	// Before the first release the changelog has no version.
	if newest := releaseHeading.FindStringSubmatch(read(t, filepath.Join(repository, "CHANGELOG.md"))); newest != nil && newest[1] != constraint[1] {
		t.Errorf("the provider example asks for %s, the newest release is %s", constraint[1], newest[1])
	}
	lowest := strings.TrimSuffix(lowestTerraform, ".0")
	if want := `required_version = ">= ` + lowest + `"`; !strings.Contains(example, want) {
		t.Errorf("the provider example lacks %s", want)
	}
	if want := "Terraform " + lowest + " or later"; !strings.Contains(read(t, filepath.Join(repository, "docs", "index.md")), want) {
		t.Errorf("docs/index.md lacks %q", want)
	}
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

var importExample = regexp.MustCompile(`(?s)to\s*=\s*(\S+).*id\s*=\s*"([^"]+)"`)

// Each resource's example is applied, planned again and imported in both ways its page shows.
func TestResourceExamples(t *testing.T) {
	t.Parallel() // the serial tests come first: one of them signs out every client of the process
	kinds, err := filepath.Glob(filepath.Join(repository, "examples", "resources", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(kinds), len(New("test")().Resources(t.Context())); got != want {
		t.Errorf("%d resources have an example, want %d", got, want)
	}
	for _, kind := range kinds {
		t.Run(filepath.Base(kind), func(t *testing.T) {
			s := fakedsm.New(t)
			s.ReverseProxies(t)
			s.Certificates(t)
			ca := fakedsm.NewAuthority(t, "test authority").Intermediate(t, "test intermediate")
			issued := ca.Issue(t, "nas.example.com", time.Now().Add(time.Hour))
			importBlock := read(t, filepath.Join(kind, "import-by-string-id.tf"))
			block := importExample.FindStringSubmatch(importBlock)
			if block == nil {
				t.Fatal("import-by-string-id.tf has no address and id")
			}
			address, id := block[1], block[2]
			if got, want := strings.TrimSpace(read(t, filepath.Join(kind, "import.sh"))), "terraform import "+address+` "`+id+`"`; got != want {
				t.Errorf("import.sh is %q, want %q", got, want)
			}
			published := map[string]string{
				"settings.tf":   settings(s),
				"resource.tf":   read(t, filepath.Join(kind, "resource.tf")),
				"fullchain.pem": issued.Certificate + ca.Certificate,
				"privkey.pem":   issued.Key,
			}
			applied, forgotten, imported := t.TempDir(), t.TempDir(), t.TempDir()
			write(t, applied, published)
			write(t, forgotten, map[string]string{"settings.tf": settings(s),
				"removed.tf": "removed {\n  from = " + address + "\n  lifecycle { destroy = false }\n}\n"})
			write(t, imported, published)
			write(t, imported, map[string]string{"import.tf": importBlock})
			var first string
			sameObject := func(state *terraform.State) error {
				now := state.RootModule().Resources[address].Primary.ID
				if first == "" {
					first = now
				}
				if now != first {
					return fmt.Errorf("the import made %s instead of taking %s", now, first)
				}
				return nil
			}
			runTerraform(t, s,
				resource.TestStep{ConfigDirectory: config.StaticDirectory(applied), Check: sameObject},
				resource.TestStep{ConfigDirectory: config.StaticDirectory(applied), ResourceName: address, ImportState: true, ImportStateId: id,
					ImportStateVerify: true, ImportStateVerifyIgnore: []string{"certificate", "intermediate", "private_key_wo"}},
				resource.TestStep{ConfigDirectory: config.StaticDirectory(forgotten)},
				resource.TestStep{ConfigDirectory: config.StaticDirectory(imported), Check: sameObject},
			)
		})
	}
}
