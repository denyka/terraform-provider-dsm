package provider

import (
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestFromEnvironment(t *testing.T) {
	env := map[string]string{"DSM_HOST": "https://env.example.com", "DSM_USERNAME": "env"}
	getenv := func(k string) string { return env[k] }
	if _, err := FromEnvironment(getenv); err == nil || !strings.Contains(err.Error(), "DSM_PASSWORD") {
		t.Errorf("the missing variable is not named: %v", err)
	}
	env["DSM_PASSWORD"] = "env-pass"
	if cfg, err := FromEnvironment(getenv); err != nil || cfg.Username != "env" {
		t.Errorf("got user %q, %v", cfg.Username, err)
	}
}

func TestClientConfig(t *testing.T) {
	env := map[string]string{"DSM_HOST": "https://env.example.com", "DSM_USERNAME": "env", "DSM_PASSWORD": "env-pass",
		"DSM_INSECURE": "true", "DSM_ALLOW_HTTP": "true"}
	getenv := func(k string) string { return env[k] }

	cfg, diags := clientConfig(providerModel{Username: types.StringValue("explicit")}, getenv)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if cfg.Username != "explicit" || cfg.Host != "https://env.example.com" || cfg.Password != "env-pass" {
		t.Error("an argument must win over the environment, and the environment fill the rest")
	}
	if cfg.Insecure || cfg.AllowHTTP {
		t.Error("a switch that weakens transport must not come from the environment")
	}

	cfg, diags = clientConfig(providerModel{Insecure: types.BoolValue(true), AllowHTTP: types.BoolValue(true),
		Timeout: types.StringValue("90s")}, getenv)
	if diags.HasError() || diags.WarningsCount() != 2 || cfg.Timeout != 90*time.Second {
		t.Errorf("got timeout %s and %v", cfg.Timeout, diags)
	}

	for name, m := range map[string]providerModel{
		"host":    {Host: types.StringUnknown()},
		"timeout": {Timeout: types.StringValue("ten")},
	} {
		_, diags := clientConfig(m, getenv)
		if !diags.HasError() || !strings.Contains(diags.Errors()[0].Summary()+diags.Errors()[0].Detail(), name) {
			t.Errorf("%s: got %v", name, diags)
		}
	}
}
