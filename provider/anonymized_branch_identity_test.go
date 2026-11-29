package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tf "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestAnonymizedBranchRefusesConflictingCreateParent(t *testing.T) {
	f := &anonFixture{}
	sdk, err := neon.NewClient(neon.Config{Key: "fake", HTTPClient: anonTransport(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == "POST":
			f.posts++
			return anonHTTPResponse(201, `{"branch":{"project_id":"p","id":"br-child","parent_id":"br-someone-else","name":"masked"}}`), nil
		case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/br-child"):
			return anonHTTPResponse(200, `{"branch":{"project_id":"p","id":"br-child","parent_id":"br-someone-else","name":"masked"}}`), nil
		default:
			return f.Do(req)
		}
	})})
	require.NoError(t, err)
	tf.UnitTest(t, tf.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []tf.TestStep{{Config: strings.Split(anonConfig, "\ndata ")[0], ExpectError: regexp.MustCompile("Unexpected create response")}}})
	require.Equal(t, 1, f.posts)
	require.Zero(t, f.deletes)
}

func TestAnonymizedBranchContradictoryRead(t *testing.T) {
	for _, tc := range []struct{ name, id, parent string }{
		{"wrong child", "br-other", "br-parent"}, {"empty parent", "br-child", ""}, {"invalid parent", "br-child", "bad/id"}, {"self parent", "br-child", "br-child"}, {"unexpected parent", "br-child", "br-other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: anonTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet {
					writes++
				}
				if strings.HasSuffix(req.URL.Path, "/anonymized_status") {
					return anonHTTPResponse(200, `{"project_id":"p","branch_id":"br-child","state":"initialized","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:01Z"}`), nil
				}
				return anonHTTPResponse(200, fmt.Sprintf(`{"branch":{"project_id":"p","id":%q,"parent_id":%q,"name":"masked"}}`, tc.id, tc.parent)), nil
			})})
			require.NoError(t, err)
			r := anonBranchResource{sdk: sdk}
			ctx := context.Background()
			var schema resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schema)
			m := anonBranchModel{Project: types.StringValue("p"), Branch: types.StringValue("br-child"), Parent: types.StringValue("br-parent"), ID: types.StringValue("p/br-child"), Name: types.StringValue("masked")}
			state := tfsdk.State{Schema: schema.Schema}
			require.False(t, state.Set(ctx, &m).HasError())
			plan := tfsdk.Plan{Schema: schema.Schema}
			m.Name = types.StringValue("renamed")
			require.False(t, plan.Set(ctx, &m).HasError())
			read := resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, &read)
			update := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{State: state, Plan: plan}, &update)
			del := resource.DeleteResponse{State: state}
			r.Delete(ctx, resource.DeleteRequest{State: state}, &del)
			require.Zero(t, writes)
			require.True(t, read.Diagnostics.HasError())
			require.True(t, update.Diagnostics.HasError())
			require.True(t, del.Diagnostics.HasError())
			require.True(t, state.Raw.Equal(read.State.Raw))
		})
	}
}
