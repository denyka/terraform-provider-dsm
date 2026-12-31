// Package provider maps DSM to Terraform resources.
package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

// Address is the provider's source address on the Terraform Registry.
const Address = "registry.terraform.io/denyka/dsm"

// typeName prefixes every resource: dsm_user, dsm_group.
const typeName = "dsm"

// restartPause is a variable for the tests alone.
var restartPause = client.DefaultRestartPause

type dsmProvider struct {
	version string
}

// New returns the provider's constructor for one version.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &dsmProvider{version: version}
	}
}

func (p *dsmProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = typeName
	resp.Version = p.version
}

func (p *dsmProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Synology NAS through DSM 7.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{Optional: true,
				Description: "DSM's URL, such as `https://nas.example.com:5001`. Without a port, the scheme's default is used; it is the right one where DSM has a customized domain. Environment: DSM_HOST."},
			"username": schema.StringAttribute{Optional: true,
				Description: "A DSM administrator without two-factor sign-in. Use a separate account with a long random password. Environment: DSM_USERNAME."},
			"password": schema.StringAttribute{Optional: true, Sensitive: true,
				Description: "The account's password. Environment: DSM_PASSWORD."},
			"ca_certificate": schema.StringAttribute{Optional: true,
				Description: "PEM of a certificate authority to trust beside the system's. Environment: DSM_CA_CERTIFICATE."},
			"insecure": schema.BoolAttribute{Optional: true,
				Description: "Skips the verification of DSM's certificate. Excludes ca_certificate. Default: false."},
			"allow_http": schema.BoolAttribute{Optional: true,
				Description: "Allows an http host, which sends the password unencrypted. Default: false."},
			"timeout": schema.StringAttribute{Optional: true,
				Description: fmt.Sprintf("The longest one operation may take, such as 90s, not counting the wait for its turn. Default: %dm.", int(client.DefaultTimeout.Minutes()))},
		},
	}
}

func (p *dsmProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg, diags := clientConfig(m, os.Getenv)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg.Debug = func(ctx context.Context, msg string, fields map[string]any) { tflog.Debug(ctx, msg, fields) }
	cfg.RestartPause = restartPause
	c, err := client.New(cfg)
	if err != nil {
		resp.Diagnostics.AddError("The provider's configuration is not valid", err.Error())
		return
	}
	open.Lock()
	open.clients = append(open.clients, c)
	open.Unlock()
	resp.ResourceData, resp.DataSourceData = c, c
}

// open holds the clients to sign out when the process ends: the framework has no hook for it.
var open struct {
	sync.Mutex
	clients []*client.Client
}

// Shutdown signs out every session, side by side: a NAS that does not answer must not use up the others' time.
func Shutdown(ctx context.Context) error {
	open.Lock()
	defer open.Unlock()
	errs := make([]error, len(open.clients))
	var wg sync.WaitGroup
	for i, c := range open.clients {
		wg.Go(func() { errs[i] = c.Close(ctx) })
	}
	wg.Wait()
	open.clients = nil
	return errors.Join(errs...)
}

func (p *dsmProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{newCertificate, newReverseProxy}
}

func (p *dsmProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}
