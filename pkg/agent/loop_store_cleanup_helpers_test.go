package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// closeLoopAndStoreAtCleanup registers one teardown that closes the loop and
// then its session stores before the test's temporary directory is removed.
// The loop's shared store may be one the test swapped in after construction;
// the loop's own shared-store registry does not own that store, so it is
// closed here explicitly as well. Store-only tests pass a nil loop.
func closeLoopAndStoreAtCleanup(t *testing.T, al *AgentLoop, stores ...*session.UnifiedStore) {
	t.Helper()
	t.Cleanup(func() {
		if al != nil {
			al.Close()
			if shared := al.sharedSessionStore; shared != nil {
				stores = append(stores, shared)
			}
		}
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
