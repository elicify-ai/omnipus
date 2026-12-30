package testutil

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// closeStoreAtCleanup registers a teardown that closes the given session
// stores before the test's temporary directory is removed. Close is
// idempotent, so a store the test already closed is harmless here.
func closeStoreAtCleanup(t testing.TB, stores ...*session.UnifiedStore) {
	t.Helper()
	t.Cleanup(func() {
		for _, store := range stores {
			if store == nil {
				continue
			}
			if err := store.Close(); err != nil {
				t.Errorf("close session store: %v", err)
			}
		}
	})
}
