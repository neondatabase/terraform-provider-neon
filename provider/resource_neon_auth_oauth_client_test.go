package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	neon "github.com/kislerdm/neon-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestNeonAuthOAuthServerAndClientRegistered(t *testing.T) {
	var names []string
	for _, factory := range (&Provider{}).Resources(context.Background()) {
		var metadata resource.MetadataResponse
		factory().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
		names = append(names, metadata.TypeName)
	}
	require.Contains(t, names, "neon_auth_oauth_server")
	require.Contains(t, names, "neon_auth_oauth_client")
}

func TestIsOAuthClientNotFound(t *testing.T) {
	notFound := neon.Error{HTTPCode: 404, Details: []neon.ErrorDetails{{Code: "OAUTH_CLIENT_NOT_FOUND", Message: "OAuth client not found"}}}
	serverDisabled := neon.Error{HTTPCode: 400, Details: []neon.ErrorDetails{{Code: "OAUTH_PROVIDER_NOT_ENABLED",
		Message: "The OAuth provider plugin is not enabled for this project"}}}

	require.True(t, isOAuthClientNotFound(notFound))
	require.True(t, isOAuthClientNotFound(fmt.Errorf("get client: %w", notFound)))
	require.False(t, isOAuthClientNotFound(serverDisabled), "a disabled OAuth server doesn't mean the client is gone")
	require.False(t, isOAuthClientNotFound(nil))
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
