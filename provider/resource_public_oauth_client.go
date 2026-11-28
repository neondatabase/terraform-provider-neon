package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var _ resource.ResourceWithConfigure = (*publicOAuthClient)(nil)
var _ resource.ResourceWithImportState = (*publicOAuthClient)(nil)

type publicOAuthClient struct{ sdk *neon.Client }
type publicOAuthClientModel struct {
	ID           types.String `tfsdk:"id"`
	ClientID     types.String `tfsdk:"client_id"`
	ProjectID    types.String `tfsdk:"project_id"`
	BranchID     types.String `tfsdk:"branch_id"`
	Name         types.String `tfsdk:"name"`
	RedirectURIs []string     `tfsdk:"redirect_uris"`
	Resources    []string     `tfsdk:"resources"`
	SkipConsent  types.Bool   `tfsdk:"skip_consent"`
	Disabled     types.Bool   `tfsdk:"disabled"`
}

func newPublicOAuthClient() resource.Resource { return &publicOAuthClient{} }
func (*publicOAuthClient) Metadata(_ context.Context, _ resource.MetadataRequest, r *resource.MetadataResponse) {
	r.TypeName = "neon_auth_public_oauth_client"
}
func (*publicOAuthClient) Schema(_ context.Context, _ resource.SchemaRequest, r *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	stable := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	r.Schema = schema.Schema{Description: "Registers a public OAuth client on a Neon Auth branch. Public clients have no client secret.", Attributes: map[string]schema.Attribute{
		"id":            schema.StringAttribute{Computed: true, PlanModifiers: stable, Description: "The project, branch, and client IDs separated by slashes."},
		"client_id":     schema.StringAttribute{Computed: true, PlanModifiers: stable, Description: "The OAuth client ID assigned by Neon."},
		"project_id":    schema.StringAttribute{Required: true, PlanModifiers: replace, Description: "The project ID. Changing it replaces the registration."},
		"branch_id":     schema.StringAttribute{Required: true, PlanModifiers: replace, Description: "The branch ID. Changing it replaces the registration."},
		"name":          schema.StringAttribute{Required: true, Description: "The client display name."},
		"resources":     schema.ListAttribute{Required: true, ElementType: types.StringType, Description: "Protected resource identifiers configured on the OAuth provider plugin."},
		"redirect_uris": schema.ListAttribute{Required: true, ElementType: types.StringType, Description: "Allowed redirect URIs for this client."},
		"skip_consent":  schema.BoolAttribute{Optional: true, Computed: true, Description: "Whether the client skips the consent prompt. Removing this argument preserves the current setting. Set it to false to restore the prompt."},
		"disabled":      schema.BoolAttribute{Computed: true, Description: "Whether Neon reports that the client is disabled."},
	}}
}
func (r *publicOAuthClient) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	a, ok := req.ProviderData.(*providerAdapter)
	if !ok || a == nil || a.sdk == nil {
		resp.Diagnostics.AddError("Client not configured", "Expected a configured Neon SDK client.")
		return
	}
	r.sdk = a.sdk
}
func (m *publicOAuthClientModel) load(c neon.NeonAuthOAuthClient) diag.Diagnostics {
	var ds diag.Diagnostics
	if c.Type != neon.NeonAuthOAuthClientTypePublic {
		ds.AddError("Expected a public OAuth client", fmt.Sprintf("Client %q has type %q. Only public clients can be managed by this resource.", c.ClientID, c.Type.String()))
		return ds
	}
	m.ClientID = types.StringValue(c.ClientID)
	m.ID = types.StringValue(strings.Join([]string{m.ProjectID.ValueString(), m.BranchID.ValueString(), c.ClientID}, "/"))
	m.Name = types.StringValue(c.Name)
	m.Resources = c.Resources
	m.RedirectURIs = c.RedirectURIs
	m.SkipConsent = types.BoolValue(c.SkipConsent)
	m.Disabled = types.BoolValue(c.Disabled)
	return ds
}
func (r *publicOAuthClient) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m publicOAuthClientModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, b := m.ProjectID.ValueString(), m.BranchID.ValueString()
	defer lockNeonAuthWrites(p, b)()
	in := neon.NeonAuthOAuthClientCreateRequest{Type: neon.NeonAuthOAuthClientTypePublic, Name: m.Name.ValueString(), Resources: m.Resources, RedirectURIs: m.RedirectURIs}
	if !m.SkipConsent.IsUnknown() {
		in.SkipConsent = m.SkipConsent.ValueBoolPointer()
	}
	var c neon.NeonAuthOAuthClientCreated
	resp.Diagnostics.Append(retryCreate(ctx, func(context.Context) error {
		var err error
		c, err = r.sdk.CreateNeonAuthOAuthClient(p, b, in)
		return err
	})...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(m.load(c.NeonAuthOAuthClient)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *publicOAuthClient) fetch(ctx context.Context, m *publicOAuthClientModel) (neon.NeonAuthOAuthClient, error) {
	var c neon.NeonAuthOAuthClient
	err := projectReadiness.Do(ctx, func(context.Context) error {
		var e error
		c, e = r.sdk.GetNeonAuthOAuthClient(m.ProjectID.ValueString(), m.BranchID.ValueString(), m.ClientID.ValueString())
		return e
	}, nil)
	return c, err
}
func (r *publicOAuthClient) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m publicOAuthClientModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.fetch(ctx, &m)
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(m.load(c)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *publicOAuthClient) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old publicOAuthClientModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var in neon.NeonAuthOAuthClientUpdateRequest
	if !m.Name.Equal(old.Name) {
		in.Name = m.Name.ValueStringPointer()
	}
	if !slices.Equal(m.Resources, old.Resources) {
		in.Resources = m.Resources
	}
	if !slices.Equal(m.RedirectURIs, old.RedirectURIs) {
		in.RedirectURIs = m.RedirectURIs
	}
	if !m.SkipConsent.IsUnknown() && !m.SkipConsent.Equal(old.SkipConsent) {
		in.SkipConsent = m.SkipConsent.ValueBoolPointer()
	}
	if in.Name == nil && in.Resources == nil && in.RedirectURIs == nil && in.SkipConsent == nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, &old)...)
		return
	}
	p, b := old.ProjectID.ValueString(), old.BranchID.ValueString()
	defer lockNeonAuthWrites(p, b)()
	var c neon.NeonAuthOAuthClient
	resp.Diagnostics.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		c, err = r.sdk.UpdateNeonAuthOAuthClient(p, b, old.ClientID.ValueString(), in)
		return err
	}, nil)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(m.load(c)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *publicOAuthClient) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m publicOAuthClientModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, b := m.ProjectID.ValueString(), m.BranchID.ValueString()
	defer lockNeonAuthWrites(p, b)()
	err := projectReadiness.Do(ctx, func(context.Context) error { return r.sdk.DeleteNeonAuthOAuthClient(p, b, m.ClientID.ValueString()) }, nil)
	if !isNotFoundError(err) {
		resp.Diagnostics.Append(newDiagnostics(err)...)
	}
}
func (r *publicOAuthClient) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	v := strings.Split(req.ID, "/")
	if len(v) != 3 || slices.Contains(v, "") {
		resp.Diagnostics.AddError("Invalid import ID", "Use project_id/branch_id/client_id.")
		return
	}
	m := publicOAuthClientModel{ProjectID: types.StringValue(v[0]), BranchID: types.StringValue(v[1]), ClientID: types.StringValue(v[2])}
	c, err := r.fetch(ctx, &m)
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(m.load(c)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
