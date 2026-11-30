package provider

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/require"
)

func organizationTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp datasource.SchemaResponse
	NewOrganizationDataSource().Schema(context.Background(), datasource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	return resp.Schema
}

func organizationReadConfig(t *testing.T, orgID string) tfsdk.Config {
	t.Helper()
	s := organizationTestSchema(t)
	return tfsdk.Config{
		Schema: s,
		Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), map[string]tftypes.Value{
			"id":     tftypes.NewValue(tftypes.String, orgID),
			"name":   tftypes.NewValue(tftypes.String, nil),
			"handle": tftypes.NewValue(tftypes.String, nil),
			"plan":   tftypes.NewValue(tftypes.String, nil),
		}),
	}
}

func newOrganizationDataSourceWithStub(t *testing.T, orgID string, status int, body string) *neonOrganizationDataSource {
	t.Helper()
	client := newBranchDataSourceTestClient(t, "/api/v2/organizations/"+orgID, status, body)
	d := NewOrganizationDataSource().(*neonOrganizationDataSource)
	var resp datasource.ConfigureResponse
	d.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: &providerAdapter{sdk: client}}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	return d
}

func TestOrganizationDataSourceReadSuccess(t *testing.T) {
	d := newOrganizationDataSourceWithStub(t, "org-cool-moon-12345678", http.StatusOK, `{
		"id": "org-cool-moon-12345678",
		"name": "Cool Moon",
		"handle": "cool-moon",
		"plan": "scale",
		"managed_by": "console",
		"created_at": "2026-01-02T03:04:05Z",
		"updated_at": "2026-01-02T03:04:05Z"
	}`)

	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: organizationTestSchema(t)}}
	d.Read(context.Background(), datasource.ReadRequest{Config: organizationReadConfig(t, "org-cool-moon-12345678")}, resp)

	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got neonOrganizationDataSourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	require.Equal(t, "org-cool-moon-12345678", got.ID.ValueString())
	require.Equal(t, "Cool Moon", got.Name.ValueString())
	require.Equal(t, "cool-moon", got.Handle.ValueString())
	require.Equal(t, "scale", got.Plan.ValueString())
}

func TestOrganizationDataSourceReadNotAMember(t *testing.T) {
	// Neon answers 404 with no error code for an organization the API key isn't a member of, including one that
	// doesn't exist.
	d := newOrganizationDataSourceWithStub(t, "org-cool-moon-12345678", http.StatusNotFound,
		`{"message":"not an organization member; user_id:\"u-1\", org_id:\"org-cool-moon-12345678\""}`)
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: organizationTestSchema(t)}}
	d.Read(context.Background(), datasource.ReadRequest{Config: organizationReadConfig(t, "org-cool-moon-12345678")}, resp)

	require.Equal(t, 1, resp.Diagnostics.ErrorsCount())
	wantSummary, _ := describeAPIError(http.StatusNotFound)
	require.Equal(t, wantSummary, resp.Diagnostics[0].Summary())
	require.Contains(t, resp.Diagnostics[0].Detail(), "not an organization member")
	require.True(t, resp.State.Raw.IsNull(), "failed reads must not populate state")
}
