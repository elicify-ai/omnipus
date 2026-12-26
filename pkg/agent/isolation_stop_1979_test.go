// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-015 (a Stop keeps the bound copy and every stop notice names it;
// a resume reuses the same copy) and FR-036 (a gateway restart keeps the
// binding and a native helper's boot resume continues in the same copy).
// Oracles: spec scenarios "Stop never removes a child's copy", "Resume of a
// stopped child queues and reuses its copy", "A gateway restart keeps the
// binding and the copy".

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

type iso1979StopFixture struct {
	al       *AgentLoop
	provider *w1hSignalProvider
	home     string
	proj     string
	parentID string
	childID  string
	gen      int
	copyDir  string
	branch   string
}

// newIso1979StoppedChild launches an isolated child, admits it, parks its
// turn in the provider, and stops it through the real cascade.
func newIso1979StoppedChild(t *testing.T) *iso1979StopFixture {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	provider, releaseTurns := w1hInstallSignalProvider(t, al)
	t.Cleanup(releaseTurns)
	parentID := newTestSteeringSession(t, al, "ws-1")
	l := NewSteerLauncher(al)
	res, err := l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentID, TargetAgentID: testDefaultAgentID, Task: "work in a copy",
		Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-1979-stop"},
		Isolation: &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if dr, dispatchErr := l.Dispatch(context.Background(), res.SessionID, res.Generation); dispatchErr != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, dispatchErr)
	}
	select {
	case <-provider.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the isolated child never reached its provider")
	}
	f := &iso1979StopFixture{
		al: al, provider: provider, home: home, proj: proj, parentID: parentID,
		childID: res.SessionID, gen: res.Generation,
		copyDir: isolationCopyDir(home, "ws-1", res.SessionID), branch: gitevidence.ChildCopyBranch(res.SessionID),
	}
	lifecycle := al.GetSessionLifecycleStore()
	if _, stopErr := NewSteerCanceller(lifecycle).StopTurns(context.Background(), f.childID, w1hOwner("iso-1979-owner"), false, al.SteerGenerationCancel); stopErr != nil {
		t.Fatalf("StopTurns: %v", stopErr)
	}
	select {
	case <-provider.exited:
	case <-time.After(15 * time.Second):
		t.Fatal("the stop never reached the live turn")
	}
	if !w1hWaitFor(t, 15*time.Second, "stop landed with its notice", func() bool {
		trs, err := lifecycle.ListStoppedTransitions(f.childID)
		return err == nil && len(trs) == 1 &&
			len(w1hNoticesWithID(t, al, parentID, w1hNoticeID(parentID, f.childID, f.gen, trs[0].StopSeq))) == 1
	}) {
		t.Fatal("setup: the stop never landed with its notice")
	}
	return f
}

func (f *iso1979StopFixture) assertOneIntactCopy(t *testing.T, when string) {
	t.Helper()
	rec, err := f.al.GetSessionLifecycleStore().Load(f.childID)
	if err != nil {
		t.Fatalf("%s: Load: %v", when, err)
	}
	if c := rec.Isolation; c == nil || !c.Bound() || c.Path != f.copyDir || c.Branch != f.branch || c.Survivor() {
		t.Fatalf("%s: isolation = %+v, want the same intact binding %s / %s", when, c, f.copyDir, f.branch)
	}
	if got := iso1979Git(t, f.copyDir, "rev-parse", "--abbrev-ref", "HEAD"); got != f.branch {
		t.Fatalf("%s: copy branch = %s, want %s", when, got, f.branch)
	}
	if info, err := os.Lstat(filepath.Join(f.copyDir, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("%s: the copy's .git is not a folder of its own (%v)", when, err)
	}
	if n := strings.Count(iso1979Git(t, f.proj, "worktree", "list", "--porcelain"), "worktree "); n != 1 {
		t.Fatalf("%s: %d worktrees in the source, want only the source itself", when, n)
	}
	if exists, err := gitevidence.BranchExists(f.proj, f.branch); err != nil || exists {
		t.Fatalf("%s: branch %s in the source before any end fetch (%v, %v)", when, f.branch, exists, err)
	}
}

func TestIsolationStopKeepsCopy1979(t *testing.T) {
	f := newIso1979StoppedChild(t)
	f.assertOneIntactCopy(t, "after Stop")

	trs, err := f.al.GetSessionLifecycleStore().ListStoppedTransitions(f.childID)
	if err != nil || len(trs) != 1 {
		t.Fatalf("transitions = %v, %v", trs, err)
	}
	notices := w1hNoticesWithID(t, f.al, f.parentID, w1hNoticeID(f.parentID, f.childID, f.gen, trs[0].StopSeq))
	if len(notices) != 1 {
		t.Fatalf("stop notices = %d, want 1", len(notices))
	}
	body, err := notices[0].AsSessionMessageError()
	if err != nil {
		t.Fatalf("notice body: %v", err)
	}
	want := "Its isolated copy is kept for when it resumes: folder " + f.copyDir + ". Nothing was merged."
	if !strings.Contains(body.Text, want) || strings.Contains(body.Text, f.branch) {
		t.Fatalf("stop notice = %q\nwant it to contain %q and not name the branch before the fetch", body.Text, want)
	}

	// Resume reuses the same copy: continuation, never a second creation.
	c3ResumeLiveDispatch(t, f.al, f.al.GetSessionLifecycleStore(), f.childID, f.gen, f.provider.entered)
	f.assertOneIntactCopy(t, "after resume")
}

func TestIsolationStopNoticeLine1979_OnlyForAnIntactBinding(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	f := false
	rows := []struct {
		name string
		rec  *session.LifecycleRecord
		want string
	}{
		{"no isolation", &session.LifecycleRecord{}, ""},
		{"not bound", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p"}}, ""},
		{"bound, before the end fetch: folder only", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at}},
			" Its isolated copy is kept for when it resumes: folder /c/x. Nothing was merged."},
		// Spec hand-back and stop-notice table, "Stop notice (after an earlier
		// successful hand-over)": the branch and the project are named, with no
		// "work is on the branch" claim, no merge request and no comparison
		// sentence: that result belongs to the earlier round.
		{"bound, branch fetched: folder and branch", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at, BranchFetched: true}},
			" Its isolated copy is kept for when it resumes: folder /c/x, branch worktree-x in work/p. Nothing was merged."},
		{"bound, branch fetched, work outside the branch: no comparison sentence", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at, BranchFetched: true, WorkOutsideBranch: true}},
			" Its isolated copy is kept for when it resumes: folder /c/x, branch worktree-x in work/p. Nothing was merged."},
		{"bound, branch fetched, comparison not checked: no comparison sentence", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at, BranchFetched: true, WorkOutsideUnchecked: true}},
			" Its isolated copy is kept for when it resumes: folder /c/x, branch worktree-x in work/p. Nothing was merged."},
		{"bound, fetch failed: folder and reason", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at, FetchFailure: "the copy's git folder is not a plain folder of its own"}},
			" Its isolated copy is kept for when it resumes: folder /c/x. Its work could not be brought into the project: the copy's git folder is not a plain folder of its own. Nothing was merged."},
		{"survivor", &session.LifecycleRecord{Isolation: &session.IsolationCopy{Repo: "work/p", Path: "/c/x", Branch: "worktree-x", BoundAt: &at, Changed: &f, PartlyRemoved: true}}, ""},
	}
	for _, row := range rows {
		if got := isolationStopNoticeLine(row.rec); got != row.want {
			t.Errorf("%s: line = %q, want %q", row.name, got, row.want)
		}
	}
}

func TestIsolationRestartBinding1979(t *testing.T) {
	f := newIso1979StoppedChild(t)
	lifecycle := f.al.GetSessionLifecycleStore()
	c3ResumeLiveDispatch(t, f.al, lifecycle, f.childID, f.gen, f.provider.entered)
	resumed, err := lifecycle.Load(f.childID)
	if err != nil || resumed.State != session.LifecycleRunning {
		t.Fatalf("setup: resumed = %+v, %v; want running", resumed, err)
	}

	// A fresh process over the same durable home, as after a gateway restart.
	cfgHome := f.al.GetConfig().Agents.Defaults.Home
	restart := rerRestartLoop(t, cfgHome)
	gate := newGoalRunGate("continued in the same copy", nil)
	installGoalRunProvider(t, restart, gate)
	boot := session.NewBootEpochStore(filepath.Join(cfgHome, "boot_epoch"))
	epoch, err := boot.Mint()
	if err != nil || epoch <= resumed.ExecutionID.BootSeq {
		t.Fatalf("setup: restart Mint=%d err=%v", epoch, err)
	}
	restart.SetBootEpochStore(boot)
	recovery := &SteerBootRecovery{
		Lifecycle:  restart.GetSessionLifecycleStore(),
		Sessions:   restart.GetSessionStore(),
		Inbox:      restart.GetMessageInboxStore(),
		BootEpoch:  boot,
		Classifier: NewSteerRecordClassifier(restart.GetSessionLifecycleStore(), restart.GetSessionStore()),
		Deliverer:  restart.getUpwardDeliverer(),
	}
	recovery.recoverSteered(context.Background(), f.childID, func(string, string) {})
	awaitGoalProvider(t, gate)

	after, err := restart.GetSessionLifecycleStore().Load(f.childID)
	if err != nil {
		t.Fatalf("Load(after boot): %v", err)
	}
	if after.State != session.LifecycleRunning || after.ExecutionID == nil || after.ExecutionID.BootSeq != epoch {
		t.Fatalf("after boot = %q execution %+v, want a native resume admitted in boot %d", after.State, after.ExecutionID, epoch)
	}
	f.al = restart
	f.assertOneIntactCopy(t, "after boot resume")
}
