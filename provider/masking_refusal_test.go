package provider

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestMaskingCreateRefusal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		takeover   bool
		wantWrites int
	}{
		{"rate limited then accepted", 429, false, 2},
		{"locked then another owner", 423, true, 1},
		{"ambiguous failure", 500, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &maskingFixture{rules: []neon.MaskingRule{}}
			writes := 0
			readsAfterRefusal := 0
			sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: maskingTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet && writes == 1 {
					readsAfterRefusal++
				}
				if req.Method == http.MethodPatch {
					writes++
					if writes == 1 {
						if tc.takeover {
							f.rules = []neon.MaskingRule{{DatabaseName: "d", SchemaName: "s", TableName: "t", ColumnName: "c"}}
						}
						return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"fixture refusal"}`))}, nil
					}
				}
				return f.Do(req)
			})})
			require.NoError(t, err)
			step := resource.TestStep{Config: maskingConfig(maskRule)}
			if tc.takeover {
				step.ExpectError = regexp.MustCompile(`(?is)import.*p/b`)
			} else if tc.status == 500 {
				step.ExpectError = regexp.MustCompile("fixture refusal")
			}
			resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: newUnitTestProviderFactories(&providerAdapter{sdk: sdk}), Steps: []resource.TestStep{step}})
			require.Equal(t, tc.wantWrites, writes)
			if tc.status != 500 {
				require.Positive(t, readsAfterRefusal)
			}
		})
	}
}
