//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029 unsafe-copy refusals, spec
// "delegation-isolated-workspace-spec.md", "Unsafe-copy check at admission
// and before every turn": one text before the helper starts (D-A5), one text
// when a turn is refused. An outside program's first or resumed start uses
// the turn text. <reason> is the observed cause; the spec does not fix it.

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

const (
	refusal1979Admission = "The helper could not start: its isolated copy at "
	refusal1979Turn      = "The helper's turn was refused: its isolated copy at "
)

// refusal1979Matches reports whether text holds the refusal sentence that
// starts with frame and names copyDir, with a non-empty reason.
func refusal1979Matches(text, frame, copyDir string) bool {
	head := frame + copyDir + " could not be checked safely ("
	tail := "). The copy stays at " + copyDir + ". Delegate new work instead."
	i := strings.Index(text, head)
	if i < 0 {
		return false
	}
	rest := text[i+len(head):]
	j := strings.Index(rest, tail)
	return j > 0 && strings.TrimSpace(rest[:j]) != ""
}

func refusal1979Want(t *testing.T, got, frame, copyDir string) {
	t.Helper()
	if !refusal1979Matches(got, frame, copyDir) {
		t.Errorf("refusal = %q\nwant %q", got, frame+copyDir+
			" could not be checked safely (<reason>). The copy stays at "+copyDir+". Delegate new work instead.")
	}
}

// refusal1979Borrow makes the copy at copyDir unsafe: its object store
// borrows from another repository.
func refusal1979Borrow(t *testing.T, copyDir, other string) {
	t.Helper()
	gitdir1979Write(t, filepath.Join(copyDir, ".git", "objects", "info", "alternates"), other+"\n")
}

// Turn refusals: a native helper's turn and the first start of each outside
// program, on a recorded copy that is no longer safe.
func TestIsolationRefusalText1979_Turn(t *testing.T) {
	for _, row := range []struct {
		name     string
		executor *config.ExecutorConfig
	}{
		{"native_turn", nil},
		{"claude_code_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}},
		{"opencode_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "opencode"}},
		{"codex_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			copyDir := filepath.Join(t.TempDir(), "children", "child-1")
			refusal1979Borrow(t, copyDir, "/elsewhere/objects")
			at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			rec := &session.LifecycleRecord{
				SessionID: "child-1", Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
				WorkspaceID: "ws-1", AgentID: "worker",
				Isolation: &session.IsolationCopy{
					Repo: "work/p", BaseCommit: strings.Repeat("a", 40), SourceRepo: "/src",
					Path: copyDir, Branch: gitevidence.ChildCopyBranch("child-1"), BoundAt: &at,
				},
			}
			if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
				t.Fatalf("setup: seed: %v", err)
			}
			agent := &AgentInstance{ID: "worker"}
			if row.executor != nil {
				agent.Subagents = &config.SubagentsConfig{Executor: row.executor}
			}
			ts := newTurnState(agent, processOptions{SessionKey: rec.SessionID}, al.newTurnEventScope(agent.ID, rec.SessionID))

			res, err := al.runSteeredTurnBodyInner(context.Background(), rec, ts)

			if !errors.Is(err, errIsolationCopyUnusable) {
				t.Fatalf("setup: turn error = %v, want the unusable-copy refusal", err)
			}
			refusal1979Want(t, err.Error(), refusal1979Turn, copyDir)
			refusal1979Want(t, res.finalContent, refusal1979Turn, copyDir)
		})
	}
}

// A new copy that is unsafe before the helper starts.
func TestIsolationRefusalText1979_AdmissionNewCopy(t *testing.T) {
	create := isolationCreateCopy
	isolationCreateCopy = func(ctx context.Context, repoDir, copyDir, branch, base string) error {
		if err := create(ctx, repoDir, copyDir, branch, base); err != nil {
			return err
		}
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if err := os.MkdirAll(info, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(info, "alternates"), []byte(filepath.Join(repoDir, ".git", "objects")+"\n"), 0o600)
	}
	t.Cleanup(func() { isolationCreateCopy = create })

	home, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	c, err := gitdir1979Launch(t)
	if err != nil {
		t.Fatalf("setup: launch: %v", err)
	}
	refusal1979Start(t, c, refusal1979Admission, isolationCopyDir(home, "ws-1", c.id))
}

// A stopped native helper whose copy became unsafe is started again.
func TestIsolationRefusalText1979_AdmissionContinuingCopy(t *testing.T) {
	f := newIso1979StoppedChild(t)
	refusal1979Borrow(t, f.copyDir, filepath.Join(f.proj, ".git", "objects"))
	refusal1979Revive(t, f)
	c := gitdir1979Child{al: f.al, parentID: f.parentID, id: f.childID, generation: f.gen, enteredTheModel: f.provider.entered}
	refusal1979Start(t, c, refusal1979Admission, f.copyDir)
}

// An outside program's resumed start uses the turn text.
func TestIsolationRefusalText1979_OutsideProgramResumed(t *testing.T) {
	f := newIso1979StoppedChild(t)
	refusal1979Borrow(t, f.copyDir, filepath.Join(f.proj, ".git", "objects"))
	lifecycle := f.al.GetSessionLifecycleStore()
	rec, err := lifecycle.Load(f.childID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Is3P = true
	if err := lifecycle.Persist(rec); err != nil {
		t.Fatalf("setup: record the helper as an outside program: %v", err)
	}
	agent, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: no default agent")
	}
	agent.Subagents = &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}}
	refusal1979Revive(t, f)
	c := gitdir1979Child{al: f.al, parentID: f.parentID, id: f.childID, generation: f.gen, enteredTheModel: f.provider.entered}
	refusal1979Start(t, c, refusal1979Turn, f.copyDir)
}

func refusal1979Revive(t *testing.T, f *iso1979StopFixture) {
	t.Helper()
	if _, err := NewSteerCanceller(f.al.GetSessionLifecycleStore()).Revive(context.Background(), f.childID, w1hOwner("iso-1979-refusal")); err != nil {
		t.Fatalf("setup: revive: %v", err)
	}
}

// refusal1979Start starts the helper and checks the refusal the parent gets,
// whether starting answers with it or the helper's messages carry it; the
// helper never reaches its model and its copy stays.
func refusal1979Start(t *testing.T, c gitdir1979Child, frame, copyDir string) {
	t.Helper()
	_, err := NewSteerLauncher(c.al).Dispatch(context.Background(), c.id, c.generation)
	var stopped *tools.DelegateAdmissionStoppedError
	switch {
	case errors.As(err, &stopped):
		refusal1979Want(t, stopped.Text, frame, copyDir)
	case err != nil:
		t.Fatalf("Dispatch error = %v, want a refusal", err)
	default:
		deadline := time.After(30 * time.Second)
		for {
			texts := strings.Join(runEnd1979ParentTexts(t, c), "\n")
			// Every wording of a refusal reads ": its isolated copy at
			// <path>"; once one arrived, judge it.
			if strings.Contains(texts, ": its isolated copy at "+copyDir) {
				refusal1979Want(t, texts, frame, copyDir)
				break
			}
			select {
			case <-c.enteredTheModel:
				t.Fatal("the helper reached its model in an unsafe copy")
			case <-deadline:
				refusal1979Want(t, texts, frame, copyDir)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	select {
	case <-c.enteredTheModel:
		t.Error("the helper reached its model in an unsafe copy")
	default:
	}
	if _, statErr := os.Stat(filepath.Join(copyDir, ".git", "HEAD")); statErr != nil {
		t.Errorf("the copy was touched: %v", statErr)
	}
}
