package provider

import (
	"errors"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestProjectPostgresVersionPlan(t *testing.T) {
	const address = "neon_project.probe"
	const versionError = `(?s)Invalid Attribute Value.*?\n\s*\d+:\s*pg_version\s*=.*value must be between 14 and 19`
	for _, tc := range []struct {
		name, expression string
		version          int64
		invalid          bool
	}{
		{name: "negative", expression: "-1", invalid: true},
		{name: "explicit zero", expression: "0", invalid: true},
		{name: "below minimum", expression: "13", invalid: true},
		{name: "minimum", expression: "14", version: 14},
		{name: "within range", expression: "18", version: 18},
		{name: "maximum", expression: "19", version: 19},
		{name: "above maximum", expression: "20", invalid: true},
		{name: "wraps to a valid version", expression: "274", invalid: true},
		{name: "omitted"},
		{name: "explicit null", expression: "null"},
		{name: "unknown version", expression: "terraform_data.version.output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := neon.NewClient(neon.Config{
				Key:        "unused",
				HTTPClient: &HTTPClientMock{Err: errors.New("unexpected Neon API call during plan")},
			})
			require.NoError(t, err)
			step := resource.TestStep{Config: projectPostgresVersionConfig(tc.expression), PlanOnly: true}
			if tc.invalid {
				step.ExpectError = regexp.MustCompile(versionError)
			} else {
				step.ExpectNonEmptyPlan = true
				versionPath := tfjsonpath.New("pg_version")
				checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate)}
				if tc.version == 0 {
					checks = append(checks, plancheck.ExpectUnknownValue(address, versionPath))
				} else {
					checks = append(checks, plancheck.ExpectKnownValue(address, versionPath, knownvalue.Int64Exact(tc.version)))
				}
				step.ConfigPlanChecks.PostApplyPreRefresh = checks
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}),
				Steps:                    []resource.TestStep{step},
			})
		})
	}
}

func projectPostgresVersionConfig(expression string) string {
	var dependency, version string
	if expression == "terraform_data.version.output" {
		dependency = `resource "terraform_data" "version" {
  input = 18
}
`
	}
	if expression != "" {
		version = "pg_version = " + expression
	}
	return fmt.Sprintf(`%s
resource "neon_project" "probe" {
  name      = "fixture"
  region_id = "aws-us-east-2"
  %s
}`, dependency, version)
}
