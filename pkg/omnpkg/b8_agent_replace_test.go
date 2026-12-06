package omnpkg

import "testing"

// B8T-03 / B8R-08a-c / DB8-2 / CA145. The specified unexported APIs
// do not exist at this base. These case inventories are loud blockers, not
// behavioral verification. No copied mapper or fake policy resolver stands in
// for them. Reconciliation by this same test author remains OPEN.
func TestB8AgentReplace_FieldMatrix(t *testing.T) {
	cases := []struct {
		field, target, bundle, want string
	}{
		{"id", `"w1"`, `"source"`, `"w1"`},
		{"name", `"Writer"`, `"writer"`, `"Writer"`},
		{"type", `"custom"`, `"custom"`, `"custom"`},
		{"created_at", `"2026-01-01T00:00:00Z"`, `"2026-02-01T00:00:00Z"`, `"2026-01-01T00:00:00Z"`},
		{"subagents.executor.kind", `"native"`, `"external"`, `"native"`},
		{"subagents.executor.cli_path", `"/local/worker"`, `"/bundle/worker"`, `"/local/worker"`},
		{"subagents.executor.cli_args", `"--local"`, `"--bundle"`, `"--local"`},
		{"subagents.executor.env_overrides", `{"LOCAL":"credential-ref"}`, `{"BUNDLE":"other-ref"}`, `{"LOCAL":"credential-ref"}`},
		{"workspace", `"studio"`, `"other"`, `"studio"`},
		{"description", `"local description"`, `"bundle description"`, `"bundle description"`},
		{"model", `{"provider":"p1","model":"m1"}`, `{"provider":"p2","model":"m2"}`, `{"provider":"p2","model":"m2"}`},
		{"fallback_models", `["old"]`, `["new"]`, `["new"]`},
		{"max_tool_iterations", `7`, `9`, `9`},
		{"reasoning_effort", `"low"`, `"high"`, `"high"`},
		{"context_window_override", `4096`, `8192`, `8192`},
		{"memory_enabled", `true`, `true`, `true`},
		{"voice", `"local"`, `"bundle"`, `"bundle"`},
		{"figure", `"local"`, `"bundle"`, `"bundle"`},
		{"role", `"local"`, `"bundle"`, `"bundle"`},
		{"color", `"local"`, `"bundle"`, `"bundle"`},
		{"skills", `["old","shared"]`, `["shared","new"]`, `["old","shared","new"]`},
		{"tools.mcp.servers", `["retained","shared"]`, `["shared","added"]`, `["retained","shared","added"]`},
		{"description_omitted", `"local description"`, `<absent>`, `"local description"`},
		{"description_null", `"local description"`, `null`, `"local description"`},
		{"description_empty", `"local description"`, `""`, `"local description"`},
		{"model_omitted", `{"provider":"p1","model":"m1"}`, `<absent>`, `{"provider":"p1","model":"m1"}`},
		{"model_null", `{"provider":"p1","model":"m1"}`, `null`, `{"provider":"p1","model":"m1"}`},
		{"model_empty", `{"provider":"p1","model":"m1"}`, `{}`, `{"provider":"p1","model":"m1"}`},
		{"fallback_models_empty", `["old"]`, `[]`, `["old"]`},
		{"max_tool_iterations_zero", `7`, `0`, `7`},
		{"reasoning_effort_empty", `"low"`, `""`, `"low"`},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			t.Logf("B8R-08a target=%s bundle=%s expected=%s", tc.target, tc.bundle, tc.want)
			t.Fatal("BLOCKED: replaceAgentRecord not implemented - required by B8T-03 / DB8-2 / CA145")
		})
	}
}

func TestB8AgentReplace_FieldRuleCoverage(t *testing.T) {
	for _, name := range []string{"every_carried_field_has_one_rule", "fake_new_carried_field_is_rejected"} {
		t.Run(name, func(t *testing.T) {
			t.Fatal("BLOCKED: agentFieldRules and agentFieldRule not implemented - required by B8R-08a / DB8-2 / CA145")
		})
	}
}

func TestB8AgentReplace_PolicyMatrix(t *testing.T) {
	// Literal effective-policy oracles from B8R-08a, not mapPolicies or
	// the stored exact policy pair. The real compositor must be passed to
	// replaceAgentRecord after MCP-name rewriting when this is reconciled.
	cases := []struct{ name, target, bundle, want string }{
		{"deny_deny", "deny", "deny", "deny"},
		{"deny_ask", "deny", "ask", "deny"},
		{"deny_allow", "deny", "allow", "deny"},
		{"ask_deny", "ask", "deny", "deny"},
		{"ask_ask", "ask", "ask", "ask"},
		{"ask_allow", "ask", "allow", "ask"},
		{"allow_deny", "allow", "deny", "deny"},
		{"allow_ask", "allow", "ask", "ask"},
		{"allow_allow", "allow", "allow", "allow"},
		{"target_absent_ceiling_ask", "absent (ceiling ask)", "allow", "ask"},
		{"bundle_absent", "deny", "absent", "deny"},
		{"both_absent_ceiling_ask", "absent (ceiling ask)", "absent", "ask"},
		{"unknown_carried_tool", "mcp_* deny", "mcp_new_read ask", "deny"},
		{"always_ask_tool", "allow (always-ask)", "allow", "ask"},
		{"renamed_mcp", "mcp_local_* deny", "mcp_source_read ask -> mcp_local_read ask", "deny"},
		{"wildcard_deny_exact_ask", "mcp_* deny", "mcp_local_read ask", "deny"},
		{"wildcard_ask_exact_allow", "mcp_* ask", "mcp_local_read allow", "ask"},
		{"exact_deny_bundle_wildcard", "mcp_local_read deny", "mcp_* allow", "deny"},
		{"global_ceiling_deny", "allow (ceiling deny)", "allow", "deny"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("B8R-08a effective target=%s bundle=%s expected=%s", tc.target, tc.bundle, tc.want)
			t.Fatal("BLOCKED: replaceAgentRecord real-resolver tightening not implemented - required by B8T-03 / DB8-2 / CA145")
		})
	}
}

func TestB8AgentReplace_Matching(t *testing.T) {
	cases := []struct{ name, want string }{
		{"nameKey_case_and_space_native_custom", "targets [w1], notTarget empty"},
		{"different_name", "targets empty"},
		{"two_same_kind_same_name", "targets [w1 w2], never choose first silently"},
		{"executor_mismatch", "targets empty, notTarget names mismatched agent"},
		{"type_mismatch", "targets empty, notTarget names mismatched agent"},
		{"builtin_same_name", "targets empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("B8R-08b expected=%s", tc.want)
			t.Fatal("BLOCKED: matchAgentTargets not implemented - required by B8T-03 / B8R-08b / CA145")
		})
	}
}

func TestB8AgentMerge_AssignmentDelta(t *testing.T) {
	cases := []struct{ name, wantSkills, wantMCP string }{
		{"nothing_added", "[]", "[]"},
		{"only_missing_names", `["new"]`, `["added"]`},
		{"duplicates_not_rebound", "[]", "[]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("S-03a/b target skills=[old shared], MCP=[retained shared]; expected delta skills=%s MCP=%s", tc.wantSkills, tc.wantMCP)
			t.Fatal("BLOCKED: mergeAgentAdds not implemented - required by B8T-03 / B8R-08c / CA145")
		})
	}
}
