// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"strings"
	"testing"
)

// TestDefaultConfig_SeedsDestructiveToolPoliciesAsAsk verifies that a fresh
// install's default config seeds sandbox.tool_policies as a FULLY-ENUMERATED
// global ceiling: every static builtin tool defaults to "allow" except
// irreversible delete_*/remove_* actions, which ask for confirmation.
// disable_channel is deliberately NOT in the destructive set (reversible, not
// a delete). This ceiling can only be tightened per-agent, never loosened —
// the runtime filter resolves global x agent as most-restrictive-wins
// (pkg/agent/instance.go:agentToolsCfgToPolicy) — so this map does not, by
// itself, change what any agent (all deny-by-default least-privilege,
// pkg/coreagent/core.go) can actually do; it only raises the ceiling an
// operator could grant up to.
//
// This is a genuine configuration value the operator can see/edit at any
// time (Settings -> Security -> Tool Policies, or by hand-editing
// config.json) — not resolution-time code logic.
func TestDefaultConfig_SeedsDestructiveToolPoliciesAsAsk(t *testing.T) {
	cfg := DefaultConfig()
	for _, retired := range []string{"create_skill", "remove_skill"} {
		if _, present := cfg.Sandbox.ToolPolicies[retired]; present {
			t.Errorf("r15 §10: retired tool %q must not have a ceiling entry", retired)
		}
	}

	destructive := map[string]bool{
		"delete_workspace":  true,
		"delete_task":       true,
		"remove_mcp_server": true,
	}

	// approvalGated is the omnipus-system-agent ask-list (spec §6.5): FR-020
	// moves these management tools to "ask" at the shipped ceiling, and
	// FR-021 ships the five new secret/connection/permission tools "ask".
	// Skills r15 §10 replaces the retired skill deletion verb with edit_skill Ask.
	approvalGated := map[string]bool{
		"delete_agent": true, "edit_skill": true, "configure_provider": true,
		"enable_channel": true, "configure_channel": true,
		"connect_channel": true, "set_channel_outbound": true, "connect_mailbox": true, "set_agent_permissions": true,
		"remove_secret": true, "select_secret_version": true,
		// install_skill ships Ask (founder decision 2026-11-03).
		"install_skill": true,
		// Outbound mail stays Ask; r15 §10 now also makes skill editing globally Ask.
		"send_email": true, "reply": true,
		// #2305 part one §7: creating or changing an agent, changing a
		// workspace and changing settings now ship Ask on a fresh install.
		"create_agent": true, "update_agent": true, "update_workspace": true, "set_config": true,
	}

	// operatorOnly is a SECOND, distinct exception to the allow-by-default
	// ceiling, and it is not about destruction — it is about an agent widening
	// its own boundary.
	//
	// add_mcp_server writes a program definition that the gateway then LAUNCHES,
	// and the launched process is not confined by the sandbox. config.json is in
	// the ADR-062 secret set precisely so an agent cannot write such an entry
	// with write_file; this tool wrote the same setting through the API, which
	// made the file-level protection moot. It is denied at the CEILING (not just
	// per-agent) on purpose: under most-restrictive-wins, a ceiling deny means an
	// operator has to make two deliberate edits — raise the ceiling AND grant the
	// agent — before any agent can install an MCP server. That is the intended
	// cost for a control whose whole job is to not happen by accident.
	//
	// This is seeded DATA an operator can edit on their own install (Settings ->
	// Security -> Tool Policies, or config.json), never a code branch — CLAUDE.md
	// hard constraint 6.
	operatorOnly := map[string]string{
		// omnipus-system-agent FR-020: add_mcp_server ships "ask" (was
		// allow) — installing a connector is approval-gated.
		"add_mcp_server": "ask",
		// request_mount (ADR-063 FR-7.2) belongs to the same class as
		// add_mcp_server — an agent widening its OWN boundary — but is seeded
		// "ask" rather than "deny" because the widening is exactly what the
		// operator is being asked to approve, and the approval modal is where
		// they do it. "allow" would be wrong for the obvious reason (an agent
		// silently granting itself write access to any folder it names); "deny"
		// would be wrong because it makes the tool inert and pushes the request
		// back into prose the operator has to act on manually.
		"request_mount": "ask",
		// browser_upload_file (ADR-075 D2 FR-021) is the third member of this
		// class and the only browser verb in it. Every other browser tool
		// reads the page or drives it; this one hands a HOST FILE to a page on
		// the operator's signed-in session, which is the one browser action
		// that moves their data outward. "allow" would let any agent holding
		// the browser surface attach anything inside its confinement to any
		// site it can reach; "deny" was proposed for the unattended
		// delegation tier and OVERRULED by the operator, and the concern it
		// answered is met by FR-029 instead — the tool is not registered at
		// all until issue #659 lands, so an unattended ask cannot occur.
		//
		// Listing it here rather than under `destructive` is deliberate: it
		// destroys nothing. It is consent-gated on the direction of travel.
		"browser_upload_file": "ask",
		// browser_login (browser parity #2306 FR-043) joins this class as
		// the FR-036 browser family's second shipped "ask": it moves the
		// signed-in state of a site the operator is logged into out to
		// encrypted storage and back into a workspace browser — the same
		// consent-gated direction of travel as upload_file, and the same
		// refusal in an unattended run (FR-043: AutoRuns under Auto-approve,
		// asked and refused when nothing can settle). browser_steps ships
		// "allow": it only replays calls of tools the agent may already run.
		"browser_login": "ask",
		// environment_setup (ADR-090 §6.5) is the fourth member of this class:
		// the generic self-service installer an agent drives with its OWN
		// supplied command, so the approval is exactly where the operator sees
		// and gates that command before it runs. The ceiling seeds "ask" for
		// every agent; the role policies then differentiate — Mia/GP/Admin ask,
		// Jim/Ava/Planner/Researcher deny — and the tool sits OUTSIDE the
		// ADR-090 §5.4 upfront set, so it reaches the model only through
		// discovery. An "allow" ceiling would defeat §6.5's approval gate for
		// every agent at once; "deny" would make the installer inert and push
		// dependency setup back to the operator by hand.
		"environment_setup": "ask",
	}

	for name, want := range operatorOnly {
		got, ok := cfg.Sandbox.ToolPolicies[name]
		if !ok {
			t.Errorf("expected sandbox.tool_policies to seed an entry for %q, found none", name)
			continue
		}
		if got != want {
			t.Errorf("expected seeded policy %q for operator-only tool %q, got %q", want, name, got)
		}
	}

	for name := range approvalGated {
		if got := cfg.Sandbox.ToolPolicies[name]; got != "ask" {
			t.Errorf("FR-020/FR-021: %q must ship 'ask', got %q", name, got)
		}
	}
	for _, name := range []string{"request_secret", "list_secrets", "get_skill"} {
		if got := cfg.Sandbox.ToolPolicies[name]; got != "allow" {
			t.Errorf("FR-021: %q must ship 'allow', got %q", name, got)
		}
	}

	for name := range destructive {
		got, ok := cfg.Sandbox.ToolPolicies[name]
		if !ok {
			t.Errorf("expected sandbox.tool_policies to seed an entry for %q, found none", name)
			continue
		}
		if got != "ask" {
			t.Errorf("expected seeded policy 'ask' for destructive tool %q, got %q", name, got)
		}
	}

	// The global map must be a full, wildcard-free enumeration (CLAUDE.md hard
	// constraint 6): it must enumerate EXACTLY the names in pkg/coreagent's
	// allStaticToolNames, one for one.
	//
	// That identity is NOT asserted here, and deliberately no longer has a
	// hardcoded count standing in for it. Package config cannot import
	// pkg/coreagent (pkg/coreagent already imports pkg/config — that direction
	// is a cycle), so the only thing this package could ever express was a
	// magic number, which is a strictly weaker control: it says "expected 85,
	// got 86" while the real question is WHICH tool is missing from WHICH
	// surface, and it has to be hand-grown (with a paragraph of changelog
	// prose) every time a tool lands.
	//
	// The real, mechanical, by-name guard runs from the other side, where the
	// import direction is legal: pkg/coreagent's
	// TestCatalog_MatchesGlobalCeilingEntryForEntry checks BOTH directions
	// (every catalog name has a ceiling entry; every ceiling entry is in the
	// catalog) plus length equality, and names the offending tool when it
	// fails. pkg/gateway's TestBuildKnownBuiltinToolNames_MatchesCoreagentStatic
	// ToolCatalog closes the third side (the live tool registry). Do not
	// reintroduce a count literal here — add the tool to both surfaces and let
	// those two tests speak.
	//
	// What IS still asserted locally is that the map is non-empty and that
	// every entry carries a legal, explicit policy value — the sweep below —
	// so a corrupted or wildcard-bearing ceiling still fails in this package.
	if len(cfg.Sandbox.ToolPolicies) == 0 {
		t.Fatal("sandbox.tool_policies must be a fully-enumerated global ceiling, got no entries")
	}
	for name, policy := range cfg.Sandbox.ToolPolicies {
		switch policy {
		case "allow", "ask", "deny":
		default:
			t.Errorf("tool %q has illegal seeded policy %q — must be allow, ask or deny", name, policy)
		}
		if strings.ContainsAny(name, "*?") {
			t.Errorf(
				"tool %q is a wildcard entry — the static builtin ceiling must be literal and "+
					"wildcard-free (CLAUDE.md hard constraint 6); wildcards are the MCP exception only",
				name,
			)
		}
	}

	// Every non-destructive entry must be "allow" — this is an allow-by-default
	// ceiling, not a narrow ask-list. disable_channel is explicitly checked as
	// the canonical "reversible, not destructive" example. inspect_session is
	// no longer excluded (fix-wave finding #2), and neither are the three
	// ADR-052 plan-execution tools (2026-07-28): all four are now seeded
	// "allow" at the ceiling, same as any other non-destructive tool, with the
	// real gating done per-agent.
	// bash is a fourth, ADR-092-specific exception, distinct from destructive/
	// operatorOnly: it is neither irreversible (destructive) nor about an
	// agent widening its own boundary (operatorOnly) — it ships "ask"
	// (founder decision, 2026-09-23) because ADR-092's D1 three-mode
	// selector, D7 filesystem pre-flight, and D8 network deny-by-default all
	// only engage when the "bash" ceiling resolves to "ask"; a shipped
	// "allow" would give a fresh install none of that machinery. Paired with
	// sandbox.AutoApprove (seeded true, see TestDefaultConfig_SeedsAutoApprove
	// below), the fresh-install BEHAVIOUR is still permissive for anything
	// the kernel sandbox can positively clear — this is a routing value, not
	// a return to "always ask".
	for name, policy := range cfg.Sandbox.ToolPolicies {
		if destructive[name] || approvalGated[name] {
			continue
		}
		if _, isOperatorOnly := operatorOnly[name]; isOperatorOnly {
			continue
		}
		if name == "bash" {
			continue
		}
		// SPEC.md Global ceiling changes (2026-10-22): download_email_attachment joins the Allow sweep.
		if policy != "allow" {
			t.Errorf("expected non-destructive tool %q to be seeded 'allow', got %q", name, policy)
		}
	}
	// SPEC.md Global ceiling changes (2026-10-22): the received-attachment download ceiling is Allow.
	if got := cfg.Sandbox.ToolPolicies["download_email_attachment"]; got != "allow" {
		t.Errorf("download_email_attachment must be seeded allow under the 2026-10-22 founder ruling, got %q", got)
	}
	if got := cfg.Sandbox.ToolPolicies["disable_channel"]; got != "allow" {
		t.Errorf("disable_channel is reversible, not a delete — expected 'allow', got %q", got)
	}
	if got := cfg.Sandbox.ToolPolicies["bash"]; got != "ask" {
		t.Errorf("bash must be seeded 'ask' (ADR-092 D1, founder decision 2026-09-23), got %q", got)
	}
}

// TestDefaultConfig_SeedsNamedAllowCeilings pins the ceiling tools whose
// "allow" seed carries a named reason: tightening any of them has to delete
// the assertion and its reason first. Split out of
// TestDefaultConfig_SeedsDestructiveToolPoliciesAsAsk, which also sweeps the
// same map for the allow-by-default rule.
func TestDefaultConfig_SeedsNamedAllowCeilings(t *testing.T) {
	cfg := DefaultConfig()

	// ADR-052 (autonomous agent plan execution, FR-005/FR-027) — the three
	// plan-execution tools seed an explicit "allow" CEILING (never absent,
	// never deny).
	//
	// This asserted "ask" until 2026-07-28. That value matched the spec's
	// literal seed matrix but produced the wrong RESOLVED posture: under the
	// strictest-wins global x agent merge, an "ask" ceiling overruled Jim's own
	// seeded "allow" and resolved "ask" for him too, making FR-005/R2-06's
	// "Jim is the ONLY seeded agent granted unprompted plan-execution" dead on
	// every install — and costing a 300 s approval-timeout stall per call.
	//
	// A ceiling grants nothing by itself; it only bounds what a per-agent
	// policy may be granted up to. The real resolved posture — Jim allow,
	// every other seeded agent ask, Judge deny — is asserted from the side
	// where the import direction is legal and the REAL resolver can be called:
	// pkg/coreagent's TestEffectiveResolution_PlanExecution_DefaultCeiling_
	// JimAllowOthersAsk. This assertion only pins the ceiling literal so that
	// tightening it back to "ask" has to delete a named reason first.
	planningAllowCeiling := map[string]bool{
		"create_plan":  true,
		"execute_plan": true,
		"run_task":     true,
	}
	for name := range planningAllowCeiling {
		got, ok := cfg.Sandbox.ToolPolicies[name]
		if !ok {
			t.Errorf("expected sandbox.tool_policies to seed an entry for %q, found none", name)
			continue
		}
		if got != "allow" {
			t.Errorf("expected seeded ceiling policy 'allow' for plan-execution tool %q, got %q "+
				"(an 'ask' ceiling silently overrules Jim's seeded 'allow' under strictest-wins)", name, got)
		}
	}
	// inspect_session (fix-wave finding #2, architect F2 half 1): the ceiling
	// seeds "allow" — the strictest-wins global x agent merge means a ceiling
	// "deny" would OVERRULE the Judge's own seeded "allow" and resolve the
	// Judge to deny (the landed defect this inverts). Every seeded non-Judge
	// agent instead carries an explicit per-agent "deny" (asserted by
	// pkg/coreagent's TestToolPolicy_InspectSession_JudgeOnly), so the
	// resolved posture for everyone but the Judge is unchanged.
	if got := cfg.Sandbox.ToolPolicies["inspect_session"]; got != "allow" {
		t.Errorf("expected seeded ceiling policy 'allow' for verifier-only tool \"inspect_session\", got %q", got)
	}

	// ADR-055 (PlanSupervisor) — the supervision/containment pair. BOTH
	// ceilings are "allow": an "ask" or "deny" ceiling on plan_correct would
	// overrule PlanSupervisor's own seeded "allow" under strictest-wins (the
	// inspect_session defect, repeated on the next tool), and an "ask" ceiling
	// on stop_plan would merge Jim's seeded "allow" down to "ask", making a
	// plan owner stopping their own plan depend on a human answering a prompt.
	// Asserted explicitly rather than left to the allow-by-default sweep
	// below, so someone tightening these has to delete a named assertion
	// carrying the reason. (Until 2026-07-28 this note contrasted the pair
	// with execute_plan's "ask" ceiling; that ceiling was the same defect and
	// is now "allow" too — the reasoning here is unchanged, only the contrast
	// is gone.)
	if got := cfg.Sandbox.ToolPolicies["plan_correct"]; got != "allow" {
		t.Errorf("expected seeded ceiling policy 'allow' for \"plan_correct\", got %q", got)
	}
	if got := cfg.Sandbox.ToolPolicies["stop_plan"]; got != "allow" {
		t.Errorf("expected seeded ceiling policy 'allow' for \"stop_plan\", got %q", got)
	}

	// ADR-056 (list_jobs) — the read-only background-job roster. "allow" for
	// the same third reason stop_plan's ceiling is: stop_plan takes a plan id,
	// list_jobs is where an agent gets one, and an "ask" ceiling would drag
	// every per-agent "allow" (Jim's included) down to "ask" under
	// strictest-wins — re-introducing exactly the human-in-the-loop dependency
	// stop_plan's ceiling exists to remove. Asserted by name for the same
	// reason as the pair above: tightening it must require deleting a named
	// assertion that carries the reason.
	if got := cfg.Sandbox.ToolPolicies["list_jobs"]; got != "allow" {
		t.Errorf("expected seeded ceiling policy 'allow' for \"list_jobs\", got %q", got)
	}
}

// TestDefaultConfig_SeedsAutoApprove pins the shipped fresh-install defaults
// for ADR-092's Auto shell-permission mode (founder decision, 2026-09-23):
// paired with the "bash": "ask" ceiling above, sandbox.AutoApprove ships
// true so a fresh install resolves to Auto, not literal Ask — commands the
// kernel sandbox can positively clear run without a prompt; anything that
// would leave the sandbox, reach the network, or touch a secret still asks.
// A future change to either value must be a deliberate edit to this test,
// not an accidental drift.
func TestDefaultConfig_SeedsAutoApprove(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.Sandbox.AutoApprove {
		t.Error("sandbox.auto_approve must be seeded true on a fresh install (ADR-092 D1)")
	}
	if got := cfg.Sandbox.ToolPolicies["bash"]; got != "ask" {
		t.Errorf(`bash must be seeded "ask" for auto_approve to have any effect (ADR-092 D1 — Auto only applies to a tool resolved to "ask"), got %q`, got)
	}
}

// =====================================================================
// Wave E1 — GOAL-FR-024/025/026 default values, judge budget default
// constants (JUDGE-FR-049/050/051/081), and the goal_claim/browser_handover
// ceiling entries this wave adds (JUDGE-D12, BROWSER-FR-051, C-70).
// =====================================================================

// TestDefaultConfig_SeedsGoalClaimAndBrowserHandoverCeiling pins the second
// of the two sites this wave owns for each new tool name (the first,
// catalogue membership, is pkg/coreagent's TestCatalog_ContainsGoalClaimAndBrowserHandover).
func TestDefaultConfig_SeedsGoalClaimAndBrowserHandoverCeiling(t *testing.T) {
	cfg := DefaultConfig()

	if got := cfg.Sandbox.ToolPolicies["goal_claim"]; got != string(ToolPolicyAllow) {
		t.Errorf("goal_claim ceiling must be %q (mirrors set_goal's own ceiling), got %q", ToolPolicyAllow, got)
	}
	if got := cfg.Sandbox.ToolPolicies["browser_handover"]; got != string(ToolPolicyAllow) {
		t.Errorf("browser_handover ceiling must be %q (a decision, not an inheritance — the browser "+
			"family is not uniform), got %q", ToolPolicyAllow, got)
	}
}

// TestGoalDefaultBudget_IsTwentyAndSharedAcrossOwnerKinds pins GOAL-FR-024's
// default value: ONE budget for BOTH owner kinds (a task goal and a chat
// goal), defaulting to 20. DefaultGoalMaxRounds already is that one shared
// default (pkg/config/planning.go) and DefaultConfig() already wires it into
// PlanningConfig.GoalMaxRounds — this test is the regression oracle that
// pins the literal value this wave's row promises, ahead of wave E6's
// redirect of the task-owner-kind ceiling onto the same default
// (GOAL-FR-026, pkg/agent/task_executor.go, out of this wave's write-set).
func TestGoalDefaultBudget_IsTwentyAndSharedAcrossOwnerKinds(t *testing.T) {
	if DefaultGoalMaxRounds != 20 {
		t.Fatalf("DefaultGoalMaxRounds must be 20 (GOAL-FR-024), got %d", DefaultGoalMaxRounds)
	}
	cfg := DefaultConfig()
	if cfg.Planning.GoalMaxRounds != DefaultGoalMaxRounds {
		t.Fatalf("DefaultConfig().Planning.GoalMaxRounds must equal DefaultGoalMaxRounds (%d), got %d",
			DefaultGoalMaxRounds, cfg.Planning.GoalMaxRounds)
	}
	// GOAL-FR-025's per-goal override is RETIRED (D-E/D-K): the resolver
	// takes no override argument, so the only budget any goal — task or
	// chat — can ever resolve is this one shared default (or the operator's
	// single global Settings -> Performance edit to PlanningConfig.GoalMaxRounds
	// itself). EffectiveGoalMaxRounds's signature is asserted structurally:
	// this line does not compile if an override parameter is ever added back.
	if got := cfg.Planning.EffectiveGoalMaxRounds(); got != DefaultGoalMaxRounds {
		t.Fatalf("EffectiveGoalMaxRounds() must resolve the shared default %d with no override, got %d",
			DefaultGoalMaxRounds, got)
	}
}

// TestJudgeBudgetDefaults_MatchSpec pins the JUDGE-FR-049/FR-050/FR-051/
// FR-081 literal default values this wave lands in pkg/config/defaults.go,
// ahead of wave E2's Config struct fields and Effective*() accessors
// (pkg/config/config.go, out of this wave's write-set — C-29/C-70's
// shared-file-chain split). These constants are the wave's actual
// deliverable for "judge timeout/cap/token-ceiling defaults"; until E2
// wires a struct field to them they are not yet reachable from a live
// Config value, which is why this test pins the constants directly rather
// than a Config field that does not exist yet.
func TestJudgeBudgetDefaults_MatchSpec(t *testing.T) {
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"DefaultJudgeTimeoutSeconds", DefaultJudgeTimeoutSeconds, 420},
		{"JudgeTimeoutHardCeilingSeconds", JudgeTimeoutHardCeilingSeconds, 900},
		{"DefaultJudgeToolCallCap", DefaultJudgeToolCallCap, 25},
		{"JudgeToolCallCapCeiling", JudgeToolCallCapCeiling, 60},
		{"DefaultJudgeByteCapBytes", DefaultJudgeByteCapBytes, 2 * 1024 * 1024},
		{"JudgeByteCapCeilingBytes", JudgeByteCapCeilingBytes, 8 * 1024 * 1024},
		{"DefaultJudgeTokenCeiling", DefaultJudgeTokenCeiling, 120_000},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
	// Every default must sit at or below its own ceiling — a spec-internal
	// consistency check, not merely a restatement of the two literals.
	if DefaultJudgeTimeoutSeconds > JudgeTimeoutHardCeilingSeconds {
		t.Errorf("DefaultJudgeTimeoutSeconds (%d) exceeds JudgeTimeoutHardCeilingSeconds (%d)",
			DefaultJudgeTimeoutSeconds, JudgeTimeoutHardCeilingSeconds)
	}
	if DefaultJudgeToolCallCap > JudgeToolCallCapCeiling {
		t.Errorf("DefaultJudgeToolCallCap (%d) exceeds JudgeToolCallCapCeiling (%d)",
			DefaultJudgeToolCallCap, JudgeToolCallCapCeiling)
	}
	if DefaultJudgeByteCapBytes > JudgeByteCapCeilingBytes {
		t.Errorf("DefaultJudgeByteCapBytes (%d) exceeds JudgeByteCapCeilingBytes (%d)",
			DefaultJudgeByteCapBytes, JudgeByteCapCeilingBytes)
	}
}
