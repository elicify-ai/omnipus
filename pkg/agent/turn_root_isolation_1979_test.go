// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 turn root. Oracles: spec "delegation-isolated-workspace-spec.md"
// FR-035 and test order row 22 (every turn without a requested or inherited
// isolation binding keeps today's folder, workspace id, refusal and override
// precedence), FR-010 and test order row 30 (the copy override's ranking),
// and dataset D4 row 5 (no copy root leaks into a later turn).
//
// Every turn type reaches the same resolver
// (resolveTurnWorkDirAndWorkspaceOrRefuse): native top-level and delegated
// turns through loop_run_turn.go::resolveWorkspaceAndModel, external-CLI
// first runs and continuations through
// external_dispatch.go::runExternalCLISubTurn (the continuation passes the
// preserved workspace id), machine criteria through judge.go, verifier turns
// with the System-Agent overrides, Omnipus's own turns, and plan-resumed
// members with the resume-tree override. The rows below drive the resolver
// with each of those call shapes.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// turnRootFixture writes workspace records under a fresh OMNIPUS_HOME:
// ws-a (jim, mia), ws-b (mia) and bad (an unsafe content id naming bob).
func turnRootFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	wsDir := filepath.Join(home, "workspaces")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"ws-a.json": `{"id":"ws-a","core_team":["jim","mia"]}`,
		"ws-b.json": `{"id":"ws-b","core_team":["mia"]}`,
		"bad.json":  `{"id":"../evil","core_team":["bob"]}`,
	} {
		if err := os.WriteFile(filepath.Join(wsDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

type turnRootRow struct {
	name      string
	ctx       func(context.Context) context.Context
	agentID   string
	optWsID   string
	wantDir   func(home string) string
	wantWsID  string
	wantErrIs error
}

func turnRootRowsWithoutIsolation(resumeDir string) []turnRootRow {
	noCtx := func(c context.Context) context.Context { return c }
	work := func(id string) func(string) string {
		return func(home string) string { return workspace.WorkDir(home, id) }
	}
	agentHome := func(id string) func(string) string {
		return func(home string) string { return filepath.Join(home, "agents", id) }
	}
	return []turnRootRow{
		{name: "native or delegated turn, single membership", ctx: noCtx, agentID: "jim", wantDir: work("ws-a"), wantWsID: "ws-a"},
		{name: "native turn, channel-bound workspace preferred", ctx: noCtx, agentID: "mia", optWsID: "ws-b", wantDir: work("ws-b"), wantWsID: "ws-b"},
		{name: "external-CLI first run, no workspace hint", ctx: noCtx, agentID: "mia", wantDir: work("ws-a"), wantWsID: "ws-a"},
		{name: "external-CLI continuation, preserved workspace", ctx: noCtx, agentID: "mia", optWsID: "ws-b", wantDir: work("ws-b"), wantWsID: "ws-b"},
		{name: "verifier turn, agent-home request", ctx: WithSystemAgentAgentHomeOverride, agentID: "judge", wantDir: agentHome("judge"), wantWsID: ""},
		{name: "verifier turn, work-under-review workspace", ctx: func(c context.Context) context.Context {
			return WithSystemAgentWorkspaceOverride(c, "ws-b")
		}, agentID: "judge", wantDir: work("ws-b"), wantWsID: "ws-b"},
		{name: "Omnipus turn roots at its own home", ctx: noCtx, agentID: "omnipus", wantDir: agentHome("omnipus"), wantWsID: ""},
		{name: "plan-resumed member", ctx: func(c context.Context) context.Context {
			return WithResumeWorkDirOverride(c, resumeDir)
		}, agentID: "jim", wantDir: func(string) string { return resumeDir }, wantWsID: ""},
		{name: "agent-home request ignored for an ordinary agent", ctx: WithSystemAgentAgentHomeOverride, agentID: "jim", wantDir: work("ws-a"), wantWsID: "ws-a"},
		{name: "membership refusal", ctx: noCtx, agentID: "zed", wantErrIs: ErrAgentNotWorkspaceMember},
		{name: "work-dir failure", ctx: noCtx, agentID: "bob", wantErrIs: ErrWorkspaceWorkDirUnavailable},
	}
}

func checkTurnRootRow(t *testing.T, home string, row turnRootRow, ctx context.Context) {
	t.Helper()
	agentHome := filepath.Join(home, "agents", row.agentID)
	dir, wsID, err := resolveTurnWorkDirAndWorkspaceOrRefuse(row.ctx(ctx), row.agentID, agentHome, row.optWsID)
	if row.wantErrIs != nil {
		if !errors.Is(err, row.wantErrIs) || dir != "" || wsID != "" {
			t.Fatalf("got (%q, %q, %v), want a refusal wrapping %v", dir, wsID, err, row.wantErrIs)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected refusal: %v", err)
	}
	if want := row.wantDir(home); dir != want || wsID != row.wantWsID {
		t.Fatalf("got (%q, %q), want (%q, %q)", dir, wsID, want, row.wantWsID)
	}
	// The dir-only wrapper used by the native path and machine criteria
	// returns the same folder from the same body.
	dirOnly, err := resolveTurnWorkDirOrRefuse(row.ctx(ctx), row.agentID, agentHome, row.optWsID)
	if err != nil || dirOnly != dir {
		t.Fatalf("resolveTurnWorkDirOrRefuse = (%q, %v), want (%q, nil)", dirOnly, err, dir)
	}
}

// FR-035: every turn type without an isolation binding keeps today's answer.
func TestTurnRoot_NoIsolation_PreservesExistingResolution(t *testing.T) {
	home := turnRootFixture(t)
	resumeDir := filepath.Join(home, "workspaces", "ws-a", "resume", "task-1")
	for _, row := range turnRootRowsWithoutIsolation(resumeDir) {
		t.Run(row.name, func(t *testing.T) {
			checkTurnRootRow(t, home, row, context.Background())
		})
	}
}

// FR-035 / D4 row 5: a copy-rooted turn leaves nothing behind. A later turn
// on a ctx without the override, and a blank override, keep the existing
// answer for every row.
func TestTurnRoot_NoIsolation_NoCopyRootLeaksIntoLaterTurn(t *testing.T) {
	home := turnRootFixture(t)
	copyDir := filepath.Join(home, "copies", "child-1")
	resumeDir := filepath.Join(home, "workspaces", "ws-a", "resume", "task-1")
	dir, _, err := resolveTurnWorkDirAndWorkspaceOrRefuse(
		WithIsolationCopyWorkDirOverride(context.Background(), copyDir), "jim", filepath.Join(home, "agents", "jim"), "")
	if err != nil || dir != copyDir {
		t.Fatalf("copy-rooted turn = (%q, %v), want (%q, nil)", dir, err, copyDir)
	}
	for _, base := range []struct {
		name string
		ctx  context.Context
	}{
		{"later turn", context.Background()},
		{"blank override", WithIsolationCopyWorkDirOverride(context.Background(), "  ")},
	} {
		for _, row := range turnRootRowsWithoutIsolation(resumeDir) {
			t.Run(base.name+"/"+row.name, func(t *testing.T) {
				checkTurnRootRow(t, home, row, base.ctx)
			})
		}
	}
}

// FR-010 ranking (test order row 30): agent-home branches beat the copy, the
// copy beats workspace resolution, and the resume tree beats the copy.
func TestIsolationTurnRootOverrideRanking(t *testing.T) {
	home := turnRootFixture(t)
	copyDir := filepath.Join(home, "copies", "child-1")
	resumeDir := filepath.Join(home, "workspaces", "ws-a", "resume", "task-1")
	withCopy := func(c context.Context) context.Context { return WithIsolationCopyWorkDirOverride(c, copyDir) }
	toCopy := func(string) string { return copyDir }
	agentHome := func(id string) func(string) string {
		return func(home string) string { return filepath.Join(home, "agents", id) }
	}
	rows := []turnRootRow{
		{name: "copy beats workspace resolution", ctx: withCopy, agentID: "jim", wantDir: toCopy},
		{name: "copy beats a channel-bound workspace", ctx: withCopy, agentID: "mia", optWsID: "ws-b", wantDir: toCopy},
		{name: "copy beats the verifier workspace selector", ctx: func(c context.Context) context.Context {
			return withCopy(WithSystemAgentWorkspaceOverride(c, "ws-b"))
		}, agentID: "judge", wantDir: toCopy},
		{name: "System-Agent agent-home request beats the copy", ctx: func(c context.Context) context.Context {
			return withCopy(WithSystemAgentAgentHomeOverride(c))
		}, agentID: "judge", wantDir: agentHome("judge")},
		{name: "Omnipus home rooting beats the copy", ctx: withCopy, agentID: "omnipus", wantDir: agentHome("omnipus")},
		{name: "resume tree beats the copy", ctx: func(c context.Context) context.Context {
			return withCopy(WithResumeWorkDirOverride(c, resumeDir))
		}, agentID: "jim", wantDir: func(string) string { return resumeDir }},
		{name: "agent-home request does not lift an ordinary agent over the copy", ctx: func(c context.Context) context.Context {
			return withCopy(WithSystemAgentAgentHomeOverride(c))
		}, agentID: "jim", wantDir: toCopy},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			checkTurnRootRow(t, home, row, context.Background())
		})
	}
	// The copy root writes nothing into the workspace: no work/ folder is
	// created for a copy-rooted turn.
	if _, err := os.Stat(workspace.WorkDir(home, "ws-b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ws-b work dir stat = %v, want not created by copy-rooted turns", err)
	}
}
