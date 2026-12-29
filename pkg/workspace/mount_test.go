// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// Tests for the workspace mount lifecycle (spec FR-5 through FR-8, ADR-063
// D4/D6). Build tags: goolm,stdjson (CGO_ENABLED=0).
// Run: CGO_ENABLED=0 go test -tags goolm,stdjson -run 'Mount' -p 1 ./pkg/workspace/

package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testWorkspaceSeq gives every newTestWorkspace call a unique id, even when
// called more than once from the SAME test (t.Name() alone is identical for
// every call within one (sub)test, which would otherwise silently collide
// two "different" test workspaces onto one file).
var testWorkspaceSeq atomic.Uint64

// newTestWorkspace seeds a minimal, valid workspace record under home and
// returns its id.
func newTestWorkspace(t *testing.T, home string) string {
	t.Helper()
	seq := testWorkspaceSeq.Add(1)
	id := sanitizeForID(t.Name()) + "-" + strconv.FormatUint(seq, 10)
	now := time.Now().UTC().Format(time.RFC3339)
	ws := Workspace{ID: id, Name: "Test", Status: "active", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, saveWorkspaceRecord(home, ws))
	return id
}

func sanitizeForID(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			out = append(out, r)
		default:
			out = append(out, '-')
		}
	}
	return string(out)
}

// ---------------------------------------------------------------------------
// FR-5.2 — name validation and collisions
// ---------------------------------------------------------------------------

func TestValidateMountName(t *testing.T) {
	cases := []struct {
		name    string
		valid   bool
		wantErr error
	}{
		{name: "client-repo", valid: true},
		{name: "a", valid: true},
		{name: "", valid: false, wantErr: ErrInvalidMountName},
		{name: "..", valid: false, wantErr: ErrInvalidMountName},
		{name: "../escape", valid: false, wantErr: ErrInvalidMountName},
		{name: "foo/bar", valid: false, wantErr: ErrInvalidMountName},
		{name: `foo\bar`, valid: false, wantErr: ErrInvalidMountName},
		{name: "foo..bar", valid: false, wantErr: ErrInvalidMountName},
		{name: ".", valid: false, wantErr: ErrInvalidMountName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateMountName(tc.name)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.True(t, errors.Is(err, tc.wantErr), "got %v, want wrapping %v", err, tc.wantErr)
		})
	}
}

// TestCreateMount_NameCollisions is test-dataset #7/#8/#9: a traversal name
// is rejected, a name colliding with an existing work/ entry is rejected,
// and creating the same mount name twice is rejected.
func TestCreateMount_NameCollisions(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)
	target := t.TempDir()

	t.Run("#7 traversal name rejected", func(t *testing.T) {
		_, _, err := CreateMount(home, id, "../escape", target)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrInvalidMountName))
	})

	t.Run("#8 collides with existing work/ entry", func(t *testing.T) {
		workDir, err := EnsureWorkDir(home, id)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(workDir, "already-here.txt"), []byte("x"), 0o600))

		_, _, err = CreateMount(home, id, "already-here.txt", target)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrMountNameCollision), "got %v", err)
	})

	t.Run("#9 two mounts, same name", func(t *testing.T) {
		otherTarget := t.TempDir()
		_, _, err := CreateMount(home, id, "dupe", target)
		require.NoError(t, err)

		_, _, err = CreateMount(home, id, "dupe", otherTarget)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrMountNameCollision), "got %v", err)
	})
}

// ---------------------------------------------------------------------------
// FR-5.3/FR-5.4 — realpath resolution and symlink materialization
// ---------------------------------------------------------------------------

func TestCreateMount_MaterializesSymlinkToResolvedPath(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)

	// target itself contains a symlinked component so realpath-resolution is
	// actually exercised (FR-5.3: "resolved via realpath at creation time —
	// the resolved form is what is stored").
	realTarget := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(realTarget, "hello.txt"), []byte("hi"), 0o600))
	aliasParent := t.TempDir()
	alias := filepath.Join(aliasParent, "alias")
	require.NoError(t, os.Symlink(realTarget, alias))

	m, warning, err := CreateMount(home, id, "proj", alias)
	require.NoError(t, err)
	require.Empty(t, warning)
	require.Equal(t, "proj", m.Name)

	resolvedRealTarget, err := filepath.EvalSymlinks(realTarget)
	require.NoError(t, err)
	require.Equal(t, resolvedRealTarget, m.HostPath, "HostPath must be the REALPATH-resolved form, not the raw alias path")

	workDir, err := SafeWorkDir(home, id)
	require.NoError(t, err)
	linkPath := filepath.Join(workDir, "proj")
	fi, err := os.Lstat(linkPath)
	require.NoError(t, err, "work/proj must exist")
	require.True(t, fi.Mode()&os.ModeSymlink != 0, "work/proj must be a symlink (FR-5.4)")

	// Read through the symlink and confirm it really reaches the operator's
	// content — the mount is functionally live, not just recorded.
	data, err := os.ReadFile(filepath.Join(linkPath, "hello.txt"))
	require.NoError(t, err)
	require.Equal(t, "hi", string(data))

	// The record persisted to disk carries the same resolved HostPath.
	loaded, ok := LoadMounts(home, id)
	require.True(t, ok)
	require.Len(t, loaded, 1)
	require.Equal(t, m, loaded[0])
}

// ---------------------------------------------------------------------------
// FR-7.5 — $OMNIPUS_HOME refusal, including the symlink form (#11/#11a/#12)
// ---------------------------------------------------------------------------

func TestCheckMountTarget_RefusesOmnipusHome(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "entities", "agents"), 0o700))

	t.Run("#11 target IS omnipus home", func(t *testing.T) {
		_, _, err := CheckMountTarget(home, home)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrMountRefused))
	})

	t.Run("#11a target INSIDE omnipus home (entities/)", func(t *testing.T) {
		_, _, err := CheckMountTarget(filepath.Join(home, "entities"), home)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrMountRefused))
	})

	t.Run("#12 target is a SYMLINK to omnipus home", func(t *testing.T) {
		parent := t.TempDir()
		sneaky := filepath.Join(parent, "sneaky")
		require.NoError(t, os.Symlink(home, sneaky))

		_, _, err := CheckMountTarget(sneaky, home)
		require.Error(t, err, "a symlink to $OMNIPUS_HOME must be refused too (FR-7.5) — the form nobody reaches for directly is the one that matters")
		require.True(t, errors.Is(err, ErrMountRefused))
	})

	t.Run("CreateMount end-to-end refuses the symlink form", func(t *testing.T) {
		id := newTestWorkspace(t, home)
		parent := t.TempDir()
		sneaky := filepath.Join(parent, "sneaky2")
		require.NoError(t, os.Symlink(home, sneaky))

		_, _, err := CreateMount(home, id, "sneaky-mount", sneaky)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrMountRefused))

		// Nothing must have been materialized or persisted on the refusal
		// path.
		workDir := WorkDir(home, id)
		_, statErr := os.Lstat(filepath.Join(workDir, "sneaky-mount"))
		require.True(t, errors.Is(statErr, os.ErrNotExist), "refused mount must not leave a symlink on disk")
		mounts, _ := LoadMounts(home, id)
		require.Empty(t, mounts)
	})
}

// ---------------------------------------------------------------------------
// FR-7.6/FR-7.4 — warn and allow for $HOME / broad targets (#13/#14)
// ---------------------------------------------------------------------------

func TestCheckMountTarget_WarnsAndAllowsBroadTargets(t *testing.T) {
	// omnipusHome nested under a fake "$HOME" — mirrors the real default
	// install shape (~/.omnipus).
	fakeHome := t.TempDir()
	omnipusHome := filepath.Join(fakeHome, ".omnipus")
	require.NoError(t, os.MkdirAll(omnipusHome, 0o700))

	t.Run("#13 target is $HOME (contains omnipus home)", func(t *testing.T) {
		resolved, warning, err := CheckMountTarget(fakeHome, omnipusHome)
		require.NoError(t, err, "must NOT be refused (operator decision: warn and allow applies to all but the omnipus directory)")
		require.NotEmpty(t, warning, "must warn — mounting a target that contains $OMNIPUS_HOME")
		resolvedFakeHome, evalErr := filepath.EvalSymlinks(fakeHome)
		require.NoError(t, evalErr)
		require.Equal(t, resolvedFakeHome, resolved)
		require.Equal(t, fmt.Sprintf("%q is a large folder. Agents in this workspace can change files in this whole folder. Attach a smaller folder if you can.", resolvedFakeHome), warning)
	})

	t.Run("the same folder gets the same warning when the data folder lies elsewhere", func(t *testing.T) {
		t.Setenv("HOME", fakeHome)
		t.Setenv("USERPROFILE", fakeHome) // Windows
		elsewhere := filepath.Join(t.TempDir(), "omnipus")
		require.NoError(t, os.MkdirAll(elsewhere, 0o700))

		_, contains, err := CheckMountTarget(fakeHome, omnipusHome)
		require.NoError(t, err)
		resolved, warning, err := CheckMountTarget(fakeHome, elsewhere)
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("%q is a large folder. Agents in this workspace can change files in this whole folder. Attach a smaller folder if you can.", resolved), warning)
		require.Equal(t, contains, warning)
	})

	if runtime.GOOS == "windows" {
		t.Skip("#14 (mount target '/') is POSIX-specific; Windows has no single filesystem root")
	}
	// §3.2 (founder 2026-11-05) supersedes the 2026-08-12 warn-and-allow
	// ruling for targets that contain a program folder: / contains every
	// packaged slot LOCATION — protected whether or not anything is
	// installed there — so it is refused even on a bare host, while #13's
	// fake $HOME (a temp tree holding no slot location) stays warn-and-allow.
	t.Run("#14 target is / (refused: it contains a §3.2 program folder location)", func(t *testing.T) {
		_, warning, err := CheckMountTarget("/", omnipusHome)
		assertProgramFolderRefusal(t, err, rendererSlotCandidates(t))
		require.Empty(t, warning, "a refused mount must not also warn-and-allow")
	})
}

// rendererSlotCandidates derives the packaged slot LOCATIONS from the spec §10
// layout applied to this test binary's own location — never from the
// production enumeration — so the §3.2 expectations stay independent of the
// code under test. Slots are protected whether or not anything is installed
// in them (§3.2), so the paths need not exist.
func rendererSlotCandidates(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		exe = resolved
	}
	exeDir := filepath.Dir(exe)
	candidates := []string{filepath.Join(exeDir, "..", "pdfium")}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, filepath.Join(exeDir, "..", "..", "..", "pdfium"))
	} else {
		candidates = append(candidates, filepath.Join(exeDir, "..", "share", "omnipus", "pdfium"))
	}
	return candidates
}

// rendererSlotOverlapsTarget reports whether the §3.2 refusal must fire for a
// mount target whose RESOLVED path is resolvedTarget: the target is, lies
// inside, or contains one of the spec-derived slot locations.
func rendererSlotOverlapsTarget(t *testing.T, resolvedTarget string) bool {
	t.Helper()
	for _, slot := range rendererSlotCandidates(t) {
		resolvedSlot := filepath.Clean(slot)
		if resolved, err := filepath.EvalSymlinks(resolvedSlot); err == nil {
			resolvedSlot = resolved
		}
		if isWithinOrEqualPath(resolvedTarget, resolvedSlot) || isWithinOrEqualPath(resolvedSlot, resolvedTarget) {
			return true
		}
	}
	return false
}

// programMountRefusal is §3.2's fixed mount-refusal sentence, spelled
// out here rather than imported so this internal test file carries its own
// independent copy of the oracle text.
func programMountRefusal(name, folder string) string {
	return fmt.Sprintf("that folder cannot be mounted: it is, contains or lies inside the %s program folder (%s), "+
		"and agents can never get write access there. Mount a folder that does not include it.", name, folder)
}

// assertProgramFolderRefusal pins the §3.2 mount refusal: ErrMountRefused
// carrying the program-folder error — never the older data-directory or
// operating-system guard — with the exact fixed sentence whose folder is one
// of the spec-derived slot locations and whose component name pairs with it.
func assertProgramFolderRefusal(t *testing.T, err error, candidates []string) {
	t.Helper()
	require.Error(t, err, "§3.2: a target overlapping a program folder location must be refused")
	require.ErrorIs(t, err, ErrMountRefused)
	assert.NotContains(t, err.Error(), "operating-system directory", "the refusal must be the §3.2 one, not the D-117 system guard")
	assert.NotContains(t, err.Error(), "data directory", "the refusal must be the §3.2 one, not the FR-7.5 data-directory guard")
	var program *ProgramFolderError
	require.ErrorAs(t, err, &program)
	require.Equal(t, programMountRefusal(program.Component, program.Folder), program.Reason(),
		"the fixed §3.2 sentence must be the reason word-for-word")
	require.Contains(t, candidates, program.Folder, "the named folder must be a spec-derived slot location")
	require.Equal(t, "pdfium", filepath.Base(program.Folder), "the named folder must be the §10 slot leaf")
	require.Equal(t, "PDF renderer", program.Component, "§3.2 names the renderer component in the sentence")
}

// TestCreateMount_HomeGrantsWriteButOmnipusHomeStaysProtected is the
// CreateMount-level companion to pkg/fspolicy's
// TestIsCarveOut_IgnoresAllowedRoots (the structural FR-7.7 proof) — this
// confirms the MOUNT ITSELF materializes normally for a $HOME-shaped target
// (warn-and-allow, FR-7.6) while never touching anything under
// $OMNIPUS_HOME on disk.
func TestCreateMount_HomeGrantsWriteButOmnipusHomeStaysProtected(t *testing.T) {
	// fakeHome stands in for the operator's real $HOME; omnipusHome — a
	// child of it, matching the real default install shape (~/.omnipus) —
	// is what CreateMount is actually given as its `home` (=$OMNIPUS_HOME)
	// parameter, exactly as production wires it (the workspace store root
	// and the refusal/warning check's anchor are the SAME value).
	fakeHome := t.TempDir()
	omnipusHome := filepath.Join(fakeHome, ".omnipus")
	require.NoError(t, os.MkdirAll(omnipusHome, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(omnipusHome, "master.key"), []byte("secret"), 0o600))

	id := newTestWorkspace(t, omnipusHome)

	m, warning, err := CreateMount(omnipusHome, id, "home-mount", fakeHome)
	require.NoError(t, err)
	require.NotEmpty(t, warning, "mounting a target that CONTAINS $OMNIPUS_HOME must warn (FR-7.6)")

	resolvedFakeHome, evalErr := filepath.EvalSymlinks(fakeHome)
	require.NoError(t, evalErr)
	require.Equal(t, resolvedFakeHome, m.HostPath)

	// The grant is real: master.key is reachable THROUGH the mount symlink
	// at the plain filesystem level (no policy enforced at this layer) —
	// this is exactly why fspolicy's own carve-out check must (and, per the
	// sibling test, does) ignore AllowedRoots entirely.
	workDir, err := SafeWorkDir(omnipusHome, id)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(workDir, "home-mount", ".omnipus", "master.key"))
	require.NoError(t, err)
	require.Equal(t, "secret", string(data))
}

// ---------------------------------------------------------------------------
// FR-8.2/FR-8.3/FR-8.5 — broken mounts are inert, never recreated, never
// silently re-bound
// ---------------------------------------------------------------------------

func TestMountStatus_BrokenTargetNeverRecreated(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)
	target := t.TempDir()

	m, _, err := CreateMount(home, id, "gone", target)
	require.NoError(t, err)
	require.Equal(t, "ok", MountStatus(m))

	// Simulate the target vanishing (unplugged drive, deleted folder,
	// restored on another machine — FR-8.2/FR-8.5).
	require.NoError(t, os.RemoveAll(target))

	require.Equal(t, "broken", MountStatus(m))

	// FR-8.3: NEVER silently recreated as an empty directory.
	_, statErr := os.Stat(target)
	require.True(t, errors.Is(statErr, os.ErrNotExist), "a broken mount's target must NEVER be silently recreated")

	// Calling MountStatus again must not change that.
	require.Equal(t, "broken", MountStatus(m))
	_, statErr = os.Stat(target)
	require.True(t, errors.Is(statErr, os.ErrNotExist))
}

// TestMountStatus_NeverSilentlyRebound is #24: a same-named path existing
// elsewhere (or even recreated at a DIFFERENT location that happens to
// share the mount's leaf name) must never cause the mount to silently
// re-point at it. HostPath is immutable once stored; only the live status
// check changes.
func TestMountStatus_NeverSilentlyRebound(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)

	targetParent := t.TempDir()
	target := filepath.Join(targetParent, "myproj")
	require.NoError(t, os.Mkdir(target, 0o700))

	m, _, err := CreateMount(home, id, "proj", target)
	require.NoError(t, err)
	originalHostPath := m.HostPath

	require.NoError(t, os.RemoveAll(target))
	require.Equal(t, "broken", MountStatus(m))

	// A DIFFERENT directory elsewhere on disk that happens to share the leaf
	// name "myproj" — this must have zero effect on the stored mount.
	otherParent := t.TempDir()
	otherSameLeafName := filepath.Join(otherParent, "myproj")
	require.NoError(t, os.Mkdir(otherSameLeafName, 0o700))

	loaded, ok := LoadMounts(home, id)
	require.True(t, ok)
	require.Len(t, loaded, 1)
	require.Equal(t, originalHostPath, loaded[0].HostPath, "HostPath must NEVER change on its own — FR-8.5 forbids silent re-binding")
	require.NotEqual(t, otherSameLeafName, loaded[0].HostPath)
	require.Equal(t, "broken", MountStatus(loaded[0]), "still broken — the coincidentally-same-named directory elsewhere must not resurrect it")
}

// ---------------------------------------------------------------------------
// FR-8.4 — two workspaces may mount the same folder
// ---------------------------------------------------------------------------

func TestCreateMount_TwoWorkspacesSameTarget(t *testing.T) {
	home := t.TempDir()
	idA := newTestWorkspace(t, home)
	idB := newTestWorkspace(t, home)
	target := t.TempDir()

	mA, _, errA := CreateMount(home, idA, "shared", target)
	require.NoError(t, errA)
	mB, _, errB := CreateMount(home, idB, "shared", target)
	require.NoError(t, errB, "FR-8.4: two workspaces MAY mount the same folder, no locking/coordination")

	require.Equal(t, mA.HostPath, mB.HostPath)
}

// ---------------------------------------------------------------------------
// FR-8.6 — deleting/removing a workspace never touches the mounted folder
// ---------------------------------------------------------------------------

func TestDeleteMount_NeverTouchesTargetContents(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)
	target := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(target, "keep-me.txt"), []byte("operator data"), 0o600))

	_, _, err := CreateMount(home, id, "proj", target)
	require.NoError(t, err)

	require.NoError(t, DeleteMount(home, id, "proj"))

	// The operator's folder and its contents must be fully intact.
	data, err := os.ReadFile(filepath.Join(target, "keep-me.txt"))
	require.NoError(t, err)
	require.Equal(t, "operator data", string(data))

	// The symlink and the record are both gone.
	workDir := WorkDir(home, id)
	_, statErr := os.Lstat(filepath.Join(workDir, "proj"))
	require.True(t, errors.Is(statErr, os.ErrNotExist))
	mounts, _ := LoadMounts(home, id)
	require.Empty(t, mounts)

	// Deleting again is a clean not-found, not a panic/second removal.
	err = DeleteMount(home, id, "proj")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrMountNotFound))
}

// TestWorkspaceDirectoryRemoval_NeverTouchesMountTarget is #22/FR-8.6's
// whole-workspace-deletion shape: pkg/gateway's handleWorkspaceDelete
// unconditionally os.RemoveAll's the workspace directory (which contains
// work/<mountName>, a symlink). This proves the underlying mechanism
// directly: os.RemoveAll on a tree containing a symlink NEVER follows it —
// it only unlinks the link entry itself — so the operator's real folder and
// every file inside it survive a full workspace-directory wipe.
func TestWorkspaceDirectoryRemoval_NeverTouchesMountTarget(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)
	target := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(target, "important.txt"), []byte("do not delete"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(target, "subdir"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(target, "subdir", "nested.txt"), []byte("also keep"), 0o600))

	_, _, err := CreateMount(home, id, "client-repo", target)
	require.NoError(t, err)

	wsDir := WorkspaceDir(home, id)
	require.NoError(t, os.RemoveAll(wsDir), "mirrors pkg/gateway's unconditional workspace-directory wipe on delete")

	_, statErr := os.Stat(wsDir)
	require.True(t, errors.Is(statErr, os.ErrNotExist), "the workspace's own directory must be gone")

	data, err := os.ReadFile(filepath.Join(target, "important.txt"))
	require.NoError(t, err, "the operator's mounted folder must survive a full workspace-directory delete (FR-8.6)")
	require.Equal(t, "do not delete", string(data))
	nested, err := os.ReadFile(filepath.Join(target, "subdir", "nested.txt"))
	require.NoError(t, err)
	require.Equal(t, "also keep", string(nested))
}

// ---------------------------------------------------------------------------
// FR-6.1/FR-6.3 — grants: AllowedMountRoots
// ---------------------------------------------------------------------------

func TestAllowedMountRoots(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)

	require.Nil(t, AllowedMountRoots(home, id), "no mounts yet -> nil, not an empty non-nil slice")

	targetA := t.TempDir()
	targetB := t.TempDir()
	mA, _, err := CreateMount(home, id, "a", targetA)
	require.NoError(t, err)
	mB, _, err := CreateMount(home, id, "b", targetB)
	require.NoError(t, err)

	roots := AllowedMountRoots(home, id)
	require.ElementsMatch(t, []string{mA.HostPath, mB.HostPath}, roots)

	// FR-6.3: mounts apply to every agent on the workspace — AllowedMountRoots
	// takes no agent parameter at all, so there is no per-agent filtering to
	// even get wrong.
}

func TestAllowedMountRoots_IncludesBrokenMount(t *testing.T) {
	home := t.TempDir()
	id := newTestWorkspace(t, home)
	target := t.TempDir()

	m, _, err := CreateMount(home, id, "proj", target)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(target))
	require.Equal(t, "broken", MountStatus(m))

	roots := AllowedMountRoots(home, id)
	require.Contains(t, roots, m.HostPath, "a broken mount still contributes a grant — nothing resolves there so nothing is writable, and this avoids a second drifting notion of 'live'")
}

// ---------------------------------------------------------------------------
// FR-6.4 — the mount boundary falls out of realpath resolution
// ---------------------------------------------------------------------------

// TestMountBoundary_RealpathResolutionDistinguishesEscapes verifies, using
// the exact containment primitive (isWithinOrEqualPath) and realpath
// resolution (filepath.EvalSymlinks) this package uses, that a symlink
// planted INSIDE a mounted directory and pointing OUTSIDE every granted
// root resolves to a location the containment check correctly rejects —
// while a symlink pointing to a location genuinely inside a granted root is
// correctly accepted. This is the mechanism spec FR-6.4 says "falls out of
// realpath resolution rather than needing new logic" — this test is the
// verification the spec asks for, at the level this package owns (the live
// enforcement call site, pkg/tools.ResolvePath's isWithinAnyRoot, is owned
// by a different wave and reuses the identical containment idiom — see
// resolvepath.go's own isWithinWorkspace/isWithinAnyRoot).
func TestMountBoundary_RealpathResolutionDistinguishesEscapes(t *testing.T) {
	mountRoot := t.TempDir() // the granted root (a mount's resolved HostPath)
	sibling := t.TempDir()   // NOT granted
	require.NoError(t, os.WriteFile(filepath.Join(sibling, "escaped.txt"), []byte("x"), 0o600))

	home, err := os.UserHomeDir()
	require.NoError(t, err)

	cases := []struct {
		name       string
		makeTarget func(t *testing.T) string // returns an absolute path INSIDE mountRoot to realpath-resolve and test
		wantInside bool
	}{
		{
			name: "plain file inside the mount",
			makeTarget: func(t *testing.T) string {
				p := filepath.Join(mountRoot, "plain.txt")
				require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
				return p
			},
			wantInside: true,
		},
		{
			name: "symlink to a sibling directory (escape)",
			makeTarget: func(t *testing.T) string {
				link := filepath.Join(mountRoot, "escape-link")
				require.NoError(t, os.Symlink(sibling, link))
				return filepath.Join(link, "escaped.txt")
			},
			wantInside: false,
		},
		{
			name: "symlink to $HOME (escape)",
			makeTarget: func(t *testing.T) string {
				link := filepath.Join(mountRoot, "home-link")
				require.NoError(t, os.Symlink(home, link))
				return link
			},
			wantInside: false,
		},
		{
			name: "symlink chain that stays inside the mount",
			makeTarget: func(t *testing.T) string {
				realDir := filepath.Join(mountRoot, "real-target")
				require.NoError(t, os.Mkdir(realDir, 0o700))
				link1 := filepath.Join(mountRoot, "link1")
				require.NoError(t, os.Symlink(realDir, link1))
				link2 := filepath.Join(mountRoot, "link2")
				require.NoError(t, os.Symlink(link1, link2))
				return link2
			},
			wantInside: true,
		},
		{
			name: "symlink chain that escapes at the last hop",
			makeTarget: func(t *testing.T) string {
				link1 := filepath.Join(mountRoot, "chain1")
				require.NoError(t, os.Symlink(sibling, link1))
				link2 := filepath.Join(mountRoot, "chain2")
				require.NoError(t, os.Symlink(link1, link2))
				return link2
			},
			wantInside: false,
		},
		{
			name: "relative ../.. escape",
			makeTarget: func(t *testing.T) string {
				nested := filepath.Join(mountRoot, "a", "b")
				require.NoError(t, os.MkdirAll(nested, 0o700))
				// Lexically escapes mountRoot entirely via "..".
				return filepath.Join(nested, "..", "..", "..", filepath.Base(sibling))
			},
			wantInside: false,
		},
	}

	resolvedMountRoot, err := filepath.EvalSymlinks(mountRoot)
	require.NoError(t, err)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.makeTarget(t)
			resolved, evalErr := filepath.EvalSymlinks(filepath.Clean(target))
			if evalErr != nil {
				// A target that doesn't exist on disk (the ../.. lexical
				// escape case, which points outside any tree this test
				// created) cannot be realpath-resolved by definition —
				// that is itself the correct "not inside" outcome: it can
				// never be classified as inside the granted root.
				require.False(t, tc.wantInside, "EvalSymlinks failed for a case expected to resolve inside the mount: %v", evalErr)
				return
			}
			inside := isWithinOrEqualPath(resolved, resolvedMountRoot)
			require.Equal(t, tc.wantInside, inside, "resolved=%q root=%q", resolved, resolvedMountRoot)
		})
	}
}

// TestMountBoundary_HardlinkEscape_DocumentedGap is FR-6.5: "A hardlink
// inside a mount pointing outside it is a KNOWN, DOCUMENTED GAP — a
// hardlink has no separate path to resolve." This test asserts the gap
// exists (a hardlink is indistinguishable from a plain file by path alone)
// so it is never mistaken for coverage this package provides.
func TestMountBoundary_HardlinkEscape_DocumentedGap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Link semantics differ enough on Windows to not be worth asserting the POSIX gap here")
	}
	mountRoot := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "real.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside content"), 0o600))

	hardlinkInMount := filepath.Join(mountRoot, "looks-local.txt")
	if err := os.Link(outsideFile, hardlinkInMount); err != nil {
		t.Skipf("hardlinks not supported across these two temp dirs on this filesystem: %v", err)
	}

	// The documented gap: os.Lstat/EvalSymlinks on the hardlink path shows
	// nothing distinguishing it from an ordinary file physically inside the
	// mount — there is no symlink to resolve and no second path to compare
	// against. Realpath-based containment (isWithinOrEqualPath) therefore
	// reports it as "inside" the mount even though its content is shared
	// with a file that lives entirely outside it.
	resolved, err := filepath.EvalSymlinks(hardlinkInMount)
	require.NoError(t, err)
	resolvedMountRoot, err := filepath.EvalSymlinks(mountRoot)
	require.NoError(t, err)
	require.True(t, isWithinOrEqualPath(resolved, resolvedMountRoot),
		"documents the FR-6.5 gap: a hardlink's path is indistinguishable from an ordinary in-mount file to any path-based containment check")

	// Proof this is a REAL content-sharing gap, not just a naming quirk:
	// writing through the "local-looking" path mutates the outside file.
	require.NoError(t, os.WriteFile(hardlinkInMount, []byte("mutated via the mount"), 0o600))
	mutated, err := os.ReadFile(outsideFile)
	require.NoError(t, err)
	require.Equal(t, "mutated via the mount", string(mutated), "FR-6.5 gap confirmed: a write through the hardlink inside the mount reached a file OUTSIDE it")
}

// ---------------------------------------------------------------------------
// UAT 2026-09-13 D-117 — system directories are refused; /tmp and per-user
// homes are broad (warned), on real paths as well as typed ones. Office
// preview §3.2 (founder 2026-11-05) supersedes the broad warn-and-allow for
// exactly one case: a broad tree that contains a packaged slot LOCATION
// (protected whether or not anything is installed) is refused — whichever
// broad folder holds this test binary's own build tree, on macOS and Linux
// CI alike, is derived from the spec §10 layout, not from the environment.
// ---------------------------------------------------------------------------

func TestCheckMountTarget_D117_SystemDirsRefusedBroadDirsWarned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX system-directory layout")
	}
	omnipusHome := filepath.Join(t.TempDir(), ".omnipus")
	require.NoError(t, os.MkdirAll(omnipusHome, 0o700))

	for _, sys := range []string{"/etc", "/usr", "/private"} {
		if _, err := os.Stat(sys); err != nil {
			continue
		}
		_, _, err := CheckMountTarget(sys, omnipusHome)
		require.Error(t, err, "%s must be refused", sys)
		require.True(t, errors.Is(err, ErrMountRefused), "%s: %v", sys, err)
		assert.Contains(t, err.Error(), "operating-system directory")
	}

	for _, broad := range []string{"/tmp", "/opt", "/Users", "/home"} {
		if _, err := os.Stat(broad); err != nil {
			continue
		}
		broadResolved, evalErr := filepath.EvalSymlinks(broad)
		require.NoError(t, evalErr, "%s", broad)
		resolved, warning, err := CheckMountTarget(broad, omnipusHome)
		if rendererSlotOverlapsTarget(t, broadResolved) {
			// This broad tree contains one of the test binary's own packaged
			// slot locations, so §3.2 refuses the mount where the old
			// warn-and-allow ruling would have allowed it.
			t.Logf("%s: contains a spec-derived slot location (binary %s) — expecting the §3.2 refusal", broad, func() string { exe, _ := os.Executable(); return exe }())
			assertProgramFolderRefusal(t, err, rendererSlotCandidates(t))
			assert.Empty(t, warning, "%s: a refused mount must not also warn-and-allow", broad)
			continue
		}
		require.NoError(t, err, "%s is broad, not refused (warn-and-allow)", broad)
		assert.NotEmpty(t, warning, "%s (resolved %s) must carry a breadth warning", broad, resolved)
		assert.True(t, IsBroadMountTarget(resolved), "IsBroadMountTarget must agree on the real path %s", resolved)
	}

	// Somebody's home directory is broad even though it is not on any list.
	if home, err := os.UserHomeDir(); err == nil {
		assert.True(t, IsBroadMountTarget(filepath.Clean(home)))
	}
	assert.True(t, IsBroadMountTarget("/Users/somebody"))
	assert.True(t, IsBroadMountTarget("/home/somebody"))

	// A subdirectory of a system tree is neither refused nor broad.
	sub := t.TempDir()
	_, warning, err := CheckMountTarget(sub, omnipusHome)
	require.NoError(t, err)
	assert.Empty(t, warning)
	assert.False(t, IsSystemMountTarget(sub))
}

// ---------------------------------------------------------------------------
// Claude review 2026-09-14 C9 (+ CI go-test #2) — isSystemMountTarget must
// (a) never classify the CURRENT process's own home as a system directory
// (the root-running CI worker has $HOME=/root, which made the broad-target
// warn-and-allow test fail as a refusal), (b) fold letter case the way
// pkg/sandbox's comparisonForms/pathCoversFold does (/PRIVATE/etc, /system,
// /USR must be refused on case-insensitive APFS), and (c) refuse DIRECT
// CHILDREN of the refused tree roots (/etc/ssh, /usr/bin, /var/root,
// /Library/LaunchDaemons) without refusing arbitrary deeper user paths
// (a mount of /Applications/Subdir must stay allowed; so must every
// t.TempDir()-shaped target, which on macOS lives deep inside
// /private/var/folders).
// ---------------------------------------------------------------------------

// pickSystemRoot returns an existing, stat-able system root for this OS so
// end-to-end CheckMountTarget tests are deterministic on darwin, linux and
// the root-running CI worker alike.
func pickSystemRoot(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX system-directory layout")
	}
	for _, candidate := range []string{"/usr", "/etc", "/Library", "/root"} {
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate
		}
	}
	t.Skip("no stat-able system root on this host")
	return ""
}

func TestCheckMountTarget_OwnHomeIsNeverASystemTarget(t *testing.T) {
	sysRoot := pickSystemRoot(t)
	omnipusHome := filepath.Join(t.TempDir(), ".omnipus")
	require.NoError(t, os.MkdirAll(omnipusHome, 0o700))

	// The current process's own home — even when it IS a system root — gets
	// the broad-target WARNING, not the refusal (CI go-test #2: on the
	// root-running worker $HOME is /root). This is the exact shape
	// TestRequestMount_BroadTargetWarnsInsteadOfRefusing drives.
	t.Setenv("HOME", sysRoot)
	resolved, warning, err := CheckMountTarget(sysRoot, omnipusHome)
	require.NoError(t, err, "the process's own home must warn-and-allow even when it is a system root: %v", err)
	assert.NotEmpty(t, warning, "the own-home exemption must fall through to the broad-target warning")
	assert.Equal(t, sysRoot, resolved)
	assert.False(t, IsSystemMountTarget(resolved), "the classifier itself must not call the own home a system dir")

	// Another user's home — same path, HOME pointed elsewhere — stays
	// REFUSED (the D-117 case, unchanged): the exemption is keyed on the
	// CURRENT process's own home only.
	t.Setenv("HOME", t.TempDir())
	_, _, err = CheckMountTarget(sysRoot, omnipusHome)
	require.Error(t, err, "a system root that is NOT the current process's own home must stay refused")
	assert.True(t, errors.Is(err, ErrMountRefused), "got %v", err)
}

// TestIsSystemMountTarget_CaseFoldedSpellings pins the folding at the
// classifier level so it is deterministic on every filesystem: the refusal
// must not depend on how the operator spelled the path on a case-insensitive
// volume (Claude review verified /PRIVATE/etc, /system and /USR pass on
// APFS before this fix).
func TestIsSystemMountTarget_CaseFoldedSpellings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX system-directory layout")
	}
	for _, spelling := range []string{"/ETC", "/PRIVATE/etc", "/Usr", "/USR", "/system", "/System", "/PRIVATE/VAR"} {
		assert.True(t, IsSystemMountTarget(spelling),
			"%s is a case-variant spelling of a system root and must be refused on a case-insensitive filesystem", spelling)
	}
	for _, spelling := range []string{"/ETC/ssh", "/USR/bin", "/VAR/root", "/LIBRARY/LaunchDaemons"} {
		assert.True(t, IsSystemMountTarget(spelling),
			"%s is a case-folded direct child of a system root and must be refused", spelling)
	}
}

// TestIsSystemMountTarget_DirectChildrenRefusedDeeperPathsAllowed pins the
// depth rule: the system tree root and its DIRECT children are refused;
// anything deeper is a user path and stays allowed.
func TestIsSystemMountTarget_DirectChildrenRefusedDeeperPathsAllowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX system-directory layout")
	}
	for _, child := range []string{"/etc/ssh", "/usr/bin", "/var/root", "/Library/LaunchDaemons", "/usr/local", "/private/var/root"} {
		assert.True(t, IsSystemMountTarget(child), "%s is a direct child of a system root and must be refused", child)
	}
	for _, deep := range []string{
		"/Applications/Subdir",              // broad root's child: allowed, not system
		"/Applications/Utilities/Deep/Nest", // arbitrary depth under a broad root
		"/etc/ssh/subdir",                   // deeper than direct child: a user path, allowed
		"/usr/local/src/project",            // deeper than direct child: allowed
		"/private/var/folders/ab/abcd/T/x",  // macOS t.TempDir() shape: allowed
		"/opt/toolbox",                      // /opt is broad, not system
	} {
		assert.False(t, IsSystemMountTarget(deep), "%s is deeper than a direct child of any system root and must stay allowed", deep)
	}
}

// The carve-out that keeps the depth rule from re-refusing the deliberately
// warn-and-allow tmp family: /tmp resolves to /private/tmp on macOS, which
// is a DIRECT CHILD of the system root /private — it must still be judged
// broad (warned), never refused (UAT 2026-09-13 D-117).
func TestIsSystemMountTarget_TmpFamilyStaysBroadNotRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX system-directory layout")
	}
	for _, tmp := range []string{"/tmp", "/private/tmp", "/var/tmp", "/private/var/tmp"} {
		assert.False(t, IsSystemMountTarget(tmp), "%s must never be refused by the system-dir rule", tmp)
		assert.True(t, IsBroadMountTarget(tmp), "%s must still be classified broad (warn-and-allow)", tmp)
	}
}

// End-to-end: the deep user path mounts without refusal and without warning,
// and (on darwin, where /Applications/Utilities exists) so does a real
// broad-root child.
func TestCheckMountTarget_DeepUserPathsStillMount(t *testing.T) {
	omnipusHome := filepath.Join(t.TempDir(), ".omnipus")
	require.NoError(t, os.MkdirAll(omnipusHome, 0o700))

	deep := t.TempDir() // on macOS: /private/var/folders/... — deep inside a system tree
	_, warning, err := CheckMountTarget(deep, omnipusHome)
	require.NoError(t, err, "an arbitrary deep user path inside a system tree must stay mountable: %v", err)
	assert.Empty(t, warning)

	if runtime.GOOS == "darwin" {
		_, warning, err = CheckMountTarget("/Applications/Utilities", omnipusHome)
		require.NoError(t, err, "a child of the broad /Applications root must stay mountable: %v", err)
		assert.Empty(t, warning, "/Applications/Utilities is not itself broad — allowed, no warning")
	}
}
