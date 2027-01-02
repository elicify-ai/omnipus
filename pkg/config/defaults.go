// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"path/filepath"
	"time"

	"github.com/elicify-ai/omnipus/pkg"
)

// Judge budget defaults (ADR-084 §H, JUDGE-FR-049 – FR-052, FR-081; C-29 /
// C-70: pkg/config/defaults.go's sole writer for the whole delivery is
// wave E1, landed in the same commit as the goal_claim and browser_handover
// ceiling entries above/below). These are the LITERAL DEFAULT VALUES the
// spec fixes up front; wave E2 owns pkg/config/config.go for the whole
// delivery and adds the Config struct fields (judge timeout / cap /
// byte-cap / token-ceiling) plus their Effective*() accessors that fall
// back to these constants, mirroring the shipped EffectiveTaskMaxAttempts /
// EffectiveGoalMaxRounds pattern — see pkg/config/planning.go. Exported now,
// ahead of their consumer, so E2's commit is a pure additive reference: the
// value is known from the spec, so it does not need its consumer to exist
// first (C-29).
const (
	// DefaultJudgeTimeoutSeconds is JUDGE-FR-049's operator-configurable
	// judge-turn timeout default (420 s).
	DefaultJudgeTimeoutSeconds = 420
	// JudgeTimeoutHardCeilingSeconds is JUDGE-FR-049's hard ceiling: a
	// configured judge timeout MUST be clamped to this value.
	JudgeTimeoutHardCeilingSeconds = 900
	// DefaultJudgeToolCallCap is JUDGE-FR-051's per-adjudication tool-call
	// cap default (verifier dispatch, not the global chat MaxIterations).
	DefaultJudgeToolCallCap = 25
	// JudgeToolCallCapCeiling is JUDGE-FR-051's configurable ceiling on the
	// tool-call cap.
	JudgeToolCallCapCeiling = 60
	// DefaultJudgeByteCapBytes is JUDGE-FR-051's per-adjudication cap on
	// total bytes returned by tool results (2 MiB default).
	DefaultJudgeByteCapBytes = 2 * 1024 * 1024
	// JudgeByteCapCeilingBytes is JUDGE-FR-051's configurable ceiling on the
	// byte cap (8 MiB).
	JudgeByteCapCeilingBytes = 8 * 1024 * 1024
	// DefaultJudgeTokenCeiling is JUDGE-FR-081's per-adjudication
	// prompt+completion token/cost ceiling default (120 K tokens). FR-081
	// also requires a WARN at 75% of this value.
	DefaultJudgeTokenCeiling = 120_000
)

// DefaultConfig returns the default configuration for Omnipus.
func DefaultConfig() *Config {
	goalQuietSeconds := DefaultGoalReminderQuietSeconds
	goalCheckinMinutes := DefaultGoalStalledCheckinMinutes
	// Determine the base path for the workspace via the single mandatory
	// home-dir helper (OmnipusHomeDir, pkg/config/home.go) — every subsystem
	// MUST resolve $OMNIPUS_HOME / ~/.omnipus / the secure-temp-dir fallback
	// through that one helper so behavior (relative-path resolution, 0700
	// temp-dir fallback when UserHomeDir fails) stays consistent everywhere
	// instead of being reimplemented ad hoc. In the common case (OMNIPUS_HOME
	// unset, a real $HOME) this produces the same
	// filepath.Join(userHome, pkg.DefaultOmnipusHome) result as before.
	homePath := OmnipusHomeDir()
	workspacePath := filepath.Join(homePath, pkg.WorkspaceName)

	return &Config{
		Version:  CurrentVersion,
		Agents:   defaultAgentsConfig(workspacePath),
		Bindings: []AgentBinding{},
		Session: SessionConfig{
			DMScope: "per-channel-peer",
			// ADR-057 FR-067 (grill m-5, operator decision 2): seeded
			// explicitly so a fresh install's config.json is
			// self-documenting; EffectiveStatsFlushInterval re-applies the
			// same default for any zeroed-out value.
			StatsFlushInterval: duration(DefaultSessionStatsFlushInterval),
		},
		// Channels starts as an empty map; no default instances are pre-seeded
		// (greenfield — FR-2.9). Channels are added via REST PUT /api/v1/channels/{id}/configure.
		Channels: map[string]ChannelInstanceConfig{},
		Hooks: HooksConfig{
			Enabled: true,
			Defaults: HookDefaultsConfig{
				ObserverTimeoutMS:    500,
				InterceptorTimeoutMS: 5000,
				ApprovalTimeoutMS:    60000,
			},
		},
		// ADR-067 FR-011 / T25: every seed row is keyed by an exact CATALOG
		// provider id and a BARE catalog model id. No `<protocol>/<model>`
		// prefixes, no display aliases, and no api_base — the catalog
		// supplies the URL, so a vendor that moves its endpoint is a
		// snapshot refresh, not a code change. These rows are keyless
		// templates: the operator adds a credential to the one they want.
		Providers: defaultProviders(),
		Gateway: GatewayConfig{
			Host: "127.0.0.1",
			Port: 5000,
			// FR-106: hot_reload defaults on so config changes take effect without a
			// restart on fresh installs. Operators who explicitly set hot_reload:false
			// in their config.json retain the old behavior (JSON value wins over default).
			HotReload: true,
			LogLevel:  "warn",
		},
		Sandbox: defaultSandboxConfig(),
		// Planning holds the Planning & Goals epic's global loop bounds
		// (ADR-049 D7, spec Part A §G). Populated explicitly here (rather than
		// left zero and default-applied only at boot) so a fresh install's
		// config.json is self-documenting; validateBootConfig still applies
		// the same defaults for existing plain-number fields an operator zeroes
		// out later. Goal timer pointers default only on absence/nil, not zero.
		Planning: PlanningConfig{
			// Two separate limits (founder decision 2026-09-14, issue #710):
			// TaskMaxAttempts is how many fresh runs a task gets (default 3);
			// GoalMaxRounds is how many tries a goal gets within one run or one
			// chat (Settings -> Performance, default 20).
			TaskMaxAttempts:           DefaultTaskMaxAttempts,
			GoalMaxRounds:             DefaultGoalMaxRounds,
			GoalReminderQuietSeconds:  &goalQuietSeconds,
			GoalStalledCheckinEnabled: boolPtr(DefaultGoalStalledCheckinEnabled),
			GoalStalledCheckinMinutes: &goalCheckinMinutes,
			PlanJudgeMaxRounds:        DefaultPlanJudgeMaxRounds,
			LoopMaxRuns:               DefaultLoopMaxRuns,
			IdleExpiryDays:            DefaultIdleExpiryDays,
			GlobalActiveLoopCap:       DefaultGlobalActiveLoopCap,
			CheckTimeoutSeconds:       DefaultCheckTimeoutSeconds,
			VerifierWindowTokens:      DefaultVerifierWindowTokens,
			GoalCompileWindowTokens:   DefaultGoalCompileWindowTokens,
		},
		// SessionMessaging holds the ADR-053 §8 session-control-plane
		// operability config (FR-195's 21 keys). Seeded explicitly so a fresh
		// install's config.json is self-documenting and the plane is LIVE by
		// default (enabled=true). validateBootConfig re-applies the same
		// defaults for any field an operator zeroes out later.
		SessionMessaging: SessionMessagingConfig{
			// Fix-wave finding #4: these three are now *bool (nil = unset) —
			// see SessionMessagingConfig's own doc comment. boolPtr wraps the
			// named bool constants below since a constant cannot be addressed
			// directly (&DefaultSessionMessagingEnabled does not compile).
			Enabled:             boolPtr(DefaultSessionMessagingEnabled),
			WakeEnabled:         boolPtr(DefaultSessionMessagingWakeEnabled),
			AdjudicationEnabled: boolPtr(DefaultSessionMessagingAdjudicationEnabled),

			ChildSendRatePerMinute: DefaultSMChildSendRatePerMinute,
			ChildSendBody:          DefaultSMChildSendBodyBytes,
			ChildSendDepth:         DefaultSMChildSendMaxDepth,

			InboxUnackedMax:     DefaultSMInboxUnackedMax,
			InboxPerTypeCeiling: DefaultSMInboxPerTypeCeiling,

			SteerRatePerMinute: DefaultSMSteerRatePerMinute,
			SteerBody:          DefaultSMSteerBodyBytes,
			SteerAggregateBody: DefaultSMSteerAggregateBodyBytes,

			NeedsInputTTL: duration(DefaultSMNeedsInputTTL),

			WakeDebounce:   duration(DefaultSMWakeDebounce),
			WakeMaxPerHour: DefaultSMWakeMaxPerHour,

			IdleQuietWindow: duration(DefaultSMIdleQuietWindow),

			AttemptsMax:    DefaultSMAttemptsMax,
			JudgeRoundsMax: DefaultSMJudgeRoundsMax,

			MessageRetention:     DefaultSMMessageRetention,
			AuditRetention:       DefaultSMAuditRetention,
			UndeliveredRetention: DefaultSMUndeliveredRetention,
		},
		// ADR-066 D9 context-budget seed (B-44 defaults) — see
		// context_settings.go for the per-field meaning.
		Context: DefaultContextSettings(),
		Tools:   defaultToolsConfig(),
		Schedules: SchedulesConfig{
			MaxConcurrentRuns: DefaultSchedulesMaxConcurrentRuns,
			RetryBackoffMs:    append([]int64(nil), DefaultSchedulesRetryBackoffMs...),
		},
		Voice: VoiceConfig{
			ModelName:         "",
			EchoTranscription: false,
		},
		// WorkspaceSeedDefaults (session-core C-DELEGATE, FR-014/015,
		// BDD-05.7): the config-file-only self-delegation seed exclusion list,
		// shipped as the two hidden type:system seed records. Seeded explicitly
		// so a fresh install's config.json is self-documenting and an operator
		// sees the key they may edit by hand. This is a fresh-install seed, not
		// a re-enforcement: loadConfig starts from these defaults and overlays
		// the file, so an operator's persisted values (including an explicit
		// []) survive every boot — see workspace_seed_defaults.go.
		WorkspaceSeedDefaults: defaultWorkspaceSeedDefaults(),
		// Connected programs (spec FR-009, founder Q1 = A): the web-chat
		// setting is on by default; each agent's program list and each
		// connection's setting still default off.
		Programs: ProgramsConfig{WebChatAllowed: true},
		BuildInfo: BuildInfo{
			Version:   Version,
			GitCommit: GitCommit,
			BuildTime: BuildTime,
			GoVersion: GoVersion,
		},
	}
}

// defaultToolPoliciesGeneral is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesGeneral() map[string]string {
	return map[string]string{
		// --- General builtin tools ---
		// bash ships "ask" (founder decision, 2026-09-23, ADR-092): the D1
		// three-mode selector (Ask/Auto/God Mode), the D7 filesystem
		// pre-flight, and the D8 network deny-by-default only engage when
		// the "bash" ceiling resolves to "ask" — a shipped "allow" would
		// give a fresh install none of that machinery. sandbox.AutoApprove
		// (pkg/config/sandbox.go, seeded true in DefaultConfig) is the
		// fresh-install default for ADR-092 D1's Auto mode, so a new
		// install's actual behaviour is: commands the kernel sandbox can
		// confine run without a prompt, and anything that would leave the
		// sandbox, reach the network, or touch a secret still asks. This is
		// a fresh-install seed only — config.ReconcileToolPolicyCeiling
		// (ADR-076) never overwrites an operator-set "bash" value on an
		// existing install, so an install that already has "allow" written
		// stays "allow".
		"bash":           "ask",
		"read_file":      "allow",
		"write_file":     "allow",
		"list_directory": "allow",
		"edit_file":      "allow",
		"append_file":    "allow",
		"library_list":   "allow",
		"library_read":   "allow",
		// preview_document (office-preview spec AD-13): read-only document
		// preview; one commit with allStaticToolNames and the per-agent seeds.
		"preview_document": "allow",
		"create_image":     "allow",
		// The operator approves each grant; see ADR-063 FR-7.2.
		"request_mount": "ask",
		// environment_setup (ADR-090 ES-FR-01): ceiling "ask" — the
		// existing tool-approval mechanism IS the approval; no new
		// workflow. Founder ruling (2026-09-18): setup permission is set
		// at BOTH levels — the global ceiling asks, and every agent
		// permitted to set up environments ALSO carries an explicit per-agent
		// "ask", except Omnipus, whose tools ride the ceiling without local
		// Ask. The 2026-10-22 Main/Worker defaults extend setup Ask to every
		// ordinary role. As with every ceiling entry, this grants the tool to
		// nobody by itself; the per-agent seeds (ADR090RolePolicyInventory
		// / adr090SparseRolePolicies, the custom constructor in
		// pkg/coreagent/seed.go) decide who holds it and at what level.
		// One commit with allStaticToolNames and the per-agent seeds.
		"environment_setup": "ask",
		// list_mounts (ADR-068 §4) is the READ-ONLY counterpart and is
		// "allow", not "ask". It mutates nothing: it reads back the
		// grant list the operator themself approved and computes a live
		// exists/doesn't-exist status per entry — there is no
		// destructive action for an "ask" to stand in front of, and no
		// information in it the operator did not already decide to
		// give. Putting a human prompt in front of an agent checking
		// which folders it may write to would also, under the
		// strictest-wins global x agent merge
		// (pkg/tools/compositor.go), drag every per-agent "allow" down
		// to "ask" — so an agent could not discover its own grants
		// without interrupting the person who granted them, which is
		// the exact friction ADR-068 §4 exists to remove. As always,
		// raising the ceiling grants the tool to nobody by itself; the
		// per-agent seeds in pkg/coreagent/core.go decide who has it.
		"list_mounts":    "allow",
		"search_web":     "allow",
		"fetch_url":      "allow",
		"send_message":   "allow",
		"answer_request": "allow",
		"send_file":      "allow",
		"find_skills":    "allow",
		// install_skill: "ask" (founder decision 2026-11-03) — a person
		// approves each install. Installs whose config already persisted
		// "allow" keep it: Reconcile adds missing keys only and never
		// overwrites an operator-set value (Hard Constraint #6).
		"install_skill":  "ask",
		"delegate":       "allow",
		"message_parent": "allow",
		// AskUserQuestion (askuserquestion-tool-spec v3, ADR-074 D4b):
		// the owner-session structured clarification card. Ceiling
		// "allow" — asking the user is the safety-increasing
		// direction, and an approval gate on asking a question would
		// be absurd (spec US-7 S1: never "harden" this into an
		// ask-gate). Per-agent seeds decide who holds it: every
		// human-facing agent allow; Judge/PlanSupervisor explicit deny
		// via their denyAllThenOverride stamps.
		"AskUserQuestion": "allow",
		// show_to_user (chat-links spec, founder Q1): ceiling "allow". It
		// only opens a viewer on a file the agent can already read, in its
		// own workspace, rate-limited. Main agents allow and workers deny
		// through pkg/coreagent/seed.go; Omnipus does not hold it (D-F2).
		"show_to_user": "allow",
		// set_goal (ADR-088 D2, work-first-goal-flow-spec FR-004): the
		// validated write-path over the goal record. Ceiling "allow"
		// for the same reason AskUserQuestion's is — writing your own
		// session's goal record is the safety-increasing direction
		// (it can only ever register/replace THIS session's own
		// record, gated shut for a delegated sub-turn or a goalless
		// session by the tool's own scope preconditions, never by
		// policy) — and per-agent seeds decide who holds it: every
		// human-facing agent allow (mirroring AskUserQuestion's own
		// seed), Judge/PlanSupervisor explicit deny via their
		// denyAllThenOverride stamps, Worker explicit deny via
		// adr090SparseRolePolicies (see pkg/coreagent/core.go).
		"set_goal": "allow",
		// goal_claim (ADR-084 D12, JUDGE-FR-089, C-70): the tool-call
		// claim channel. Ceiling "allow" for the same reason
		// set_goal's is directly above — it reports the CALLING
		// session's own completion only, gated shut for a goalless
		// session, and for a delegated sub-turn that is not a task's
		// own run, by the tool's own scope preconditions, never by
		// policy. A native task run finishes ONLY through an upheld
		// goal_claim (ADR-084 §11, issue #710), so every agent a task
		// can be assigned to must hold it. Per-agent seeds decide who
		// holds it: every human-facing agent and the Worker allow
		// (the Worker explicitly, via adr090SparseRolePolicies — unlike its
		// set_goal deny), Judge/PlanSupervisor explicit deny via their
		// denyAllThenOverride stamps (see pkg/coreagent/core.go).
		"goal_claim":          "allow",
		"list_tasks":          "allow",
		"create_task":         "allow",
		"update_task":         "allow",
		"delete_task":         "ask", // irreversible delete
		"list_agents":         "allow",
		"remember":            "allow",
		"recall_memory":       "allow",
		"run_retrospective":   "allow",
		"recall_conversation": "allow",
		"serve_web":           "allow",
		"set_todos":           "allow",
		"read_inbox":          "allow",
		"search_email":        "allow",
		"read_message":        "allow",
		// Sending mail asks at the ceiling as well as in the Main/Worker
		// seeds (founder ruling, 2026-10-22); reading and drafting do not.
		"send_email": "ask",
		"reply":      "ask",
		// create_email_draft (email-mail-view-spec §2.7 point 1): the
		// Drafts-only write path — it can never send — so the ceiling ships
		// allow. The D19 configure-time fill (§2.7 point 2) writes the
		// per-tool ask/allow values only where the agent has no explicit
		// entry.
		"create_email_draft": "allow",
		// Received attachments can be listed, read and downloaded without
		// a policy approval (founder ruling, 2026-10-22). Downloads retain
		// their normal workspace-path checks; there is no special approval
		// path or fallback. ReconcileToolPolicyCeiling adds missing entries
		// only and never overwrites an operator's saved value.
		"list_email_attachments":    "allow",
		"read_email_attachment":     "allow",
		"download_email_attachment": "allow",
		"ToolSearch":                "allow",
		// Skill (ADR-072 D1): the on-demand skill load/search tool —
		// the same structural-floor reasoning as ToolSearch above
		// applies one layer up for skills. Raising the ceiling grants
		// nobody by itself; the per-agent seeds in
		// pkg/coreagent/core.go decide who has it (every seeded agent,
		// mirroring ToolSearch's own seed).
		"Skill": "allow",
	}
}

// defaultToolPoliciesBrowser is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesBrowser() map[string]string {
	return map[string]string{
		// --- Browser automation tools ---
		"browser_navigate":   "allow",
		"browser_click":      "allow",
		"browser_type":       "allow",
		"browser_screenshot": "allow",
		"browser_get_text":   "allow",
		"browser_wait":       "allow",
		"browser_evaluate":   "allow",
		// ADR-041 D3 — tab-management tools.
		"browser_list_tabs":  "allow",
		"browser_switch_tab": "allow",
		"browser_close_tab":  "allow",
		"browser_open_tab":   "allow",
		// ADR-075 D2 — the interaction verbs and the accessibility
		// snapshot. This is the global ceiling. Main/Worker creation defaults
		// and all ordinary built-in roles allow these tools (2026-10-22).
		// See ADR090RolePolicyInventory; hidden system roles stay narrower.
		//
		// These entries and the per-agent maps are ONE COMMIT with
		// allStaticToolNames — see that literal's comment for why
		// "before" is not a safe order either.
		"browser_select_option": "allow",
		"browser_press_key":     "allow",
		"browser_hover":         "allow",
		"browser_snapshot":      "allow",
		// ADR-075 D2 FR-035 — the dialog recovery verb. Ceiling, not
		// a grant, exactly like the four above it: it closes coverage
		// for every agent while the per-agent seeds decide who holds
		// it. Allow rather than ask, because a tool that un-wedges a
		// blocked tab is useless if reaching it needs an approval the
		// wedged turn may have nobody to ask for.
		"browser_handle_dialog": "allow",
		// FR-021 — ask, like browser_login below; every other browser
		// verb is allow.
		// Attaching a host file to a page on the operator's signed-in
		// session is the one browser action that moves their data
		// outward, so it is consent-gated at the ceiling as well as per agent.
		// Main/Worker defaults and ordinary built-in roles use Ask.
		"browser_upload_file": "ask",
		// browser_handover (ADR-085 BROWSER-FR-051, C-70): allow.
		// This is a decision, not an inheritance — the browser
		// family is NOT uniform (browser_upload_file above is
		// "ask") — because asking a person to do a step is the
		// conservative direction: the tool takes nothing and changes
		// no page, and an "ask" on it would put an approval card
		// before the request itself. Main/Worker defaults and
		// every ordinary built-in role allow browser_handover (2026-10-22).
		"browser_handover": "allow",
		// browser_login — ask: it signs the agent in with a stored website
		// login. browser_steps — allow: it grants nothing by itself, since
		// each step follows its own tool's permission.
		"browser_login": "ask",
		"browser_steps": "allow",
	}
}

// defaultToolPoliciesSysagent is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesSysagent() map[string]string {
	return map[string]string{
		// --- Sysagent management tools ---
		"create_workspace": "allow",
		"update_workspace": "ask", // changes a workspace's shared settings
		"delete_workspace": "ask", // irreversible delete
		"list_workspaces":  "allow",
		"get_workspace":    "allow",
		// omnipus-system-agent FR-020: provider, connector, channel, skill and
		// agent removals/changes on this list ship "ask" — Omnipus confirms the
		// whole plan once with Go, and each of these still raises its own
		// approval after Go (FR-027). Main/Worker seeds deny administration
		// except skill authoring, which now ships Ask (2026-10-22).
		"configure_provider": "ask",
		"list_providers":     "allow",
		"test_provider":      "allow",
		"list_models":        "allow",
		"run_doctor":         "allow",
		"get_usage":          "allow",
		// FR-020: adding a connector asks (see configure_provider above); an
		// operator-set global Deny remains authoritative under strictest-wins.
		"add_mcp_server": "ask",
		// remove_mcp_server stays "ask", deliberately asymmetric: removing
		// a server narrows capability rather than widening it, destroys no
		// data, and is recoverable by re-adding the entry. The server name
		// the modal shows IS the whole decision surface for a removal,
		// unlike an add, where the decision surface is a command line.
		"remove_mcp_server": "ask",
		// list_mcp_servers is read-only and reports name/transport/enabled/
		// command/url only — never args or env — so it leaks no credential.
		"list_mcp_servers": "allow",
		// Skills spec r15 §10: the one skill-change tool asks on a fresh
		// install (Reconcile never overwrites an operator value); Omnipus
		// rides this ceiling without a local entry. get_skill, the read of
		// one skill, is allowed everywhere. create_skill and remove_skill
		// are retired (tools.RetiredToolNames).
		"edit_skill":        "ask",
		"get_skill":         "allow",
		"list_skills":       "allow",
		"enable_channel":    "ask",   // FR-020
		"configure_channel": "ask",   // FR-020
		"disable_channel":   "allow", // reversible, not a delete
		"list_channels":     "allow",
		"test_channel":      "allow",
		"get_config":        "allow",
		"set_config":        "ask", // changes operator settings
		"get_agent":         "allow",
		"create_agent":      "ask", // adds an agent to the workspace
		"update_agent":      "ask", // changes another agent's setup
		"delete_agent":      "ask", // FR-020
		// omnipus-system-agent FR-021 / §6.5: connections, permission changes
		// and secret removal/selection ship ask;
		// asking for, listing and reading secrets, mailboxes and own
		// conversations is allowed (each is also explicitly denied per agent
		// wherever §6.5 says so).
		"connect_channel": "ask",
		// channels-spec-r8 FR-032: the outbound-list writer ships ask and is
		// always-ask besides (FR-036: God Mode never lifts it).
		"set_channel_outbound":  "ask",
		"connect_mailbox":       "ask",
		"set_agent_permissions": "ask",
		"remove_secret":         "ask",
		"select_secret_version": "ask",
		"request_secret":        "allow",
		"list_secrets":          "allow",
		"read_conversation":     "allow",
		"list_mailboxes":        "allow",
	}
}

// defaultToolPoliciesPlanning is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesPlanning() map[string]string {
	return map[string]string{
		// --- ADR-052 (autonomous agent plan execution) planning/
		// verifier tools --- Ceiling is "allow" for the three
		// plan-execution tools — never absent, never deny.
		//
		// It was seeded "ask" (the spec's literal FR-005/FR-027/DS-6
		// Test-2 seed matrix value) until 2026-07-28, when that turned
		// out to be the THIRD instance of the same landed defect the
		// inspect_session note below and the ADR-055 note further down
		// each record: the runtime global x agent merge is
		// strictest-wins, deny > ask > allow, applied whenever BOTH
		// sides have an entry
		// (pkg/tools/compositor.go:resolveEffectivePolicyWith). An
		// "ask" ceiling here therefore OVERRULED Jim's own seeded
		// "allow" (pkg/coreagent/core.go's IDJim case) and resolved
		// "ask" for him too — making FR-005/R2-06's "Jim is the ONLY
		// seeded agent granted unprompted plan-execution" dead on
		// every install, in a build where the seed data still read
		// exactly as the spec required.
		//
		// Observed cost before the fix: a 300 s stall per call.
		// run_task raised an approval nobody was there to answer, the
		// turn blocked on the default timeout in
		// pkg/gateway/approvals.go, and the tool never executed at all.
		//
		// Current role policies are defined by ADR090RolePolicyInventory and
		// systemAgentSeed; the ceiling alone is not a per-role grant. Ordinary
		// roles persist sparse differences from the ceiling.
		//
		// Regression coverage:
		// pkg/coreagent/tool_policy_effective_resolution_test.go
		// resolves the seeds end-to-end through the real resolver
		// (tools.ResolveEffectivePolicy), so a future ceiling
		// tightening that silently overrules a seeded per-agent
		// "allow" — for these three tools OR any other, see that
		// file's bug-class test — fails the build rather than
		// shipping.
		// inspect_session needs an Allow ceiling so a permitted agent is
		// not silently tightened under strictest-wins. The Main/Worker
		// core now includes its Allow policy (2026-10-22), as does the
		// Judge's separate seed. Policy permission does not bypass the
		// engine-set verifier-session scope lock
		// (tools.VerifierSessionScopeAllows); a turn without that scope
		// is refused regardless of its stored policy.
		"create_plan":     "allow",
		"execute_plan":    "allow",
		"update_plan":     "allow",
		"run_task":        "allow",
		"inspect_session": "allow",
		// r17 §7.9/§16 D-7: the read-back tools. Every ordinary agent may
		// read the tasks, plans and goals the visibility rule (§7.8) shows
		// it; the hidden system roles are denied by their own seeds.
		"get_task": "allow",
		"get_plan": "allow",
		"get_goal": "allow",
	}
}

// defaultToolPoliciesSupervision is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesSupervision() map[string]string {
	return map[string]string{
		// --- ADR-055 (PlanSupervisor) supervision/containment ---
		// Both ceilings are "allow". Two independent reasons, both
		// recorded because either alone breaks the feature:
		//
		// 1. plan_correct: an "ask" or "deny" ceiling would OVERRULE
		//    PlanSupervisor's own seeded "allow" under the
		//    strictest-wins global x agent merge
		//    (pkg/tools/compositor.go:resolveEffectivePolicyWith) and
		//    the correction loop would be dead on every install —
		//    exactly the landed defect the inspect_session note above
		//    describes, on the very next tool. Raising the ceiling
		//    grants the tool to nobody by itself. Main-agent defaults now
		//    include Allow (2026-10-22); Worker defaults deny it, and hidden
		//    roles retain their separate policies. These grants do not
		//    bypass the engine's exact-identity gate on the correction path.
		//
		// 2. stop_plan: an "ask" ceiling would silently defeat the
		//    FR-006b seeding rule. pkg/coreagent seeds stop_plan
		//    alongside execute_plan at the same per-agent value, so
		//    Jim gets "allow" — and an "ask" ceiling here would merge
		//    that back down to "ask", making the plan owner stopping
		//    their OWN plan depend on a human answering a prompt.
		//    (Until 2026-07-28 execute_plan's own ceiling was "ask"
		//    and this note cited that asymmetry as deliberate; it was
		//    in fact the same defect, and execute_plan's ceiling has
		//    since been raised to "allow" too — see the ADR-052 note
		//    above. The reasoning for stop_plan is unchanged and was
		//    always correct; only the contrast it drew is gone.)
		"plan_correct": "allow",
		"stop_plan":    "allow",
	}
}

// defaultToolPoliciesJobs is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesJobs() map[string]string {
	return map[string]string{
		// --- ADR-056 (list_jobs) background-job roster ---
		// "allow", for three reasons, the third of which is the one
		// that would actually break something:
		//
		// 1. It mutates nothing. list_jobs is strictly read-only, is
		//    fail-closed on an unresolvable caller identity (it refuses
		//    rather than returning the whole installation's roster),
		//    scopes every row to the calling principal, and bounds its
		//    own output. There is no destructive action for an "ask" to
		//    stand in front of.
		// 2. An "ask" ceiling would put a human prompt in front of an
		//    agent reading its OWN work roster, on every call — the
		//    highest-frequency, lowest-consequence call in the planning
		//    surface.
		// 3. Under the strictest-wins global x agent merge
		//    (pkg/tools/compositor.go:resolveEffectivePolicyWith) an
		//    "ask" ceiling would drag every per-agent "allow" down to
		//    "ask" — including Jim's. Jim's stop_plan resolves "allow"
		//    precisely so a runaway plan can be contained with no human
		//    in the loop, and stop_plan takes a PLAN ID. Gating the one
		//    tool that produces that id behind a prompt hands the human
		//    dependency straight back and makes the asymmetric stop_plan
		//    ceiling directly above pointless. Same defect shape as
		//    inspect_session and plan_correct, third time.
		//
		// Raising the ceiling grants the tool to nobody who carries an
		// entry of their own: Jim is the only built-in role with list_jobs
		// Allow by default; every other built-in role denies it. The global
		// Allow ceiling permits that role-specific grant.
		"list_jobs": "allow",
	}
}

// defaultToolPoliciesKnowledge is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesKnowledge() map[string]string {
	return map[string]string{
		// --- ADR-068 D15.3 (FR-070) knowledge-base tools ---
		// All six seeded "allow" at the ceiling, read tier and the
		// three writes alike — superseding ADR-067 D17's nine (see
		// pkg/coreagent/core.go's allStaticToolNames for the
		// retirement).
		//
		// CEILING vs GRANT — the one thing to get right about this
		// whole map. An "allow" here is a CEILING for an agent that
		// carries its own entry for the same tool: the runtime merge
		// is strictest-wins, so the agent's value wins whenever it is
		// stricter. For an agent that carries NO entry it is a
		// GRANT — pkg/tools/compositor.go's
		// resolveEffectivePolicyWith reads `case a == "": return g`,
		// so silence on the agent side resolves to the global value,
		// not to a denial. All seven ordinary roles can read knowledge.
		// Mia, Jim and General Purpose have Ask for writes; other ordinary
		// roles deny writes. Jim has no bash permission. See
		// ADR090RolePolicyInventory for the current matrix.
		//
		// Historically, fully enumerated seeds only ran on a FRESH install, so on an
		// UPGRADE every agent that predated these six names had no
		// entry for them and silently resolved this "allow" — the
		// delegation-only subagents included. Note that
		// ValidateToolPolicyCoverage does NOT catch that: it counts a
		// global entry as coverage (deliberately — the Worker's sparse
		// seed depends on exactly that inheritance), so it reports no
		// gap and RepairIncompleteToolPolicyCoverage is handed nothing
		// to repair. What closes it is
		// pkg/coreagent/tool_policy_catalog_drift.go's
		// backfillToolPolicyCatalogDrift, which runs at the end of
		// SeedConfig on every boot and writes each pre-existing agent
		// the explicit entry its own seed states (or, for an
		// operator-created agent, the deny baseline). Adding a tool
		// here without a matching per-agent posture in coreAgentSeed
		// therefore grants it, on upgrade, to every agent the seed
		// leaves silent.
		//
		// An "ask" ceiling on the write three (knowledge_edit,
		// knowledge_restructure, knowledge_configure) would be the
		// same landed defect recorded four times above
		// (inspect_session, the ADR-052 three, plan_correct/
		// stop_plan, list_jobs): the runtime global x agent merge is
		// strictest-wins (pkg/tools/compositor.go:
		// resolveEffectivePolicyWith), so a stricter ceiling here
		// would drag Jim's deliberately-seeded "allow" back down to
		// "ask" and make his one intentional exception (argued in
		// his own coreAgentSeed case: he already holds unprompted
		// bash, so an ask-gate on these three would gate nothing
		// real for him) dead on every install while the seed data
		// still read exactly as intended.
		//
		// The real containment for these tools is not the ceiling:
		// it is the per-agent seed, the workspace-mount scoping the
		// read tier enforces itself, and the per-mutation audit
		// event (ADR-068's FR-090, carried forward from ADR-067
		// D19).
		// Read tier.
		"knowledge_describe": "allow",
		"knowledge_find":     "allow",
		"knowledge_read":     "allow",
		// knowledge_list (KB-2a, defect-list-knowledge-base-ux-
		// 2026-09-08.md, founder-ratified 2026-09-08) — also read
		// tier: which knowledge bases this agent can reach. Same
		// ceiling posture as the other three read tools, for the
		// same reason (touches nothing outside what it reports).
		"knowledge_list": "allow",
		// Writes.
		"knowledge_edit":        "allow",
		"knowledge_restructure": "allow",
		"knowledge_configure":   "allow",
		// knowledge_base_create (KB-1, same defect list) — makes a
		// NEW knowledge base in the workspace's own Library. Ceiling
		// "allow" for the same reason as the write three above: the
		// real containment is the per-agent seed (Mia, Jim and General Purpose
		// Ask; other ordinary roles Deny) plus the FR-090 audit record.
		"knowledge_base_create": "allow",
	}
}

// defaultToolPoliciesGrep is one family of the seeded global tool-policy ceiling
// (sandbox.tool_policies). Merged by defaultToolPolicyCeiling in banner order.
func defaultToolPoliciesGrep() map[string]string {
	return map[string]string{
		// --- grep (ADR-081 D11, FR-009 — founder ruling) ---
		// Ceiling "allow": grep is a read-only, no-write, recursive
		// file-name/content search confined to the CALLING agent's
		// own workspace root and mounts only (FR-020) — never a
		// cross-workspace scope, never a mutation. The founder
		// ruling (unified-search-and-grep-spec.md MV-8) requires an
		// EXPLICIT "allow" for every seeded agent tier
		// (pkg/coreagent/core.go: Mia/Jim/Omnipus, the Worker, the
		// specialist tier, every system agent), so unlike most
		// entries in this map the ceiling is not a real gate for
		// anyone in the shipped roster — it exists so a name absent
		// from a future custom agent's own map still resolves
		// "allow" rather than falling through to a silent runtime
		// default (Constraint #6), exactly like every other ceiling
		// entry here.
		"grep": "allow",
	}
}

// DefaultToolPolicyCeiling is the exported accessor for defaultToolPolicyCeiling,
// so a test outside this package (e.g. the ADR-092 D9 drift guard,
// pkg/gateway/auto_approve_classification_test.go §6 check 3) can assert that
// every key in the global policy ceiling has an explicit Auto-approve
// classification entry, without duplicating the seeded family maps.
func DefaultToolPolicyCeiling() map[string]string {
	return defaultToolPolicyCeiling()
}

// defaultToolPolicyCeiling assembles the seeded global tool-policy ceiling from its
// per-family maps. Keys never overlap (the original single literal would not have
// compiled with a duplicate key), so order only affects nothing.
func defaultToolPolicyCeiling() map[string]string {
	out := map[string]string{}
	for _, part := range []map[string]string{
		defaultToolPoliciesGeneral(),
		defaultToolPoliciesBrowser(),
		defaultToolPoliciesSysagent(),
		defaultToolPoliciesPlanning(),
		defaultToolPoliciesSupervision(),
		defaultToolPoliciesJobs(),
		defaultToolPoliciesKnowledge(),
		defaultToolPoliciesGrep(),
	} {
		for k, v := range part {
			out[k] = v
		}
	}
	return out
}

// defaultSandboxConfig is the seeded default for Config.Sandbox.
func defaultSandboxConfig() OmnipusSandboxConfig {
	return OmnipusSandboxConfig{
		// SEC-15/SEC-17: the structured security audit log is ON by
		// default (founder decision, 2026-09-11) so a new install records
		// who changed what from its first minute. Until this seed existed
		// the field had no entry here at all, so it defaulted to the bool
		// zero value — audit off — and a freshly onboarded instance, which
		// has no "sandbox" block in config.json, recorded no REST mutation
		// of any kind for the life of the process.
		//
		// Like every other value in this literal, this is install-time
		// DATA an operator can edit in their own config.json, not a
		// fallback branch in the binary: loadConfig unmarshals the
		// operator's JSON over DefaultConfig(), so an explicit
		// `"audit_log": false` wins, and a config.json predating this seed
		// (no `audit_log` key) picks the default up on its next load.
		// The full reasoning, including why the field carries no
		// `omitempty`, is on the field itself in sandbox.go.
		AuditLog: true,
		// Provenance: this true came from the seed, not from anybody's
		// config.json. loadConfig clears it whenever the key IS present.
		// See the field's doc comment on sandbox.go for why the polarity
		// is "from default" rather than "explicit".
		AuditLogFromDefault: true,

		// browser_evaluate is ON by default (ADR D1.9b ruling 2). It is a
		// standard browser capability, and gating it behind a config flag
		// an operator had to discover meant the tool was registered,
		// advertised to the model, allowed by policy — and then refused at
		// execution with a message about a setting nobody had heard of.
		//
		// This is a SEED, i.e. install-time DATA an operator can edit in
		// their own config.json, not a fallback branch in the binary. Which
		// agents may call the tool is answered separately by tool policy;
		// this is the runtime kill switch.
		BrowserEvaluateEnabled: boolPtr(true),

		// Read+execute-only toolchain directories. Seeded as install-time
		// DATA (an operator can edit or empty it in config.json), not a
		// fallback branch in the binary. loadConfig unmarshals the
		// operator's JSON over DefaultConfig(), so this seed reaches
		// EXISTING installs whose config.json predates the key, and is
		// fully replaced — including to empty — when the key is present.
		AllowedExecPaths: DefaultAllowedExecPaths(),

		// ADR-062: reads and program execution are OPEN by default; writes
		// are confined exactly as before, and Omnipus's own secrets
		// (master.key, credentials.json, config.json, cli.token, entities/)
		// stay unreachable to sandboxed children on both macOS and Linux.
		//
		// This is the default for EVERY install, upgrading ones included
		// (operator decision, 2026-08-12). loadConfig unmarshals the
		// operator's JSON over DefaultConfig(), so a config.json with no
		// filesystem_model key picks this up on the next boot — a real
		// posture change on upgrade, and an intended one. The confined model
		// does not work in practice: the set of paths a working toolchain
		// reads cannot be enumerated in advance, so leaving existing installs
		// on it means the bug stays unfixed for precisely the people already
		// running the product. Ships with a release note.
		//
		// An operator who wants the old behaviour sets
		// filesystem_model: "confined" explicitly, and that choice is
		// honoured — the seed is data, never a fallback branch.
		FilesystemModel: string(FilesystemModelOpen),
		// Seeded, fully-enumerated GLOBAL CEILING for a fresh install: every
		// static builtin tool defaults to "allow" except irreversible
		// delete_*/remove_* actions, which ask for confirmation. This is a
		// ceiling, not a grant — the runtime filter resolves global x agent
		// as most-restrictive-wins (pkg/agent/instance.go:agentToolsCfgToPolicy;
		// "a global deny always blocks"), so a global "allow" here can never
		// loosen an agent's own, independently-seeded policy
		// (pkg/coreagent/core.go's per-agent tools.builtin.policies, which
		// stays deny-by-default least-privilege per role). An operator/agent
		// policy MAY be set stricter than this ceiling (e.g. deny a delete_*
		// tool this map asks for) but never looser (e.g. allow one) — matching
		// the same one-line rule config.ValidateToolPolicyCoverage enforces
		// structurally: no default-policy fallback, only explicit, literal
		// entries (CLAUDE.md hard constraint 6). This map is a genuine
		// configuration value, not resolution-code logic — visible in
		// config.json's sandbox.tool_policies and editable at any time via
		// Settings -> Security -> Tool Policies or PUT /api/v1/security/tool-policies,
		// exactly like any operator-set entry.
		//
		// Every entry below mirrors pkg/coreagent/core.go's allStaticToolNames
		// literal-for-literal (the full static catalog; the pkg/gateway
		// catalog-sync test is authoritative for the count, not this comment) —
		// pkg/config cannot import pkg/coreagent (coreagent already imports
		// config, so the reverse would cycle), so this list is a second,
		// independent hardcoded literal. A drift between the two is caught
		// loudly at boot by the same coverage validator, not silently ignored.
		ToolPolicies: defaultToolPolicyCeiling(),

		// AutoApprove ships true (founder decision, 2026-09-23, ADR-092 D1):
		// paired with the "bash": "ask" ceiling seed above, a fresh install
		// resolves to Auto mode — safe commands the kernel sandbox can
		// confine run without a prompt; anything that would leave the
		// sandbox, reach the network, or touch a secret still asks. See
		// AutoApprove's own doc comment on sandbox.go for the tighten-only
		// override chain and the write-authorization requirement.
		AutoApprove: true,
	}
}

// defaultToolsConfig is the seeded default for Config.Tools.
func defaultToolsConfig() ToolsConfig {
	return ToolsConfig{
		FilterSensitiveData: true,
		FilterMinLength:     8,
		RunInWorkspace: RunInWorkspaceConfig{
			WarmupTimeoutSeconds: 60,
		},
		MediaCleanup: MediaCleanupConfig{
			ToolConfig: ToolConfig{
				Enabled: true,
			},
			MaxAge:   30,
			Interval: 5,
		},
		Web: WebToolsConfig{
			// ADR-096: a fresh install ships PRE-MIGRATED — duckduckgo is
			// the live provider today, so default_provider/fallback are
			// seeded, and the marker tells MigrateWebSearchRoles a fresh
			// install never needs the migration. The timestamp is when the
			// defaults were generated, not a config-load event.
			DefaultProvider:  "duckduckgo",
			FallbackProvider: "none",
			RolesMigratedAt:  time.Now().UTC().Format(time.RFC3339),
			Exa: ExaConfig{
				Enabled:    false,
				MaxResults: 5,
			},
			ToolConfig: ToolConfig{
				Enabled: true,
			},
			PreferNative:    true,
			Proxy:           "",
			FetchLimitBytes: 10 * 1024 * 1024, // 10MB by default
			Format:          "plaintext",
			Brave: BraveConfig{
				Enabled:    false,
				MaxResults: 5,
			},
			Tavily: TavilyConfig{
				Enabled: false,
				// ADR-096 D12: shipped default is Tavily's cheapest tier.
				// An EXISTING install inherits "advanced" instead, via the
				// roles migration, because TavilySearchProvider hardcodes
				// advanced today and the migration must not raise or lower
				// anyone's bill.
				SearchDepth: "basic",
				MaxResults:  5,
			},
			DuckDuckGo: DuckDuckGoConfig{
				Enabled:    true,
				MaxResults: 5,
			},
			Perplexity: PerplexityConfig{
				Enabled:    false,
				MaxResults: 5,
			},
			GLMSearch: GLMSearchConfig{
				Enabled: false,
				BaseURL: "https://open.bigmodel.cn/api/paas/v4/web_search",
				// ADR-096 D12: medium is what GLMSearchProvider hardcodes
				// today; recording it changes nothing for anyone until the
				// operator edits it.
				ContentSize:  "medium",
				SearchEngine: "search_std",
				MaxResults:   5,
			},
			BaiduSearch: BaiduSearchConfig{
				Enabled:    false,
				BaseURL:    "https://qianfan.baidubce.com/v2/ai_search/web_search",
				MaxResults: 10,
			},
		},
		Cron: CronToolsConfig{
			ToolConfig: ToolConfig{
				Enabled: true,
			},
			ExecTimeoutMinutes: 5,
			AllowCommand:       true,
		},
		Exec: ExecConfig{
			ToolConfig: ToolConfig{
				Enabled: true,
			},
		},
		// Browser automation is a standard built-in tool — enabled by default
		// like exec/web/cron. Headless on by default for server use.
		// browser_evaluate is seeded ON via sandbox.browser_evaluate_enabled
		// (the single switch; the former tools.browser.evaluate_enabled twin
		// is deleted) and gated per agent by tool policy.
		Browser: BrowserToolConfig{
			ToolConfig: ToolConfig{
				Enabled: true,
			},
			Headless: true,
			// ADR-038: the live interactive browser panel and take-control
			// are both on by default — operators can disable either via
			// config (LiveViewEnabled=false drops the second listener
			// entirely; TakeControlEnabled=false keeps it watch-only).
			LiveViewEnabled:    true,
			TakeControlEnabled: true,
			// ADR-047: WebRTC media (audio+video) is on by default as a
			// progressive enhancement over the always-on JPEG fallback;
			// operators can disable it (WebRTCEnabled=false) to force
			// every viewer onto the JPEG tier. Google's public STUN
			// server is the default so ICE works out of the box; set
			// WebRTCStunServer="" for host-candidates-only.
			WebRTCEnabled:    true,
			WebRTCStunServer: "stun:stun.l.google.com:19302",
			// ADR-052 D2: default false — operators keep $PATH Chrome as the
			// winning source by default (operator autonomy preserved), BUT
			// ONLY when they have also opted into TrustPathChrome (the
			// SEC-ADR052-002 toggle below). With TrustPathChrome=false
			// (the default), $PATH Chrome is recorded but refused — see
			// BrowserToolConfig.PreferPackaged's doc comment for the full
			// interaction. Fleets that want the pinned package Chrome to
			// outrank $PATH for reproducibility flip BOTH fields to true
			// (post-onboarding, in config.json).
			PreferPackaged: false,
			// ADR-052 SEC-ADR052-002: default false — the resolver records a
			// $PATH Chrome but refuses to launch it (falls through to the
			// package Chrome + emits WARN-BROWSER-007). Operators with a
			// deliberate custom Chrome opt in with true.
			TrustPathChrome: false,
			// Launch the shared Chrome during boot rather than on the
			// first browser tool call. Default TRUE: the lazy cold start
			// is expensive (ADR-042: ~30-60s on a fresh install) and
			// lands on a user-facing interaction, including the WebRTC
			// offer path where it must fit inside the browser
			// WebSocket's 60s read deadline. Best-effort — a warm-up
			// failure is logged and the lazy path still works.
			WarmAtBoot: true,
			// Warm the first TAB too, not just the Chrome process. Default
			// TRUE and cheap: a warmed Chrome with zero renderers still made
			// the first panel open build a browsing context + tab on demand
			// (measured 1.0-2.2s of a ~9.5s first open). A tab parked on the
			// static start page costs one idle renderer.
			WarmTabAtBoot: true,
			// Warm the WebRTC capture pipeline as well. Default TRUE: the
			// encoder page + ingest + negotiation are the largest remaining
			// share of a first open (1.7-6.7s measured) and the part that
			// fails first under load. Unlike the tab, this one costs
			// continuous CPU, so it stops itself after WarmCaptureIdleSec
			// with no viewer — see WarmCaptureAtBoot's doc comment.
			WarmCaptureAtBoot: true,
			// Conservative: 5 minutes covers "restart, then open the panel"
			// without leaving an unattended host encoding video forever.
			WarmCaptureIdleSec: 300,
		},
		Skills: SkillsToolsConfig{
			ToolConfig: ToolConfig{
				Enabled: true,
			},
			Marketplaces: []MarketplaceConfig{
				{
					Name:    "clawhub",
					Type:    MarketplaceTypeClawHub,
					Enabled: true,
					BaseURL: "https://clawhub.ai",
				},
			},
			MaxConcurrentSearches: 2,
			SearchCache: SearchCacheConfig{
				MaxSize:    50,
				TTLSeconds: 300,
			},
		},
		SendFile: ToolConfig{
			Enabled: true,
		},
		MCP: MCPConfig{
			ToolConfig: ToolConfig{
				Enabled: false,
			},
			Discovery: ToolDiscoveryConfig{
				Enabled:          false,
				TTL:              5,
				MaxSearchResults: 5,
				UseBM25:          true,
				UseRegex:         false,
			},
			Servers: map[string]MCPServerConfig{},
		},
		AppendFile: ToolConfig{
			Enabled: true,
		},
		EditFile: ToolConfig{
			Enabled: true,
		},
		FindSkills: ToolConfig{
			Enabled: true,
		},
		InstallSkill: ToolConfig{
			Enabled: true,
		},
		ListDir: ToolConfig{
			Enabled: true,
		},
		Message: ToolConfig{
			Enabled: true,
		},
		ReadFile: ReadFileToolConfig{
			Enabled:         true,
			MaxReadFileSize: 64 * 1024, // 64KB
		},
		WebFetch: ToolConfig{
			Enabled: true,
		},
		WriteFile: ToolConfig{
			Enabled: true,
		},
		TaskList: ToolConfig{
			Enabled: true,
		},
		TaskCreate: ToolConfig{
			Enabled: true,
		},
		TaskUpdate: ToolConfig{
			Enabled: true,
		},
	}
}

// defaultProviders is the seeded default for Config.Providers.
// DefaultProviderRows returns the provider rows a file without a providers
// key loads with (the in-memory defaults). configure_provider writes them,
// with its one change, to such a file (Skills & Tools C-19 "Defaults are
// written only by the operation that changes them").
func DefaultProviderRows() []*ModelConfig { return defaultProviders() }

func defaultProviders() []*ModelConfig {
	return []*ModelConfig{
		// Z.ai (GLM) — https://z.ai/manage-apikey/apikey-list
		{Provider: "zai", Model: "glm-4.5"},

		// OpenAI — https://platform.openai.com/api-keys
		{Provider: "openai", Model: "gpt-4.1"},

		// Anthropic Claude — https://console.anthropic.com/settings/keys
		{Provider: "anthropic", Model: "claude-sonnet-4-5"},

		// DeepSeek — https://platform.deepseek.com/
		{Provider: "deepseek", Model: "deepseek-chat"},

		// Google Gemini — https://ai.google.dev/
		{Provider: "google", Model: "gemini-2.5-flash"},

		// Alibaba Qwen (DashScope) — https://dashscope.console.aliyun.com/apiKey
		{Provider: "alibaba", Model: "qwen-flash"},

		// Moonshot (Kimi) — https://platform.moonshot.ai/console/api-keys
		{Provider: "moonshotai", Model: "kimi-k2-thinking"},

		// Groq — https://console.groq.com/keys
		{Provider: "groq", Model: "llama-3.1-8b-instant"},

		// OpenRouter — https://openrouter.ai/keys
		{Provider: "openrouter", Model: "~anthropic/claude-sonnet-latest"},

		// NVIDIA — https://build.nvidia.com/
		{Provider: "nvidia", Model: "deepseek-ai/deepseek-v4-flash"},

		// Cerebras — https://inference.cerebras.ai/
		{Provider: "cerebras", Model: "gpt-oss-120b"},

		// Vivgrid — https://vivgrid.com
		{Provider: "vivgrid", Model: "deepseek-v3.2"},

		// Volcengine (火山引擎) — https://console.volcengine.com/ark
		{Provider: "volcengine", Model: "doubao-seed-2-0-pro-260215"},

		// ShengsuanYun (神算云)
		{Provider: "shengsuanyun", Model: "deepseek/deepseek-v4-pro"},

		// Mistral AI — https://console.mistral.ai/api-keys
		{Provider: "mistral", Model: "devstral-latest"},

		// Avian — https://avian.io
		{Provider: "avian", Model: "deepseek/deepseek-v4-pro"},

		// MiniMax — https://api.minimax.io/ (Anthropic Messages wire format)
		{Provider: "minimax", Model: "MiniMax-M2.5"},

		// LongCat — https://longcat.chat/platform
		{Provider: "longcat", Model: "LongCat-2.0"},

		// ModelScope (魔搭社区) — https://modelscope.cn/my/tokens
		{Provider: "modelscope", Model: "Qwen/Qwen3-235B-A22B-Instruct-2507"},

		// Ollama (local). A local runtime serves whatever the operator
		// pulled, so a configured row lists its own models (FR-020,
		// FR-040 rule 2) — a TEMPLATE presumes none.
		{Provider: "ollama", Model: "llama3"},

		// vLLM (local), same rule as Ollama above.
		{Provider: "vllm", Model: "custom-model"},
	}
}

// defaultAgentsConfig is the seeded default for Config.Agents.
func defaultAgentsConfig(workspacePath string) AgentsConfig {
	return AgentsConfig{
		Defaults: AgentDefaults{
			Home:                workspacePath,
			RestrictToWorkspace: true,
			// DefaultModel deliberately left at its zero value (FR-040):
			// onboarding's explicit pick is the only writer on a fresh
			// install.
			MaxTokens:         32768,
			Temperature:       nil, // nil means use provider default
			MaxToolIterations: DefaultMaxToolIterations,
			ToolFeedback: ToolFeedbackConfig{
				Enabled:       false,
				MaxArgsLength: 300,
			},
			SplitOnMarker: false,
		},
	}
}
