//go:build linux || darwin

package preview

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// linuxDocumentsFolders returns the exact KindDocuments protected-folder slice
// that component.ProtectedFoldersFor(home, component.KindDocuments) produces on
// Linux for executable bin.
func linuxDocumentsFolders(t *testing.T, home, bin string) []component.ProtectedFolder {
	t.Helper()
	resolver := &component.Resolver{Home: home, Executable: bin, GOOS: "linux"}
	slots := resolver.PackagedCandidates(component.KindDocuments)
	require.Len(t, slots, 2, "Linux KindDocuments must have two packaged slots")
	name := component.DisplayName(component.KindDocuments)
	folders := make([]component.ProtectedFolder, 0, len(slots))
	for _, slot := range slots {
		folders = append(folders, component.ProtectedFolder{Name: name, Path: slot})
	}
	return folders
}

func resolvedSelfExecutable(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(self)
	require.NoError(t, err)
	return resolved
}

// TestFirstOverlap_Mode000ShareAncestorRefusesUnrelatedPath reproduces the exact
// CI failure mechanism from run 53295565048 (Go Tests group-2): when a test
// puts <prefix>/share into mode 000 while <prefix>/share/omnipus exists,
// resolveExisting hits EACCES on lstat(<prefix>/share/omnipus), spellings
// returns ok=false, and FirstOverlap/FirstProtectedOverlap refuses EVERY
// unrelated path on Linux as "inside <prefix>/share/omnipus/documents".
func TestFirstOverlap_Mode000ShareAncestorRefusesUnrelatedPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("BLOCKED: requires a non-root user so mode 000 denies traversal")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	bin := filepath.Join(base, "b001", "preview.test")
	share := filepath.Join(base, "share")
	own := filepath.Join(share, "omnipus")
	docs := filepath.Join(own, "documents")
	home := t.TempDir()
	unrelated := filepath.Join(t.TempDir(), "agent-home", "recordings", "2027-01-02_12-27-54")

	folders := linuxDocumentsFolders(t, home, bin)
	require.Equal(t, filepath.Join(base, "documents"), folders[0].Path)
	require.Equal(t, docs, folders[1].Path)

	// 1. Absent share/ -> nil (normal test-binary state).
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"absent share/ must not refuse an unrelated recording path")

	// 2. Normal share/omnipus (0755) -> nil.
	require.NoError(t, os.MkdirAll(own, 0o755))
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"traversable share/omnipus must not refuse an unrelated recording path")

	// 3. Leaf-only documents mode 000 (share still 0755) -> nil: EvalSymlinks
	// only lstats documents itself, which needs +x on parent omnipus, not documents.
	require.NoError(t, os.MkdirAll(docs, 0o755))
	require.NoError(t, os.Chmod(docs, 0o000))
	t.Cleanup(func() { _ = os.Chmod(docs, 0o700) })
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"mode 000 on leaf documents/ alone does not fail EvalSymlinks")

	// 4. Exact CI poison state: ancestor share/ mode 000 while share/omnipus exists
	// (pkg/preview/sf_r2_own_folder_permission_linux_test.go:69 and
	// pkg/preview/pdf_refusal_standalone_reaim_linux_test.go:224).
	require.NoError(t, os.Chmod(share, 0o000))
	t.Cleanup(func() { _ = os.Chmod(share, 0o700) })

	_, evalErr := filepath.EvalSymlinks(docs)
	require.True(t, errors.Is(evalErr, os.ErrPermission),
		"precondition: EvalSymlinks on share/omnipus/documents must fail with EACCES; got %v", evalErr)

	hit := component.FirstProtectedOverlap(folders, unrelated)
	require.NotNil(t, hit, "mode 000 on share/ ancestor must make FirstProtectedOverlap refuse unrelated path")
	require.Equal(t, docs, hit.Path)
	require.Equal(t, component.DisplayName(component.KindDocuments), hit.Name)

	overlap := component.FirstOverlap(docs, []component.WriteRoot{{Path: unrelated}})
	require.NotNil(t, overlap, "mode 000 on share/ ancestor must make FirstOverlap say yes for unrelated path")
	require.Equal(t, unrelated, overlap.Path)

	// 5. Restoring share/ to 0700 clears the refusal immediately.
	require.NoError(t, os.Chmod(share, 0o700))
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"restoring share/ mode 0700 must allow unrelated path again")

	// 6. Dangling symlink at share/omnipus/documents also triggers !rok fail-closed.
	require.NoError(t, os.RemoveAll(docs))
	require.NoError(t, os.Symlink(filepath.Join(base, "missing-target"), docs))
	danglingHit := component.FirstProtectedOverlap(folders, unrelated)
	require.NotNil(t, danglingHit, "dangling symlink at documents must fail closed in FirstProtectedOverlap")
	require.Equal(t, docs, danglingHit.Path)
	require.NoError(t, os.Remove(docs))

	// 7. Normal install.sh swap (atomic rename of documents dir) does not trigger !rok.
	require.NoError(t, os.MkdirAll(docs, 0o755))
	docsNew := filepath.Join(own, "documents.new")
	docsOld := filepath.Join(own, "documents.old")
	require.NoError(t, os.MkdirAll(docsNew, 0o755))
	require.NoError(t, os.Rename(docs, docsOld))
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"absent documents between renames must not refuse unrelated path")
	require.NoError(t, os.Rename(docsNew, docs))
	require.Nil(t, component.FirstProtectedOverlap(folders, unrelated),
		"swapped documents directory must not refuse unrelated path")
}

// TestOwnFolderPermissionLock_DoesNotPoisonSharedBuildSlot verifies that
// staging a mode-000 share ancestor for SF-R2-1 / PDF refusal tests triggers
// EACCES inside the staged world without poisoning the running test binary's
// shared <go-build>/share/omnipus/documents slot seen by parallel packages.
func TestOwnFolderPermissionLock_DoesNotPoisonSharedBuildSlot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("BLOCKED: requires a non-root user so mode 000 denies traversal")
	}
	self := resolvedSelfExecutable(t)
	_, bin, own := stagePrivateOwnWorld(t)
	share := filepath.Dir(own)
	require.NoError(t, os.Chmod(share, 0o000))
	t.Cleanup(func() { _ = os.Chmod(share, 0o700) })

	home := t.TempDir()
	unrelated := filepath.Join(t.TempDir(), "agent-home", "recordings", "2027-01-02_12-27-54")

	// Staged world must actually fail traversal on its own share/omnipus/documents.
	stagedFolders := linuxDocumentsFolders(t, home, bin)
	_, stagedErr := filepath.EvalSymlinks(stagedFolders[1].Path)
	require.ErrorIs(t, stagedErr, os.ErrPermission,
		"staged own-folder lock must deny traversal inside the staged test world")
	stagedHit := component.FirstProtectedOverlap(stagedFolders, unrelated)
	require.NotNil(t, stagedHit,
		"staged mode-000 share must reproduce the FirstProtectedOverlap refusal")
	require.Equal(t, stagedFolders[1].Path, stagedHit.Path)

	// Real test binary's Linux KindDocuments slot must remain clean for concurrent packages.
	realFolders := linuxDocumentsFolders(t, home, self)
	require.NotEqual(t, stagedFolders[1].Path, realFolders[1].Path,
		"staged own folder must be isolated from the running test binary's shared go-build slot")
	require.Nil(t, component.FirstProtectedOverlap(realFolders, unrelated),
		"permission test's mode-000 share must not poison the shared go-build KindDocuments slot")
}
