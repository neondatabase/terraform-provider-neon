package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var anonIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,60}$`)
var anonIDValidators = []validator.String{stringvalidator.RegexMatches(anonIDPattern, "must match ^[a-z0-9-]{1,60}$")}
var _ resource.ResourceWithImportState = (*anonBranchResource)(nil)
var _ resource.ResourceWithConfigure = (*anonBranchResource)(nil)

type anonBranchResource struct{ sdk *neon.Client }
type anonBranchModel struct {
	ID      types.String `tfsdk:"id"`
	Project types.String `tfsdk:"project_id"`
	Branch  types.String `tfsdk:"branch_id"`
	Parent  types.String `tfsdk:"parent_id"`
	Name    types.String `tfsdk:"name"`
}

func NewAnonymizedBranchResource() resource.Resource { return &anonBranchResource{} }
func (*anonBranchResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "neon_anonymized_branch"
}
func (*anonBranchResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{Description: "Creates a branch eligible for anonymization. Data is not masked by creation. Destroy deletes the branch.", Attributes: map[string]schema.Attribute{
		"id":         schema.StringAttribute{Computed: true, PlanModifiers: idPlanModifiers(), Description: "Project and branch IDs separated by a slash."},
		"project_id": schema.StringAttribute{Required: true, Validators: anonIDValidators, PlanModifiers: replace, Description: "Project ID. Changing it replaces the branch."},
		"branch_id":  schema.StringAttribute{Computed: true, PlanModifiers: idPlanModifiers(), Description: "Branch ID assigned by Neon."},
		"parent_id":  schema.StringAttribute{Required: true, Validators: anonIDValidators, PlanModifiers: replace, Description: "Parent branch ID. Changing it replaces the branch."},
		"name":       schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.UTF8LengthBetween(1, 256)}, Description: "Branch name (1–256 characters)."}}}
}
func anonConfigure(data any, sdk **neon.Client, ds *diag.Diagnostics) {
	if data == nil {
		return
	}
	a, ok := data.(*providerAdapter)
	if !ok || a == nil || a.sdk == nil {
		ds.AddError("Client not configured", "Expected a configured Neon SDK client.")
		return
	}
	*sdk = a.sdk
}
func (r *anonBranchResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	anonConfigure(req.ProviderData, &r.sdk, &resp.Diagnostics)
}
func anonStatus(ctx context.Context, sdk *neon.Client, p, b string) (neon.AnonymizedBranchStatusResponse, diag.Diagnostics) {
	var result neon.AnonymizedBranchStatusResponse
	ds := projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		result, err = sdk.GetAnonymizedBranchStatus(p, b)
		return err
	}, nil)
	if !ds.HasError() && (result.BranchID != b || result.ProjectID != p || result.State == "" || result.CreatedAt.IsZero() || result.UpdatedAt.IsZero()) {
		ds.AddError("Invalid anonymization status", "Neon returned incomplete status or a different branch identity.")
	}
	return result, ds
}
func (r *anonBranchResource) refresh(ctx context.Context, m *anonBranchModel) (bool, diag.Diagnostics) {
	p, b := m.Project.ValueString(), m.Branch.ValueString()
	var result neon.GetProjectBranchRespObj
	err := projectReadiness.Do(ctx, func(context.Context) error { var e error; result, e = r.sdk.GetProjectBranch(p, b); return e }, nil)
	if isNotFoundError(err) {
		return true, newDiagnostics(err)
	}
	if err != nil {
		return false, newDiagnostics(err)
	}
	_, ds := anonStatus(ctx, r.sdk, p, b)
	if ds.HasError() {
		return false, ds
	}
	v := result.Branch
	if v.ID != b || v.ProjectID != p || !validAnonParent(v.ParentID, b, m.Parent) {
		ds.AddError("Invalid branch identity", "Neon returned branch or parent details inconsistent with the requested identity. Check the project and branch before retrying.")
		return false, ds
	}
	m.Parent = types.StringPointerValue(v.ParentID)
	m.Name = types.StringValue(v.Name)
	m.ID = types.StringValue(p + "/" + b)
	return false, ds
}
func validAnonParent(parent *string, child string, expected types.String) bool {
	return parent != nil && anonIDPattern.MatchString(*parent) && *parent != child && (expected.IsNull() || *parent == expected.ValueString())
}

func (r *anonBranchResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m anonBranchModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p := m.Project.ValueString()
	start := false
	in := neon.BranchAnonymizedCreateRequest{StartAnonymization: &start, BranchCreate: &neon.BranchCreateRequest{Branch: &neon.BranchCreateRequestBranch{ParentID: m.Parent.ValueStringPointer(), Name: m.Name.ValueStringPointer()}}}
	var created neon.CreatedBranch
	resp.Diagnostics.Append(retryCreate(ctx, func(context.Context) error {
		var err error
		created, err = r.sdk.CreateProjectBranchAnonymized(p, in)
		var apiErr neon.Error
		if err != nil && !errors.As(err, &apiErr) {
			return fmt.Errorf("%w. Neon may have created the branch. Inspect project %q for branch %q and confirm its parent and anonymization status. If it exists, import it using %s/branch_id before retrying", err, p, m.Name.ValueString(), p)
		}
		return err
	})...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := created.Branch.ID
	if !anonIDPattern.MatchString(b) || created.Branch.ProjectID != p || !validAnonParent(created.Branch.ParentID, b, m.Parent) {
		resp.Diagnostics.AddError("Unexpected create response", fmt.Sprintf("Neon returned project %q and branch %q instead of the expected child identity. Inspect project %q before retrying. Only import the branch after confirming its identity.", created.Branch.ProjectID, b, p))
		return
	}
	m.Branch = types.StringValue(b)
	m.ID = types.StringValue(p + "/" + b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	resp.Diagnostics.Append(newDiagnostics(waitUnfinishedOperations(ctx, r.sdk, created.Operations))...)
	if !resp.Diagnostics.HasError() {
		_, ds := r.refresh(ctx, &m)
		resp.Diagnostics.Append(ds...)
		if !ds.HasError() {
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		}
	}
}
func (r *anonBranchResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m anonBranchModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	missing, ds := r.refresh(ctx, &m)
	if missing {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(ds...)
	if !ds.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *anonBranchResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old anonBranchModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, b := old.Project.ValueString(), old.Branch.ValueString()
	_, ds := r.refresh(ctx, &old)
	resp.Diagnostics.Append(ds...)
	if ds.HasError() {
		return
	}
	var out neon.BranchOperations
	resp.Diagnostics.Append(projectReadiness.Retry(ctx, func(context.Context) error {
		var err error
		out, err = r.sdk.UpdateProjectBranch(p, b, neon.BranchUpdateRequest{Branch: neon.BranchUpdateRequestBranch{Name: m.Name.ValueStringPointer()}})
		return err
	}, nil)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(newDiagnostics(waitUnfinishedOperations(ctx, r.sdk, out.Operations))...)
	if !resp.Diagnostics.HasError() {
		_, ds = r.refresh(ctx, &old)
		resp.Diagnostics.Append(ds...)
		if !ds.HasError() {
			resp.Diagnostics.Append(resp.State.Set(ctx, &old)...)
		}
	}
}
func (r *anonBranchResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m anonBranchModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	missing, ds := r.refresh(ctx, &m)
	if missing {
		return
	}
	resp.Diagnostics.Append(ds...)
	if ds.HasError() {
		return
	}
	var out neon.BranchOperations
	err := projectReadiness.Do(ctx, func(context.Context) error {
		var e error
		out, e = r.sdk.DeleteProjectBranch(m.Project.ValueString(), m.Branch.ValueString())
		return e
	}, nil)
	if isNotFoundError(err) {
		return
	}
	if err == nil {
		err = waitUnfinishedOperations(ctx, r.sdk, out.Operations)
	}
	resp.Diagnostics.Append(newDiagnostics(err)...)
}
func (r *anonBranchResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p, b, ok := strings.Cut(req.ID, "/")
	if !ok || !anonIDPattern.MatchString(p) || !anonIDPattern.MatchString(b) {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected project_id/branch_id, got %q.", req.ID))
		return
	}
	m := anonBranchModel{Project: types.StringValue(p), Branch: types.StringValue(b)}
	_, ds := r.refresh(ctx, &m)
	resp.Diagnostics.Append(ds...)
	if !ds.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
