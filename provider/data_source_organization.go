package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
)

var _ datasource.DataSource = (*neonOrganizationDataSource)(nil)
var _ datasource.DataSourceWithConfigure = (*neonOrganizationDataSource)(nil)

type neonOrganizationDataSource struct {
	client *neon.Client
}

type neonOrganizationDataSourceModel struct {
	ID     types.String `tfsdk:"id"`
	Name   types.String `tfsdk:"name"`
	Handle types.String `tfsdk:"handle"`
	Plan   types.String `tfsdk:"plan"`
}

func NewOrganizationDataSource() datasource.DataSource {
	return &neonOrganizationDataSource{}
}

func (d *neonOrganizationDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "neon_organization"
}

func (d *neonOrganizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a Neon organization by ID.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Required:    true,
				Description: "The Neon organization ID, for example `org-cool-moon-12345678`.",
			},
			"name": schema.StringAttribute{
				Computed:    true,
				Description: "The organization's display name.",
			},
			"handle": schema.StringAttribute{
				Computed:    true,
				Description: "The URL-safe identifier of the organization, distinct from its display name.",
			},
			"plan": schema.StringAttribute{
				Computed:    true,
				Description: "The organization's billing plan as Neon reports it, for example `free`, `launch`, or `scale`.",
			},
		},
	}
}

func (d *neonOrganizationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*providerAdapter)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			"Expected *providerAdapter, got an unexpected type.",
		)
		return
	}
	if client.sdk == nil {
		resp.Diagnostics.AddError("SDK is not configured", "")
		return
	}
	d.client = client.sdk
}

func (d *neonOrganizationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data neonOrganizationDataSourceModel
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

	data.ID = types.StringValue(org.ID)
	data.Name = types.StringValue(org.Name)
	data.Handle = types.StringValue(org.Handle)
	data.Plan = types.StringValue(org.Plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
