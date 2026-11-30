package provider

import (
	"context"
	"net/http"
	"strings"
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

func TestOrganizationDataSourceRegistered(t *testing.T) {
	var names []string
	for _, factory := range (&Provider{}).DataSources(context.Background()) {
		var metadata datasource.MetadataResponse
		factory().Metadata(context.Background(), datasource.MetadataRequest{}, &metadata)
		names = append(names, metadata.TypeName)
	}
	require.Contains(t, names, "neon_organization")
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

func TestOrganizationDataSourceReadErrors(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		body       string
		wantDetail string
	}{
		{
			name:       "not found",
			status:     http.StatusNotFound,
			body:       `{"code":"NOT_FOUND","message":"organization not found"}`,
			wantDetail: "[HTTP Code: 404][Error Code: NOT_FOUND] organization not found",
		},
		{
			name:       "not a member",
			status:     http.StatusForbidden,
			body:       `{"code":"PERMISSION_DENIED","message":"permission denied"}`,
			wantDetail: "[HTTP Code: 403][Error Code: PERMISSION_DENIED] permission denied",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := newOrganizationDataSourceWithStub(t, "org-cool-moon-12345678", tt.status, tt.body)
			resp := &datasource.ReadResponse{State: tfsdk.State{Schema: organizationTestSchema(t)}}
			d.Read(context.Background(), datasource.ReadRequest{Config: organizationReadConfig(t, "org-cool-moon-12345678")}, resp)

			require.Equal(t, 1, resp.Diagnostics.ErrorsCount())
			wantSummary, _ := describeAPIError(tt.status)
			require.Equal(t, wantSummary, resp.Diagnostics[0].Summary())
			require.True(t, strings.HasPrefix(resp.Diagnostics[0].Detail(), tt.wantDetail), resp.Diagnostics[0].Detail())
			require.True(t, resp.State.Raw.IsNull(), "failed reads must not populate state")
		})
	}
}
