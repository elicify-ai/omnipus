// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// cli_token_reload_2229_test.go — issue #2229 GUARD row: with sign-in answers
// no longer carrying a token (Chief Architect ruling of 22 Dec 2026), the
// tool token is the file <OMNIPUS_HOME>/cli.token, written at every gateway
// start (pkg/app/internal/gateway/command.go → clitoken.EnsureCLIToken), and
// /reload with that bearer keeps working.
//
// This test lives in pkg/app/internal/gateway because pkg/gateway cannot
// import pkg/app/internal/clitoken (Go's internal-package rule), and the
// oracle needs the REAL writer (EnsureCLIToken) plus a running gateway
// (pkg/agent/testutil) — the production shape, not a hand-copied file write.
//
// GUARD row: passes on the pre-change code and must keep passing after it.
package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/app/internal/clitoken"
)

// TestCLITokenFile2229_ReloadAuthenticates — GUARD row 5. The cli.token file
// exists after EnsureCLIToken (the every-start writer), and a /reload made
// live with the admin account bearer accepts that file's content as a bearer
// on an authenticated request. The /reload authorization uses the seeded
// admin's own account bearer (testutil.WithSeededAdmin) — never a sign-in
// answer's token — so the guard keeps passing after #2229 removes tokens from
// the answers.
func TestCLITokenFile2229_ReloadAuthenticates(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty(), testutil.WithSeededAdmin())
	home := gw.HomeDir()

	_, err := clitoken.EnsureCLIToken(home)
	require.NoError(t, err,
		"issue #2229 guard setup: the every-start cli.token writer must succeed")
	raw, err := clitoken.LoadCLIToken(home)
	require.NoError(t, err,
		"issue #2229 guard setup: <OMNIPUS_HOME>/cli.token must be readable after EnsureCLIToken")
	require.NotEmpty(t, raw,
		"issue #2229 guard setup: <OMNIPUS_HOME>/cli.token must carry a token")

	// Make the config-side hash live through the production-shaped reload
	// path, authorized by the seeded admin's account bearer. This bootstrap
	// reload is what turns the freshly written cli.token into live config.
	reloadReq, err := gw.NewRequest(http.MethodPost, "/reload", nil)
	require.NoError(t, err)
	reloadResp, err := gw.Do(reloadReq)
	require.NoError(t, err)
	defer reloadResp.Body.Close()
	require.Equal(t, http.StatusOK, reloadResp.StatusCode,
		"issue #2229 guard setup: reload with the account bearer must succeed")
	time.Sleep(500 * time.Millisecond) // same grace the retention test waits

	// The guard itself (the checker's most important row): the production
	// /reload authorizer has SEPARATE user-token and CLI-token paths
	// (pkg/channels/manager.go: user loop, then cfg.Gateway.VerifyCLIToken) —
	// so the cli.token value must fire a POST /reload ALL BY ITSELF. A
	// regression that rejects CLI tokens on /reload specifically fails here
	// while the admin-bearer bootstrap above still succeeds.
	cliReloadReq, err := gw.NewRequest(http.MethodPost, "/reload", nil)
	require.NoError(t, err)
	cliReloadReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(raw))
	cliReloadResp, err := gw.Do(cliReloadReq)
	require.NoError(t, err)
	defer cliReloadResp.Body.Close()
	cliReloadBody, err := io.ReadAll(cliReloadResp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, cliReloadResp.StatusCode,
		"issue #2229 guard: POST /reload with the <OMNIPUS_HOME>/cli.token bearer must succeed — "+
			"the CLI-token path is separate from the user-token path (response: %s)", string(cliReloadBody))

	// And the file's content authenticates a protected request.
	req, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(raw))
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"issue #2229 guard: /reload with the <OMNIPUS_HOME>/cli.token bearer must keep working")
}
