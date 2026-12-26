// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 run-end rows: the step that runs when an isolated helper reaches its
// final end (or is stopped, or the gateway stops in the middle of that step).
//
// Oracles:
//   - spec "delegation-isolated-workspace-spec.md" FR-012, FR-013, FR-015,
//     FR-024, FR-025, FR-027; "Hand-back and stop-notice texts"; scenario
//     outline "The hand-back warns only about work outside the taken-over
//     branch" (planned row 46).
//   - #1979 run-end rows from the design review: a failed work-on-branch check
//     has its own fixed sentence and keeps the copy; a gateway stop inside the
//     run-end step keeps and names the copy and claims nothing; a helper of the
//     helper that still uses the copy, also after a Stop, blocks removal and
//     hand-over.
//
// Git faults and pauses are injected with a wrapper named git placed first on
// PATH after the copy was created.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	efOutsideSentence = "Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch."
	efNotCheckedLine  = "It could not be checked whether all its work is on the branch, so please look in that folder too."
	efMergeSentence   = "Please merge the branch in the project; don't run git in the helper's folder."
	// Spec 31b2483bc, contract table: an end mark without a later isolation
	// update for that round, and a deferred removal.
	efStaysAtOpening = "Its isolated copy stays at folder "
	efNoResultLine   = "No isolation result was recorded for this round."
	// The still-in-use text (#1979), after the helper's name.
	efInUseText = " finished, but something is still running in its own copy of work/proj. " +
		"The copy was not checked and nothing was handed over, so its work may be only there: folder "
	efRemovedClaim      = "so its isolated copy was removed."
	efKeptChangesClaim  = "Its changes are kept, not merged"
	efBorrowerTask      = "ef1979 borrower work"
	efStopNoticeOpening = "Its isolated copy is kept for when it resumes: folder "
)

// --- git wrapper -------------------------------------------------------------

type efGit struct {
	hits string // one line per matching call
	gate string // block mode: calls wait until this file exists
}

// efWrapGit intercepts every git call carrying subcommand. Mode "count" passes
// it through, "fail" exits 128, "block" waits for open() and then exits 128.
func efWrapGit(t *testing.T, subcommand, mode string) efGit {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	dir := t.TempDir()
	g := efGit{hits: filepath.Join(dir, "hits"), gate: filepath.Join(dir, "open")}
	act := ""
	switch mode {
	case "fail":
		act = "echo 'ef1979 fault' >&2; exit 128"
	case "block":
		act = "while [ ! -e '" + g.gate + "' ]; do sleep 0.05; done; exit 128"
	case "count":
		act = ":"
	default:
		t.Fatalf("unknown wrapper mode %q", mode)
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = '" + subcommand + "' ]; then echo hit >> '" +
		g.hits + "'; " + act + "; break; fi\ndone\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Registered after TempDir, so it runs first: no call stays blocked.
	t.Cleanup(g.open)
	return g
}

func (g efGit) open() { _ = os.WriteFile(g.gate, nil, 0o644) }

func (g efGit) count(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(g.hits)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// --- parent inbox ------------------------------------------------------------

// efInboxStrings returns every string value held in the parent's inbox.
func efInboxStrings(t *testing.T, al *AgentLoop, parent string) []string {
	t.Helper()
	entries, err := al.GetMessageInboxStore().Entries(parent)
	if err != nil {
		t.Fatalf("Entries(parent): %v", err)
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(decoded)
	return out
}

func efInboxText(t *testing.T, al *AgentLoop, parent string) string {
	t.Helper()
	return strings.Join(efInboxStrings(t, al, parent), "\n")
}

func efWait(t *testing.T, what string, limit time.Duration, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s", what, limit)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// --- work that is only in the folder (FR-013) --------------------------------

func TestIsolationRunEndHandback_FolderOnlyWork(t *testing.T) {
	write := func(t *testing.T, dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(t *testing.T, dir, name string) {
		t.Helper()
		write(t, dir, name)
		geRow17Git(t, dir, "add", "-A")
		geRow17Git(t, dir, "commit", "-q", "-m", name)
	}
	otherBranch := func(t *testing.T, dir, branch string) {
		t.Helper()
		geRow17Git(t, dir, "checkout", "-q", "-b", "ef1979-side")
		commit(t, dir, "side-ef1979.txt")
		geRow17Git(t, dir, "checkout", "-q", branch)
	}
	cases := []struct {
		name    string
		present bool
		make    func(t *testing.T, dir, branch string)
	}{
		{"uncommitted file only", true, func(t *testing.T, dir, _ string) { write(t, dir, "loose-ef1979.txt") }},
		{"commit only on another branch", true, otherBranch},
		{"other branch, loose file and a normal commit", true, func(t *testing.T, dir, branch string) {
			commit(t, dir, "normal-ef1979.txt")
			otherBranch(t, dir, branch)
			write(t, dir, "loose-ef1979.txt")
		}},
		{"stash only", true, func(t *testing.T, dir, _ string) {
			write(t, dir, "stashed-ef1979.txt")
			geRow17Git(t, dir, "add", "-A")
			geRow17Git(t, dir, "stash", "push", "-q")
		}},
		{"annotated tag only", true, func(t *testing.T, dir, branch string) {
			geRow17Git(t, dir, "checkout", "-q", "--detach")
			commit(t, dir, "tagged-ef1979.txt")
			geRow17Git(t, dir, "tag", "-a", "-m", "t", "ef1979-tag")
			geRow17Git(t, dir, "checkout", "-q", branch)
		}},
		{"detached HEAD only", true, func(t *testing.T, dir, _ string) {
			geRow17Git(t, dir, "checkout", "-q", "--detach")
			commit(t, dir, "detached-ef1979.txt")
		}},
		{"everything committed on its branch", false, func(t *testing.T, dir, _ string) { commit(t, dir, "normal-ef1979.txt") }},
		{"older tag inside the fetched history", false, func(t *testing.T, dir, _ string) {
			commit(t, dir, "first-ef1979.txt")
			geRow17Git(t, dir, "tag", "ef1979-older")
			commit(t, dir, "second-ef1979.txt")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			tc.make(t, r.copyDir, r.branch())
			r.finish(t)

			merged, sentences := false, 0
			for _, s := range efInboxStrings(t, f.al, f.steerer) {
				if strings.Contains(s, efMergeSentence) {
					merged = true
				}
				n := strings.Count(s, efOutsideSentence)
				if n > 1 {
					t.Errorf("the folder-only sentence appears %d times in one text: %s", n, s)
				}
				if n == 1 {
					sentences++
					if strings.Index(s, efOutsideSentence) > strings.Index(s, efMergeSentence) {
						t.Errorf("the folder-only sentence must come before the merge sentence: %s", s)
					}
				}
			}
			if !merged {
				t.Errorf("no hand-back naming the taken-over branch: %s", efInboxText(t, f.al, f.steerer))
			}
			if tc.present && sentences == 0 {
				t.Errorf("work is only in the folder, but the hand-back does not say so: %s", efInboxText(t, f.al, f.steerer))
			}
			if !tc.present && sentences != 0 {
				t.Errorf("all work is on the branch, but the hand-back says otherwise: %s", efInboxText(t, f.al, f.steerer))
			}
			if _, err := os.Lstat(r.copyDir); err != nil {
				t.Errorf("the changed copy must be kept: %v", err)
			}
		})
	}
}

func TestIsolationRunEnd_WorkOnBranchCheckFailsIsSaid(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	// A ref at the base that is not the branch tip makes the work-on-branch
	// check ask git about containment; that question is made to fail.
	geRow17Git(t, r.copyDir, "tag", "ef1979-at-base", f.head)
	wrapper := efWrapGit(t, "merge-base", "fail")
	r.finish(t)

	text := efInboxText(t, f.al, f.steerer)
	if wrapper.count(t) == 0 {
		t.Errorf("the run end never asked whether the work is on the branch")
	}
	if !strings.Contains(text, efNotCheckedLine) {
		t.Errorf("hand-back lacks %q: %s", efNotCheckedLine, text)
	}
	if strings.Contains(text, efOutsideSentence) {
		t.Errorf("the hand-back claims folder-only work although the check failed: %s", text)
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("the copy must be kept: %v", err)
	}
	// Spec 31b2483bc row 48: the comparison failing does not undo the fetch or
	// the decided change, and the sentence sits where the warning would.
	if n := strings.Count(text, efNotCheckedLine); n > 0 {
		if at := strings.Index(text, efNotCheckedLine); !strings.Contains(text[at:], efMergeSentence) {
			t.Errorf("the uncertainty sentence must come before the merge sentence: %s", text)
		}
	}
	if !efSourceHasBranch(t, f.proj, r.branch()) || !strings.Contains(text, r.branch()) {
		t.Errorf("the fetched branch %s must exist and be named: %s", r.branch(), text)
	}
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.Changed == nil || !*rec.Isolation.Changed || !rec.Isolation.BranchFetched {
		t.Errorf("record = %+v, want changed and fetched kept", rec.Isolation)
	}
	if rec := r.record(t); rec.Isolation != nil {
		unchecked := reflect.ValueOf(*rec.Isolation).FieldByName("WorkOutsideUnchecked")
		if !unchecked.IsValid() || unchecked.Kind() != reflect.Bool || !unchecked.Bool() || rec.Isolation.WorkOutsideBranch {
			t.Errorf("record = %+v, want the all-work-on-branch state \"not checked\", neither yes nor no", rec.Isolation)
		}
	}
}

func TestIsolationRunEnd_CheckErrorKeepsTheCopy(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	// A ref that holds no commit name: the refs cannot be read.
	bad := filepath.Join(r.copyDir, ".git", "refs", "tags", "ef1979-bad")
	if err := os.MkdirAll(filepath.Dir(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("not-a-commit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.finish(t)

	text := efInboxText(t, f.al, f.steerer)
	if !strings.Contains(text, r.copyDir) {
		t.Errorf("the failed check is not visible: the hand-back never names the folder %s: %s", r.copyDir, text)
	}
	if strings.Contains(text, efRemovedClaim) || strings.Contains(text, r.branch()) {
		t.Errorf("a failed check must claim neither removal nor a branch: %s", text)
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("the copy must be kept: %v", err)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project gained branch %s after a failed check", r.branch())
	}
	if rec := r.record(t); rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.Changed != nil {
		t.Errorf("record = %+v, want the binding with no decided value", rec.Isolation)
	}
}

func TestIsolationRunEnd_BackgroundJobAliveNoCheckYet(t *testing.T) {
	const arg = "47.197903"
	f := geRow17Loop(t)
	r := efStart(t, f, "sleep "+arg)
	efCommitInCopy(t, r.copyDir)
	check := efWrapGit(t, "read-tree", "count")
	r.finish(t)
	efRequireAlive(t, r, arg)

	if n := check.count(t); n != 0 {
		t.Errorf("the copy was checked %d time(s) while a background job still uses it", n)
	}
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.Changed != nil || rec.Isolation.BranchFetched {
		t.Errorf("record = %+v, want no check result and no fetch yet", rec.Isolation)
	}
	efAssertStillInUse(t, f, r, efInboxText(t, f.al, f.steerer))
}

func TestIsolationRunEnd_FinishedHelperCheckedOnlyOnce(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	check := efWrapGit(t, "read-tree", "count")
	r.finish(t)

	first := check.count(t)
	if first == 0 {
		t.Fatalf("the run end never checked the copy")
	}
	noticesBefore := strings.Count(efInboxText(t, f.al, f.steerer), efKeptChangesClaim)
	restart := efRestartAndRecover(t, f.home, r.childID)
	if n := check.count(t); n != first {
		t.Errorf("a restart checked the finished helper again: %d check calls, then %d", first, n)
	}
	if after := strings.Count(efInboxText(t, restart, f.steerer), efKeptChangesClaim); after != noticesBefore {
		t.Errorf("the hand-back was repeated after a restart: %d, then %d", noticesBefore, after)
	}
}

// --- the gateway stops inside the run-end step --------------------------------

// efRestartAndRecover builds a second loop over the same home, as a restarted
// gateway, and runs boot recovery for one session.
func efRestartAndRecover(t *testing.T, home, childID string) *AgentLoop {
	t.Helper()
	restart := rerRestartLoop(t, home)
	epochs := session.NewBootEpochStore(filepath.Join(home, "boot_epoch"))
	if _, err := epochs.Mint(); err != nil {
		t.Fatalf("restart Mint: %v", err)
	}
	restart.SetBootEpochStore(epochs)
	recovery := &SteerBootRecovery{
		Lifecycle:  restart.GetSessionLifecycleStore(),
		Sessions:   restart.GetSessionStore(),
		Inbox:      restart.GetMessageInboxStore(),
		BootEpoch:  epochs,
		Classifier: NewSteerRecordClassifier(restart.GetSessionLifecycleStore(), restart.GetSessionStore()),
		Deliverer:  restart.getUpwardDeliverer(),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := recovery.Run(context.Background()); err != nil {
			t.Logf("boot recovery of %s: %v", childID, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("boot recovery did not return within 30 s")
	}
	return restart
}

func TestIsolationRunEnd_GatewayStopDuringTheStepKeepsAndNamesTheCopy(t *testing.T) {
	// Spec 31b2483bc (rows 29 and 49): the end mark is written first and the
	// result only in a later isolation update. A stop before that update claims
	// no branch and no change, wherever in the step it lands.
	stages := []struct {
		name       string
		subcommand string
		// fetched: the hand-over had already happened, so the project may hold
		// the branch although no result was recorded.
		fetched bool
		// loose: the work is an uncommitted file only, so the check has to
		// compare files and the stop lands before any result.
		loose bool
	}{
		{"after the end mark, before the check result", "read-tree", false, true},
		{"during the hand-over fetch", "index-pack", false, false},
		{"during the work-on-branch check", "merge-base", true, false},
	}
	for _, stage := range stages {
		t.Run(stage.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			if stage.loose {
				if err := os.WriteFile(filepath.Join(r.copyDir, "loose-ef1979.txt"), []byte("loose"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				efCommitInCopy(t, r.copyDir)
				geRow17Git(t, r.copyDir, "tag", "ef1979-at-base", f.head)
			}
			wrapper := efWrapGit(t, stage.subcommand, "block")
			close(r.release)
			efWait(t, "the run-end step's git "+stage.subcommand, 20*time.Second, func() bool { return wrapper.count(t) > 0 })
			before := wrapper.count(t)
			marked, err := f.al.GetSessionLifecycleStore().Load(r.childID)
			if err != nil {
				t.Fatalf("Load during the step: %v", err)
			}
			if !marked.Terminal() {
				t.Errorf("the step runs before the end mark: state %q", marked.State)
			}
			recordFile := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), r.childID+".jsonl")
			atMark, err := os.ReadFile(recordFile)
			if err != nil {
				t.Fatalf("read the record file: %v", err)
			}

			// The first process stays stuck (it is "gone"); a second one starts.
			restart := efRestartAndRecover(t, f.home, r.childID)
			text := efInboxText(t, restart, f.steerer)
			rec, err := restart.GetSessionLifecycleStore().Load(r.childID)
			if err != nil {
				t.Fatalf("Load after restart: %v", err)
			}
			if _, statErr := os.Lstat(r.copyDir); statErr != nil {
				t.Errorf("the copy must be kept: %v", statErr)
			}
			if !strings.Contains(text, r.copyDir) {
				t.Errorf("after the restart the copy %s is not named: %s", r.copyDir, text)
			}
			if strings.Contains(text, efRemovedClaim) {
				t.Errorf("a removal is claimed: %s", text)
			}
			if n := wrapper.count(t); n != before {
				t.Errorf("the interrupted step was retried: %d git %s calls, then %d", before, stage.subcommand, n)
			}
			if rec.Isolation == nil || !rec.Isolation.Bound() {
				t.Errorf("record = %+v, want the binding kept", rec.Isolation)
			}
			want := efStaysAtOpening + r.copyDir + ". " + efNoResultLine
			if !strings.Contains(text, want) {
				t.Errorf("hand-back lacks %q: %s", want, text)
			}
			if strings.Contains(text, r.branch()) || strings.Contains(text, efKeptChangesClaim) {
				t.Errorf("a branch or a change is claimed although there was no result: %s", text)
			}
			if rec.Isolation != nil && (rec.Isolation.Changed != nil || rec.Isolation.BranchFetched) {
				t.Errorf("record = %+v, want no result recorded", rec.Isolation)
			}
			if !stage.fetched && efSourceHasBranch(t, f.proj, r.branch()) {
				t.Errorf("the project gained branch %s", r.branch())
			}
			efAssertFolderOnlyReport(t, restart, f.steerer, r.childID, r.copyDir, r.branch())
			after, err := os.ReadFile(recordFile)
			if err != nil {
				t.Fatalf("read the record file after restart: %v", err)
			}
			if !bytes.HasPrefix(after, atMark) {
				t.Errorf("records written before the stop were rewritten")
			}
			first := efNoticeIDs(t, restart, f.steerer, efNoResultLine)
			if len(first) != 1 {
				t.Errorf("the pending text was delivered %d times, want exactly once: %v", len(first), first)
			}
			again := efRestartAndRecover(t, f.home, r.childID)
			if second := efNoticeIDs(t, again, f.steerer, efNoResultLine); len(second) != 1 || strings.Join(second, ",") != strings.Join(first, ",") {
				t.Errorf("after a second restart the pending notices are %v, want the same single one %v", second, first)
			}
		})
	}
}

// efAssertFolderOnlyReport asks status and peek as the parent. Spec 31b2483bc:
// an end mark without that round's later isolation update reports the folder
// only, with no branch and no changed value.
func efAssertFolderOnlyReport(t *testing.T, al *AgentLoop, parent, childID, copyDir, branch string) {
	t.Helper()
	tool := delegateToolFor(t, al)
	ctx := tools.WithTranscriptSessionID(context.Background(), parent)

	status := tool.Execute(ctx, map[string]any{"action": "status", "session_id": childID})
	if status.IsError {
		t.Fatalf("status: %s", status.ForLLM)
	}
	if !strings.Contains(status.ForLLM, copyDir) {
		t.Errorf("status does not name the kept folder %s: %s", copyDir, status.ForLLM)
	}
	if strings.Contains(status.ForLLM, branch) || strings.Contains(status.ForLLM, "changes kept") {
		t.Errorf("status claims a branch or changes for a round without a result: %s", status.ForLLM)
	}

	peek := tool.Execute(ctx, map[string]any{"action": "peek", "session_id": childID})
	if peek.IsError {
		t.Fatalf("peek: %s", peek.ForLLM)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(peek.ForLLM), &fields); err != nil {
		t.Fatalf("peek %q: %v", peek.ForLLM, err)
	}
	if _, ok := fields["isolation_path"]; !ok {
		t.Errorf("peek lacks isolation_path: %s", peek.ForLLM)
	}
	for _, key := range []string{"isolation_branch", "isolation_changed"} {
		if value, ok := fields[key]; ok {
			t.Errorf("peek reports %s = %s for a round without a result", key, value)
		}
	}
}

// Spec 31b2483bc row 49, second variant: an earlier round's successful result
// stays in history and is not reported for a later round that has none.
func TestIsolationRunEnd_GatewayStopAfterAnEarlierResultReportsFolderOnly(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	r.finish(t)

	first := r.record(t)
	if first.Isolation == nil || first.Isolation.Changed == nil || !*first.Isolation.Changed || !first.Isolation.BranchFetched {
		t.Fatalf("PRECONDITION: first round's result = %+v, want changed and fetched", first.Isolation)
	}

	wrapper := efWrapGit(t, "read-tree", "block")
	revived, err := f.al.ReviveStoppedSession(context.Background(), r.childID, w1hOwner("ef1979-owner"), "ef1979 next round")
	if err != nil || !revived {
		t.Fatalf("PRECONDITION: revive = %v, %v", revived, err)
	}
	efWait(t, "the second round's end-of-copy check", 20*time.Second, func() bool { return wrapper.count(t) > 0 })
	marked := r.record(t)
	if !marked.Terminal() || marked.Generation <= first.Generation {
		t.Fatalf("PRECONDITION: at the check, record is generation %d state %q; want a later, ended round",
			marked.Generation, marked.State)
	}
	recordFile := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), r.childID+".jsonl")
	atMark, err := os.ReadFile(recordFile)
	if err != nil {
		t.Fatalf("read the record file: %v", err)
	}

	restart := efRestartAndRecover(t, f.home, r.childID)

	efAssertFolderOnlyReport(t, restart, f.steerer, r.childID, r.copyDir, r.branch())
	want := efStaysAtOpening + r.copyDir + ". " + efNoResultLine
	found := false
	for _, text := range efInboxStrings(t, restart, f.steerer) {
		if !strings.Contains(text, efNoResultLine) {
			continue
		}
		found = true
		if strings.Contains(text, r.branch()) || strings.Contains(text, efKeptChangesClaim) {
			t.Errorf("the earlier round's result is claimed for this one: %s", text)
		}
		if !strings.Contains(text, want) {
			t.Errorf("hand-back lacks %q: %s", want, text)
		}
	}
	if !found {
		t.Errorf("no hand-back says %q: %s", want, efInboxText(t, restart, f.steerer))
	}
	after, err := os.ReadFile(recordFile)
	if err != nil {
		t.Fatalf("read the record file after restart: %v", err)
	}
	if !bytes.HasPrefix(after, atMark) {
		t.Errorf("records written before the stop were rewritten")
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("the copy must be kept: %v", err)
	}
}

// --- a stop between the isolation update and the parent notice ----------------

// efNoticeIDs returns the message id of every parent inbox message that carries
// needle.
func efNoticeIDs(t *testing.T, al *AgentLoop, parent, needle string) []string {
	t.Helper()
	entries, err := al.GetMessageInboxStore().Entries(parent)
	if err != nil {
		t.Fatalf("Entries(parent): %v", err)
	}
	var ids []string
	for _, entry := range entries {
		if entry.Kind != session.InboxEntryMessage {
			continue
		}
		raw, err := json.Marshal(entry.Message)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), needle) {
			continue
		}
		var message struct {
			ID string `json:"message_id"`
		}
		if err := json.Unmarshal(raw, &message); err != nil || message.ID == "" {
			t.Fatalf("notice without a message id: %s (%v)", raw, err)
		}
		ids = append(ids, message.ID)
	}
	return ids
}

// efStuckDeliverer passes every delivery through except the first one carrying
// needle: that one never happens, as when the gateway stops just before it.
type efStuckDeliverer struct {
	next    steer.UpwardDeliverer
	needle  string
	reached chan string
	gate    chan struct{}
	once    sync.Once
}

func (d *efStuckDeliverer) Deliver(ctx context.Context, event steer.UpwardEvent) (steer.Delivery, error) {
	raw, err := json.Marshal(event.Message)
	if err != nil {
		return steer.Delivery{}, err
	}
	stuck := false
	if strings.Contains(string(raw), d.needle) {
		d.once.Do(func() { stuck = true })
	}
	if !stuck {
		return d.next.Deliver(ctx, event)
	}
	var message struct {
		ID string `json:"message_id"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return steer.Delivery{}, err
	}
	d.reached <- message.ID
	<-d.gate
	return steer.Delivery{}, context.Canceled
}

// A stop after the isolation update and before the parent notice (#1979): a
// restart delivers that notice exactly once, and a second restart adds none.
func TestIsolationRunEnd_GatewayStopBeforeTheNoticeDeliversItOnce(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)

	classifier := NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())
	stuck := &efStuckDeliverer{
		next:    f.al.getUpwardDeliverer(),
		needle:  efKeptChangesClaim,
		reached: make(chan string, 1),
		gate:    make(chan struct{}),
	}
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(classifier), steer.NopBoundaryObserver{}, stuck)
	t.Cleanup(func() { close(stuck.gate) })
	close(r.release)

	var id string
	select {
	case id = <-stuck.reached:
	case <-time.After(30 * time.Second):
		t.Fatalf("PRECONDITION: no notice of the kept copy went to the parent: %s", efInboxText(t, f.al, f.steerer))
	}
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.Changed == nil || !rec.Isolation.BranchFetched {
		t.Fatalf("PRECONDITION: at the notice, the isolation update = %+v, want it already recorded", rec.Isolation)
	}
	if ids := efNoticeIDs(t, f.al, f.steerer, efKeptChangesClaim); len(ids) != 0 {
		t.Fatalf("PRECONDITION: the notice is already in the inbox before the stop: %v", ids)
	}

	for _, restartName := range []string{"first restart", "second restart"} {
		restart := efRestartAndRecover(t, f.home, r.childID)
		ids := efNoticeIDs(t, restart, f.steerer, efKeptChangesClaim)
		if len(ids) != 1 || ids[0] != id {
			t.Errorf("after the %s the notices are %v, want exactly one with id %s", restartName, ids, id)
		}
	}
}

// --- what status says later ---------------------------------------------------

// efAssertStillInUse checks a final end while something still uses the copy
// (#1979): the exact text in the hand-back and in status, no branch, no changed
// value, the folder intact.
func efAssertStillInUse(t *testing.T, f *geRow17Fixture, r *efRun, handback string) {
	t.Helper()
	want := efInUseText + r.copyDir + "."
	if !strings.Contains(handback, want) {
		t.Errorf("hand-back lacks %q: %s", want, handback)
	}
	if strings.Contains(handback, r.branch()) {
		t.Errorf("the hand-back names branch %s: %s", r.branch(), handback)
	}
	if status := efStatus(t, f.al, f.steerer, r.childID); !strings.Contains(status, want) {
		t.Errorf("status lacks %q: %s", want, status)
	}
	efAssertFolderOnlyReport(t, f.al, f.steerer, r.childID, r.copyDir, r.branch())
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.Changed != nil || rec.Isolation.BranchFetched {
		t.Errorf("record = %+v, want no check result and no fetch", rec.Isolation)
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("a copy in use must be kept: %v", err)
	}
}

func efStatus(t *testing.T, al *AgentLoop, parent, childID string) string {
	t.Helper()
	ctx := tools.WithTranscriptSessionID(context.Background(), parent)
	result := delegateToolFor(t, al).Execute(ctx, map[string]any{"action": "status", "session_id": childID})
	if result.IsError {
		t.Fatalf("status: %s", result.ForLLM)
	}
	return result.ForLLM
}

// A status call after the hand-back says the same sentence about work outside
// the branch; peek carries no field for it (#1979).
func TestIsolationRunEnd_LaterStatusRepeatsTheWorkSentence(t *testing.T) {
	cases := []struct {
		name      string
		loose     bool
		checkFail bool
		want      string
	}{
		{"work outside the branch", true, false, efOutsideSentence},
		{"could not be checked", false, true, efNotCheckedLine},
		{"all work on the branch", false, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			efCommitInCopy(t, r.copyDir)
			if tc.loose {
				if err := os.WriteFile(filepath.Join(r.copyDir, "loose-ef1979.txt"), []byte("loose"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.checkFail {
				geRow17Git(t, r.copyDir, "tag", "ef1979-at-base", f.head)
				efWrapGit(t, "merge-base", "fail")
			}
			r.finish(t)
			if text := efInboxText(t, f.al, f.steerer); !strings.Contains(text, efMergeSentence) {
				t.Fatalf("PRECONDITION: no hand-back of a taken-over branch: %s", text)
			}

			status := efStatus(t, f.al, f.steerer, r.childID)
			if !strings.Contains(status, r.copyDir) {
				t.Errorf("status does not name the kept copy: %s", status)
			}
			for _, sentence := range []string{efOutsideSentence, efNotCheckedLine} {
				if got := strings.Contains(status, sentence); got != (sentence == tc.want) {
					t.Errorf("status contains %q = %v, want %v: %s", sentence, got, sentence == tc.want, status)
				}
			}
			ctx := tools.WithTranscriptSessionID(context.Background(), f.steerer)
			peek := delegateToolFor(t, f.al).Execute(ctx, map[string]any{"action": "peek", "session_id": r.childID})
			if peek.IsError {
				t.Fatalf("peek: %s", peek.ForLLM)
			}
			if strings.Contains(peek.ForLLM, "isolation_work_outside_branch") {
				t.Errorf("peek carries a field that does not exist in the contract: %s", peek.ForLLM)
			}
		})
	}
}

// An earlier round's result is not shown for a later round that ends while a
// process still uses the copy (#1979).
func TestIsolationRunEnd_InUseAfterAnEarlierResultShowsNoOldValue(t *testing.T) {
	const arg = "47.197906"
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	r.finish(t)
	first := r.record(t)
	if first.Isolation == nil || first.Isolation.Changed == nil || !first.Isolation.BranchFetched {
		t.Fatalf("PRECONDITION: first round's result = %+v, want changed and fetched", first.Isolation)
	}

	previous := f.prov.script
	started := false
	f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		childTurn := false
		for _, m := range msgs {
			if strings.Contains(m.Content, efRunTask) {
				childTurn = true
			}
		}
		if !childTurn || len(defs) == 0 || started {
			return previous(msgs, defs)
		}
		started = true
		args := map[string]any{"action": "run", "command": "sleep " + arg, "run_in_background": true}
		raw, err := json.Marshal(args)
		if err != nil {
			panic(err)
		}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "ef1979-next-1", Type: "function", Name: "bash", Arguments: args,
			Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
		}}}
	}
	revived, err := f.al.ReviveStoppedSession(context.Background(), r.childID, w1hOwner("ef1979-owner"), "ef1979 next round")
	if err != nil || !revived {
		t.Fatalf("PRECONDITION: revive = %v, %v", revived, err)
	}
	want := efInUseText + r.copyDir + "."
	efWait(t, "the second round's end", 30*time.Second, func() bool {
		rec := r.record(t)
		return rec.Terminal() && rec.Generation > first.Generation
	})
	efRequireAlive(t, r, arg)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(efInboxText(t, f.al, f.steerer), want) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if text := efInboxText(t, f.al, f.steerer); !strings.Contains(text, want) {
		t.Errorf("hand-back lacks %q: %s", want, text)
	}
	if status := efStatus(t, f.al, f.steerer, r.childID); !strings.Contains(status, want) {
		t.Errorf("status lacks %q: %s", want, status)
	}
	efAssertFolderOnlyReport(t, f.al, f.steerer, r.childID, r.copyDir, r.branch())
}

// --- a helper of the helper in the same copy (FR-025) -------------------------

// efBorrow launches a helper of the held child; it inherits the copy, starts a
// background job in it and then waits.
func efBorrow(t *testing.T, r *efRun, arg string) (borrowerID string, release func()) {
	t.Helper()
	entered := make(chan struct{})
	held := make(chan struct{})
	var once, releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(held) }) }
	t.Cleanup(release)
	prev := r.f.prov.script
	var mu sync.Mutex
	calls := 0
	r.f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		mine := false
		for _, m := range msgs {
			if m.Role == "user" && strings.Contains(m.Content, efBorrowerTask) {
				mine = true
			}
		}
		if !mine || len(defs) == 0 {
			return prev(msgs, defs)
		}
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			args := map[string]any{"action": "run", "command": "sleep " + arg, "run_in_background": true}
			raw, err := json.Marshal(args)
			if err != nil {
				panic(err)
			}
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "ef1979-borrow-1", Type: "function", Name: "bash", Arguments: args,
				Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
			}}}
		}
		once.Do(func() { close(entered) })
		<-held
		return &providers.LLMResponse{Content: "ef1979 borrower done"}
	}
	res, err := r.f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: r.childID,
		TargetAgentID:     testDefaultAgentID,
		Task:              efBorrowerTask,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-ef1979-borrow"},
	})
	if err != nil {
		t.Fatalf("Launch borrower: %v", err)
	}
	dr, dispatchErr := r.f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if dispatchErr != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch borrower = %+v, %v; want running", dr, dispatchErr)
	}
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("PRECONDITION: the borrower never started its background job")
	}
	efRequireAlive(t, r, arg)
	for _, pid := range efLivePIDs(t, arg) {
		cwd, cwdErr := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
		if cwdErr != nil || cwd != r.copyDir {
			t.Fatalf("PRECONDITION: the borrower's job works in %q (%v), want the child's copy %s", cwd, cwdErr, r.copyDir)
		}
	}
	return res.SessionID, release
}

// Spec 31b2483bc row 30: a changed copy proves the hand-over is blocked, a
// clean copy proves the removal is blocked.
var efCopyStates = []struct {
	name    string
	changed bool
}{{"changed copy", true}, {"clean copy", false}}

func TestIsolationRunEnd_RunningBorrowerBlocksRemovalAndHandover(t *testing.T) {
	for _, tc := range efCopyStates {
		t.Run(tc.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			efBorrow(t, r, "47.197904")
			if tc.changed {
				efCommitInCopy(t, r.copyDir)
			}
			close(r.release)
			iso1979WaitTurn(t, f.al, r.childID)

			if _, err := os.Lstat(r.copyDir); err != nil {
				t.Errorf("the copy must be kept while the helper's helper runs: %v", err)
			}
			if efSourceHasBranch(t, f.proj, r.branch()) {
				t.Errorf("the branch was handed over while the helper's helper still uses the copy")
			}
			if text := efInboxText(t, f.al, f.steerer); strings.Contains(text, efRemovedClaim) {
				t.Errorf("a removal is claimed: %s", text)
			}
		})
	}
}

func TestIsolationRunEnd_StoppedBorrowersJobBlocksRemovalAndHandover(t *testing.T) {
	for _, tc := range efCopyStates {
		t.Run(tc.name, func(t *testing.T) {
			const arg = "47.197905"
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			borrower, releaseBorrower := efBorrow(t, r, arg)
			if tc.changed {
				efCommitInCopy(t, r.copyDir)
			}
			// A plain Stop leaves the stopped helper's background job alive.
			if _, err := f.al.StopSession(context.Background(), StopRequest{SessionID: borrower, By: w1hOwner("ef1979-owner")}); err != nil {
				t.Fatalf("StopSession(borrower): %v", err)
			}
			releaseBorrower()
			efWait(t, "the borrower's stop", 20*time.Second, func() bool {
				rec, err := f.al.GetSessionLifecycleStore().Load(borrower)
				return err == nil && rec.State == session.LifecycleStopped
			})
			r.finish(t)
			efRequireAlive(t, r, arg)

			if _, err := os.Lstat(r.copyDir); err != nil {
				t.Errorf("the copy must be kept: %v", err)
			}
			if efSourceHasBranch(t, f.proj, r.branch()) {
				t.Errorf("the branch was handed over while a stopped helper's job still uses the copy")
			}
			text := efInboxText(t, f.al, f.steerer)
			efAssertStillInUse(t, f, r, text)
			if strings.Contains(text, efRemovedClaim) {
				t.Errorf("a removal is claimed: %s", text)
			}
		})
	}
}

// --- Stop, native and the three external programs -----------------------------

func TestIsolationRunEnd_NativeStopKeepsAndNamesTheFolderOnly(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	if _, err := f.al.StopSession(context.Background(), StopRequest{SessionID: r.childID, By: w1hOwner("ef1979-owner")}); err != nil {
		t.Fatalf("StopSession: %v", err)
	}
	close(r.release)
	efAssertStopped(t, f.al, f.steerer, f.proj, r.childID, r.copyDir)
}

func efAssertStopped(t *testing.T, al *AgentLoop, parent, proj, childID, copyDir string) {
	t.Helper()
	want := efStopNoticeOpening + copyDir + ". Nothing was merged."
	efWait(t, "the stop notice naming the folder", 30*time.Second, func() bool {
		return strings.Contains(efInboxText(t, al, parent), want)
	})
	if _, err := os.Lstat(copyDir); err != nil {
		t.Errorf("a Stop must keep the copy: %v", err)
	}
	if efSourceHasBranch(t, proj, "worktree-"+childID) {
		t.Errorf("a Stop handed the branch over")
	}
	rec, err := al.GetSessionLifecycleStore().Load(childID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if rec.State != session.LifecycleStopped || rec.Isolation == nil || rec.Isolation.Changed != nil || rec.Isolation.BranchFetched {
		t.Errorf("record = %s %+v, want stopped, bound, no check and no fetch", rec.State, rec.Isolation)
	}
}

// efDriver is an external program double: it works in its real working
// folder through act, then prints its answer and ends.
type efDriver struct {
	*extLockDriver
	act     func(ctx context.Context, workDir string)
	started chan struct{}
	once    sync.Once
}

func (d *efDriver) Run(ctx context.Context, opts runner.RunOptions) (<-chan runner.RunEvent, error) {
	d.act(ctx, opts.WorkDir)
	d.once.Do(func() { close(d.started) })
	ch := make(chan runner.RunEvent, 2)
	ch <- runner.RunEvent{Kind: runner.EventKindOutput, Output: &runner.OutputEvent{Text: efRunAnswer}}
	ch <- runner.RunEvent{Kind: runner.EventKindEnd}
	close(ch)
	return ch, nil
}

func efInstallDriver(t *testing.T, cli string, act func(context.Context, string)) *efDriver {
	t.Helper()
	d := &efDriver{extLockDriver: newExtLockDriver(cli), act: act, started: make(chan struct{})}
	prev := newExternalDriver
	newExternalDriver = func(string, runner.ConsentHandler) (runner.ExternalAgentRunner, error) { return d, nil }
	t.Cleanup(func() { newExternalDriver = prev })
	return d
}

func efExternalCommit(t *testing.T, dir string) {
	if err := os.WriteFile(filepath.Join(dir, "report-ef1979.txt"), []byte("from-program"), 0o644); err != nil {
		t.Errorf("program write: %v", err)
		return
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "artifact"}} {
		if out, err := iso1979GitErr(dir, args...); err != nil {
			t.Errorf("program git %v: %v\n%s", args, err, out)
		}
	}
}

func TestIsolationRunEnd_ExternalPrograms(t *testing.T) {
	for _, cli := range []string{"claude-code", "codex", "opencode"} {
		for _, end := range []string{"changed", "unchanged", "stopped"} {
			t.Run(cli+"/"+end, func(t *testing.T) {
				f := newExtLockFixture(t)
				wireSteerCompletionDeps(t, f.al)
				hold := make(chan struct{})
				var holdOnce sync.Once
				t.Cleanup(func() { holdOnce.Do(func() { close(hold) }) })
				inProgram := make(chan struct{})
				d := efInstallDriver(t, cli, func(ctx context.Context, dir string) {
					if end != "unchanged" {
						efExternalCommit(t, dir)
					}
					if end == "stopped" {
						close(inProgram)
						select {
						case <-ctx.Done():
						case <-hold:
						}
					}
				})
				res := f.launch(t, f.agentForCLI(cli), true)
				if dr := f.dispatch(t, res.SessionID, res.Generation); dr.State != steer.DispatchRunning {
					t.Fatalf("Dispatch state = %q, want running", dr.State)
				}
				copyDir := isolationCopyDir(f.home, extLockWSID, res.SessionID)
				branch := "worktree-" + res.SessionID

				if end == "stopped" {
					select {
					case <-inProgram:
					case <-time.After(30 * time.Second):
						t.Fatal("PRECONDITION: the program never started")
					}
					if _, err := f.al.StopSession(context.Background(), StopRequest{SessionID: res.SessionID, By: w1hOwner("ef1979-owner")}); err != nil {
						t.Fatalf("StopSession: %v", err)
					}
					efAssertStopped(t, f.al, f.steerer, f.proj, res.SessionID, copyDir)
					return
				}

				select {
				case <-d.started:
				case <-time.After(30 * time.Second):
					t.Fatal("PRECONDITION: the program never ran")
				}
				efWait(t, "CONTROL: the program's final end", 40*time.Second, func() bool {
					return f.record(t, res.SessionID).Terminal() && strings.Contains(efInboxText(t, f.al, f.steerer), efRunAnswer)
				})
				if st := f.record(t, res.SessionID).State; st != session.LifecycleCompleted {
					t.Fatalf("CONTROL: final state %s, want completed", st)
				}
				text := efInboxText(t, f.al, f.steerer)
				if end == "unchanged" {
					if !strings.Contains(text, efRemovedClaim) {
						t.Errorf("the hand-back does not say the unchanged copy was removed: %s", text)
					}
					if _, err := os.Lstat(copyDir); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("the clean copy is still there (%v)", err)
					}
					if efSourceHasBranch(t, f.proj, branch) {
						t.Errorf("the project gained branch %s from a clean run", branch)
					}
					return
				}
				want := efKeptChangesClaim + ": folder " + copyDir + ", branch " + branch + " in "
				if !strings.Contains(text, want) {
					t.Errorf("hand-back lacks %q: %s", want, text)
				}
				if !efSourceHasBranch(t, f.proj, branch) {
					t.Errorf("the project has no branch %s after a changed run", branch)
				}
				if _, err := os.Lstat(copyDir); err != nil {
					t.Errorf("the changed copy must be kept: %v", err)
				}
			})
		}
	}
}
