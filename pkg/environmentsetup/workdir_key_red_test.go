// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

// COMPILE-BLOCKED RED FILE — read before touching.
//
// Every row in this file exercises the ONE key function this change is
// assumed to add to pkg/environmentsetup:
//
//	func WorkdirKey(appDataRoot, workDir string) (string, error)
//
// The function does not exist on the base commit, so this file DOES NOT
// COMPILE until the developer adds it — that build failure, naming this
// symbol, is the row's failing assertion (loud, never a skip). The rows
// themselves become the function's specification:
//
//   - the key is the work folder's REAL (symlink-resolved) path relative to
//     the REAL (symlink-resolved) data folder, slash-separated;
//   - a work folder whose real path is not inside the data folder keys as
//     "external/" + lowercase hex sha256 of its real path;
//   - two different work folders never produce the same key;
//   - the key never leaves its base folder: never absolute, never "..", and
//     safe to join under toolchains/environment/local and cache/documents.
//
// These rows are the ONLY place that names the assumed symbol. Every other
// new row in this change derives its expected paths itself, so renaming or
// splitting the function touches this file only.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keyFixture builds a data folder (optionally through a symlink) with
// work folders spelled out by rels (relative to the data folder) and returns
// their resolved paths.
type keyFixture struct {
	Real, Link string // data folder; Link "" when unlinked
}

func keyFixtureUnder(t *testing.T, link bool) keyFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	f := keyFixture{Real: filepath.Join(base, "data")}
	require.NoError(t, os.MkdirAll(f.Real, 0o700))
	if link {
		f.Link = filepath.Join(base, "data-link")
		require.NoError(t, os.Symlink(f.Real, f.Link))
	}
	return f
}

func (f keyFixture) dir(t *testing.T, rel string) string {
	t.Helper()
	p := filepath.Join(f.Real, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(p, 0o700))
	return p
}

func wantKey(t *testing.T, f keyFixture, realWork string) string {
	t.Helper()
	rel, err := filepath.Rel(f.Real, realWork)
	require.NoError(t, err)
	return filepath.ToSlash(rel)
}

func externalKey(realWork string) string {
	sum := sha256.Sum256([]byte(realWork))
	return "external/" + hex.EncodeToString(sum[:])
}

// The three in-data-folder shapes this change covers: a workspace work
// folder, a child workspace work folder, and an agent home. Exact keys,
// derived from the rules in the file comment above.
func TestWorkdirKey_InDataFolderShapesAreTheRealRelativePath(t *testing.T) {
	f := keyFixtureUnder(t, false)
	cases := []struct{ name, rel string }{
		{"workspace work folder", "workspaces/w1/work"},
		{"child workspace work folder", "workspaces/w1/children/c1/work"},
		{"agent home", "agents/a1"},
		{"isolated copy inside the data folder", "workspaces/w1/resume/task-9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := f.dir(t, tc.rel)
			got, err := WorkdirKey(f.Real, work)
			require.NoError(t, err)
			assert.Equal(t, tc.rel, got, "the key is the real path relative to the data folder")
		})
	}
}

// A work folder outside the data folder keys as external/<sha256 of its real
// path>, computed over the RESOLVED path.
func TestWorkdirKey_FolderOutsideDataFolderUsesExternalHash(t *testing.T) {
	f := keyFixtureUnder(t, false)
	base := filepath.Dir(f.Real)
	outside := filepath.Join(base, "team-repo")
	require.NoError(t, os.MkdirAll(outside, 0o700))
	resolved, err := filepath.EvalSymlinks(outside)
	require.NoError(t, err)

	got, err := WorkdirKey(f.Real, outside)
	require.NoError(t, err)
	assert.Equal(t, externalKey(resolved), got)
	assert.True(t, strings.HasPrefix(got, "external/"), "an external key is namespaced under external/")
	assert.Len(t, strings.TrimPrefix(got, "external/"), 64, "the hash is a full sha256 hex digest")
}

// A work folder that is itself a symlink pointing OUTSIDE the data folder is
// keyed by its real (target) path: external/<sha256 of the target>.
func TestWorkdirKey_SymlinkedWorkFolderFollowsItsRealPath(t *testing.T) {
	f := keyFixtureUnder(t, false)
	base := filepath.Dir(f.Real)
	target := filepath.Join(base, "real-tree")
	require.NoError(t, os.MkdirAll(target, 0o700))
	resolvedTarget, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	linked := filepath.Join(f.Real, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(filepath.Dir(linked), 0o700))
	require.NoError(t, os.Symlink(target, linked))

	got, err := WorkdirKey(f.Real, linked)
	require.NoError(t, err)
	assert.Equal(t, externalKey(resolvedTarget), got,
		"a symlinked work folder keys as its real path, never its linked spelling")
}

// The data folder spelled through a symlink gives the same keys as the real
// spelling, from both work-folder spellings.
func TestWorkdirKey_LinkedDataFolderResolvesToTheRealBase(t *testing.T) {
	f := keyFixtureUnder(t, true)
	workLinked := filepath.Join(f.Link, "workspaces", "w1", "work")
	workReal := filepath.Join(f.Real, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(workReal, 0o700))
	want := wantKey(t, f, workReal)

	fromReal, err := WorkdirKey(f.Real, workReal)
	require.NoError(t, err)
	fromLinkHome, err := WorkdirKey(f.Link, workReal)
	require.NoError(t, err)
	fromLinkWork, err := WorkdirKey(f.Link, workLinked)
	require.NoError(t, err)

	assert.Equal(t, want, fromReal)
	assert.Equal(t, want, fromLinkHome, "a linked data-folder spelling yields the same key")
	assert.Equal(t, want, fromLinkWork, "a linked work-folder spelling yields the same key")
}

// Two different work folders never produce the same key — including an
// in-folder folder and an outside folder, and two outside folders.
func TestWorkdirKey_TwoDifferentFoldersNeverShareAKey(t *testing.T) {
	f := keyFixtureUnder(t, false)
	w1 := f.dir(t, "workspaces/w1/work")
	w2 := f.dir(t, "workspaces/w2/work")
	child := f.dir(t, "workspaces/w1/children/c1/work")
	base := filepath.Dir(f.Real)
	out1 := filepath.Join(base, "repo-a")
	out2 := filepath.Join(base, "repo-b")
	for _, dir := range []string{out1, out2} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}

	keys := map[string]bool{}
	for _, work := range []string{w1, w2, child, out1, out2} {
		got, err := WorkdirKey(f.Real, work)
		require.NoError(t, err, "work folder %s", work)
		assert.Falsef(t, keys[got], "work folders %s and an earlier one share the key %q", work, got)
		keys[got] = true
	}
}

// No key leaves its base folder: never absolute, never "..", and safe under
// both destination bases. Checked for in-folder, external and symlinked
// shapes alike.
func TestWorkdirKey_NeverLeavesItsBaseFolder(t *testing.T) {
	f := keyFixtureUnder(t, false)
	base := filepath.Dir(f.Real)
	outside := filepath.Join(base, "repo-x")
	require.NoError(t, os.MkdirAll(outside, 0o700))
	target := filepath.Join(base, "real-y")
	require.NoError(t, os.MkdirAll(target, 0o700))
	linked := filepath.Join(f.Real, "agents", "a2")
	require.NoError(t, os.MkdirAll(filepath.Join(f.Real, "agents"), 0o700))
	require.NoError(t, os.Symlink(target, linked))

	for _, work := range []string{f.dir(t, "workspaces/w9/work"), f.dir(t, "agents/a3"), outside, linked} {
		got, err := WorkdirKey(f.Real, work)
		require.NoError(t, err, "work folder %s", work)
		assert.False(t, filepath.IsAbs(got), "key %q for %s must not be absolute", got, work)
		assert.False(t, strings.Contains(got, ".."), "key %q for %s must not contain .. segments", got, work)
		for _, baseRel := range []string{"toolchains/environment/local", "cache/documents"} {
			joined := filepath.Join(f.Real, filepath.FromSlash(baseRel), filepath.FromSlash(got))
			rel, relErr := filepath.Rel(f.Real, joined)
			require.NoError(t, relErr)
			assert.Falsef(t, strings.HasPrefix(rel, ".."), "key %q escapes %s", got, baseRel)
		}
	}
}

// A work folder that does not exist or is not a directory is an error, never
// a guessed key (the destinations are derived from real paths only).
func TestWorkdirKey_MissingOrNonDirectoryWorkFolderIsAnError(t *testing.T) {
	f := keyFixtureUnder(t, false)
	missing := filepath.Join(f.Real, "workspaces", "gone", "work")

	_, err := WorkdirKey(f.Real, missing)
	require.Error(t, err, "a missing work folder has no real path to key")

	notDir := filepath.Join(f.Real, "flat-file")
	require.NoError(t, os.WriteFile(notDir, []byte("x"), 0o644))
	_, err = WorkdirKey(f.Real, notDir)
	require.Error(t, err, "a work folder that is not a directory is refused")
}

// Sorting a set of keys under each destination base stays grouped and
// readable: one workspace's whole key subtree is one folder (deleting a
// workspace is then one folder), so a delete can
// remove local/workspaces/<id> and catch every nested work folder. Pinned as
// the ordering property of the readable-path choice.
func TestWorkdirKey_KeysOfOneWorkspaceSortUnderOneFolder(t *testing.T) {
	f := keyFixtureUnder(t, false)
	rels := []string{
		"workspaces/ws-a/work",
		"workspaces/ws-a/children/c1/work",
		"workspaces/ws-a/children/c2/work",
		"workspaces/ws-b/work",
	}
	keys := make([]string, 0, len(rels))
	for _, rel := range rels {
		work := f.dir(t, rel)
		got, err := WorkdirKey(f.Real, work)
		require.NoError(t, err)
		keys = append(keys, got)
	}
	sort.Strings(keys)
	for _, k := range keys[:3] {
		assert.True(t, strings.HasPrefix(k, "workspaces/ws-a/"),
			"every ws-a key must sort inside one folder, got %q", k)
	}
}
