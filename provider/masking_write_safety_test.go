package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

type maskingTransport func(*http.Request) (*http.Response, error)

func (f maskingTransport) Do(r *http.Request) (*http.Response, error) { return f(r) }
func TestMaskingWriteSafety(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		cancel, unknown, badScope bool
		writes                    int
	}{{name: "ambiguous PATCH never repeated", writes: 1}, {name: "canceled", cancel: true}, {name: "unknown literal", unknown: true}, {name: "invalid scope", badScope: true}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			sdk, err := neon.NewClient(neon.Config{Key: "test", HTTPClient: maskingTransport(func(_ *http.Request) (*http.Response, error) {
				calls++
				status := http.StatusInternalServerError
				if calls > 1 {
					status = http.StatusBadRequest
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"message":"write failed"}`)), Header: http.Header{}}, nil
			})})
			require.NoError(t, err)
			m := maskingModel{ProjectID: types.StringValue("p"), BranchID: types.StringValue("b"), Rules: []maskingRuleModel{}}
			if tc.badScope {
				m.BranchID = types.StringValue("bad/scope")
			}
			if tc.unknown {
				m.Rules = []maskingRuleModel{{Database: types.StringValue("d"), Schema: types.StringValue("s"), Table: types.StringValue("t"), Column: types.StringValue("c"), Value: types.StringUnknown()}}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			ds := (&branchMaskingRules{client: sdk}).apply(ctx, &m, false)
			require.True(t, ds.HasError())
			require.Equal(t, tc.writes, calls)
		})
	}
}
func TestMaskingLocksAreBranchScoped(t *testing.T) {
	ctx := context.Background()
	release, err := acquireMaskingWrite(ctx, "project/one")
	require.NoError(t, err)
	defer release()
	limited, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	other, err := acquireMaskingWrite(limited, "project/two")
	require.NoError(t, err)
	other()
	waiting, stop := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() {
		unlock, err := acquireMaskingWrite(waiting, "project/one")
		if unlock != nil {
			unlock()
		}
		result <- err
	}()
	stop()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-limited.Done():
		t.Fatal("canceled waiter remained blocked")
	}
}

func TestMaskingRejectsMalformedRow(t *testing.T) {
	sdk := newBranchDataSourceTestClient(t, maskingPath, 200, `{"masking_rules":[null]}`)
	_, err := (&branchMaskingRules{client: sdk}).get(context.Background(), maskingModel{ProjectID: types.StringValue("p"), BranchID: types.StringValue("b")})
	require.Error(t, err)
}
