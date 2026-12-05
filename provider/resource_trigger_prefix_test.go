package provider

import (
	"errors"
	"fmt"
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

func TestStorageTriggerPrefixPlan(t *testing.T) {
	const address = "neon_trigger.probe"
	asciiLimit := strings.Repeat("x", 1024)
	unicodeLimit := strings.Repeat("é", 512)
	for _, tc := range []struct {
		name           string
		prefix         string
		typeExpression string
		settings       string
		wantPrefix     string
		wantNullPrefix bool
		unknown        string
		invalid        bool
	}{
		{
			name:       "one byte",
			prefix:     `"x"`,
			wantPrefix: "x",
		},
		{
			name:       "ASCII byte limit",
			prefix:     strconv.Quote(asciiLimit),
			wantPrefix: asciiLimit,
		},
		{
			name:    "ASCII one byte over",
			prefix:  strconv.Quote(asciiLimit + "x"),
			invalid: true,
		},
		{
			name:       "multibyte byte limit",
			prefix:     strconv.Quote(unicodeLimit),
			wantPrefix: unicodeLimit,
		},
		{
			name:    "multibyte one byte over",
			prefix:  strconv.Quote(unicodeLimit + "x"),
			invalid: true,
		},
		{
			name:    "explicit empty",
			prefix:  `""`,
			invalid: true,
		},
		{
			name:           "omitted",
			wantNullPrefix: true,
		},
		{
			name:           "explicit null",
			prefix:         "null",
			wantNullPrefix: true,
		},
		{
			name:    "unknown prefix defers",
			prefix:  "terraform_data.prefix.output",
			unknown: "prefix",
		},
		{
			name:           "schedule doesn't validate prefix length",
			prefix:         strconv.Quote(asciiLimit + "x"),
			typeExpression: `"schedule"`,
			settings:       `cron = "0 * * * *"`,
			wantPrefix:     asciiLimit + "x",
		},
		{
			name:           "unknown type defers prefix validation",
			prefix:         strconv.Quote(asciiLimit + "x"),
			typeExpression: "terraform_data.trigger_type.output",
			settings:       `cron = "0 * * * *"`,
			unknown:        "type",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			triggerType, settings := tc.typeExpression, tc.settings
			if triggerType == "" {
				triggerType = `"storage_object_created"`
				settings = `bucket_name = "fixture-bucket"`
			}
			client, err := neon.NewClient(neon.Config{
				Key:        "unused",
				HTTPClient: &HTTPClientMock{Err: errors.New("unexpected Neon API call during plan")},
			})
			require.NoError(t, err)
			step := resource.TestStep{
				Config:   storageTriggerPrefixConfig(triggerType, settings, tc.prefix),
				PlanOnly: true,
			}
			if tc.invalid {
				step.ExpectError = regexp.MustCompile(`(?s)Invalid object-key prefix length.*?\n\s*\d+:\s*prefix\s*=.*1 to 1024 UTF-8 bytes`)
			} else {
				step.ExpectNonEmptyPlan = true
				checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate)}
				if tc.unknown != "" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, tfjsonpath.New(tc.unknown)))
				}
				if tc.wantNullPrefix {
					checks = append(checks, plancheck.ExpectKnownValue(address, tfjsonpath.New("prefix"), knownvalue.Null()))
				} else if tc.wantPrefix != "" {
					checks = append(checks, plancheck.ExpectKnownValue(address, tfjsonpath.New("prefix"), knownvalue.StringExact(tc.wantPrefix)))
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

func storageTriggerPrefixConfig(triggerType, settings, prefix string) string {
	if prefix != "" {
		settings += "\n  prefix = " + prefix
	}
	return fmt.Sprintf(`resource "terraform_data" "prefix" {
  input = "fixture/"
}

resource "terraform_data" "trigger_type" {
  input = "schedule"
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
