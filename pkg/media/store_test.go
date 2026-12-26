package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func createTempFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("test content"), 0o644); err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	return path
}

// newTestStore returns a FileMediaStore confined to this test. OMNIPUS_HOME
// points at a per-test directory, so any registry write lands there instead of
// the shared $TMPDIR/omnipus_media, and Stop runs at cleanup, so no debounced
// save outlives the test. Without this, a store's debounced save fired
// saveDebounce after its test had already returned and resolved OMNIPUS_HOME at
// that moment, which could be a later test's directory; that is how
// TestStore_RegistryPersistsAcrossBoot read a foreign, corrupt registry in CI.
// Cleanup runs in reverse order: Stop flushes, then OMNIPUS_HOME is restored,
// then the directory is removed.
func newTestStore(t *testing.T) *FileMediaStore {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	s := NewFileMediaStore()
	t.Cleanup(s.Stop)
	return s
}

func TestStoreAndResolve(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "photo.jpg")

	ref, err := store.Store(path, MediaMeta{Filename: "photo.jpg", Source: "telegram"}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	if !strings.HasPrefix(ref, "media://") {
		t.Errorf("ref should start with media://, got %q", ref)
	}

	resolved, err := store.Resolve(ref)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolved != path {
		t.Errorf("Resolve returned %q, want %q", resolved, path)
	}
}

func TestReleaseAll(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	paths := make([]string, 3)
	refs := make([]string, 3)
	for i := range 3 {
		paths[i] = createTempFile(t, dir, strings.Repeat("a", i+1)+".jpg")
		var err error
		refs[i], err = store.Store(paths[i], MediaMeta{Source: "test"}, "scope1")
		if err != nil {
			t.Fatalf("Store failed: %v", err)
		}
	}

	if err := store.ReleaseAll("scope1"); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}

	// Files should be deleted
	for _, p := range paths {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("file %q should have been deleted", p)
		}
	}

	// Refs should be unresolvable
	for _, ref := range refs {
		if _, err := store.Resolve(ref); err == nil {
			t.Errorf("Resolve(%q) should fail after ReleaseAll", ref)
		}
	}
}

func TestReleaseAllForgetOnlyKeepsFile(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "workspace.txt")
	ref, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyForgetOnly,
	}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	if err := store.ReleaseAll("scope1"); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}

	if _, err := store.Resolve(ref); err == nil {
		t.Error("forget-only ref should be unresolvable after release")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("forget-only file should remain on disk: %v", err)
	}
}

func TestReleaseAllSharedPathDeletesOnFinalRefOnly(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "shared.jpg")
	refA, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyDeleteOnCleanup,
	}, "scopeA")
	if err != nil {
		t.Fatalf("Store(scopeA) failed: %v", err)
	}
	refB, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyDeleteOnCleanup,
	}, "scopeB")
	if err != nil {
		t.Fatalf("Store(scopeB) failed: %v", err)
	}

	if err := store.ReleaseAll("scopeA"); err != nil {
		t.Fatalf("ReleaseAll(scopeA) failed: %v", err)
	}

	if _, err := store.Resolve(refA); err == nil {
		t.Error("refA should be unresolvable after ReleaseAll(scopeA)")
	}
	if _, err := store.Resolve(refB); err != nil {
		t.Fatalf("refB should still resolve: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("shared file should remain until final ref is released: %v", err)
	}

	if err := store.ReleaseAll("scopeB"); err != nil {
		t.Fatalf("ReleaseAll(scopeB) failed: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("shared file should be deleted after final ref is released")
	}
}

func TestReleaseAllMixedPoliciesKeepsFile(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "shared.txt")
	if _, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyDeleteOnCleanup,
	}, "owned"); err != nil {
		t.Fatalf("Store(owned) failed: %v", err)
	}
	if _, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyForgetOnly,
	}, "borrowed"); err != nil {
		t.Fatalf("Store(borrowed) failed: %v", err)
	}

	if err := store.ReleaseAll("owned"); err != nil {
		t.Fatalf("ReleaseAll(owned) failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mixed-policy file should remain after owned ref release: %v", err)
	}

	if err := store.ReleaseAll("borrowed"); err != nil {
		t.Fatalf("ReleaseAll(borrowed) failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("mixed-policy path should not be auto-deleted: %v", err)
	}
}

func TestMultiScopeIsolation(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	pathA := createTempFile(t, dir, "fileA.jpg")
	pathB := createTempFile(t, dir, "fileB.jpg")

	refA, _ := store.Store(pathA, MediaMeta{Source: "test"}, "scopeA")
	refB, _ := store.Store(pathB, MediaMeta{Source: "test"}, "scopeB")

	// Release only scopeA
	if err := store.ReleaseAll("scopeA"); err != nil {
		t.Fatalf("ReleaseAll(scopeA) failed: %v", err)
	}

	// scopeA file should be gone
	if _, err := os.Stat(pathA); !errors.Is(err, os.ErrNotExist) {
		t.Error("file A should have been deleted")
	}
	if _, err := store.Resolve(refA); err == nil {
		t.Error("refA should be unresolvable after release")
	}

	// scopeB file should still exist
	if _, err := os.Stat(pathB); err != nil {
		t.Error("file B should still exist")
	}
	resolved, err := store.Resolve(refB)
	if err != nil {
		t.Fatalf("refB should still resolve: %v", err)
	}
	if resolved != pathB {
		t.Errorf("resolved %q, want %q", resolved, pathB)
	}
}

func TestReleaseAllIdempotent(t *testing.T) {
	store := newTestStore(t)

	// ReleaseAll on non-existent scope should not error
	if err := store.ReleaseAll("nonexistent"); err != nil {
		t.Fatalf("ReleaseAll on empty scope should not error: %v", err)
	}

	// Create and release, then release again
	dir := t.TempDir()
	path := createTempFile(t, dir, "file.jpg")
	_, _ = store.Store(path, MediaMeta{Source: "test"}, "scope1")

	if err := store.ReleaseAll("scope1"); err != nil {
		t.Fatalf("first ReleaseAll failed: %v", err)
	}
	if err := store.ReleaseAll("scope1"); err != nil {
		t.Fatalf("second ReleaseAll should not error: %v", err)
	}
}

func TestReleaseAllCleansMappingsIfRefsMissing(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "file.jpg")
	ref, err := store.Store(path, MediaMeta{Source: "test"}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	// Simulate internal inconsistency: scopeToRefs/refToScope contains ref but refs map doesn't.
	store.mu.Lock()
	delete(store.refs, ref)
	store.mu.Unlock()

	if err := store.ReleaseAll("scope1"); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}

	// ReleaseAll should still clean mappings (even if it can't delete the file without the path).
	store.mu.RLock()
	defer store.mu.RUnlock()
	if _, ok := store.refToScope[ref]; ok {
		t.Error("refToScope should not contain ref after ReleaseAll")
	}
	if _, ok := store.scopeToRefs["scope1"]; ok {
		t.Error("scopeToRefs should not contain scope1 after ReleaseAll")
	}
}

func TestStoreNonexistentFile(t *testing.T) {
	store := newTestStore(t)

	_, err := store.Store("/nonexistent/path/file.jpg", MediaMeta{Source: "test"}, "scope1")
	if err == nil {
		t.Error("Store should fail for nonexistent file")
	}
	// Error message should include the underlying os error, not just "file does not exist"
	if !strings.Contains(err.Error(), "no such file or directory") &&
		!strings.Contains(err.Error(), "cannot find") {
		t.Errorf("Error should contain OS error detail, got: %v", err)
	}
}

func TestResolveWithMeta(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	path := createTempFile(t, dir, "image.png")
	meta := MediaMeta{
		Filename:    "image.png",
		ContentType: "image/png",
		Source:      "telegram",
	}

	ref, err := store.Store(path, meta, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	resolvedPath, resolvedMeta, err := store.ResolveWithMeta(ref)
	if err != nil {
		t.Fatalf("ResolveWithMeta failed: %v", err)
	}
	if resolvedPath != path {
		t.Errorf("ResolveWithMeta path = %q, want %q", resolvedPath, path)
	}
	if resolvedMeta.Filename != meta.Filename {
		t.Errorf("ResolveWithMeta Filename = %q, want %q", resolvedMeta.Filename, meta.Filename)
	}
	if resolvedMeta.ContentType != meta.ContentType {
		t.Errorf("ResolveWithMeta ContentType = %q, want %q", resolvedMeta.ContentType, meta.ContentType)
	}
	if resolvedMeta.Source != meta.Source {
		t.Errorf("ResolveWithMeta Source = %q, want %q", resolvedMeta.Source, meta.Source)
	}

	// Unknown ref should fail
	_, _, err = store.ResolveWithMeta("media://nonexistent")
	if err == nil {
		t.Error("ResolveWithMeta should fail for unknown ref")
	}
}

func TestConcurrentSafety(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	const goroutines = 20
	const filesPerGoroutine = 5

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for g := range goroutines {
		go func(gIdx int) {
			defer wg.Done()
			scope := strings.Repeat("s", gIdx+1)

			for i := range filesPerGoroutine {
				path := createTempFile(t, dir, strings.Repeat("f", gIdx*filesPerGoroutine+i+1)+".tmp")
				ref, err := store.Store(path, MediaMeta{Source: "test"}, scope)
				if err != nil {
					t.Errorf("Store failed: %v", err)
					return
				}

				if _, err := store.Resolve(ref); err != nil {
					t.Errorf("Resolve failed: %v", err)
				}
			}

			if err := store.ReleaseAll(scope); err != nil {
				t.Errorf("ReleaseAll failed: %v", err)
			}
		}(g)
	}

	wg.Wait()
}

// --- TTL cleanup tests ---

// newTestStoreWithCleanup is newTestStore for a store with TTL cleanup
// configured: per-test OMNIPUS_HOME, Stop at cleanup.
func newTestStoreWithCleanup(t *testing.T, maxAge time.Duration) *FileMediaStore {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	s := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  true,
		MaxAge:   maxAge,
		Interval: time.Hour, // won't tick in tests
	})
	t.Cleanup(s.Stop)
	return s
}

func TestCleanExpiredRemovesOldEntries(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)
	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }

	path := createTempFile(t, dir, "old.jpg")
	ref, err := store.Store(path, MediaMeta{Source: "test"}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	// Advance clock to present
	store.nowFunc = func() time.Time { return now }
	removed := store.CleanExpired()

	if removed != 1 {
		t.Errorf("expected 1 removed, got %d", removed)
	}
	if _, err := store.Resolve(ref); err == nil {
		t.Error("expired ref should be unresolvable")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("expired file should be deleted")
	}
}

func TestCleanExpiredForgetOnlyKeepsFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)
	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }

	path := createTempFile(t, dir, "workspace.txt")
	ref, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyForgetOnly,
	}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	store.nowFunc = func() time.Time { return now }
	removed := store.CleanExpired()

	// This entry uses a NON-session scope ("scope1"), so it is NOT session-pinned:
	// CleanExpired ages it out of the in-memory index (ref dropped, counted as
	// removed) but — being forget_only — KEEPS the file on disk. This is the prior
	// behavior, intentionally preserved so non-session forget_only scopes (user
	// uploads, send_file) don't leak refs. Session-PINNED inline media is covered
	// by TestCleanExpiredKeepsSessionPinnedMedia.
	if removed != 1 {
		t.Errorf("expected 1 removed, got %d", removed)
	}
	if _, err := store.Resolve(ref); err == nil {
		t.Error("expired non-session forget-only ref should be unresolvable")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("forget-only file should remain on disk: %v", err)
	}
}

// TestCleanExpiredKeepsSessionPinnedMedia guards the screenshot-persistence fix:
// inline media under SessionInlineScopePrefix is session-PINNED, so the TTL
// cleaner must never expire it (ref stays resolvable + file stays). It is freed
// only by ReleaseAll when the owning session is deleted.
func TestCleanExpiredKeepsSessionPinnedMedia(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)
	// Store the entry "20 minutes ago" so it is well past MaxAge.
	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }

	path := createTempFile(t, dir, "screenshot.jpg")
	const sessionID = "sess-123"
	ref, err := store.Store(path, MediaMeta{
		Source:        "tool:inline:browser_screenshot",
		CleanupPolicy: CleanupPolicyForgetOnly,
	}, SessionInlineScopePrefix+sessionID)
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	store.nowFunc = func() time.Time { return now }
	if removed := store.CleanExpired(); removed != 0 {
		t.Errorf("expected 0 removed (session-pinned skipped by TTL), got %d", removed)
	}
	if _, err := store.Resolve(ref); err != nil {
		t.Errorf("session-pinned ref must remain resolvable after CleanExpired: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("session-pinned file should remain on disk: %v", err)
	}

	// Session deletion (ReleaseAll on the session scope) is the only thing that
	// frees a session-pinned entry.
	if err := store.ReleaseAll(SessionInlineScopePrefix + sessionID); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}
	if _, err := store.Resolve(ref); err == nil {
		t.Error("session-pinned ref should be unresolvable after ReleaseAll")
	}
}

func TestCleanExpiredKeepsNonExpired(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)
	store.nowFunc = func() time.Time { return now }

	path := createTempFile(t, dir, "fresh.jpg")
	ref, err := store.Store(path, MediaMeta{Source: "test"}, "scope1")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	removed := store.CleanExpired()
	if removed != 0 {
		t.Errorf("expected 0 removed, got %d", removed)
	}

	if _, err := store.Resolve(ref); err != nil {
		t.Errorf("fresh ref should still resolve: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("fresh file should still exist")
	}
}

func TestCleanExpiredMixedAges(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)

	// Store old entry
	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }
	oldPath := createTempFile(t, dir, "old.jpg")
	oldRef, _ := store.Store(oldPath, MediaMeta{Source: "test"}, "scope1")

	// Store fresh entry
	store.nowFunc = func() time.Time { return now }
	freshPath := createTempFile(t, dir, "fresh.jpg")
	freshRef, _ := store.Store(freshPath, MediaMeta{Source: "test"}, "scope1")

	removed := store.CleanExpired()
	if removed != 1 {
		t.Errorf("expected 1 removed, got %d", removed)
	}

	if _, err := store.Resolve(oldRef); err == nil {
		t.Error("old ref should be gone")
	}
	if _, err := store.Resolve(freshRef); err != nil {
		t.Errorf("fresh ref should still resolve: %v", err)
	}
}

func TestCleanExpiredSharedPathDeletesOnFinalRefOnly(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)

	path := createTempFile(t, dir, "shared.jpg")

	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }
	oldRef, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyDeleteOnCleanup,
	}, "scope-old")
	if err != nil {
		t.Fatalf("Store(old) failed: %v", err)
	}

	store.nowFunc = func() time.Time { return now }
	freshRef, err := store.Store(path, MediaMeta{
		Source:        "test",
		CleanupPolicy: CleanupPolicyDeleteOnCleanup,
	}, "scope-fresh")
	if err != nil {
		t.Fatalf("Store(fresh) failed: %v", err)
	}

	removed := store.CleanExpired()
	if removed != 1 {
		t.Errorf("expected 1 removed, got %d", removed)
	}
	if _, err := store.Resolve(oldRef); err == nil {
		t.Error("old ref should be gone after cleanup")
	}
	if _, err := store.Resolve(freshRef); err != nil {
		t.Fatalf("fresh ref should still resolve: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("shared file should remain while fresh ref exists: %v", err)
	}

	if err := store.ReleaseAll("scope-fresh"); err != nil {
		t.Fatalf("ReleaseAll(scope-fresh) failed: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("shared file should be deleted after final ref is released")
	}
}

func TestCleanExpiredCleansEmptyScopes(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(t, 10*time.Minute)

	// Store old entry as the only one in scope
	store.nowFunc = func() time.Time { return now.Add(-20 * time.Minute) }
	path := createTempFile(t, dir, "only.jpg")
	store.Store(path, MediaMeta{Source: "test"}, "lonely_scope")

	store.nowFunc = func() time.Time { return now }
	store.CleanExpired()

	store.mu.RLock()
	defer store.mu.RUnlock()
	if _, ok := store.scopeToRefs["lonely_scope"]; ok {
		t.Error("empty scope should be cleaned up")
	}
}

func TestStartStopLifecycle(t *testing.T) {
	store := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  true,
		MaxAge:   time.Minute,
		Interval: 50 * time.Millisecond,
	})

	// Start and stop should not panic
	store.Start()
	// Double start should not spawn a second goroutine
	store.Start()
	time.Sleep(100 * time.Millisecond)
	store.Stop()

	// Double stop should not panic
	store.Stop()
}

func TestCleanExpiredZeroMaxAge(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	store := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  true,
		MaxAge:   0,
		Interval: time.Hour,
	})
	t.Cleanup(store.Stop) // Store below schedules a debounced save

	dir := t.TempDir()
	path := createTempFile(t, dir, "file.jpg")
	ref, _ := store.Store(path, MediaMeta{Source: "test"}, "scope1")

	// Zero MaxAge should be a no-op
	removed := store.CleanExpired()
	if removed != 0 {
		t.Errorf("expected 0 removed with zero MaxAge, got %d", removed)
	}
	if _, err := store.Resolve(ref); err != nil {
		t.Errorf("ref should still resolve: %v", err)
	}
}

func TestStartDisabledIsNoop(t *testing.T) {
	store := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  false,
		MaxAge:   time.Minute,
		Interval: time.Minute,
	})
	// Should not start any goroutine or panic
	store.Start()
	store.Stop()
}

func TestStartZeroIntervalNoPanic(t *testing.T) {
	store := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  true,
		MaxAge:   time.Minute,
		Interval: 0,
	})
	// Zero interval should not panic (time.NewTicker panics on <= 0)
	store.Start()
	store.Stop()
}

func TestStartZeroMaxAgeNoPanic(t *testing.T) {
	store := NewFileMediaStoreWithCleanup(MediaCleanerConfig{
		Enabled:  true,
		MaxAge:   0,
		Interval: time.Minute,
	})
	store.Start()
	store.Stop()
}

func TestConcurrentCleanupSafety(t *testing.T) {
	dir := t.TempDir()
	store := newTestStoreWithCleanup(t, 50*time.Millisecond)
	store.nowFunc = time.Now

	const workers = 10
	const ops = 20
	var wg sync.WaitGroup
	wg.Add(workers * 4)

	// Store workers
	for w := range workers {
		go func(wIdx int) {
			defer wg.Done()
			scope := fmt.Sprintf("scope-%d", wIdx)
			for i := range ops {
				p := createTempFile(t, dir, fmt.Sprintf("w%d-f%d.tmp", wIdx, i))
				store.Store(p, MediaMeta{Source: "test"}, scope)
			}
		}(w)
	}

	// Resolve workers
	for range workers {
		go func() {
			defer wg.Done()
			for range ops {
				store.Resolve("media://nonexistent")
			}
		}()
	}

	// ReleaseAll workers
	for w := range workers {
		go func(wIdx int) {
			defer wg.Done()
			for range ops {
				store.ReleaseAll(fmt.Sprintf("scope-%d", wIdx))
			}
		}(w)
	}

	// CleanExpired workers
	for range workers {
		go func() {
			defer wg.Done()
			for range ops {
				store.CleanExpired()
			}
		}()
	}

	wg.Wait()
}

func TestRefToScopeConsistency(t *testing.T) {
	dir := t.TempDir()
	store := newTestStore(t)

	// Store entries in two scopes
	ref1, _ := store.Store(createTempFile(t, dir, "a.jpg"), MediaMeta{Source: "test"}, "s1")
	ref2, _ := store.Store(createTempFile(t, dir, "b.jpg"), MediaMeta{Source: "test"}, "s1")
	ref3, _ := store.Store(createTempFile(t, dir, "c.jpg"), MediaMeta{Source: "test"}, "s2")

	store.mu.RLock()
	checkRef := func(ref, expectedScope string) {
		t.Helper()
		if scope, ok := store.refToScope[ref]; !ok || scope != expectedScope {
			t.Errorf("refToScope[%s] = %q, want %q", ref, scope, expectedScope)
		}
	}
	checkRef(ref1, "s1")
	checkRef(ref2, "s1")
	checkRef(ref3, "s2")
	store.mu.RUnlock()

	// Release s1 and verify refToScope is cleaned
	store.ReleaseAll("s1")

	store.mu.RLock()
	defer store.mu.RUnlock()
	if _, ok := store.refToScope[ref1]; ok {
		t.Error("refToScope should not contain ref1 after ReleaseAll")
	}
	if _, ok := store.refToScope[ref2]; ok {
		t.Error("refToScope should not contain ref2 after ReleaseAll")
	}
	if _, ok := store.refToScope[ref3]; !ok {
		t.Error("refToScope should still contain ref3")
	}
}

// TestStore_RegistryPersistsAcrossBoot (spec regression table, round-1 M3
// fix) is the only direct coverage of pkg/media/registry.go's Save→Load
// round-trip — currently untested on main (verified: LoadRegistry/SaveRegistry
// at registry.go:51,105 had no dedicated test). It asserts that every ref +
// meta registered before a restart still resolves after SaveRegistry writes
// registry.json and a fresh store LoadRegistry's it back. Traces to: SC-008
// (legacy media://<uuid> refs survive restart); the namespace-split backward-
// compatibility guarantee (FR-029). LoadRegistry drops entries whose backing
// file is gone, so the fixtures live under the same OMNIPUS_HOME and persist
// across the two stores.
func TestStore_RegistryPersistsAcrossBoot(t *testing.T) {
	// TempDir() keys off OMNIPUS_HOME; pin it to a per-test dir so
	// registryPath(TempDir()) resolves to a real file and the media files
	// survive between the two stores. t.Setenv auto-restores the prior value.
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)

	dir := filepath.Join(home, "media")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir media dir: %v", err)
	}
	p1 := createTempFile(t, dir, "persist-a.jpg")
	p2 := createTempFile(t, dir, "persist-b.png")

	store1 := NewFileMediaStore()
	// Store schedules a debounced save; Stop at cleanup (before OMNIPUS_HOME is
	// restored) so it cannot fire later into another test's directory.
	t.Cleanup(store1.Stop)
	ref1, err := store1.Store(p1, MediaMeta{
		Filename:      "persist-a.jpg",
		ContentType:   "image/jpeg",
		Source:        "upload:webchat",
		CleanupPolicy: CleanupPolicyForgetOnly,
	}, "scope-persist-a")
	if err != nil {
		t.Fatalf("Store p1: %v", err)
	}
	ref2, err := store1.Store(p2, MediaMeta{
		Filename:    "persist-b.png",
		ContentType: "image/png",
		Source:      "telegram",
	}, "scope-persist-b")
	if err != nil {
		t.Fatalf("Store p2: %v", err)
	}

	// Persist the in-memory ref→path/meta index to disk (atomic temp+rename).
	store1.SaveRegistry()

	// A NEW store in a fresh process would call LoadRegistry at boot
	// (gateway.go boot sequence). NewFileMediaStore does not auto-load.
	store2 := NewFileMediaStore()
	if loadErr := store2.LoadRegistry(); loadErr != nil {
		t.Fatalf("LoadRegistry: %v", loadErr)
	}

	// Both refs must resolve to their original on-disk paths after reload.
	got1, resolveErr := store2.Resolve(ref1)
	if resolveErr != nil {
		t.Fatalf("ref1 %q must resolve after registry reload: %v", ref1, resolveErr)
	}
	if got1 != p1 {
		t.Errorf("Resolve(ref1) = %q, want %q", got1, p1)
	}
	got2, resolveErr2 := store2.Resolve(ref2)
	if resolveErr2 != nil {
		t.Fatalf("ref2 %q must resolve after registry reload: %v", ref2, resolveErr2)
	}
	if got2 != p2 {
		t.Errorf("Resolve(ref2) = %q, want %q", got2, p2)
	}

	// Meta must survive the round-trip.
	_, meta, err := store2.ResolveWithMeta(ref1)
	if err != nil {
		t.Fatalf("ResolveWithMeta(ref1): %v", err)
	}
	if meta.Filename != "persist-a.jpg" {
		t.Errorf("meta.Filename = %q, want %q", meta.Filename, "persist-a.jpg")
	}
	if meta.ContentType != "image/jpeg" {
		t.Errorf("meta.ContentType = %q, want %q", meta.ContentType, "image/jpeg")
	}

	// A ref that was never registered must still fail to resolve (no false
	// positives from a stale/partial registry).
	if _, err := store2.Resolve("media://never-registered"); err == nil {
		t.Error("Resolve must fail for a ref absent from the registry")
	}
}
