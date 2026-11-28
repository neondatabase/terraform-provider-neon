package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var _ datasource.DataSource = (*organizationDataSource)(nil)
var _ datasource.DataSourceWithConfigure = (*organizationDataSource)(nil)

type organizationDataSource struct {
	client *neon.Client
}

type organizationModel struct {
	ID     types.String `tfsdk:"id"`
	Name   types.String `tfsdk:"name"`
	Handle types.String `tfsdk:"handle"`
	Plan   types.String `tfsdk:"plan"`
}

// NewOrganizationDataSource returns the read-only organization lookup.
func NewOrganizationDataSource() datasource.DataSource {
	return &organizationDataSource{}
}

func (d *organizationDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "neon_organization"
}

func (d *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a Neon organization's name, handle, and billing plan by ID.",
		Attributes: map[string]schema.Attribute{
			"id":     schema.StringAttribute{Required: true, Description: "The Neon organization ID."},
			"name":   schema.StringAttribute{Computed: true, Description: "The organization's display name."},
			"handle": schema.StringAttribute{Computed: true, Description: "The organization's URL-safe handle."},
			"plan":   schema.StringAttribute{Computed: true, Description: "The billing plan reported by Neon."},
		},
	}
}

func (d *organizationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	adapter, ok := req.ProviderData.(*providerAdapter)
	if !ok || adapter == nil || adapter.sdk == nil {
		resp.Diagnostics.AddError("SDK is not configured", "The Neon provider client is unavailable.")
		return
	}
	d.client = adapter.sdk
}

func (d *organizationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data organizationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.client == nil {
		resp.Diagnostics.AddError("SDK is not configured", "The Neon provider client is unavailable.")
		return
	}
	var org neon.Organization
	err := projectReadiness.Do(ctx, func(_ context.Context) error {
		var err error
		org, err = d.client.GetOrganization(data.ID.ValueString())
		return err
	}, nil)
	resp.Diagnostics.Append(newDiagnostics(err)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Name = types.StringValue(org.Name)
	data.Handle = types.StringValue(org.Handle)
	data.Plan = types.StringValue(org.Plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
