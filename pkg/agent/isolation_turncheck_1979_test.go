// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029 turn check: a turn never runs in a copy whose .git stopped
// being a plain folder of its own. Only the turn is refused; the copy, its
// branch and its record stay as they are.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func turnCheck1979Refusal(copyDir, reason string) string {
	return "The helper's turn was refused: its isolated copy at " + copyDir +
		" could not be checked safely (" + reason +
		"). The copy stays at " + copyDir + ". Delegate new work instead."
}

// turnCheck1979BorrowingCopy is a copy folder whose link to a project's
// history points somewhere else.
func turnCheck1979BorrowingCopy(t *testing.T) string {
	t.Helper()
	copyDir := filepath.Join(t.TempDir(), "children", "child-1")
	info := filepath.Join(copyDir, ".git", "objects", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "alternates"), []byte("/elsewhere/objects\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return copyDir
}

// One row per helper kind, first run: the check runs before the helper's
// runtime is chosen, so no kind reaches its runtime.
func TestIsolationTurnCheck1979_FirstRunRefusedForEveryHelperKind(t *testing.T) {
	for _, row := range []struct {
		name     string
		executor *config.ExecutorConfig
	}{
		{"native", nil},
		{"claude-code", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}},
		{"opencode", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "opencode"}},
		{"codex", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			copyDir := turnCheck1979BorrowingCopy(t)
			source := filepath.Join(t.TempDir(), "project")
			iso1979Repo(t, source)
			at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			rec := &session.LifecycleRecord{
				SessionID: "child-1", Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
				WorkspaceID: "ws-1", AgentID: "worker",
				Isolation: &session.IsolationCopy{
					Repo: "work/p", BaseCommit: strings.Repeat("a", 40), SourceRepo: source,
					Path: copyDir, Branch: gitevidence.ChildCopyBranch("child-1"), BoundAt: &at,
				},
			}
			if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
				t.Fatalf("seed: %v", err)
			}
			agent := &AgentInstance{ID: "worker"}
			if row.executor != nil {
				agent.Subagents = &config.SubagentsConfig{Executor: row.executor}
			}
			ts := newTurnState(agent, processOptions{SessionKey: rec.SessionID}, al.newTurnEventScope(agent.ID, rec.SessionID))
			res, err := al.runSteeredTurnBodyInner(context.Background(), rec, ts)
			want := turnCheck1979Refusal(copyDir, "its link to the project's history was changed")
			if !errors.Is(err, errIsolationCopyUnusable) || err.Error() != want {
				t.Fatalf("turn error = %v\nwant %q", err, want)
			}
			if !res.turnFailed || res.status != TurnEndStatusError || res.finalContent != want {
				t.Fatalf("turn result = %+v, want a failed turn with the refusal text", res)
			}
			select {
			case <-ts.Finished():
			default:
				t.Fatal("the refused turn was not torn down")
			}
			if _, statErr := os.Stat(filepath.Join(copyDir, ".git", "objects", "info", "alternates")); statErr != nil {
				t.Fatalf("the copy was touched: %v", statErr)
			}
			after, loadErr := al.GetSessionLifecycleStore().Load(rec.SessionID)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if c := after.Isolation; c == nil || !c.Bound() || c.Path != copyDir || c.Changed != nil || c.PartlyRemoved {
				t.Fatalf("isolation after the refusal = %+v, want the binding unchanged", c)
			}
		})
	}
}

// Resume: a stopped helper whose copy became unsafe while it was stopped is
// refused when it is admitted again (the resume admission runs the same
// file check before any turn), and the copy, its branch and its binding
// stay. The turn check above covers every turn that does not pass through
// admission.
func TestIsolationTurnCheck1979_ResumeRefusedAndCopyStays(t *testing.T) {
	f := newIso1979StoppedChild(t)
	alternates := filepath.Join(f.copyDir, ".git", "objects", "info", "alternates")
	if err := os.MkdirAll(filepath.Dir(alternates), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alternates, []byte(filepath.Join(f.proj+"-other", ".git", "objects")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lifecycle := f.al.GetSessionLifecycleStore()
	if _, err := NewSteerCanceller(lifecycle).Revive(context.Background(), f.childID, w1hOwner("iso-1979-resume")); err != nil {
		t.Fatalf("Revive: %v", err)
	}
	_, err := NewSteerLauncher(f.al).Dispatch(context.Background(), f.childID, f.gen)
	want := "The helper could not start: its isolated copy at " + f.copyDir +
		" could not be checked safely (its link to the project's history was changed). The copy stays at " + f.copyDir + ". Delegate new work instead."
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || stopped.Text != want {
		t.Fatalf("Dispatch(resumed) error = %v\nwant %q", err, want)
	}
	select {
	case <-f.provider.entered:
		t.Fatal("the resumed helper reached its model in an unsafe copy")
	default:
	}
	rec, err := lifecycle.Load(f.childID)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing was cleaned up: same binding, same copy on its branch, no
	// branch in the source, the unsafe file still there.
	if c := rec.Isolation; c == nil || !c.Bound() || c.Path != f.copyDir || c.Branch != f.branch || c.Survivor() || c.Changed != nil {
		t.Fatalf("isolation = %+v, want the same binding with no check result", c)
	}
	if got := iso1979Git(t, f.copyDir, "rev-parse", "--abbrev-ref", "HEAD"); got != f.branch {
		t.Fatalf("copy branch = %s, want %s", got, f.branch)
	}
	if exists, berr := gitevidence.BranchExists(f.proj, f.branch); berr != nil || exists {
		t.Fatalf("branch %s in the source (%v, %v), want none", f.branch, exists, berr)
	}
	if _, statErr := os.Stat(alternates); statErr != nil {
		t.Fatalf("the copy was touched: %v", statErr)
	}
}

// The check that cannot run refuses too, with one plain reason that carries no
// system text.
func TestIsolationTurnCheck1979_CheckThatCannotRunRefuses(t *testing.T) {
	al, _ := newSteerAL(t)
	copyDir := filepath.Join(t.TempDir(), "children", "child-2")
	objects := filepath.Join(copyDir, ".git", "objects")
	if err := os.MkdirAll(objects, 0o700); err != nil {
		t.Fatal(err)
	}
	// objects/info as a file: looking for objects/info/alternates fails with
	// a system error, not "does not exist".
	if err := os.WriteFile(filepath.Join(objects, "info"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rec := &session.LifecycleRecord{
		SessionID: "child-2", Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
		WorkspaceID: "ws-1", AgentID: "worker",
		Isolation: &session.IsolationCopy{
			Repo: "work/p", BaseCommit: strings.Repeat("a", 40), SourceRepo: "/src",
			Path: copyDir, Branch: gitevidence.ChildCopyBranch("child-2"), BoundAt: &at,
		},
	}
	if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
		t.Fatalf("seed: %v", err)
	}
	_, err := al.withIsolationTurnRoot(context.Background(), rec)
	want := turnCheck1979Refusal(copyDir, "Omnipus could not read all of its git data")
	if !errors.Is(err, errIsolationCopyUnusable) || err.Error() != want {
		t.Fatalf("turn root refusal = %v\nwant %q", err, want)
	}
}
