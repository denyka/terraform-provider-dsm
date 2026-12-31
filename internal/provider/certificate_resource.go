package provider

import (
	"context"
	"errors"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

type certificateResource struct{ withClient }

var (
	_ resource.ResourceWithImportState    = &certificateResource{}
	_ resource.ResourceWithValidateConfig = &certificateResource{}
	_ resource.ResourceWithModifyPlan     = &certificateResource{}
)

func newCertificate() resource.Resource { return &certificateResource{} }

type certificateModel struct {
	ID           types.String `tfsdk:"id"`
	Description  types.String `tfsdk:"description"`
	Certificate  types.String `tfsdk:"certificate"`
	Intermediate types.String `tfsdk:"intermediate"`
	PrivateKeyWO types.String `tfsdk:"private_key_wo"`
	SetAsDefault types.Bool   `tfsdk:"set_as_default"`
	ExpiresAt    types.String `tfsdk:"expires_at"`
}

// bundle is nil where the certificate is not known.
func (m certificateModel) bundle() (*client.Bundle, error) {
	if m.Certificate.IsNull() || m.Certificate.IsUnknown() || m.Intermediate.IsUnknown() {
		return nil, nil //nolint:nilnil // not known is neither a bundle nor an error
	}
	return client.ParseBundle(m.Certificate.ValueString(), m.Intermediate.ValueString())
}

// holding is m with everything DSM reports. The PEM stays only where DSM holds that certificate.
func (m certificateModel) holding(c client.Certificate) certificateModel {
	m.ID, m.Description = types.StringValue(c.ID), types.StringValue(c.Description)
	m.SetAsDefault, m.ExpiresAt = types.BoolValue(c.Default), types.StringNull()
	if !c.ExpiresAt.IsZero() { // a broken certificate has no dates
		m.ExpiresAt = types.StringValue(c.ExpiresAt.UTC().Format(time.RFC3339))
	}
	m.PrivateKeyWO = types.StringNull()
	if b, err := m.bundle(); err != nil || b == nil || !c.Holds(b) {
		m.Certificate, m.Intermediate = types.StringNull(), types.StringNull()
	}
	return m
}

func (r *certificateResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = typeName + "_certificate"
}

func (r *certificateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A TLS certificate imported into DSM, and whether it is DSM's default. A change restarts DSM's web server for a moment.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "DSM's id of the certificate.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"description": schema.StringAttribute{Required: true, Description: "The certificate's description in DSM."},
			"certificate": schema.StringAttribute{Required: true,
				Description: "The certificate as PEM. It may hold its chain, in any order. DSM does not return it: its names and dates are compared instead."},
			"intermediate": schema.StringAttribute{Optional: true,
				Description: "The intermediate certificates as PEM. DSM does not return them: a certificate with a chain is sent once after an import. If you remove the argument, the certificate is sent again without them."},
			"private_key_wo": schema.StringAttribute{Required: true, WriteOnly: true, Sensitive: true,
				Description: "The private key as PEM, without a passphrase. It is never in the plan or the state, and is sent with the certificate."},
			// Unset, a change plans it as unknown: the value of the state could take the default back from another certificate.
			"set_as_default": schema.BoolAttribute{Optional: true, Computed: true,
				Description: "Makes it DSM's default certificate. It cannot be set to false on the default: make another certificate the default. Unset, DSM's value stays."},
			"expires_at": schema.StringAttribute{Computed: true, Description: "When the certificate expires, as RFC 3339."},
		},
	}
}

func (r *certificateResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config certificateModel
	if hasErrors(&resp.Diagnostics, req.Config.Get(ctx, &config)) {
		return
	}
	b, err := config.bundle()
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("certificate"), "The certificate cannot be used", err.Error())
		return
	}
	if b == nil || config.PrivateKeyWO.IsNull() || config.PrivateKeyWO.IsUnknown() {
		return
	}
	if err := b.SetKey(config.PrivateKeyWO.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("private_key_wo"), "The private key cannot be used", err.Error())
	}
}

func (r *certificateResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.client == nil {
		return
	}
	ctx, cancel := r.client.Operation(ctx)
	defer cancel()
	var state *certificateModel
	if !req.State.Raw.IsNull() {
		state = &certificateModel{}
		if hasErrors(&resp.Diagnostics, req.State.Get(ctx, state)) {
			return
		}
	}
	if req.Plan.Raw.IsNull() { // destroy
		addDeletionError(&resp.Diagnostics, *state, r.client.CertificateDeletable(ctx, state.ID.ValueString()))
		return
	}
	var plan certificateModel
	if hasErrors(&resp.Diagnostics, req.Plan.Get(ctx, &plan)) {
		return
	}
	if state != nil && state.SetAsDefault.ValueBool() && !plan.SetAsDefault.IsUnknown() && !plan.SetAsDefault.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("set_as_default"), "It is DSM's default certificate",
			"DSM always has one. Make another certificate the default instead, or remove set_as_default.")
		return
	}
	b, err := plan.bundle()
	if err != nil { // a value that became known only now
		resp.Diagnostics.AddAttributeError(path.Root("certificate"), "The certificate cannot be used", err.Error())
		return
	}
	if b == nil {
		return // expires_at stays unknown
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("expires_at"), b.Leaf.NotAfter.UTC().Format(time.RFC3339))...)
	if b.Leaf.NotAfter.Before(time.Now()) {
		resp.Diagnostics.AddAttributeWarning(path.Root("certificate"), "The certificate has expired",
			"It expired at "+b.Leaf.NotAfter.UTC().Format(time.RFC3339)+".")
	}
	changed := state == nil || !state.Certificate.Equal(plan.Certificate) || !state.Intermediate.Equal(plan.Intermediate)
	wasDefault := state != nil && state.SetAsDefault.ValueBool()
	becomes := plan.SetAsDefault.ValueBool() || plan.SetAsDefault.IsUnknown() && wasDefault
	if becomes && (changed || !wasDefault) && !r.client.Trusts(b) {
		resp.Diagnostics.AddAttributeWarning(path.Root("certificate"), "The provider would not trust this certificate",
			"It is DSM's default then, and it does not verify for the provider's host. If DSM shows it there, every later request "+
				"fails. Add its authority to the provider's ca_certificate, and use a host name the certificate holds.")
	}
	if state != nil && state.Certificate.IsNull() && b.ChainLength() != 0 {
		resp.Diagnostics.AddAttributeWarning(path.Root("intermediate"), "The certificate is sent again",
			"DSM does not say which intermediate certificates it holds, so the certificate is sent with them once. DSM then "+
				"restarts its web server.")
	}
}

func (r *certificateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	plan, change, ok := certificateChange(ctx, req.Plan.Get, req.Config.GetAttribute, &resp.Diagnostics)
	if !ok {
		return
	}
	made, err := r.client.CreateCertificate(ctx, change)
	if made.ID != "" { // first of all: a certificate that exists must be in the state
		resp.Diagnostics.Append(resp.State.Set(ctx, plan.holding(made))...)
	}
	addError(&resp.Diagnostics, "The certificate "+plan.Description.String()+" was not created as planned", err)
}

func (r *certificateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state certificateModel
	if hasErrors(&resp.Diagnostics, req.State.Get(ctx, &state)) {
		return
	}
	ctx, cancel := r.client.Operation(ctx)
	defer cancel()
	c, err := r.client.Certificate(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "The certificate could not be read", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state.holding(c))...)
}

func (r *certificateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	plan, change, ok := certificateChange(ctx, req.Plan.Get, req.Config.GetAttribute, &resp.Diagnostics)
	var state certificateModel
	if !ok || hasErrors(&resp.Diagnostics, req.State.Get(ctx, &state)) {
		return
	}
	if old, err := state.bundle(); err != nil || old == nil { // after an import
		change.Resend = change.Bundle.ChainLength() != 0
	} else {
		change.Resend = !old.Same(change.Bundle)
	}
	now, err := r.client.UpdateCertificate(ctx, change)
	if err != nil { // DSM may have kept the old chain, which it does not show: the next plan must differ
		plan.Certificate, plan.Intermediate = state.Certificate, state.Intermediate
	}
	if now.ID != "" {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan.holding(now))...)
	}
	addError(&resp.Diagnostics, "The certificate "+plan.Description.String()+" was not changed as planned", err)
}

func (r *certificateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state certificateModel
	if hasErrors(&resp.Diagnostics, req.State.Get(ctx, &state)) {
		return
	}
	addDeletionError(&resp.Diagnostics, state, r.client.DeleteCertificate(ctx, state.ID.ValueString()))
}

func (r *certificateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ctx, cancel := r.client.Operation(ctx)
	defer cancel()
	c, err := r.client.FindCertificate(ctx, req.ID)
	if err != nil {
		addError(&resp.Diagnostics, "No certificate with the id or description \""+req.ID+"\" was read", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, certificateModel{}.holding(c))...)
}

// certificateChange reads the plan, and the key from the configuration: the plan never holds it.
func certificateChange(ctx context.Context, plan func(context.Context, any) diag.Diagnostics,
	config func(context.Context, path.Path, any) diag.Diagnostics, d *diag.Diagnostics) (certificateModel, client.CertificateChange, bool) {
	var m certificateModel
	var key types.String
	if hasErrors(d, plan(ctx, &m)) || hasErrors(d, config(ctx, path.Root("private_key_wo"), &key)) {
		return m, client.CertificateChange{}, false
	}
	b, err := m.bundle()
	if err == nil {
		err = b.SetKey(key.ValueString())
	}
	if err != nil {
		d.AddError("The certificate cannot be used", err.Error())
		return m, client.CertificateChange{}, false
	}
	return m, client.CertificateChange{ID: m.ID.ValueString(), Description: m.Description.ValueString(), Default: known(m.SetAsDefault), Bundle: b}, true
}

func addDeletionError(d *diag.Diagnostics, m certificateModel, err error) {
	var used *client.CertificateInUseError
	if !errors.As(err, &used) {
		addError(d, "The certificate "+m.Description.String()+" was not deleted", err)
		return
	}
	way := "Let the services use another certificate, apply, then remove this one."
	if used.Default {
		way = "Make another certificate the default and apply; this one can be removed after that, in a second apply."
	}
	d.AddError("The certificate "+m.Description.String()+" is not deleted: "+used.Error(), way+
		" To keep it in DSM and stop managing it, use a removed block with destroy = false. Where a creation failed partway, "+
		"terraform untaint keeps the certificate.")
}
