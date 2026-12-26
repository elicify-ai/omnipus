package gateway

// workspace_delete_browser_profile_off_boot_test.go — #1302: deleting a
// workspace disposes of its browser profile even when the gateway booted with
// the browser family off.
//
// The deleted workspace's profile holds its live logins (FR-026, SC-017), and
// removeBrowserAndStores is the one place that removes it. That place is
// guarded by a non-nil pool — so a boot that skipped the pool build while the
// family was off used to skip the disposal too, leaving a departed client's
// logins on disk behind a log line.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

func TestWorkspaceDelete_DisposesBrowserProfileWhileFamilyOff(t *testing.T) {
	// The b6 fixture boots a real loop and real workspace stores. Its config
	// carries no tools.browser section, so the loop constructs with the family
	// off — the boot this test is about.
	stages := newB6DeleteFixture(t, 1)

	// The pool exists despite the off boot, so the profile directory the
	// deletion will dispose of is addressable through it.
	pool := browserPoolFor(stages.api)
	require.NotNil(t, pool,
		"a gateway booted with the family off must still build the browser pool — "+
			"workspace deletion must dispose of profiles (FR-026)")
	key, err := browser.ParseBrowsingKeyString("ws:" + stages.id)
	require.NoError(t, err)
	dir, err := pool.ProfileDirFor(key)
	require.NoError(t, err)

	// The thing the whole feature exists to protect: the deleted workspace's
	// logins, staged on disk.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Default"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Default", "Cookies"), []byte("session-cookie"), 0o600))

	// The real REST delete — every cascade stage, including the browser
	// disposal, exactly as an operator's deletion request runs it.
	request := httptest.NewRequest(http.MethodDelete,
		"/api/v1/workspaces/"+stages.id+"?revision="+stages.stateRev, nil)
	response := httptest.NewRecorder()
	stages.api.HandleWorkspaces(response,
		request.WithContext(contextWithUser(context.Background(), "alice")))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	// The profile — and with it the logins — must be gone.
	_, statErr := os.Stat(dir)
	require.True(t, errors.Is(statErr, os.ErrNotExist),
		"the deleted workspace's browser profile must be disposed of even when the gateway "+
			"booted with the family off — these are its live logins (got Stat err: %v, dir: %s)",
		statErr, dir)
}
