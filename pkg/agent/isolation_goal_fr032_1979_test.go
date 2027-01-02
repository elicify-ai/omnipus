// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-032: for a goal-bearing helper that works in its own copy (its own
// or an inherited one), the goal's machine checks, the verifier's evidence and
// the "has anything changed since the last look?" questions use that copy at
// the saved base, never the shared folder. When the copy is missing, removed
// or unsafe the goal "could not be checked". The verifier's evidence keeps the
// secret scan and today's size limits. A goal without a copy is unchanged.
//
// Uses the fixture of isolation_goal_evidence_row17_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// fr1979Commit writes one file in a repository and commits only that file.
func fr1979Commit(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, repo, "add", name)
	geRow17Git(t, repo, "commit", "-q", "-m", name)
}

// FR-032: another party's change in the shared folder is not this helper's
// progress; the helper's own change in its copy is.
func TestIsolationGoalProgress1979_ZeroOutputCheckAsksTheCopy(t *testing.T) {
	t.Run("a change by someone else in the shared folder is not progress", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, _ := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		if !f.al.resolveGoalScopedDiffEmpty(childID, geRow17WSID) {
			t.Fatal("PRECONDITION: the first look must read empty")
		}
		fr1979Commit(t, f.work, "other.txt", "someone else")
		if !f.al.resolveGoalScopedDiffEmpty(childID, geRow17WSID) {
			t.Error("a commit in the shared folder counted as the isolated helper's own change (FR-032)")
		}
	})
	t.Run("the helper's own change in its copy is progress", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, copyDir := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		if !f.al.resolveGoalScopedDiffEmpty(childID, geRow17WSID) {
			t.Fatal("PRECONDITION: the first look must read empty")
		}
		fr1979Commit(t, copyDir, "mine.txt", "own work")
		if f.al.resolveGoalScopedDiffEmpty(childID, geRow17WSID) {
			t.Error("the isolated helper's own commit in its copy was not seen (FR-032)")
		}
	})
	t.Run("without a copy the shared folder still counts", func(t *testing.T) {
		f := geRow17Loop(t)
		resetGoalTriggerStateForTest()
		if !f.al.resolveGoalScopedDiffEmpty(f.steerer, geRow17WSID) {
			t.Fatal("PRECONDITION: the first look must read empty")
		}
		fr1979Commit(t, f.work, "own.txt", "own work")
		if f.al.resolveGoalScopedDiffEmpty(f.steerer, geRow17WSID) {
			t.Error("a non-isolated goal no longer sees its change in the shared folder")
		}
	})
}

// fr1979Look is one look of the reminder's diff question.
func fr1979Look(t *testing.T, al *AgentLoop, sessionID string) bool {
	t.Helper()
	changed, err := al.reminderScopedDiff(sessionID, geRow17WSID)
	if err != nil {
		t.Fatalf("reminderScopedDiff: %v", err)
	}
	return changed
}

// FR-032: the reminder asks the same question of the copy.
func TestIsolationGoalProgress1979_ReminderAsksTheCopy(t *testing.T) {
	t.Run("a change by someone else in the shared folder is not progress", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, _ := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		if fr1979Look(t, f.al, childID) {
			t.Fatal("PRECONDITION: the first look must report no change")
		}
		fr1979Commit(t, f.work, "other.txt", "someone else")
		if fr1979Look(t, f.al, childID) {
			t.Error("a commit in the shared folder counted as the isolated helper's own change (FR-032)")
		}
	})
	t.Run("the helper's own change in its copy is progress", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, copyDir := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		if fr1979Look(t, f.al, childID) {
			t.Fatal("PRECONDITION: the first look must report no change")
		}
		fr1979Commit(t, copyDir, "mine.txt", "own work")
		if !fr1979Look(t, f.al, childID) {
			t.Error("the isolated helper's own commit in its copy was not seen (FR-032)")
		}
	})
	t.Run("without a copy the shared folder still counts", func(t *testing.T) {
		f := geRow17Loop(t)
		resetGoalTriggerStateForTest()
		if fr1979Look(t, f.al, f.steerer) {
			t.Fatal("PRECONDITION: the first look must report no change")
		}
		fr1979Commit(t, f.work, "own.txt", "own work")
		if !fr1979Look(t, f.al, f.steerer) {
			t.Error("a non-isolated goal no longer sees its change in the shared folder")
		}
	})
}

// FR-032 "preserving secret scanning": a planted key-shaped value in the
// copy's changes never reaches the verifier text, while the changes are shown.
func TestIsolationGoalVerifierDiff1979_CopyKeyWithheld(t *testing.T) {
	const key = "sk-fr032copyleakcanary0123456789abcdef"
	f := geRow17Loop(t)
	childID, copyDir := f.admitIsolatedChild(t)
	// One committed and one never-committed file carry the key.
	fr1979Commit(t, copyDir, "fr032-committed.env", "OPENAI_API_KEY="+key+"\n")
	if err := os.WriteFile(filepath.Join(copyDir, "fr032-new.env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, "fr032-plain.txt"), []byte("fr032-plain-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(childID))
	for _, want := range []string{"fr032-plain-content", "fr032-committed.env", "fr032-new.env"} {
		if !strings.Contains(diffText, want) {
			t.Errorf("verifier diff of the copy does not show %q (FR-032: new files included); rendered=%q", want, diffText)
		}
	}
	if strings.Contains(diffText, key) {
		t.Error("the planted key reached the verifier text (FR-032: secret scanning preserved)")
	}
}

// FR-032 with today's size limits (diffPatchCap per file, diffTotalCap in all).
func TestIsolationGoalVerifierDiff1979_CopySizeLimits(t *testing.T) {
	f := geRow17Loop(t)
	childID, copyDir := f.admitIsolatedChild(t)
	body := strings.Repeat("fr032 filler line\n", 2*diffPatchCap/18)
	files := diffTotalCap/diffPatchCap + 4
	for i := range files {
		name := filepath.Join(copyDir, "fr032-big-"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(childID))
	for _, want := range []string{"fr032-big-a.txt", "[diff truncated]", "patch omitted: cumulative diff exceeds"} {
		if !strings.Contains(diffText, want) {
			t.Errorf("verifier diff of the copy does not carry %q; rendered %d bytes", want, len(diffText))
		}
	}
	if len(diffText) > diffTotalCap+8*1024 {
		t.Errorf("verifier diff of the copy is %d bytes, over the limit of %d", len(diffText), diffTotalCap)
	}
}

// fr1979MustNotBeChecked asserts that the goal "could not be checked" and that
// nothing was read from the shared folder, which holds a passing artifact.
func fr1979MustNotBeChecked(t *testing.T, f *geRow17Fixture, childID string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := f.al.JudgeCriteria(context.Background(), geRow17GoalInput(childID))
	if result.Verdict != nil && result.Verdict.Met {
		t.Error("the goal was met from the shared folder although the helper's copy cannot be used (FR-032)")
	}
	if !result.Unavailable && !strings.Contains(result.Reason, "could not verify") {
		t.Errorf("want the goal reported as not checkable, got unavailable=%v reason=%q", result.Unavailable, result.Reason)
	}
	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(childID))
	if strings.Contains(diffText, "from-copy") {
		t.Errorf("verifier diff was read from the shared folder; rendered=%q", diffText)
	}
}

// FR-032: a missing, removed or unsafe copy never falls back to the shared
// folder.
func TestIsolationGoal1979_UnusableCopyIsNotChecked(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, copyDir := f.admitIsolatedChild(t)
		if err := os.Rename(copyDir, copyDir+"-moved"); err != nil {
			t.Fatal(err)
		}
		fr1979MustNotBeChecked(t, f, childID)
	})
	t.Run("unsafe", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, copyDir := f.admitIsolatedChild(t)
		alternates := filepath.Join(copyDir, ".git", "objects", "info", "alternates")
		if err := os.WriteFile(alternates, []byte(filepath.Join(f.proj+"-other", ".git", "objects")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fr1979MustNotBeChecked(t, f, childID)
	})
	t.Run("removed at the helper's end", func(t *testing.T) {
		f := geRow17Loop(t)
		r := efStart(t, f, "")
		r.finish(t)
		deadline := time.Now().Add(20 * time.Second)
		for {
			if _, err := os.Lstat(r.copyDir); errors.Is(err, os.ErrNotExist) && r.record(t).IsolationCopyRemoved != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("PRECONDITION: the unchanged copy was not removed: %+v", r.record(t).Isolation)
			}
			time.Sleep(50 * time.Millisecond)
		}
		fr1979MustNotBeChecked(t, f, r.childID)
	})
}

// FR-032 for a helper of the helper, which works in the inherited copy.
func TestIsolationGoal1979_InheritedCopyIsChecked(t *testing.T) {
	f := geRow17Loop(t)
	// The helper's turn is held, so it is still running when it delegates.
	release := make(chan struct{})
	f.prov.script = func([]providers.Message, []providers.ToolDefinition) *providers.LLMResponse {
		<-release
		return nil
	}
	child, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              "produce the artifact in your copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-fr032-child"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, derr := f.l.Dispatch(context.Background(), child.SessionID, child.Generation); derr != nil {
		t.Fatalf("Dispatch: %v", derr)
	}
	t.Cleanup(func() {
		close(release)
		iso1979WaitTurn(t, f.al, child.SessionID)
	})
	childID := child.SessionID
	w1hWaitFor(t, 30*time.Second, "the helper's isolated copy is recorded", func() bool {
		rec, werr := f.al.GetSessionLifecycleStore().Load(childID)
		return werr == nil && rec.Isolation != nil && rec.Isolation.Path != ""
	})
	rec, err := f.al.GetSessionLifecycleStore().Load(childID)
	if err != nil || rec.Isolation == nil || rec.Isolation.Path == "" {
		t.Fatalf("PRECONDITION: the helper has no copy: %+v, %v", rec, err)
	}
	copyDir := rec.Isolation.Path
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: childID,
		TargetAgentID:     testDefaultAgentID,
		Task:              "help inside the copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-fr032-grand"},
	})
	if err != nil {
		t.Fatalf("Launch of the helper's helper: %v", err)
	}
	near, found, err := f.al.nearestIsolationRecord(res.SessionID)
	if err != nil || !found || near.SessionID != childID {
		t.Fatalf("PRECONDITION: the helper's helper must inherit the copy of %s: %v %v", childID, found, err)
	}
	fr1979Commit(t, copyDir, "report.txt", "from-copy")
	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-shared"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := f.al.JudgeCriteria(context.Background(), geRow17GoalInput(res.SessionID))
	if result.Unavailable || result.Verdict == nil || !result.Verdict.Met {
		t.Errorf("the goal of the helper's helper was not checked in the inherited copy (FR-032): %+v", result)
	}
	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(res.SessionID))
	if !strings.Contains(diffText, "from-copy") || strings.Contains(diffText, "from-shared") {
		t.Errorf("verifier diff must show the inherited copy's change only; rendered=%q", diffText)
	}
}

// FR-032: a helper that finishes with no change has its goal checked in the
// copy before the copy is removed.
func TestIsolationGoal1979_CheckedBeforeTheUnchangedCopyIsRemoved(t *testing.T) {
	const task = "fr032 goal child: change nothing and claim the goal"
	f := geRow17Loop(t)
	wireSteerCompletionDeps(t, f.al)
	f.al.GetConfig().Sandbox.ToolPolicies = map[string]string{"goal_claim": "allow", "bash": "allow"}
	mia, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}
	mia.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"bash": config.ToolPolicyAllow, "goal_claim": config.ToolPolicyAllow,
	}})
	claimed := make(chan struct{}, 1)
	var claimedOnce atomic.Bool
	f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		childTurn := false
		for _, m := range msgs {
			if strings.Contains(m.Content, task) {
				childTurn = true
			}
		}
		offered := false
		for _, d := range defs {
			if d.Function.Name == "goal_claim" {
				offered = true
			}
		}
		if !childTurn || !offered || !claimedOnce.CompareAndSwap(false, true) {
			return nil
		}
		args := map[string]any{"status": "met", "evidence": "nothing needed changing"}
		raw, err := json.Marshal(args)
		if err != nil {
			panic(err)
		}
		claimed <- struct{}{}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "fr032-claim", Type: "function", Name: "goal_claim", Arguments: args,
			Function: &providers.FunctionCall{Name: "goal_claim", Arguments: string(raw)},
		}}}
	}
	// Both checks pass only at the copy's root: readme.txt with "one" is the
	// project's file, and the shared work folder has no such file at its root.
	// The goal check runs in its own goroutine, which can still be writing the
	// parent's session when the record is final; AgentLoop.Close does not wait
	// for it, so the test does.
	judged := make(chan string, 4)
	oldDone := goalDeferredAdjudicationDoneFn
	goalDeferredAdjudicationDoneFn = func(sessionID string) { judged <- sessionID }
	t.Cleanup(func() { goalDeferredAdjudicationDoneFn = oldDone })
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              task,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-fr032-clean"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
		Goal: &steer.GoalSpec{
			Criteria: []steer.Criterion{{Kind: steer.CriterionKindCheck, Text: "the project file is there",
				Check: &steer.CriterionCheck{Command: "grep -qx one readme.txt"}}},
			DoD: []steer.Criterion{{Kind: steer.CriterionKindCheck, Text: "the file is not empty",
				Check: &steer.CriterionCheck{Command: "test -s readme.txt"}}},
		},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	select {
	case <-claimed:
	case <-time.After(30 * time.Second):
		t.Fatal("PRECONDITION: the helper never claimed its goal")
	}
	select {
	case <-judged:
	case <-time.After(60 * time.Second):
		t.Fatal("the goal check never finished")
	}
	var rec *session.LifecycleRecord
	deadline := time.Now().Add(60 * time.Second)
	for {
		rec, err = f.al.GetSessionLifecycleStore().Load(res.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Terminal() && rec.IsolationCopyRemoved != nil {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec.State != session.LifecycleCompleted {
		t.Errorf("helper state = %q (%q), want completed: its goal holds in the copy and must be checked "+
			"there before the unchanged copy is removed (FR-032)", rec.State, rec.FailedReason)
	}
	if rec.IsolationCopyRemoved == nil {
		t.Errorf("the unchanged copy was not removed after the goal check: %+v", rec.Isolation)
	}
}

// FR-032: the "since the last look" marker is taken over the full diff, "new
// files included and taken before the size limit". Both questions share it.
func TestIsolationGoalProgress1979_MarkerCoversTheWholeDiff(t *testing.T) {
	asks := []struct {
		name string
		// changed reports whether the question sees a change since its last look.
		changed func(t *testing.T, al *AgentLoop, sessionID string) bool
	}{
		{"zero_output_check", func(_ *testing.T, al *AgentLoop, id string) bool {
			return !al.resolveGoalScopedDiffEmpty(id, geRow17WSID)
		}},
		{"reminder", fr1979Look},
	}
	for _, ask := range asks {
		t.Run(ask.name+"/a new file that was never committed", func(t *testing.T) {
			f := geRow17Loop(t)
			childID, copyDir := f.admitIsolatedChild(t)
			resetGoalTriggerStateForTest()
			if ask.changed(t, f.al, childID) {
				t.Fatal("PRECONDITION: the first look must report no change")
			}
			if err := os.WriteFile(filepath.Join(copyDir, "fr032-untracked.txt"), []byte("new\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if !ask.changed(t, f.al, childID) {
				t.Error("the helper's new file in its copy was not seen (FR-032)")
			}
		})
		t.Run(ask.name+"/a change past the size limit", func(t *testing.T) {
			f := geRow17Loop(t)
			childID, copyDir := f.admitIsolatedChild(t)
			resetGoalTriggerStateForTest()
			ask.changed(t, f.al, childID)
			body := strings.Repeat("fr032 filler line\n", 2*diffTotalCap/18)
			fr1979Commit(t, copyDir, "fr032-long.txt", body)
			if !ask.changed(t, f.al, childID) {
				t.Fatal("the large commit in the helper's copy was not seen as a change (FR-032)")
			}
			if ask.changed(t, f.al, childID) {
				t.Fatal("PRECONDITION: a second look with nothing new must report no change")
			}
			long := filepath.Join(copyDir, "fr032-long.txt")
			if err := os.WriteFile(long, []byte(body+"fr032 last line\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if !ask.changed(t, f.al, childID) {
				t.Error("a change beyond the size limit was not seen: the marker must cover the full diff (FR-032)")
			}
		})
	}
}

// FR-032 "The verifier may read only that one copy, and only read it: a file in
// the copy is readable, a sibling helper's copy is refused, and any write is
// refused."
func TestIsolationGoal1979_VerifierReadsOnlyItsCopy(t *testing.T) {
	const own = "fr032-limit-own-canary"
	const other = "fr032-limit-sibling-canary"
	f := geRow17LoopWith(t, config.AgentConfig{
		ID: string(coreagent.IDJudge), Name: "Judge", Type: config.AgentTypeSystem, Home: t.TempDir(),
	})
	childID, copyDir := f.admitIsolatedChild(t)
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              "the sibling helper",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-fr032-sibling"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch of the sibling: %v", err)
	}
	if _, derr := f.l.Dispatch(context.Background(), res.SessionID, res.Generation); derr != nil {
		t.Fatalf("Dispatch of the sibling: %v", derr)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	rec, err := f.al.GetSessionLifecycleStore().Load(res.SessionID)
	if err != nil || rec.Isolation == nil || rec.Isolation.Path == "" || rec.Isolation.Path == copyDir {
		t.Fatalf("PRECONDITION: the sibling needs its own copy: %+v, %v", rec, err)
	}
	ownFile := filepath.Join(copyDir, "fr032-own.txt")
	otherFile := filepath.Join(rec.Isolation.Path, "fr032-sibling.txt")
	for path, body := range map[string]string{ownFile: own, otherFile: other} {
		if werr := os.WriteFile(path, []byte(body+"\n"), 0o644); werr != nil {
			t.Fatal(werr)
		}
	}

	judge, ok := f.al.GetRegistry().GetAgent(string(coreagent.IDJudge))
	if !ok {
		t.Fatal("PRECONDITION: the verifier agent is not registered")
	}
	allowReadFilePolicy(judge)
	var calls atomic.Int32
	results := make(chan map[string]string, 8)
	judge.Provider = &geRow17Provider{script: func(msgs []providers.Message, _ []providers.ToolDefinition) *providers.LLMResponse {
		switch calls.Add(1) {
		case 1:
			return toolCallResponse("fr032-own", "read_file", map[string]any{"path": ownFile})
		case 2:
			return toolCallResponse("fr032-sib", "read_file", map[string]any{"path": otherFile})
		case 3:
			return toolCallResponse("fr032-write", "write_file",
				map[string]any{"path": ownFile, "content": "written by the verifier", "overwrite": true})
		}
		got := map[string]string{}
		for _, m := range msgs {
			if m.Role == "tool" {
				got[m.ToolCallID] += m.Content
			}
		}
		select {
		case results <- got:
		default:
		}
		return &providers.LLMResponse{Content: `{"met": true, "criteria": [{"id":"c1","met":true,"reason":"looked"}]}`}
	}}
	in := geRow17GoalInput(childID)
	in.Criteria = []task.AcceptanceCriterion{proseCriterion("c1", "the helper's work was reviewed")}
	in.ClaimText = "done"
	verdict := f.al.JudgeCriteria(context.Background(), in)

	var got map[string]string
	select {
	case got = <-results:
	default:
		t.Fatalf("PRECONDITION: the verifier never made its three calls: calls=%d result=%+v", calls.Load(), verdict)
	}
	if !strings.Contains(got["fr032-own"], own) {
		t.Errorf("the verifier could not read a file in the helper's copy (FR-032): %q", got["fr032-own"])
	}
	if got["fr032-sib"] == "" || strings.Contains(got["fr032-sib"], other) {
		t.Errorf("reading a sibling helper's copy must be refused (FR-032): %q", got["fr032-sib"])
	}
	if body, rerr := os.ReadFile(ownFile); rerr != nil || string(body) != own+"\n" {
		t.Errorf("the verifier changed a file in the copy (FR-032: read only): %q, %v; answer %q", body, rerr, got["fr032-write"])
	}
}
