package provider

import (
	"errors"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

type providerModel struct {
	Host          types.String `tfsdk:"host"`
	Username      types.String `tfsdk:"username"`
	Password      types.String `tfsdk:"password"`
	CACertificate types.String `tfsdk:"ca_certificate"`
	Insecure      types.Bool   `tfsdk:"insecure"`
	AllowHTTP     types.Bool   `tfsdk:"allow_http"`
	Timeout       types.String `tfsdk:"timeout"`
}

// FromEnvironment is the client configuration of a provider block without arguments.
func FromEnvironment(getenv func(string) string) (client.Config, error) {
	cfg, diags := clientConfig(providerModel{}, getenv)
	var errs []error
	for _, d := range diags.Errors() {
		errs = append(errs, errors.New(d.Summary()+": "+d.Detail()))
	}
	return cfg, errors.Join(errs...)
}

// clientConfig merges the arguments with the environment; an argument wins.
func clientConfig(m providerModel, getenv func(string) string) (client.Config, diag.Diagnostics) {
	var diags diag.Diagnostics
	text := func(name string, v types.String, env string) string {
		if v.IsUnknown() {
			diags.AddAttributeError(path.Root(name), "The value of "+name+" is not known yet",
				"The provider needs it before it can plan. Use a value that does not depend on a resource of this configuration.")
		}
		if v.IsNull() && env != "" {
			return getenv(env)
		}
		return v.ValueString()
	}
	required := func(name string, v types.String, env string) string {
		value := text(name, v, env)
		if value == "" && !v.IsUnknown() {
			diags.AddAttributeError(path.Root(name), "The provider's "+name+" is not set",
				"Set "+name+" in the provider block, or the environment variable "+env+".")
		}
		return value
	}
	cfg := client.Config{
		Host:          required("host", m.Host, "DSM_HOST"),
		Username:      required("username", m.Username, "DSM_USERNAME"),
		Password:      required("password", m.Password, "DSM_PASSWORD"),
		CACertificate: text("ca_certificate", m.CACertificate, "DSM_CA_CERTIFICATE"),
		Insecure:      m.Insecure.ValueBool(),
		AllowHTTP:     m.AllowHTTP.ValueBool(),
	}
	if t := text("timeout", m.Timeout, ""); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d <= 0 {
			diags.AddAttributeError(path.Root("timeout"), "The timeout is not a duration", `Use a value such as "90s" or "10m".`)
		}
		cfg.Timeout = d
	}
	for name, v := range map[string]types.Bool{"insecure": m.Insecure, "allow_http": m.AllowHTTP} {
		if v.IsUnknown() {
			diags.AddAttributeError(path.Root(name), "The value of "+name+" is not known yet", "Set it to true or false.")
		}
	}
	if cfg.Insecure && cfg.CACertificate != "" {
		diags.AddAttributeError(path.Root("insecure"), "insecure and ca_certificate exclude each other",
			"Remove one of them. ca_certificate may also come from the environment variable DSM_CA_CERTIFICATE.")
	}
	if cfg.Insecure {
		diags.AddAttributeWarning(path.Root("insecure"), "DSM's certificate is not verified",
			"Anyone between this machine and the NAS can read the password. Use ca_certificate instead.")
	}
	if cfg.AllowHTTP {
		diags.AddAttributeWarning(path.Root("allow_http"), "The connection may be unencrypted",
			"With an http host, anyone on the network can read the password.")
	}
	return cfg, diags
}
