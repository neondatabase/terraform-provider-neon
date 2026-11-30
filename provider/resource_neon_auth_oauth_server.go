package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var (
	_ resource.ResourceWithConfigure   = (*neonAuthOAuthServerResource)(nil)
	_ resource.ResourceWithImportState = (*neonAuthOAuthServerResource)(nil)
)

type neonAuthOAuthServerResource struct {
	client *neon.Client
}

type neonAuthOAuthServerResourceModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	BranchID    types.String `tfsdk:"branch_id"`
	LoginPage   types.String `tfsdk:"login_page"`
	ConsentPage types.String `tfsdk:"consent_page"`
	Resources   types.Set    `tfsdk:"resources"`
}

func NewNeonAuthOAuthServerResource() resource.Resource {
	return &neonAuthOAuthServerResource{}
}

func (r *neonAuthOAuthServerResource) Metadata(_ context.Context, _ resource.MetadataRequest,
	resp *resource.MetadataResponse) {
	resp.TypeName = "neon_auth_oauth_server"
}

func (r *neonAuthOAuthServerResource) Schema(_ context.Context, _ resource.SchemaRequest,
	resp *resource.SchemaResponse) {
	requiresReplace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Turns Neon Auth on a branch into an OAuth 2.1 authorization server for your own apps, which " +
			"`neon_auth_oauth_client` registers clients with. Requires `neon_auth` on the branch, and the origins of " +
			"`login_page` and `consent_page` as `neon_auth_trusted_domain`s. Destroying it disables the server.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "`<project_id>/<branch_id>`.",
				PlanModifiers: idPlanModifiers(),
			},
			"project_id": schema.StringAttribute{
				Required: true, Description: "Project ID.", PlanModifiers: requiresReplace,
			},
			"branch_id": schema.StringAttribute{
				Required: true, Description: "Branch ID.", PlanModifiers: requiresReplace,
			},
			"login_page": schema.StringAttribute{
				Required:    true,
				Description: "URL of the page that authorization requests redirect to for sign-in.",
			},
			"consent_page": schema.StringAttribute{
				Required:    true,
				Description: "URL of the page that authorization requests redirect to for consent.",
			},
			"resources": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Absolute URLs of the protected resources that clients can be linked to. Issued access " +
					"tokens carry the resource as their audience. Removing a resource unlinks it from every client.",
			},
		},
	}
}

func (r *neonAuthOAuthServerResource) Configure(_ context.Context, req resource.ConfigureRequest,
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

func (r *neonAuthOAuthServerResource) Create(ctx context.Context, req resource.CreateRequest,
	resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var plan neonAuthOAuthServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, branchID := plan.ProjectID.ValueString(), plan.BranchID.ValueString()

	defer lockNeonAuthWrites(projectID, branchID)()
	existing, diags := r.get(ctx, projectID, branchID)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if existing != nil && existing.Enabled {
		resp.Diagnostics.AddError("OAuth server already enabled",
			fmt.Sprintf("Neon Auth on branch %s of project %s already acts as an OAuth server. Import it to manage it "+
				"with Terraform: terraform import <address> %q", branchID, projectID, neonAuthID(projectID, branchID)))
		return
	}
	enabled := true
	configured, diags := r.write(ctx, plan, &enabled)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	setOAuthServerModel(&plan, configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *neonAuthOAuthServerResource) Read(ctx context.Context, req resource.ReadRequest,
	resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var state neonAuthOAuthServerResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	existing, diags := r.get(ctx, state.ProjectID.ValueString(), state.BranchID.ValueString())
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if existing == nil || !existing.Enabled {
		resp.Diagnostics.AddWarning("OAuth server disabled",
			fmt.Sprintf("Neon Auth on branch %s of project %s no longer acts as an OAuth server; removing it from the state.",
				state.BranchID.ValueString(), state.ProjectID.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}
	setOAuthServerModel(&state, *existing)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *neonAuthOAuthServerResource) Update(ctx context.Context, req resource.UpdateRequest,
	resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var plan neonAuthOAuthServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	defer lockNeonAuthWrites(plan.ProjectID.ValueString(), plan.BranchID.ValueString())()
	configured, diags := r.write(ctx, plan, nil)
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	setOAuthServerModel(&plan, configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *neonAuthOAuthServerResource) Delete(ctx context.Context, req resource.DeleteRequest,
	resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	var state neonAuthOAuthServerResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, branchID := state.ProjectID.ValueString(), state.BranchID.ValueString()
	defer lockNeonAuthWrites(projectID, branchID)()
	disabled := false
	resp.Diagnostics.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		_, err := r.client.UpdateNeonAuthOAuthProviderPlugin(projectID, branchID,
			neon.NeonAuthOAuthProviderConfigUpdate{Enabled: &disabled})
		return err
	}, map[int]func(context.Context) error{
		http.StatusNotFound: func(context.Context) error { return nil },
	})...)
}

func (r *neonAuthOAuthServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	els := strings.Split(req.ID, "/")
	if len(els) != 2 || els[0] == "" || els[1] == "" {
		resp.Diagnostics.AddError("Invalid OAuth Server Import ID", "Expected <project_id>/<branch_id>.")
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Client Not Configured", "The Neon provider client is not configured.")
		return
	}
	existing, diags := r.get(ctx, els[0], els[1])
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if existing == nil || !existing.Enabled {
		resp.Diagnostics.AddError("OAuth server not enabled",
			fmt.Sprintf("Neon Auth on branch %s of project %s doesn't act as an OAuth server.", els[1], els[0]))
		return
	}
	state := neonAuthOAuthServerResourceModel{ProjectID: types.StringValue(els[0]), BranchID: types.StringValue(els[1])}
	setOAuthServerModel(&state, *existing)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// get returns the branch's OAuth server configuration, or nil when the branch has no Neon Auth.
func (r *neonAuthOAuthServerResource) get(ctx context.Context, projectID, branchID string) (
	*neon.NeonAuthOAuthProviderConfig, diag.Diagnostics) {
	var cfg *neon.NeonAuthOAuthProviderConfig
	diags := projectReadiness.Retry(ctx, func(context.Context) error {
		got, err := r.client.GetNeonAuthOAuthProviderPlugin(projectID, branchID)
		cfg = &got
		return err
	}, map[int]func(context.Context) error{
		http.StatusNotFound: func(context.Context) error {
			cfg = nil
			return nil
		},
	})
	return cfg, diags
}

func (r *neonAuthOAuthServerResource) write(ctx context.Context, plan neonAuthOAuthServerResourceModel,
	enabled *bool) (neon.NeonAuthOAuthProviderConfig, diag.Diagnostics) {
	var identifiers []string
	diags := plan.Resources.ElementsAs(ctx, &identifiers, false)
	if diags.HasError() {
		return neon.NeonAuthOAuthProviderConfig{}, diags
	}
	resources := make([]neon.NeonAuthOAuthProviderResource, 0, len(identifiers))
	for _, identifier := range identifiers {
		resources = append(resources, neon.NeonAuthOAuthProviderResource{Identifier: identifier})
	}
	var configured neon.NeonAuthOAuthProviderConfig
	diags.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		configured, err = r.client.UpdateNeonAuthOAuthProviderPlugin(plan.ProjectID.ValueString(),
			plan.BranchID.ValueString(), neon.NeonAuthOAuthProviderConfigUpdate{
				Enabled:     enabled,
				LoginPage:   plan.LoginPage.ValueStringPointer(),
				ConsentPage: plan.ConsentPage.ValueStringPointer(),
				Resources:   resources,
			})
		return err
	}, nil)...)
	return configured, diags
}

func setOAuthServerModel(m *neonAuthOAuthServerResourceModel, cfg neon.NeonAuthOAuthProviderConfig) {
	m.ID = types.StringValue(neonAuthID(m.ProjectID.ValueString(), m.BranchID.ValueString()))
	m.LoginPage = types.StringPointerValue(cfg.LoginPage)
	m.ConsentPage = types.StringPointerValue(cfg.ConsentPage)
	identifiers := make([]string, 0, len(cfg.Resources))
	for _, resource := range cfg.Resources {
		identifiers = append(identifiers, resource.Identifier)
	}
	m.Resources = stringSetValue(identifiers)
}
