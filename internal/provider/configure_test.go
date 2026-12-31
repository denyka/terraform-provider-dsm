package provider

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

func configure(t *testing.T, values map[string]string) *provider.ConfigureResponse {
	t.Helper()
	p := New("test")()
	var s provider.SchemaResponse
	p.Schema(t.Context(), provider.SchemaRequest{}, &s)
	object := s.Schema.Type().TerraformType(t.Context()).(tftypes.Object)
	raw := map[string]tftypes.Value{}
	for name, typ := range object.AttributeTypes {
		raw[name] = tftypes.NewValue(typ, nil)
		if v, ok := values[name]; ok {
			raw[name] = tftypes.NewValue(typ, v)
		}
	}
	var resp provider.ConfigureResponse
	p.Configure(t.Context(), provider.ConfigureRequest{
		Config: tfsdk.Config{Raw: tftypes.NewValue(object, raw), Schema: s.Schema}}, &resp)
	return &resp
}

func TestConfiguredProviderSignsInLateAndOut(t *testing.T) {
	s := fakedsm.New(t)
	s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) { return nil, 0 })
	resp := configure(t, map[string]string{"host": s.URL, "username": fakedsm.Username,
		"password": fakedsm.Password, "ca_certificate": s.CACertificate})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if s.SignIns() != 0 {
		t.Error("the password is sent before a resource needs it")
	}
	c, ok := resp.ResourceData.(*client.Client)
	if !ok {
		t.Fatalf("resources receive %T", resp.ResourceData)
	}
	if err := c.Call(t.Context(), client.Request{API: "SYNO.Test", Version: 1, Method: "list"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.SignOuts() != 1 {
		t.Errorf("%d sign-outs, want 1", s.SignOuts())
	}
}

func TestConfigureRefusesHTTP(t *testing.T) {
	resp := configure(t, map[string]string{"host": "http://nas.example.com", "username": "u", "password": "p"})
	if !resp.Diagnostics.HasError() || resp.ResourceData != nil {
		t.Errorf("got %v", resp.Diagnostics)
	}
}

func TestUnreachableNASDoesNotStopAnotherSignOut(t *testing.T) {
	stuck, fine := fakedsm.New(t), fakedsm.New(t)
	for _, s := range []*fakedsm.Server{stuck, fine} {
		s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) { return nil, 0 })
		resp := configure(t, map[string]string{"host": s.URL, "username": fakedsm.Username,
			"password": fakedsm.Password, "ca_certificate": s.CACertificate})
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		c := resp.ResourceData.(*client.Client)
		if err := c.Call(t.Context(), client.Request{API: "SYNO.Test", Version: 1, Method: "list"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	stuck.Hold("logout", release)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := Shutdown(ctx); err == nil {
		t.Error("the sign-out that failed is not reported")
	}
	if fine.SignOuts() != 1 {
		t.Error("the other session stays open")
	}
}

func TestMissingSettingsNameTheirVariable(t *testing.T) {
	_, diags := clientConfig(providerModel{}, func(string) string { return "" })
	var text strings.Builder
	for _, d := range diags.Errors() {
		text.WriteString(d.Summary() + " " + d.Detail() + "\n")
	}
	for _, want := range []string{"DSM_HOST", "DSM_USERNAME", "DSM_PASSWORD"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("%s is not named in: %s", want, text.String())
		}
	}

	env := map[string]string{"DSM_HOST": "https://nas.example.com", "DSM_USERNAME": "u", "DSM_PASSWORD": "p",
		"DSM_CA_CERTIFICATE": "x"}
	_, diags = clientConfig(providerModel{Insecure: types.BoolValue(true)}, func(k string) string { return env[k] })
	if !diags.HasError() || !strings.Contains(diags.Errors()[0].Detail(), "DSM_CA_CERTIFICATE") {
		t.Errorf("a forgotten DSM_CA_CERTIFICATE is not named: %v", diags)
	}
}
