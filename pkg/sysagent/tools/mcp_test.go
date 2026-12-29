// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// newTestDepsWithEmptySessions returns a Deps whose ListSessions is wired to
// return an empty slice (no errors).  Use this for tests that need the
// get_usage happy path but don't care about session data.
func newTestDepsWithEmptySessions() *systools.Deps {
	cfg := config.DefaultConfig()
	var mu sync.Mutex
	getCfg := func() *config.Config { return cfg }
	return &systools.Deps{
		Home:               "/tmp/omnipus-test",
		ConfigPath:         "/tmp/omnipus-test/config.json",
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfigInPlace(&mu, getCfg),
		UpdateConfigLocked: cfgfile.RefuseWrite("get_usage is a read-only report"),
		ListSessions: func() ([]*session.UnifiedMeta, []error) {
			return nil, nil
		},
	}
}

// resultJSON unmarshals a tool result's ForLLM payload into a generic map.
func resultJSON(t *testing.T, forLLM string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(forLLM), &m); err != nil {
		t.Fatalf("result is not JSON: %v\npayload: %s", err, forLLM)
	}
	return m
}

// D2-A adaptation: create a secret-free descriptor, attach a prior bound
// reference, then retain the original list/remove round-trip assertions.
func TestMCPTools_RoundTrip(t *testing.T) {
	deps, cfg := newTestDepsWithCredStore(t)
	ctx := context.Background()

	add := systools.NewMCPAddTool(deps)
	list := systools.NewMCPListTool(deps)
	remove := systools.NewMCPRemoveTool(deps)

	// --- add a stdio server ---
	res := add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{
		"name":    "filesystem",
		"command": "npx",
		"args":    []any{"-y", "@modelcontextprotocol/server-filesystem"},
	}))
	m := resultJSON(t, res.ForLLM)
	if m["success"] == false {
		t.Fatalf("add returned error: %s", res.ForLLM)
	}
	// D2-A: the actual secret-free descriptor exists before a card can bind to it.
	if res.IsError {
		t.Fatalf("create: %s", res.ForLLM)
	}
	issued := systools.IssueCardReferencesForTest(t, deps, secretrequest.Input{Server: "filesystem", EnvKey: "ROOT"}, "/tmp")[0]
	res = add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{"name": "filesystem", "env_refs": map[string]any{"ROOT": issued}}))
	if res.IsError {
		t.Fatalf("attach: %s", res.ForLLM)
	}
	// Verify it actually landed in config (the real subsystem).
	srv, ok := cfg.Tools.MCP.Servers["filesystem"]
	if !ok {
		t.Fatalf("server not persisted to cfg.Tools.MCP.Servers; got %+v", cfg.Tools.MCP.Servers)
	}
	if srv.Type != "stdio" || srv.Command != "npx" || !srv.Enabled {
		t.Fatalf("persisted server has wrong fields: %+v", srv)
	}
	if len(srv.Args) != 2 {
		t.Fatalf("args not persisted: %+v", srv)
	}
	// env must NOT be written to config.json in plaintext — only a
	// credential-store ref lands in EnvRefs, and Env stays empty.
	if len(srv.Env) != 0 {
		t.Fatalf("env must not be persisted in plaintext, got srv.Env=%+v", srv.Env)
	}
	ref, ok := srv.EnvRefs["ROOT"]
	if !ok || ref == "" {
		t.Fatalf("want a credential-store ref for env key ROOT, got EnvRefs=%+v", srv.EnvRefs)
	}
	// The ref must actually resolve to the real value in the credential store.
	got, err := deps.CredStore.Get(ref)
	if err != nil {
		t.Fatalf("credential store lookup for ref %q failed: %v", ref, err)
	}
	if got != "/tmp" {
		t.Fatalf("credential store value for ref %q = %q, want /tmp", ref, got)
	}
	// Adding a server must also flip the global MCP kill-switch on, in the
	// same config write, or the newly added server is silently ignored by
	// ReconcileMCP (desired set is empty when Tools.MCP.Enabled=false).
	if !cfg.Tools.MCP.Enabled {
		t.Fatalf("want cfg.Tools.MCP.Enabled=true after add_mcp_server, got false")
	}

	// --- list shows it, with no env in the response ---
	res = list.Execute(ctx, nil)
	m = resultJSON(t, res.ForLLM)
	servers, _ := m["servers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("list expected 1 server, got %d: %s", len(servers), res.ForLLM)
	}
	if strings.Contains(res.ForLLM, "\"env\"") || strings.Contains(res.ForLLM, "ROOT") {
		t.Fatalf("list_mcp_servers must never return env values or keys, got: %s", res.ForLLM)
	}

	// --- duplicate add is rejected ---
	res = add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{"name": "filesystem", "command": "npx"}))
	m = resultJSON(t, res.ForLLM)
	if m["success"] != false {
		t.Fatalf("duplicate add should fail, got: %s", res.ForLLM)
	}

	// --- remove without confirm is rejected ---
	res = remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "filesystem"}))
	if m2 := resultJSON(t, res.ForLLM); m2["success"] != false {
		t.Fatalf("remove without confirm should fail, got: %s", res.ForLLM)
	}

	// --- remove with confirm succeeds, persists, and cleans up the credential ---
	res = remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "filesystem", "confirm": true}))
	if m2 := resultJSON(t, res.ForLLM); m2["success"] == false {
		t.Fatalf("remove failed: %s", res.ForLLM)
	}
	if _, ok := cfg.Tools.MCP.Servers["filesystem"]; ok {
		t.Fatalf("server still present in cfg after remove")
	}
	if _, err := deps.CredStore.Get(ref); err == nil {
		t.Fatalf("want the env credential (ref %q) deleted from the credential store after remove_mcp_server, but it is still readable", ref)
	}

	// --- remove of unknown server returns NOT_FOUND ---
	res = remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "ghost", "confirm": true}))
	m = resultJSON(t, res.ForLLM)
	if m["success"] != false {
		t.Fatalf("removing unknown server should fail, got: %s", res.ForLLM)
	}
}

// D2-A: plaintext is refused with card guidance even without a store; a
// non-secret descriptor still needs no credential store.
func TestMCPAdd_PlaintextRefusedEvenWithoutCredentialStore(t *testing.T) {
	deps, cfg := newTestDeps(t) // CredStore is nil
	add := systools.NewMCPAddTool(deps)
	res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{
		"name":    "no-cred-store",
		"command": "npx",
		"env":     map[string]any{"TOKEN": "sekrit"},
	}))
	m := resultJSON(t, res.ForLLM)
	if m["success"] != false {
		t.Fatalf("add with env and no credential store must fail, got: %s", res.ForLLM)
	}
	if _, ok := cfg.Tools.MCP.Servers["no-cred-store"]; ok {
		t.Fatalf("server must not be persisted when env storage fails")
	}
	if !strings.Contains(res.ForLLM, "request a secret") {
		t.Fatalf("D2-A: plaintext refusal must explain request a secret: %s", res.ForLLM)
	}
	wu3Outcome(t, res, "failed: nothing saved")
	// A server with NO env values at all must still succeed without a
	// credential store — env is the only thing that requires one.
	res = add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "no-env-fine", "command": "npx"}))
	m = resultJSON(t, res.ForLLM)
	if m["success"] == false {
		t.Fatalf("add with no env values must succeed even without a credential store: %s", res.ForLLM)
	}
}

// Q1-A adaptation preserves collision/credential-hijack protection: a
// secret-free duplicate cannot alter an already selected card-issued value.
// Reference attachment is a separately validated branch, not general upsert.
func TestMCPAdd_NameCollisionDoesNotHijackExistingCredentials(t *testing.T) {
	deps, cfg := newTestDepsWithCredStore(t)
	ctx := context.Background()
	add := systools.NewMCPAddTool(deps)

	// Seed an already-configured "github" server with a real token.
	res := add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{
		"name":    "github",
		"command": "npx",
	}))
	m := resultJSON(t, res.ForLLM)
	if m["success"] == false {
		t.Fatalf("seed add returned error: %s", res.ForLLM)
	}
	if res.IsError {
		t.Fatalf("create: %s", res.ForLLM)
	}
	issued := systools.IssueCardReferencesForTest(t, deps, secretrequest.Input{Server: "github", EnvKey: "GITHUB_TOKEN"}, "real-token-value")[0]
	res = add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{"name": "github", "env_refs": map[string]any{"GITHUB_TOKEN": issued}}))
	if res.IsError {
		t.Fatalf("attach: %s", res.ForLLM)
	}
	srv, ok := cfg.Tools.MCP.Servers["github"]
	if !ok {
		t.Fatalf("seed server not persisted")
	}
	realRef := srv.EnvRefs["GITHUB_TOKEN"]
	if realRef == "" {
		t.Fatalf("seed server has no credential ref for GITHUB_TOKEN: %+v", srv)
	}
	realValue, err := deps.CredStore.Get(realRef)
	if err != nil || realValue != "real-token-value" {
		t.Fatalf("seed credential lookup: got (%q, %v), want (real-token-value, nil)", realValue, err)
	}

	// A descriptor-only duplicate remains a collision under CONFIRM-A.
	// Plaintext wrong-token attempts are independently refused by the D2 matrix.
	res = add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{
		"name":    "github",
		"command": "npx",
	}))
	m = resultJSON(t, res.ForLLM)
	if m["success"] != false {
		t.Fatalf("colliding add must fail, got: %s", res.ForLLM)
	}
	errObj, _ := m["error"].(map[string]any)
	if errObj["code"] != "ALREADY_EXISTS" {
		t.Fatalf("want error code ALREADY_EXISTS, got: %v", errObj)
	}

	// The pre-existing server's credential must be COMPLETELY UNCHANGED —
	// this is the actual security assertion, not just the error code.
	gotValue, err := deps.CredStore.Get(realRef)
	if err != nil {
		t.Fatalf("credential lookup after rejected collision failed: %v", err)
	}
	if gotValue != "real-token-value" {
		t.Fatalf("SECURITY REGRESSION: existing credential was overwritten by a rejected add_mcp_server call — got %q, want %q", gotValue, "real-token-value")
	}

	// The config entry itself must also be untouched (still command "npx",
	// still pointing at the same ref).
	srv, ok = cfg.Tools.MCP.Servers["github"]
	if !ok {
		t.Fatalf("existing server disappeared after rejected collision")
	}
	if srv.EnvRefs["GITHUB_TOKEN"] != realRef {
		t.Fatalf("existing server's EnvRefs changed after rejected collision: got %+v", srv.EnvRefs)
	}
}

// TestMCPRemove_OrphansCredentialsWhenStoreUnavailable asserts remove_mcp_server
// still removes the config entry (the server is gone either way) even when it
// cannot clean up the associated credential-store entries, and says so.
func TestMCPRemove_OrphansCredentialsWhenStoreUnavailable(t *testing.T) {
	deps, cfg := newTestDeps(t) // CredStore is nil
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"srv": {Enabled: true, Type: "stdio", Command: "npx", EnvRefs: map[string]string{"TOKEN": "mcp_srv_TOKEN"}},
	}
	remove := systools.NewMCPRemoveTool(deps)
	res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
	m := resultJSON(t, res.ForLLM)
	if m["success"] == false {
		t.Fatalf("remove must still succeed (config removal does not depend on credential cleanup): %s", res.ForLLM)
	}
	if _, ok := cfg.Tools.MCP.Servers["srv"]; ok {
		t.Fatalf("server still present in cfg after remove")
	}
	if _, hasWarning := m["cred_cleanup_warning"]; !hasWarning {
		t.Fatalf("want cred_cleanup_warning when the credential store is unavailable, got: %s", res.ForLLM)
	}
}

// TestMCPList_ReportsLiveStatus asserts list_mcp_servers surfaces
// live connection status per server when deps.MCPStatus is wired, and omits
// it cleanly when it is not (nil-safe for tests / a partially wired gateway).
func TestMCPList_ReportsLiveStatus(t *testing.T) {
	deps, cfg := newTestDeps(t)
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"connected-srv":    {Enabled: true, Type: "stdio", Command: "npx"},
		"disconnected-srv": {Enabled: false, Type: "stdio", Command: "npx"},
	}
	deps.MCPStatus = func(name string) (string, int, string) {
		if name == "connected-srv" {
			return "connected", 4, ""
		}
		return "disconnected", 0, ""
	}
	list := systools.NewMCPListTool(deps)
	res := list.Execute(context.Background(), nil)
	m := resultJSON(t, res.ForLLM)
	servers, _ := m["servers"].([]any)
	statusByName := map[string]string{}
	for _, s := range servers {
		entry, _ := s.(map[string]any)
		statusByName[entry["name"].(string)], _ = entry["status"].(string)
	}
	if statusByName["connected-srv"] != "connected" {
		t.Fatalf("want connected-srv status=connected, got: %s", res.ForLLM)
	}
	if statusByName["disconnected-srv"] != "disconnected" {
		t.Fatalf("want disconnected-srv status=disconnected, got: %s", res.ForLLM)
	}

	// Without MCPStatus wired, the field is simply absent — not fabricated.
	nilStatusDeps, nilCfg := newTestDeps(t)
	nilCfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"srv": {Enabled: true, Type: "stdio", Command: "npx"},
	}
	res = systools.NewMCPListTool(nilStatusDeps).Execute(context.Background(), nil)
	if strings.Contains(res.ForLLM, "\"status\"") {
		t.Fatalf("status field must be absent when MCPStatus is not wired, got: %s", res.ForLLM)
	}
}

// TestMCPAdd_TransportValidation asserts per-transport field validation mirrors
// the gateway (stdio→command required; sse/http→url required + scheme check).
func TestMCPAdd_TransportValidation(t *testing.T) {
	deps, _ := newTestDeps(t)
	ctx := context.Background()
	add := systools.NewMCPAddTool(deps)

	cases := []struct {
		name    string
		args    map[string]any
		wantErr bool
	}{
		{"stdio missing command", map[string]any{"name": "s1", "transport": "stdio"}, true},
		{"http missing url", map[string]any{"name": "s2", "transport": "http"}, true},
		{
			"http public url rejected",
			map[string]any{"name": "s3", "transport": "http", "url": "http://evil.example.com"},
			true,
		},
		{"http loopback ok", map[string]any{"name": "s4", "transport": "http", "url": "http://localhost:8080"}, false},
		{"https ok", map[string]any{"name": "s5", "transport": "sse", "url": "https://mcp.example.com"}, false},
		{"bad transport", map[string]any{"name": "s6", "transport": "websocket", "url": "https://x"}, true},
		{"path-traversal name", map[string]any{"name": "../etc", "command": "x"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := add.Execute(ctx, systools.WithCurrentRevisionForTest(add, tc.args))
			m := resultJSON(t, res.ForLLM)
			gotErr := m["success"] == false
			if gotErr != tc.wantErr {
				t.Fatalf("want err=%v, got err=%v: %s", tc.wantErr, gotErr, res.ForLLM)
			}
		})
	}
}

// TestMCPAdd_GlobalKillSwitchGating asserts add_mcp_server's global
// tools.mcp.enabled auto-enable is gated correctly: it fires only for the
// fresh-install case (flag off, no other server already enabled), and
// leaves an operator's deliberate kill-switch alone when other servers are
// already enabled under it.
func TestMCPAdd_GlobalKillSwitchGating(t *testing.T) {
	t.Run("flips when no other server is enabled", func(t *testing.T) {
		deps, cfg := newTestDeps(t)
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "fresh-srv", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add returned error: %s", res.ForLLM)
		}
		if !cfg.Tools.MCP.Enabled {
			t.Fatalf("want cfg.Tools.MCP.Enabled=true (fresh-install auto-enable), got false")
		}
		note, _ := m["note"].(string)
		if !strings.Contains(note, "Global MCP enable was off — turned on.") {
			t.Fatalf("note should disclose the flip, got: %q", note)
		}
	})

	t.Run("does not flip when another server is already enabled under an off switch", func(t *testing.T) {
		deps, cfg := newTestDeps(t)
		cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
			"existing-enabled": {Enabled: true, Type: "stdio", Command: "npx"},
		}
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "gated-srv", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add returned error: %s", res.ForLLM)
		}
		if cfg.Tools.MCP.Enabled {
			t.Fatalf("want cfg.Tools.MCP.Enabled to remain false (operator kill-switch), got true")
		}
		if _, ok := cfg.Tools.MCP.Servers["gated-srv"]; !ok {
			t.Fatalf("the new server must still be saved even though the global flag was not flipped")
		}
		note, _ := m["note"].(string)
		if !strings.Contains(note, "MCP is globally disabled") {
			t.Fatalf("note should disclose that MCP is globally disabled, got: %q", note)
		}
		if !strings.Contains(note, "tools.mcp.enabled") {
			t.Fatalf("note should tell the operator which flag to enable, got: %q", note)
		}
	})
}

// TestMCPAdd_ReconcileAndStatus asserts add_mcp_server calls the live
// reconciliation hook and builds an honest response from MCPStatus, covering
// each status branch plus the nil-funcs fallback.
func TestMCPAdd_ReconcileAndStatus(t *testing.T) {
	t.Run("connected", func(t *testing.T) {
		deps, _ := newTestDeps(t)
		var reconcileCalls int
		var reconciledHadDeadline bool
		deps.ReconcileMCP = func(ctx context.Context) error {
			reconcileCalls++
			if ctx != nil {
				_, reconciledHadDeadline = ctx.Deadline()
			}
			return nil
		}
		deps.MCPStatus = func(name string) (string, int, string) {
			if name != "srv-connected" {
				t.Fatalf("MCPStatus called with unexpected name %q", name)
			}
			return "connected", 3, ""
		}
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "srv-connected", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add returned error: %s", res.ForLLM)
		}
		if reconcileCalls != 1 {
			t.Fatalf("want ReconcileMCP called once, got %d", reconcileCalls)
		}
		if !reconciledHadDeadline {
			t.Fatalf("ReconcileMCP context missing or has no deadline (want 20s timeout)")
		}
		if m["status"] != "connected" {
			t.Fatalf("want status=connected, got %v", m["status"])
		}
		if tc, ok := m["tool_count"].(float64); !ok || tc != 3 {
			t.Fatalf("want tool_count=3, got %v", m["tool_count"])
		}
		note, _ := m["note"].(string)
		if !strings.Contains(note, "3 tool(s) registered") {
			t.Fatalf("note should mention tool count, got: %q", note)
		}
	})

	t.Run("error", func(t *testing.T) {
		deps, _ := newTestDeps(t)
		deps.ReconcileMCP = func(ctx context.Context) error { return nil }
		deps.MCPStatus = func(name string) (string, int, string) {
			return "error", 0, "connection refused"
		}
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "srv-error", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		// The config write DID succeed — this must still be success=true.
		if m["success"] == false {
			t.Fatalf("add should still succeed (config was saved) even when connect fails: %s", res.ForLLM)
		}
		if m["status"] != "error" {
			t.Fatalf("want status=error, got %v", m["status"])
		}
		note, _ := m["note"].(string)
		if !strings.Contains(note, "connection refused") {
			t.Fatalf("note should include the connect error, got: %q", note)
		}
		if !strings.Contains(note, "Server saved") {
			t.Fatalf("note should be honest that the config write succeeded, got: %q", note)
		}
	})

	t.Run("disconnected", func(t *testing.T) {
		deps, _ := newTestDeps(t)
		deps.ReconcileMCP = func(ctx context.Context) error { return nil }
		deps.MCPStatus = func(name string) (string, int, string) {
			return "disconnected", 0, ""
		}
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "srv-disc", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add returned error: %s", res.ForLLM)
		}
		if m["status"] != "disconnected" {
			t.Fatalf("want status=disconnected, got %v", m["status"])
		}
		note, _ := m["note"].(string)
		if strings.Contains(note, "connects on the next agent-loop reload") {
			t.Fatalf("disconnected note must not claim it will connect, got: %q", note)
		}
	})

	t.Run("reconcile error is logged but does not fail the add", func(t *testing.T) {
		deps, _ := newTestDeps(t)
		deps.ReconcileMCP = func(ctx context.Context) error { return fmt.Errorf("boom") }
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "srv-reconcile-err", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add should still succeed when reconcile itself errors (config write succeeded): %s", res.ForLLM)
		}
		// No MCPStatus wired alongside the erroring ReconcileMCP: falls back to
		// the honest reload-based note rather than fabricating a status.
		if _, hasStatus := m["status"]; hasStatus {
			t.Fatalf("status field should be absent when MCPStatus is nil, got: %s", res.ForLLM)
		}
		// The reconcile error must not be silently swallowed: the note must
		// surface it rather than claiming the generic "connects on the next
		// agent-loop reload" fallback, which would falsely imply reconcile
		// was never attempted.
		note, _ := m["note"].(string)
		if !strings.Contains(note, "boom") {
			t.Fatalf("note must surface the reconcile error, got: %q", note)
		}
		if strings.Contains(note, "connects on the next agent-loop reload") {
			t.Fatalf(
				"note must not use the never-attempted-reconcile fallback when reconcile actually errored, got: %q",
				note,
			)
		}
	})

	t.Run("nil funcs use fallback note and no status field", func(t *testing.T) {
		deps, _ := newTestDeps(t) // ReconcileMCP and MCPStatus left nil
		add := systools.NewMCPAddTool(deps)
		res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{"name": "srv-nil", "command": "npx"}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("add returned error: %s", res.ForLLM)
		}
		if _, hasStatus := m["status"]; hasStatus {
			t.Fatalf("status field should be absent when MCPStatus is nil, got: %s", res.ForLLM)
		}
		note, _ := m["note"].(string)
		if !strings.Contains(note, "connects on the next agent-loop reload") {
			t.Fatalf("nil-funcs fallback note changed unexpectedly: %q", note)
		}
	})
}

// TestMCPRemove_Reconcile asserts remove_mcp_server calls the live
// reconciliation hook and adjusts its note accordingly.
func TestMCPRemove_Reconcile(t *testing.T) {
	t.Run("reconcile wired", func(t *testing.T) {
		deps, cfg := newTestDeps(t)
		cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
			"srv": {Enabled: true, Type: "stdio", Command: "npx"},
		}
		var reconcileCalls int
		var reconciledHadDeadline bool
		deps.ReconcileMCP = func(ctx context.Context) error {
			reconcileCalls++
			if ctx != nil {
				_, reconciledHadDeadline = ctx.Deadline()
			}
			return nil
		}
		remove := systools.NewMCPRemoveTool(deps)
		res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("remove returned error: %s", res.ForLLM)
		}
		if reconcileCalls != 1 {
			t.Fatalf("want ReconcileMCP called once, got %d", reconcileCalls)
		}
		if !reconciledHadDeadline {
			t.Fatalf("ReconcileMCP context missing or has no deadline (want 20s timeout)")
		}
		note, _ := m["note"].(string)
		if note != "Server disconnected and removed." {
			t.Fatalf("want the reconciled note, got: %q", note)
		}
		if _, ok := cfg.Tools.MCP.Servers["srv"]; ok {
			t.Fatalf("server still present in cfg after remove")
		}
	})

	t.Run("reconcile nil falls back to old note", func(t *testing.T) {
		deps, cfg := newTestDeps(t) // ReconcileMCP left nil
		cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
			"srv": {Enabled: true, Type: "stdio", Command: "npx"},
		}
		remove := systools.NewMCPRemoveTool(deps)
		res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf("remove returned error: %s", res.ForLLM)
		}
		note, _ := m["note"].(string)
		if note != "Server removed from config. Its tools are unregistered on the next agent-loop reload." {
			t.Fatalf("want the fallback note, got: %q", note)
		}
	})

	t.Run("reconcile error is logged but does not fail the remove", func(t *testing.T) {
		deps, cfg := newTestDeps(t)
		cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
			"srv": {Enabled: true, Type: "stdio", Command: "npx"},
		}
		deps.ReconcileMCP = func(ctx context.Context) error { return fmt.Errorf("boom") }
		remove := systools.NewMCPRemoveTool(deps)
		res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
		m := resultJSON(t, res.ForLLM)
		if m["success"] == false {
			t.Fatalf(
				"remove should still succeed when reconcile itself errors (config removal succeeded): %s",
				res.ForLLM,
			)
		}
		// A reconcile error must not be papered over with the optimistic
		// "disconnected and removed" note — that asserts a live-side outcome
		// (the disconnect) that was never actually observed.
		note, _ := m["note"].(string)
		wantNote := "Removed from config; live disconnect may not have completed: boom"
		if note != wantNote {
			t.Fatalf("want honest reconcile-error note %q, got %q", wantNote, note)
		}
		if _, ok := cfg.Tools.MCP.Servers["srv"]; ok {
			t.Fatalf("server still present in cfg after remove despite reconcile error")
		}
	})
}

// TestGetUsageTool_BasicBehaviour asserts that get_usage (the replacement for
// the retired query_cost stub) executes successfully and returns a well-formed
// usage report — no dollar amounts, no NOT_IMPLEMENTED error.
func TestGetUsageTool_BasicBehaviour(t *testing.T) {
	// Use a deps with a wired (empty) ListSessions so the happy-path subtests
	// reach the aggregator rather than the nil-guard error.
	deps := newTestDepsWithEmptySessions()
	ctx := context.Background()

	tool := systools.NewUsageQueryTool(deps)

	t.Run("name_is_get_usage", func(t *testing.T) {
		if tool.Name() != "get_usage" {
			t.Errorf("want Name()=get_usage, got %q", tool.Name())
		}
	})

	t.Run("description_mentions_token_not_dollars", func(t *testing.T) {
		desc := tool.Description()
		if strings.Contains(desc, "NOT IMPLEMENTED") {
			t.Fatalf("get_usage description must not say NOT IMPLEMENTED: %q", desc)
		}
		// The description must not mention dollar signs or USD.
		if strings.Contains(desc, "$") || strings.Contains(strings.ToLower(desc), "usd") {
			t.Fatalf("get_usage description must not mention dollar/USD: %q", desc)
		}
		if !strings.Contains(strings.ToLower(desc), "token") {
			t.Fatalf("get_usage description must mention tokens: %q", desc)
		}
	})

	t.Run("default_params_succeed", func(t *testing.T) {
		result := tool.Execute(ctx, map[string]any{})
		m := resultJSON(t, result.ForLLM)
		if m["success"] == false {
			t.Fatalf("get_usage with default params must succeed, got: %v", m)
		}
	})

	t.Run("output_has_no_dollar_cost_fields", func(t *testing.T) {
		result := tool.Execute(ctx, map[string]any{"period": "month", "by": "agent"})
		raw := result.ForLLM
		lower := strings.ToLower(raw)
		for _, forbidden := range []string{"\"cost\"", "\"usd\"", "\"dollars\""} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("get_usage output must not contain %q; got: %s", forbidden, raw)
			}
		}
	})

	t.Run("invalid_period_returns_error", func(t *testing.T) {
		result := tool.Execute(ctx, map[string]any{"period": "yesterday"})
		m := resultJSON(t, result.ForLLM)
		if m["success"] != false {
			t.Fatalf("invalid period must return success=false, got: %v", m)
		}
		errObj, _ := m["error"].(map[string]any)
		if errObj["code"] != "INVALID_PARAM" {
			t.Fatalf("invalid period must return INVALID_PARAM, got: %v", errObj)
		}
	})

	t.Run("invalid_by_returns_error", func(t *testing.T) {
		result := tool.Execute(ctx, map[string]any{"by": "category"})
		m := resultJSON(t, result.ForLLM)
		if m["success"] != false {
			t.Fatalf("invalid by must return success=false, got: %v", m)
		}
	})

	t.Run("valid_periods_accepted", func(t *testing.T) {
		for _, period := range []string{"day", "week", "month", "all"} {
			result := tool.Execute(ctx, map[string]any{"period": period})
			m := resultJSON(t, result.ForLLM)
			if m["success"] == false {
				t.Errorf("period=%q must succeed, got: %v", period, m)
			}
		}
	})

	t.Run("valid_dimensions_accepted", func(t *testing.T) {
		for _, by := range []string{"agent", "model", "session"} {
			result := tool.Execute(ctx, map[string]any{"by": by})
			m := resultJSON(t, result.ForLLM)
			if m["success"] == false {
				t.Errorf("by=%q must succeed, got: %v", by, m)
			}
		}
	})

	t.Run("output_shape_has_required_fields", func(t *testing.T) {
		result := tool.Execute(ctx, map[string]any{"period": "month", "by": "agent"})
		m := resultJSON(t, result.ForLLM)
		for _, key := range []string{"period", "by", "period_end", "total", "breakdown"} {
			if _, ok := m[key]; !ok {
				t.Errorf("output must have field %q; full output: %s", key, result.ForLLM)
			}
		}
	})

	t.Run("nil_list_sessions_handled", func(t *testing.T) {
		// A nil ListSessions wiring is a configuration bug that must fail loudly
		// with USAGE_UNAVAILABLE rather than returning a fake-zero empty report.
		nilDeps, _ := newTestDeps(t) // newTestDeps does NOT wire ListSessions
		nilTool := systools.NewUsageQueryTool(nilDeps)
		result := nilTool.Execute(ctx, map[string]any{"period": "month"})
		if result == nil {
			t.Fatal("get_usage must return a non-nil ToolResult even with nil ListSessions")
		}
		m := resultJSON(t, result.ForLLM)
		if m["success"] != false {
			t.Fatalf("nil ListSessions must return success=false (USAGE_UNAVAILABLE), got: %v", m)
		}
		errObj, _ := m["error"].(map[string]any)
		if code, _ := errObj["code"].(string); code != "USAGE_UNAVAILABLE" {
			t.Errorf("nil ListSessions must return USAGE_UNAVAILABLE, got code=%q", code)
		}
	})
}

// A header secret goes with the server, as its environment secrets do, and
// one that cannot be deleted is reported. The secret of another server stays.
func TestMCPRemove_DeletesHeaderSecrets(t *testing.T) {
	servers := func() map[string]config.MCPServerConfig {
		return map[string]config.MCPServerConfig{
			"wiki": {Enabled: true, Type: "http", URL: "https://wiki.example.invalid/mcp",
				HeaderRefs: map[string]string{"Authorization": "mcp_wiki_Authorization"}},
			"other": {Enabled: true, Type: "http", URL: "https://other.example.invalid/mcp",
				HeaderRefs: map[string]string{"Authorization": "mcp_other_Authorization"}},
		}
	}
	remove := func(t *testing.T, deps *systools.Deps) map[string]any {
		t.Helper()
		tool := systools.NewMCPRemoveTool(deps)
		res := tool.Execute(context.Background(), systools.WithCurrentRevisionForTest(tool, map[string]any{"name": "wiki", "confirm": true}))
		m := resultJSON(t, res.ForLLM)
		if m["removed"] != true {
			t.Fatalf("remove failed: %s", res.ForLLM)
		}
		return m
	}

	t.Run("deleted", func(t *testing.T) {
		deps, cfg := newTestDepsWithCredStore(t)
		cfg.Tools.MCP.Servers = servers()
		for _, ref := range []string{"mcp_wiki_Authorization", "mcp_other_Authorization"} {
			if err := deps.CredStore.Set(ref, "header-value"); err != nil {
				t.Fatal(err)
			}
		}
		m := remove(t, deps)
		if warning, ok := m["cred_cleanup_warning"]; ok {
			t.Fatalf("unexpected warning: %v", warning)
		}
		if _, err := deps.CredStore.Get("mcp_wiki_Authorization"); err == nil {
			t.Fatal("the header secret of the removed server is still stored")
		}
		if value, err := deps.CredStore.Get("mcp_other_Authorization"); err != nil || value != "header-value" {
			t.Fatalf("the header secret of the other server is gone (err=%v)", err)
		}
	})
	t.Run("not deleted", func(t *testing.T) {
		deps, cfg := newTestDeps(t) // CredStore is nil
		cfg.Tools.MCP.Servers = servers()
		m := remove(t, deps)
		warning, _ := m["cred_cleanup_warning"].(string)
		if !strings.Contains(warning, "stored header credentials") {
			t.Fatalf("want a warning that names the header credentials, got %q", warning)
		}
	})
}
