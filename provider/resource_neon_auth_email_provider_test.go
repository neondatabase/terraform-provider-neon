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

func TestNeonAuthDeferredSMTPConflictPlan(t *testing.T) {
	const (
		address = "neon_auth.probe"
		smtp    = `host = "smtp.example.test"
    port = 587
    username = "fixture-user"
    sender_email = "fixture@example.test"
    sender_name = "Fixture"`
	)
	for _, tc := range []struct {
		name            string
		resolvedType    string
		attrs           string
		unknownSiblings []string
		conflict        bool
	}{
		{
			name:         "known host with other settings missing",
			resolvedType: "shared",
			attrs:        `host = "smtp.example.test"`,
			conflict:     true,
		},
		{
			name:         "known port with host missing",
			resolvedType: "standard",
			attrs:        "port = 587\n    host = null",
			conflict:     true,
		},
		{
			name:         "known host and missing settings with unknown password",
			resolvedType: "standard",
			attrs: `host = "smtp.example.test"
    password = terraform_data.companion.output`,
			conflict: true,
		},
		{
			name:         "one missing host still conflicts with five known settings",
			resolvedType: "standard",
			attrs: `host = null
    port = 587
    username = "fixture-user"
    password = "fixture-secret-sentinel"
    sender_email = "fixture@example.test"
    sender_name = "Fixture"`,
			conflict: true,
		},
		{
			name:         "all settings omitted can resolve to shared",
			resolvedType: "shared",
		},
		{
			name:         "all settings null can resolve to shared",
			resolvedType: "shared",
			attrs: `host = null
    port = null
    username = null
    password = null
    sender_email = null
    sender_name = null`,
		},
		{
			name:            "unknown host may resolve to null for shared",
			resolvedType:    "shared",
			attrs:           `host = terraform_data.companion.output == "fixture" ? null : "smtp.example.test"`,
			unknownSiblings: []string{"host"},
		},
		{
			name:         "complete settings can resolve to standard",
			resolvedType: "standard",
			attrs: smtp + `
    password = "fixture-not-a-password"`,
		},
		{
			name:            "unknown password can complete standard settings",
			resolvedType:    "standard",
			attrs:           smtp + "\n    password = terraform_data.companion.output",
			unknownSiblings: []string{"password"},
		},
		{
			name:         "known host can become complete with five unknown settings",
			resolvedType: "standard",
			attrs: `host = "smtp.example.test"
    port = terraform_data.companion.output == "fixture" ? 587 : null
    username = terraform_data.companion.output
    password = terraform_data.companion.output
    sender_email = "${terraform_data.companion.output}@example.test"
    sender_name = terraform_data.companion.output`,
			unknownSiblings: []string{"port", "username", "password", "sender_email", "sender_name"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := resource.TestStep{
				Config:   smtpValidationConfig("terraform_data.selector.output", tc.resolvedType, tc.attrs),
				PlanOnly: true,
			}
			if tc.conflict {
				step.ExpectError = regexp.MustCompile(`(?s)Conflicting SMTP settings.*?\n\s*\d+:\s*type\s*=`)
			} else {
				step.ExpectNonEmptyPlan = true
				checks := []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("email_provider").AtMapKey("type")),
				}
				for _, field := range tc.unknownSiblings {
					checks = append(checks, plancheck.ExpectUnknownValue(address, tfjsonpath.New("email_provider").AtMapKey(field)))
				}
				step.ConfigPlanChecks.PostApplyPreRefresh = checks
			}
			testSMTPValidationPlan(t, step)
		})
	}
}

func TestNeonAuthKnownSMTPValidationPlan(t *testing.T) {
	for _, tc := range []struct {
		emailType  string
		diagnostic string
	}{
		{
			emailType:  "shared",
			diagnostic: "Attribute only applies to a standard email provider",
		},
		{
			emailType:  "standard",
			diagnostic: "Missing SMTP setting",
		},
	} {
		t.Run(tc.emailType, func(t *testing.T) {
			testSMTPValidationPlan(t, resource.TestStep{
				Config:      smtpValidationConfig(strconv.Quote(tc.emailType), tc.emailType, `host = "smtp.example.test"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.diagnostic),
			})
		})
	}
}

func testSMTPValidationPlan(t *testing.T, step resource.TestStep) {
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

func smtpValidationConfig(typeExpression, resolvedType, attrs string) string {
	return fmt.Sprintf(`resource "terraform_data" "selector" {
  input = %q
}

resource "terraform_data" "companion" {
  input = "fixture"
}

resource "neon_auth" "probe" {
  project_id = "project-example"
  branch_id  = "br-example"
  email_provider = {
    type = %s
    %s
  }
}`, resolvedType, typeExpression, attrs)
}
