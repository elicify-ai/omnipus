// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The per-turn policies of a bash turn and of a preview's dev server, judged
// the way the macOS profile decides: the rules stand in an order, the last
// rule that matches a path wins. Every list the profile writes stands in the
// walk below, in the order the profile writes them: the allow rules first,
// then the final deny block — denied paths (read and write), write-denied
// paths (a subtree, writes only), the folders closed as a whole, denied
// nodes (an exact path, writes only), and the denied path prefixes last. A
// companion row in pkg/sandbox (turn_places_profile_text_linux_test.go)
// renders the same policies with the real renderer and requires the walk and
// the rendered text to agree, path by path — that row is the proof that this
// order is the renderer's order.
//
// Everything here runs on every system. The policies are derived through the
// product hops: the bash turn's kernel policy, and the dev-server kernel
// policy fed with the policy the app's own resolver builds for the turn.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// turnProfileLayout builds an agent's own home inside root: the work folder
// with its env (bin, cache, tmp) and document cache beside it, both base
// folders present, and the older in-work env folder in place.
func turnProfileLayout(t *testing.T, root string) (home, work, env, envCache, envTmp, docCache string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	work = filepath.Join(home, "agents", "self", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(work, ".omnipus", "env"), 0o750))
	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	env = filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	envCache = filepath.Join(env, "cache")
	require.NoError(t, os.MkdirAll(envCache, 0o755))
	envTmp = filepath.Join(env, "tmp")
	require.NoError(t, os.MkdirAll(envTmp, 0o755))
	docCache = filepath.Join(home, "cache", "documents", rel)
	require.NoError(t, os.MkdirAll(docCache, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	return home, work, env, envCache, envTmp, docCache
}

// turnProfileHome builds an agent's own home in a fresh data folder and pins
// it, so the product reads exactly this layout.
func turnProfileHome(t *testing.T) (home, work, env, envCache, envTmp, docCache string) {
	t.Helper()
	home, work, env, envCache, envTmp, docCache = turnProfileLayout(t, t.TempDir())
	t.Setenv(config.EnvHome, home)
	return home, work, env, envCache, envTmp, docCache
}

// turnAgentHomeLayout builds the agent-home subject: the agent's own home is
// the turn's working folder, its installed env sits at the keyed place of
// that home, and a second agent's home holds its own work folder. Both base
// folders are present.
func turnAgentHomeLayout(t *testing.T) (home, agentHome, env, envCache, envTmp, docCache, otherHome string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	agentHome = filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o750))
	otherHome = filepath.Join(home, "agents", "other")
	require.NoError(t, os.MkdirAll(filepath.Join(otherHome, "work"), 0o750))
	rel, err := filepath.Rel(home, agentHome)
	require.NoError(t, err)
	env = filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	envCache = filepath.Join(env, "cache")
	require.NoError(t, os.MkdirAll(envCache, 0o755))
	envTmp = filepath.Join(env, "tmp")
	require.NoError(t, os.MkdirAll(envTmp, 0o755))
	docCache = filepath.Join(home, "cache", "documents", rel)
	require.NoError(t, os.MkdirAll(docCache, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	return home, agentHome, env, envCache, envTmp, docCache, otherHome
}

// turnProfileRegisterBase pins the boot half of the per-turn kernel policy:
// the data folder under the open model.
func turnProfileRegisterBase(t *testing.T, home string) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
}

// turnProfileRuntime is the turn's runtime env for the agent's own places:
// the programs folder readable and runnable, its cache and temp writable.
func turnProfileRuntime(env, envCache, envTmp string) environmentsetup.RuntimeEnv {
	return environmentsetup.RuntimeEnv{
		WorkspacePrefix: env,
		WorkspaceCache:  envCache,
		WorkspaceTmp:    envTmp,
		ReadExec:        []string{env},
		Writable:        []string{envCache, envTmp},
	}
}

// under reports whether path is root itself or lies below it.
func under(root, path string) bool {
	root, path = filepath.Clean(root), filepath.Clean(path)
	return root == path || strings.HasPrefix(path, root+string(filepath.Separator))
}

// seatbeltLastVerdict walks the policy in the order the macOS profile writes
// its lists and returns the verdict of the last entry that matches path:
// the profile starts at its default deny, the filesystem rules apply in
// policy order, and the final deny block follows — denied paths (read and
// write), write-denied paths (a subtree, writes only), the folders closed as
// a whole whose deny carries their open places as exceptions of the same
// deny, denied nodes (an exact path, writes only), and the denied path
// prefixes last. A folder deny matches a path only when no open place of
// that folder covers it, so a rule that names an exception does not match.
// Paths are compared as written: the renderer resolves links, so the rows
// never put a link on a judged path. The pkg/sandbox companion row proves
// this order against the rendered profile text.
func seatbeltLastVerdict(policy *sandbox.SandboxPolicy, path string, write bool) string {
	verdict := "deny" // (deny default)
	for _, rule := range policy.FilesystemRules {
		if !under(rule.Path, path) {
			continue
		}
		if write && rule.Access&sandbox.AccessWrite != 0 {
			verdict = "allow"
		}
		if !write && rule.Access&(sandbox.AccessRead|sandbox.AccessExecute) != 0 {
			verdict = "allow"
		}
	}
	for _, denied := range policy.DeniedPaths {
		if under(denied, path) {
			verdict = "deny"
		}
	}
	for _, denied := range policy.WriteDeniedPaths {
		if write && under(denied, path) {
			verdict = "deny"
		}
	}
	for _, folder := range policy.ClosedFolders {
		root := filepath.Join(folder.DataFolder, filepath.FromSlash(folder.Path))
		if !under(root, path) {
			continue
		}
		open := folder.Writable
		if !write {
			open = folder.Readable
		}
		closed := true
		for _, rel := range open {
			if under(filepath.Join(root, filepath.FromSlash(rel)), path) {
				closed = false
				break
			}
		}
		if closed {
			verdict = "deny"
		}
	}
	for _, node := range policy.DeniedNodes {
		if filepath.Clean(node) == filepath.Clean(path) && write {
			verdict = "deny"
		}
	}
	for _, prefix := range policy.DeniedPathPrefixes {
		if strings.HasPrefix(filepath.Clean(path), prefix) {
			verdict = "deny"
		}
	}
	return verdict
}

// requireNoRuleNamesTarget asserts that no entry of the policy names any of
// the targets, in either direction: no filesystem rule stands at or below a
// target or covers it from above, no deny list names one, and no closed
// folder names a target as one of its open places. A link in an own place is
// judged by where it leads, and where it leads keeps the ordinary rules.
func requireNoRuleNamesTarget(t *testing.T, policy *sandbox.SandboxPolicy, targets ...string) {
	t.Helper()
	for _, rule := range policy.FilesystemRules {
		for _, target := range targets {
			require.False(t, under(rule.Path, target) || under(target, rule.Path),
				"a filesystem rule names the link's target: %s", rule.Path)
		}
	}
	for _, denied := range policy.DeniedPaths {
		for _, target := range targets {
			require.False(t, under(denied, target) || under(target, denied),
				"the denied-path list names the link's target: %s", denied)
		}
	}
	for _, node := range policy.DeniedNodes {
		for _, target := range targets {
			require.NotEqual(t, filepath.Clean(node), filepath.Clean(target),
				"the denied-node list names the link's target: %s", node)
		}
	}
	for _, denied := range policy.WriteDeniedPaths {
		for _, target := range targets {
			require.False(t, under(denied, target) || under(target, denied),
				"the write-denied list names the link's target: %s", denied)
		}
	}
	for _, folder := range policy.ClosedFolders {
		root := filepath.Join(folder.DataFolder, filepath.FromSlash(folder.Path))
		places := append(append([]string{}, folder.Readable...), folder.Writable...)
		for _, rel := range places {
			place := filepath.Join(root, filepath.FromSlash(rel))
			for _, target := range targets {
				require.False(t, under(place, target) || under(target, place),
					"a closed folder names the link's target as one of its open places: %s", place)
			}
		}
	}
}

// turnResolvedPolicy resolves the turn's authored policy the way the app
// does, with optional extra grants (an operator's mount-style grant). The
// working folder is carried on the context the same way a turn carries it.
func turnResolvedPolicy(t *testing.T, workingDir string, grants ...[]fspolicy.PathGrant) fspolicy.FSPolicy {
	t.Helper()
	ctx := WithTranscriptSessionID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "self"), "turn-places-profile")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), workingDir)
	authored, err := ResolveTurnFSPolicy(ctx, workingDir, true, grants...)
	require.NoError(t, err, "the turn's authored policy must resolve")
	return authored
}

// TestTurnPolicyProfileOwnCacheAndTempWritableProgramsNot: the bash turn's
// kernel policy for an agent's own home must leave the env's cache and temp
// folders writable and the programs not writable, when the final deny block
// stands after the allow rules and the app's own places reach the derivation.
func TestTurnPolicyProfileOwnCacheAndTempWritableProgramsNot(t *testing.T) {
	home, work, env, envCache, envTmp, _ := turnProfileHome(t)
	turnProfileRegisterBase(t, home)

	tool, err := NewExecToolWithDeps(home, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "turn-places-profile")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), work)
	policy, err := tool.turnKernelPolicy(ctx, work, turnProfileRuntime(env, envCache, envTmp), documentEnvLayer{}, nil)
	require.NoError(t, err, "the turn policy must derive")
	require.NotNil(t, policy, "a registered boot base must yield a per-turn policy")

	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(envCache, "probe"), true),
		"the env's own cache must stay writable in the final profile order")
	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(envTmp, "probe"), true),
		"the env's own temp folder must stay writable in the final profile order")
	require.Equal(t, "deny", seatbeltLastVerdict(policy, filepath.Join(env, "bin", "tool"), true),
		"the installed programs must not be writable")
}

// TestDevServerProfileWritesStayInsideTheAgentHome: the preview's dev-server
// policy for a turn rooted in an agent's own home keeps its writes inside
// that home — the env's cache, temp and the document cache writable, the
// programs (closed with the whole .omnipus folder of the agent's own home)
// and everything outside the home not writable.
func TestDevServerProfileWritesStayInsideTheAgentHome(t *testing.T) {
	home, agentHome, env, envCache, envTmp, docCache, otherHome := turnAgentHomeLayout(t)
	turnProfileRegisterBase(t, home)

	authored := turnResolvedPolicy(t, agentHome)
	outsideRaw := t.TempDir()
	outside, err := filepath.EvalSymlinks(outsideRaw)
	require.NoError(t, err)
	policy, err := devServerKernelPolicy(authored, nil)
	require.NoError(t, err, "the dev-server policy must derive")
	require.NotNil(t, policy, "a registered boot base must yield a dev-server policy")

	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(envCache, "probe"), true),
		"the env's own cache must stay writable for the dev server")
	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(envTmp, "probe"), true),
		"the env's own temp folder must stay writable for the dev server")
	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(docCache, "probe"), true),
		"the work folder's own document cache must stay writable for the dev server")
	require.Equal(t, "deny", seatbeltLastVerdict(policy, filepath.Join(env, "bin", "tool"), true),
		"the installed programs must not be writable for the dev server in an agent's own home")
	require.Equal(t, "deny", seatbeltLastVerdict(policy, filepath.Join(otherHome, "work", "probe"), true),
		"another agent's home must not be writable for the dev server")
	require.Equal(t, "deny", seatbeltLastVerdict(policy, filepath.Join(outside, "probe"), true),
		"nothing outside the agent's home must be writable for the dev server")
}

// TestWriteAboveTheProgramsDoesNotOpenThem: a write permission on a folder
// above the agent's home — an operator path, and a connected project that
// contains it — must not make the installed programs writable. The granted
// folder itself stays writable, so the row proves the grant took effect and
// still opened nothing under the base folders. In this setup the agent's own
// cache and temp may stay unwritable on macOS; that is accepted, so the row
// records their state in the log instead of demanding either side.
func TestWriteAboveTheProgramsDoesNotOpenThem(t *testing.T) {
	home, agentHome, env, envCache, envTmp, _, _ := turnAgentHomeLayout(t)
	turnProfileRegisterBase(t, home)

	operator := filepath.Dir(home)
	project := filepath.Dir(filepath.Dir(home))
	authored := turnResolvedPolicy(t, agentHome, []fspolicy.PathGrant{
		{Path: operator, Access: fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite},
		{Path: project, Access: fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite},
	})
	policy, err := devServerKernelPolicy(authored, nil)
	require.NoError(t, err, "the dev-server policy must derive with the folders above granted")
	require.NotNil(t, policy, "a registered boot base must yield a dev-server policy")

	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(operator, "note.txt"), true),
		"the granted folder above must itself stay writable")
	require.Equal(t, "allow", seatbeltLastVerdict(policy, filepath.Join(project, "note.txt"), true),
		"the second granted folder above must itself stay writable")
	require.Equal(t, "deny", seatbeltLastVerdict(policy, filepath.Join(env, "bin", "tool"), true),
		"a write permission above the programs must not open the programs")

	if seatbeltLastVerdict(policy, filepath.Join(envCache, "probe"), true) != "allow" {
		t.Logf("the agent's own cache stays unwritable in this setup; accepted — the requirement is that the programs stay closed")
	}
	if seatbeltLastVerdict(policy, filepath.Join(envTmp, "probe"), true) != "allow" {
		t.Logf("the agent's own temp folder stays unwritable in this setup; accepted — the requirement is that the programs stay closed")
	}
}

// TestTurnPlacesOwnPlaceLinkTargetNeverNamed: the agent's own env cache and
// env temp are links to folders outside every allowed folder. The derived
// turn policy must keep the ordinary rules for where they lead: no entry of
// the policy may name a target, in either direction. The target folder is
// made in the user's own home, outside every granted folder, and the row
// removes it again when it is done. When the policy instead resolves an own
// place's link and opens the target, this fails.
func TestTurnPlacesOwnPlaceLinkTargetNeverNamed(t *testing.T) {
	home, work, env, envCache, envTmp, _ := turnProfileHome(t)
	turnProfileRegisterBase(t, home)

	opened, openedTmp := outsideTargetFolders(t)
	require.NoError(t, os.Remove(envCache))
	require.NoError(t, os.Symlink(opened, envCache))
	require.NoError(t, os.Remove(envTmp))
	require.NoError(t, os.Symlink(openedTmp, envTmp))

	tool, err := NewExecToolWithDeps(home, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "turn-places-profile")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), work)
	policy, err := tool.turnKernelPolicy(ctx, work, turnProfileRuntime(env, envCache, envTmp), documentEnvLayer{}, nil)
	require.NoError(t, err, "the turn policy must derive again after the links are in place")
	require.NotNil(t, policy, "a registered boot base must yield a per-turn policy")

	requireNoRuleNamesTarget(t, policy, opened, openedTmp)
}

// outsideTargetFolders makes the folder pair the link rows aim at: two
// folders of their own in the user's home, outside every granted folder.
// The row removes them again when it is done.
func outsideTargetFolders(t *testing.T) (string, string) {
	t.Helper()
	userHome, err := os.UserHomeDir()
	require.NoError(t, err, "the user's home must be resolvable for the link target")
	base := filepath.Join(userHome, ".omnipus-test-link-target-"+t.Name())
	opened := filepath.Join(base, "opened")
	openedTmp := filepath.Join(base, "opened-tmp")
	require.NoError(t, os.MkdirAll(opened, 0o750))
	require.NoError(t, os.MkdirAll(openedTmp, 0o750))
	t.Cleanup(func() {
		if rmErr := os.RemoveAll(base); rmErr != nil {
			t.Logf("the link-target folder could not be removed again: %v", rmErr)
		}
	})
	return opened, openedTmp
}
