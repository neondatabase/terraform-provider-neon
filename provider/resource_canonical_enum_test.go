package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestCanonicalEnumPlan(t *testing.T) {
	for _, target := range []struct {
		kind, attribute, defaultValue, otherValue, diagnostic string
	}{
		{
			kind:         "neon_bucket",
			attribute:    "access_level",
			defaultValue: "private",
			otherValue:   "public_read",
			diagnostic:   "Invalid bucket access level",
		},
		{
			kind:         "neon_endpoint",
			attribute:    "type",
			defaultValue: "read_write",
			otherValue:   "read_only",
			diagnostic:   `Invalid endpoint "type"`,
		},
	} {
		t.Run(target.kind, func(t *testing.T) {
			for _, tc := range []struct {
				name, expression, want string
				invalid, unknown       bool
			}{
				{
					name:       "canonical default value",
					expression: strconv.Quote(target.defaultValue),
					want:       target.defaultValue,
				},
				{
					name:       "canonical alternative",
					expression: strconv.Quote(target.otherValue),
					want:       target.otherValue,
				},
				{
					name: "omitted",
					want: target.defaultValue,
				},
				{
					name:       "explicit null",
					expression: "null",
					want:       target.defaultValue,
				},
				{
					name:       "unknown until apply",
					expression: "terraform_data.enum.output",
					unknown:    true,
				},
				{
					name:       "unsupported",
					expression: `"unsupported"`,
					invalid:    true,
				},
				{
					name:       "paired quotes",
					expression: strconv.Quote(`"` + target.defaultValue + `"`),
					invalid:    true,
				},
				{
					name:       "leading quote",
					expression: strconv.Quote(`"` + target.defaultValue),
					invalid:    true,
				},
				{
					name:       "trailing quote",
					expression: strconv.Quote(target.otherValue + `"`),
					invalid:    true,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					address := target.kind + ".probe"
					attribute := tfjsonpath.New(target.attribute)
					step := resource.TestStep{
						Config:   canonicalEnumPlanConfig(target.kind, target.attribute, tc.expression),
						PlanOnly: true,
					}
					if tc.invalid {
						step.ExpectError = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(target.diagnostic) + `.*?\n\s*\d+:\s*` + target.attribute + `\s*=`)
					} else {
						step.ExpectNonEmptyPlan = true
						checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate)}
						if tc.unknown {
							checks = append(checks, plancheck.ExpectUnknownValue(address, attribute))
						} else {
							checks = append(checks, plancheck.ExpectKnownValue(address, attribute, knownvalue.StringExact(tc.want)))
						}
						step.ConfigPlanChecks.PostApplyPreRefresh = checks
					}
					resource.UnitTest(t, resource.TestCase{
						ProtoV6ProviderFactories: newProviderFactories(),
						Steps:                    []resource.TestStep{step},
					})
				})
			}
		})
	}
}

func TestCanonicalEnumApplyRejectsDeferredQuotes(t *testing.T) {
	for _, tc := range []struct {
		kind, attribute, value, diagnostic string
	}{
		{
			kind:       "neon_bucket",
			attribute:  "access_level",
			value:      `"private"`,
			diagnostic: "Invalid bucket access level",
		},
		{
			kind:       "neon_endpoint",
			attribute:  "type",
			value:      `"read_write"`,
			diagnostic: `Invalid endpoint "type"`,
		},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			transport := &canonicalEnumApplyTransport{}
			client, err := neon.NewClient(neon.Config{Key: "unused", HTTPClient: transport})
			require.NoError(t, err)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}),
				Steps: []resource.TestStep{{
					Config:      canonicalEnumConfig(tc.kind, tc.attribute, "terraform_data.enum.output", tc.value),
					ExpectError: regexp.MustCompile(`(?s)^Error running apply:.*` + regexp.QuoteMeta(tc.diagnostic) + `.*without literal quote characters`),
				}},
			})
			require.False(t, transport.called.Load(), "quoted value reached the Neon SDK transport")
		})
	}
}

type canonicalEnumApplyTransport struct {
	called atomic.Bool
}

func (transport *canonicalEnumApplyTransport) Do(req *http.Request) (*http.Response, error) {
	transport.called.Store(true)
	return nil, fmt.Errorf("unexpected request in apply test: %s %s", req.Method, req.URL.Path)
}

func canonicalEnumPlanConfig(kind, attribute, expression string) string {
	return canonicalEnumConfig(kind, attribute, expression, "unused")
}

func canonicalEnumConfig(kind, attribute, expression, input string) string {
	assignment := ""
	if expression != "" {
		assignment = fmt.Sprintf("  %s = %s\n", attribute, expression)
	}
	return fmt.Sprintf(`provider "neon" {
  api_key = "unused"
}

resource "terraform_data" "enum" {
  input = %s
}

resource %q "probe" {
  project_id = "example"
  branch_id  = "br-example"
  name       = "probe"
%s}`, strconv.Quote(input), kind, assignment)
}
