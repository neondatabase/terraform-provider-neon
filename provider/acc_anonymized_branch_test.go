//go:build acceptance

package provider

import (
	"context"
	"fmt"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func anonAcceptanceConfig(project, parent, name string) string {
	return fmt.Sprintf(`resource "neon_anonymized_branch" "test" {
 project_id = %q
 parent_id = %q
 name = %q
}
data "neon_anonymized_branch_status" "test" {
 project_id = %q
 branch_id = neon_anonymized_branch.test.branch_id
}`, project, parent, name, project)
}

func TestAccAnonymizedBranch(t *testing.T) {
	p, parent := os.Getenv("ANON_TEST_PROJECT_ID"), os.Getenv("ANON_TEST_PARENT_ID")
	if os.Getenv("TF_ACC") != "1" || p == "" || parent == "" {
		t.Skip("set TF_ACC=1, ANON_TEST_PROJECT_ID and ANON_TEST_PARENT_ID for a disposable eligible project")
	}
	sdk, err := neon.NewClient(neon.Config{Key: os.Getenv("NEON_API_KEY")})
	require.NoError(t, err)
	name := fmt.Sprintf("tf-acc-anon-%d", time.Now().UnixNano())
	const addr = "neon_anonymized_branch.test"
	var child string
	check := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			v := s.RootModule().Resources[addr]
			if v == nil || v.Primary == nil {
				return fmt.Errorf("missing branch state")
			}
			id := v.Primary.Attributes["branch_id"]
			if id == "" || id == parent || (child != "" && child != id) {
				return fmt.Errorf("unexpected child ID %q", id)
			}
			branch, err := sdk.GetProjectBranch(p, id)
			if err != nil {
				return err
			}
			if branch.Branch.ID != id || branch.Branch.ProjectID != p || branch.Branch.Name != want || branch.Branch.ParentID == nil || *branch.Branch.ParentID != parent {
				return fmt.Errorf("unexpected child identity or name")
			}
			status, err := sdk.GetAnonymizedBranchStatus(p, id)
			if err != nil {
				return err
			}
			if status.ProjectID != p || status.BranchID != id || status.LastRun != nil {
				return fmt.Errorf("unexpected anonymization identity or run")
			}
			child = id
			return nil
		}
	}
	renamed := name + "-renamed"
	cfg := anonAcceptanceConfig(p, parent, renamed)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: newProviderFactories(), Steps: []resource.TestStep{
		{Config: anonAcceptanceConfig(p, parent, name), Check: check(name)},
		{Config: cfg, Check: check(renamed)},
		{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(*terraform.State) (string, error) { return p + "/" + child, nil }},
		{Config: cfg, PlanOnly: true},
		{ResourceName: addr, ImportState: true, ImportStateId: p + "/" + parent, ExpectError: regexp.MustCompile("Neon resource not found")},
		{Config: strings.Split(cfg, "\ndata ")[0]},
		{Config: strings.Split(cfg, "\ndata ")[0], PlanOnly: true, ExpectNonEmptyPlan: true, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)}}, PreConfig: func() {
			require.NotEmpty(t, child)
			require.NotEqual(t, parent, child)
			result, e := sdk.DeleteProjectBranch(p, child)
			require.NoError(t, e)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			require.NoError(t, waitUnfinishedOperations(ctx, sdk, result.Operations))
		}},
	}, CheckDestroy: func(_ *terraform.State) error {
		if child == "" {
			return fmt.Errorf("no verified child ID")
		}
		_, err := sdk.GetProjectBranch(p, child)
		if !isNotFoundError(err) {
			return fmt.Errorf("expected deleted child, got %v", err)
		}
		_, err = sdk.GetProjectBranch(p, parent)
		return err
	}})
}
