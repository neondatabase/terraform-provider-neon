//go:build acceptance

package provider

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestAccBranchMaskingRules(t *testing.T) {
	project, parent := os.Getenv("MASKING_TEST_PROJECT_ID"), os.Getenv("MASKING_TEST_PARENT_ID")
	if os.Getenv("TF_ACC") != "1" || project == "" || parent == "" {
		t.Skip("requires TF_ACC=1 and a disposable MASKING_TEST_PROJECT_ID / MASKING_TEST_PARENT_ID containing neondb.public.masking_probe(email text, label text)")
	}
	sdk, err := neon.NewClient(neon.Config{Key: os.Getenv("NEON_API_KEY")})
	require.NoError(t, err)
	name := fmt.Sprintf("tf-acc-masking-%d", time.Now().UnixNano())
	created, err := sdk.CreateProjectBranchAnonymized(project, neon.BranchAnonymizedCreateRequest{BranchCreate: &neon.BranchCreateRequest{Branch: &neon.BranchCreateRequestBranch{ParentID: &parent, Name: &name}}})
	require.NoError(t, err)
	branch := created.Branch.ID
	require.NotEmpty(t, branch)
	require.NotEqual(t, parent, branch)
	remove := func(ctx context.Context) error {
		v, e := sdk.DeleteProjectBranch(project, branch)
		if isNotFoundError(e) {
			return nil
		}
		if e != nil {
			return e
		}
		return waitUnfinishedOperations(ctx, sdk, v.OperationsResponse.Operations)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := remove(ctx); err != nil {
			t.Errorf("clean up test branch %s: %v", branch, err)
		}
	})
	require.NoError(t, waitUnfinishedOperations(t.Context(), sdk, created.OperationsResponse.Operations))
	const literal = `{database_name="neondb",schema_name="public",table_name="masking_probe",column_name="label",masking_value="hidden"}`
	const function = `{database_name="neondb",schema_name="public",table_name="masking_probe",column_name="email",masking_function="anon.fake_email()"}`
	config := func(rows string) string {
		return fmt.Sprintf(`resource "neon_branch_masking_rules" "test" {
 project_id=%q
 branch_id=%q
 rules=[%s]
}`, project, branch, rows)
	}
	check := func(count int) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			v, e := sdk.GetMaskingRules(project, branch)
			if e != nil {
				return e
			}
			if len(v.MaskingRules) != count {
				return fmt.Errorf("expected %d masking rules, got %d", count, len(v.MaskingRules))
			}
			found := map[string]bool{}
			for _, r := range v.MaskingRules {
				found[r.ColumnName] = true
				if r.TableName != "masking_probe" || r.SchemaName != "public" || r.DatabaseName != "neondb" {
					return fmt.Errorf("unexpected rule scope")
				}
				switch r.ColumnName {
				case "email":
					if r.MaskingValue != nil || r.MaskingFunction == nil || *r.MaskingFunction != "anon.fake_email()" {
						return fmt.Errorf("unexpected function rule")
					}
				case "label":
					if r.MaskingFunction != nil || r.MaskingValue == nil || *r.MaskingValue != "hidden" {
						return fmt.Errorf("unexpected literal rule")
					}
				default:
					return fmt.Errorf("unexpected column")
				}
			}
			if len(found) != count {
				return fmt.Errorf("duplicate rules returned")
			}
			return nil
		}
	}
	both := config(literal + "," + function)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: newProviderFactories(), Steps: []resource.TestStep{
		{Config: both, Check: check(2)},
		{ResourceName: maskingAddress, ImportState: true, ImportStateVerify: true, ImportStateId: project + "/" + branch},
		{Config: both, PlanOnly: true},
		{Config: config(""), Check: check(0)},
		{Config: both, Check: check(2)},
		{Config: "# Forget rules without clearing them\n", Check: check(2)},
		{Config: both, ImportState: true, ImportStatePersist: true, ResourceName: maskingAddress, ImportStateId: project + "/" + branch},
		{Config: both, PreConfig: func() { require.NoError(t, remove(t.Context())) }, PlanOnly: true, ExpectNonEmptyPlan: true, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(maskingAddress, plancheck.ResourceActionCreate)}}},
	}})
}
