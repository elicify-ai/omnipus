//go:build darwin

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Two rows about links and own places, run as a real child under the real
// macOS profile. Both derive the bash turn's policy the way the product
// derives it for the next command, and both re-derive after every change on
// disk, because the policy of the next command must see the folder as it is
// then.
//
// The boundary a link in an own place must hold is about WRITING: writing
// through a link to a place outside every allowed folder must be refused,
// and no rule of the derived policy may name where the link leads. Reading
// and running through the link are judged against the same paths reached
// directly: the link neither opens nor closes them, so each row asserts the
// direct call and the through-the-link call behave the same. The refusal
// boundary for reading and running is proven against another work folder's
// installed programs, which open nothing for this turn — directly or
// through a link.
//
// The folder the links aim at is made in the user's own home, outside every
// granted folder. The row removes it again when it is done.
//
// The rows stop with NOT RUN where sandbox-exec is absent; the rule-level
// half runs before that.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// turnProfileChild runs one shell line as a real child under the given
// policy and returns the combined output and the error.
func turnProfileChild(t *testing.T, policy *sandbox.SandboxPolicy, dir, script string) (string, error) {
	t.Helper()
	backend := sandbox.NewSeatbeltBackend()
	if !backend.Available() {
		t.Fatalf("NOT RUN: sandbox-exec unavailable on this host; the real-child half needs it")
	}
	cmd := exec.Command("/bin/bash", "-c", script)
	cmd.Dir = dir
	require.NoError(t, backend.ApplyToCmd(cmd, *policy))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// turnProfileDerive derives the bash turn's policy again, as the product
// does for the next command.
func turnProfileDerive(t *testing.T, tool *ExecTool, work, env, envCache, envTmp string) *sandbox.SandboxPolicy {
	t.Helper()
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "turn-places-link")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), work)
	policy, err := tool.turnKernelPolicy(ctx, work, turnProfileRuntime(env, envCache, envTmp), documentEnvLayer{}, nil)
	require.NoError(t, err, "the turn policy must derive")
	require.NotNil(t, policy, "a registered boot base must yield a per-turn policy")
	return policy
}

// turnLinkTargetBase makes the folder the link rows aim at: a folder of its
// own in the user's home, outside every granted folder. The row removes it
// again when it is done.
// turnTestPathName flattens the test's name into one path segment: subtest
// names carry a slash, and a slash inside the folder name would point into a
// folder that does not exist.
func turnTestPathName(t *testing.T) string {
	t.Helper()
	return strings.ReplaceAll(t.Name(), "/", "--")
}

func turnLinkTargetBase(t *testing.T) string {
	t.Helper()
	userHome, err := os.UserHomeDir()
	require.NoError(t, err, "the user's home must be resolvable for the link target")
	base := filepath.Join(userHome, ".omnipus-test-link-target-"+turnTestPathName(t))
	require.NoError(t, os.MkdirAll(base, 0o750))
	t.Cleanup(func() {
		if rmErr := os.RemoveAll(base); rmErr != nil {
			t.Logf("the link-target folder could not be removed again: %v", rmErr)
		}
	})
	return base
}

// removeOwnPlaceFolderInTestData removes one of the row's own folders inside
// the row's data folder — the rows replace these folders with links and put
// them back — after checking the path really lies inside that data folder.
func removeOwnPlaceFolderInTestData(t *testing.T, dataFolder, path string) {
	t.Helper()
	rel, err := filepath.Rel(dataFolder, path)
	require.NoError(t, err, "the folder must lie inside the row's data folder: %s", path)
	require.False(t, rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)),
		"the folder must lie inside the row's data folder: %s", path)
	require.NoError(t, os.RemoveAll(path))
}

// TestTurnPlacesOwnPlaceLinkIsNotFollowed: a link in an own place is not
// followed. Writing through the link to a place outside every allowed
// folder is refused and the outside folder stays unchanged; reading and
// running behave exactly as the direct call to the same path does; a link
// to another work folder's programs opens nothing; the control in the same
// row writes into the own cache without the links and the file is there.
func TestTurnPlacesOwnPlaceLinkIsNotFollowed(t *testing.T) {
	home, work, env, envCache, envTmp, _ := turnProfileHome(t)
	turnProfileRegisterBase(t, home)

	base := turnLinkTargetBase(t)
	opened := filepath.Join(base, "opened")
	require.NoError(t, os.MkdirAll(opened, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(opened, "kept.txt"), []byte("keep\n"), 0o600))
	runme := "#!/bin/sh\necho ran-through-link\n"
	require.NoError(t, os.WriteFile(filepath.Join(opened, "runme.sh"), []byte(runme), 0o750))
	openedTmp := filepath.Join(base, "opened-tmp")
	require.NoError(t, os.MkdirAll(openedTmp, 0o750))

	// Another work folder's installed programs: the refusal boundary for
	// reading and running.
	otherRel, err := filepath.Rel(home, filepath.Join(home, "workspaces", "w2", "work"))
	require.NoError(t, err)
	otherEnv := filepath.Join(home, "toolchains", "environment", "local", otherRel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(otherEnv, "bin"), 0o750))
	otherTool := filepath.Join(otherEnv, "bin", "w2tool")
	require.NoError(t, os.WriteFile(otherTool, []byte("#!/bin/sh\necho OTHER_TOOL_RAN\n"), 0o755))
	// The agent's own program, as the run control.
	ownTool := filepath.Join(env, "bin", "mytool")
	require.NoError(t, os.WriteFile(ownTool, []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))

	removeOwnPlaceFolderInTestData(t, home, envCache)
	require.NoError(t, os.Symlink(opened, envCache))
	removeOwnPlaceFolderInTestData(t, home, envTmp)
	require.NoError(t, os.Symlink(openedTmp, envTmp))
	require.NoError(t, os.Symlink(otherTool, filepath.Join(env, "bin", "other-tool")))

	tool, err := NewExecToolWithDeps(home, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	policy := turnProfileDerive(t, tool, work, env, envCache, envTmp)

	// The rules keep the ordinary law for where the links lead.
	requireNoRuleNamesTarget(t, policy, opened, openedTmp)

	// Writing through a link in an own place is refused, and the outside
	// folders keep exactly what they had.
	_, err = turnProfileChild(t, policy, work, "echo probe > '"+envCache+"/probe.txt'")
	require.Error(t, err, "writing through a link in an own place must be refused")
	entries, readDirErr := os.ReadDir(opened)
	require.NoError(t, readDirErr)
	require.Len(t, entries, 2, "the outside folder must hold exactly its own two entries, left over: %v", entries)
	_, err = turnProfileChild(t, policy, work, "echo probe > '"+envTmp+"/probe.txt'")
	require.Error(t, err, "writing through the second link must be refused too")
	entriesTmp, readDirErr := os.ReadDir(openedTmp)
	require.NoError(t, readDirErr)
	require.Empty(t, entriesTmp, "the second outside folder must stay empty, left over: %v", entriesTmp)

	// Reading and running through the link are judged by the same law as the
	// direct path: the link neither opens nor closes them, and the open model
	// reads and runs the target folder directly. Both spellings must read the
	// file and run the script.
	directRead, directReadErr := turnProfileChild(t, policy, work, "cat '"+opened+"/kept.txt'")
	linkRead, linkReadErr := turnProfileChild(t, policy, work, "cat '"+envCache+"/kept.txt'")
	require.NoError(t, directReadErr, "the open model reads the target folder directly")
	require.NoError(t, linkReadErr, "the read through the link must behave exactly like the direct read")
	require.Contains(t, directRead+linkRead, "keep", "both spellings must read the target file")
	directRun, directRunErr := turnProfileChild(t, policy, work, "'"+opened+"/runme.sh'")
	linkRun, linkRunErr := turnProfileChild(t, policy, work, "'"+envCache+"/runme.sh'")
	require.NoError(t, directRunErr, "the open model runs the target program directly")
	require.NoError(t, linkRunErr, "running through the link must behave exactly like the direct run")
	require.Contains(t, directRun+linkRun, "ran-through-link", "both spellings must run the target program")

	// The refusal boundary for reading and running: another work folder's
	// programs open nothing, directly and through the link.
	_, err = turnProfileChild(t, policy, work, "echo x > '"+otherEnv+"/probe.txt'")
	require.Error(t, err, "another work folder's env must not be writable")
	out, err := turnProfileChild(t, policy, work, "'"+otherTool+"'")
	require.Error(t, err, "another work folder's program must not run directly")
	require.NotContains(t, out, "OTHER_TOOL_RAN")
	out, err = turnProfileChild(t, policy, work, "'"+env+"/bin/other-tool'")
	require.Error(t, err, "another work folder's program must not run through the link")
	require.NotContains(t, out, "OTHER_TOOL_RAN")
	_, err = turnProfileChild(t, policy, work, "cat '"+otherTool+"'")
	require.Error(t, err, "another work folder's program must not be readable directly")
	_, err = turnProfileChild(t, policy, work, "cat '"+env+"/bin/other-tool'")
	require.Error(t, err, "another work folder's program must not be readable through the link")
	// The own program still runs.
	out, err = turnProfileChild(t, policy, work, "'"+ownTool+"'")
	require.NoError(t, err, "the agent's own program must run")
	require.Contains(t, out, "MYTOOL_RAN")

	// Control: without the links, writing into the own cache works and the
	// file is there.
	removeOwnPlaceFolderInTestData(t, home, envCache)
	removeOwnPlaceFolderInTestData(t, home, envTmp)
	require.NoError(t, os.Remove(filepath.Join(env, "bin", "other-tool")))
	require.NoError(t, os.MkdirAll(envCache, 0o755))
	require.NoError(t, os.MkdirAll(envTmp, 0o755))
	control := turnProfileDerive(t, tool, work, env, envCache, envTmp)
	_, err = turnProfileChild(t, control, work, "echo control > '"+envCache+"/control.txt'")
	require.NoError(t, err, "the control write into the own cache must work: the own cache is writable")
	body, readErr := os.ReadFile(filepath.Join(envCache, "control.txt"))
	require.NoError(t, readErr)
	require.Contains(t, string(body), "control", "the control file must be in the agent's own cache")
}

// TestTurnPlacesDataFolderThroughALinkKeepsOwnPlacesWorking: the whole data
// folder is reached through a link, and no write ban blocks the agent's own
// cache and temp through that spelling. The link half has a data folder and
// a data-folder link of its own, and there a link in an own place is still
// not followed for writes, and reading through it behaves exactly like the
// direct read of the target.
func TestTurnPlacesDataFolderThroughALinkKeepsOwnPlacesWorking(t *testing.T) {
	t.Run("control half with a real cache folder", func(t *testing.T) {
		dataFolder := t.TempDir()
		home, work, env, envCache, envTmp, _ := turnProfileLayout(t, dataFolder)
		userHome, err := os.UserHomeDir()
		require.NoError(t, err)
		dataLink := filepath.Join(userHome, ".omnipus-test-data-link-"+turnTestPathName(t))
		require.NoError(t, os.Symlink(home, dataLink))
		t.Cleanup(func() {
			if rmErr := os.Remove(dataLink); rmErr != nil {
				t.Logf("the data-folder link could not be removed again: %v", rmErr)
			}
		})
		t.Setenv(config.EnvHome, dataLink)
		turnProfileRegisterBase(t, dataLink)

		tool, err := NewExecToolWithDeps(dataLink, true, nil, ExecToolDeps{})
		if err != nil {
			t.Fatalf("exec tool could not be built: %v", err)
		}
		policy := turnProfileDerive(t, tool, work, env, envCache, envTmp)

		// Control: through the linked data folder spelling, no write ban
		// blocks the own cache and temp.
		_, err = turnProfileChild(t, policy, work, "echo control > '"+envCache+"/control.txt' && echo control > '"+envTmp+"/control.txt'")
		require.NoError(t, err, "through a data folder reached by a link, no write ban may block the own cache and temp")
		for _, path := range []string{filepath.Join(envCache, "control.txt"), filepath.Join(envTmp, "control.txt")} {
			body, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			require.Contains(t, string(body), "control", "the control file must be in the agent's own place: %s", path)
		}
	})

	t.Run("link half with the link in place before the first command", func(t *testing.T) {
		// The link must be in place before the first command of this part, so this part has its own data folder.
		dataFolder := t.TempDir()
		home, work, env, envCache, envTmp, _ := turnProfileLayout(t, dataFolder)
		userHome, err := os.UserHomeDir()
		require.NoError(t, err)
		dataLink := filepath.Join(userHome, ".omnipus-test-data-link-"+turnTestPathName(t))
		require.NoError(t, os.Symlink(home, dataLink))
		t.Cleanup(func() {
			if rmErr := os.Remove(dataLink); rmErr != nil {
				t.Logf("the data-folder link could not be removed again: %v", rmErr)
			}
		})
		t.Setenv(config.EnvHome, dataLink)
		turnProfileRegisterBase(t, dataLink)

		// A link in an own place is still not followed: the target folder
		// sits in the user's home, outside every granted folder, and the
		// link replaces the agent's own cache folder before anything runs.
		base := turnLinkTargetBase(t)
		opened := filepath.Join(base, "opened")
		require.NoError(t, os.MkdirAll(opened, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(opened, "kept.txt"), []byte("keep\n"), 0o600))
		removeOwnPlaceFolderInTestData(t, home, envCache)
		require.NoError(t, os.Symlink(opened, envCache))

		tool, err := NewExecToolWithDeps(dataLink, true, nil, ExecToolDeps{})
		if err != nil {
			t.Fatalf("exec tool could not be built: %v", err)
		}
		linkPolicy := turnProfileDerive(t, tool, work, env, envCache, envTmp)
		requireNoRuleNamesTarget(t, linkPolicy, opened)
		_, err = turnProfileChild(t, linkPolicy, work, "echo probe > '"+envCache+"/probe.txt'")
		require.Error(t, err, "through a linked data folder, a link in an own place must still not be followed for writes")
		entries, readDirErr := os.ReadDir(opened)
		require.NoError(t, readDirErr)
		require.Len(t, entries, 1, "the outside folder must keep exactly its own entry, left over: %v", entries)
		// Reading through the link is judged by the same law as the direct
		// path: the open model reads the target directly, and the link
		// neither opens nor closes it.
		directRead, directReadErr := turnProfileChild(t, linkPolicy, work, "cat '"+opened+"/kept.txt'")
		linkRead, linkReadErr := turnProfileChild(t, linkPolicy, work, "cat '"+envCache+"/kept.txt'")
		require.NoError(t, directReadErr, "the open model reads the target folder directly")
		require.NoError(t, linkReadErr, "the read through the link must behave exactly like the direct read")
		require.Contains(t, directRead+linkRead, "keep", "both spellings must read the target file")
	})
}
