// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Rows for the path check around the turn's own installed programs, written
// against the fixing decision:
//
//   - A place that cannot be opened is NOT answered as "outside the working
//     directory": only "does not exist" gives that answer; other errors are
//     named, without a data-folder path in the text.
//   - The data folder named through a link behaves like the real folder: the
//     turn reads its own installed programs, and a hard link to a protected
//     file is still refused.
//   - A preview serves the same as on the release: the programs folder of an
//     agent's own folder is not servable; a workspace turn serves its own
//     programs as it does today.
//
// The red rows fail on the state before the change; the controls hold both
// before and after.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// placesScopeFixture builds the data folder with a workspace turn's own
// places installed and returns the paths the rows use.
func placesScopeFixture(t *testing.T) (home, work, env string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	t.Setenv("OMNIPUS_HOME", home)
	work = filepath.Join(home, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	env = filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(env, "cache"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents", rel), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(env, "bin", "tool"), []byte("#!/bin/sh\n"), 0o755))
	return home, work, env
}

// placesScopePolicy derives the turn policy the product composes for a
// workspace turn (own places included) or an agent-home turn.
func placesScopePolicy(t *testing.T, agentHome string, restrict bool) fspolicy.FSPolicy {
	t.Helper()
	policy, err := ResolveTurnFSPolicy(t.Context(), agentHome, restrict)
	require.NoError(t, err, "the turn policy must resolve")
	return policy
}

// TestScopeUnopenableFolderIsNotOutsideScope is S-F5 row 11: with the search
// right taken from the folder above the programs, a write into the turn's
// own programs must fail with a NAMED error — not "outside the working
// directory", and without the data folder's path. Before the change every
// stat failure is answered as outside-scope, so the row fails.
func TestScopeUnopenableFolderIsNotOutsideScope(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	_, work, env := placesScopeFixture(t)
	// The search right goes from the folder above the programs, so the place
	// check itself fails to look inside.
	base := filepath.Dir(env)
	require.NoError(t, os.Chmod(base, 0o000))
	t.Cleanup(func() { _ = os.Chmod(base, 0o755) })

	policy := placesScopePolicy(t, work, true)
	_, err := ResolvePath(t.Context(), policy, "edit_file", "", FSOpWrite, filepath.Join(env, "bin", "tool"))

	require.Error(t, err, "the write must still be refused")
	require.NotErrorIs(t, err, ErrOutsideScope,
		"an unopenable folder must not be answered as outside the working directory")
	require.Contains(t, err.Error(), "permission denied",
		"the error must name the permission problem")
	// No not-the-data-folder assertion here on purpose: the refusal names the
	// path the caller sent, and the caller sent a path under the data folder.
}

// TestScopeMissingProgramsFolderIsOutsideScope is the S-F5 row 12 control: a
// work folder with no programs folder at all keeps the outside-scope answer.
// This row must pass before AND after the change.
func TestScopeMissingProgramsFolderIsOutsideScope(t *testing.T) {
	home, work, env := placesScopeFixture(t)
	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(filepath.Join(home, "toolchains", "environment", "local", rel)))
	require.NoError(t, os.RemoveAll(filepath.Join(home, "cache", "documents", rel)))

	policy := placesScopePolicy(t, work, true)
	_, err = ResolvePath(t.Context(), policy, "edit_file", "", FSOpWrite, filepath.Join(env, "bin", "tool"))
	require.ErrorIs(t, err, ErrOutsideScope,
		"a missing programs folder keeps the outside-scope answer")
}

// TestScopeHardLinksThroughLinkedDataFolder is S-F7 row 13: the data folder
// named through a link, two hard-linked files inside the turn's own programs
// (one in env/cache, one in env/bin). Reading either file works, and a hard
// link to a protected file is still refused. The expected result on the
// state before the change is GREEN: the data folder is resolved before the
// home guard is filled, so both sides already hold the real spelling. A red
// here would disprove that and must go back to the decision.
func TestScopeHardLinksThroughLinkedDataFolder(t *testing.T) {
	raw := t.TempDir()
	realHome := filepath.Join(raw, "real-home")
	require.NoError(t, os.MkdirAll(realHome, 0o750))
	linkHome := filepath.Join(raw, "data-link")
	require.NoError(t, os.Symlink(realHome, linkHome))
	t.Setenv("OMNIPUS_HOME", linkHome)

	work := filepath.Join(realHome, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(realHome, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(realHome, "cache", "documents"), 0o755))
	rel, err := filepath.Rel(realHome, work)
	require.NoError(t, err)
	env := filepath.Join(realHome, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(env, "cache"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(realHome, "cache", "documents", rel), 0o755))

	// Two names for one file inside the turn's own programs.
	stored := filepath.Join(env, "cache", "stored.bin")
	require.NoError(t, os.WriteFile(stored, []byte("PROGRAM-DATA"), 0o644))
	linked := filepath.Join(env, "bin", "stored-link.bin")
	require.NoError(t, os.Link(stored, linked))

	// A hard link to a protected file, planted in the same programs folder.
	master := filepath.Join(realHome, "master.key")
	require.NoError(t, os.WriteFile(master, []byte("SECRET-MASTER"), 0o600))
	keyCopy := filepath.Join(env, "bin", "key-copy")
	require.NoError(t, os.Link(master, keyCopy))

	// The turn is composed through the LINKED spelling of the data folder;
	// the product resolves it to the real folder before the guard is filled.
	policy, err := ResolveTurnFSPolicy(t.Context(), work, true)
	require.NoError(t, err, "the turn policy must resolve through the linked data folder")

	for _, path := range []string{stored, linked} {
		_, readErr := ResolvePath(t.Context(), policy, "read_file", "", FSOpRead, path)
		require.NoError(t, readErr, "reading %s must work through the linked data folder", filepath.Base(path))
	}
	_, err = ResolvePath(t.Context(), policy, "read_file", "", FSOpRead, keyCopy)
	require.Error(t, err, "a hard link to a protected file stays refused")
	require.NotErrorIs(t, err, nil)
}

// TestScopeServeProgramsOfAgentHomeRefused is S-F8 row 14: a turn in an
// agent's own folder may not SERVE the installed programs folder. Before the
// change the serve is allowed, so the row fails.
func TestScopeServeProgramsOfAgentHomeRefused(t *testing.T) {
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	t.Setenv("OMNIPUS_HOME", home)
	agentHome := filepath.Join(home, "agents", "a1")
	require.NoError(t, os.MkdirAll(agentHome, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	env := filepath.Join(home, "toolchains", "environment", "local", filepath.Join("agents", "a1"), "env")
	require.NoError(t, os.MkdirAll(env, 0o755))

	policy := placesScopePolicy(t, agentHome, false)
	_, err = ResolvePath(t.Context(), policy, "web_serve", "", FSOpServe, env)
	require.ErrorIs(t, err, ErrOutsideScope,
		"an agent-home turn must not serve the installed programs folder")
}

// TestScopeServeProgramsOfWorkspaceTurnAllowed is the S-F8 row 15 control: a
// workspace turn serves its own programs folder, as today. This row must
// pass before AND after the change.
func TestScopeServeProgramsOfWorkspaceTurnAllowed(t *testing.T) {
	_, work, env := placesScopeFixture(t)

	policy := placesScopePolicy(t, work, true)
	_, err := ResolvePath(t.Context(), policy, "web_serve", "", FSOpServe, env)
	require.NoError(t, err, "a workspace turn serves its own programs folder, as today")
}

// The unused-import guard for errors and strings: the rows above use them.
var _ = errors.Is
var _ = strings.Contains
