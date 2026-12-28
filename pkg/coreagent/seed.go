// seed.go: SeedConfig — write the fresh-install roster and defaults into a config

package coreagent

import (
	"fmt"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// allStaticToolNames is the complete, hardcoded enumeration of every static
// builtin tool name known to the platform:
//
//   - 35 general builtin tools (pkg/tools/*.go, excluding pkg/tools/browser and
//     the dynamic MCP-adapter tool names, which are per-server and can't be
//     statically enumerated — see the Constraint #6 MCP exception). The count
//     was stated as 31 until plan-supervisor-spec FR-006 surface 1 required
//     this comment corrected in the same edit: recall_conversation (the 4th
//     memory tool) and message_parent (ADR-053 §5.1) were both added to the
//     literal below without the prose being updated. ADR-056's list_jobs then
//     took it from 33 to 34, and ADR-072's Skill tool took it from 34 to 35.
//   - 11 browser-automation tools (pkg/tools/browser/tools.go +
//     pkg/tools/browser/tabs.go).
//   - 35 sysagent management tools (pkg/sysagent/tools/*.go).
//   - 4 ADR-052 (autonomous agent plan execution) planning/verifier tools —
//     create_plan, execute_plan, run_task, inspect_session. Registered here
//     ahead of / independent of their pkg/tools|pkg/sysagent/tools
//     implementation landing (this literal and buildKnownBuiltinToolNames,
//     pkg/gateway/gateway.go, are the two catalogs the tool-policy-coverage
//     invariant is checked against — FR-027), so a seeded-override
//     referencing one of these four names does not panic boot via
//     validateOverrideKeys below.
//   - 2 ADR-055 (PlanSupervisor) supervision/containment tools — plan_correct
//     and stop_plan, registered here for the same reason and under the same
//     rule as the ADR-052 four.
//   - 6 ADR-068 (vault-records knowledge base) tools, split by BLAST RADIUS
//     rather than read/write — 3 read (knowledge_describe, knowledge_find,
//     knowledge_read), knowledge_edit (one named file), knowledge_restructure
//     (cascading rename/move/trash) and knowledge_configure (the schema/view
//     control plane) — registered here for the same reason and under the
//     same rule as the ADR-052 four. See D15.3/FR-070. Supersedes ADR-067's
//     nine (knowledge_search, knowledge_graph, knowledge_create,
//     knowledge_link, knowledge_set_property, knowledge_append_section,
//     knowledge_tasks, knowledge_move, knowledge_rename), now retired from
//     this literal; the split below says why the last two carry their own
//     policy line rather than sharing knowledge_edit's.
//   - ADR-056's list_jobs is counted in the 34 general tools above (it is a
//     ScopeGeneral tool in pkg/tools, not a separate tier); it is called out
//     here only because its seeded posture is a rule of its own — see
//     coreAgentSeed's ROSTER VISIBILITY rule.
//   - 1 ADR-081 (D11, unified-search-and-grep-spec.md FR-008/FR-009) tool —
//     grep, the recursive file-name/content search agent tool. Registered
//     here ahead of / independent of its own implementation package landing,
//     under exactly the same rule and for the same two reasons as the
//     ADR-052 four and the ADR-068 six above (validateOverrideKeys panics on
//     an override key absent from this literal; the tool-policy-coverage
//     universe derives its gap list from this same set, via
//     pkg/gateway/gateway.go's buildKnownBuiltinToolNames). FR-009's founder
//     ruling: global ceiling "allow", EXPLICIT "allow" seeded for every
//     agent tier — Mia/Jim/Ava/Admin, the Worker, the specialist tier, and
//     every system agent — a read-only tool confined to the calling agent's
//     own workspace root and mounts (FR-020), with no posture left to
//     silent inheritance anywhere in the roster.
//
// Do NOT treat the per-category counts above as the authority for the total:
// they are prose and go stale (they twice did). The mechanical assertion
// len(AllStaticToolNames()) == len(config.DefaultConfig().Sandbox.ToolPolicies)
// (TestCatalog_MatchesGlobalCeilingEntryForEntry) is what actually enforces
// this literal and pkg/config/defaults.go's global ceiling stay one-for-one.
//
// This is a hardcoded Go literal, NOT computed by importing pkg/tools or
// pkg/sysagent/tools: pkg/sysagent/tools/agent.go already imports
// pkg/coreagent, so the reverse import would create a cycle. A boot-time hard
// validator (pkg/gateway) independently enumerates the real tool registry and
// aborts boot on any agent × tool coverage gap, so a drift here is caught
// loudly rather than silently falling back to a default.
var allStaticToolNames = []string{
	// General builtin tools.
	"bash",
	"read_file", "write_file", "list_directory", "edit_file", "append_file",
	// library_list / library_read (D3, library-spec): scoped facades over a
	// workspace's own .library/ dual-write directory (D-1) — see
	// pkg/agent.LibraryDirName / pkg/tools/library_tool.go.
	"library_list", "library_read",
	// preview_document (office-preview spec AD-13): Allow for ordinary roles
	// and custom agents, explicit Deny for Omnipus and the hidden system
	// agents. Lands with the ceiling entry in pkg/config/defaults.go.
	"preview_document",
	"create_image",
	// request_mount (ADR-063 FR-7.2): seeded "ask" everywhere — the whole
	// point is that the operator approves each folder.
	"request_mount",
	// list_mounts (ADR-068 §4): the read-only counterpart to request_mount —
	// it enumerates folders the operator has ALREADY approved and mutates
	// nothing, so it is seeded "allow", not "ask". An "ask" here would
	// re-introduce a human prompt for reading back a grant the human just
	// made. This name MUST stay in this literal: validateOverrideKeys panics
	// on an override key absent from it.
	"list_mounts",
	"search_web", "fetch_url",
	"send_message", "answer_request", "send_file",
	"find_skills", "install_skill",
	// Skill (ADR-072 D1): the on-demand skill load/search tool, wired into
	// this literal alongside ToolSearch below — see its "Structural floor"
	// comment on the seed entries for why every agent carries an explicit
	// entry for it.
	"Skill",
	"delegate", "message_parent",
	// AskUserQuestion (askuserquestion-tool-spec v3, ADR-074 D4b): the
	// owner-session structured clarification card. Seeded ALLOW for every
	// human-facing agent (core roster, subagent tier, customs' default
	// allowlist) — asking the user is the safety-increasing direction, and an
	// `ask`-gate on asking (approval to ask a question) is absurd; do not
	// "harden" it later. Judge and PlanSupervisor resolve explicit DENY via
	// their denyAllThenOverride stamps (they can never be session owners; an
	// advertised always-erroring tool violates their minimal seeds).
	"AskUserQuestion",
	// show_to_user (chat-links spec US-6, FR-019): opens the Library in the
	// user's watching web chat. Main allow / Worker deny through the founder's
	// 2026-10-22 default tool table (NewCustomAgentToolsCfg plus
	// workerTierDeniedTools); Omnipus keeps its fixed list (D-F2).
	"show_to_user",
	// set_goal (ADR-088 D2, work-first-goal-flow-spec FR-004): the validated
	// write-path over the goal record (definition/criteria/DoD), seeded
	// ALLOW for every human-facing agent alongside AskUserQuestion — it can
	// only ever touch the CALLING session's own record, and refuses on a
	// delegated sub-turn or a goalless session via its own scope
	// preconditions, not via policy. Judge and PlanSupervisor resolve
	// explicit DENY via their denyAllThenOverride stamps (they never run
	// /goal sessions); Worker resolves explicit DENY via adr090SparseRolePolicies
	// (same "ceiling is allow, so absence GRANTS" trap plan_correct/
	// stop_plan/inspect_session already document).
	"set_goal",
	// goal_claim (ADR-084 D12, JUDGE-FR-087-FR-089): the tool-call claim
	// channel, seeded per Constraint #6/ADR-077 in every per-agent seed map.
	// Its values match set_goal's everywhere EXCEPT the Worker, which is allow
	// here and deny for set_goal: a native task run finishes only through an
	// upheld goal_claim (ADR-084 §11, ADR-043 §8, issue #710) and the Worker
	// takes task runs, while set_goal stays refused on task sessions. Its own
	// preconditions (not policy) refuse a delegated sub-turn that is not a
	// task's own run, and a goalless session. An unnamed override key here
	// PANICS validateOverrideKeys at boot.
	"goal_claim",
	"list_tasks", "create_task", "update_task", "delete_task", "list_agents",
	// r17 §7.9 — the read-back tools beside list_tasks.
	"get_task", "get_plan", "get_goal",
	"remember", "recall_memory", "run_retrospective", "recall_conversation",
	"serve_web",
	"set_todos",
	"read_inbox", "search_email", "read_message", "send_email", "reply",
	// create_email_draft (email-mail-view-spec §2.7 point 4): the
	// Drafts-only compose tool. Catalog inclusion keeps the
	// catalog↔ceiling parity test one-for-one with the shipped
	// defaults.go entry and keeps validateOverrideKeys exhaustive —
	// the D19 fill (pkg/gateway/rest_mailbox.go) and the ADR-090
	// inventory grant reference this name.
	"create_email_draft",
	// Attachment tools (ADR-20261001 F3, w4): list/read/save for RECEIVED
	// attachments. An override key absent from this literal PANICS
	// validateOverrideKeys at boot, so the three names land here in the
	// same commit as their ceiling entries (defaults.go) and their ADR-090
	// inventory grants.
	"list_email_attachments", "read_email_attachment", "download_email_attachment",
	"ToolSearch",
	// ADR-056 — the unified read-only background-job roster (plans owned,
	// subagents delegated, standalone tasks assigned to or created by the
	// caller). Listed in the general block because that is what it is
	// (ScopeGeneral, pkg/tools/list_jobs.go), not in the ADR-052/055 planning
	// groups below.
	"list_jobs",

	// Browser automation tools.
	"browser_navigate", "browser_click", "browser_type", "browser_screenshot",
	"browser_get_text", "browser_wait", "browser_evaluate",
	// Browser tab-management tools (ADR-041 D3).
	"browser_list_tabs", "browser_switch_tab", "browser_close_tab", "browser_open_tab",
	// ADR-075 D2 — the interaction verbs and the accessibility snapshot.
	//
	// THIS BLOCK AND THE POLICY MAPS BELOW ARE ONE COMMIT, NOT AN ORDERING.
	// validateOverrideKeys PANICS on an override key absent from this literal,
	// so the per-agent maps cannot precede it — and this literal must not
	// precede THEM either: denyAllThenOverride stamps an explicit deny for
	// every name here that an agent does not override, which COMPLETES policy
	// coverage with no signal anywhere that the seed itself is one-sided.
	// Landing this line alone ships tools that are registered, listed in the
	// catalog, and refuse every call on every agent, with no signal anywhere.
	// See the capability spec §2.5.
	"browser_select_option", "browser_press_key", "browser_hover",
	"browser_snapshot", "browser_upload_file",
	// ADR-075 D2 Stream C — the dialog recovery verb. Same one-commit rule as
	// the block above, and the same reason: this name landing alone would make
	// denyAllThenOverride stamp an explicit deny on every seeded agent, which
	// COMPLETES coverage and suppresses the single WARN the repair pass would
	// otherwise log. The result would be a registered recovery verb that
	// refuses on every agent, on a green build, with no diagnostic anywhere —
	// and the tool whose entire job is to un-wedge a tab is the worst possible
	// one to ship silently inert.
	"browser_handle_dialog",
	// browser_handover (ADR-085 BROWSER-FR-046/FR-051, C-70): the agent's own
	// stand-down verb — defers its own browser calls and hands the wheel to
	// the operator. Registered here, in Mia/Jim/Ava's role defaults and in
	// pkg/config/defaults.go's ceiling, all in one commit — the same
	// one-commit rule as the block above: an unnamed override key here
	// PANICS validateOverrideKeys at boot, and landing this name alone ships
	// a tool that resolves deny on every agent with no signal anywhere.
	"browser_handover",
	// Website logins, and several browser steps in one call. Same one-commit
	// rule as above: the ceiling, the role defaults and the gateway's
	// known-tool set name them too.
	"browser_login", "browser_steps",

	// Sysagent management tools.
	"create_workspace", "update_workspace", "delete_workspace", "list_workspaces", "get_workspace",
	"configure_provider", "list_providers", "test_provider", "list_models",
	"run_doctor", "get_usage",
	"add_mcp_server", "remove_mcp_server", "list_mcp_servers",
	"edit_skill", "get_skill", "list_skills",
	"enable_channel", "configure_channel", "disable_channel", "list_channels", "test_channel",
	"get_config", "set_config",
	"create_agent", "get_agent", "update_agent", "delete_agent",

	// ADR-052 — autonomous agent plan execution: planning tools + the
	// verifier-role-only inspect_session tool.
	"create_plan", "execute_plan", "run_task", "inspect_session",
	// r17 §7.3 — update_plan beside create_plan.
	"update_plan",

	// ADR-055 (plan-supervisor-spec FR-006) — the supervision/containment
	// pair. plan_correct is PlanSupervisor's ONLY tool (the correction verb
	// set: append / supersede / targeted_retry / abandon); stop_plan is the
	// plan owner's containment tool. Both are listed here BEFORE any seed
	// map names them, because validateOverrideKeys panics on an override key
	// that is not in this literal.
	"plan_correct", "stop_plan",

	// ADR-068 D15.3 (FR-070) — the knowledge-base tool family, SIX names
	// split by BLAST RADIUS rather than by read/write, superseding ADR-067's
	// nine (knowledge_search, knowledge_graph, knowledge_create,
	// knowledge_link, knowledge_set_property, knowledge_append_section,
	// knowledge_tasks, knowledge_move, knowledge_rename — all RETIRED from
	// this literal; their Go implementations survive only because
	// pkg/gateway/rest_knowledge.go's own REST endpoints, independent of the
	// agent tool-calling surface, still call them). Listed here ahead of /
	// independent of the pkg/knowledge / pkg/vaultprops implementation
	// landing, under exactly the same rule as the ADR-052 four and the
	// ADR-055 pair above, and for two distinct reasons:
	//
	//  1. validateOverrideKeys PANICS on a seed override naming a tool that
	//     is not in this literal, so these names must exist here before
	//     coreAgentSeed below can state a posture for any of them.
	//  2. Being in the catalog is what makes the seeding FALSIFIABLE.
	//     config.ValidateToolPolicyCoverage and
	//     config.RepairIncompleteToolPolicyCoverage both derive their gap
	//     list from this universe (via pkg/gateway's
	//     buildKnownBuiltinToolNames, which mirrors this literal), and both
	//     return NOTHING for a name the universe does not contain. A
	//     knowledge tool omitted here is therefore not merely uncovered — it
	//     is invisible to the boot-time check, and every test asserting "no
	//     knowledge tool was backfilled to deny" passes vacuously.
	//
	// FR-071 is the failure this guards: the boot path repairs BEFORE it
	// validates (pkg/gateway/gateway.go's
	// repairAndValidateToolPolicyCoverage), and the repair backfills a gap
	// with an explicit "deny" plus one WARN line. Boot does NOT abort. A
	// forgotten knowledge tool ships silently denied with the feature dead.
	//
	// THE SPLIT, AND WHY IT REPLACES read/write AS THE SEEDING AXIS:
	//
	//   - READ tier — touch nothing outside what the caller asked for.
	//     knowledge_describe (orientation: schema, saved views, index
	//     state), knowledge_find (the one retrieval surface: words, typed
	//     filter, saved views, relations, tasks — the FR-076a replacement
	//     for the retired knowledge_tasks), knowledge_read (one note or one
	//     section).
	//   - knowledge_edit — mutates exactly the ONE file the caller named
	//     (create / set_property / append_section / link / replace_body,
	//     unified — ADR-068 folds knowledge_create, knowledge_link,
	//     knowledge_set_property and knowledge_append_section into this one
	//     name because all four have the identical blast radius: one
	//     caller-named file).
	//   - knowledge_restructure — rename / move / trash / restore. CASCADES:
	//     a rename/move rewrites inbound links in every note that referenced
	//     the target, none of which the caller named — the ADR-067
	//     knowledge_move/knowledge_rename pair's own justification for being
	//     one operation ("the same act — a note's path changes and every
	//     inbound link must follow") extended to trash/restore, which
	//     touches the SAME journal/link-rewrite machinery.
	//   - knowledge_configure — the control plane: a record-type schema
	//     edit reclassifies every record of that type already on disk, and a
	//     saved view changes what a name resolves to for every future
	//     caller. Neither touches a note's bytes, but both change what
	//     EXISTING notes MEAN — a strictly wider blast radius than
	//     knowledge_edit's one file, which is why it carries its own policy
	//     line rather than sharing knowledge_edit's.
	"knowledge_describe", "knowledge_find", "knowledge_read",
	// knowledge_list (KB-2a, defect-list-knowledge-base-ux-2026-09-08.md,
	// founder-ratified 2026-09-08) — also read tier, listed here for the
	// SAME two reasons this whole block states: validateOverrideKeys panics
	// on an unknown name, and the coverage universe (buildKnownBuiltinToolNames)
	// must contain it or a gap in it is invisible to the boot-time check.
	"knowledge_list",
	"knowledge_edit",
	"knowledge_restructure",
	"knowledge_configure",
	// knowledge_base_create (KB-1, same defect list) — makes a NEW knowledge
	// base in the workspace's own Library, distinct from knowledge_edit's
	// create op (which adds a note to one that already exists). Listed here
	// for the same two reasons.
	"knowledge_base_create",

	// ADR-081 D11 (unified-search-and-grep-spec.md FR-008/FR-009) — the
	// file-search/grep agent tool. Listed here ahead of / independent of its
	// own implementation package landing, under exactly the same rule as the
	// ADR-052 four and the ADR-068 six above: validateOverrideKeys PANICS on
	// a seed override naming a tool absent from this literal, and the
	// tool-policy-coverage universe (config.ValidateToolPolicyCoverage /
	// RepairIncompleteToolPolicyCoverage, via pkg/gateway's
	// buildKnownBuiltinToolNames, which mirrors this literal) derives its
	// gap list from this same set — a name missing here is invisible to
	// both, not merely uncovered (FR-071's failure mode). FR-009's founder
	// ruling: ceiling "allow", EXPLICIT "allow" seeded for every agent
	// tier (Mia/Jim/Ava/Admin, the Worker, the specialist tier, every system
	// agent) — a read-only tool confined to the calling agent's own
	// workspace root and mounts only (FR-020), with no posture left to
	// silent inheritance anywhere in the roster.
	"grep",

	// ADR-090 environment setup (docs/internal/specs/adr-090-environment-setup-spec.md
	// ES-FR-01) — the environment setup tool. Installation execution is
	// GENERIC under the founder's 2026-09-18 Option A ruling: dependency
	// knowledge lives in skills and task plans, never in tool
	// implementation. Shipped at the
	// global ceiling as "ask": the existing tool-approval mechanism IS the
	// approval. Founder ruling (2026-09-18): setup permission is set at BOTH
	// levels — the ceiling asks, AND the Main/Worker defaults carry a stored
	// "ask" of their own, so a later ceiling raise does not remove that
	// posture. The 2026-10-22 default table extends Ask to every ordinary
	// Main/Worker role; Omnipus keeps its no-per-agent-Ask exception and
	// rides the ceiling. Judge and Plan Supervisor stay locked deny via
	// systemAgentSeed. Same one-commit rule
	// as every block above — the ceiling entry (pkg/config/defaults.go's
	// defaultToolPoliciesGeneral), the per-agent seeds and this literal land
	// together.
	"environment_setup",
	// Omnipus system agent (omnipus-system-agent spec §6.5, FR-007, FR-021):
	// the secret, connection, permission and conversation tools are
	// classified here — and in the shipped ceiling, the role inventories, the
	// custom constructor and the Auto table — in the same change, ahead of
	// their implementations landing (WU-4/5/6/7, landing 2 for
	// read_conversation and list_mailboxes), under the same rule as the
	// ADR-052 four above. set_agent_permissions is implemented in
	// pkg/sysagent/tools (FR-024).
	"request_secret", "list_secrets", "remove_secret", "select_secret_version",
	"connect_channel", "connect_mailbox", "set_agent_permissions",
	"read_conversation", "list_mailboxes",
	// channels-spec-r8 FR-032: the dedicated outbound-list writer, implemented
	// in pkg/sysagent/tools and always asking (FR-036).
	"set_channel_outbound",
}

// AllStaticToolNames returns a copy of the full static builtin tool-name
// catalog this package's seed functions enumerate against (denyAllThenOverride,
// etc.). Exported so other packages (e.g. pkg/gateway's tool-catalog drift
// test) can verify their own independently-derived "all known tools" set
// stays in sync with this one, without needing to hand-copy it.
func AllStaticToolNames() []string {
	out := make([]string, len(allStaticToolNames))
	copy(out, allStaticToolNames)
	return out
}

// validateOverrideKeys panics if any key in overrides is not a member of
// allStaticToolNames. Shared typo/rename-safety net for denyAllThenOverride
// for the fixed system roles: every call site's override map is a hardcoded Go
// literal (never user/request/config-derived — NewCustomAgentToolsCfg runs
// per agent-creation request, but its override keys are still compile-time
// literals, not data), so a panic — an immediate, loud test/boot/first-call
// failure — is the right disposition here, not an error return that a
// caller could plausibly ignore.
func validateOverrideKeys(overrides map[string]config.ToolPolicy) {
	for name := range overrides {
		known := false
		for _, n := range allStaticToolNames {
			if n == name {
				known = true
				break
			}
		}
		if !known {
			panic(fmt.Sprintf(
				"tool-policy override for unknown tool %q — not in allStaticToolNames (typo, or a tool renamed since this seed was written?)",
				name,
			))
		}
	}
}

// denyAllThenOverride returns a fully-enumerated policy map covering every
// name in allStaticToolNames, starting every tool at "deny" and then applying
// the given overrides. This is the mechanism the no-default-policy-fallback
// rule requires: every tool-policy decision is an explicit, literal entry —
// there is no DefaultPolicy field and no code-level allow/deny fallback. The
// returned map is an independent allocation — callers may mutate it safely.
//
// overrides keys MUST already be members of allStaticToolNames — see
// validateOverrideKeys. Coverage validation only checks for MISSING keys,
// never extra/unrecognized ones, so a typo'd or retired tool name here would
// otherwise leave the tool the caller actually meant to override stuck at its
// "deny" default with no signal anywhere.
func denyAllThenOverride(overrides map[string]config.ToolPolicy) map[string]config.ToolPolicy {
	validateOverrideKeys(overrides)
	out := make(map[string]config.ToolPolicy, len(allStaticToolNames))
	for _, name := range allStaticToolNames {
		out[name] = config.ToolPolicyDeny
	}
	for name, policy := range overrides {
		out[name] = policy
	}
	// Skill has no permission of its own, so no seed stores it (Skills &
	// Tools C-21 row); it rides the global ceiling's fixed allow.
	delete(out, config.SkillToolName)
	return out
}

// coreAgentSeed returns the ordinary built-in's sparse overrides relative to
// the global ceiling. ADR090RolePolicyInventory defines the role defaults;
// users may edit these capabilities without changing the protected identity.
func coreAgentSeed(id CoreAgentID) map[string]config.ToolPolicy {
	return adr090SparseRolePolicies(id)
}

// coreAgentSkills returns fresh-install role assignments. Installed packages
// are available only when assigned; an empty assignment grants no skills.
func coreAgentSkills(id CoreAgentID) []string {
	switch id {
	case IDMia:
		return []string{"interview", "define-goal", "inbox-triage", "elicify-office"}
	case IDJim:
		return []string{"interview", "orchestrate", "plan", "define-goal"}
	case IDOmnipus:
		// omnipus-system-agent FR-010/WU-9: the Omnipus workflow skills,
		// granted to Omnipus only; interview stays shared with Mia and Jim.
		return []string{"interview",
			"create-agent", "change-agent", "remove-agent", "write-skill", "install-skill",
			"team-delegation", "welcome-workspace", "add-connector", "remove-connector",
			"add-provider", "provider-config", "connect-channel", "disable-channel",
			"doctor-usage", "shell-diagnosis", "team-setup", "capability-plan", "dependency-check"}
	case IDPlanner:
		return []string{"plan", "define-goal"}
	case IDResearcher:
		return []string{"deep-research"}
	case IDWorker:
		return []string{"elicify-office"}
	default:
		return nil
	}
}

// missingSkills returns the names in want that have lacks, in want's order.
func missingSkills(have, want []string) []string {
	held := make(map[string]bool, len(have))
	for _, name := range have {
		held[name] = true
	}
	var out []string
	for _, name := range want {
		if !held[name] {
			out = append(out, name)
		}
	}
	return out
}

// HasSystemAllowsInConstructorSeed returns true if the named core agent's
// seed grants the system-management tools (FR-062). Today only Omnipus
// qualifies (spec §6.5: the management family rides the ceiling for it alone).
// This is the predicate for the boot-time "critical abort on corrupt config"
// path.
func HasSystemAllowsInConstructorSeed(agentID string) bool {
	return CoreAgentID(agentID) == IDOmnipus
}

// coreAgentDelegation supplies fresh workspace graph defaults: Jim can assign
// Planner, Researcher, General Purpose and himself; Mia can hand work to
// General Purpose and fork herself; Planner can ask Researcher and fork
// itself; General Purpose can fork itself; Omnipus forks itself for its
// helpers at depth 1.
//
// SELF-EDGE (settled design, 2026-10-09): EVERY agent gets a self-edge
// CANDIDATE — it may fork a NEW session running the same agent exactly like any
// other target, seeded as an ordinary, visible, workspace edge a person can
// remove in the policy editor. This function does NOT decide which ids actually
// receive a self-row: the OPERATOR exclusion data
// (config.workspace_seed_defaults.self_edge.exclude_agent_ids, shipped as
// judge/plansupervisor and resolved by config.SelfEdgeExcludeAgentIDSet) is the
// only exclusion every seed WRITER applies, so the hidden System Agents ship
// without a self-row while an operator who empties the list gives them one.
// There is NO IsSystemAgentID (or any other Go identity) predicate on this seed
// path — the exclusion is DATA, never code (session-core FR-015).
//
// A newly created custom agent has no compiled-in case here and lands in the
// default arm, so it too receives a self-edge — "every new agent at creation
// time". The edge is only materialized into a workspace graph for an agent that
// is actually present in config, on that workspace's team, AND not in the
// operator's exclusion list (the gateway's defaultWorkspaceDelegationEdges,
// update_workspace's seedDelegationEdgesForNewMembers and create_agent's join
// all apply those filters).
//
// Task/background are agent delegation modes. Workspace creation translates
// background into the graph's direct mode; this return value is not a graph.
func coreAgentDelegation(id CoreAgentID) *config.DelegationPolicy {
	ref := func(agentID CoreAgentID) config.AgentRef {
		return config.AgentRef{Kind: config.AgentRefKindLocal, ID: string(agentID)}
	}
	switch id {
	case IDJim:
		return &config.DelegationPolicy{
			To: []config.AgentRef{ref(IDPlanner), ref(IDResearcher), ref(IDWorker), ref(IDJim)},
			Modes: []config.DelegationMode{
				config.DelegationModeTask,
				config.DelegationModeBackground,
			},
		}
	case IDMia:
		// Mia hands bounded work to the General Purpose worker (founder test,
		// gap 6) and forks herself. Seeded as ordinary workspace edges; the
		// operator can remove them in the policy editor.
		return &config.DelegationPolicy{
			To:    []config.AgentRef{ref(IDMia), ref(IDWorker)},
			Modes: []config.DelegationMode{config.DelegationModeTask, config.DelegationModeBackground},
		}
	case IDPlanner:
		// Planner can gather research before authoring the plan, and fork itself.
		return &config.DelegationPolicy{
			To: []config.AgentRef{ref(IDPlanner), ref(IDResearcher)},
			Modes: []config.DelegationMode{
				config.DelegationModeBackground,
				config.DelegationModeTask,
			},
			Depth: intPtr(2),
		}
	case IDWorker:
		return &config.DelegationPolicy{
			To:    []config.AgentRef{ref(IDWorker)},
			Modes: []config.DelegationMode{config.DelegationModeTask, config.DelegationModeBackground},
		}
	case IDOmnipus:
		// Omnipus's one ordinary self-row (OSA-8) runs its helpers; its depth
		// is exactly 1 (spec §6.2) — a helper never forks again.
		return &config.DelegationPolicy{To: []config.AgentRef{ref(IDOmnipus)}, SelfDepth: intPtr(1)}
	default:
		// Every other agent (Researcher, the hidden System
		// Agents, and every custom agent created later) gets a SINGLE self-edge
		// CANDIDATE. Which ids actually receive the row is decided by the WRITERS
		// from the operator's exclusion data (config.workspace_seed_defaults.
		// self_edge.exclude_agent_ids) — never here by an identity predicate: a
		// System Agent ships without a self-row only because the shipped list
		// names it, and an operator who empties the list gives them one.
		return &config.DelegationPolicy{To: []config.AgentRef{ref(id)}}
	}
}

// intPtr returns a pointer to v. Used to set DelegationPolicy.Depth in seeds.
func intPtr(v int) *int { return &v }

// boolPtr returns a pointer to v. Used to set AgentConfig.MemoryEnabled in
// seeds (ADR-052 FR-039) — a pointer is required to distinguish "never set"
// (nil, defaults to true) from an explicit false.
func boolPtr(v bool) *bool { return &v }

// timePtr returns a pointer to v. Used to set AgentConfig.CreatedAt in seeds
// (ADR-054 D2) — a pointer is required to distinguish "never set" (nil, a
// pre-ADR-054 record) from a genuinely-zero timestamp, mirroring UpdatedAt.
func timePtr(v time.Time) *time.Time { return &v }

// SeedDelegationEdges returns the seeded canonical delegation policy for a
// core agent ID (ADR-037, Wave 2). AgentConfig.DelegationPolicy — the field
// this used to be copied onto at boot — has been removed entirely; the
// per-workspace delegation graph (pkg/workspace/delegation.go) is the sole
// runtime delegation-enforcement mechanism. pkg/gateway's
// defaultWorkspaceDelegationEdges now calls this directly to bootstrap a
// fresh workspace's delegation graph, instead of reading
// cfg.Agents.List[i].DelegationPolicy (which no longer exists). Returns nil
// for any ID with no seeded delegation policy.
func SeedDelegationEdges(id CoreAgentID) *config.DelegationPolicy {
	return coreAgentDelegation(id)
}

// FreshSelfDelegationMaxDepth is the ADR-090 FR-006 pin for a freshly seeded
// SELF workspace edge (any agent, from == to): 10, or the lower configured
// global ceiling. Applied per-edge by SeededEdgeDepth — never as a role-wide
// DelegationPolicy.Depth, which would also clamp an agent's other edges.
const FreshSelfDelegationMaxDepth = 10

// SeededEdgeDepth returns the depth pointer a freshly seeded workspace edge
// should carry. Every SELF-edge (from == to) gets an explicit
// min(FreshSelfDelegationMaxDepth, ceiling) so a raised global cap cannot
// deepen a fresh self-chain beyond 10, and a lowered cap cannot cause
// Validate to drop the edge — with no ID predicate: session-core C-DELEGATE
// (E-DELEGATE-CONFIG) applies the fresh self default to every freshly seeded
// self-row, not only Jim/Worker. Every non-self pair copies policyDepth (nil
// stays inherit). ceiling is the already-resolved effective global cap
// (delegationDepthCeiling / workspaceDelegationDepthCeiling); non-positive
// is treated as unset and the pin stays 10.
func SeededEdgeDepth(from, to string, policyDepth *int, ceiling int) *int {
	return SeededEdgeDepthWithSelf(from, to, policyDepth, nil, ceiling)
}

// SeededEdgeDepthWithSelf is SeededEdgeDepth plus a role's SelfDepth data
// (config.DelegationPolicy.SelfDepth): for a self-edge it lowers the fresh pin
// further to selfDepth when that is set and smaller — Omnipus's self-row ships
// depth 1 (spec §6.2). It never raises the pin and never touches a non-self
// edge. Callers that hold the seeded DelegationPolicy pass its SelfDepth.
func SeededEdgeDepthWithSelf(from, to string, policyDepth, selfDepth *int, ceiling int) *int {
	if from == to {
		d := FreshSelfDelegationMaxDepth
		if ceiling > 0 && ceiling < d {
			d = ceiling
		}
		if selfDepth != nil && *selfDepth > 0 && *selfDepth < d {
			d = *selfDepth
		}
		return &d
	}
	if policyDepth == nil {
		return nil
	}
	d := *policyDepth
	return &d
}

// seedMu owns SeedConfig's read-all-then-append sequence (ADR-054 D6 rule 4,
// M-7). SeedConfig builds an `existing` set from the current roster, then
// appends any missing core agent — with no lock, two concurrent callers (e.g.
// a boot racing a hot-reload re-seed, or two goroutines in a test) can each
// observe "Mia missing" and both append her, leaving two "mia" entries.
// Today's only production call site (pkg/gateway's boot sequence) invokes
// SeedConfig once, single-threaded, before serving traffic — so this is a
// defense-in-depth close of the race the ADR named, not a fix for an observed
// double-seed in production. This is an IN-PROCESS mutex only; it does not
// protect against two separate OS processes racing the same config.json —
// that is the cross-process pidfile/lockfile concern D3/D4 assign elsewhere
// (pkg/entity, out of this package's scope).
var seedMu sync.Mutex

// seedConfig carries the shared state of SeedConfig across its stages.
type seedConfig struct {
	cfg            *config.Config
	existing       map[string]bool
	modified       bool
	isFreshInstall bool
}

// SeedConfig ensures all core agents exist in cfg.Agents.List with Locked=true
// and with the correct constructor-seeded tool policy (FR-010, FR-022).
//
// Creates missing agents and re-enforces Locked=true + identity fields on
// existing core agents (prevents config tampering from downgrading protection).
// Policy seeds are applied to agents that have no existing Tools config — agents
// that were manually configured via the SPA keep their existing policy entries.
//
// Returns true if config was modified (caller should save).
func SeedConfig(cfg *config.Config) bool {
	sc := &seedConfig{cfg: cfg}

	seedMu.Lock()
	defer seedMu.Unlock()

	sc.existing = make(map[string]bool, len(sc.cfg.Agents.List))
	for _, a := range sc.cfg.Agents.List {
		sc.existing[a.ID] = true
	}

	sc.modified = false

	sc.seedFreshInstallDefaults()

	// Re-enforce identity fields on existing core agents (tamper protection + rename).
	for i := range sc.cfg.Agents.List {
		ca := ByID(CoreAgentID(sc.cfg.Agents.List[i].ID))
		if ca == nil {
			continue
		}
		a := &sc.cfg.Agents.List[i]
		if !a.Locked {
			a.Locked = true
			sc.modified = true
		}
		if a.Name != ca.Name {
			a.Name = ca.Name
			sc.modified = true
		}
		if a.Description != ca.Description {
			a.Description = ca.Description
			sc.modified = true
		}
		if a.Figure != ca.Figure {
			a.Figure = ca.Figure
			sc.modified = true
		}
		if a.Role != ca.Role {
			a.Role = ca.Role
			sc.modified = true
		}
		if a.Color != ca.Color {
			a.Color = ca.Color
			sc.modified = true
		}
		// Fresh-install-only skill-allowlist seed (ADR-072 D5.1, FR-034).
		// Under D5, an empty/absent Skills list means "the operator granted
		// nothing" — a valid, deliberate state — not "never configured". This
		// block used to run on every boot (guarded only by len(a.Skills)==0),
		// framed as an idempotent migration for installs that predated
		// allowlists (FR-9.4). D5.1 is greenfield with no such installs to
		// migrate (§6.2), and re-running it on every boot would silently
		// restore a grant list the operator later emptied on purpose — the
		// exact ADR-054 D6.4 "reports success, doesn't stick" failure mode.
		// Gating on isFreshInstall (same flag as the AutoRecap
		// seed above) makes this fire once, on the very first boot, and
		// never again. Do NOT restore this to an unconditional migration.
		if sc.isFreshInstall && len(a.Skills) == 0 {
			if seedSkills := coreAgentSkills(ca.ID); len(seedSkills) > 0 {
				a.Skills = seedSkills
				sc.modified = true
			}
		}
		// FR-135 (#1482, tool-parity r17 §6, US-14): the core Omnipus agent's
		// workflow skills are product-owned, not an operator choice — without
		// them its own workflows (Add agent, Set up a team) dead-end. They are
		// reconciled at every start: a missing current grant is added; every
		// other entry (a person's extra skill) is kept. Other core agents are
		// untouched (the D5.1 rule above stands for them).
		if ca.ID == IDOmnipus {
			if missing := missingSkills(a.Skills, coreAgentSkills(IDOmnipus)); len(missing) > 0 {
				a.Skills = append(a.Skills, missing...)
				sc.modified = true
			}
		}

		// Idempotent Type re-enforcement (tamper protection). The subagent tier
		// (worker + specialists) MUST carry Type=worker and base agents Type=core —
		// these classify routing and chat-target eligibility, so a tampered/absent
		// Type is corrected on every boot.
		wantType := config.AgentTypeCore
		if IsSubagentTierID(ca.ID) {
			wantType = config.AgentTypeWorker
		}
		if a.Type != wantType {
			a.Type = wantType
			sc.modified = true
		}
		if IsSubagentTierID(ca.ID) {
			// Idempotent executor migration: the seeded subagent-tier agents run
			// native. Fill the executor only when the existing entry has none, so an
			// operator who pointed it at an external-cli/remote runtime keeps their
			// choice.
			if a.Subagents == nil {
				a.Subagents = &config.SubagentsConfig{}
			}
			if a.Subagents.Executor == nil {
				a.Subagents.Executor = &config.ExecutorConfig{Kind: config.ExecutorKindNative}
				sc.modified = true
			}
		}

		// ADR-037: the per-agent delegation-policy migration that used to live here
		// (seeding AgentConfig.DelegationPolicy on existing agents) is retired —
		// that field no longer exists. Delegation seeding now happens only at
		// workspace-creation time via SeedDelegationEdges, reading coreAgentDelegation
		// directly (see pkg/gateway/rest_workspace_delegation.go's
		// defaultWorkspaceDelegationEdges) — there is nothing left to migrate onto
		// AgentConfig itself.

		// ADR-036: bash is now universally registered (like the old `exec`),
		// governed exclusively by ToolPolicyCfg — there is no more
		// experimental.workspace_shell_enabled gate to default here. Jim's
		// "bash": allow entry (coreAgentSeed above / the re-enforcement loop's
		// existing policy repair) is the only thing needed for him to get
		// shell access on a fresh install.

		// Heartbeat is now workspace-scoped (ADR-027): per-agent heartbeat fields
		// are decommissioned. No migration needed — the workspace handler seeds
		// heartbeat on first opt-in. Existing per-agent heartbeat_enabled /
		// heartbeat_interval in config.json are ignored (unknown fields on load).
	}

	for _, ca := range All() {
		if sc.existing[string(ca.ID)] {
			continue
		}
		policies := coreAgentSeed(ca.ID)
		isSubagentTier := IsSubagentTierID(ca.ID)
		// Type: the subagent tier (worker + specialists) is Type=worker; every
		// other seeded agent is a base/core agent.
		agentType := config.AgentTypeCore
		if isSubagentTier {
			agentType = config.AgentTypeWorker
		}
		newAgent := config.AgentConfig{
			ID:          string(ca.ID),
			Name:        ca.Name,
			Description: ca.Description,
			Figure:      ca.Figure,
			Role:        ca.Role,
			Color:       ca.Color,
			Type:        agentType,
			Locked:      true,
			CreatedAt:   timePtr(time.Now().UTC()),
			// Per-agent skill allowlist (FR-9.4): default-DENY enforced at skill
			// resolution. Nil for agents with no seeded skills (unrestricted).
			Skills: coreAgentSkills(ca.ID),
			// ADR-037: no more AgentConfig.DelegationPolicy field to seed here —
			// the workspace-graph seed (SeedDelegationEdges, reading
			// coreAgentDelegation) is applied at workspace-creation time instead
			// (pkg/gateway/rest_workspace_delegation.go's
			// defaultWorkspaceDelegationEdges), not at agent-creation time.
			Tools: &config.AgentToolsCfg{
				Builtin: config.AgentBuiltinToolsCfg{
					Policies: policies,
				},
			},
		}
		// Subagent-tier agents carry an executor (Spec-4): the seeded worker AND the
		// specialists run native (inside the Omnipus agent loop). Stored on the
		// EXISTING Subagents.Executor field — no parallel field.
		if isSubagentTier {
			newAgent.Subagents = &config.SubagentsConfig{
				Executor: &config.ExecutorConfig{Kind: config.ExecutorKindNative},
			}
		}
		sc.cfg.Agents.List = append(sc.cfg.Agents.List, newAgent)
		sc.modified = true
	}

	// --- System Agents (ADR-049 D3) ---
	// Seeded via a path SEPARATE from the All() core/worker loops above so a
	// System Agent (the Judge) is never classified as core (ByID/IsCoreAgent
	// iterate All(), which excludes SystemAgents()). Every identity/type/locked/
	// tool-policy field is re-enforced on EVERY boot (tamper protection, mirrors
	// the core re-enforcement loop); only Model/Provider and the soul
	// (SOUL.md, lazily materialized from JudgeDefaultRubric — ADR-052 FR-038)
	// are operator-editable and therefore preserved across boots.
	if seedSystemAgents(sc.cfg, sc.existing) {
		sc.modified = true
	}
	// Custom agents only. Built-ins were enforced above and must not
	// also pass through the one-time icon/hex map.
	if migrateUnenforcedAgentIdentity(sc.cfg) {
		sc.modified = true
	}

	// ADR-074 D4 / ADR-080 D-SKILL: the one-shot, marker-keyed skill-grant
	// migrations for existing installs do NOT run on this seed path. ADR-090
	// is a fresh-build roster: fresh installs seed "define-goal" directly via
	// coreAgentSkills, and the marker constants below stay exported only for
	// the gateway's marker-persistence contract (gateway_boot_roster.go).

	return sc.modified
}

// seedFreshInstallDefaults enables recap defaults and selects Mia when the roster is empty.
func (sc *seedConfig) seedFreshInstallDefaults() {
	// Fresh-install defaults: enable recap + bootstrap recap so new installs
	// get session summaries out of the box. Only fires when NO agents exist
	// yet (the agents list is empty — the hallmark of a first boot). Existing
	// configs keep their stored values; SeedConfig runs on every boot so
	// touching these fields unconditionally would override operator changes.
	sc.isFreshInstall = len(sc.existing) == 0
	if sc.isFreshInstall {
		if !sc.cfg.Agents.Defaults.AutoRecapEnabled {
			sc.cfg.Agents.Defaults.AutoRecapEnabled = true
			sc.modified = true
		}
		if !sc.cfg.Agents.Defaults.BootstrapRecapEnabled {
			sc.cfg.Agents.Defaults.BootstrapRecapEnabled = true
			sc.modified = true
		}
	}
}

// ToolPolicyUpdateWorkerGoalClaimAllow is the marker recorded in
// config.seeded_tool_policy_updates once the one-time Worker goal_claim
// update has run on an install. Exported so pkg/gateway can persist it into
// config.json after SeedConfig (SeedConfig itself does no file I/O).
const ToolPolicyUpdateWorkerGoalClaimAllow = "adr084-worker-goal-claim-allow"

// SkillsMigrationDefineDone is the ADR-074 D4 marker recorded in
// config.seeded_skill_grants once the one-shot define-done allowlist migration
// has run on an install. Exported so pkg/gateway can persist the marker into
// config.json after SeedConfig (SeedConfig itself is a pure config-struct
// mutation with zero filesystem side effects — see its doc comment).
const SkillsMigrationDefineDone = "adr074-define-done"

// SkillsMigrationDefineGoalRename is the ADR-080 D-SKILL marker recorded in
// config.seeded_skill_grants once the one-shot "define-done"→"define-goal"
// allowlist-REWRITE migration has run on an install. Exported so
// pkg/gateway can gate the matching skill-DIRECTORY cleanup (deleting the
// orphaned $OMNIPUS_HOME/skills/define-done/, ADR-080 §151 step 2) on the
// SAME marker after SeedConfig returns, mirroring how SkillsMigrationDefineDone
// gates persistSeededSkillGrants.
//
// Deliberately a NEW, distinct marker — never a rename of
// SkillsMigrationDefineDone itself, whose value ("adr074-define-done") stays
// exactly as ADR-074 recorded it (history, permanently). The literal chosen
// here ("adr080-define-goal-rename") also carries none of "migrat"/"legacy"/
// "alias"/"deprecat"/"retired"/"backcompat"/"back_compat" (case-insensitive),
// the token set scripts/check-greenfield-providers.sh's SC-009 scan forbids
// in pkg/providers and pkg/config — though as a pkg/coreagent constant this
// marker sits outside those two scanned roots regardless.
const SkillsMigrationDefineGoalRename = "adr080-define-goal-rename"

// NewCustomAgentToolsCfg returns the Main-agent creation defaults (founder
// ruling, 2026-10-22). denyAllThenOverride still enumerates EVERY static tool
// explicitly (R-12): only the named workflow tools below are granted; other
// tools, including administration and bash, stay denied. These are editable
// per-agent policies, not a runtime fallback or an extra permission layer.
// The global ceiling still bounds every grant under strictest-wins.
//
// REST create, create_agent and get_agent's new-agent preview share this constructor.
// Worker callers apply RestrictForWorkerTier before any operator overrides.
// Each call returns independent maps so one agent cannot change another's seed.
//
// bash:deny remains unchanged (CRIT-001/FR-B12): the scope gate defers to the
// merged policy for custom agents. An explicit deny keeps a fresh agent from
// gaining shell access just because the global ceiling permits it.
func NewCustomAgentToolsCfg() *config.AgentToolsCfg {
	allow, ask := config.ToolPolicyAllow, config.ToolPolicyAsk
	return &config.AgentToolsCfg{
		Builtin: config.AgentBuiltinToolsCfg{
			Policies: denyAllThenOverride(map[string]config.ToolPolicy{
				// Asking a question is itself allowed, never approval-gated.
				"AskUserQuestion":     allow,
				"send_message":        allow,
				"message_parent":      allow,
				"answer_request":      allow,
				"read_conversation":   allow,
				"set_todos":           allow,
				"goal_claim":          allow,
				"set_goal":            allow,
				"remember":            allow,
				"recall_memory":       allow,
				"recall_conversation": allow,
				"run_retrospective":   allow,
				"delegate":            allow,
				"list_agents":         allow,
				"get_agent":           allow,
				"inspect_session":     allow,
				"list_jobs":           allow,
				"create_plan":         allow,
				"execute_plan":        allow,
				"update_plan":         allow,
				"stop_plan":           allow,
				"plan_correct":        allow,
				"list_tasks":          allow,
				"get_task":            allow,
				"get_plan":            allow,
				"get_goal":            allow,
				"update_task":         allow,
				"create_task":         allow,
				"delete_task":         ask,
				// Discovery is seeded data, not a forced grant in the
				// compositor. Skill changes keep Ask (skills spec r15 §10);
				// the read of one skill is allowed. Skill itself has no
				// per-agent value (C-21 row).
				"ToolSearch":  allow,
				"find_skills": allow,
				"list_skills": allow,
				"get_skill":   allow,
				"edit_skill":  ask,
				"search_web":  allow,
				"fetch_url":   allow,
				// A browsing agent can also recover dialogs and hand over
				// the browser. Upload and website logins ask.
				"browser_navigate":      allow,
				"browser_click":         allow,
				"browser_type":          allow,
				"browser_screenshot":    allow,
				"browser_get_text":      allow,
				"browser_wait":          allow,
				"browser_evaluate":      allow,
				"browser_list_tabs":     allow,
				"browser_switch_tab":    allow,
				"browser_close_tab":     allow,
				"browser_open_tab":      allow,
				"browser_select_option": allow,
				"browser_press_key":     allow,
				"browser_hover":         allow,
				"browser_snapshot":      allow,
				"browser_handle_dialog": allow,
				"browser_handover":      allow,
				"browser_upload_file":   ask,
				"browser_login":         ask,
				"browser_steps":         allow,
				"read_file":             allow,
				"preview_document":      allow,
				"list_directory":        allow,
				"grep":                  allow,
				"list_mounts":           allow,
				// Library reads reach files uploaded to this workspace;
				// writes remain subject to the normal filesystem checks.
				"library_list":  allow,
				"library_read":  allow,
				"write_file":    allow,
				"edit_file":     allow,
				"append_file":   allow,
				"send_file":     allow,
				"create_image":  allow,
				"show_to_user":  allow,
				"request_mount": ask,
				"serve_web":     allow,
				// Drafting and received attachments do not send mail.
				"read_inbox":                allow,
				"search_email":              allow,
				"read_message":              allow,
				"create_email_draft":        allow,
				"list_email_attachments":    allow,
				"read_email_attachment":     allow,
				"download_email_attachment": allow,
				"send_email":                ask,
				"reply":                     ask,
				"list_secrets":              allow,
				"request_secret":            allow,
				"list_workspaces":           allow,
				"get_workspace":             allow,
				// Setup approval is explicit at both levels so a later
				// ceiling raise does not remove the agent's Ask posture.
				"environment_setup": ask,
				"bash":              config.ToolPolicyDeny,
				// Founder Q4 (2026-11-03): every chat-capable agent may change
				// a connection's posting list, always with a fresh approval
				// (channels-spec-r8 FR-036); workers are denied below.
				"set_channel_outbound": ask,
			}),
		},
	}
}

// workerTierDeniedTools is the Main-only set from the 2026-10-22 default
// tool table. Workers may list secrets but ask their main agent to request
// one; they do not author goals, plans, new tasks or retrospectives, and
// they do not change skills (skills spec r15 §10). Founder Q4 (2026-11-03)
// opens set_channel_outbound to chat-capable (Main) agents only.
var workerTierDeniedTools = []string{
	"answer_request", "read_conversation", "set_goal", "run_retrospective",
	"create_plan", "execute_plan", "update_plan", "stop_plan", "plan_correct", "create_task",
	"request_secret", "edit_skill", "show_to_user", "set_channel_outbound",
}

// RestrictForWorkerTier turns Main creation defaults into Worker defaults
// (native Subagent or external subagent_3p). This seeds explicit denies, not
// an immutable restriction: callers apply operator overrides afterwards.
// A nil cfg or policy map is left alone.
func RestrictForWorkerTier(cfg *config.AgentToolsCfg) {
	if cfg == nil || cfg.Builtin.Policies == nil {
		return
	}
	for _, name := range workerTierDeniedTools {
		cfg.Builtin.Policies[name] = config.ToolPolicyDeny
	}
}
