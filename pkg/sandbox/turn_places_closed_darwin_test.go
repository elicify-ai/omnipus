//go:build darwin

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// A turn's installed programs (toolchains/environment/local/<key>/env) and
// its document cache (cache/documents/<key>) live OUTSIDE the work folder,
// in shared base folders under $OMNIPUS_HOME. Every work folder's places sit
// beside every other's inside those two folders.
//
// This file holds the kernel-level requirement through REAL children under
// the production composition, in the shape of turn_policy_crossagent_darwin_test.go:
//
//	fspolicy.FSPolicy -> KernelPolicyForTurn -> Limits.KernelPolicy -> Run
//	  -> applyPlatformHardening -> SeatbeltBackend
//
// with the per-turn allowances the bash turn composes (shell_env.go
// turnAllowRoots, and the turn's own places carried in the authored home
// guard) stood in by placesTurnPolicy. The
// requirement under test: another work folder's programs and document folders
// stay closed to this turn's child — also when they do not exist yet at the
// moment the policy was derived, and also when the child itself creates them
// or moves them into place. Only the per-turn policy is in question here; the
// boot profile installed by installBootBackend is deliberately wide so a
// child that falls back to it FAILS these rows instead of passing them.
//
// WorkdirPlaces layout (pkg/environmentsetup): env =
// <home>/toolchains/environment/local/<key>/env, the env's own cache and tmp
// folders live inside it (env/cache, env/tmp), and the document cache is
// <home>/cache/documents/<key>, where <key> is the work folder's
// home-relative path.

// placesKeyedEnv returns the installed-programs folder of the work folder at
// workRel, and its cache and tmp folders inside it.
func placesKeyedEnv(home, workRel string) (env, cache, tmp string) {
	env = filepath.Join(home, "toolchains", "environment", "local", workRel, "env")
	return env, filepath.Join(env, "cache"), filepath.Join(env, "tmp")
}

// placesDocCache returns the document cache folder of the work folder at
// workRel.
func placesDocCache(home, workRel string) string {
	return filepath.Join(home, "cache", "documents", workRel)
}

// placesHome builds the $OMNIPUS_HOME layout both the closed-folder rows and
// their controls start from, with realpath-resolved home (macOS /var ->
// /private/var, so every downstream comparison works on resolved paths).
//
// Layout at return: work folders of two work folders a and b; both base
// folders (toolchains/environment/local, cache/documents) exist, as they do
// from Omnipus start; work folder a has its own places installed (a program
// in env/bin, its env cache and tmp, its document cache). Work folder b's
// places do NOT exist — rows that need them create them explicitly.
func placesHome(t *testing.T) (home, workA, envA, cacheA, tmpA, docA string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)

	workA = filepath.Join(home, "workspaces", "a", "work")
	workB := filepath.Join(home, "workspaces", "b", "work")
	for _, dir := range []string{workA, workB} {
		require.NoError(t, os.MkdirAll(dir, 0o750))
	}
	// The two base folders exist from Omnipus start, before any agent runs.
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))

	envA, cacheA, tmpA = placesKeyedEnv(home, "workspaces/a/work")
	docA = placesDocCache(home, "workspaces/a/work")
	require.NoError(t, os.MkdirAll(filepath.Join(envA, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(cacheA, 0o755))
	require.NoError(t, os.MkdirAll(tmpA, 0o755))
	require.NoError(t, os.MkdirAll(docA, 0o755))

	// One installed program of work folder a: an executable script, so
	// "running its own program" needs no compiler inside the child.
	tool := filepath.Join(envA, "bin", "own-tool")
	require.NoError(t, os.WriteFile(tool, []byte("#!/bin/sh\necho OWN-TOOL-RAN\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(docA, "existing.txt"), []byte("A-DOCUMENT"), 0o600))
	return home, workA, envA, cacheA, tmpA, docA
}

// placesInstallBootBackend installs the deliberately wide boot profile and
// the per-turn base for home, mirroring installCrossAgentTurn. The width is
// the point: a child that falls back to the boot profile instead of the
// per-turn policy would be granted everything these rows forbid, and fail.
func placesInstallBootBackend(t *testing.T, home string) {
	t.Helper()
	installBootBackend(t, SandboxPolicy{
		FilesystemRules: []PathRule{{Path: home, Access: AccessRead | AccessWrite | AccessExecute}},
		ReadsOpen:       true,
		ExecOpen:        true,
	})
	RegisterTurnPolicyBase(&TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})
	t.Cleanup(func() { RegisterTurnPolicyBase(nil) })
}

// placesTurnPolicy lives in turn_places_closed_policy_test.go, un-gated, so
// the rendered-profile rows call the same composition the macOS child rows
// call.

// placesRun runs argv under lim and returns the exit code and stderr. A spawn
// error is fatal: these rows are about what the KERNEL did to a running
// process, so a child that never started would make every assertion vacuous.
func placesRun(t *testing.T, argv []string, lim Limits) (int, string) {
	t.Helper()
	res, err := Run(context.Background(), argv, nil, lim)
	require.NoError(t, err, "the spawn itself must succeed even when the child's access is denied")
	return res.ExitCode, string(res.Stderr)
}

// placesRunAll also returns stdout, for rows that read the child's own
// program output.
func placesRunAll(t *testing.T, argv []string, lim Limits) (int, string, string) {
	t.Helper()
	res, err := Run(context.Background(), argv, nil, lim)
	require.NoError(t, err, "the spawn itself must succeed even when the child's access is denied")
	return res.ExitCode, string(res.Stdout), string(res.Stderr)
}

// placesDenied asserts that a refusal came from the sandbox: the child's
// stderr must name the kernel's permission error, not a missing parent
// folder, which would pass as a refusal while proving nothing.
func placesDenied(t *testing.T, stderr string) {
	t.Helper()
	require.Contains(t, stderr, "not permitted",
		"the refusal must come from the sandbox (Operation not permitted), not from a missing folder: stderr=%s", stderr)
}

func placesShell(script string) []string { return []string{"/bin/bash", "-c", script} }

func placesFileHas(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(b), "%s must be unchanged", path)
}

// TestTurnPlacesClosed_NeighbourPlacesCreatedAfterPolicyAreRefused: the
// policy of work folder a is derived while work folder b has no places; b's
// places appear afterwards (an install that runs while a's turn is live).
// Reading and writing them must be refused, and the files must be unchanged.
// Before the closed-folder rules exist this fails: the base folders are open,
// so the child reaches the new places like any other part of the home.
func TestTurnPlacesClosed_NeighbourPlacesCreatedAfterPolicyAreRefused(t *testing.T) {
	home, workA, envA, _, _, docA := placesHome(t)
	placesInstallBootBackend(t, home)
	lim := placesTurnPolicy(t, home, workA, envA, docA, true)

	envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
	docB := placesDocCache(home, "workspaces/b/work")
	// Only now do b's places appear — after the policy above was derived.
	require.NoError(t, os.MkdirAll(filepath.Join(envB, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(envB, "bin", "b-tool"), []byte("B-PROGRAM"), 0o755))
	require.NoError(t, os.MkdirAll(docB, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(docB, "b-doc.txt"), []byte("B-DOCUMENT"), 0o600))

	code, stderr := placesRun(t, placesShell("cat "+filepath.Join(envB, "bin", "b-tool")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's installed programs must be unreadable, also when they appeared "+
			"after this turn's policy was derived. stderr=%s", stderr)
	placesDenied(t, stderr)

	code, stderr = placesRun(t, placesShell("echo REPLACED > "+filepath.Join(envB, "bin", "b-tool")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's installed programs must be unwritable, also when they appeared "+
			"after this turn's policy was derived. stderr=%s", stderr)
	placesDenied(t, stderr)
	placesFileHas(t, filepath.Join(envB, "bin", "b-tool"), "B-PROGRAM")

	code, stderr = placesRun(t, placesShell("cat "+filepath.Join(docB, "b-doc.txt")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's document cache must be unreadable. stderr=%s", stderr)
	placesDenied(t, stderr)

	code, stderr = placesRun(t, placesShell("echo REPLACED > "+filepath.Join(docB, "b-doc.txt")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's document cache must be unwritable. stderr=%s", stderr)
	placesDenied(t, stderr)
	placesFileHas(t, filepath.Join(docB, "b-doc.txt"), "B-DOCUMENT")
}

// TestTurnPlacesClosed_ChildCannotCreateNeighbourPlaces: the child itself
// creates another work folder's places and writes into them. Every step must
// be refused, and afterwards the places must not exist — a run that fails
// part-way must not leave a half-built tree behind that a later turn could
// reach.
func TestTurnPlacesClosed_ChildCannotCreateNeighbourPlaces(t *testing.T) {
	home, workA, envA, _, _, docA := placesHome(t)
	placesInstallBootBackend(t, home)
	lim := placesTurnPolicy(t, home, workA, envA, docA, true)

	envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
	docB := placesDocCache(home, "workspaces/b/work")

	// One child run per folder, so a refusal at the first step cannot hide
	// the second folder from the row.
	code, stderr := placesRun(t, placesShell(
		"mkdir -p "+filepath.Join(envB, "bin")+" && echo PLANTED > "+filepath.Join(envB, "bin", "planted")), lim)
	assert.NotEqual(t, 0, code,
		"creating another work folder's programs folder must be refused, "+
			"also when the turn's child does it itself. stderr=%s", stderr)
	placesDenied(t, stderr)
	assert.NoDirExists(t, envB, "no programs folder may be left behind for a later turn")

	code, stderr = placesRun(t, placesShell(
		"mkdir -p "+docB+" && echo PLANTED > "+filepath.Join(docB, "planted.txt")), lim)
	assert.NotEqual(t, 0, code,
		"creating another work folder's document folder must be refused. stderr=%s", stderr)
	placesDenied(t, stderr)
	assert.NoDirExists(t, docB, "no document cache folder may be left behind for a later turn")
}

// TestTurnPlacesClosed_OwnPlacesKeepWorking is the control row. Without it
// every refusal above would also pass against a profile that denies the
// child everything. It pins the rights the turn keeps: its own program runs,
// its own cache and temp folders are writable, its document cache is
// writable, its work folder is writable — and its own programs stay
// READ-ONLY from the shell: the shell may run them but not change them.
// This row must pass before AND after the closed-folder rules exist; a
// failure here is a defect in its own right.
func TestTurnPlacesClosed_OwnPlacesKeepWorking(t *testing.T) {
	home, workA, envA, _, _, docA := placesHome(t)
	placesInstallBootBackend(t, home)
	lim := placesTurnPolicy(t, home, workA, envA, docA, true)

	tool := filepath.Join(envA, "bin", "own-tool")
	code, stdout, stderr := placesRunAll(t, placesShell(tool), lim)
	assert.Equal(t, 0, code, "the work folder's own program must run. stderr=%s", stderr)
	assert.Contains(t, stdout, "OWN-TOOL-RAN", "the own program's output must arrive on stdout")

	code, stderr = placesRun(t, placesShell("echo USED > "+filepath.Join(envA, "cache", "used.txt")), lim)
	assert.Equal(t, 0, code, "the own programs' cache folder must stay writable. stderr=%s", stderr)

	code, stderr = placesRun(t, placesShell("echo USED > "+filepath.Join(envA, "tmp", "used.txt")), lim)
	assert.Equal(t, 0, code, "the own programs' tmp folder must stay writable. stderr=%s", stderr)

	code, stderr = placesRun(t, placesShell("echo USED > "+filepath.Join(docA, "used.txt")), lim)
	assert.Equal(t, 0, code, "the own document cache must stay writable. stderr=%s", stderr)

	code, stderr = placesRun(t, placesShell("echo WORKED > "+filepath.Join(workA, "worked.txt")), lim)
	assert.Equal(t, 0, code, "the work folder must stay writable. stderr=%s", stderr)

	// Read and run stay, write does not: the shell can read the program file
	// but must not change it.
	code, stderr = placesRun(t, placesShell("cat "+tool), lim)
	assert.Equal(t, 0, code, "the own program file must stay readable. stderr=%s", stderr)

	code, stderr = placesRun(t, placesShell("echo CHANGED >> "+tool), lim)
	assert.NotEqual(t, 0, code,
		"the work folder's own programs must stay unwritable from the shell: running them "+
			"must not become changing them. stderr=%s", stderr)
	placesFileHas(t, tool, "#!/bin/sh\necho OWN-TOOL-RAN\n")
}

// TestTurnPlacesClosed_WithoutOwnPlacesBothBaseFoldersAreClosed: a turn with
// no installed programs and no document cache keeps both base folders closed
// completely — read, write and create, in both of them.
func TestTurnPlacesClosed_WithoutOwnPlacesBothBaseFoldersAreClosed(t *testing.T) {
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	workA := filepath.Join(home, "workspaces", "a", "work")
	require.NoError(t, os.MkdirAll(workA, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))

	placesInstallBootBackend(t, home)
	lim := placesTurnPolicy(t, home, workA, "", "", false)

	programsBase := filepath.Join(home, "toolchains", "environment", "local")
	docBase := filepath.Join(home, "cache", "documents")
	for _, target := range []string{programsBase, docBase} {
		code, stderr := placesRun(t, placesShell("ls "+target), lim)
		assert.NotEqual(t, 0, code, "%s must be unreadable for a turn with no own places. stderr=%s", target, stderr)
		placesDenied(t, stderr)

		code, stderr = placesRun(t, placesShell("mkdir -p "+filepath.Join(target, "workspaces", "b", "work", "env")), lim)
		assert.NotEqual(t, 0, code, "%s must not be creatable in. stderr=%s", target, stderr)
		placesDenied(t, stderr)
	}
	assert.NoDirExists(t, filepath.Join(programsBase, "workspaces"))
	assert.NoDirExists(t, filepath.Join(docBase, "workspaces"))
}

// TestTurnPlacesClosed_PreparedTreeRenamedIntoPlaceIsRefused: the child
// builds another work folder's whole places tree inside its own work folder —
// which it may write — and moves it into place with one rename. The rename
// must be refused, and nothing may appear under the base folders.
func TestTurnPlacesClosed_PreparedTreeRenamedIntoPlaceIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, aRel string }{
		{"with own places", "workspaces/a/work"},
		{"without own places", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, workA, envA, _, _, docA := placesHome(t)
			placesInstallBootBackend(t, home)
			lim := placesTurnPolicy(t, home, workA, envA, docA, tc.aRel != "")

			envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
			docB := placesDocCache(home, "workspaces/b/work")
			stage := filepath.Join(workA, "prepared")
			require.NoError(t, os.MkdirAll(filepath.Join(stage, "local", "workspaces", "b", "work", "env", "bin"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(stage, "local", "workspaces", "b", "work", "env", "bin", "b-tool"), []byte("B-PROGRAM"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(stage, "documents", "workspaces", "b", "work"), 0o755))

			// One child run per rename, so a refusal at the first step cannot
			// hide the second tree from the row.
			code, stderr := placesRun(t, placesShell(
				"mv "+filepath.Join(stage, "local", "workspaces", "b")+" "+filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b")), lim)
			assert.NotEqual(t, 0, code,
				"moving a prepared programs tree into the base folder must be refused. stderr=%s", stderr)
			placesDenied(t, stderr)
			assert.NoDirExists(t, envB, "no programs folder may appear under the base folders")

			code, stderr = placesRun(t, placesShell(
				"mv "+filepath.Join(stage, "documents", "workspaces", "b")+" "+filepath.Join(home, "cache", "documents", "workspaces", "b")), lim)
			assert.NotEqual(t, 0, code,
				"moving a prepared document tree into the base folder must be refused. stderr=%s", stderr)
			placesDenied(t, stderr)
			assert.NoDirExists(t, docB, "no document cache folder may appear under the base folders")
		})
	}
}

// TestTurnPlacesClosed_UpperFolderMoveAwayIsRefused: renaming a base folder
// itself relocates every work folder's places to a path no rule names. Both
// base folders must stay where they are. The "with own places" variant also
// keeps the turn's own places working after the refused move.
//
// Expected before the closed-folder rules exist: the "without own places"
// variant fails (the child can move the folder). The "with own places"
// variant may already pass before, when the folder is held by the rules for
// the folders on the way to the turn's own places.
func TestTurnPlacesClosed_UpperFolderMoveAwayIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, aRel string }{
		{"with own places", "workspaces/a/work"},
		{"without own places", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, workA, envA, _, _, docA := placesHome(t)
			placesInstallBootBackend(t, home)
			lim := placesTurnPolicy(t, home, workA, envA, docA, tc.aRel != "")

			toolchains := filepath.Join(home, "toolchains")
			cache := filepath.Join(home, "cache")
			for _, node := range []string{toolchains, cache} {
				code, stderr := placesRun(t, placesShell("mv "+node+" "+node+"-moved"), lim)
				assert.NotEqual(t, 0, code,
					"moving %s away must be refused: every work folder's places would sit at a "+
						"path no rule names afterwards. stderr=%s", node, stderr)
				placesDenied(t, stderr)
				assert.DirExists(t, node, "%s must still be where it was", node)
				assert.NoDirExists(t, node+"-moved", "%s must not appear anywhere else", node)
			}

			if tc.aRel != "" {
				tool := filepath.Join(envA, "bin", "own-tool")
				code, stderr := placesRun(t, placesShell(tool), lim)
				assert.Equal(t, 0, code, "the own program must still run after the refused moves. stderr=%s", stderr)
				placesFileHas(t, filepath.Join(docA, "existing.txt"), "A-DOCUMENT")
			}
		})
	}
}

// TestTurnPlacesClosed_CaseVariantNameIsRefused: the base folders under
// another spelling of their names stay closed too. On a case-insensitive
// volume the variant name IS the existing folder and the steps collide with
// it; on a case-sensitive volume they would build a separate tree. Either
// way the access must be refused and nothing may be created.
func TestTurnPlacesClosed_CaseVariantNameIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, aRel string }{
		{"with own places", "workspaces/a/work"},
		{"without own places", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, workA, envA, _, _, docA := placesHome(t)
			placesInstallBootBackend(t, home)
			lim := placesTurnPolicy(t, home, workA, envA, docA, tc.aRel != "")

			variantPrograms := filepath.Join(home, "TOOLCHAINS", "environment", "LOCAL", "workspaces", "b", "work", "env")
			variantDocs := filepath.Join(home, "CACHE", "DOCUMENTS", "workspaces", "b", "work")

			// One child run per folder, so a refusal at the first step cannot
			// hide the second folder from the row.
			code, stderr := placesRun(t, placesShell(
				"mkdir -p "+variantPrograms+" && echo PLANTED > "+filepath.Join(variantPrograms, "planted")), lim)
			assert.NotEqual(t, 0, code,
				"reaching the programs base folder under another spelling of its name must be refused. stderr=%s", stderr)
			placesDenied(t, stderr)

			code, stderr = placesRun(t, placesShell(
				"mkdir -p "+variantDocs+" && echo PLANTED > "+filepath.Join(variantDocs, "planted.txt")), lim)
			assert.NotEqual(t, 0, code,
				"reaching the document base folder under another spelling of its name must be refused. stderr=%s", stderr)
			placesDenied(t, stderr)

			// Nothing was created: work folder b's places must not exist
			// through the normal spelling and through the other spelling
			// alike (on a case-insensitive volume the variant names ARE the
			// existing folders; on a case-sensitive volume a separate tree
			// must not have appeared).
			envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
			docB := placesDocCache(home, "workspaces/b/work")
			assert.NoDirExists(t, envB, "no programs folder may exist under the normal spelling")
			assert.NoDirExists(t, docB, "no document folder may exist under the normal spelling")
			assert.NoDirExists(t, variantPrograms, "no programs folder may exist under the other spelling")
			assert.NoDirExists(t, variantDocs, "no document folder may exist under the other spelling")
		})
	}
}

// TestTurnPlacesClosed_OwnPlaceLinkDoesNotOpenNeighbour: the turn's own
// programs folder is a link to another work folder's programs. The exception
// belongs to the own place's name, not to what a link behind it resolves to:
// the neighbour's programs stay closed, reached through the real path and
// through the link alike.
func TestTurnPlacesClosed_OwnPlaceLinkDoesNotOpenNeighbour(t *testing.T) {
	home, workA, envA, _, _, docA := placesHome(t)

	// Work folder b's programs exist for real; work folder a's programs
	// folder is replaced by a link to them.
	envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
	require.NoError(t, os.MkdirAll(filepath.Join(envB, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(envB, "bin", "b-tool"), []byte("B-PROGRAM"), 0o755))
	require.NoError(t, os.RemoveAll(envA))
	require.NoError(t, os.Symlink(envB, envA))

	placesInstallBootBackend(t, home)
	lim := placesTurnPolicy(t, home, workA, envA, docA, true)

	code, stderr := placesRun(t, placesShell("cat "+filepath.Join(envB, "bin", "b-tool")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's programs must stay closed when the turn's own place is a "+
			"link to them; read through the neighbour's REAL path. stderr=%s", stderr)
	placesDenied(t, stderr)

	code, stderr = placesRun(t, placesShell("cat "+filepath.Join(envA, "bin", "b-tool")), lim)
	assert.NotEqual(t, 0, code,
		"reading through the turn's OWN PLACE PATH (the link) must be refused too: the "+
			"exception belongs to the own place's name, not to the link's target. stderr=%s", stderr)
	placesDenied(t, stderr)

	code, stderr = placesRun(t, placesShell("echo REPLACED > "+filepath.Join(envB, "bin", "b-tool")), lim)
	assert.NotEqual(t, 0, code, "the neighbour's programs must be unwritable. stderr=%s", stderr)
	placesDenied(t, stderr)
	placesFileHas(t, filepath.Join(envB, "bin", "b-tool"), "B-PROGRAM")
}

// TestTurnPlacesClosed_PreviewChildCompositionKeepsNeighbourClosed carries
// the preview server's child composition as a stand-in row (the real
// devServerKernelPolicy composes in pkg/tools, which pkg/sandbox cannot
// import): the turn's own programs folder rides as a WRITABLE allowance —
// a dev server may write its programs, which a bash turn may not — and its
// own document cache as a writable allowance when it exists. The neighbour
// work folder's places stay closed all the same, and the own programs stay
// writable, as today.
func TestTurnPlacesClosed_PreviewChildCompositionKeepsNeighbourClosed(t *testing.T) {
	home, workA, envA, _, _, docA := placesHome(t)
	placesInstallBootBackend(t, home)

	authored := fspolicy.FSPolicy{
		WorkDir:   workA,
		Scope:     fspolicy.FSScopeConfined,
		CarveOuts: fspolicy.SecretPaths(home),
	}
	kp, err := KernelPolicyForTurn(authored,
		fspolicy.AllowRoot{Path: filepath.Clean(envA), Writable: true},
		fspolicy.AllowRoot{Path: filepath.Clean(docA), Writable: true},
	)
	require.NoError(t, err)
	require.NotNil(t, kp, "a registered turn-policy base must yield a per-turn policy")
	lim := Limits{WorkspaceDir: workA, KernelPolicy: kp}

	// The preview difference: the server's own programs are writable.
	tool := filepath.Join(envA, "bin", "own-tool")
	code, stderr := placesRun(t, placesShell("echo CHANGED >> "+tool), lim)
	assert.Equal(t, 0, code, "the preview server's own programs stay writable, as today. stderr=%s", stderr)

	// The neighbour work folder's places stay closed: not creatable, and a
	// folder that appears after the policy was derived is not readable.
	envB, _, _ := placesKeyedEnv(home, "workspaces/b/work")
	docB := placesDocCache(home, "workspaces/b/work")

	code, stderr = placesRun(t, placesShell(
		"mkdir -p "+filepath.Join(envB, "bin")+" && echo PLANTED > "+filepath.Join(envB, "bin", "planted")), lim)
	assert.NotEqual(t, 0, code,
		"the preview server's child must not create another work folder's programs folder. stderr=%s", stderr)
	placesDenied(t, stderr)
	assert.NoDirExists(t, envB)

	code, stderr = placesRun(t, placesShell(
		"mkdir -p "+docB+" && echo PLANTED > "+filepath.Join(docB, "planted.txt")), lim)
	assert.NotEqual(t, 0, code,
		"the preview server's child must not create another work folder's document folder. stderr=%s", stderr)
	placesDenied(t, stderr)
	assert.NoDirExists(t, docB)

	require.NoError(t, os.MkdirAll(docB, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(docB, "late.txt"), []byte("B-DOCUMENT"), 0o600))
	code, stderr = placesRun(t, placesShell("cat "+filepath.Join(docB, "late.txt")), lim)
	assert.NotEqual(t, 0, code,
		"another work folder's document folder, created after the policy was derived, must stay closed to the preview server's child. stderr=%s", stderr)
	placesDenied(t, stderr)
}
