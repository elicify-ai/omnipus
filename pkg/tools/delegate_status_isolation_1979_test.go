// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// #1979 status and peek copy facts. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-014 and FR-031 (the kept-copy
// presence table: recorded facts, independent of lifecycle state, never a
// disk probe, retained across continuation), the rule that the branch is
// named only after the end-of-run fetch took it into the project (before
// it: folder only; a failed fetch: folder and reason), and dataset D4 row 2
// (a non-isolated child keeps today's fields and prose). The full transition
// set of TestDelegateIsolationToolParity needs the run, stop and revival
// paths; these rows pin the read side on seeded records.

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	isoStatusBase   = "0123456789abcdef0123456789abcdef01234567"
	isoStatusPath   = "/nonexistent-1979/copies/child-x"
	isoStatusBranch = "worktree-child-x"
	isoStatusSource = "/nonexistent-1979/work/my-project"
)

func isoStatusBool(v bool) *bool { return &v }

func isoStatusBound(changed *bool, partlyRemoved bool) *session.IsolationCopy {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	return &session.IsolationCopy{
		Repo: "work/my-project", BaseCommit: isoStatusBase, SourceRepo: isoStatusSource,
		Path: isoStatusPath, Branch: isoStatusBranch, BoundAt: &at, Changed: changed,
		PartlyRemoved: partlyRemoved,
	}
}

// isoStatusFetched is isoStatusBound after a successful end-of-run fetch.
func isoStatusFetched(changed *bool, partlyRemoved bool) *session.IsolationCopy {
	c := isoStatusBound(changed, partlyRemoved)
	c.BranchFetched = true
	return c
}

// isoStatusPartlyRemovedLine is the spec sentence for a removal that failed
// partway (hand-back and stop-notice table, "Removal failed partway"):
// `Its isolated copy was only partly removed (<what remains>). Nothing else
// was deleted.` What remains is the copy folder; the spec does not fix the
// article before it.
var isoStatusPartlyRemovedLine = regexp.MustCompile(
	`Its isolated copy was only partly removed \((the )?folder ` + regexp.QuoteMeta(isoStatusPath) + `\)\. Nothing else was deleted\.`)

const isoStatusFetchFailure = "the copy's git folder is not a plain folder of its own"

type isoStatusRow struct {
	name        string
	state       session.LifecycleState
	iso         *session.IsolationCopy
	removed     *session.IsolationCopyRemoved
	wantBinding bool
	wantBranch  bool // isolation_branch present and the branch named in the prose
	wantChanged *bool
	wantProse   string         // substring of the status text; "" means no copy clause at all
	wantMatch   *regexp.Regexp // the status text must match it (instead of wantProse)
}

func isoStatusRows() []isoStatusRow {
	removedAt := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	rows := make([]isoStatusRow, 0, 14)
	rows = append(rows, []isoStatusRow{
		{name: "no isolation", state: session.LifecycleRunning},
		{name: "queued first start, not yet bound", state: session.LifecycleQueued,
			iso: &session.IsolationCopy{Repo: "work/my-project"}},
		{name: "first pass, before the end fetch: folder only", state: session.LifecycleRunning,
			iso: isoStatusBound(nil, false), wantBinding: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath},
		{name: "stopped first pass, before the end fetch: folder only", state: session.LifecycleStopped,
			iso: isoStatusBound(nil, false), wantBinding: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath},
		{name: "branch fetched, no decided check: folder and branch", state: session.LifecycleCompleted,
			iso: isoStatusFetched(nil, false), wantBinding: true, wantBranch: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + ", branch " + isoStatusBranch + " in the project"},
		{name: "fetch failed: folder and reason", state: session.LifecycleCompleted,
			iso: func() *session.IsolationCopy {
				c := isoStatusBound(nil, false)
				c.FetchFailure = isoStatusFetchFailure
				return c
			}(), wantBinding: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + "; its work could not be brought into the project (" + isoStatusFetchFailure + ")"},
		{name: "clean, removal deferred or failed", state: session.LifecycleCompleted,
			iso: isoStatusFetched(isoStatusBool(false), false), wantBinding: true, wantBranch: true, wantChanged: isoStatusBool(false),
			wantProse: ", branch " + isoStatusBranch + " in the project, found clean, not removed"},
		// A removal that failed partway is one recorded state. The clean
		// path never hands a branch over, so no branch is named or reported.
		{name: "partly removed, completed: the folder remains", state: session.LifecycleCompleted,
			iso: isoStatusBound(isoStatusBool(false), true), wantBinding: true, wantChanged: isoStatusBool(false),
			wantMatch: isoStatusPartlyRemovedLine},
		{name: "partly removed, failed: the folder remains", state: session.LifecycleFailed,
			iso: isoStatusBound(isoStatusBool(false), true), wantBinding: true, wantChanged: isoStatusBool(false),
			wantMatch: isoStatusPartlyRemovedLine},
		{name: "clean copy fully removed", state: session.LifecycleCompleted,
			removed: &session.IsolationCopyRemoved{Outcome: session.LifecycleCompleted, RemovedAt: removedAt}},
	}...)
	// Changed-kept: the recorded true is reported in every state (D1 row 7).
	for _, st := range []session.LifecycleState{
		session.LifecycleCompleted, session.LifecycleQueued, session.LifecycleRunning, session.LifecycleStopped,
	} {
		rows = append(rows, isoStatusRow{name: "changed kept, " + string(st), state: st,
			iso: isoStatusFetched(isoStatusBool(true), false), wantBinding: true, wantBranch: true, wantChanged: isoStatusBool(true),
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + ", branch " + isoStatusBranch + " in the project, changes kept, not merged"})
	}
	return rows
}

func TestDelegateStatusPeek1979_RecordedCopyFacts(t *testing.T) {
	tool, lc, _, _ := newADR053TestTool(t)
	ctx := WithTranscriptSessionID(context.Background(), "parent-1")
	for i, row := range isoStatusRows() {
		t.Run(row.name, func(t *testing.T) {
			id := "child-" + string(rune('a'+i))
			rec := &session.LifecycleRecord{
				SessionID: id, Generation: 1, State: row.state,
				OwnerScopeKind: session.OwnerScopeHuman,
				SteeredBy:      &session.SteeredBy{SteeringSessionID: "parent-1", RootSessionID: "parent-1"},
				WorkspaceID:    "ws-1", AgentID: "worker",
				Isolation: row.iso, IsolationCopyRemoved: row.removed,
			}
			if row.state == session.LifecycleFailed {
				rec.FailedReason = "judge_rounds_exhausted"
			}
			if row.state == session.LifecycleStopped {
				rec.StopNote = &session.StopNote{At: time.Now(), By: "human:tester", Seq: 1, Cause: session.StopCauseTimeout}
			}
			if err := lc.Persist(rec); err != nil {
				t.Fatalf("seed: %v", err)
			}

			status := tool.Execute(ctx, map[string]any{"action": "status", "session_id": id})
			if status.IsError {
				t.Fatalf("status error: %s", status.ForLLM)
			}
			switch {
			case row.wantMatch != nil:
				if !row.wantMatch.MatchString(status.ForLLM) {
					t.Fatalf("status %q, want it to match %q", status.ForLLM, row.wantMatch)
				}
			case row.wantProse == "":
				if strings.Contains(status.ForLLM, "isolated copy") {
					t.Fatalf("status %q carries a copy clause, want none", status.ForLLM)
				}
			case !strings.Contains(status.ForLLM, row.wantProse):
				t.Fatalf("status %q, want it to contain %q", status.ForLLM, row.wantProse)
			}
			if !row.wantBranch && strings.Contains(status.ForLLM, isoStatusBranch) {
				t.Fatalf("status %q names the branch before the end fetch", status.ForLLM)
			}

			peek := tool.Execute(ctx, map[string]any{"action": "peek", "session_id": id})
			if peek.IsError {
				t.Fatalf("peek error: %s", peek.ForLLM)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(peek.ForLLM), &raw); err != nil {
				t.Fatalf("peek %q: %v", peek.ForLLM, err)
			}
			checkIsoPeekField(t, raw, "isolation_path", row.wantBinding, `"`+isoStatusPath+`"`)
			checkIsoPeekField(t, raw, "isolation_branch", row.wantBranch, `"`+isoStatusBranch+`"`)
			wantChanged := ""
			if row.wantChanged != nil {
				wantChanged = "false"
				if *row.wantChanged {
					wantChanged = "true"
				}
			}
			checkIsoPeekField(t, raw, "isolation_changed", row.wantChanged != nil, wantChanged)
		})
	}
}

func checkIsoPeekField(t *testing.T, raw map[string]json.RawMessage, key string, present bool, want string) {
	t.Helper()
	got, ok := raw[key]
	if ok != present {
		t.Fatalf("peek key %s present=%v, want %v (peek %v)", key, ok, present, raw)
	}
	if present && string(got) != want {
		t.Fatalf("peek %s = %s, want %s", key, got, want)
	}
}
