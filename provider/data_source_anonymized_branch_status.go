package provider

import (
	"context"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
	"time"
)

var _ datasource.DataSourceWithConfigure = (*anonStatusDataSource)(nil)

type anonStatusDataSource struct{ sdk *neon.Client }
type anonStatusModel struct {
	ID      types.String `tfsdk:"id"`
	Project types.String `tfsdk:"project_id"`
	Branch  types.String `tfsdk:"branch_id"`
	State   types.String `tfsdk:"state"`
	Created types.String `tfsdk:"created_at"`
	Updated types.String `tfsdk:"updated_at"`
}

func NewAnonymizedBranchStatusDataSource() datasource.DataSource { return &anonStatusDataSource{} }
func (*anonStatusDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "neon_anonymized_branch_status"
}
func (*anonStatusDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "Reads anonymization status without starting or restarting a job.", Attributes: map[string]schema.Attribute{
		"id":         schema.StringAttribute{Computed: true, Description: "Project and branch IDs separated by a slash."},
		"project_id": schema.StringAttribute{Required: true, Validators: anonIDValidators, Description: "Project ID."},
		"branch_id":  schema.StringAttribute{Required: true, Validators: anonIDValidators, Description: "Anonymized branch ID."},
		"state":      schema.StringAttribute{Computed: true, Sensitive: true, Description: "State reported by Neon. Initialized means ready for anonymization, not that masking has completed."},
		"created_at": schema.StringAttribute{Computed: true, Description: "Creation time reported by the status API."},
		"updated_at": schema.StringAttribute{Computed: true, Description: "Last status update time."}}}
}
func (d *anonStatusDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	anonConfigure(req.ProviderData, &d.sdk, &resp.Diagnostics)
}
func (d *anonStatusDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m anonStatusModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, ds := anonStatus(ctx, d.sdk, m.Project.ValueString(), m.Branch.ValueString())
	resp.Diagnostics.Append(ds...)
	if ds.HasError() {
		return
	}
	m.ID = types.StringValue(s.ProjectID + "/" + s.BranchID)
	m.State = types.StringValue(s.State)
	m.Created = types.StringValue(s.CreatedAt.UTC().Format(time.RFC3339Nano))
	m.Updated = types.StringValue(s.UpdatedAt.UTC().Format(time.RFC3339Nano))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
