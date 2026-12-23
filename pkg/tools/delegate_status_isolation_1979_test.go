// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// #1979 status and peek copy facts. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-014 and FR-031 (the kept-copy
// presence table: recorded facts, independent of lifecycle state, never a
// disk probe, retained across continuation) and dataset D4 row 2 (a
// non-isolated child keeps today's fields and prose). The full transition
// set of TestDelegateIsolationToolParity needs the run, stop and revival
// paths; these rows pin the read side on seeded records.

import (
	"context"
	"encoding/json"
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

func isoStatusBound(changed *bool, folderRemoved, branchRemoved bool) *session.IsolationCopy {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	return &session.IsolationCopy{
		Repo: "work/my-project", BaseCommit: isoStatusBase, SourceRepo: isoStatusSource,
		Path: isoStatusPath, Branch: isoStatusBranch, BoundAt: &at, Changed: changed,
		FolderRemoved: folderRemoved, BranchRemoved: branchRemoved,
	}
}

type isoStatusRow struct {
	name        string
	state       session.LifecycleState
	iso         *session.IsolationCopy
	removed     *session.IsolationCopyRemoved
	wantBinding bool
	wantChanged *bool
	wantProse   string // substring of the status text; "" means no copy clause at all
}

func isoStatusRows() []isoStatusRow {
	removedAt := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	rows := make([]isoStatusRow, 0, 12)
	rows = append(rows, []isoStatusRow{
		{name: "no isolation", state: session.LifecycleRunning},
		{name: "queued first start, not yet bound", state: session.LifecycleQueued,
			iso: &session.IsolationCopy{Repo: "work/my-project"}},
		{name: "first pass, no decided check", state: session.LifecycleRunning,
			iso: isoStatusBound(nil, false, false), wantBinding: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + ", branch " + isoStatusBranch},
		{name: "stopped first pass, no decided check", state: session.LifecycleStopped,
			iso: isoStatusBound(nil, false, false), wantBinding: true,
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + ", branch " + isoStatusBranch},
		{name: "clean, removal deferred or failed", state: session.LifecycleCompleted,
			iso: isoStatusBound(isoStatusBool(false), false, false), wantBinding: true, wantChanged: isoStatusBool(false),
			wantProse: ", found clean, not removed"},
		{name: "partial removal, branch survives", state: session.LifecycleCompleted,
			iso: isoStatusBound(isoStatusBool(false), true, false), wantBinding: true, wantChanged: isoStatusBool(false),
			wantProse: "; isolated copy partly removed: the folder " + isoStatusPath + " was removed, the branch " + isoStatusBranch + " remains"},
		{name: "partial removal, folder survives", state: session.LifecycleFailed,
			iso: isoStatusBound(isoStatusBool(false), false, true), wantBinding: true, wantChanged: isoStatusBool(false),
			wantProse: "; isolated copy partly removed: the branch " + isoStatusBranch + " was removed, the folder " + isoStatusPath + " remains"},
		{name: "clean copy fully removed", state: session.LifecycleCompleted,
			removed: &session.IsolationCopyRemoved{Outcome: session.LifecycleCompleted, RemovedAt: removedAt}},
	}...)
	// Changed-kept: the recorded true is reported in every state (D1 row 7).
	for _, st := range []session.LifecycleState{
		session.LifecycleCompleted, session.LifecycleQueued, session.LifecycleRunning, session.LifecycleStopped,
	} {
		rows = append(rows, isoStatusRow{name: "changed kept, " + string(st), state: st,
			iso: isoStatusBound(isoStatusBool(true), false, false), wantBinding: true, wantChanged: isoStatusBool(true),
			wantProse: "; isolated copy recorded: folder " + isoStatusPath + ", branch " + isoStatusBranch + ", changes kept, not merged"})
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
			if row.wantProse == "" {
				if strings.Contains(status.ForLLM, "isolated copy") {
					t.Fatalf("status %q carries a copy clause, want none", status.ForLLM)
				}
			} else if !strings.Contains(status.ForLLM, row.wantProse) {
				t.Fatalf("status %q, want it to contain %q", status.ForLLM, row.wantProse)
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
			checkIsoPeekField(t, raw, "isolation_branch", row.wantBinding, `"`+isoStatusBranch+`"`)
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
