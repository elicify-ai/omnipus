// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-015 (stop_all keeps every isolated helper's copy and each stop
// notice names that helper's own copy) and FR-036 (a third-party worker
// stopped by a restart is left stopped with its copy kept). Oracles: spec
// scenarios "stop_all keeps every isolated child's copy, named per child"
// and "A gateway restart keeps the binding and the copy".

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestIsolationStopAllKeepsEveryCopy1979(t *testing.T) {
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	provider, releaseTurns := w1hInstallSignalProvider(t, al)
	t.Cleanup(releaseTurns)
	parentID := newTestSteeringSession(t, al, "ws-1")
	l := NewSteerLauncher(al)

	children := make([]string, 0, 2)
	for _, call := range []string{"call-1979-a", "call-1979-b"} {
		res, err := l.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: parentID, TargetAgentID: testDefaultAgentID, Task: "work in a copy",
			Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: call},
			Isolation: &steer.IsolationRequest{Repo: "work/proj"},
		})
		if err != nil {
			t.Fatalf("Launch %s: %v", call, err)
		}
		if dr, dispatchErr := l.Dispatch(context.Background(), res.SessionID, res.Generation); dispatchErr != nil || dr.State != steer.DispatchRunning {
			t.Fatalf("Dispatch %s = %+v, %v; want running", call, dr, dispatchErr)
		}
		select {
		case <-provider.entered:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s never reached its provider", call)
		}
		children = append(children, res.SessionID)
	}
	// One helper with changes, one clean.
	iso1979Commit(t, isolationCopyDir(home, "ws-1", children[0]), "work.txt", "changed")

	if _, err := al.StopDelegatedTree(parentID, w1hOwner("iso-1979-owner")); err != nil {
		t.Fatalf("StopDelegatedTree: %v", err)
	}
	lifecycle := al.GetSessionLifecycleStore()
	for _, id := range children {
		copyDir := isolationCopyDir(home, "ws-1", id)
		branch := gitevidence.ChildCopyBranch(id)
		var notice string
		if !w1hWaitFor(t, 15*time.Second, "stopped with its notice", func() bool {
			trs, err := lifecycle.ListStoppedTransitions(id)
			if err != nil || len(trs) != 1 {
				return false
			}
			msgs := w1hNoticesWithID(t, al, parentID, w1hNoticeID(parentID, id, 1, trs[0].StopSeq))
			if len(msgs) != 1 {
				return false
			}
			body, err := msgs[0].AsSessionMessageError()
			notice = body.Text
			return err == nil
		}) {
			t.Fatalf("%s: never stopped with a notice to its parent", id)
		}
		want := "Its isolated copy is kept for when it resumes: folder " + copyDir + ". Nothing was merged."
		if !strings.Contains(notice, want) || strings.Contains(notice, branch) {
			t.Errorf("%s: notice = %q\nwant it to contain %q", id, notice, want)
		}
		if _, err := os.Stat(copyDir); err != nil {
			t.Errorf("%s: copy folder removed by a Stop: %v", id, err)
		}
		if got := iso1979Git(t, copyDir, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
			t.Errorf("%s: copy on %s, want its branch %s kept by a Stop", id, got, branch)
		}
		if exists, _ := gitevidence.BranchExists(proj, branch); exists {
			t.Errorf("%s: branch %s reached the source before any end fetch", id, branch)
		}
		rec, err := lifecycle.Load(id)
		if err != nil || rec.State != session.LifecycleStopped || !rec.Isolation.Bound() || rec.Isolation.Path != copyDir {
			t.Errorf("%s: record %+v err %v, want stopped with the binding kept", id, rec, err)
		}
	}
}

func TestIsolationRestartLeavesThirdPartyWorkerStopped1979(t *testing.T) {
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	head := iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	lifecycle := al.GetSessionLifecycleStore()
	childID := "iso-1979-3p-child"
	copyDir := isolationCopyDir(home, "ws-1", childID)
	branch := gitevidence.ChildCopyBranch(childID)
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, head); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	bound := &session.IsolationCopy{Repo: "work/proj", BaseCommit: head, SourceRepo: proj, Path: copyDir, Branch: branch, BoundAt: &at}
	rec := &session.LifecycleRecord{
		SessionID: childID, Generation: 1, State: session.LifecycleStopped, WorkspaceID: "ws-1",
		AgentID: testDefaultAgentID, Is3P: true,
		OwnerScopeKind: session.OwnerScopeParentSession, OwnerScopeID: "iso-1979-parent",
		SteeredBy: &session.SteeredBy{SteeringSessionID: "iso-1979-parent", RootSessionID: "iso-1979-parent"},
		StopNote:  &session.StopNote{At: at, By: session.StopActorRestart, Seq: 1, BootSeq: 1, Cause: session.StopCauseRestart},
		Isolation: bound,
	}
	if err := lifecycle.Persist(rec); err != nil {
		t.Fatalf("seed: %v", err)
	}
	recovery := &SteerBootRecovery{Lifecycle: lifecycle, Sessions: al.GetSessionStore(), Inbox: al.GetMessageInboxStore()}
	if resumed := recovery.resumeRestartHelper(context.Background(), rec, func(string, string) {}); resumed {
		t.Fatal("a third-party worker was resumed at boot")
	}
	after, err := lifecycle.Load(childID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != session.LifecycleStopped || after.Isolation == nil || *after.Isolation.BoundAt != at ||
		after.Isolation.Path != copyDir || after.Isolation.Branch != branch {
		t.Fatalf("after boot = %s %+v, want stopped with the same binding", after.State, after.Isolation)
	}
	if got := iso1979Git(t, copyDir, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("copy branch = %s, want %s kept", got, branch)
	}
}
