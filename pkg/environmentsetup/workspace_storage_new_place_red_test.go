// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

// A workspace-scope environment install must land in the data folder, at
//
//	<data>/toolchains/environment/local/<key>/env      (programs)
//	<data>/toolchains/environment/local/<key>/.install.lock (lifetime lock)
//
// where <key> is the work folder's real path relative to the data folder,
// and "external/<sha256 of the real work path>" for a work folder outside
// the data folder. Nothing may be created inside the work folder any more,
// the old in-work place must be left alone and never read (no migration,
// no fallback), and creation stays confined below the data folder.
//
// Every expected path here is derived from the rules above, never from the
// code under test. Rows that cannot compile before the key function exists
// live in workdir_key_red_test.go and are marked there.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPlaceFixture builds a data folder with one workspace work folder inside
// it, both symlink-resolved, plus an outside folder for planted-symlink and
// external-work rows.
type newPlaceFixture struct {
	Home, Work, Outside string
	// Key is the work folder's real path relative to the data folder.
	Key string
	// EnvRoot, LockPath and CacheRoot are the new places under the data folder.
	EnvRoot, LockPath, CacheRoot string
}

func newWorkspaceFixture(t *testing.T) newPlaceFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	f := newPlaceFixture{
		Home:    filepath.Join(base, "data"),
		Outside: filepath.Join(base, "outside"),
	}
	f.Work = filepath.Join(f.Home, "workspaces", "w1", "work")
	for _, dir := range []string{f.Home, f.Work, f.Outside} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	rel, err := filepath.Rel(f.Home, f.Work)
	require.NoError(t, err)
	f.Key = filepath.ToSlash(rel)
	f.EnvRoot = filepath.Join(f.Home, "toolchains", "environment", "local", filepath.FromSlash(f.Key), "env")
	f.LockPath = filepath.Join(f.Home, "toolchains", "environment", "local", filepath.FromSlash(f.Key), ".install.lock")
	f.CacheRoot = filepath.Join(f.Home, "cache", "documents", filepath.FromSlash(f.Key))
	t.Cleanup(func() {
		// Restore owner writes so the cleanup RemoveAll of a DAC-failure row
		// cannot fail; a failed cleanup is reported, never hidden.
		_ = os.Chmod(filepath.Join(f.Home, "toolchains", "environment", "local"), 0o700)
		_ = os.Chmod(f.Home, 0o700)
	})
	return f
}

// plantOldInWorkEnv installs the OLD in-work place (pre-change state a real
// instance carries): <work>/.omnipus/env/bin/tool plus a planted file that
// must survive every new-scope install untouched.
func plantOldInWorkEnv(t *testing.T, f newPlaceFixture) (oldEnvRoot, plantedFile string) {
	t.Helper()
	oldEnvRoot = filepath.Join(f.Work, ".omnipus", "env")
	bin := filepath.Join(oldEnvRoot, "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "tool"), []byte("old"), 0o755))
	plantedFile = filepath.Join(oldEnvRoot, "planted-marker.txt")
	require.NoError(t, os.WriteFile(plantedFile, []byte("keep-me"), 0o644))
	return oldEnvRoot, plantedFile
}

// plantNewLocalEnv installs the NEW place directly (the end state this change
// must produce and read): <data>/toolchains/environment/local/<key>/env/bin/tool.
func plantNewLocalEnv(t *testing.T, f newPlaceFixture) string {
	t.Helper()
	bin := filepath.Join(f.EnvRoot, "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "tool"), []byte("new"), 0o755))
	return f.EnvRoot
}

// A workspace-scope install creates its destination in the DATA folder at the
// new place, with cache and tmp inside it, and creates NOTHING inside the
// work folder: not the metadata dir, not the lock, not the env subtree.
// RED on the base: the destination is created inside the work folder at
// <work>/.omnipus/env and the lifetime lock at <work>/.omnipus/.install.lock.
func TestBeginInstallWorkspaceCreatesLocalStoreOutsideWorkFolder(t *testing.T) {
	f := newWorkspaceFixture(t)

	target, err := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	require.NoError(t, err)

	assert.Equal(t, f.EnvRoot, target.Prefix(), "prefix must be the data-folder local store")
	assert.Equal(t, filepath.Join(f.EnvRoot, "cache"), target.Cache(), "writable cache stays inside the env prefix")
	assert.Equal(t, filepath.Join(f.EnvRoot, "tmp"), target.Tmp(), "writable tmp stays inside the env prefix")
	grant := target.Grant()
	assert.Equal(t, f.EnvRoot, grant.Root, "the setup child's grant is exactly the new prefix")
	assert.Equal(t, []string{f.EnvRoot}, grant.Writable, "the setup child may write only the new prefix")

	for _, made := range []string{f.EnvRoot, f.LockPath, filepath.Join(f.EnvRoot, "cache"), filepath.Join(f.EnvRoot, "tmp")} {
		info, statErr := os.Stat(made)
		require.NoError(t, statErr, "new-place entry %s must exist while the install is active", made)
		assert.True(t, info.IsDir() || strings.HasSuffix(made, ".install.lock"), "%s has the wrong type", made)
	}
	_, err = os.Stat(filepath.Join(f.Work, ".omnipus"))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing may be created inside the work folder any more")
	require.NoError(t, target.Abort())
}

// workTreeSnapshot records every file and folder below a folder as a
// relative-path -> content map ("dir" for folders), so an equal snapshot
// before and after a step proves the step left the tree byte-identical.
func workTreeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if d.IsDir() {
			snap[filepath.ToSlash(rel)] = "dir"
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		snap[filepath.ToSlash(rel)] = string(data)
		return nil
	}))
	return snap
}

// With an old in-work place present (pre-change state a real instance
// carries), a workspace-scope install leaves the work folder byte-identical:
// the complete list of files and folders below it, contents included, is the
// same while the install is active as before it, and no lock appears there.
// RED on the base: the install creates <work>/.omnipus/env inside the work
// folder.
func TestBeginInstallWorkspaceLeavesPlantedOldInWorkPlaceUntouched(t *testing.T) {
	f := newWorkspaceFixture(t)
	oldEnvRoot, _ := plantOldInWorkEnv(t, f)
	before := workTreeSnapshot(t, f.Work)

	target, err := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	require.NoError(t, err)
	after := workTreeSnapshot(t, f.Work)

	assert.Equal(t, before, after, "the work folder must stay byte-identical while the install is active")
	_, err = os.Stat(filepath.Join(f.Work, ".omnipus", ".install.lock"))
	assert.ErrorIs(t, err, os.ErrNotExist, "the old metadata dir must not gain a lock from a new-scope install")
	_, err = os.Stat(oldEnvRoot)
	require.NoError(t, err, "the old in-work env must be left in place, never deleted")
	require.NoError(t, target.Abort())

	// After the abort the work folder is still exactly what it was before:
	// nothing the install created inside it may survive, and nothing of the
	// old place may have been moved or removed.
	restored := workTreeSnapshot(t, f.Work)
	assert.Equal(t, before, restored, "the work folder must be byte-identical after the abort, too")
}

// The prefix lifetime lock lives beside the new prefix, not in the work
// folder, and still serialises two installs into the same work folder: the
// second begin is refused while the first holds the lock ("as today").
// RED on the lock placement: the lock file appears at <work>/.omnipus/.
func TestBeginInstallWorkspaceLockAtNewPlaceStillSerialises(t *testing.T) {
	f := newWorkspaceFixture(t)

	first, err := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	require.NoError(t, err)

	lockInfo, err := os.Stat(f.LockPath)
	require.NoError(t, err, "the lifetime lock must exist at the new place while an install is active")
	assert.True(t, lockInfo.Mode().IsRegular(), "the lock must be a regular file")
	_, err = os.Stat(filepath.Join(f.Work, ".omnipus", ".install.lock"))
	assert.ErrorIs(t, err, os.ErrNotExist, "no lock may be created inside the work folder")

	second, secondErr := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	require.Error(t, secondErr, "a second install into the same work folder must be refused, as today")
	assert.Contains(t, secondErr.Error(), "another setup is already installing into this workspace",
		"the refusal must name the busy target")
	assert.Nil(t, second, "a refused begin yields no target")
	require.NoError(t, first.Abort())

	// After abort the new lock area is released for the next installer, as
	// the old lock was: the folder remains but the target is free.
	again, againErr := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	require.NoError(t, againErr, "after Abort the work folder must accept a new install, as today")
	require.NoError(t, again.Abort())
}

// Creation stays confined below the data folder: a planted
// <data>/toolchains symlink must be refused, never followed, and nothing may
// be created through it. RED on the base: a workspace install never touches
// the data folder at all, so the planted link is ignored and the destination
// is created inside the work folder instead.
func TestBeginInstallWorkspaceRefusesPlantedToolchainsSymlink(t *testing.T) {
	f := newWorkspaceFixture(t)
	escaped := filepath.Join(f.Outside, "escaped-toolchains")
	require.NoError(t, os.MkdirAll(escaped, 0o700))
	require.NoError(t, os.Symlink(escaped, filepath.Join(f.Home, "toolchains")))

	target, err := BeginInstall(f.Home, f.Work, ScopeWorkspace)
	if err == nil {
		_ = target.Abort()
	}
	require.Error(t, err, "a planted <data>/toolchains symlink must be refused, never followed")

	entries, readErr := os.ReadDir(escaped)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "nothing may be created through the planted link")
	_, statErr := os.Stat(filepath.Join(f.Work, ".omnipus"))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "the refused install must not fall back into the work folder")
}

// A work folder OUTSIDE the data folder gets the external key
// external/<sha256 of its real path>: its programs live under the data
// folder's local store, and nothing is created in the outside work folder.
// RED on the base: the install is created inside the external work folder.
func TestBeginInstallExternalWorkFolderUsesExternalHashKeyInsideDataFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "data")
	require.NoError(t, os.MkdirAll(home, 0o700))
	work := filepath.Join(base, "team-repo")
	require.NoError(t, os.MkdirAll(work, 0o700))
	resolvedWork, err := filepath.EvalSymlinks(work)
	require.NoError(t, err)

	wantKey := externalKeyForTest(t, resolvedWork)
	wantEnvRoot := filepath.Join(home, "toolchains", "environment", "local", "external", wantKey, "env")

	target, err := BeginInstall(home, work, ScopeWorkspace)
	require.NoError(t, err)
	require.NoError(t, target.Abort())

	assert.Equal(t, wantEnvRoot, target.Prefix(), "an external work folder keys as external/<sha256 of its real path>")
	info, err := os.Stat(wantEnvRoot)
	require.NoError(t, err, "the external work folder's env must live inside the data folder")
	assert.True(t, info.IsDir())
	entries, readErr := os.ReadDir(work)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "nothing may be created in a work folder outside the data folder")
}

// The per-turn runtime view reads ONLY the new place: an install there is
// found by the next command, and the old in-work place is never read and
// never falls back (no setting, no second reader).
// RED on the base: the view reads <work>/.omnipus/env and cannot see the new
// place at all.
func TestRuntimeEnvPathsReadsNewLocalStoreAndNeverTheOldPlace(t *testing.T) {
	f := newWorkspaceFixture(t)
	plantOldInWorkEnv(t, f)
	plantNewLocalEnv(t, f)

	env, err := RuntimeEnvPaths(f.Home, f.Work)
	require.NoError(t, err)

	assert.Equal(t, f.EnvRoot, env.WorkspacePrefix, "the workspace env prefix is the data-folder local store")
	assert.Equal(t, []string{f.EnvRoot}, env.ReadExec, "the installed env is read/execute")
	assert.Equal(t, []string{filepath.Join(f.EnvRoot, "bin")}, env.BinDirs, "its conventional bin dir reaches PATH")
	assert.Equal(t, []string{filepath.Join(f.EnvRoot, "cache"), filepath.Join(f.EnvRoot, "tmp")},
		env.Writable, "exactly env/cache and env/tmp are the writable dirs")
	assert.Empty(t, env.Broken)

	_, err = os.Stat(filepath.Join(f.Work, ".omnipus", "env", "bin", "tool"))
	require.NoError(t, err, "fixture: the old in-work env with its tool must exist for this row")
	assert.NotContains(t, env.WorkspacePrefix, filepath.Join("work", ".omnipus"),
		"the old in-work place must never be read or fall back into the view")
	for _, dir := range append(append([]string{}, env.ReadExec...), env.BinDirs...) {
		assert.NotContains(t, dir, filepath.Join("work", ".omnipus"),
			"no read/execute or PATH entry may come from the old in-work place")
	}
}

// Without an install at the new place the workspace half of the view is
// empty even when an old in-work env is present (no fallback). RED on the
// base: the old place fills the view.
func TestRuntimeEnvPathsWorkspaceViewEmptyWhenOnlyOldPlaceExists(t *testing.T) {
	f := newWorkspaceFixture(t)
	plantOldInWorkEnv(t, f)

	env, err := RuntimeEnvPaths(f.Home, f.Work)
	require.NoError(t, err)

	assert.Empty(t, env.WorkspacePrefix, "an old in-work env alone is not an install any more (no migration)")
	assert.Empty(t, env.ReadExec, "no read/execute from the old place")
	assert.Empty(t, env.BinDirs, "no PATH entries from the old place")
	assert.Empty(t, env.Writable, "no writable dirs from the old place")
}

// The data folder spelled through a symlink must behave exactly like the
// real one: the key is computed from the REAL data folder, the destination is
// created at the real place, and the per-turn view finds it from either
// spelling. RED on the base: nothing is created under the data folder.
func TestLinkedDataFolderKeyAndPlacesFollowTheRealDataFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	realHome := filepath.Join(base, "data-real")
	link := filepath.Join(base, "data-link")
	require.NoError(t, os.MkdirAll(realHome, 0o700))
	require.NoError(t, os.Symlink(realHome, link))
	workLinked := filepath.Join(link, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(workLinked, 0o700))

	target, err := BeginInstall(link, workLinked, ScopeWorkspace)
	require.NoError(t, err)
	require.NoError(t, target.Abort())

	wantEnvRoot := filepath.Join(realHome, "toolchains", "environment", "local", "workspaces", "w1", "work", "env")
	assert.Equal(t, wantEnvRoot, target.Prefix(), "the key must be relative to the real data folder")
	info, err := os.Stat(wantEnvRoot)
	require.NoError(t, err)
	assert.True(t, info.IsDir())

	plant := func(t *testing.T) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(wantEnvRoot, "bin"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(wantEnvRoot, "bin", "tool"), []byte("linked"), 0o755))
	}
	plant(t)
	for _, homeSpelling := range []string{link, realHome} {
		env, envErr := RuntimeEnvPaths(homeSpelling, workLinked)
		require.NoError(t, envErr, "the view must resolve from either data-folder spelling")
		assert.Equal(t, wantEnvRoot, env.WorkspacePrefix, "view prefix from spelling %s", homeSpelling)
		assert.NotEmpty(t, env.BinDirs, "the installed bin must reach PATH from spelling %s", homeSpelling)
	}
}

// Positive control: the shared scope is untouched by this change — a shared
// install still allocates its generation under toolchains/environment/shared
// and publishes there. GREEN on the base; must stay green.
func TestSharedScopeStoreUnchangedPositiveControl(t *testing.T) {
	f := newWorkspaceFixture(t)

	target, err := BeginInstall(f.Home, "", ScopeShared)
	require.NoError(t, err)
	wantStore := filepath.Join(f.Home, "toolchains", "environment", "shared")
	assert.Contains(t, target.Prefix(), wantStore, "shared generations stay under the shared store")
	require.NoError(t, os.WriteFile(filepath.Join(target.Prefix(), "payload.txt"), []byte("x"), 0o644))
	result, err := target.Commit()
	require.NoError(t, err)
	assert.Equal(t, result.Dir, target.Prefix())
	// A committed shared generation is published read-only; restore writes so
	// the fixture clean-up can remove it (same contract as unlockForTest).
	t.Cleanup(func() { unlockForTest(filepath.Join(f.Home, "toolchains", "environment", "shared")) })

	valid, broken, err := SharedPublished(f.Home)
	require.NoError(t, err)
	assert.Empty(t, broken)
	require.Len(t, valid, 1)
	assert.Equal(t, result.Generation, valid[0].ID)
}

// externalKeyForTest derives the external key: lowercase hex sha256
// of the work folder's real path. Spec-derived, never read from the code.
func externalKeyForTest(t *testing.T, realWork string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(realWork))
	return hex.EncodeToString(sum[:])
}
