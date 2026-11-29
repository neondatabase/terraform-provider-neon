package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tf "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

type anonTransport func(*http.Request) (*http.Response, error)

func (f anonTransport) Do(r *http.Request) (*http.Response, error) { return f(r) }

func anonHTTPResponse(code int, json string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(json))}
}

func TestAnonymizedBranchReplacementPlan(t *testing.T) {
	const address = "neon_anonymized_branch.test"
	branches := map[string]string{}
	sdk, err := neon.NewClient(neon.Config{Key: "fake", HTTPClient: anonTransport(func(req *http.Request) (*http.Response, error) {
		fields := strings.Split(req.URL.Path, "/")
		project := fields[4]
		switch {
		case req.Method == "POST":
			var cfg neon.BranchAnonymizedCreateRequest
			if err := json.NewDecoder(req.Body).Decode(&cfg); err != nil {
				return nil, err
			}
			parent := *cfg.BranchCreate.Branch.ParentID
			id := project + "-" + parent
			b := fmt.Sprintf(`{"branch":{"project_id":%q,"id":%q,"parent_id":%q,"name":"masked"}}`, project, id, parent)
			branches[id] = b
			return anonHTTPResponse(201, b), nil
		case req.Method == "GET" && len(fields) == 8:
			id := fields[6]
			return anonHTTPResponse(200, fmt.Sprintf(`{"project_id":%q,"branch_id":%q,"state":"future-state","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:01Z"}`, project, id)), nil
		case req.Method == "GET":
			b, ok := branches[fields[6]]
			if !ok {
				return anonHTTPResponse(404, `{"message":"not found"}`), nil
			}
			return anonHTTPResponse(200, b), nil
		case req.Method == "DELETE":
			delete(branches, fields[6])
			return anonHTTPResponse(200, `{}`), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", req.Method)
		}
	})})
	require.NoError(t, err)
	config := strings.Split(anonConfig, "\ndata ")[0]
	tf.UnitTest(t, tf.TestCase{
		ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}),
		Steps: []tf.TestStep{
			{Config: config},
			{Config: strings.Replace(config, "br-parent", "br-other", 1), ConfigPlanChecks: tf.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionReplace)}}, Check: tf.TestCheckResourceAttr(address, "branch_id", "p-br-other")},
			{Config: strings.Replace(strings.Replace(config, "br-parent", "br-other", 1), `project_id="p"`, `project_id="q"`, 1), ConfigPlanChecks: tf.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionReplace)}}, Check: tf.TestCheckResourceAttr(address, "branch_id", "q-br-other")},
			{Config: strings.Replace(strings.Replace(config, "br-parent", "br-other", 1), `project_id="p"`, `project_id="q"`, 1), ConfigPlanChecks: tf.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop)}}},
		},
	})
}

func TestAnonymizedBranchCoreRetainsFailedCreateIdentity(t *testing.T) {
	fixture := &anonFixture{}
	statusReads := 0
	sdk, err := neon.NewClient(neon.Config{Key: "fake", HTTPClient: anonTransport(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/anonymized_status") {
			statusReads++
			if statusReads == 1 {
				return anonHTTPResponse(404, `{"message":"status temporarily missing"}`), nil
			}
		}
		return fixture.Do(req)
	})})
	require.NoError(t, err)
	config := strings.Split(anonConfig, "\ndata ")[0]
	tf.UnitTest(t, tf.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []tf.TestStep{
		{Config: config, ExpectError: regexp.MustCompile("status temporarily missing")},
	}})
	require.Equal(t, 1, fixture.posts)
	require.Equal(t, 1, fixture.deletes, "Terraform cleanup must know child ID from failed create response")
}

func TestAnonymizedBranchFailurePaths(t *testing.T) {
	const branch = `{"branch":{"project_id":"p","id":"br-child","parent_id":"br-parent","name":"masked"}}`
	const validStatus = `{"project_id":"p","branch_id":"br-child","state":"future-state","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:01Z"}`
	type tc struct {
		name                string
		get, status, post   int
		mismatch, transport bool
	}
	for _, c := range []tc{
		{name: "branch missing", get: 404, status: 200, post: 200},
		{name: "status missing", get: 200, status: 404, post: 200},
		{name: "mismatched status", get: 200, status: 200, post: 200, mismatch: true},
		{name: "write transport ambiguous", get: 200, status: 200, transport: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			posts, writes := 0, 0
			sdk, err := neon.NewClient(neon.Config{Key: "fake", HTTPClient: anonTransport(func(req *http.Request) (*http.Response, error) {
				switch {
				case req.Method == "POST":
					posts++
					if c.transport {
						return nil, io.ErrUnexpectedEOF
					}
					return anonHTTPResponse(c.post, branch), nil
				case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/anonymized_status"):
					s := validStatus
					if c.mismatch {
						s = strings.Replace(s, "br-child", "br-other", 1)
					}
					return anonHTTPResponse(c.status, s), nil
				case req.Method == "GET":
					return anonHTTPResponse(c.get, branch), nil
				case req.Method == "PATCH" || req.Method == "DELETE":
					writes++
					return anonHTTPResponse(200, branch), nil
				default:
					return nil, fmt.Errorf("unexpected method %s", req.Method)
				}
			})})
			require.NoError(t, err)
			r := &anonBranchResource{sdk: sdk}
			sr := resource.SchemaResponse{}
			r.Schema(ctx, resource.SchemaRequest{}, &sr)
			m := anonBranchModel{Project: types.StringValue("p"), Branch: types.StringValue("br-child"), ID: types.StringValue("p/br-child"), Parent: types.StringValue("br-parent"), Name: types.StringValue("masked")}
			initial := tfsdk.State{Schema: sr.Schema}
			require.False(t, initial.Set(ctx, &m).HasError())
			plan := tfsdk.Plan{Schema: sr.Schema}
			planned := m
			planned.Branch = types.StringUnknown()
			planned.ID = types.StringUnknown()
			require.False(t, plan.Set(ctx, &planned).HasError())
			cr := resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: plan.Raw}}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, &cr)
			require.True(t, cr.Diagnostics.HasError())
			require.Equal(t, 1, posts)
			if c.transport {
				require.Contains(t, fmt.Sprint(cr.Diagnostics), "import")
				require.Contains(t, fmt.Sprint(cr.Diagnostics), "unexpected EOF")
				return
			}
			var out anonBranchModel
			require.False(t, cr.State.Get(ctx, &out).HasError())
			require.Equal(t, m.ID, out.ID)
			require.Equal(t, m.Branch, out.Branch)
			rr := resource.ReadResponse{State: initial}
			r.Read(ctx, resource.ReadRequest{State: initial}, &rr)
			dr := resource.DeleteResponse{State: initial}
			r.Delete(ctx, resource.DeleteRequest{State: initial}, &dr)
			if c.get == 404 {
				require.False(t, rr.Diagnostics.HasError())
				require.True(t, rr.State.Raw.IsNull())
				require.False(t, dr.Diagnostics.HasError())
			} else {
				require.True(t, rr.Diagnostics.HasError())
				require.False(t, rr.State.Raw.IsNull())
				require.True(t, dr.Diagnostics.HasError())
				ur := resource.UpdateResponse{State: initial}
				r.Update(ctx, resource.UpdateRequest{State: initial, Plan: plan}, &ur)
				require.True(t, ur.Diagnostics.HasError())
			}
			require.Zero(t, writes)
		})
	}
}

func TestAnonymizedBranchNameLength(t *testing.T) {
	for _, n := range []int{0, 1, 256, 257} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := &anonFixture{}
			sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: f})
			require.NoError(t, err)
			step := tf.TestStep{Config: strings.Replace(strings.Split(anonConfig, "\ndata ")[0], `name="masked"`, fmt.Sprintf("name=%q", strings.Repeat("x", n)), 1), PlanOnly: true, ExpectNonEmptyPlan: true}
			if n == 0 || n == 257 {
				step.ExpectError = regexp.MustCompile("character count must be between 1 and 256")
			}
			tf.UnitTest(t, tf.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []tf.TestStep{step}})
			require.Zero(t, f.posts)
		})
	}
}
