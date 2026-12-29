// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestPackageHost_UndoKeepsCredentialReferencedByConcurrentSave(t *testing.T) {
	api, store := newTestRestAPIWithHomeAndCredStore(t)
	seedRemovalInstall(t, api, "existing")
	host := api.newPackageHost("", nil)
	const shared, unused, value = "mcp_shared_KEY", "mcp_unused_KEY", "fixture-value"
	require.NoError(t, store.Set(shared, value))
	require.NoError(t, store.Set(unused, value))
	used, err := mcp.StoredSecretNames(api.configPath())
	require.NoError(t, err)
	require.NotContains(t, used, shared, "the earlier settings must not yet use the credential")

	var result omnpkg.WriteResult
	var deleteErr error
	done := make(chan struct{})
	saveErr := api.safeUpdateConfigJSON(func(doc map[string]any) error {
		// The save holds the settings lock but has not written yet. Wait for
		// undo to reach that lock, so any pre-lock read has already happened.
		go func() {
			defer close(done)
			result, deleteErr = host.DeleteCredentials([]string{shared, unused})
		}()
		t.Cleanup(func() { <-done })
		require.Eventually(t, undoCredentialDeleteWaitingForLock, 5*time.Second, 2*time.Millisecond,
			"undo must reach the settings lock before the concurrent save commits")
		servers := serversOf(t, doc)
		require.NotNil(t, servers)
		servers["added"] = map[string]any{
			"enabled": false, "command": "x", "env_refs": map[string]string{"KEY": shared},
		}
		return nil
	})
	require.NoError(t, saveErr, "the concurrent server save must succeed")
	<-done
	require.NoError(t, deleteErr)
	require.Equal(t, omnpkg.PersistenceDone, result.Persistence)
	used, err = mcp.StoredSecretNames(api.configPath())
	require.NoError(t, err)
	require.Contains(t, used, shared, "the saved server must actually reference the credential")
	got, err := store.Get(shared)
	require.NoError(t, err, "undo deleted a credential the concurrent save now references")
	require.Equal(t, value, got)
	_, err = store.Get(unused)
	var notFound *credentials.NotFoundError
	require.ErrorAs(t, err, &notFound, "an unreferenced credential must still be cleaned up")
}

// As in the concurrent settings tests, inspect the parked writer rather than
// guessing how long it takes to reach the lock. The credential is the oracle.
func undoCredentialDeleteWaitingForLock() bool {
	buf := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
				header, _, _ := strings.Cut(stack, "\n")
				if (strings.Contains(header, "[sync.Mutex") || strings.Contains(header, "[semacquire]")) &&
					strings.Contains(stack, "pkg/gateway.(*packageHost).DeleteCredentials(") {
					return true
				}
			}
			return false
		}
		buf = make([]byte, 2*len(buf))
	}
}
