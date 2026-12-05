package provider

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestProjectQuotaPlan(t *testing.T) {
	const address = "neon_project.probe"
	fields := []string{"active_time_seconds", "compute_time_seconds", "data_transfer_bytes", "logical_size_bytes", "written_data_bytes"}
	zeros := make(map[string]int64, len(fields))
	var zeroConfig strings.Builder

	type quotaCase struct {
		name, config, invalid, unknown string
		known                          map[string]int64
	}
	var cases []quotaCase
	for _, field := range fields {
		cases = append(cases, quotaCase{
			name:    "negative " + field,
			config:  fmt.Sprintf("quota = { %s = -1 }", field),
			invalid: field,
		})
		zeros[field] = 0
		fmt.Fprintf(&zeroConfig, "    %s = 0\n", field)
	}
	cases = append(cases,
		quotaCase{
			name:    "known negative next to unknown",
			config:  "quota = { logical_size_bytes = -1, written_data_bytes = terraform_data.quota.output }",
			invalid: "logical_size_bytes",
		},
		quotaCase{
			name:    "known zero next to the same unknown",
			config:  "quota = { logical_size_bytes = 0, written_data_bytes = terraform_data.quota.output }",
			unknown: "written_data_bytes",
			known:   map[string]int64{"logical_size_bytes": 0},
		},
		quotaCase{
			name:   "explicit zero stays zero",
			config: "quota = {\n" + zeroConfig.String() + "  }",
			known:  zeros,
		},
		quotaCase{
			name:   "positive value",
			config: "quota = { data_transfer_bytes = 1 }",
			known:  map[string]int64{"data_transfer_bytes": 1},
		},
		quotaCase{name: "omitted"},
		quotaCase{
			name:   "null quota",
			config: "quota = null",
		},
		quotaCase{
			name:    "null child",
			config:  "quota = { logical_size_bytes = null }",
			unknown: "logical_size_bytes",
		},
		quotaCase{
			name:    "unknown child",
			config:  "quota = { logical_size_bytes = terraform_data.quota.output, written_data_bytes = 0 }",
			unknown: "logical_size_bytes",
			known:   map[string]int64{"written_data_bytes": 0},
		},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, err := neon.NewClient(neon.Config{
				Key:        "unused",
				HTTPClient: &HTTPClientMock{Err: errors.New("unexpected Neon API call during plan")},
			})
			require.NoError(t, err)
			step := resource.TestStep{Config: projectQuotaPlanConfig(tc.config), PlanOnly: true}
			if tc.invalid != "" {
				step.ExpectError = regexp.MustCompile(`(?s)Invalid Attribute Value.*Attribute quota\.` + regexp.QuoteMeta(tc.invalid) + `\s+value must be at least 0`)
			} else {
				step.ExpectNonEmptyPlan = true
				quota := tfjsonpath.New("quota")
				checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate)}
				for field, value := range tc.known {
					checks = append(checks, plancheck.ExpectKnownValue(address, quota.AtMapKey(field), knownvalue.Int64Exact(value)))
				}
				if tc.unknown != "" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, quota.AtMapKey(tc.unknown)))
				}
				if tc.config == "" || tc.config == "quota = null" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, quota))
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

func projectQuotaPlanConfig(config string) string {
	return fmt.Sprintf(`resource "terraform_data" "quota" {
  input = 1000
}

resource "neon_project" "probe" {
  name      = "fixture"
  region_id = "aws-us-east-2"
  %s
}`, config)
}
