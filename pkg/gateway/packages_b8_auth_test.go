package gateway

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-18 / B8R-31: real cookie auth and real CSRF precede replan. CA146
// does not add an owner check to staged imports. Mutants are named in the plan.
func TestB8ReplanAuth_SignInBypassAndHiddenEdition(t *testing.T) {
	t.Run("signed_in_replans", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		before := b2WriteImage(t, f.api.homePath)
		require.NotEmpty(t, before, "instrument covers the fixture's real managed files")
		got := b8Replan(t, f, f.first, "replace", nil)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		_, row := b8AgentRow(t, got)
		require.Equal(t, "replace", string(row.Action))
	})
	t.Run("no_sign_in_valid_csrf", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		before := b2WriteImage(t, f.api.homePath)
		got := b8Replan(t, f, "", "replace", nil)
		require.Equal(t, http.StatusUnauthorized, got.Code, "CSRF is valid; missing person session must be 401, not 403 or the replan response; body=%s", got.Body)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		state, err := f.api.packageRegistry().State(f.id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingReady, state)
	})
	t.Run("bypass_is_503", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		f.api.agentLoop.GetConfig().Gateway.DevModeBypass = true
		before := b2WriteImage(t, f.api.homePath)
		got := b8Replan(t, f, f.first, "replace", nil)
		require.Equal(t, http.StatusServiceUnavailable, got.Code, "B8R-31 bypass guard; body=%s", got.Body)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		state, err := f.api.packageRegistry().State(f.id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingReady, state)
	})
	t.Run("nonlocal_edition_hides_route", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		restore := config.SetEdition(config.EditionDesktop)
		t.Cleanup(restore)
		// Re-register after changing the edition: a mux built in local mode
		// cannot establish the platform route's deliberate absence.
		f.chain = buildProductionMiddlewareChain(f.api, packageRouteMux(t, f.api))
		before := b2WriteImage(t, f.api.homePath)
		got := b8Replan(t, f, f.first, "replace", nil)
		require.Equal(t, http.StatusNotFound, got.Code, "nonlocal package route is not registered; body=%s", got.Body)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		state, err := f.api.packageRegistry().State(f.id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingReady, state)
	})
}
