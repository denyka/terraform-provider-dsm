package provider

import (
	"context"
	"errors"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

type reverseProxyResource struct{ withClient }

var (
	_ resource.ResourceWithImportState    = &reverseProxyResource{}
	_ resource.ResourceWithValidateConfig = &reverseProxyResource{}
	_ resource.ResourceWithModifyPlan     = &reverseProxyResource{}
)

func newReverseProxy() resource.Resource { return &reverseProxyResource{} }

type reverseProxyModel struct {
	ID          types.String   `tfsdk:"id"`
	Description types.String   `tfsdk:"description"`
	Source      *endpointModel `tfsdk:"source"`
	Destination *endpointModel `tfsdk:"destination"`
	WebSocket   types.Bool     `tfsdk:"websocket"`
	HTTP2       types.Bool     `tfsdk:"http2"`
	HSTS        types.Bool     `tfsdk:"hsts"`
}

type endpointModel struct {
	Protocol types.String `tfsdk:"protocol"`
	Hostname types.String `tfsdk:"hostname"`
	Port     types.Int64  `tfsdk:"port"`
}

func (e *endpointModel) endpoint() client.Endpoint {
	return client.Endpoint{Protocol: e.Protocol.ValueString(), Host: e.Hostname.ValueString(), Port: e.Port.ValueInt64()}
}

func newEndpointModel(e client.Endpoint) *endpointModel {
	return &endpointModel{types.StringValue(e.Protocol), types.StringValue(e.Host), types.Int64Value(e.Port)}
}

func (m reverseProxyModel) entry() client.ReverseProxy {
	return client.ReverseProxy{ID: m.ID.ValueString(), Description: m.Description.ValueString(), Source: m.Source.endpoint(),
		Destination: m.Destination.endpoint(), WebSocket: known(m.WebSocket), HTTP2: known(m.HTTP2), HSTS: known(m.HSTS)}
}

func newReverseProxyModel(p client.ReverseProxy) reverseProxyModel {
	return reverseProxyModel{ID: types.StringValue(p.ID), Description: types.StringValue(p.Description),
		Source: newEndpointModel(p.Source), Destination: newEndpointModel(p.Destination),
		WebSocket: types.BoolPointerValue(p.WebSocket), HTTP2: types.BoolPointerValue(p.HTTP2), HSTS: types.BoolPointerValue(p.HSTS)}
}

func (r *reverseProxyResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = typeName + "_reverse_proxy"
}

func (r *reverseProxyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	endpoint := func(description string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{Required: true, Description: description, Attributes: map[string]schema.Attribute{
			"protocol": schema.StringAttribute{Required: true, Description: "HTTP or HTTPS, in capitals."},
			"hostname": schema.StringAttribute{Required: true, Description: "A host name or an address."},
			"port":     schema.Int64Attribute{Required: true, Description: "1 to 65535."},
		}}
	}
	// Unset, a change plans a switch as unknown: writing the value of the state back could undo a change in DSM.
	toggle := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Description: description + " Unset, DSM's value stays; a new entry has it off."}
	}
	resp.Schema = schema.Schema{
		Description: "One reverse proxy entry of DSM's login portal. Timeouts, other custom headers and the access control " +
			"profile are not managed: a change keeps what the entry has in DSM.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "DSM's UUID of the entry.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"description": schema.StringAttribute{Required: true, Description: "The entry's name in DSM, which allows each one once."},
			"source":      endpoint("What clients connect to."),
			"destination": endpoint("Where DSM sends the requests."),
			"websocket":   toggle("Passes WebSocket connections on, with the headers Upgrade and Connection."),
			"http2":       toggle("Offers HTTP/2 to clients. Needs an HTTPS source: a change to HTTP switches it off where it is unset."),
			"hsts":        toggle("Tells browsers to use HTTPS only. Needs an HTTPS source: a change to HTTP switches it off where it is unset."),
		},
	}
}

func (r *reverseProxyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	text := func(p path.Path) types.String {
		var v types.String
		// An object that is not known yet has no attributes to read.
		_ = req.Config.GetAttribute(ctx, p, &v)
		return v
	}
	notEmpty := func(p path.Path) {
		if v := text(p); !v.IsNull() && !v.IsUnknown() && v.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(p, "The value is empty", p.String()+" needs a value.")
		}
	}
	notEmpty(path.Root("description"))
	for _, side := range []string{"source", "destination"} {
		at := path.Root(side)
		notEmpty(at.AtName("hostname"))
		if v := text(at.AtName("protocol")); !v.IsNull() && !v.IsUnknown() && !slices.Contains([]string{client.HTTP, client.HTTPS}, v.ValueString()) {
			resp.Diagnostics.AddAttributeError(at.AtName("protocol"), "The protocol is not known", "Use HTTP or HTTPS, in capitals.")
		}
		var port types.Int64
		_ = req.Config.GetAttribute(ctx, at.AtName("port"), &port)
		if !port.IsNull() && !port.IsUnknown() && (port.ValueInt64() < 1 || port.ValueInt64() > 65535) {
			resp.Diagnostics.AddAttributeError(at.AtName("port"), "The port is out of range", "Use 1 to 65535.")
		}
	}
	if text(path.Root("source").AtName("protocol")).ValueString() != client.HTTP {
		return
	}
	for _, name := range httpsSwitches {
		var v types.Bool
		if !hasErrors(&resp.Diagnostics, req.Config.GetAttribute(ctx, path.Root(name), &v)) && v.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root(name), name+" needs an HTTPS source", "Remove "+name+", or use HTTPS for the source.")
		}
	}
}

// httpsSwitches have a meaning only where the source is HTTPS.
var httpsSwitches = []string{"http2", "hsts"}

// ModifyPlan plans the switches of HTTPS as off where an entry changes to HTTP, unless they are set. It warns where
// the entry decides whether the provider still reaches DSM.
func (r *reverseProxyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// What is absent, or not known yet, stays empty.
	at := func(get func(context.Context, path.Path, any) diag.Diagnostics, side string) client.Endpoint {
		var e endpointModel
		_ = get(ctx, path.Root(side).AtName("protocol"), &e.Protocol)
		_ = get(ctx, path.Root(side).AtName("hostname"), &e.Hostname)
		_ = get(ctx, path.Root(side).AtName("port"), &e.Port)
		return e.endpoint()
	}
	var old, planned [2]client.Endpoint
	for i, side := range []string{"source", "destination"} {
		if !req.State.Raw.IsNull() {
			old[i] = at(req.State.GetAttribute, side)
		}
		if !req.Plan.Raw.IsNull() {
			planned[i] = at(req.Plan.GetAttribute, side)
		}
	}
	if r.client != nil && old != planned && (r.client.IsAt(old[0]) || r.client.IsAt(planned[0])) {
		resp.Diagnostics.AddWarning("The entry is at the provider's own address",
			"The provider reaches DSM at the source of this entry. After the change its requests may no longer arrive there. Make "+
				"sure that DSM answers at another address too, and set the provider's host to it.")
	}
	if req.Plan.Raw.IsNull() || planned[0].Protocol != client.HTTP || old[0].Protocol != client.HTTPS {
		return
	}
	for _, name := range httpsSwitches {
		var v types.Bool
		if hasErrors(&resp.Diagnostics, req.Config.GetAttribute(ctx, path.Root(name), &v)) || !v.IsNull() {
			continue
		}
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), false)...)
	}
}

func (r *reverseProxyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan reverseProxyModel
	if hasErrors(&resp.Diagnostics, req.Plan.Get(ctx, &plan)) {
		return
	}
	made, err := r.client.CreateReverseProxy(ctx, plan.entry())
	if made.ID != "" { // first of all: an entry that exists must be in the state
		resp.Diagnostics.Append(resp.State.Set(ctx, newReverseProxyModel(made))...)
	}
	addError(&resp.Diagnostics, "The reverse proxy entry "+plan.Description.String()+" was not created as planned", err)
}

func (r *reverseProxyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state reverseProxyModel
	if hasErrors(&resp.Diagnostics, req.State.Get(ctx, &state)) {
		return
	}
	ctx, cancel := r.client.Operation(ctx)
	defer cancel()
	p, err := r.client.ReverseProxy(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "The reverse proxy entry could not be read", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, newReverseProxyModel(p))...)
}

func (r *reverseProxyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan reverseProxyModel
	if hasErrors(&resp.Diagnostics, req.Plan.Get(ctx, &plan)) {
		return
	}
	now, err := r.client.UpdateReverseProxy(ctx, plan.entry())
	if now.ID != "" {
		resp.Diagnostics.Append(resp.State.Set(ctx, newReverseProxyModel(now))...)
	}
	addError(&resp.Diagnostics, "The reverse proxy entry "+plan.Description.String()+" was not changed as planned", err)
}

func (r *reverseProxyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state reverseProxyModel
	if hasErrors(&resp.Diagnostics, req.State.Get(ctx, &state)) {
		return
	}
	addError(&resp.Diagnostics, "The reverse proxy entry "+state.Description.String()+" was not deleted",
		r.client.DeleteReverseProxy(ctx, state.ID.ValueString()))
}

func (r *reverseProxyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ctx, cancel := r.client.Operation(ctx)
	defer cancel()
	p, err := r.client.FindReverseProxy(ctx, req.ID)
	if err != nil {
		addError(&resp.Diagnostics, "No reverse proxy entry with the id or description \""+req.ID+"\" was read", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, newReverseProxyModel(p))...)
}
