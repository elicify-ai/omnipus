//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// #1979 a copy's turn may read the project's objects folder; a turn without a
// copy gets exactly the same sandbox rules as before (spec
// "delegation-isolated-workspace-spec.md" FR-008 as amended). The expected
// rules below are a snapshot of the rules such a turn had before the change.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const historyLink1979Workspace = "history-link-1979"

func historyLink1979Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// historyLink1979Rules renders a derived policy with the fixture's folders
// replaced, one entry per line, in a stable order.
func historyLink1979Rules(p sandbox.SandboxPolicy, home, tmp string) []string {
	norm := func(s string) string {
		s = strings.ReplaceAll(s, tmp, "$TMP")
		s = strings.ReplaceAll(s, home, "$HOME")
		return strings.ReplaceAll(s, filepath.Dir(home), "$ROOT")
	}
	access := func(a uint64) string {
		bits := ""
		for _, b := range []struct {
			bit  uint64
			name string
		}{{sandbox.AccessRead, "r"}, {sandbox.AccessWrite, "w"}, {sandbox.AccessExecute, "x"}} {
			if a&b.bit != 0 {
				bits += b.name
			}
		}
		return bits
	}
	var out []string
	add := func(kind, value string) { out = append(out, kind+" "+norm(value)) }
	for _, r := range p.FilesystemRules {
		add("rule", access(r.Access)+" "+r.Path)
	}
	for _, r := range p.AllowedBranches {
		add("branch", access(r.Access)+" "+r.Path)
	}
	for _, list := range []struct {
		kind  string
		paths []string
	}{{"denied", p.DeniedPaths}, {"denied-node", p.DeniedNodes}, {"denied-prefix", p.DeniedPathPrefixes},
		{"write-denied", p.WriteDeniedPaths}, {"lookup-only", p.LookupOnlyPaths}} {
		for _, path := range list.paths {
			add(list.kind, path)
		}
	}
	for _, r := range p.UnixSocketRules {
		add("unix", fmt.Sprintf("bind=%t connect=%t %s", r.Bind, r.Connect, r.Path))
	}
	for _, r := range p.BindPortRules {
		add("bind", fmt.Sprint(r.Port))
	}
	for _, r := range p.ConnectPortRules {
		add("connect", fmt.Sprint(r.Port))
	}
	add("flags", fmt.Sprintf("inherit=%t reads-open=%t exec-open=%t network-unhandled=%t",
		p.InheritToChildren, p.ReadsOpen, p.ExecOpen, p.NetworkUnhandled))
	slices.Sort(out)
	return out
}

func TestIsolationHistoryLink1979_TurnWithoutCopyKeepsItsRules(t *testing.T) {
	home := realTempDir(t)
	tmp := realTempDir(t)
	t.Setenv(config.EnvHome, home)
	t.Setenv("TMPDIR", tmp)
	agentHome := filepath.Join(home, "agents", "history-link")
	require.NoError(t, os.MkdirAll(agentHome, 0o755))
	seedWorkspaceRecord(t, home, historyLink1979Workspace)
	work, err := workspace.EnsureWorkDir(home, historyLink1979Workspace)
	require.NoError(t, err)
	proj := filepath.Join(work, "proj")
	require.NoError(t, os.MkdirAll(proj, 0o755))
	historyLink1979Git(t, proj, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(proj, "readme.txt"), []byte("one\n"), 0o644))
	historyLink1979Git(t, proj, "add", "readme.txt")
	historyLink1979Git(t, proj, "commit", "-q", "-m", "one")
	// Another helper's copy of the same project exists beside work/.
	copyDir := filepath.Join(workspace.WorkspaceDir(home, historyLink1979Workspace), "children", "session-history-link")
	require.NoError(t, gitevidence.CreateChildCopy(context.Background(), proj, copyDir,
		gitevidence.ChildCopyBranch("session-history-link"), historyLink1979Git(t, proj, "rev-parse", "HEAD")))

	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	tool, err := NewExecToolWithDeps(agentHome, false, nil, ExecToolDeps{})
	require.NoError(t, err)
	ctx := WithAgentID(context.Background(), "history-link")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, historyLink1979Workspace), work)

	policy, err := tool.turnKernelPolicy(ctx, work, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, nil)

	require.NoError(t, err)
	require.NotNil(t, policy)
	got := historyLink1979Rules(*policy, home, tmp)
	if diff := strings.Join(got, "\n"); diff != historyLink1979RulesBefore {
		t.Errorf("the rules of a turn without a copy changed; got:\n%s", diff)
	}
	objects := "$HOME/workspaces/" + historyLink1979Workspace + "/work/proj/.git"
	for _, line := range got {
		if strings.Contains(line, objects) {
			t.Errorf("a turn without a copy has its own entry for the project's git folder: %q", line)
		}
	}
}

const historyLink1979RulesBefore = `connect 443
connect 53
connect 80
denied $HOME/USER.md
denied $HOME/agents
denied $HOME/auth.json
denied $HOME/backups
denied $HOME/browser
denied $HOME/browser_sessions.json
denied $HOME/cache
denied $HOME/channels
denied $HOME/cli.token
denied $HOME/config.json
denied $HOME/credentials.json
denied $HOME/cron
denied $HOME/delivery
denied $HOME/email-watch
denied $HOME/entities
denied $HOME/gateway.pid
denied $HOME/gateway.port
denied $HOME/inbox
denied $HOME/logs
denied $HOME/master.key
denied $HOME/milestones
denied $HOME/notifications
denied $HOME/pins
denied $HOME/plans
denied $HOME/session_lifecycle
denied $HOME/session_messages
denied $HOME/sessions
denied $HOME/skills
denied $HOME/system
denied $HOME/tasks
denied $HOME/tool_results
denied $HOME/workspaces/history-link-1979.json
denied $HOME/workspaces/history-link-1979.json.lock
denied $HOME/workspaces/history-link-1979/children
denied-node $HOME
denied-node $HOME/workspaces
denied-node $HOME/workspaces/history-link-1979
denied-prefix $HOME/boot_epoch
denied-prefix $HOME/browser_sessions.json.
denied-prefix $HOME/config.json.
denied-prefix $HOME/credentials.json.
denied-prefix $HOME/master.key.
flags inherit=true reads-open=true exec-open=true network-unhandled=false
rule rw $HOME/workspaces/history-link-1979/work
rule rw /dev/null
rule rw /dev/shm
rule rwx $HOME
rule rwx $TMP
rule rx /tmp
unix bind=true connect=true $HOME/workspaces/history-link-1979/work
write-denied $HOME/media
write-denied $HOME/skills`
