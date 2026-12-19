package omnpkg

import "testing"

// BaseStubKindsForTest isolates the BASE DONE adapters without registering
// them in init or changing the kinds visible to unrelated tests. The external
// test uses host_fake_test.go, so this test-only bridge is intentionally public.
// Callers must be serial, just like the existing withOnlyKinds helper.
func BaseStubKindsForTest(t *testing.T, kinds ...ItemKind) {
	t.Helper()
	kindRegistry.mu.Lock()
	previous := kindRegistry.byType
	kindRegistry.byType = make(map[string]ItemKind, len(kinds))
	kindRegistry.mu.Unlock()
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		kindRegistry.byType = previous
		kindRegistry.mu.Unlock()
	})
	for _, kind := range kinds {
		RegisterKind(kind)
	}
}
