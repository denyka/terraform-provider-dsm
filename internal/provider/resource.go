package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

// withClient is the part every resource shares.
type withClient struct{ client *client.Client }

func (w *withClient) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil { // Terraform validates before it configures
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("A bug in the provider", fmt.Sprintf("resources receive %T", req.ProviderData))
		return
	}
	w.client = c
}

// known returns nil for a value the plan leaves to DSM.
func known(b types.Bool) *bool {
	if b.IsNull() || b.IsUnknown() {
		return nil
	}
	return b.ValueBoolPointer()
}

func hasErrors(target *diag.Diagnostics, more diag.Diagnostics) bool {
	target.Append(more...)
	return target.HasError()
}

func addError(d *diag.Diagnostics, summary string, err error) {
	if err != nil {
		d.AddError(summary, err.Error())
	}
}
