// rest_agents.go: Agent roster, read paths, delete, and shared wire/config translation

package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/agentmutation"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/clidetect"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/thirdpartycli"
)

// setAgentModelProvider echoes the agent's explicit primary-model provider (O3
// two-field model) onto the wire response. A nil model or an empty provider
// leaves ag.Provider unset (absent on the wire), signaling default-provider
// resolution. Used by every agent response builder so create/list/get/update all
// round-trip the provider field consistently.
func setAgentModelProvider(ag *gen.Agent, model *config.AgentModelConfig) {
	if model == nil || model.Provider == "" {
		return
	}
	p := model.Provider
	ag.Provider = &p
}

// --- Agents ---

// handleAgentSlotCarveOut serves the static routes that occupy the agentID slot
// of /api/v1/agents/{id}, reporting whether it handled the request:
//   - GET  executor-defaults    — static reference data;
//   - POST executor-preview     — stateless real-command preview
//     (rest_executor_preview.go), body-driven and agent-agnostic: it needs no
//     agent id, so it does not depend on an agent being saved;
//   - POST executor-smoke-test  — runs a bounded, real test prompt through an
//     external-CLI worker (rest_executor_smoketest.go); it spends real tokens
//     and enforces its own rate limit and in-flight cap inline, since it shares
//     this route's registration-time auth wrapping.
//
// They are matched as if they were the {id} value, so they are carved out of
// the agent-ID namespace rather than being sub-resource reservations like
// sessions/runner/tools/mailboxes, which are checked only after agentID has
// been split off and validated. An agent created with one of these literal IDs
// would become unreachable via GET /api/v1/agents/{id}; agent IDs are always
// uuid.New().String(), so the practical risk is low, but do not copy this
// pattern casually for a future static route under /agents/.
func (a *restAPI) handleAgentSlotCarveOut(w http.ResponseWriter, r *http.Request, agentID, subPath string) bool {
	if subPath != "" {
		return false
	}
	var method string
	var serve func()
	switch agentID {
	case "executor-defaults":
		method, serve = http.MethodGet, func() { a.listExecutorDefaults(w) }
	case "executor-preview":
		method, serve = http.MethodPost, func() { a.postAgentsExecutorPreview(w, r) }
	case "executor-smoke-test":
		method, serve = http.MethodPost, func() { a.postAgentsExecutorSmokeTest(w, r) }
	default:
		return false
	}
	if r.Method != method {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	serve()
	return true
}

// agentSubRoute is one allowed sub-path under /api/v1/agents/{id}/.
// methods is the exhaustive Allow list for that sub-resource. A route with
// workspaceSegment set is name + "/" + {workspaceId}; every other route must
// equal name exactly.
type agentSubRoute struct {
	name             string
	workspaceSegment bool
	methods          []string
}

// agentSubRoutes is the explicit list of sub-paths HandleAgents accepts under
// /api/v1/agents/{id}/, taken from contracts/openapi.yaml. Anything else is
// 404. A listed sub-path used with a method not in methods is 405 with an
// Allow header. The bare agent (/api/v1/agents/{id}, no sub-path) is not in
// this list: only it is updated or deleted as a whole.
var agentSubRoutes = []agentSubRoute{
	{name: "sessions", methods: []string{http.MethodGet}},
	{name: "activity-runs", methods: []string{http.MethodGet}},
	{name: "runner/test", methods: []string{http.MethodPost}},
	{name: "tools", methods: []string{http.MethodGet, http.MethodPut}},
	{name: "mailboxes", workspaceSegment: true, methods: []string{http.MethodGet, http.MethodPut, http.MethodDelete}},
	{name: "dependencies", methods: []string{http.MethodGet}},
}

// matchAgentSubRoute returns the allow-list entry for subPath. A
// workspace-segment route matches its bare name and name + "/" + anything, so
// a malformed mailbox address keeps its 400 (see agentMailboxWorkspaceID).
func matchAgentSubRoute(subPath string) (agentSubRoute, bool) {
	for _, route := range agentSubRoutes {
		if subPath == route.name {
			return route, true
		}
		if route.workspaceSegment && strings.HasPrefix(subPath, route.name+"/") {
			return route, true
		}
	}
	return agentSubRoute{}, false
}

// agentMailboxWorkspaceID extracts {workspaceId} from "mailboxes/{workspaceId}".
// A missing or extra segment, or an invalid ID, writes 400 and returns false.
// It runs before the method check, so a malformed mailbox address is 400 for
// every method.
func agentMailboxWorkspaceID(w http.ResponseWriter, subPath string) (string, bool) {
	mbParts := strings.SplitN(subPath, "/", 2)
	if len(mbParts) != 2 || mbParts[1] == "" || strings.Contains(mbParts[1], "/") {
		jsonErr(w, http.StatusBadRequest,
			"mailboxes path requires exactly one workspace ID segment: /agents/{id}/mailboxes/{workspaceId}")
		return "", false
	}
	if err := validateEntityID(mbParts[1]); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid workspace ID")
		return "", false
	}
	return mbParts[1], true
}

// dispatchAgentSubPath serves /api/v1/agents/{id}/{subPath}.
// An unknown sub-path is 404. A known sub-path with the wrong method is 405
// and sets Allow to the methods that sub-resource accepts. This function
// never updates or deletes the agent itself.
func (a *restAPI) dispatchAgentSubPath(w http.ResponseWriter, r *http.Request, agentID, subPath string) {
	route, ok := matchAgentSubRoute(subPath)
	if !ok {
		jsonErr(w, http.StatusNotFound, "not found")
		return
	}
	var workspaceID string
	if route.workspaceSegment {
		if workspaceID, ok = agentMailboxWorkspaceID(w, subPath); !ok {
			return
		}
	}
	if !slices.Contains(route.methods, r.Method) {
		w.Header().Set("Allow", strings.Join(route.methods, ", "))
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	switch route.name {
	case "sessions":
		a.listAgentSessions(w, agentID)
	case "activity-runs":
		// The Activity panel's task and scheduler run rows (session-core FR-033).
		a.listAgentActivityRuns(w, r, agentID)
	case "runner/test":
		// External-CLI runner connection test (Spec-4 FR-4.2).
		a.testAgentRunner(w, r, agentID)
	case "tools":
		// Per-agent tool registry view and update (FR-028, FR-086).
		if r.Method == http.MethodGet {
			a.HandleAgentToolsRegistry(w, r, agentID)
		} else {
			a.updateAgentTools(w, r, agentID)
		}
	case "mailboxes":
		// One (agent, workspace) email mailbox account (M11, pair-addressed
		// 2026-07-03: the same agent may hold a different mailbox in each
		// workspace it belongs to).
		switch r.Method {
		case http.MethodGet:
			a.getAgentMailbox(w, agentID, workspaceID)
		case http.MethodPut:
			a.setAgentMailbox(w, r, agentID, workspaceID)
		default:
			a.deleteAgentMailbox(w, agentID, workspaceID)
		}
	case "dependencies":
		// getAgentDependencies has no handler yet (#1709). Until it has one,
		// GET keeps its previous answer, the agent detail; #1707 changes only
		// the methods this path refuses.
		a.getAgent(w, agentID)
	default:
		// A listed route with no handler must not fall through onto the agent.
		jsonErr(w, http.StatusNotFound, "not found")
	}
}

// HandleAgents handles /api/v1/agents (list + create), /api/v1/agents/{id}
// (detail, update, delete) and the sub-resources listed in agentSubRoutes.
// PUT and DELETE apply only to the bare agent. Any sub-path is either a listed
// sub-resource or 404.
func (a *restAPI) HandleAgents(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	remainder := strings.TrimPrefix(path, "/api/v1/agents")
	remainder = strings.TrimPrefix(remainder, "/")

	// Split remainder into agentID and optional sub-path.
	var agentID, subPath string
	if remainder != "" {
		parts := strings.SplitN(remainder, "/", 2)
		agentID = parts[0]
		if len(parts) > 1 {
			subPath = parts[1]
		}
	}

	// Static routes that claim the agentID slot itself are served before any
	// agent lookup (see handleAgentSlotCarveOut).
	if a.handleAgentSlotCarveOut(w, r, agentID, subPath) {
		return
	}

	// Validate agentID before any filesystem operations (path traversal guard, C1).
	if agentID != "" {
		if err := validateEntityID(agentID); err != nil {
			jsonErr(w, http.StatusBadRequest, "invalid agent ID")
			return
		}
	}

	// A sub-path is never the agent itself. Refuse it here so the method
	// switch below cannot update or delete the agent, and cannot return the
	// agent detail for an address it does not recognise (#1707).
	if agentID != "" && subPath != "" {
		a.dispatchAgentSubPath(w, r, agentID, subPath)
		return
	}

	switch r.Method {
	case http.MethodGet:
		if agentID == "" {
			a.listAgents(w)
		} else {
			a.getAgent(w, agentID)
		}
	case http.MethodPost:
		if agentID == "" {
			a.createAgent(w, r)
		} else {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case http.MethodPut:
		if agentID != "" {
			a.updateAgent(w, r, agentID)
		} else {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case http.MethodDelete:
		if agentID != "" {
			a.deleteAgent(w, r, agentID)
		} else {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// testAgentRunner handles POST /api/v1/agents/{id}/runner/test (Spec-4 FR-4.2).
// It validates the agent's configured external-CLI runner WITHOUT running real work:
// binary present + version handshake + authenticated. Returns distinct reasons for
// missing-binary vs unauthenticated. When the agent's executor is not external-cli
// (native / remote-a2a / unset), there is no runner to test → reason "not-external-cli".
func (a *restAPI) testAgentRunner(w http.ResponseWriter, r *http.Request, agentID string) {
	cfg := a.agentLoop.GetConfig()

	var found bool
	var executor *config.ExecutorConfig
	for _, ac := range cfg.Agents.List {
		if ac.ID == agentID {
			found = true
			if ac.Subagents != nil {
				executor = ac.Subagents.Executor
			}
			break
		}
	}
	if !found {
		jsonErr(w, http.StatusNotFound, "agent not found")
		return
	}

	// The agent must be configured for external-cli to have a runner to test.
	if executor == nil || executor.EffectiveKind() != config.ExecutorKindExternalCLI {
		jsonOK(w, gen.RunnerTestResponse{
			Ok:      false,
			Reason:  gen.RunnerTestResponseReasonNotExternalCli,
			Message: "agent executor is not external-cli; no external runner to test",
		})
		return
	}
	cli := executor.CLI
	if cli == "" {
		jsonOK(w, gen.RunnerTestResponse{
			Ok:      false,
			Reason:  gen.RunnerTestResponseReasonUnknownCli,
			Message: "agent executor.cli is empty; set claude-code, codex, or opencode",
			Cli:     strPtr(""),
		})
		return
	}

	// Test the program a real run would start: the one saved in Settings, with
	// the same check and the same refusal, never executor.cli_path or a program
	// on $PATH (T11 FR-9). The file that passed is the file probed, exactly as
	// returned by the check (TestConnectionCheckedFile: no trimming, no lookup).
	// An unsupported cli has no Settings row and gets unknown-cli below. Every
	// Message sent here is fixed text naming the class: the path, the program's
	// output and OS errors are in the server log only (founder Q48 A, Q50 A).
	resolved := ""
	if thirdpartycli.IsKnownCLI(cli) {
		var refusal string
		if _, resolved, refusal = a.executorProgram(cli); refusal != "" {
			jsonOK(w, gen.RunnerTestResponse{
				Ok:      false,
				Reason:  gen.RunnerTestResponseReasonMissingBinary,
				Message: refusal,
				Cli:     strPtr(cli),
			})
			return
		}
	}
	res := runner.TestConnectionCheckedFile(r.Context(), cli, resolved)
	resp := gen.RunnerTestResponse{
		Ok:      res.OK,
		Reason:  gen.RunnerTestResponseReason(res.Reason),
		Message: res.Message,
		Cli:     strPtr(cli),
	}
	if res.CLIVersion != "" {
		resp.CliVersion = strPtr(res.CLIVersion)
	}
	jsonOK(w, resp)
}

// listExecutorDefaults handles GET /api/v1/agents/executor-defaults (Agent
// System ghost-text bug fix). Returns static, byte-accurate reference data —
// for each supported subagent_3p external CLI, the ORDERED list of arguments
// pkg/agent/runner/driver_{claude,codex,opencode}.go's buildArgs() actually
// applies BEFORE any operator-supplied executor.cli_args, plus a note on how
// the prompt itself reaches the CLI. Codex's --sandbox value comes from
// runner.CodexSandboxMode, the same function its buildArgs uses, because it
// follows the system-call filter this process installed at boot.
// Not agent-scoped: this is pure reference
// documentation sourced directly from the three drivers. There is no runtime
// introspection of buildArgs — a change to any driver's own flags MUST be
// mirrored here by hand, or this endpoint drifts from reality.
func (a *restAPI) listExecutorDefaults(w http.ResponseWriter) {
	jsonOK(w, []gen.ExecutorDefaults{
		{
			Cli: gen.ExternalCliToolClaudeCode,
			AutoAppliedFlags: []string{
				"-p",
				"--output-format stream-json",
				"--verbose",
				"--no-chrome",
				"--model <configured model> (only when a model is configured)",
				"--dangerously-skip-permissions",
				"--max-turns <the agent's tool-iteration limit> (always passed; a run without a turn cap is refused)",
			},
			Notes: "The prompt is delivered via stdin, with no positional prompt argument at all — never via a --prompt flag. A FRESH run starts a new claude session (no --resume); a native-conversation RESUME passes --resume <the session id claude itself announced on the prior run> (FR-043) — never the freshly generated dispatch RunID. --session-id is never passed. --dangerously-skip-permissions is passed unconditionally (operator decision, issue #488, reversing the original FR-5.3/US-5 stance of using --permission-mode acceptEdits instead) — this matches codex/opencode, which already ran permission-bypassed; see the tracked issue for the sandbox-boundary follow-up this reversal implies for claude specifically. Operator cli_args are appended after this list; a redundant --dangerously-skip-permissions or an attempt to change --output-format away from stream-json is dropped with a WARN (see argsafety.go) — the latter because the driver's own NDJSON stream parser requires stream-json output.",
		},
		{
			Cli: gen.ExternalCliToolCodex,
			AutoAppliedFlags: []string{
				"--ask-for-approval never",
				"exec",
				"--json",
				"--sandbox " + runner.CodexSandboxMode(),
				"--skip-git-repo-check",
				"--color never",
				"-m <configured model> (only when a model is configured)",
				"-C <agent working directory> (only when a working directory is set — always populated for a real dispatched run)",
			},
			Notes: "--ask-for-approval is a GLOBAL codex flag and must precede the exec subcommand (codex errors if it follows exec); --sandbox is an exec-subcommand flag and is placed after exec instead. The --sandbox value is workspace-write, except while the Omnipus sandbox runs in Enforce mode: its system-call filter stops Codex's own sandbox from starting, so Codex then runs with danger-full-access (a resumed run gets the same value through -c sandbox_mode). A changed sandbox mode takes effect after a restart. The prompt is delivered via stdin — a trailing \"-\" argument — never via a --prompt flag. A native-conversation RESUME uses the `codex exec resume <the thread id codex announced on the prior run>` subcommand (FR-043), which accepts a NARROWER flag set than a fresh `codex exec`: it rejects --sandbox, --color and -C, so those three appear only on a fresh run (the working directory reaches the child via the process cwd). Operator cli_args are appended after this list; --dangerously-bypass-approvals-and-sandbox, --sandbox danger-full-access, any --ask-for-approval override, and any --json override (bare or \"=false\"-shaped) are dropped with a WARN (see argsafety.go) — the last one because the driver's own NDJSON stream parser requires --json output.",
		},
		{
			Cli: gen.ExternalCliToolOpencode,
			AutoAppliedFlags: []string{
				"run",
				"--format json",
				"--model <configured model> (only when the configured model is shaped like \"provider/model\", e.g. \"anthropic/claude-3-5-sonnet\"; a bare model name is omitted so the CLI falls back to its own default)",
				"--dangerously-skip-permissions",
				"--",
			},
			Notes: "opencode's `run` command has no --prompt flag; the prompt is delivered as the POSITIONAL argument placed LAST, after the literal \"--\" end-of-options separator, so opencode's yargs-based argument parser never mistakes prompt text beginning with \"--\" for a flag. It is never sent via stdin (stdin is always an empty reader for opencode runs). A native-conversation RESUME adds -s/--session <the session id opencode announced on the prior run> (FR-043) to continue that session — never the freshly generated dispatch RunID, which opencode has never seen. --dangerously-skip-permissions is opencode's only non-interactive auto-approve posture in this CLI version (no middle-ground \"auto-accept edits\" flag exists) — Omnipus's own consent routing for opencode remains best-effort/post-hoc regardless of this flag. Operator cli_args are appended before the trailing \"--\"; a redundant --dangerously-skip-permissions or an attempt to change --format away from json is dropped with a WARN (see argsafety.go) — the latter because the driver's own NDJSON stream parser requires --format json output.",
		},
	})
}

// listAgentSessions returns an agent's sessions from the one shared session
// store, filtered by membership (AgentIDs). It does not call
// AgentLoop.ListAllSessions: that helper builds the cross-agent list, which
// would read every other agent's sessions just to filter the result back down
// to this one agent.
func (a *restAPI) listAgentSessions(w http.ResponseWriter, agentID string) {
	// agentID is already validated by HandleAgents before reaching here.
	var metas []*session.UnifiedMeta
	var errs []error

	if shared := a.agentLoop.GetSessionStore(); shared != nil {
		sharedMetas, err := shared.ListSessions()
		if err != nil {
			// Logged and collected. This used to be treated as non-fatal
			// whenever the OTHER store still produced data, on the theory
			// that a partial list beats an empty one — but the shared store
			// is the PRIMARY home for sessions minted after the migration
			// described in this function's doc comment, so "legacy store
			// still has data" typically means "most of this agent's real
			// sessions are the ones now missing". A 200 built from whatever
			// the healthy store returned would look complete to the caller
			// (the SPA has no way to tell "all sessions" from "some
			// sessions") while silently omitting the majority — reintroducing
			// one level up the exact bug this function was written to fix.
			// See the escalation check after both scans: ANY store error now
			// aborts with 500 rather than risk a caller trusting an
			// incomplete list as complete.
			logsafeWarn("rest: list agent sessions: shared store", "agent_id", agentID, "error", err)
			errs = append(errs, fmt.Errorf("shared: %w", err))
		}
		for _, m := range sharedMetas {
			// The shared store holds sessions for every agent; membership is
			// AgentIDs (PostLoad-backfilled from the legacy single AgentID
			// field on every read, so this is never empty for a real session).
			if slices.Contains(m.AgentIDs, agentID) {
				// Final-gate M4: a main the pair is no longer entitled to is
				// hidden here exactly as in the session list.
				if !a.mainSessionVisible(m) {
					continue
				}
				metas = append(metas, m)
			}
		}
	}

	// ANY store read failure escalates to a 500, even when the OTHER store
	// produced data. The wire shape for this endpoint is a bare
	// `type: array, items: Session` (contracts/openapi.yaml) — unlike e.g.
	// ChannelEntry's per-entry Degraded/DegradedReason fields (rest.go's
	// applyDegradedOverlay), a JSON array has no sibling slot to carry a
	// "this list is incomplete" signal, and changing the response to a
	// wrapped object would be a breaking wire-shape change for every
	// existing caller. Given that choice, silently returning whatever the
	// healthy store has — indistinguishable on the wire from "this really is
	// the complete list" — is worse than an honest 500: a partial 200 here
	// would repeat, one layer up, the exact bug this function was written to
	// fix (see the doc comment above). A future wire-shape change to carry an
	// explicit partial/degraded flag is a legitimate alternative but requires
	// a coordinated SPA update, not a decision to make unilaterally here.
	if len(errs) > 0 {
		logsafeError("rest: list agent sessions: store read failed", "agent_id", agentID, "errors", errs)
		jsonServerFailure(w, http.StatusInternalServerError, "could not list sessions", errors.Join(errs...))
		return
	}

	sort.Slice(metas, func(i, j int) bool {
		return metas[i].UpdatedAt.After(metas[j].UpdatedAt)
	})

	// Route every session through unifiedMetaToGenSession so required arrays
	// (Partitions) marshal as [] not null — Zod requires type:array on the SPA.
	lifecycleStore := a.agentLoop.GetSessionLifecycleStore()
	genSessions := make([]gen.Session, 0, len(metas))
	approvals := a.withPendingSecretCards(a.pendingApprovalMains())
	for _, m := range metas {
		s := unifiedMetaToGenSession(a.withDisplayTitle(m))
		stampNeedsAttention(&s, m, approvals)
		// Sub-agent control plane ADR D4/MAJ-009: lifecycle_state/stop_note,
		// absent when this session has no LifecycleRecord — same producer
		// listSessions/getSession use (computeSessionLifecycle, rest_sessions.go).
		if err := attachSessionRuntimeFields(&s, lifecycleStore, m.ID, a.agentLoop.CurrentBootEpoch()); err != nil {
			logsafeError("rest: list agent sessions: lifecycle read failed", "session_id", m.ID, "error", err)
			jsonErr(w, http.StatusInternalServerError, "session lifecycle unavailable")
			return
		}
		genSessions = append(genSessions, s)
	}
	jsonOK(w, genSessions)
}

// Skill, SessionDetail, GatewayStatus, and Provider response types are defined
// in contracts/components/schemas/ and generated into pkg/api/generated/.
// Use gen.Skill, gen.SessionDetail, gen.GatewayStatus, and gen.Provider directly.

// strVal extracts a string value from a JSON-decoded map, returning "" if missing or wrong type.
func strVal(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func isSeedTemplateRow(m *config.ModelConfig) bool {
	if m == nil {
		return true
	}
	return strings.TrimSpace(m.Provider) == "" ||
		(m.APIKeyRef == "" &&
			m.APIBase == "" &&
			m.AuthMethod == "" &&
			m.UpdatedAt == nil &&
			len(m.Models) == 0)
}

// Agent response type is defined in contracts/components/schemas/Agent.yaml
// and generated into pkg/api/generated/. Use gen.Agent directly.

// agentWorkspacePath returns the expanded workspace directory for the named agent.
// Per FUNC-11 (BRD), each custom agent gets its own isolated workspace directory.
// If the agent has an explicit workspace set, that is used (with ~ expansion).
// Otherwise, a per-agent directory is derived: ~/.omnipus/agents/{agentID}/.
// The system agent uses the default workspace from config.
//
// Returns (path, error). Callers must handle the error; a non-nil error means the
// workspace could not be created and the returned path may be unusable.
func agentWorkspacePath(cfg interface {
	AgentHomeBasePath() string
}, agentID, agentWorkspace, omnipusHome string,
) (string, error) {
	if agentWorkspace != "" {
		// AgentConfig.Home may contain "~"; expand it the same way config does.
		if len(agentWorkspace) > 0 && agentWorkspace[0] == '~' {
			home, err := os.UserHomeDir()
			if err != nil {
				logsafeError("rest: agentWorkspacePath: UserHomeDir failed", "error", err)
				return agentWorkspace, fmt.Errorf("UserHomeDir: %w", err)
			}
			if len(agentWorkspace) > 1 && (agentWorkspace[1] == '/' || agentWorkspace[1] == filepath.Separator) {
				return home + agentWorkspace[1:], nil
			}
			return home, nil
		}
		return agentWorkspace, nil
	}
	// Per-agent isolated workspace (FUNC-11). Use OMNIPUS_HOME/agents/{id}
	// to match where system.agent.create writes SOUL.md.
	if agentID != "" {
		base := omnipusHome
		if base == "" {
			// Fallback to ~/.omnipus if homePath not provided.
			home, err := os.UserHomeDir()
			if err != nil {
				logsafeError("rest: agentWorkspacePath: UserHomeDir failed", "error", err)
				return cfg.AgentHomeBasePath(), fmt.Errorf("UserHomeDir: %w", err)
			}
			base = filepath.Join(home, ".omnipus")
		}
		agentDir := filepath.Join(base, "agents", agentID)
		cleaned := filepath.Clean(agentDir)
		safePrefix := filepath.Clean(base)
		if !strings.HasPrefix(cleaned, safePrefix) {
			return "", fmt.Errorf("agent workspace path escapes omnipus home: %s", cleaned)
		}
		if err := os.MkdirAll(cleaned, 0o755); err != nil {
			logsafeError("rest: agentWorkspacePath: MkdirAll failed", "path", cleaned, "error", err)
			return cleaned, fmt.Errorf("MkdirAll %s: %w", cleaned, err)
		}
		return cleaned, nil
	}
	return cfg.AgentHomeBasePath(), nil
}

// readSoulMD returns the contents of SOUL.md for the given workspace.
// Used by listAgents to determine draft status without reading all three agent files.
func readSoulMD(workspace string) string {
	data, err := os.ReadFile(filepath.Join(workspace, "SOUL.md"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logsafeWarn("rest: readSoulMD: cannot read SOUL.md", "workspace", workspace, "error", err)
		}
		return ""
	}
	return string(data)
}

// readAgentFiles returns the contents of SOUL.md and HEARTBEAT.md from the
// given workspace directory. Missing files return an empty string without
// logging an error — their absence is expected for newly created agents.
// Permission and other I/O errors (not IsNotExist) are logged at Warn level (M11).
func readAgentFiles(workspace string) (soul, heartbeat string) {
	if data, err := os.ReadFile(filepath.Join(workspace, "SOUL.md")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logsafeWarn("rest: readAgentFiles: cannot read SOUL.md", "workspace", workspace, "error", err)
		}
	} else {
		soul = string(data)
	}
	if data, err := os.ReadFile(filepath.Join(workspace, "HEARTBEAT.md")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logsafeWarn("rest: readAgentFiles: cannot read HEARTBEAT.md", "workspace", workspace, "error", err)
		}
	} else {
		heartbeat = string(data)
	}
	return soul, heartbeat
}

// activeAgentIDSet returns a set of agent IDs that currently have an active turn.
func (a *restAPI) activeAgentIDSet() map[string]bool {
	ids := a.agentLoop.GetActiveAgentIDs()
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// computeAgentStatus determines the agent status based on whether it is active,
// has a non-empty SOUL.md, or is a locked core agent.
func computeAgentStatus(agentID string, activeIDs map[string]bool, soul string, locked bool) string {
	if activeIDs[agentID] {
		return "active"
	}
	// Core agents (locked) have compiled prompts — always idle (never draft).
	if locked {
		return "idle"
	}
	if strings.TrimSpace(soul) == "" {
		return "draft"
	}
	return "idle"
}

// applyAgentMaxToolIterations sets the four #904 tool-iteration fields of a
// wire Agent from the single resolver (config.ResolveMaxToolIterations):
// the effective value, its source, the agent's own stored value (absent when
// it has none) and whether that own value is ignored because it is above the
// global (D1). ac may be nil (no own value). Every Agent response path
// (list/get/create/update) funnels through here — no handler re-derives it.
func applyAgentMaxToolIterations(ag *gen.Agent, defaults *config.AgentDefaults, ac *config.AgentConfig) {
	r := config.ResolveMaxToolIterations(defaults, ac)
	ag.MaxToolIterations = r.Effective
	ag.MaxToolIterationsSource = gen.MaxToolIterationsSource(r.Source)
	ag.MaxToolIterationsOverrideIgnored = r.OverrideIgnored
	ag.MaxToolIterationsOverride = nil
	if r.HasOverride {
		override := r.Override
		ag.MaxToolIterationsOverride = &override
	}
}

// applyAgentOverrides copies per-agent execution overrides onto a
// defaults-seeded wire Agent. The tool-iteration limit is resolved against
// defaults (the global) through applyAgentMaxToolIterations.
func applyAgentOverrides(ag *gen.Agent, defaults *config.AgentDefaults, ac *config.AgentConfig) {
	applyAgentMaxToolIterations(ag, defaults, ac)
	// memory_enabled (ADR-052 FR-039): every response path (list/get/create/
	// update) funnels through this function, so populating it here once
	// covers all of them. Previously never set here — the wire field is
	// `omitempty` on the generated Go struct, so an unset pointer meant the
	// key was silently dropped from every JSON response and the SPA always
	// rendered memory as on, even for the seeded-memory-off Judge. Always
	// resolve via MemoryEnabledEffective() (nil → true) rather than echoing
	// the raw possibly-nil ac.MemoryEnabled, so the wire always carries the
	// agent's actual effective value.
	memEnabled := ac.MemoryEnabledEffective()
	ag.MemoryEnabled = &memEnabled
	// programs (connected-programs FR-007): always present, [] for an agent
	// with every program off.
	programsOn := append([]string{}, ac.Programs...)
	ag.Programs = &programsOn
	// voice: echo the persisted persona identifier. Previously decoded and
	// counted as changed on PUT but never written or read back.
	if v := strings.TrimSpace(ac.Voice); v != "" {
		ag.Voice = &v
	}
	// fallback_models: P-F2 — this was persisted correctly (createAgent/updateAgent
	// both write ac.FallbackModels to config.json) but never echoed back on ANY
	// response path (list/get/update all built gen.Agent without ever touching
	// this field), so a GET could never confirm what was saved and a reopened
	// agent's UI always rendered the field empty even though it was safely on
	// disk. config.FallbackModel.Provider is
	// a bare string (empty when unset); gen.FallbackModel.Provider is a pointer,
	// so translate unconditionally (mirrors getMemorySettings' identical
	// config->wire FallbackModel translation for recap_fallback_models).
	if len(ac.FallbackModels) > 0 {
		fm := make([]gen.FallbackModel, len(ac.FallbackModels))
		for i, m := range ac.FallbackModels {
			fm[i] = gen.FallbackModel{Model: m.Model, Provider: &m.Provider, ReasoningEffort: wireEffort(m.ReasoningEffort)}
		}
		ag.FallbackModels = &fm
	}
	// reasoning_effort: the primary model's stored effort (FR-029), absent
	// when Not set and for an external-CLI worker (S-77).
	if !ac.IsExternalCLIWorker() {
		ag.ReasoningEffort = wireEffort(ac.ReasoningEffort)
	}
	// model_params: echo the persisted per-agent sampling-parameter override
	// (Q1 fix). Previously config.AgentConfig had no ModelParams field at
	// all, so a PUT that set it returned 200 and GET always echoed
	// model_params: null — the ADR-037 anti-pattern (mirrors the
	// FallbackModels echo fix above). top_p was removed from
	// the wire entirely in T2 (see agentModelParamsInput's doc comment) — no
	// provider adapter in this codebase ever implemented it — so there is no
	// third field left to echo.
	if ac.ModelParams != nil {
		mp := struct { // not-wire-format: mirrors gen.Agent.ModelParams inline shape
			MaxTokens   *int     `json:"max_tokens,omitempty"`
			Temperature *float64 `json:"temperature,omitempty"`
		}{
			MaxTokens:   ac.ModelParams.MaxTokens,
			Temperature: ac.ModelParams.Temperature,
		}
		ag.ModelParams = &mp
	}
}

// buildAgentDefaults populates the execution-related fields from config defaults.
// applyStoredAgentIdentity copies figure, role, and colour onto the wire
// agent. Empty or non-enum stored values emit the defaults and are not written.
func applyStoredAgentIdentity(ag *gen.Agent, ac config.AgentConfig) {
	fig, role, color := coreagent.WireIdentity(ac.Figure, ac.Role, ac.Color)
	ag.Figure = fig
	ag.Role = role
	ag.Color = &color
}

func buildAgentDefaults(cfg *config.Config) gen.Agent {
	ag := gen.Agent{
		// Required string fields — initialized to empty (overwritten per-agent).
		Soul: "",
	}
	// Tool-iteration limit (#904): seeded as "no own value" from the single
	// resolver so the required fields are always set; applyAgentOverrides
	// re-resolves with the agent's own value.
	applyAgentMaxToolIterations(&ag, &cfg.Agents.Defaults, nil)
	return ag
}

func applyAgentEditableFields(agent *gen.Agent, cfg config.AgentConfig) {
	descriptors := agentmutation.FieldDescriptors(cfg)
	wire := make([]gen.AgentFieldDescriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		row := gen.AgentFieldDescriptor{Editable: descriptor.Editable, Name: descriptor.Name}
		if descriptor.Reason != "" {
			reason := descriptor.Reason
			row.Reason = &reason
		}
		wire = append(wire, row)
	}
	agent.EditableFields = &wire
}

func (a *restAPI) listAgents(w http.ResponseWriter) {
	cfg := a.agentLoop.GetConfig()
	agents := make([]gen.Agent, 0, len(cfg.Agents.List))
	activeIDs := a.activeAgentIDSet()

	defaults := buildAgentDefaults(cfg)
	defaultModel := cfg.Agents.Defaults.DefaultModel.Model
	// One request reads each skill folder once, however many agents hold it.
	skillReads := skills.NewSharedReads()
	for _, ac := range cfg.Agents.List {
		model := defaultModel
		if ac.Model != nil && ac.Model.Primary != "" {
			model = ac.Model.Primary
		}
		workspace, wsErr := agentWorkspacePath(cfg, ac.ID, ac.Home, a.homePath)
		if wsErr != nil {
			logsafeWarn("rest: listAgents: could not resolve workspace", "agent_id", ac.ID, "error", wsErr)
		}
		// M2: listAgents only needs SOUL.md to determine draft status — avoid reading
		// HEARTBEAT.md and AGENT.md unnecessarily in the list endpoint.
		// Core agents have compiled prompts — do not expose them via SOUL.md.
		// ADR-052 FR-038: System Agents (the Judge) are the carve-out — their soul
		// IS their (operator-editable) verifier rubric, not a compiled prompt, so
		// it must render like any custom agent's soul despite Locked==true.
		var soul string
		if !ac.Locked || ac.IsSystem() {
			soul = readSoulMD(workspace)
		}
		ag := defaults
		ag.Id = ac.ID
		ag.Name = ac.Name
		if ac.Description != "" {
			ag.Description = &ac.Description
		}
		applyStoredAgentIdentity(&ag, ac)

		ag.Type = coreagent.ToWireType(ac)
		ag.Locked = ac.Locked
		applyAgentEditableFields(&ag, ac)
		applyAgentOverrides(&ag, &cfg.Agents.Defaults, &ac)
		// ADR-066 D2/D9: the persisted rung-1 override plus the three derived
		// read-only window fields the Advanced panel renders.
		applyAgentContextWindow(&ag, cfg, &ac)
		a.applyAgentFullSkillsTokens(&ag, ac.ID, skillReads)
		ag.Model = &model
		setAgentModelProvider(&ag, ac.Model)
		ag.Status = gen.AgentStatus(computeAgentStatus(ac.ID, activeIDs, soul, ac.Locked))
		ag.Soul = soul
		// ADR-068 FR-014 (T068-08): needs_model is derived, never stored.
		ag.NeedsModel = agentNeedsModel(cfg, &ac)
		// ADR-067 FR-016/FR-031 (T067-09): degraded_reason is derived too,
		// from the SAME predicate the agent runtime's pre-turn gate uses.
		// Both flags may be true; `needs_provider` wins in copy (the SPA's
		// concern) and they stay separate fields on the wire.
		ag.DegradedReason = agentDegradedReason(a.providerCatalog, cfg, &ac)
		if len(ac.Skills) > 0 {
			grantedSkills := make([]string, len(ac.Skills))
			copy(grantedSkills, ac.Skills)
			ag.Skills = &grantedSkills
		}
		setAgentExecutorResponse(&ag, ac.Subagents, cfg, a.homePath)
		if ac.UpdatedAt != nil {
			ag.UpdatedAt = ac.UpdatedAt
		}
		if state, stateErr := agentstore.New(a.homePath).ReadState(ac.ID); stateErr == nil {
			ag.Revision = state.Revision
		} else {
			logsafeWarn("rest: listAgents: could not compute revision", "agent_id", ac.ID, "error", stateErr)
		}
		agents = append(agents, ag)
	}

	jsonOK(w, agents)
}

func (a *restAPI) getAgent(w http.ResponseWriter, id string) {
	cfg := a.agentLoop.GetConfig()
	defaults := buildAgentDefaults(cfg)
	activeIDs := a.activeAgentIDSet()

	for _, ac := range cfg.Agents.List {
		if ac.ID == id {
			model := cfg.Agents.Defaults.DefaultModel.Model
			if ac.Model != nil && ac.Model.Primary != "" {
				model = ac.Model.Primary
			}
			workspace, wsErr := agentWorkspacePath(cfg, ac.ID, ac.Home, a.homePath)
			if wsErr != nil {
				logsafeWarn("rest: getAgent: could not resolve workspace", "agent_id", ac.ID, "error", wsErr)
			}
			soul, _ := readAgentFiles(workspace)
			// Core agents have compiled prompts — do not expose them.
			// ADR-052 FR-038: System Agents (the Judge) are exempted — their soul
			// is their operator-editable verifier rubric, not a compiled prompt.
			if ac.Locked && !ac.IsSystem() {
				soul = ""
			}
			ag := defaults
			ag.Id = ac.ID
			ag.Name = ac.Name
			if ac.Description != "" {
				ag.Description = &ac.Description
			}
			applyStoredAgentIdentity(&ag, ac)

			ag.Type = coreagent.ToWireType(ac)
			ag.Locked = ac.Locked
			applyAgentEditableFields(&ag, ac)
			applyAgentOverrides(&ag, &cfg.Agents.Defaults, &ac)
			// ADR-066 D2/D9 — see listAgents.
			applyAgentContextWindow(&ag, cfg, &ac)
			a.applyAgentFullSkillsTokens(&ag, ac.ID, nil)
			ag.Model = &model
			setAgentModelProvider(&ag, ac.Model)
			ag.Status = gen.AgentStatus(computeAgentStatus(ac.ID, activeIDs, soul, ac.Locked))
			ag.Soul = soul
			// ADR-068 FR-014 (T068-08): needs_model is derived, never stored.
			ag.NeedsModel = agentNeedsModel(cfg, &ac)
			// ADR-067 FR-016/FR-031 (T067-09) — see listAgents.
			ag.DegradedReason = agentDegradedReason(a.providerCatalog, cfg, &ac)
			if len(ac.Skills) > 0 {
				grantedSkills := make([]string, len(ac.Skills))
				copy(grantedSkills, ac.Skills)
				ag.Skills = &grantedSkills
			}
			// UAT-1 F-9: the granted names activation would refuse with
			// SKILL_GRANT_STALE, so the Skills tab can mark them.
			stale, staleErr := skills.StaleGrants(filepath.Join(a.homePath, "skills"), ac.Skills, ac.SkillGrants)
			if staleErr != nil {
				jsonServerFailure(w, http.StatusInternalServerError, "could not check the agent's skill grants", staleErr)
				return
			}
			if len(stale) > 0 {
				ag.StaleSkillGrants = &stale
			}
			setAgentExecutorResponse(&ag, ac.Subagents, cfg, a.homePath)
			if ac.UpdatedAt != nil {
				ag.UpdatedAt = ac.UpdatedAt
			}
			if state, stateErr := agentstore.New(a.homePath).ReadState(ac.ID); stateErr == nil {
				ag.Revision = state.Revision
			} else {
				jsonServerFailure(w, http.StatusInternalServerError, "could not read agent revision", stateErr)
				return
			}
			jsonOK(w, ag)
			return
		}
	}

	jsonErr(w, http.StatusNotFound, fmt.Sprintf("agent %q not found", id))
}

// agentToolPolicyMapFromWire converts a generated per-tool policy map (whose
// values are a request-specific string enum, e.g.
// AgentUpdateRequestToolsCfgBuiltinPolicies) into config.ToolPolicy values.
// Used to build a candidate config.AgentBuiltinToolsCfg for
// config.ValidateToolPolicyCoverage before persisting a write (CLAUDE.md hard
// constraint 6) — never mutates anything, purely a type conversion.
func agentToolPolicyMapFromWire[V ~string](in map[string]V) map[string]config.ToolPolicy {
	if in == nil {
		return nil
	}
	out := make(map[string]config.ToolPolicy, len(in))
	for k, v := range in {
		out[k] = config.ToolPolicy(v)
	}
	return out
}

// validateCandidateToolPolicyCoverage clones cfg, applies mutate to the
// clone, then checks tool-policy coverage (config.ValidateToolPolicyCoverage,
// CLAUDE.md hard constraint 6). Returns gaps (nil = covered) or an error if
// cloning failed. Shared by all 4 REST write paths that must reject an
// incomplete tool-policy map before persisting: createAgent, updateAgent,
// updateAgentTools (this file) and putToolPolicies (rest_tool_policies.go).
//
// Callers must hold a.configMu across both this validation call and the
// subsequent persist (via updateConfigJSONLocked) so the two steps form one
// atomic critical section — otherwise a second concurrent write could slip
// in between validation and persist and reintroduce the exact coverage gap
// this check exists to prevent (see updateConfigJSONLocked's doc comment).
func (a *restAPI) validateCandidateToolPolicyCoverage(
	cfg *config.Config,
	mutate func(*config.Config),
) ([]config.CoverageGap, error) {
	candidateCfg, err := cfg.Clone()
	if err != nil {
		return nil, err
	}
	mutate(candidateCfg)
	return config.ValidateToolPolicyCoverage(candidateCfg, buildKnownBuiltinToolNames()), nil
}

// withToolPolicyCoverageGuard runs the shared "fetch-fresh, validate,
// persist" critical section for every write path that must reject an
// incomplete tool-policy map before persisting (CLAUDE.md hard constraint 6).
// It always fetches the CURRENT live config fresh, INSIDE a.configMu — never
// a caller-supplied snapshot — because fetching before the lock (as
// updateAgent/updateAgentTools used to) reopens the exact TOCTOU window the
// lock exists to close (see updateConfigJSONLocked's doc comment): a
// concurrent write between the pre-lock fetch and the lock acquisition could
// swap the live config, so validation would silently run against stale data.
//
// mutate receives a clone of that freshly-fetched config and must locate any
// agent it touches by ID (never a pre-lock-computed slice index — a
// concurrently-changed agent list can shift or shrink that index between
// fetch and lock). gapErrMsg renders the 400 body when coverage is
// incomplete. persist is handed to updateConfigJSONLocked as-is: it must
// perform its own fresh, ID-based lookup against the on-disk JSON map (never
// trust a pre-lock index there either) and return errAgentVanishedDuringUpdate
// if the target it expects to find is gone (mapped to 404 below), or
// errConflict for an optimistic-concurrency mismatch (mapped to 409) — both
// sentinels are safe to check unconditionally since only the call sites that
// actually use them will ever produce them.
//
// mutate may be nil: some writes (e.g. updateAgent fields that have nothing
// to do with tools_cfg — default flag, model, skills, …) must NOT run the
// coverage check at all, because config.ValidateToolPolicyCoverage checks
// EVERY agent in the whole roster, not just the one this write touches. A
// pre-existing agent with an incomplete tools map (a config seeded before
// full coverage enumeration, or a bare test fixture) would then turn an
// entirely unrelated field update into a spurious 400 — a real regression
// caught by rest_routing_test.go's default-flag fixtures, which carry no
// Tools field at all. Skipping the check when mutate is nil restores the
// original "only validate when this write actually changes tool policy"
// behavior while still closing the TOCTOU for call sites that DO validate.
//
// Returns false once it has already written the HTTP response (error/reject
// case); the caller just returns in that case.
func (a *restAPI) withToolPolicyCoverageGuard(
	w http.ResponseWriter,
	mutate func(*config.Config),
	gapErrMsg func(gaps []config.CoverageGap) string,
	persist func(map[string]any) error,
	persistErrLogMsg string,
) bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()

	if mutate != nil {
		cfg := a.agentLoop.GetConfig()
		gaps, err := a.validateCandidateToolPolicyCoverage(cfg, mutate)
		if err != nil {
			jsonServerFailure(w, http.StatusInternalServerError, "tool policy coverage check", err)
			return false
		}
		if len(gaps) > 0 {
			jsonErr(w, http.StatusBadRequest, gapErrMsg(gaps))
			return false
		}
	}
	if err := a.updateConfigJSONLocked(persist); err != nil {
		var mutationErr *configurationMutationError
		if errors.As(err, &mutationErr) {
			writeConfigurationMutationFailure(w, mutationErr.Result)
			return false
		}
		if errors.Is(err, errConflict) {
			writeJSON(w, http.StatusConflict, gen.ErrorResponse{
				Error: "conflict",
				Code:  strPtr("conflict"),
			})
			return false
		}
		if errors.Is(err, errAgentVanishedDuringUpdate) {
			jsonErr(w, http.StatusNotFound, err.Error())
			return false
		}
		var refusal *requestRefusalError
		if errors.As(err, &refusal) {
			if refusal.field != "" {
				jsonErrField(w, http.StatusBadRequest, refusal.msg, refusal.field)
			} else {
				jsonErr(w, http.StatusBadRequest, refusal.msg)
			}
			return false
		}
		logsafeError(persistErrLogMsg, "error_type", fmt.Sprintf("%T", err))
		jsonErr(w, http.StatusInternalServerError, "could not save config")
		return false
	}
	return true
}

// requestRefusalError is returned from a persist closure when a check that
// must run under a.configMu (so it sees the config in force at write time)
// refuses the request; withToolPolicyCoverageGuard maps it to 400 with msg.
// Used by the #904 per-agent tool-iteration D10 check (above the global).
// field, when set, is sent as ErrorResponse.field (the request field the
// refusal is about).
type requestRefusalError struct {
	msg   string
	field string
}

// maxToolIterationsFieldName is ErrorResponse.field on every per-agent
// tool-iteration refusal (#904): the SPA attributes the error by it.
const maxToolIterationsFieldName = "max_tool_iterations"

func (e *requestRefusalError) Error() string { return e.msg }

type configurationMutationError struct {
	Result agentstore.MutationResult
	Err    error
}

func (e *configurationMutationError) Error() string { return e.Err.Error() }
func (e *configurationMutationError) Unwrap() error { return e.Err }

// writeAgentDeletePartial writes the FR-037/C-DELETE partly-deleted failure
// state for the REST DELETE handler: an owned-data cleanup step failed, so the
// agent's entity record was deliberately left visible and the same Delete
// retries idempotently with its current revision. Mirrors the delete_agent
// tool's partlyDeletedResult (persistence_status: partial) so the SPA's
// DeleteAgentControl sees the same honest signal on both entry points: a
// `partial` here always means the record still exists.
func writeAgentDeletePartial(w http.ResponseWriter, id, errorStage string, warnings []string) {
	logsafeError("rest: deleteAgent: partly deleted - owned-data cleanup failed",
		"agent_id", id, "error_stage", errorStage, "warnings", warnings)
	message := fmt.Sprintf(
		"agent %q is partly deleted (%s failed); its record remains visible and the same delete retries with its current revision",
		id, errorStage)
	if len(warnings) > 0 {
		message = message + ": " + strings.Join(warnings, "; ")
	}
	writeJSON(w, http.StatusInternalServerError, gen.ConfigurationMutationFailureState{
		PersistenceStatus: gen.ConfigurationMutationFailureStatePersistenceStatusPartial,
		ActivationStatus:  gen.ConfigurationMutationFailureStateActivationStatusNotAttempted,
		ChangedFields:     []string{},
		ErrorStage:        errorStage,
		Message:           message,
	})
}

func writeConfigurationMutationFailure(w http.ResponseWriter, result agentstore.MutationResult) {
	logsafeError("configuration mutation persistence failed", "stage", result.ErrorStage, "error", result.Message)
	state := gen.ConfigurationMutationFailureState{
		PersistenceStatus: gen.ConfigurationMutationFailureStatePersistenceStatus(result.PersistenceStatus),
		ActivationStatus:  gen.ConfigurationMutationFailureStateActivationStatusNotAttempted,
		ChangedFields:     append([]string{}, result.ChangedFields...),
		ErrorStage:        result.ErrorStage,
		Message:           "configuration storage failed before completion; read the resource again before retrying",
	}
	if result.Revision != "" {
		state.Revision = &result.Revision
	}
	writeJSON(w, http.StatusInternalServerError, state)
}

// fastAgentUpsert is createAgent/updateAgent's ADR-054-completing fast path
// (issue #571) for publishing a single agent create/update into the live
// AgentRegistry, instead of a full config reload that restarts channels,
// cron, schedulers, and the plan engine (up to ~60s under load).
//
// By the time either handler calls this, updateConfigJSONLocked has ALREADY
// run (via withToolPolicyCoverageGuard) and its refreshConfigAndRewireServices
// call has ALREADY re-read config.json and repopulated cfg.Agents.List from
// the entity store — so a.agentLoop.GetConfig() here already contains
// agentID's just-persisted entity record, and (for updateAgent's
// default-agent-ID-flip case) the just-written agents.defaults.default_agent_id
// singleton too. This function only has to swap the ONE affected
// AgentInstance into the AgentRegistry; see AgentLoop.UpsertAgentFast for the
// resolver/default-override rebuild (TRAP 1) and the atomic, lost-update-safe
// publish (TRAP 2).
//
// Returns "" on success, or a non-empty warning string mirroring
// createAgent/updateAgent's existing "warning" response field. Any failure —
// the agent unexpectedly missing from the just-refreshed config, or a wiring
// error inside UpsertAgentFast — falls back to the slow, already-hardened
// full reload (triggerReloadAndWait) rather than leaving a half-wired agent
// live: the exact risk AgentRegistry.UpsertAgent's own doc comment warns a
// bare caller into.
//
// Defers to an ALREADY in-flight full reload rather than racing it:
// AgentLoop.UpsertAgentFast's own doc documents a known, narrow residual —
// a full ReloadProviderAndConfig that started with an OLDER config snapshot
// (predating this agent's entity write) can complete AFTER this function's
// fast-path publish and silently overwrite it, since that reload's snapshot
// never saw the new agent. This is exactly the class of race
// reload_coalescing_test.go's coalescing fix exists to close (a create
// landing mid-reload must never be lost). Checking IsReloadPending() first
// and, when true, going straight to the coalescing-aware
// triggerReloadAndWait (which waits out the in-flight reload AND any
// coalesced follow-up that re-reads config fresh) keeps that guarantee
// intact — it only costs the full reload's latency in the narrower case
// where one is already running for some other reason, not on every
// create/update.
func (a *restAPI) fastAgentUpsert(agentID string) string {
	if a.agentLoop.IsReloadPending() {
		return a.fallbackFullReload()
	}
	err := a.testForceFastUpsertErr
	if err == nil {
		_, err = a.agentLoop.UpsertLiveAgentFast(agentID)
	}
	if err != nil {
		logsafeError("rest: fast agent upsert failed; falling back to full reload",
			"agent_id", agentID, "error", err)
		return a.fallbackFullReload()
	}
	return ""
}

// fallbackFullReload runs the slow, well-tested full config reload
// (triggerReloadAndWait) and renders its error, if any, as a warning string
// in the same shape createAgent/updateAgent already surface on their
// "warning" response field. Used when fastAgentUpsert cannot complete the
// narrow single-agent path.
func (a *restAPI) fallbackFullReload() string {
	if err := a.triggerReloadAndWait(); err != nil {
		return fmt.Sprintf("config reload failed: %v", err)
	}
	return ""
}

// joinCoverageGapMessages renders a []config.CoverageGap as a single
// semicolon-joined human-readable string for 400 error bodies — the smallest
// adaptation for existing strings.Join call sites now that
// config.ValidateToolPolicyCoverage returns a structured []CoverageGap
// instead of []string (see CoverageGap.String's doc comment).
func joinCoverageGapMessages(gaps []config.CoverageGap) string {
	msgs := make([]string, len(gaps))
	for i, g := range gaps {
		msgs[i] = g.String()
	}
	return strings.Join(msgs, "; ")
}

// agentModelParamsFromWire converts any of the three request variants'
// model_params wire object into the common agentModelParamsInput, or nil
// when mp is nil. gen.AgentCreateRequestSubagent3p has no model_params
// property at all (the external runner manages its own sampling
// parameters), so this is never called for that variant.
func agentModelParamsFromWire(mp *struct {
	MaxTokens   *int     `json:"max_tokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
},
) *agentModelParamsInput {
	if mp == nil {
		return nil
	}
	return &agentModelParamsInput{Temperature: mp.Temperature, MaxTokens: mp.MaxTokens}
}

// mergeAgentModelParams is the single persistence seam for model_params,
// introduced by commit 2b057e15 (Q1 fix) for updateAgent and reused here by
// createAgent so the two paths cannot drift — a createAgent that silently
// dropped model_params would be exactly the same ADR-037 anti-pattern the
// Q1 fix closed for PUT. Field-level merge: only the sub-fields the caller
// actually sent overwrite the persisted value, so a partial patch (e.g.
// only max_tokens) does not clobber an existing temperature. existing may
// be nil (e.g. on create, or an agent with no prior override).
func mergeAgentModelParams(existing *config.AgentModelParams, in *agentModelParamsInput) *config.AgentModelParams {
	if in == nil {
		return existing
	}
	merged := &config.AgentModelParams{}
	if existing != nil {
		cp := *existing
		merged = &cp
	}
	if in.Temperature != nil {
		v := *in.Temperature
		merged.Temperature = &v
	}
	if in.MaxTokens != nil {
		v := *in.MaxTokens
		merged.MaxTokens = &v
	}
	return merged
}

// deleteAgent handles DELETE /api/v1/agents/{id}.
// Removes the agent from config.json and reloads the live config.
// Core (locked) agents cannot be deleted (403).
// deleteCascadeStore is the live shared session store as the cascade's narrow
// interface - a true nil interface when there is none (never a typed-nil).
func (a *restAPI) deleteCascadeStore() systools.AgentSessionStore {
	if s := a.agentLoop.GetSessionStore(); s != nil {
		return s
	}
	return nil
}

// The activation messages of an agent deleted from storage whose runtime
// reload failed or was not confirmed: the normal delete's answer, and the
// undo's reload_failed warning (CA ruling 225: the same plain text).
const (
	agentDeleteActivationFailedMessage      = "agent was deleted from storage but runtime activation failed; retry reload before treating it as inactive"
	agentDeleteActivationUnconfirmedMessage = "agent was deleted from storage but runtime activation was not confirmed"
)

func (a *restAPI) deleteAgent(w http.ResponseWriter, r *http.Request, id string) {
	cfg := a.agentLoop.GetConfig()
	var found *config.AgentConfig
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID == id {
			found = &cfg.Agents.List[i]
			break
		}
	}
	if found == nil {
		jsonErr(w, http.StatusNotFound, fmt.Sprintf("agent %q not found", id))
		return
	}
	// ADR-049 D3: System Agents (the Judge) are non-deletable. Checked BEFORE the
	// locked 403 because a System Agent is also locked — the spec requires the
	// system-specific 400 ("not deletable"), not the generic locked 403.
	if found.IsSystem() {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "system agents are not deletable",
			"code":  "system_agent_undeletable",
		})
		return
	}
	if found.Locked {
		// Surface the contract's "agent_locked" error code so the SPA can
		// distinguish the locked-agent 403 from generic forbidden. JSON shape
		// mirrors the ErrorResponse schema: { error, code }.
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "cannot delete a locked (core) agent",
			"code":  "agent_locked",
		})
		return
	}
	// ADR-049 D4/FR-065: an agent owning >=1 active (State=running) Plan
	// cannot be deleted outright — the plan engine has no owner left to wake
	// at its next decision point, which would silently stall the loop. The
	// operator must stop/reassign the plan(s) first (or disable the agent,
	// which pauses them instead — see the workspace member-heartbeat
	// enable/disable path in rest_workspaces.go, this codebase's only
	// per-agent enable/disable toggle). Checked before the destructive config
	// write below. Nil-safe: a pre-boot/degraded engine (not yet wired) is a
	// legitimate skip (Wave 2-C1's plan feature simply isn't available in
	// this process), not a fail-open on real data. When the engine IS wired,
	// HasActivePlansOwnedBy fails CLOSED on a plan-store read error (fix-wave
	// finding 1) — this handler mirrors that by refusing the delete (503)
	// rather than treating "could not verify" as "no active plans".
	if pe := agent.GetPlanEngine(a.agentLoop); pe != nil {
		hasActive, err := pe.HasActivePlansOwnedBy(id)
		if err != nil {
			logsafeError("delete agent: could not verify active plan ownership", "agent_id", id, "error", err)
			jsonErr(w, http.StatusServiceUnavailable,
				"could not verify plan ownership; try again")
			return
		}
		if hasActive {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "agent owns active plans; stop or reassign them before deleting this agent",
				"code":  "agent_owns_active_plans",
			})
			return
		}
	}
	// Snapshot the audit fields BEFORE we mutate config.json — `found` still
	// points into the in-memory config and the safeUpdateConfigJSON callback
	// runs before the reload returns.
	deletedName := found.Name
	deletedType := string(found.Type)
	// w5-integration (US-5.5/B-20): snapshot the agent's mailbox pairs BEFORE
	// deletion — after the reload below, each pair's private Mail state gets
	// the same truthful cascade a direct mailbox removal gets.
	deletedMailboxPairs := make([]string, 0, len(cfg.Mailboxes[id]))
	if byWorkspace, ok := cfg.Mailboxes[id]; ok {
		for wsID, mb := range byWorkspace {
			if mb.Enabled {
				deletedMailboxPairs = append(deletedMailboxPairs, wsID)
			}
		}
	}
	revision := r.URL.Query().Get("revision")
	// FR-037/C-DELETE: refuse a malformed revision BEFORE any destructive
	// cleanup, so a bad request never removes owned data (mirrors the
	// delete_agent tool's agentstore.ValidateRevision precondition).
	if err := agentstore.ValidateRevision(revision); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Final-gate H1: a stale revision is refused here too, BEFORE the goals are
	// ended (that is destructive as well) and before the shared cascade runs.
	if err := systools.CheckAgentDeleteRevision(a.homePath, id, revision); err != nil {
		if errors.Is(err, agentstore.ErrRevisionConflict) {
			jsonErr(w, http.StatusConflict, err.Error())
			return
		}
		// A read failure carries a file path: fixed text to the client, the cause
		// to the server log. Nothing has been destroyed yet.
		jsonServerFailure(w, http.StatusInternalServerError, "the agent record could not be read before deleting it", err)
		return
	}
	// UAT E-3 / ADR-086 D9: end the active goals this agent was working as an
	// honest `cleared` transition naming the deleted agent — never leave them
	// active for the keeper to push at a missing agent (which re-homed them
	// onto the default agent), and never erase them.
	//
	// FR-037/C-DELETE ordering: this MUST run BEFORE the shared cleanup cascade
	// below, because that cascade deletes the agent's solely-owned sessions and
	// goal ownership is resolved FROM the session (EndGoalsOfDeletedAgent →
	// goalWorkingAgentID → session meta). Ending the goals after the sessions
	// are gone would leave every goal stuck active with no way to name its
	// owner. Ending them first is idempotent — a retried Delete finds no active
	// goal left and is a no-op.
	//
	// A failure here is logged at Error rather than failing the request; goals
	// that could not be ended stay active and are named in the error.
	if ended, gerr := a.agentLoop.EndGoalsOfDeletedAgent(id, deletedName); gerr != nil {
		logsafeError("rest: deleteAgent: could not end every active goal the deleted agent was working",
			"agent_id", id, "goals_ended", ended, "error", gerr)
	} else if ended > 0 {
		logsafeInfo("rest: deleteAgent: ended the deleted agent's active goals", "agent_id", id, "goals_ended", ended)
	}
	// ADR-054 D2/D6 rule 5/§11 checklist item 2 + FR-037/C-DELETE: the agent's
	// owned data is cleaned FIRST and its entity record (entities/agents/
	// <id>.json, via the agent store — not by splicing config.json's
	// agents.list) removed LAST, through the SAME shared cascade the delete_agent
	// tool runs (pkg/sysagent/tools::RunAgentDeleteCascade) so the two entry
	// points cannot drift on the order (spec §C-DELETE: "UI/tool/API same
	// cleanup-first/record-last cascade"). A cleanup failure leaves the record
	// visible and the same Delete retries idempotently — the honest
	// partly-deleted result the SPA's DeleteAgentControl consumes. Dangling
	// referrers (bindings, mailboxes, workspace core_team) are surfaced for
	// repair per D6 rule 2, never silently pruned here.
	cascade := systools.RunAgentDeleteCascade(a.homePath, id, revision, a.deleteCascadeStore(),
		func(sessionID string) string {
			return a.stopBeforeDeleteFor(r.Context(), sessionID, actorUsername(r))
		}, systools.WebsiteLoginCleanup(a.credStore, a.homePath, a.auditor, requestUsername(r), ""))
	if cascade.CleanupFailed {
		writeAgentDeletePartial(w, id, "cleanup", cascade.Warnings)
		return
	}
	deletion := cascade.Deletion
	if err := cascade.DeletionErr; err != nil {
		if errors.Is(err, agentstore.ErrInvalidRevision) {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, agentstore.ErrRevisionConflict) {
			jsonErr(w, http.StatusConflict, err.Error())
			return
		}
		logsafeError("rest: deleteAgent: delete agent entity record failed", "agent_id", id, "error", err)
		writeConfigurationMutationFailure(w, deletion)
		return
	}
	// C-26: a deleted agent's timed allowances end with it, and its live
	// egress tokens are revoked.
	a.agentLoop.EndAgentAllowances(id)
	// Tell the roster regression guard this shrink was INTENTIONAL before the
	// reload below re-reads the store. Deleting the last agent legitimately
	// empties the roster, which is otherwise indistinguishable from the store
	// failing — see forgetRosterBaseline's doc comment. Without this the
	// post-delete reload is rejected and the in-memory roster keeps serving
	// the agent we just deleted from disk.
	forgetRosterBaseline(a.homePath)
	// Reload the live config so the deleted agent is no longer in memory.
	// triggerReloadAndWait polls until reload completes (or 5s deadline) so the in-memory config is
	// updated before the state response is sent back to the caller (prevents a
	// race where an immediate GET /sessions/:id still sees agent_removed=false).
	activation := agentstore.ActivationActive
	var activationMessage string
	if confirmed, err := a.triggerReloadAndWaitOutcome(); err != nil {
		logsafeError("rest: deleteAgent: reload failed", "agent_id", id, "error", err)
		activation = agentstore.ActivationFailed
		activationMessage = agentDeleteActivationFailedMessage
	} else if !confirmed {
		logsafeWarn("rest: deleteAgent: reload did not confirm within the poll window; "+
			"deleted agent may still be resolvable in the runtime registry", "agent_id", id)
		activation = agentstore.ActivationFailed
		activationMessage = agentDeleteActivationUnconfirmedMessage
	}
	// w5-integration (US-5.5/B-20): cascade every deleted pair's private
	// Mail state — epoch advance, grant revocation, cache subtree + watcher
	// state purge. The response shape (ConfigurationMutationState) cannot
	// carry per-pair mail-cleanup outcomes — a disclosed contract gap in the
	// wave report: a failed step is logged with its safe code and stays
	// retryable through the intent it keeps, never logged into a success.
	for _, wsID := range deletedMailboxPairs {
		a.runMailboxRemovalCascade(id, wsID)
	}
	// Deny every tool approval the deleted agent is still waiting on. Left
	// pending, each one keeps its turn blocked and its dialog open in every
	// tab until the approval timeout, offering an Approve that would run a
	// tool for an agent that no longer exists. The registry's resolution
	// listener broadcasts tool_approval_resolved, so every tab drops it.
	if a.approvalReg != nil {
		a.approvalReg.cancelAllPendingForAgent(id, denialReasonCancel)
	}
	// Audit the destructive action. Emitted after the write succeeds; a
	// failed audit write is logged (not silently discarded) so audit-log
	// gaps stay visible. The auditor is nil only in unit-test fixtures
	// where audit isn't wired; the pre-existing workspace handlers use the
	// same nil-guard pattern.
	if a.auditor != nil {
		if err := a.auditor.Log(&audit.Entry{
			Event:    "agent.delete",
			Decision: audit.DecisionAllow,
			AgentID:  id,
			Details: map[string]any{
				"agent_id":   id,
				"agent_type": deletedType,
				"agent_name": deletedName,
			},
		}); err != nil {
			logsafeWarn("audit write failed", "event", "agent.delete", "agent_id", id, "error", err)
		}
	}
	// O6 — drop any heartbeat schedule the deleted agent owned (the reconciler
	// removes heartbeat jobs whose agent is no longer in config).
	a.reconcileHeartbeatSchedules()
	response := gen.ConfigurationMutationState{
		PersistenceStatus: gen.ConfigurationMutationStatePersistenceStatus(deletion.PersistenceStatus),
		ActivationStatus:  gen.ConfigurationMutationStateActivationStatus(activation),
		Revision:          deletion.Revision,
		ChangedFields:     deletion.ChangedFields,
	}
	if activationMessage != "" {
		response.Message = &activationMessage
	}
	writeJSON(w, http.StatusOK, response)
}

// cliDetectAll is the detection function used by HandleSystemCliDetect. It is a
// package-level var (rather than a direct clidetect.DetectAll call) so unit
// tests can swap in a deterministic map without depending on the host layout.
// In production this is always clidetect.DetectAll.
var cliDetectAll = clidetect.DetectAll

// HandleSystemCliDetect handles GET /api/v1/system/cli-detect.
//
// Reports, per external-CLI runner (claude-code / codex / opencode), whether the
// binary is installed and — when it is — its absolute resolved path and how it
// was located ("path" via the gateway $PATH, "well-known" via a curated per-OS
// install-dir scan). The web app receives live detection through the
// Settings → Third-party agents view, not by calling this endpoint. It
// pre-fills an unsaved Program path from link_path when present, otherwise path.
//
// Pure-Go filesystem probe — detection NEVER spawns a subprocess (FR-004) and is
// unaudited by design: no caller-supplied path is executed here (auditing is
// reserved for cli-validate, which does spawn). withAuth only.
func (a *restAPI) HandleSystemCliDetect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	all := cliDetectAll()

	var resp gen.CliDetect

	c := all["claude-code"]
	resp.Claude.Installed = c.Installed
	if c.Installed {
		resp.Claude.Path = strPtr(c.Path)
		if wire := cliDetectSourceWire(c.Source); wire != "" {
			src := gen.CliDetectClaudeSource(wire)
			resp.Claude.Source = &src
		}
	}

	cx := all["codex"]
	resp.Codex.Installed = cx.Installed
	if cx.Installed {
		resp.Codex.Path = strPtr(cx.Path)
		if wire := cliDetectSourceWire(cx.Source); wire != "" {
			src := gen.CliDetectCodexSource(wire)
			resp.Codex.Source = &src
		}
	}

	oc := all["opencode"]
	resp.Opencode.Installed = oc.Installed
	if oc.Installed {
		resp.Opencode.Path = strPtr(oc.Path)
		if wire := cliDetectSourceWire(oc.Source); wire != "" {
			src := gen.CliDetectOpencodeSource(wire)
			resp.Opencode.Source = &src
		}
	}

	jsonOK(w, resp)
}

// cliDetectSourceWire validates a clidetect.Source against the known set and
// returns its wire string, or "" for an unexpected value. The detector only ever
// emits the two known sources, so this is defense-in-depth: a future/unknown
// value normalizes to an omitted Source rather than being reflected onto the
// wire enum unvalidated.
func cliDetectSourceWire(s clidetect.Source) string {
	switch s {
	case clidetect.SourcePath, clidetect.SourceWellKnown:
		return string(s)
	default:
		return ""
	}
}

// isExternalSubagent reports whether the persisted agent is a subagent_3p
// (an External-CLI worker). Subagent (native worker) returns false; Main /
// core / system return false; only subagent_3p returns true.
func isExternalSubagent(ac config.AgentConfig) bool {
	if ac.Type != config.AgentTypeWorker {
		return false
	}
	if ac.Subagents == nil || ac.Subagents.Executor == nil {
		return false
	}
	return ac.Subagents.Executor.EffectiveKind() == config.ExecutorKindExternalCLI
}
