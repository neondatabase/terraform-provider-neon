package provider

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestStorageTriggerBucketNamePlan(t *testing.T) {
	const address = "neon_trigger.probe"
	const boundsError = `(?s)Invalid bucket name length.*?\n\s*\d+:\s*bucket_name\s*=.*3 to 63 characters`
	const missingError = "When type is `storage_object_created`, `bucket_name` is required."
	for _, tc := range []struct {
		name, value, expression, triggerType, unknown, wantError string
	}{
		{name: "empty", wantError: boundsError},
		{name: "below minimum", value: "ab", wantError: boundsError},
		{name: "minimum", value: "abc"},
		{name: "maximum", value: strings.Repeat("a", 63)},
		{name: "above maximum", value: strings.Repeat("a", 64), wantError: boundsError},
		{name: "multibyte below minimum", value: "éé", wantError: boundsError},
		{name: "multibyte maximum fits the length rule", value: strings.Repeat("é", 63)},
		{name: "explicit null", expression: "null", wantError: regexp.QuoteMeta(missingError)},
		{name: "omitted", expression: "omit", wantError: regexp.QuoteMeta(missingError)},
		{name: "unknown selector", expression: "terraform_data.selector.output", unknown: "bucket_name"},
		{name: "unknown type", value: "ab", triggerType: "terraform_data.trigger_type.output", unknown: "type"},
		{name: "schedule preserves conflict diagnostic", value: "ab", triggerType: `"schedule"`, wantError: `When type is \x60schedule\x60, \x60bucket_name\x60 must not be set\.`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := neon.NewClient(neon.Config{
				Key:        "unused",
				HTTPClient: &HTTPClientMock{Err: errors.New("unexpected Neon API call during plan")},
			})
			require.NoError(t, err)
			expression := tc.expression
			if expression == "" {
				expression = strconv.Quote(tc.value)
			}
			step := resource.TestStep{
				PlanOnly: true,
				Config:   storageTriggerBucketNameConfig(tc.triggerType, expression),
			}
			if tc.wantError != "" {
				step.ExpectError = regexp.MustCompile(tc.wantError)
			} else {
				step.ExpectNonEmptyPlan = true
				checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate)}
				if tc.unknown != "" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, tfjsonpath.New(tc.unknown)))
				}
				if tc.unknown != "bucket_name" {
					checks = append(checks, plancheck.ExpectKnownValue(address, tfjsonpath.New("bucket_name"), knownvalue.StringExact(tc.value)))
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

func TestStorageTriggerBucketNameDiagnostics(t *testing.T) {
	ctx := t.Context()
	r := &neonTriggerResource{}
	var schema frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schema)
	require.Empty(t, schema.Diagnostics)

	for _, tc := range []struct {
		name    string
		config  neonTriggerResourceModel
		summary string
		detail  string
	}{
		{
			name: "schedule reports only the conflict",
			config: neonTriggerResourceModel{
				Type:       types.StringValue("schedule"),
				Cron:       types.StringValue("0 * * * *"),
				BucketName: types.StringValue("ab"),
			},
			summary: "Incompatible attribute for type",
			detail:  "When type is `schedule`, `bucket_name` must not be set.",
		},
		{
			name:    "null selector reports only the required error",
			config:  neonTriggerResourceModel{Type: types.StringValue("storage_object_created")},
			summary: "Missing required attribute",
			detail:  "When type is `storage_object_created`, `bucket_name` is required.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := tfsdk.State{Schema: schema.Schema}
			require.Empty(t, state.Set(ctx, tc.config))
			req := frameworkresource.ValidateConfigRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: state.Raw}}
			var resp frameworkresource.ValidateConfigResponse
			r.ValidateConfig(ctx, req, &resp)
			require.Equal(t, diag.Diagnostics{diag.NewAttributeErrorDiagnostic(path.Root("bucket_name"), tc.summary, tc.detail)}, resp.Diagnostics)
		})
	}
}

func storageTriggerBucketNameConfig(triggerType, expression string) string {
	if triggerType == "" {
		triggerType = `"storage_object_created"`
	}
	var settings string
	if expression != "omit" {
		settings = "bucket_name = " + expression
	}
	if triggerType == `"schedule"` {
		settings += "\n  cron = \"0 * * * *\""
	}
	return fmt.Sprintf(`resource "terraform_data" "selector" {
  input = "fixture-bucket"
}

resource "terraform_data" "trigger_type" {
  input = "storage_object_created"
}

resource "neon_trigger" "probe" {
  project_id    = "project-example"
  branch_id     = "br-example"
  name          = "fixture"
  type          = %s
  function_slug = "handler"
  %s
}`, triggerType, settings)
}
