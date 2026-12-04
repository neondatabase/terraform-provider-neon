package provider

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestTriggerDeferredFieldConflictPlan(t *testing.T) {
	const (
		address = "neon_trigger.probe"
		cron    = `cron = "0 * * * *"`
		bucket  = `bucket_name = "fixture-bucket"`
	)
	for _, tc := range []struct {
		name           string
		resolvedType   string
		attrs          string
		unknownSibling string
		conflict       bool
	}{
		{
			name:         "both fields conflict before type resolves to schedule",
			resolvedType: "schedule",
			attrs:        cron + "\n  " + bucket,
			conflict:     true,
		},
		{
			name:         "both fields conflict before type resolves to storage",
			resolvedType: "storage_object_created",
			attrs:        cron + "\n  " + bucket,
			conflict:     true,
		},
		{
			name:         "cron with bucket omitted",
			resolvedType: "schedule",
			attrs:        cron,
		},
		{
			name:         "bucket with cron omitted",
			resolvedType: "storage_object_created",
			attrs:        bucket,
		},
		{
			name:         "cron with null bucket",
			resolvedType: "schedule",
			attrs:        cron + "\n  bucket_name = null",
		},
		{
			name:         "bucket with null cron",
			resolvedType: "storage_object_created",
			attrs:        bucket + "\n  cron = null",
		},
		{
			name:         "cron with bucket that can resolve to null",
			resolvedType: "schedule",
			attrs: cron + `
  bucket_name = terraform_data.companion.output == "omit" ? null : "fixture-bucket"`,
			unknownSibling: "bucket_name",
		},
		{
			name:         "bucket with cron that can resolve to null",
			resolvedType: "storage_object_created",
			attrs: bucket + `
  cron = terraform_data.companion.output == "omit" ? null : "0 * * * *"`,
			unknownSibling: "cron",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := resource.TestStep{
				Config:   triggerConflictConfig("terraform_data.selector.output", tc.resolvedType, tc.attrs),
				PlanOnly: true,
			}
			if tc.conflict {
				step.ExpectError = regexp.MustCompile(`(?s)Conflicting trigger settings.*?\n\s*\d+:\s*bucket_name\s*=`)
			} else {
				step.ExpectNonEmptyPlan = true
				checks := []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("type")),
				}
				if tc.unknownSibling != "" {
					checks = append(checks, plancheck.ExpectUnknownValue(address, tfjsonpath.New(tc.unknownSibling)))
				}
				step.ConfigPlanChecks.PostApplyPreRefresh = checks
			}
			testTriggerConflictPlan(t, step)
		})
	}
}

func TestTriggerKnownTypeConflictPlan(t *testing.T) {
	const mixed = `cron = "0 * * * *"
  bucket_name = "fixture-bucket"`
	for _, tc := range []struct {
		triggerType string
		attribute   string
	}{
		{
			triggerType: "schedule",
			attribute:   "bucket_name",
		},
		{
			triggerType: "storage_object_created",
			attribute:   "cron",
		},
	} {
		t.Run(tc.triggerType, func(t *testing.T) {
			step := resource.TestStep{
				Config:      triggerConflictConfig(strconv.Quote(tc.triggerType), tc.triggerType, mixed),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Incompatible attribute for type.*?\n\s*\d+:\s*` + tc.attribute + `\s*=`),
			}
			testTriggerConflictPlan(t, step)
		})
	}
}

func testTriggerConflictPlan(t *testing.T, step resource.TestStep) {
	t.Helper()
	client, err := neon.NewClient(neon.Config{
		Key:        "unused",
		HTTPClient: &HTTPClientMock{Err: errors.New("unexpected Neon API call during plan")},
	})
	require.NoError(t, err)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: client}),
		Steps:                    []resource.TestStep{step},
	})
}

func triggerConflictConfig(typeExpression, resolvedType, attrs string) string {
	return fmt.Sprintf(`resource "terraform_data" "selector" {
  input = %q
}

resource "terraform_data" "companion" {
  input = "omit"
}

resource "neon_trigger" "probe" {
  project_id    = "project-example"
  branch_id     = "br-example"
  name          = "fixture"
  type          = %s
  function_slug = "handler"
  %s
}`, resolvedType, typeExpression, attrs)
}
