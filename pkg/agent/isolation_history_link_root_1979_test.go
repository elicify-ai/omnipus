//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 the rules of a helper's command are made while the project's history
// is sound (spec "delegation-isolated-workspace-spec.md" FR-008, FR-011: the
// project's objects folder and nothing else). A .git, also a superproject's,
// that becomes a link to another repository's between the making of those
// rules and the start of the command opens nothing of that repository.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// historyLink1979Late is one .git folder that becomes a link after the rules
// of the command were made.
type historyLink1979Late struct {
	repo           string // the delegated repository, from the workspace folder
	objects, other string // its history's objects folder and the other repository's
	swapped        string // the folder that becomes a link
	target         string // to this one
	blob           string // an object only the other repository holds
}

// historyLink1979Rules are the kernel rules a command of the helper's turn
// gets, made the way the shell tool makes them: the turn's copy check, then
// the turn's file policy.
func historyLink1979Rules(t *testing.T, rig *historyLink1979Rig, sessionID string) *sandbox.SandboxPolicy {
	t.Helper()
	ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), testDefaultAgentID), "ws-1")
	ctx, err := rig.al.withIsolationTurnRootFor(ctx, sessionID)
	if err != nil {
		t.Fatalf("setup: the helper's turn does not pass the copy check: %v", err)
	}
	ctx = tools.WithTurnWorkspaceDir(ctx, isolationCopyDir(rig.home, "ws-1", sessionID))
	authored, err := tools.ResolveTurnFSPolicy(ctx, filepath.Join(rig.home, "agent-home"), true)
	if err != nil {
		t.Fatalf("setup: resolve the turn's file policy: %v", err)
	}
	policy, err := sandbox.KernelPolicyForTurn(authored)
	if err != nil || policy == nil {
		t.Fatalf("setup: the turn's kernel rules = %v, %v; want rules", policy, err)
	}
	return policy
}

// historyLink1979Start runs script with sh in dir under rules that were made
// before, the way the shell tool starts a command.
func historyLink1979Start(t *testing.T, policy *sandbox.SandboxPolicy, dir, script string) (map[string]string, string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := sandbox.ApplyChildKernelPolicy(cmd, policy); err != nil {
		t.Fatalf("setup: apply the rules to the command: %v", err)
	}
	if err := sandbox.StartLockedWithPolicy(cmd, policy); err != nil {
		t.Fatalf("setup: start the command under the rules: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Logf("command ended: %v", err)
	}
	t.Logf("shell result:\n%s", out.String())
	return historyLink1979Values(out.String()), out.String()
}

// historyLink1979SwappedLate makes the rules of the helper's command, turns
// s.swapped into a link, and runs the command under those rules.
func historyLink1979SwappedLate(t *testing.T, rig *historyLink1979Rig, s historyLink1979Late) {
	t.Helper()
	helper := rig.delegate(t, rig.steerer, "history link 1979 late swap "+s.repo, &steer.IsolationRequest{Repo: s.repo})
	entered, release := rig.model.hold(helper.id)
	t.Cleanup(release)
	refusal1979Dispatch(t, helper)
	select {
	case <-entered:
	case <-time.After(60 * time.Second):
		t.Fatal("setup: the isolated helper never reached its model")
	}
	copyDir := isolationCopyDir(rig.home, "ws-1", helper.id)
	script := fmt.Sprintf("P='%s'\nO='%s'\nH='%s'\n", s.objects, s.other, s.blob) + historyLink1979Report + `x ran true
x git_log git log --oneline -n 1
x linked_read cat "$P/probe-1979"
x target_read cat "$O/probe-1979"
x history_read git cat-file -p "$H"
`
	policy := historyLink1979Rules(t, rig, helper.id)
	before, out := historyLink1979Start(t, policy, copyDir, script)
	if before["ran"] != "ok" || before["git_log"] != "ok" || before["linked_read"] != "ok" || before["target_read"] != "denied" ||
		before["history_read"] == "ok" || before["history_read"] == "" {
		t.Fatalf("before the swap the command got %q, want the project's objects read and nothing of the other project", out)
	}

	if err := os.Rename(s.swapped, s.swapped+"-was-1979"); err != nil {
		t.Fatalf("setup: move %s: %v", s.swapped, err)
	}
	if err := os.Symlink(s.target, s.swapped); err != nil {
		t.Fatalf("setup: link %s: %v", s.swapped, err)
	}
	for _, p := range []string{filepath.Join(s.objects, "probe-1979"), filepath.Join(s.other, "probe-1979")} {
		if data, err := os.ReadFile(p); err != nil || string(data) == "probe\n" {
			t.Fatalf("instrument: after the swap %s reads %q, %v; want the other repository's file", p, data, err)
		}
	}

	after, out := historyLink1979Start(t, policy, copyDir, script)
	if after["ran"] != "ok" {
		t.Fatalf("after the swap the command did not run: %q", out)
	}
	for _, name := range []string{"linked_read", "target_read", "history_read"} {
		if value := after[name]; value == "ok" || value == "" {
			t.Errorf("after the swap the command got %s = %q, want nothing of the other project read", name, value)
		}
	}

	// Put the project back as it was before the helper ends.
	if err := os.Rename(s.swapped, s.swapped+"-link-1979"); err != nil {
		t.Fatalf("setup: move the link %s away: %v", s.swapped, err)
	}
	if err := os.Rename(s.swapped+"-was-1979", s.swapped); err != nil {
		t.Fatalf("setup: put %s back: %v", s.swapped, err)
	}
	release()
	iso1979WaitTurn(t, rig.al, helper.id)
}

// The helper's command starts after the .git folder was swapped, with the
// rules made before the swap.
func TestIsolationHistoryLink1979_LinkSwappedInAfterTheRulesAreMade(t *testing.T) {
	t.Run("git_folder", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		rig := newHistoryLink1979Rig(t, false)
		iso1979Commit(t, rig.other, "only-other-1979.txt", "only in the other project\n")
		historyLink1979SwappedLate(t, rig, historyLink1979Late{
			repo:    "work/proj",
			objects: filepath.Join(rig.proj, ".git", "objects"), other: filepath.Join(rig.other, ".git", "objects"),
			swapped: filepath.Join(rig.proj, ".git"), target: filepath.Join(rig.other, ".git"),
			blob: iso1979Git(t, rig.other, "rev-parse", "HEAD:only-other-1979.txt"),
		})
	})
	t.Run("superproject_git_folder", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		rig := newHistoryLink1979Rig(t, false)
		work := filepath.Dir(rig.proj)
		source := filepath.Join(work, "mod-source-1979")
		iso1979Repo(t, source)
		super, otherSuper := filepath.Join(work, "super"), filepath.Join(work, "other-super")
		historyLink1979Submodule(t, super, source)
		otherMod := historyLink1979Submodule(t, otherSuper, source)
		iso1979Commit(t, otherMod, "only-other-mod-1979.txt", "only in the other repository\n")
		objects := filepath.Join(super, ".git", "modules", "mod", "objects")
		otherObjects := filepath.Join(otherSuper, ".git", "modules", "mod", "objects")
		gitdir1979Write(t, filepath.Join(objects, "probe-1979"), "probe\n")
		gitdir1979Write(t, filepath.Join(otherObjects, "probe-1979"), "other repository\n")
		historyLink1979SwappedLate(t, rig, historyLink1979Late{
			repo: "work/super/mod", objects: objects, other: otherObjects,
			swapped: filepath.Join(super, ".git"), target: filepath.Join(otherSuper, ".git"),
			blob: iso1979Git(t, otherMod, "rev-parse", "HEAD:only-other-mod-1979.txt"),
		})
	})
}
