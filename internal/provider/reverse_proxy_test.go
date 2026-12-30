package provider

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const proxyAddress = "dsm_reverse_proxy.test"

func proxyConfig(protocol string, sourcePort, port int, switches string) string {
	return fmt.Sprintf(`
resource "dsm_reverse_proxy" "test" {
  description = "photos"
  source      = { protocol = %q, hostname = "photos.example.com", port = %d }
  destination = { protocol = "HTTP", hostname = "127.0.0.1", port = %d }
  %s
}`, protocol, sourcePort, port, switches)
}

const allSwitches = "websocket = true\n  http2 = true\n  hsts = true"

func action(address string, a plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, a)}}
}

func attribute(address, name string, v knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(address, tfjsonpath.New(name), v)
}

// Every step of a Terraform test ends with a plan that must be empty.
func TestReverseProxyLifecycle(t *testing.T) {
	s := fakedsm.New(t)
	store := s.ReverseProxies(t)
	edit := func(change func(e map[string]any)) func() {
		return func() {
			store.Edit(func(entries []map[string]any) []map[string]any {
				for _, e := range entries {
					if e["description"] == "photos" {
						change(e)
					}
				}
				return entries
			})
		}
	}
	runTerraform(t, s,
		resource.TestStep{Config: proxyConfig("HTTPS", 443, 2342, allSwitches)},
		resource.TestStep{ // by id
			ResourceName: proxyAddress, ImportState: true, ImportStateVerify: true},
		resource.TestStep{ // by description
			ResourceName: proxyAddress, ImportState: true, ImportStateVerify: true, ImportStateId: "photos"},
		resource.TestStep{ // changed in place
			Config:           proxyConfig("HTTPS", 443, 8080, allSwitches),
			ConfigPlanChecks: action(proxyAddress, plancheck.ResourceActionUpdate)},
		resource.TestStep{ // a switch that is no longer set keeps its value
			Config:            proxyConfig("HTTPS", 443, 8080, ""),
			ConfigPlanChecks:  action(proxyAddress, plancheck.ResourceActionNoop),
			ConfigStateChecks: []statecheck.StateCheck{attribute(proxyAddress, "hsts", knownvalue.Bool(true))}},
		resource.TestStep{ // HTTPS to HTTP: the switches of HTTPS go with it
			Config: proxyConfig("HTTP", 80, 8080, ""),
			ConfigStateChecks: []statecheck.StateCheck{attribute(proxyAddress, "hsts", knownvalue.Bool(false)),
				attribute(proxyAddress, "http2", knownvalue.Bool(false)), attribute(proxyAddress, "websocket", knownvalue.Bool(true))}},
		resource.TestStep{ // changed in DSM
			PreConfig:        edit(func(e map[string]any) { e["backend"].(map[string]any)["port"] = 9999 }),
			Config:           proxyConfig("HTTP", 80, 8080, ""),
			ConfigPlanChecks: action(proxyAddress, plancheck.ResourceActionUpdate)},
		resource.TestStep{ // deleted in DSM
			PreConfig: func() {
				store.Edit(func(entries []map[string]any) []map[string]any {
					return slices.DeleteFunc(entries, func(e map[string]any) bool { return e["description"] == "photos" })
				})
			},
			Config:           proxyConfig("HTTP", 80, 8080, ""),
			ConfigPlanChecks: action(proxyAddress, plancheck.ResourceActionCreate)},
	)
	if store.Entry("photos") != nil || store.Entry("description-3") == nil {
		t.Error("destroy removed something else")
	}
}

func TestReverseProxyImportPlansNothing(t *testing.T) {
	s := fakedsm.New(t)
	store := s.ReverseProxies(t)
	config := `
resource "dsm_reverse_proxy" "test" {
  description = "description-9"
  source      = { protocol = "HTTP", hostname = "description-3", port = 80 }
  destination = { protocol = "HTTP", hostname = "fqdn-2", port = 20001 }
}
import {
  to = dsm_reverse_proxy.test
  id = "description-9"
}`
	runTerraform(t, s, resource.TestStep{Config: config, ConfigPlanChecks: action(proxyAddress, plancheck.ResourceActionNoop),
		Check: func(*terraform.State) error {
			if n := store.Writes(); n != 0 {
				return fmt.Errorf("%d writes", n)
			}
			return nil
		}})
}

func TestReverseProxyIgnoredValueKeepsTheState(t *testing.T) {
	s := fakedsm.New(t)
	store := s.ReverseProxies(t)
	runTerraform(t, s,
		resource.TestStep{
			PreConfig: func() {
				store.Ignore(func(e map[string]any) { e["frontend"].(map[string]any)["https"].(map[string]any)["hsts"] = false })
			},
			Config:      proxyConfig("HTTPS", 443, 2342, allSwitches),
			ExpectError: regexp.MustCompile(`hsts\s+is\s+false\s+instead\s+of\s+true`)},
		resource.TestStep{ // in state, so it is replaced and not refused as already there
			PreConfig: func() { store.Ignore(nil) },
			Config:    proxyConfig("HTTPS", 443, 2342, allSwitches)},
	)
}

func TestReverseProxyRefusesInThePlan(t *testing.T) {
	s := fakedsm.New(t)
	s.ReverseProxies(t)
	refused := func(config, want string) resource.TestStep {
		return resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(want)}
	}
	runTerraform(t, s,
		refused(proxyConfig("https", 443, 1, ""), `(?s)HTTP or HTTPS`),
		refused(proxyConfig("HTTPS", 0, 1, ""), `1\s+to\s+65535`),
		refused(proxyConfig("HTTPS", 443, 65536, ""), `1\s+to\s+65535`),
		refused(proxyConfig("HTTP", 80, 1, "hsts = true"), `(?s)hsts.*HTTPS`),
		refused(proxyConfig("HTTP", 80, 1, "http2 = true"), `(?s)http2.*HTTPS`),
		refused(`resource "dsm_reverse_proxy" "test" {
  description = ""
  source      = { protocol = "HTTP", hostname = "a", port = 80 }
  destination = { protocol = "HTTP", hostname = "", port = 80 }
}`, `(?s)empty`),
	)
}

// A value that is known only after another resource exists must not break the plan.
func TestReverseProxyWithUnknownValues(t *testing.T) {
	s := fakedsm.New(t)
	s.ReverseProxies(t)
	runTerraform(t, s, resource.TestStep{Config: `
resource "terraform_data" "endpoint" {
  input = { protocol = "HTTPS", hostname = "photos.example.com", port = 443 }
}
resource "dsm_reverse_proxy" "test" {
  description = "photos"
  source      = terraform_data.endpoint.output
  destination = { protocol = terraform_data.endpoint.output.protocol, hostname = "127.0.0.1", port = 2342 }
  hsts        = true
}`})
}
