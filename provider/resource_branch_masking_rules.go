package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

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

var _ resource.ResourceWithImportState = (*branchMaskingRules)(nil)
var _ resource.ResourceWithConfigure = (*branchMaskingRules)(nil)
var maskingWrites sync.Map
var maskingScopePattern = regexp.MustCompile("^[a-z0-9-]{1,60}$")

func acquireMaskingWrite(ctx context.Context, scope string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		done := make(chan struct{})
		old, loaded := maskingWrites.LoadOrStore(scope, done)
		if !loaded {
			return func() { maskingWrites.CompareAndDelete(scope, done); close(done) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-old.(chan struct{}):
		}
	}
}
func (m maskingModel) validateScope() error {
	if !maskingScopePattern.MatchString(m.ProjectID.ValueString()) || !maskingScopePattern.MatchString(m.BranchID.ValueString()) {
		return fmt.Errorf("project_id and branch_id must match %s", maskingScopePattern)
	}
	return nil
}
func validateMaskingResponse(rows []neon.MaskingRule) error {
	if rows == nil {
		return fmt.Errorf("missing required masking_rules array")
	}
	for i, row := range rows {
		if row.DatabaseName == "" || row.SchemaName == "" || row.TableName == "" || row.ColumnName == "" {
			return fmt.Errorf("masking rule %d has a missing or empty required identifier", i)
		}
	}
	return nil
}

type branchMaskingRules struct{ client *neon.Client }
type maskingModel struct {
	ID        types.String       `tfsdk:"id"`
	ProjectID types.String       `tfsdk:"project_id"`
	BranchID  types.String       `tfsdk:"branch_id"`
	Rules     []maskingRuleModel `tfsdk:"rules"`
}
type maskingRuleModel struct {
	Database types.String `tfsdk:"database_name"`
	Schema   types.String `tfsdk:"schema_name"`
	Table    types.String `tfsdk:"table_name"`
	Column   types.String `tfsdk:"column_name"`
	Function types.String `tfsdk:"masking_function"`
	Value    types.String `tfsdk:"masking_value"`
}

func newBranchMaskingRules() resource.Resource { return &branchMaskingRules{} }
func (*branchMaskingRules) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "neon_branch_masking_rules"
}
func (*branchMaskingRules) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	scopeValidators := []validator.String{stringvalidator.RegexMatches(maskingScopePattern, "must match ^[a-z0-9-]{1,60}$")}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{Description: "Manages the complete masking rule set for one anonymized branch using Neon's Beta API. Removing this resource leaves the rules on Neon.", Attributes: map[string]schema.Attribute{
		"id":         schema.StringAttribute{Computed: true, PlanModifiers: idPlanModifiers(), Description: "The project ID and branch ID separated by a slash."},
		"project_id": schema.StringAttribute{Required: true, Validators: scopeValidators, PlanModifiers: replace, Description: "The project ID. Changing it leaves the old branch's rules intact."},
		"branch_id":  schema.StringAttribute{Required: true, Validators: scopeValidators, PlanModifiers: replace, Description: "The branch ID. Changing it leaves the old branch's rules intact."},
		"rules": schema.SetNestedAttribute{Required: true, Sensitive: true, Description: "All masking rules on the branch. Apply an empty set to clear them. Terraform stores these sensitive values in state.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"database_name":    schema.StringAttribute{Required: true, Description: "Database containing the column."},
			"schema_name":      schema.StringAttribute{Required: true, Description: "Schema containing the table."},
			"table_name":       schema.StringAttribute{Required: true, Description: "Table containing the column."},
			"column_name":      schema.StringAttribute{Required: true, Description: "Column to mask."},
			"masking_function": schema.StringAttribute{Optional: true, Description: "PostgreSQL Anonymizer masking function."},
			"masking_value":    schema.StringAttribute{Optional: true, Description: "Literal masking value."},
		}},
		},
	},
	}
}
func (r *branchMaskingRules) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	a, ok := req.ProviderData.(*providerAdapter)
	if !ok || a == nil || a.sdk == nil {
		resp.Diagnostics.AddError("Client not configured", "Expected a configured Neon SDK client.")
		return
	}
	r.client = a.sdk
}
func (m *maskingModel) id() string { return m.ProjectID.ValueString() + "/" + m.BranchID.ValueString() }
func (m *maskingModel) load(rows []neon.MaskingRule) {
	m.ID = types.StringValue(m.id())
	m.Rules = make([]maskingRuleModel, 0, len(rows))
	for _, v := range rows {
		m.Rules = append(m.Rules, maskingRuleModel{Database: types.StringValue(v.DatabaseName), Schema: types.StringValue(v.SchemaName), Table: types.StringValue(v.TableName), Column: types.StringValue(v.ColumnName), Function: types.StringPointerValue(v.MaskingFunction), Value: types.StringPointerValue(v.MaskingValue)})
	}
}
func (r *branchMaskingRules) get(ctx context.Context, m maskingModel) (neon.MaskingRulesResponse, error) {
	var result neon.MaskingRulesResponse
	if err := m.validateScope(); err != nil {
		return result, err
	}
	err := projectReadiness.Do(ctx, func(context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var e error
		result, e = r.client.GetMaskingRules(m.ProjectID.ValueString(), m.BranchID.ValueString())
		return e
	}, nil)
	if err == nil {
		err = validateMaskingResponse(result.MaskingRules)
	}
	return result, err
}
func (r *branchMaskingRules) apply(ctx context.Context, m *maskingModel, creating bool) diag.Diagnostics {
	if err := m.validateScope(); err != nil {
		return newDiagnostics(err)
	}
	if m.Rules == nil {
		return newDiagnostics(fmt.Errorf("rules must be known before replacing the set"))
	}
	rows := make([]neon.MaskingRule, 0, len(m.Rules))
	for _, v := range m.Rules {
		if v.Database.IsUnknown() || v.Schema.IsUnknown() || v.Table.IsUnknown() || v.Column.IsUnknown() || v.Function.IsUnknown() || v.Value.IsUnknown() {
			return newDiagnostics(fmt.Errorf("all masking rule fields must be known before replacing the set"))
		}
		rows = append(rows, neon.MaskingRule{DatabaseName: v.Database.ValueString(), SchemaName: v.Schema.ValueString(), TableName: v.Table.ValueString(), ColumnName: v.Column.ValueString(), MaskingFunction: v.Function.ValueStringPointer(), MaskingValue: v.Value.ValueStringPointer()})
	}
	if err := validateMaskingResponse(rows); err != nil {
		return newDiagnostics(err)
	}
	if err := ctx.Err(); err != nil {
		return newDiagnostics(err)
	}
	var result neon.MaskingRulesResponse
	attempted := false
	ambiguous := false
	err := creation.Do(ctx, func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if creating && attempted {
			current, err := r.get(ctx, *m)
			if err != nil {
				return fmt.Errorf("recheck branch ownership: %w", err)
			}
			if len(current.MaskingRules) > 0 {
				return fmt.Errorf("branch already has masking rules: import %s before managing them", m.id())
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		attempted = true
		var err error
		result, err = r.client.UpdateMaskingRules(m.ProjectID.ValueString(), m.BranchID.ValueString(), neon.MaskingRulesUpdateRequest{MaskingRules: rows})
		if err != nil {
			var apiErr neon.Error
			ambiguous = !errors.As(err, &apiErr) || apiErr.HTTPCode >= http.StatusInternalServerError
		}
		return err
	}, nil)
	if err == nil {
		err = validateMaskingResponse(result.MaskingRules)
		ambiguous = err != nil
	}
	ds := newDiagnostics(err)
	if ambiguous {
		hint := "Inspect the branch before retrying."
		if creating {
			hint = fmt.Sprintf("Inspect the branch and import %s if the rules were applied.", m.id())
		}
		ds.AddWarning("Neon may have applied the change", hint)
	}
	if !ds.HasError() {
		m.load(result.MaskingRules)
	}
	return ds
}
func (r *branchMaskingRules) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m maskingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock, err := acquireMaskingWrite(ctx, m.id())
	if err != nil {
		resp.Diagnostics.Append(newDiagnostics(err)...)
		return
	}
	defer unlock()
	current, err := r.get(ctx, m)
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(current.MaskingRules) > 0 {
		resp.Diagnostics.AddError("Branch already has masking rules", fmt.Sprintf("Import %s before managing its existing masking rules.", m.id()))
		return
	}
	if m.Rules == nil {
		resp.Diagnostics.AddError("Missing rules", "Set rules explicitly; use an empty set to manage no rules.")
		return
	}
	if len(m.Rules) > 0 {
		resp.Diagnostics.Append(r.apply(ctx, &m, true)...)
	} else {
		m.load(current.MaskingRules)
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *branchMaskingRules) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m maskingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rows, err := r.get(ctx, m)
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if !resp.Diagnostics.HasError() {
		m.load(rows.MaskingRules)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (r *branchMaskingRules) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m maskingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock, err := acquireMaskingWrite(ctx, m.id())
	if err != nil {
		resp.Diagnostics.Append(newDiagnostics(err)...)
		return
	}
	defer unlock()
	resp.Diagnostics.Append(r.apply(ctx, &m, false)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
func (*branchMaskingRules) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
func (r *branchMaskingRules) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p, b, ok := strings.Cut(req.ID, "/")
	if !ok || p == "" || b == "" || strings.Contains(b, "/") {
		resp.Diagnostics.AddError("Invalid import ID", "Use project_id/branch_id.")
		return
	}
	m := maskingModel{ProjectID: types.StringValue(p), BranchID: types.StringValue(b)}
	rows, err := r.get(ctx, m)
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if !resp.Diagnostics.HasError() {
		m.load(rows.MaskingRules)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}
