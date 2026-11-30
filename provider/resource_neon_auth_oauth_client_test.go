package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestHasNeonErrorCode(t *testing.T) {
	// Neon's responses, as seen live: the code is only in the message.
	notFound := neon.Error{Details: []neon.ErrorDetails{{
		Message: `OAuth client not found; reason:"OAuth client not found", code:"OAUTH_CLIENT_NOT_FOUND"`}}}
	serverDisabled := neon.Error{HTTPCode: 412, Details: []neon.ErrorDetails{{
		Message: `The OAuth provider plugin is not enabled for this project; reason:"The OAuth provider plugin is not ` +
			`enabled for this project", code:"OAUTH_PROVIDER_NOT_ENABLED"`}}}

	require.True(t, hasNeonErrorCode(fmt.Errorf("get client: %w", notFound), "OAUTH_CLIENT_NOT_FOUND"))
	require.False(t, hasNeonErrorCode(serverDisabled, "OAUTH_CLIENT_NOT_FOUND"), "a disabled OAuth server doesn't mean the client is gone")
	require.True(t, hasNeonErrorCode(serverDisabled, "OAUTH_PROVIDER_NOT_ENABLED"))
	require.False(t, hasNeonErrorCode(nil, "OAUTH_CLIENT_NOT_FOUND"))
}

func TestNeonAuthOAuthImportIDs(t *testing.T) {
	for _, tt := range []struct {
		resource resource.Resource
		id       string
		want     string
	}{
		{NewNeonAuthOAuthClientResource(), "cool-moon-42/br-cool-moon-42", "Invalid OAuth Client Import ID"},
		{NewNeonAuthOAuthClientResource(), "cool-moon-42//abc", "Invalid OAuth Client Import ID"},
		{NewNeonAuthOAuthServerResource(), "cool-moon-42/br-cool-moon-42/extra", "Invalid OAuth Server Import ID"},
	} {
		t.Run(tt.id, func(t *testing.T) {
			resp := &resource.ImportStateResponse{}
			tt.resource.(resource.ResourceWithImportState).ImportState(context.Background(),
				resource.ImportStateRequest{ID: tt.id}, resp)
			require.Equal(t, 1, resp.Diagnostics.ErrorsCount())
			require.Equal(t, tt.want, resp.Diagnostics[0].Summary())
		})
	}
}
