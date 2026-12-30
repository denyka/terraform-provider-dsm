package provider

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tftest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

// Both change in one apply, the certificate without the argument last.
func TestUnsetDefaultIsNotTakenBack(t *testing.T) {
	f := newCertificateFixture(t)
	first, renewed, other := f.issue(t, time.Hour), f.issue(t, 2*time.Hour), f.ca.Issue(t, "b.example.com", time.Now().Add(time.Hour))
	second := fmt.Sprintf(`
resource "dsm_certificate" "b" {
  description    = "b"
  certificate    = %q
  private_key_wo = %q
  set_as_default = true
}`, other.Certificate, other.Key)
	runTerraform(t, f.s,
		tftest.TestStep{Config: certificateConfig(first, "set_as_default = true")},
		tftest.TestStep{Config: certificateConfig(renewed, "depends_on = [dsm_certificate.b]") + second,
			ConfigStateChecks: []statecheck.StateCheck{attribute(certificateAddress, "set_as_default", knownvalue.Bool(false)),
				attribute("dsm_certificate.b", "set_as_default", knownvalue.Bool(true))}},
		tftest.TestStep{ // or the test could not clean up
			PreConfig: func() {
				f.store.Edit(func(entries []map[string]any) []map[string]any {
					for _, e := range entries {
						e["is_default"] = e["desc"] == "desc-13"
					}
					return entries
				})
			},
			Config: certificateConfig(renewed, "")},
	)
}

func TestRefusedChainIsNotInTheState(t *testing.T) {
	f := newCertificateFixture(t)
	i := f.issue(t, time.Hour)
	config := certificateConfig(i, fmt.Sprintf("intermediate = %q", f.ca.Certificate))
	runTerraform(t, f.s,
		tftest.TestStep{Config: certificateConfig(i, "")},
		tftest.TestStep{PreConfig: func() { f.store.RefuseImport = 5517 }, Config: config, ExpectError: regexp.MustCompile("5517")},
		tftest.TestStep{PreConfig: func() { f.store.RefuseImport = 0 }, Config: config,
			ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionUpdate), Check: f.imports(2)},
	)
}

func TestBrokenCertificateIsRenewed(t *testing.T) {
	f := newCertificateFixture(t)
	i := f.issue(t, time.Hour)
	runTerraform(t, f.s,
		tftest.TestStep{Config: certificateConfig(i, "")},
		tftest.TestStep{PreConfig: f.edit(func(e map[string]any) { e["valid_from"], e["valid_till"] = "", "" }),
			Config: certificateConfig(i, ""), ConfigPlanChecks: action(certificateAddress, plancheck.ResourceActionUpdate), Check: f.imports(2)},
	)
}

func TestHTTPSSwitchesWithAProtocolKnownLate(t *testing.T) {
	s := fakedsm.New(t)
	s.ReverseProxies(t)
	config := func(protocol string, port int, more string) string {
		return fmt.Sprintf(`
resource "terraform_data" "endpoint" {
  input = { protocol = %q, hostname = "photos.example.com", port = %d }
}
resource "dsm_reverse_proxy" "test" {
  description = "photos"
  source      = terraform_data.endpoint.output
  destination = { protocol = "HTTP", hostname = "127.0.0.1", port = 2342 }
  %s
}`, protocol, port, more)
	}
	runTerraform(t, s,
		tftest.TestStep{Config: config("HTTPS", 443, "hsts = true\n  http2 = true")},
		tftest.TestStep{Config: config("HTTP", 80, ""),
			ConfigStateChecks: []statecheck.StateCheck{attribute(proxyAddress, "hsts", knownvalue.Bool(false)),
				attribute(proxyAddress, "http2", knownvalue.Bool(false))}},
	)
}

func TestHSTSOfAnHTTPEntryStays(t *testing.T) {
	s := fakedsm.New(t)
	store := s.ReverseProxies(t)
	store.Edit(func(entries []map[string]any) []map[string]any {
		entries[1]["frontend"].(map[string]any)["https"].(map[string]any)["hsts"] = true
		return entries
	})
	runTerraform(t, s, tftest.TestStep{Config: `
resource "dsm_reverse_proxy" "test" {
  description = "description-9"
  source      = { protocol = "HTTP", hostname = "description-3", port = 80 }
  destination = { protocol = "HTTP", hostname = "fqdn-2", port = 20001 }
}
import {
  to = dsm_reverse_proxy.test
  id = "description-9"
}`, ConfigPlanChecks: action(proxyAddress, plancheck.ResourceActionNoop)})
}

// planned runs ModifyPlan alone: a Terraform test cannot see warnings. A nil state is a creation, a nil plan a deletion.
func planned(t *testing.T, r resource.ResourceWithModifyPlan, state, plan any) diag.Diagnostics {
	t.Helper()
	var s resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &s)
	value := func(model any) tftypes.Value {
		p := tfsdk.Plan{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(t.Context()), nil)}
		if model != nil {
			if d := p.Set(t.Context(), model); d.HasError() {
				t.Fatal(d)
			}
		}
		return p.Raw
	}
	req := resource.ModifyPlanRequest{Config: tfsdk.Config{Schema: s.Schema, Raw: value(plan)},
		Plan: tfsdk.Plan{Schema: s.Schema, Raw: value(plan)}, State: tfsdk.State{Schema: s.Schema, Raw: value(state)}}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(t.Context(), req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Diagnostics
}

func warnings(d diag.Diagnostics) string {
	var all []string
	for _, w := range d.Warnings() {
		all = append(all, w.Summary())
	}
	slices.Sort(all)
	return strings.Join(all, "; ")
}

func testClient(t *testing.T, s *fakedsm.Server) *client.Client {
	t.Helper()
	c, err := client.New(client.Config{Host: s.URL, Username: fakedsm.Username, Password: fakedsm.Password, CACertificate: s.CACertificate})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCertificatePlanWarnings(t *testing.T) {
	f := newCertificateFixture(t)
	r := &certificateResource{withClient{testClient(t, f.s)}}
	model := func(i fakedsm.Issued, asDefault types.Bool) *certificateModel {
		return &certificateModel{ID: types.StringValue("made1"), Description: types.StringValue("nas"),
			Certificate: types.StringValue(i.Certificate), SetAsDefault: asDefault, ExpiresAt: types.StringUnknown()}
	}
	valid, renewed, expired := f.issue(t, time.Hour), f.issue(t, 2*time.Hour), f.issue(t, -time.Hour)
	yes, no, unset := types.BoolValue(true), types.BoolValue(false), types.BoolUnknown()
	imported := model(valid, no)
	imported.Certificate = types.StringNull()
	chained := model(valid, no)
	chained.Intermediate = types.StringValue(f.ca.Certificate)
	const untrusted, old, again = "The provider would not trust this certificate", "The certificate has expired", "The certificate is sent again"
	for name, tt := range map[string]struct {
		state, plan *certificateModel
		want        string
	}{
		"not the default":             {nil, model(valid, unset), ""},
		"untrusted default":           {nil, model(valid, yes), untrusted},
		"the default is renewed":      {model(valid, yes), model(renewed, yes), untrusted},
		"renewed, unset":              {model(valid, yes), model(renewed, unset), untrusted},
		"already the default":         {model(valid, yes), model(valid, yes), ""},
		"expired":                     {nil, model(expired, unset), old},
		"imported with intermediates": {imported, chained, again},
		"imported without":            {imported, model(valid, no), ""},
	} {
		var state any
		if tt.state != nil {
			state = tt.state
		}
		if got := warnings(planned(t, r, state, tt.plan)); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// An entry at the provider's own address decides whether the provider still reaches DSM.
func TestReverseProxyWarnsAtItsOwnAddress(t *testing.T) {
	s := fakedsm.New(t)
	r := &reverseProxyResource{withClient{testClient(t, s)}}
	var host string
	var port int64
	if _, err := fmt.Sscanf(strings.NewReplacer("https://", "", ":", " ").Replace(s.URL), "%s %d", &host, &port); err != nil {
		t.Fatal(err)
	}
	model := func(host string, port, to int64) *reverseProxyModel {
		m := newReverseProxyModel(client.ReverseProxy{ID: "a", Description: "a", Source: client.Endpoint{Protocol: client.HTTPS, Host: host, Port: port},
			Destination: client.Endpoint{Protocol: client.HTTP, Host: "127.0.0.1", Port: to}})
		return &m
	}
	const warning = "The entry is at the provider's own address"
	own, other := model(host, port, 1), model("photos.example.com", port, 1)
	for name, tt := range map[string]struct {
		state, plan any
		want        string
	}{
		"another name":    {nil, other, ""},
		"another port":    {nil, model(host, port+1, 1), ""},
		"created":         {nil, own, warning},
		"deleted":         {own, nil, warning},
		"moved there":     {other, own, warning},
		"moved away":      {own, other, warning},
		"other target":    {own, model(host, port, 2), warning},
		"nothing changes": {own, model(host, port, 1), ""},
	} {
		if got := warnings(planned(t, r, tt.state, tt.plan)); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
