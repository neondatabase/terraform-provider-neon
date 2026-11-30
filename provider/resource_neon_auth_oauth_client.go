package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var (
	_ resource.ResourceWithConfigure   = (*neonAuthOAuthClientResource)(nil)
	_ resource.ResourceWithImportState = (*neonAuthOAuthClientResource)(nil)
)

type neonAuthOAuthClientResource struct {
	client *neon.Client
}

type neonAuthOAuthClientResourceModel struct {
	ID           types.String `tfsdk:"id"`
	ProjectID    types.String `tfsdk:"project_id"`
	BranchID     types.String `tfsdk:"branch_id"`
	Type         types.String `tfsdk:"type"`
	Name         types.String `tfsdk:"name"`
	RedirectURIs types.Set    `tfsdk:"redirect_uris"`
	Resources    types.Set    `tfsdk:"resources"`
	SkipConsent  types.Bool   `tfsdk:"skip_consent"`
	Disabled     types.Bool   `tfsdk:"disabled"`
	ClientID     types.String `tfsdk:"client_id"`
	ClientSecret types.String `tfsdk:"client_secret"`
}

func NewNeonAuthOAuthClientResource() resource.Resource {
	return &neonAuthOAuthClientResource{}
}

func (r *neonAuthOAuthClientResource) Metadata(_ context.Context, _ resource.MetadataRequest,
	resp *resource.MetadataResponse) {
	resp.TypeName = "neon_auth_oauth_client"
}

func (r *neonAuthOAuthClientResource) Schema(_ context.Context, _ resource.SchemaRequest,
	resp *resource.SchemaResponse) {
	requiresReplace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	computed := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Registers an OAuth client with the Neon Auth OAuth server on a branch. Requires " +
			"`neon_auth_oauth_server` on the branch; the client's `resources` must be among the server's `resources`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "`<project_id>/<branch_id>/<client_id>`.",
				PlanModifiers: idPlanModifiers(),
			},
			"project_id": schema.StringAttribute{
				Required: true, Description: "Project ID.", PlanModifiers: requiresReplace,
			},
			"branch_id": schema.StringAttribute{
				Required: true, Description: "Branch ID.", PlanModifiers: requiresReplace,
			},
			"type": schema.StringAttribute{
				Required: true,
				Description: "`confidential` clients authenticate with a client secret; `public` clients, such as " +
					"browser and mobile apps, have none. Changing it replaces the client.",
				PlanModifiers: requiresReplace,
				Validators:    []validator.String{stringvalidator.OneOf("public", "confidential")},
			},
			"name": schema.StringAttribute{
				Required: true, Description: "Display name of the client.",
			},
			"redirect_uris": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Redirect URIs the client may use: https, or http on loopback hosts when " +
					"`neon_auth.allow_localhost` is on.",
			},
			"resources": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Protected resources the client is linked to. Each must be in `neon_auth_oauth_server.resources`; " +
					"removing a resource there unlinks it from the client.",
			},
			"skip_consent": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Whether users are not asked for consent when they authorize the client.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"disabled": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Whether the client is disabled.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"client_id": schema.StringAttribute{
				Computed: true, Description: "OAuth client ID.", PlanModifiers: computed,
			},
			"client_secret": schema.StringAttribute{
				Computed:  true,
				Sensitive: true,
				Description: "Client secret of a `confidential` client. Neon returns it only when the client is created, " +
					"so it is null for `public` clients and after an import.",
				PlanModifiers: computed,
			},
		},
	}
}

func (r *neonAuthOAuthClientResource) Configure(_ context.Context, req resource.ConfigureRequest,
	resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*providerAdapter)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", "Expected *providerAdapter, got an unexpected type.")
		return
	}
	if client.sdk == nil {
		resp.Diagnostics.AddError("SDK is not configured", "")
		return
	}
	r.client = client.sdk
}

func (r *neonAuthOAuthClientResource) Create(ctx context.Context, req resource.CreateRequest,
	resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var plan neonAuthOAuthClientResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	clientType, err := neon.NewNeonAuthOAuthClientType(plan.Type.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Unknown OAuth client type", err.Error())
		return
	}
	redirectURIs, resources, diags := oauthClientLists(ctx, plan)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	projectID, branchID := plan.ProjectID.ValueString(), plan.BranchID.ValueString()

	defer lockNeonAuthWrites(projectID, branchID)()
	var created neon.NeonAuthOAuthClientCreated
	resp.Diagnostics.Append(retryCreate(ctx, func(context.Context) error {
		var err error
		created, err = r.client.CreateNeonAuthOAuthClient(projectID, branchID, neon.NeonAuthOAuthClientCreateRequest{
			Name:         plan.Name.ValueString(),
			RedirectURIs: redirectURIs,
			Resources:    resources,
			SkipConsent:  knownBool(plan.SkipConsent),
			Type:         clientType,
		})
		return err
	})...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The client exists from here on, so state records it before the call that can fail. If that call fails, Terraform
	// taints the client and the next apply replaces it, with a new client_id and secret.
	disabled := knownBool(plan.Disabled)
	plan.ClientSecret = types.StringPointerValue(created.ClientSecret)
	setOAuthClientModel(&plan, created.NeonAuthOAuthClient)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() || disabled == nil || *disabled == created.Disabled {
		return
	}

	// Neon creates clients enabled, so a client configured as disabled is disabled right after.
	var updated neon.NeonAuthOAuthClient
	resp.Diagnostics.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		updated, err = r.client.UpdateNeonAuthOAuthClient(projectID, branchID, plan.ClientID.ValueString(),
			neon.NeonAuthOAuthClientUpdateRequest{Disabled: disabled})
		return err
	}, nil)...)
	if resp.Diagnostics.HasError() {
		return
	}
	setOAuthClientModel(&plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *neonAuthOAuthClientResource) Read(ctx context.Context, req resource.ReadRequest,
	resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var state neonAuthOAuthClientResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found, diags := r.read(ctx, &state)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.Diagnostics.AddWarning("OAuth client not found",
			fmt.Sprintf("Neon Auth on branch %s of project %s no longer has OAuth client %s; removing it from the state.",
				state.BranchID.ValueString(), state.ProjectID.ValueString(), state.ClientID.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *neonAuthOAuthClientResource) Update(ctx context.Context, req resource.UpdateRequest,
	resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var plan, state neonAuthOAuthClientResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	redirectURIs, resources, diags := oauthClientLists(ctx, plan)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	projectID, branchID := plan.ProjectID.ValueString(), plan.BranchID.ValueString()

	defer lockNeonAuthWrites(projectID, branchID)()
	var updated neon.NeonAuthOAuthClient
	resp.Diagnostics.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		updated, err = r.client.UpdateNeonAuthOAuthClient(projectID, branchID, state.ClientID.ValueString(),
			neon.NeonAuthOAuthClientUpdateRequest{
				Name:         plan.Name.ValueStringPointer(),
				RedirectURIs: redirectURIs,
				Resources:    resources,
				SkipConsent:  knownBool(plan.SkipConsent),
				Disabled:     knownBool(plan.Disabled),
			})
		return err
	}, nil)...)
	if resp.Diagnostics.HasError() {
		return
	}
	setOAuthClientModel(&plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *neonAuthOAuthClientResource) Delete(ctx context.Context, req resource.DeleteRequest,
	resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var state neonAuthOAuthClientResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, branchID := state.ProjectID.ValueString(), state.BranchID.ValueString()
	defer lockNeonAuthWrites(projectID, branchID)()
	err := projectReadiness.Do(ctx, func(context.Context) error {
		return r.client.DeleteNeonAuthOAuthClient(projectID, branchID, state.ClientID.ValueString())
	}, nil)
	switch {
	case hasNeonErrorCode(err, "OAUTH_CLIENT_NOT_FOUND") || isNotFoundError(err):
		return
	case hasNeonErrorCode(err, "OAUTH_PROVIDER_NOT_ENABLED"):
		resp.Diagnostics.AddError("OAuth server disabled", err.Error()+"\n\nNeon keeps OAuth clients while the OAuth "+
			"server is off but can't delete them. Apply with neon_auth_oauth_server in the configuration to turn the "+
			"server on, then remove the client.")
		return
	}
	resp.Diagnostics.Append(newDiagnostics(err)...)
}

func (r *neonAuthOAuthClientResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	els := strings.Split(req.ID, "/")
	if len(els) != 3 || els[0] == "" || els[1] == "" || els[2] == "" {
		resp.Diagnostics.AddError("Invalid OAuth Client Import ID", "Expected <project_id>/<branch_id>/<client_id>.")
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	state := neonAuthOAuthClientResourceModel{
		ProjectID:    types.StringValue(els[0]),
		BranchID:     types.StringValue(els[1]),
		ClientID:     types.StringValue(els[2]),
		ClientSecret: types.StringNull(),
	}
	found, diags := r.read(ctx, &state)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.Diagnostics.AddError("OAuth client not found",
			fmt.Sprintf("Neon Auth on branch %s of project %s has no OAuth client %s.", els[1], els[0], els[2]))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// read refreshes m from Neon and reports whether the client still exists. client_secret keeps its prior value.
// While the OAuth server is off, Neon answers every client request with OAUTH_PROVIDER_NOT_ENABLED but keeps the
// clients, so m keeps its prior values and the server can be enabled again without a targeted apply. Import builds m
// without an ID, so an import while the server is off still fails.
func (r *neonAuthOAuthClientResource) read(ctx context.Context, m *neonAuthOAuthClientResourceModel) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	var client neon.NeonAuthOAuthClient
	err := projectReadiness.Do(ctx, func(context.Context) error {
		var err error
		client, err = r.client.GetNeonAuthOAuthClient(m.ProjectID.ValueString(), m.BranchID.ValueString(),
			m.ClientID.ValueString())
		return err
	}, nil)
	switch {
	case hasNeonErrorCode(err, "OAUTH_PROVIDER_NOT_ENABLED") && !m.ID.IsNull():
		diags.AddWarning("OAuth server disabled",
			fmt.Sprintf("Neon can't read OAuth client %s while the OAuth server on branch %s of project %s is off; "+
				"keeping its last known state. Enable the server with neon_auth_oauth_server to manage the client.",
				m.ClientID.ValueString(), m.BranchID.ValueString(), m.ProjectID.ValueString()))
		return true, diags
	case hasNeonErrorCode(err, "OAUTH_CLIENT_NOT_FOUND") || isNotFoundError(err):
		return false, diags
	}
	if diags.Append(newDiagnostics(err)...); diags.HasError() {
		return false, diags
	}
	setOAuthClientModel(m, client)
	return true, diags
}

func setOAuthClientModel(m *neonAuthOAuthClientResourceModel, c neon.NeonAuthOAuthClient) {
	m.ClientID = types.StringValue(c.ClientID)
	m.ID = types.StringValue(m.ProjectID.ValueString() + "/" + m.BranchID.ValueString() + "/" + c.ClientID)
	m.Type = types.StringValue(c.Type.String())
	m.Name = types.StringValue(c.Name)
	m.RedirectURIs = stringSetValue(c.RedirectURIs)
	m.Resources = stringSetValue(c.Resources)
	m.SkipConsent = types.BoolValue(c.SkipConsent)
	m.Disabled = types.BoolValue(c.Disabled)
}

func stringSetValue(values []string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elements = append(elements, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, elements)
}

func oauthClientLists(ctx context.Context, m neonAuthOAuthClientResourceModel) (redirectURIs, resources []string,
	diags diag.Diagnostics) {
	diags.Append(m.RedirectURIs.ElementsAs(ctx, &redirectURIs, false)...)
	diags.Append(m.Resources.ElementsAs(ctx, &resources, false)...)
	return redirectURIs, resources, diags
}

// hasNeonErrorCode reports whether Neon answered with code. Neon Auth's OAuth server routes leave the error code
// empty and put it in the message as code:"<code>".
func hasNeonErrorCode(err error, code string) bool {
	var apiErr neon.Error
	return errors.As(err, &apiErr) && slices.ContainsFunc(apiErr.Details, func(d neon.ErrorDetails) bool {
		return d.Code == code || strings.Contains(d.Message, `code:"`+code+`"`)
	})
}
