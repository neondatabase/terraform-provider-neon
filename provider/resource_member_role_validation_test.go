package provider

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

const memberRoleFixtureID = "28012f1d-fe85-4d69-be44-79f561ce10f6"

func TestMemberRolePlan(t *testing.T) {
	for _, scope := range []struct {
		kind     string
		idAttr   string
		id       string
		label    string
		accepted []string
	}{
		{
			kind:     "neon_org_member_role",
			idAttr:   "org_id",
			id:       "org-example",
			label:    "organization",
			accepted: []string{"admin", "collaborator", "editor", "member", "viewer"},
		},
		{
			kind:     "neon_project_member_role",
			idAttr:   "project_id",
			id:       "example",
			label:    "project",
			accepted: []string{"admin", "editor", "viewer"},
		},
	} {
		t.Run(scope.kind, func(t *testing.T) {
			address := scope.kind + ".probe"
			diagnostic := `(?s)Invalid ` + scope.label + ` member role.*?\n\s*\d+:\s*role\s*=`
			for _, role := range scope.accepted {
				t.Run("canonical "+role, func(t *testing.T) {
					step := memberRolePlanStep(scope.kind, scope.idAttr, scope.id, strconv.Quote(role))
					step.ExpectNonEmptyPlan = true
					step.ConfigPlanChecks.PostApplyPreRefresh = []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
						plancheck.ExpectKnownValue(address, tfjsonpath.New("role"), knownvalue.StringExact(role)),
					}
					testMemberRolePlan(t, step, false)
				})
			}
			for _, tc := range []struct {
				name  string
				value string
			}{
				{
					name:  "paired quotes",
					value: `"editor"`,
				},
				{
					name:  "leading quote",
					value: `"editor`,
				},
				{
					name:  "trailing quote",
					value: `editor"`,
				},
				{
					name:  "unsupported",
					value: "unrecognized",
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					step := memberRolePlanStep(scope.kind, scope.idAttr, scope.id, strconv.Quote(tc.value))
					step.ExpectError = regexp.MustCompile(diagnostic)
					testMemberRolePlan(t, step, false)
				})
			}
			t.Run("null is still required", func(t *testing.T) {
				step := memberRolePlanStep(scope.kind, scope.idAttr, scope.id, "null")
				step.ExpectError = regexp.MustCompile(`(?s)Missing Configuration for Required Attribute.*?\n\s*\d+:\s*role\s*=\s*null`)
				testMemberRolePlan(t, step, false)
			})
			t.Run("unknown until apply", func(t *testing.T) {
				step := memberRolePlanStep(scope.kind, scope.idAttr, scope.id, "terraform_data.role.output")
				step.ExpectNonEmptyPlan = true
				step.ConfigPlanChecks.PostApplyPreRefresh = []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("role")),
				}
				testMemberRolePlan(t, step, false)
			})
		})
	}
}

func TestProjectMemberRoleInheritedAdminPlan(t *testing.T) {
	for _, tc := range []struct {
		name string
		role string
		err  string
	}{
		{
			name: "canonical admin",
			role: "admin",
		},
		{
			name: "quoted admin is rejected at role",
			role: `"admin"`,
			err:  `(?s)Invalid project member role.*?\n\s*\d+:\s*role\s*=`,
		},
		{
			name: "canonical viewer still triggers inheritance guard",
			role: "viewer",
			err:  "cannot set project-level role",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := memberRolePlanStep("neon_project_member_role", "project_id", "example", strconv.Quote(tc.role))
			if tc.err == "" {
				step.ExpectNonEmptyPlan = true
				step.ConfigPlanChecks.PostApplyPreRefresh = []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("neon_project_member_role.probe", plancheck.ResourceActionCreate),
					plancheck.ExpectKnownValue("neon_project_member_role.probe", tfjsonpath.New("role"), knownvalue.StringExact("admin")),
				}
			} else {
				step.ExpectError = regexp.MustCompile(tc.err)
			}
			testMemberRolePlan(t, step, true)
		})
	}
}

func memberRolePlanStep(kind, idAttr, id, role string) resource.TestStep {
	return resource.TestStep{
		Config: fmt.Sprintf(`resource "terraform_data" "role" {
  input = "editor"
}

resource %q "probe" {
  %s = %q
  member_id = %q
  role = %s
}`, kind, idAttr, id, memberRoleFixtureID, role),
		PlanOnly: true,
	}
}

func testMemberRolePlan(t *testing.T, step resource.TestStep, inherited bool) {
	t.Helper()
	client, err := neon.NewClient(neon.Config{
		Key:        "unused",
		HTTPClient: memberRolePlanTransport{inherited: inherited},
	})
	require.NoError(t, err)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}),
		Steps:                    []resource.TestStep{step},
	})
}

type memberRolePlanTransport struct {
	inherited bool
}

func (fixture memberRolePlanTransport) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.Path != "/api/v2/projects/example/members" {
		return nil, fmt.Errorf("unexpected member fixture request: %s %s", req.Method, req.URL.Path)
	}
	member := `{"member_id":%q,"org_role":"collaborator","project_role":"viewer"}`
	if fixture.inherited {
		member = `{"member_id":%q,"org_role":"admin","grant_source":"org_role_default","org_default_project_permission":"ADMIN"}`
	}
	body := fmt.Sprintf(`{"project_members":[`+member+`]}`, memberRoleFixtureID)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}
