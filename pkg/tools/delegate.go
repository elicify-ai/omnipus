package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// ADR-036 / docs/internal/specs/agent-delegation-spec.md — `delegate` is the
// single, unified delegation tool. It replaces the formerly-separate `spawn`,
// `run_subagent`, and `check_spawn_status` tools with one tool and one schema.
//
// FR-D2 (the bug this merge exists to fix): before this merge, `spawn` ran the
// child turn directly in a goroutine, entirely bypassing the legacy
// SubagentManager.tasks map that `check_spawn_status` read from —
// checking on a spawn-created task always reported "no subagents have been
// spawned yet." DelegateTool grew its own `tasks`/`sessionIndex` maps as the
// FR-D2 fix's SINGLE state store, keyed by a task_id the tool itself minted.
//
// ADR-091 superseded that store: the launcher migration (delegate_run.go's
// executeRun/launchAndDispatch) moved dispatch onto steer.SessionLauncher —
// the one session-launch primitive every session type now shares — which
// writes only the durable session.LifecycleRecord, never the legacy tasks
// map. `action:"status"` (and every other parent-side action) now reads
// that same durable record by session_id; the tasks/sessionIndex maps and
// their task_id addressing were deleted with the last caller that wrote
// them, closing the FR-D2 problem this comment used to describe a
// different way (a second, disconnected store) permanently rather than
// reopening it.

// ContextSnapshot is the discretionary portion of the ADR-053 curated
// context snapshot: parent-named artifact references, not contents, plus
// optional notes.
type ContextSnapshot struct {
	References []string
	Notes      string
}

// delegateSessionIDCtxKey is the context key carrying a child turn's own
// ADR-053 durable session_id (distinct from the shared transcript session
// id — pkg/tools.ToolTranscriptSessionID). Defined here (not
// pkg/tools/base.go, outside this wave's write-set) following the exact
// same WithX/ToolX accessor-pair convention every other per-turn context
// carrier in this package already uses.
type delegateSessionIDCtxKey struct{}

// WithDelegateSessionID returns a child context carrying the durable
// ADR-053 session_id for the turn currently executing. Carried on the child's
// own turn context, so a child's OWN tool calls (message_parent, and any
// future session-aware tool) can resolve their own durable identity without
// conflating it with the shared transcript session id.
//
// GUARD: the "" no-op is silence, not a clean stamp — a turn's base ctx must
// never already carry the delegate-session-id key from a DIFFERENT
// turn/session, or an unstamped turn (id "") would silently INHERIT the base
// ctx's id: a wrong delegate-session-id, not an absent one, and nothing
// would error. Every production turn's base ctx is detached
// (Background-derived) before turn-context construction stamps it.
func WithDelegateSessionID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, delegateSessionIDCtxKey{}, id)
}

// ToolDelegateSessionID extracts the durable ADR-053 session_id from ctx,
// or "" if unset (a root/non-delegated turn).
func ToolDelegateSessionID(ctx context.Context) string {
	v, _ := ctx.Value(delegateSessionIDCtxKey{}).(string)
	return v
}

// DelegateAgentRegistry is a minimal interface for resolving whether a
// delegation target dispatches natively (inside the Omnipus agent loop) or
// via an external CLI runner (subagent_3p: claude-code/codex/opencode).
// DelegateTool consults this at task-creation time (W2) to decide whether a
// background task is eligible for a live in-flight transcript snapshot
// under action:"status". The verdict is persisted as
// session.LifecycleRecord.Is3P (pkg/session/lifecycle.go) and read back from
// the durable record on every later action — ADR-091 deleted the in-process
// DelegateTaskState this classification used to be stamped on.
//
// Satisfied by *agent.AgentRegistry; defined as an interface here to avoid
// an import cycle (tools -> agent -> tools).
type DelegateAgentRegistry interface {
	// IsExternalCLI reports whether agentID resolves to dispatch kind
	// "external-cli" (subagent_3p). Returns false (native) for an unknown or
	// empty agentID.
	IsExternalCLI(agentID string) bool
}

// DelegateSessionStore is the subset of *session.UnifiedStore DelegateTool
// needs to read back a running native task's own transcript entries for
// action:"status" (W2). Defined as an interface to decouple from the
// concrete store type.
type DelegateSessionStore interface {
	// ReadTranscript returns all transcript entries for the session.
	ReadTranscript(sessionID string) ([]session.TranscriptEntry, error)
}

// ToolCallProgressSnapshot is DelegateProgressReader's read-side value type
// (G1 fix): a point-in-time view of a running native delegate's live
// tool-call-argument stream, as recorded turn-side by
// agent.turnState.recordToolCallProgress. It deliberately carries no
// argument CONTENT — see protocoltypes.ToolCallProgress's own doc comment,
// which this mirrors on the read side of the tools<->agent boundary — only
// enough to answer "is this still making forward progress, and on what?".
type ToolCallProgressSnapshot struct {
	// Name is the tool being called, once the stream has revealed it. May be
	// empty for the first few deltas of a call.
	Name string
	// ArgsBytes is the byte count accumulated so far for the tool call that
	// produced the most recent delta. Zero when the most recent delta was
	// reasoning rather than a tool-call argument.
	ArgsBytes int
	// TotalArgsBytes is the byte count accumulated across every tool call in
	// the current LLM response so far (may exceed ArgsBytes when more than
	// one tool call is in flight in the same response).
	TotalArgsBytes int
	// ReasoningBytes is the reasoning ("thinking") byte count streamed so far
	// in the current LLM response. A count only — the reasoning text is never
	// recorded (see protocoltypes.ToolCallProgress).
	ReasoningBytes int
	// LastActivity is the wall-clock time of the most recent recorded delta.
	// Zero when no progress has ever been recorded for the turn.
	LastActivity time.Time
	// Age is time.Since(LastActivity), computed once at snapshot time so a
	// caller renders a stable value even if it takes a moment to format the
	// response.
	Age time.Duration
}

// DelegateProgressReader is the seam action:"status" (G1 fix) reads a
// running native delegate's LIVE tool-call-argument progress through —
// distinct from DelegateSessionStore.ReadTranscript above, which only ever
// sees data already flushed to the PERSISTED transcript at full-LLM-round
// completion. A model spending tens of seconds streaming a large tool-call
// argument (a multi-kilobyte SVG body, a long file write) produces nothing
// on that persisted path until the round finishes — recentActivityLines
// alone is blind to precisely the window a status poll most needs
// visibility into, which is what let an orchestrator conclude a
// still-working child had hung and kill it mid-write (see
// protocoltypes.ToolCallProgress's doc comment for the full incident).
//
// Implemented by *agent.AgentLoop (ToolCallProgressForSession, turn.go) and
// wired via SetProgressReader at DelegateTool construction time (loop.go),
// mirroring every other tools<->agent seam this tool already has
// (the steer.SessionLauncher seam, DelegateAgentRegistry, DelegateSessionStore) to avoid a
// tools<->agent import cycle: pkg/agent already imports pkg/tools, so the
// dependency can only run tools->agent as an interface, never the reverse as
// a concrete type.
type DelegateProgressReader interface {
	// ProgressForSession returns the live progress snapshot for the turn
	// registered under sessionKey — expected to be the delegate session id
	// (session.LifecycleRecord.SessionID, the id `action:"run"` returns and
	// every later action addresses) — and false when no turn is registered
	// under that key, or one is but has not yet recorded any
	// tool-call-argument progress.
	ProgressForSession(sessionKey string) (ToolCallProgressSnapshot, bool)
}

// DelegateTool is the unified delegation tool (FR-D1). Any agent — including
// the main/orchestrating agent — uses this exact tool; access is governed
// solely by the delegation-policy gate (trust set, modes, depth), never by
// tool-registration role restriction (FR-D4).
type DelegateTool struct {
	BaseTool

	launcher steer.SessionLauncher

	// getAgentRegistry, when set, resolves the live agent registry used to
	// classify a delegation target as native or external-CLI at
	// task-creation time (W2). Called at task-creation time (not
	// construction time) so hot reloads are reflected automatically. A nil/unset
	// resolver leaves every task's Is3P at its zero value (false — treated
	// as native), matching the pre-W2 behavior for anyone who doesn't wire
	// it (e.g. this file's existing unit tests).
	getAgentRegistry func() DelegateAgentRegistry
	// sessionStore, when set, is read from by action:"status" (W2) to build
	// a running native task's recent-activity snapshot. A nil/unset store
	// degrades gracefully — status falls back to the prompt-only summary it
	// already returned before this feature.
	sessionStore DelegateSessionStore

	// progressReader, when set via SetProgressReader, is read from by
	// action:"status" (G1 fix) to report a running native task's LIVE
	// tool-call-argument progress — see DelegateProgressReader's doc
	// comment for why this is a separate seam from sessionStore above
	// (persisted transcript vs. live in-memory turn state). A nil/unset
	// reader degrades gracefully — status falls back to sessionStore's
	// persisted-transcript snapshot alone, matching pre-G1 behavior.
	progressReader DelegateProgressReader

	// sessionManager, when set via SetSessionManager, is the shared
	// *SessionManager (pkg/tools/session.go — same package, no interface
	// indirection needed) executeStopAll uses to kill a stopped child's
	// OWN background bash/exec shells (ADR-057 FR-028/BDD-29): "delegate
	// action=cancel MUST kill that child's background shells (today no such
	// call exists on that path)". This is deliberately independent of, and
	// does not replace, U15's RequestCancel/Stop-button cascade
	// (pkg/agent/cancel.go's resolveBackgroundKillSessionIDs loop over
	// hooks.KillBackgroundSessions) — that path fires on a chat-wide Stop
	// click and walks the FULL descendant subtree; this one fires on a
	// delegate(action="stop_all") tool call targeting exactly one child
	// session (BDD-29's scope is "that child's" shells, not its subtree,
	// matching ScopeSelfOnly's own single-target semantics — see
	// SetStopHook's doc comment). Reuses the SAME KillAllForSessions
	// primitive U16 exposes rather than re-deriving a second, parallel
	// descendant walk. A nil sessionManager (SetSessionManager never
	// called) is a silent no-op, matching every other optional capability
	// this tool accepts via a setter.
	sessionManager *SessionManager

	// ownershipWalkMaxDepth bounds the ancestor-chain walk
	// verifyCallerOwnsSession performs (FR-039/BDD-43) — see
	// SetOwnershipWalkMaxDepth and defaultOwnershipWalkMaxDepth.
	ownershipWalkMaxDepth int

	// delegationDenyBackground applies the full delegation-policy gate
	// (FR-6.2: trust set + mode("background") + depth) for async=true calls.
	// This is the ONLY gate for the background mode (ADR-037 retired the
	// legacy trust-only allowlistCheck fallback — it was only ever consulted
	// when this was nil, which never happens in production wiring).
	delegationDenyBackground func(ctx context.Context, targetAgentID string) *DelegationDenial

	// --- ADR-053 §5.1 corrected delegate action set (run|status|inbox|
	// inbox_ack|steer|respond|cancel|follow_up|peek) ---

	// lifecycle is the durable S2 session-lifecycle store (pkg/session).
	// Required for every action beyond legacy run/status.
	lifecycle MessageParentLifecycleStore
	// unified is the shared UnifiedStore holding every delegate child's
	// chat-transcript meta.json (SteerLauncher mints it there — both
	// launchOrdinaryRoot's NewSession and launchSteered's
	// CreateSessionWithID read the same al.GetSessionStore() instance), so
	// transitionLifecycle can mirror terminal transitions onto it (issue
	// #947 defect 2). Unset (nil, the pre-#947 state) skips the mirror —
	// the same "no chat-transcript meta" tolerance
	// session.TransitionSession already defines for nil.
	unified *session.UnifiedStore
	// inbox is the durable S3 child->parent message inbox (D16, pkg/session).
	inbox DelegateInboxStore
	// steering delivers a parent->child steer/respond into the child's
	// steering-queue scope (generalizes pkg/agent/steering.go's existing
	// mechanism — see DelegateSteeringSink's doc comment).
	steering DelegateSteeringSink
	// stop is the ONE session Stop (founder decision 2026-10-05), the same
	// method a person's Stop all uses: AgentLoop.StopDelegatedTree, wired in
	// pkg/agent/session_messaging_wire.go. Injected to avoid a tools<->agent
	// import cycle. It returns every session id the stop REACHED; an empty
	// slice is the miss signal executeStopAll uses for its TOCTOU window.
	stop func(sessionKey string, by steer.Principal, hint string) ([]string, error)
	// finalRead marks a helper's final hand-back as received by its direct
	// parent when a delegate status or inbox poll showed it, so the
	// hand-back wake does not deliver the same result a second time (D5:
	// exactly once). Wired to the agent loop's consumed-marker writer in
	// pkg/agent/session_messaging_wire.go.
	// It reports whether the final had already been received before (by
	// its hand-back wake or an earlier poll).
	finalRead func(parentSessionID, agentID, messageID string) (alreadyReceived bool, err error)

	// sessionMessagingEnabled, when set via SetSessionMessagingEnabled, is the
	// live-read FR-196 kill switch (session_messaging.enabled) for the SYNC
	// session-messaging-plane actions (inbox/inbox_ack/steer/respond/cancel/
	// follow_up/peek). The async consumer honors the same switch per event;
	// without this guard those actions bypassed it (calling
	// EnqueueSteeringMessage / inbox directly).
	//
	// sessionMessagingWired tracks whether SetSessionMessagingEnabled was
	// EVER called, so an unwired tool fails CLOSED on the kill switch rather
	// than fail-open (silent-failure hunter #12 — fix B.5). The FR-196
	// kill switch is a security boundary; an unwired production tool is a
	// configuration bug, not a permission grant.
	sessionMessagingEnabled func() bool
	sessionMessagingWired   atomic.Bool

	// steerRateMu/steerRateWindows back the steer/respond rate cap (ADR-053
	// §Contract Surface "Caps": 6/min, 16 KiB — session_messaging.steer_rate/
	// steer_body), keyed by target session_id. Mirrors
	// session.MessageInboxStore's own in-memory sliding-window rate-limiter
	// pattern exactly, kept local to this tool rather than shared so a
	// steer-rate breach never touches the durable inbox store's own state.
	steerRateMu      sync.Mutex
	steerRateWindows map[string][]time.Time
	steerRatePerMin  int
	steerBodyBytes   int

	// now is overridable for deterministic tests.
	now func() time.Time
}

// SetSessionLauncher installs ADR-091's one session-launch primitive. The
// delegate run front refuses to launch while this dependency is absent.
func (t *DelegateTool) SetSessionLauncher(launcher steer.SessionLauncher) {
	t.launcher = launcher
}

// Compile-time check: DelegateTool implements JobSessionResolver (#583).
var _ JobSessionResolver = (*DelegateTool)(nil)

// NewDelegateTool constructs a DelegateTool.
//
// The three parameters are vestigial: they mirrored the values the retired
// SubagentManager carried for its callers (agent.Model / agent.MaxTokens /
// agent.Temperature at the call site), and the fields they were stored in
// were never read again once ADR-091 moved dispatch onto
// steer.SessionLauncher, which resolves the child's model and sampling
// parameters from the TARGET agent's own configuration. The fields are
// deleted; the parameters survive only until pkg/agent/loop_wire.go and
// pkg/tools/general_builtin_catalog.go — the two production call sites, both
// outside this lane's ownership — drop them.
func NewDelegateTool(_ string, _ int, _ float64) *DelegateTool {
	return &DelegateTool{
		now:              time.Now,
		steerRateWindows: make(map[string][]time.Time),
		steerRatePerMin:  session.DefaultSteerRatePerMinute,
		steerBodyBytes:   session.DefaultSteerBodyBytes,
	}
}

// SetLifecycleStore installs the durable S2 session-lifecycle store.
// Required for inbox/inbox_ack/steer/respond/cancel/follow_up/peek — those
// actions return a clear "not configured" error when this is unset.
func (t *DelegateTool) SetLifecycleStore(store MessageParentLifecycleStore) {
	t.lifecycle = store
}

// SetUnifiedStore installs the shared UnifiedStore whose sessions/<id>/meta.json
// transitionLifecycle mirrors terminal transitions onto (issue #947 defect 2).
// Wired by wireSessionMessagingForAgent next to SetLifecycleStore. A nil store
// (an unwired tool, or a harness that never constructed the shared store) keeps
// the pre-#947 behaviour: the lifecycle write proceeds, the mirror is skipped.
func (t *DelegateTool) SetUnifiedStore(us *session.UnifiedStore) {
	t.unified = us
}

// SetMessageInbox installs the durable S3 child->parent message inbox.
func (t *DelegateTool) SetMessageInbox(inbox DelegateInboxStore) {
	t.inbox = inbox
}

// SetSteeringSink installs the parent->child steer/respond delivery
// mechanism (generalizes pkg/agent/steering.go's existing queue).
func (t *DelegateTool) SetSteeringSink(sink DelegateSteeringSink) {
	t.steering = sink
}

// SetSessionMessagingEnabled installs the live FR-196 kill-switch reader for
// the SYNC session-messaging-plane actions (arch-M2 review): when the returned
// bool is false, inbox/inbox_ack/steer/respond/cancel/follow_up/peek fail
// closed with a clear "plane disabled" error instead of bypassing the kill
// switch the async consumer already honors. Wired live (re-reads config per
// call) by wireSessionMessagingForAgent. run/status are delegation-spawn/query
// actions and are intentionally NOT gated.
func (t *DelegateTool) SetSessionMessagingEnabled(fn func() bool) {
	t.sessionMessagingEnabled = fn
	// Mark the tool as wired regardless of whether fn is nil — once the
	// gateway has explicitly installed a reader (even one that always
	// returns false), the wiring has been acknowledged and we honor the
	// closure's verdict rather than falling through to the fail-closed
	// default below.
	t.sessionMessagingWired.Store(true)
}

// sessionMessagingPlaneEnabled reports whether the session-messaging plane is
// live for the SYNC action surface. An UNWIRED tool (SetSessionMessagingEnabled
// never called — e.g. a bare unit test that did not configure the kill switch)
// fails CLOSED, matching the FR-196 security boundary's "no silent default"
// posture (silent-failure hunter #12 — fix B.5). The wired-but-nil case is
// the explicit "always disabled" sentinel the gateway uses to ship a build-
// time kill.
func (t *DelegateTool) sessionMessagingPlaneEnabled() bool {
	if !t.sessionMessagingWired.Load() {
		// Unwired = fail closed (no silent fail-open on a security boundary).
		return false
	}
	if t.sessionMessagingEnabled == nil {
		// Wired with a nil closure = explicit "always disabled" sentinel.
		return false
	}
	return t.sessionMessagingEnabled()
}

// isSessionMessagingAction reports whether a delegate action touches the
// session-messaging plane (the FR-196 kill-switch surface). run/status spawn /
// query delegation and are intentionally NOT gated. Kept as a helper so the
// guard and its action set have one source of truth.
func isSessionMessagingAction(action string) bool {
	switch action {
	case "inbox", "inbox_ack", "steer", "respond", "stop_all", "clear_goal", "resume", "redirect", "peek":
		return true
	}
	return false
}

// SetStopHook installs the one Stop (stop_all). It returns the session ids
// the stop actually REACHED, which is how executeStopAll tells "I stopped
// something" from "there was nothing to stop". An unwired hook makes stop_all
// a visible error; the tool never falls back to writing state itself.
//
// The canonical wiring (pkg/agent/session_messaging_wire.go) is
// AgentLoop.StopDelegatedTree: the durable cascade over the parent-child
// edge, polite stop at once, forced stop 3 s later, landing only by each
// selected execution's owner.
//
// `by` is the principal the stop is recorded against — it lands on the
// durable Stop marker and note and is what the UI and the audit trail show
// as who stopped the session. executeStopAll derives it from
// verifyCallerPrincipal, never manufactures it.
//
// WARNING — the hook MUST be invoked with the delegate's sessionKey
// (== delegateSessionID, the caller-facing id this tool returns from run and
// accepts on every subsequent stop_all/steer/respond/peek), NEVER the parent
// chat's transcriptSessionID/routingSessionID.
func (t *DelegateTool) SetStopHook(stop func(sessionKey string, by steer.Principal, hint string) ([]string, error)) {
	t.stop = stop
}

// SetFinalReadHook installs the writer that records a polled final hand-back
// as received (see the finalRead field).
func (t *DelegateTool) SetFinalReadHook(finalRead func(parentSessionID, agentID, messageID string) (bool, error)) {
	t.finalRead = finalRead
}

// SetClock overrides the tool's time source for deterministic tests.
func (t *DelegateTool) SetClock(now func() time.Time) {
	if now != nil {
		t.now = now
	}
}

// SetSteerCaps overrides the steer/respond rate (per-minute) and body
// (bytes) caps (session_messaging.steer_rate/steer_body, FR-195).
// Zero/negative values fall back to the ADR §Contract Surface defaults.
func (t *DelegateTool) SetSteerCaps(ratePerMinute, bodyBytes int) {
	t.steerRatePerMin = ratePerMinute
	t.steerBodyBytes = bodyBytes
}

// DelegateSteeringSink lands a parent->child steer/respond message in the
// child's steering-queue scope at its next tool boundary. Satisfied by
// *agent.AgentLoop (via its EnqueueSteeringMessage wrapper — see
// pkg/agent/steering.go); defined as an interface here to avoid a
// tools<->agent import cycle.
//
// EnqueueSteeringMessage returns the resolved correlation id — correlationID
// echoed back when the caller supplied one, otherwise a server-assigned
// reference (SubagentStateFrame.yaml's own steering_receipt.correlation_id
// wording) — so executeSteer (delegate_followup.go) can hand it back to the
// steerer: a steering_receipt (issue #870) the parent cannot correlate to
// the instruction it sent is decoration, not a receipt.
type DelegateSteeringSink interface {
	EnqueueSteeringMessage(scope, agentID string, msg providers.Message, correlationID string) (string, error)
}

// SetAgentRegistry installs the live agent-registry lookup (W2) DelegateTool
// uses at task-creation time to classify a delegation target as native or
// external-CLI (persisted as session.LifecycleRecord.Is3P). getRegistry is called at
// task-creation time, not construction time, so hot reloads are reflected
// automatically — see the getAgentRegistry field doc.
func (t *DelegateTool) SetAgentRegistry(getRegistry func() DelegateAgentRegistry) {
	t.getAgentRegistry = getRegistry
}

// SetSessionStore installs the transcript store DelegateTool reads from to
// build a running native task's recent-activity snapshot under
// action:"status" (W2). See the sessionStore field doc.
func (t *DelegateTool) SetSessionStore(store DelegateSessionStore) {
	t.sessionStore = store
}

// SetProgressReader installs the DelegateProgressReader action:"status"
// (G1 fix) reads a running native task's live tool-call-argument progress
// from. See the progressReader field and DelegateProgressReader's doc
// comments for what this adds over sessionStore above. A nil reader (never
// called) leaves action:"status" behaving exactly as before this fix.
func (t *DelegateTool) SetProgressReader(reader DelegateProgressReader) {
	t.progressReader = reader
}

// SetSessionManager installs the shared *SessionManager executeStopAll uses
// to kill a cancelled child's own background shells (FR-028/BDD-29). See
// the sessionManager field doc. A nil sessionManager (never called) leaves
// action="stop_all" behaving exactly as before this fix — a silent no-op on
// this specific side effect, matching every other optional capability.
func (t *DelegateTool) SetSessionManager(sm *SessionManager) {
	t.sessionManager = sm
}

// defaultOwnershipWalkMaxDepth bounds the ancestor-chain walk
// verifyCallerOwnsSession performs (FR-039/BDD-43) when
// SetOwnershipWalkMaxDepth is never called. pkg/tools cannot reference
// pkg/agent's own safety-backstop delegation-depth default directly, so this
// is a same-valued, independently-declared constant.
const defaultOwnershipWalkMaxDepth = 10

// SetOwnershipWalkMaxDepth overrides the ancestor-chain walk's depth bound
// (FR-039). Zero/negative values fall back to defaultOwnershipWalkMaxDepth.
//
// Production wiring resolves performance.max_delegation_depth through the
// shared effective-depth function before calling this setter. The ownership
// walk and delegation authorization therefore use the same bound; n<=0 keeps
// the local safety default for isolated callers.
func (t *DelegateTool) SetOwnershipWalkMaxDepth(n int) {
	if n > 0 {
		t.ownershipWalkMaxDepth = n
	}
}

func (t *DelegateTool) ownershipMaxDepth() int {
	if t.ownershipWalkMaxDepth > 0 {
		return t.ownershipWalkMaxDepth
	}
	return defaultOwnershipWalkMaxDepth
}

// SetDelegationDenyCheckerBackground installs the full delegation-policy gate
// (FR-6.2: trust set + mode("background") + depth) applied when async=true.
// Mirrors the pre-merge SpawnTool.SetDelegationDenyChecker exactly.
func (t *DelegateTool) SetDelegationDenyCheckerBackground(
	check func(ctx context.Context, targetAgentID string) *DelegationDenial,
) {
	t.delegationDenyBackground = check
}

// DelegateVsTaskVsPlanGuidance is the shared "which of the three do I reach
// for?" paragraph every front door to the same delegation primitive shows the
// model: `delegate` (this file), `create_plan` (plan.go) and `create_task`
// (task.go). It was pasted verbatim into all three Description() methods, so
// a wording fix landed in one and silently disagreed with the other two —
// three descriptions of one decision is exactly the drift this const exists
// to prevent. Package-level and exported-shaped on purpose: plan.go and
// task.go are in this same package and must concatenate THIS value rather
// than their own copy.
const DelegateVsTaskVsPlanGuidance = "Choosing between these: delegate hands work to another agent now and returns immediately — " +
	"use it when you need the result inside this conversation. create_task files work as a card " +
	"on the board that runs on its own and is judged against its goal — use it for work that " +
	"outlives this conversation or that someone should see. A plan is for long-running, complex " +
	"implementations and higher-level planning: several tasks with an order and dependencies " +
	"between them, and an agent working on one of those tasks can itself delegate further. If the " +
	"work is a single lookup or one action you can do yourself, just do it — starting a child " +
	"costs time and one of a limited number of concurrent slots. "

func (t *DelegateTool) Name() string {
	return "delegate"
}

func (t *DelegateTool) Description() string {
	return "Delegate a task to a subagent, and control/monitor it afterward. " +
		DelegateVsTaskVsPlanGuidance +
		"For a goal with two or more independent parts meant to run in parallel (for example several " +
		"files or deliverables written by different agents), prefer a plan over several parallel run " +
		"calls: load create_plan and execute_plan with ToolSearch (if your policy allows them). A plan's " +
		"members declare write_sets that plan-lint checks for overlap before anything runs, and the whole " +
		"plan is judged against one Definition of Done and can be stopped as a unit; parallel delegate " +
		"calls get no overlap check. Delegate directly for a single self-contained piece of work. " +
		"To start several independent helpers, send all their delegate calls in one answer. " +
		"action=\"run\" (default) launches a session. It returns at once with the child's session_id " +
		"and whether it is running or queued (with its place in line). You get a message when the " +
		"child finishes, asks a question, or hits a problem. Rely on these messages instead of polling: " +
		"do other useful work, or end your turn stating what you are waiting for. Use status for a " +
		"specific current-state check, redirect to change its instruction, or stop_all to stop it and every helper under it. " +
		"Consecutive status/peek/inbox reads of the same child without new information " +
		"trigger warnings and can stop your turn, even when you alternate actions. " +
		"A run has two modes. Without a goal (the default) the helper is done when it returns a non-empty " +
		"final answer and none of its own helpers are still running; an empty answer is a failure. With a " +
		"goal — pass criteria and dod together, one without the other is refused — the helper works toward " +
		"them and claims completion with goal_claim (a met claim requires one-line evidence), the Judge " +
		"checks the claim, and the verdict reaches " +
		"you with the helper's completion message; clear_goal removes the goal later. " +
		"Goals (criteria and dod) are refused for a worker on an external CLI. Set a goal for " +
		"multi-step work or work you must verify before relying on it; leave it off for a quick lookup or " +
		"a single action. A helper never inherits your goal or criteria, and it cannot set a goal for " +
		"itself: only criteria and dod on this call give it one. " +
		"Optional isolation={\"repo\": \"work/<project>\"} on run gives the helper its own git copy of " +
		"that repository (a project folder with checked-out files and at least one commit, inside the " +
		"workspace) in a separate folder, created when the helper starts; without it the helper works in " +
		"the shared folder, or in your own copy if you have one. You cannot ask for isolation from a session " +
		"that already works in a copy. When the helper finishes (done or failed) and nothing still uses its " +
		"copy, a clean copy is removed and that helper cannot be continued (delegate again for a new copy); " +
		"a changed copy is kept and its branch is brought into the project, never merged — merge the branch " +
		"in the project yourself, and don't run git in the helper's folder. A Stop never removes a copy. " +
		"status and peek report the copy as isolation_path, isolation_branch (only once the branch is in the " +
		"project) and isolation_changed (true: changes kept; false: found clean but not removed; absent: " +
		"not decided yet). These are recorded facts, not a live check of the disk. " +
		"action=\"status\" checks on a previously-delegated session by its session_id — the only way " +
		"to address a child; use list_jobs to see everything you have outstanding. " +
		"action=\"inbox\" drains messages the child has pushed back to you (progress/" +
		"checkpoint/artifact/blocker/question/handback); action=\"inbox_ack\" acknowledges " +
		"them. action=\"steer\" injects an instruction into the child: at its next tool boundary for a " +
		"native worker, or — for a worker running on an external CLI (subagent_3p: claude-code/codex/opencode) " +
		"— into its CLI conversation: when the CLI session is ready it interrupts the run and " +
		"continues the same conversation; while the session is still starting up the instruction is " +
		"queued and reaches that conversation after the current run ends. It needs " +
		"a CLI run in flight: for a child with none (stopped, finished, not yet started, or after a " +
		"gateway restart) the external steer is refused as not_steerable. It never revives the child " +
		"and never starts a fresh conversation; use resume for that. " +
		"action=\"respond\" answers one open question of the child, identified by its correlation_id " +
		"(an unknown or already-answered id is refused). A native child receives the answer as an " +
		"ordinary message. For a live external CLI child (subagent_3p) the answer is delivered into its CLI " +
		"conversation the same way as steer: it interrupts the run when the CLI session is ready, and is " +
		"queued until the current run ends while the session is still starting up; for a stopped or finished " +
		"one it goes through the same revival as resume, with the same conditions. An external CLI child cannot call message_parent, so it " +
		"cannot raise a question that way. " +
		"action=\"stop_all\" stops that child and every helper under it. action=\"redirect\" stops the helper's current turn, " +
		"then resumes it with the new instruction; this does not mark the helper failed or end its goal. " +
		delegateClearGoalDescription +
		"action=\"resume\" continues a stopped child on the same conversation, or starts its next " +
		"round when it is done or failed; optional text adds instructions. On a child that is " +
		"still running resume does nothing and sends no text (use steer). For a worker running on an external CLI (subagent_3p) " +
		"it depends on two facts, not on whether the worker is stopped or finished: has its CLI " +
		"conversation started, and does this gateway still retain it? If it started and is still " +
		"retained, resume continues that same conversation. If it started and is no longer retained " +
		"(released when its episode ended, or the gateway restarted), resume is refused — start a " +
		"new delegation instead. If it never started (stopped before its CLI ever ran), resume runs " +
		"it for the first time. Resume never creates a new session. " +
		"action=\"redirect\" replaces the child's current turn with the new instruction — text is " +
		"required (refused as not_steerable for an external CLI child: it has no steerable turn to " +
		"replace; use steer to instruct one with a CLI run in flight, stop_all to stop it and every helper under it, or resume under the " +
		"conditions above; otherwise start a new delegation). " +
		"action=\"peek\" reads a child's latest checkpoint/progress without side effects. " +
		"action=\"result\" returns a finished child's final result again — use it when the hand-back " +
		"was already delivered and you need its full text; status does not repeat a delivered result. " +
		"action=\"run\" requires agent_id — the specific agent to delegate to, which must be in " +
		"your delegation allowlist. There is no default target and no implicit substitution of " +
		"your own id: a caller delegating to itself passes its own agent_id explicitly."
}

func (t *DelegateTool) Scope() ToolScope { return ScopeCore }

func (t *DelegateTool) Category() ToolCategory { return CategoryDelegation }

// delegateCriterionItemSchema is the per-item schema shared by the
// top-level "criteria"/"dod" parameters below — the exact object shape
// parseDelegateCriterion (delegate_goal.go) accepts. It is a NARROWER subset
// of create_task/create_plan's own criteria/dod item schema (task.go/plan.go):
// delegate's goal only accepts kind "prose" or "check" — there is no
// "behavior" kind here, unlike the task/plan tools' criteria/dod, so it is
// not mirrored byte-for-byte, only shape-for-shape on the fields delegate's
// own parser actually reads.
func delegateCriterionItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text": map[string]any{
				"type":        "string",
				"description": "The criterion statement (required).",
			},
			"kind": map[string]any{
				"type": "string",
				"enum": []string{"prose", "check"},
				"description": "prose: a free-text statement judged when the child's work is checked. " +
					"check: a shell command run to verify it. Optional — inferred from the payload (a " +
					"check payload => check, otherwise prose); an explicit kind mismatching its payload " +
					"is rejected.",
			},
			"check": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command":            map[string]any{"type": "string", "description": "Shell command to run"},
					"expected_exit_code": map[string]any{"type": "integer", "minimum": 0, "maximum": 255},
				},
				"description": "Required when kind is \"check\"; must be omitted for \"prose\".",
			},
			"judgment": map[string]any{
				"type":        "string",
				"enum":        []string{"boolean", "quantitative", "artifact"},
				"description": "How this criterion is scored. Optional, defaults to boolean.",
			},
			"provenance": map[string]any{
				"type": "string",
				"enum": []string{"stated", "workspace", "floor", "inferred"},
				"description": "Optional authority layer, the same field set_goal uses on its dod items " +
					"(stated, workspace, floor, inferred). Kept on the helper's goal; omit it if unsure.",
			},
		},
		"required": []string{"text"},
	}
}

func (t *DelegateTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"task": map[string]any{
				"type": "string",
				"description": "The task for the subagent to complete. Required when action is \"run\" (the " +
					"default).",
			},
			"label": map[string]any{
				"type":        "string",
				"description": "Optional short label for the task (for display)",
			},
			"agent_id": map[string]any{
				"type": "string",
				"description": "Required for action=\"run\": the id of the specific agent to delegate " +
					"to (must be in your delegation allowlist). There is no default target and no " +
					"implicit substitution — a caller delegating to itself passes its own agent_id " +
					"explicitly.",
			},
			"action": map[string]any{
				"type": "string",
				"enum": []string{"run", "status", "result", "inbox", "inbox_ack", "steer", "respond", "stop_all", "clear_goal", "resume", "redirect", "peek"},
				"description": "\"run\" (default) delegates a new task. \"status\" checks progress. \"result\" " +
					"reads a finished child's final result again, even after it was delivered. \"inbox\" " +
					"drains child->parent messages. \"inbox_ack\" acknowledges them. \"steer\" injects an " +
					"instruction. \"respond\" answers one of the child's open questions. \"stop_all\" stops the " +
					"child and every helper under it. \"resume\" continues a stopped child or starts its " +
					"next round. \"redirect\" replaces the child's current turn with a new instruction. " +
					"\"peek\" reads latest checkpoint/progress." +
					delegateClearGoalActionDescription,
			},
			"session_id": map[string]any{
				"type": "string",
				"description": "The durable child session to target — the only way to address a " +
					"child. Required for status/result/inbox/inbox_ack/steer/respond/stop_all/resume/redirect/peek." +
					delegateClearGoalSessionIDDescription,
			},
			"criteria": map[string]any{
				"type":  "array",
				"items": delegateCriterionItemSchema(),
				"description": "Optional (action=\"run\" only), always together with dod: acceptance criteria " +
					"for this delegation — the outcome-specific checks the helper's completion claim is " +
					"judged against. Supplying both gives the helper a goal; leave both off to run it without " +
					"one (see the two modes in the tool description).",
			},
			"dod": map[string]any{
				"type":  "array",
				"items": delegateCriterionItemSchema(),
				"description": "Optional (action=\"run\" only), always together with criteria: Definition of " +
					"Done for this delegation — generic standing quality gates, distinct from criteria and " +
					"never mixed into it (same shape as criteria).",
			},
			"snapshot": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"references": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Parent-named artifact path/ref strings (not contents) visible to the child.",
					},
					"notes": map[string]any{
						"type":        "string",
						"description": "Optional parent-authored notes.",
					},
				},
				"description": "Optional (action=\"run\" only): the DISCRETIONARY portion of the curated " +
					"context snapshot (deny-by-default, hard-capped). Over-cap is rejected, never truncated.",
			},
			"requested_skill": map[string]any{
				"type": "string",
				"description": "Optional (action=\"run\" only): the exact slug of a skill you want the " +
					"delegation target to start its first turn with already loaded. This is a hard request, " +
					"not a hint — resolved against the TARGET's own grant, never yours: if the target is " +
					"granted it, its first turn begins with the skill loaded and the result names it; if " +
					"the target is not granted it, or the slug does not resolve to any installed skill, the " +
					"whole delegation call fails instead of silently proceeding without it. Merely mentioning " +
					"a skill by name inside \"task\" does not have this effect — it is only a hopeful hint " +
					"the target's own judgement may or may not act on.",
			},
			"isolation": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"repo"},
				"properties": map[string]any{
					"repo": map[string]any{
						"type":      "string",
						"minLength": 1,
						"description": "A path relative to the workspace root naming a git repository inside " +
							"that workspace, for example \"work/my-project\". The folder itself must be a project " +
							"folder with checked-out files and at least one commit.",
					},
				},
				"description": "Optional (action=\"run\" only): the helper works in its own git copy " +
					"of this repository, on a new branch, instead of the shared folder. Absent means the " +
					"shared folder (or your own copy, if you work in one); there is no off value.",
			},
			"critical": map[string]any{
				"type":        "boolean",
				"description": "Optional (action=\"run\" only): continue running after the parent finishes gracefully.",
			},
			"message_ids": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Required for action=\"inbox_ack\": the message_ids to acknowledge.",
			},
			"since_cursor": map[string]any{
				"type":        "string",
				"description": "Optional (action=\"inbox\" only): opaque cursor — return only messages after this point.",
			},
			"max": map[string]any{
				"type":        "integer",
				"description": "Optional (action=\"inbox\" only): maximum messages to return.",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Required for action=\"steer\", \"respond\" and \"redirect\": the instruction or answer text. Optional for \"resume\": additional instructions.",
			},
			"correlation_id": map[string]any{
				"type":        "string",
				"description": "Required for action=\"respond\" (optional for \"steer\"): the open question this answers.",
			},
		},
		// Nothing is unconditionally required at the schema level — requiredness
		// is action-dependent and is enforced at runtime, mirroring ExecTool's
		// action-dispatch pattern.
		"required": []string{},
	}
}

// Execute is delegate's ONLY entry point. This tool deliberately does not
// implement AsyncExecutor: ADR-091 made every action return as soon as launch
// and dispatch have returned, so there is no later completion for a callback
// to report. The AsyncCallback that used to be threaded in here reached four
// levels down (executeRun -> launchAndDispatch, executeRespond /
// executeResume) and was discarded, unread, at
// every one of those leaves — a callback the registry could hand over but
// that could never fire. The remaining `nil` arguments below are the last
// trace of it; the `AsyncCallback` parameters on delegate_run.go,
// delegate_respond.go and delegate_followup.go go with them.
func (t *DelegateTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	return t.execute(ctx, args)
}

func (t *DelegateTool) execute(ctx context.Context, args map[string]any) *ToolResult {
	action, _ := args["action"].(string)
	if rawAction, present := args["action"]; present && rawAction != nil {
		if _, ok := rawAction.(string); !ok {
			return ErrorResult("action must be a string")
		}
	}
	if action == "" {
		action = "run"
	}

	// arch-M2 (Phase-2 review): FR-196 kill switch on the SYNC tool path. The
	// async consumer honors session_messaging.enabled per event; these seven
	// session-messaging-plane actions used to bypass it. run/status are
	// delegation spawn/query and are NOT gated.
	if isSessionMessagingAction(action) && !t.sessionMessagingPlaneEnabled() {
		return ErrorResult("delegate." + action + ": the session-messaging plane is disabled (session_messaging.enabled = false)")
	}

	// #1979 FR-023: isolation belongs to run only.
	if _, present := args["isolation"]; present && action != "run" {
		return ErrorResult("invalid_argument: isolation (accepted on action=\"run\" only)")
	}

	switch action {
	case "run":
		return t.executeRun(ctx, args, nil)
	case "status":
		return t.executeStatus(ctx, args)
	case "inbox":
		return t.executeInbox(ctx, args)
	case "inbox_ack":
		return t.executeInboxAck(ctx, args)
	case "steer":
		return t.executeSteer(ctx, args)
	case "respond":
		return t.executeRespond(ctx, args, nil)
	case "stop_all":
		return t.executeStopAll(ctx, args)
	case "clear_goal":
		return t.executeClearGoal(ctx, args)
	case "resume":
		return t.executeResume(ctx, args, nil)
	case "redirect":
		return t.executeRedirect(ctx, args)
	case "peek":
		return t.executePeek(ctx, args)
	case "result":
		return t.executeResult(ctx, args)
	default:
		return ErrorResult(fmt.Sprintf(
			"invalid action %q: must be one of run, status, result, inbox, inbox_ack, steer, respond, stop_all, clear_goal, resume, redirect, peek",
			action,
		))
	}
}

// ====================== ADR-053 §5.1: inbox/inbox_ack/steer/respond/cancel/follow_up/peek ======================

// DelegateInboxStore is the PARENT-side subset of *session.MessageInboxStore
// the delegate tool needs: draining/acking a child's messages, reading the
// per-child unacked ceiling count, and a side-effect-free peek. Distinct
// from message_parent.go's MessageParentInboxStore (the CHILD-side
// Append-only view) — least privilege per tool, each only gets the methods
// it actually calls.
type DelegateInboxStore interface {
	Drain(ownerKey, childSessionID, sinceCursor string, maxMessages int) ([]generated.SessionMessage, string, bool, error)
	Ack(ownerKey string, messageIDs []string) error
	// AckDetailed is Ack's richer sibling (M1, UAT 2026-08): it performs the
	// identical acknowledgement but additionally reports which requested
	// message_ids matched a real message ever appended under ownerKey
	// (Acknowledged) versus which did not (Unknown) — see
	// session.AckResult's doc comment. executeInboxAck uses this instead of
	// Ack so its reported count is truthful: a caller passing a wholly
	// fabricated message id used to get back "Acknowledged 1 message(s)."
	// regardless, silently drifting any reconciliation against that count.
	AckDetailed(ownerKey string, messageIDs []string) (*session.AckResult, error)
	UnackedCount(ownerKey, childSessionID string) (int, error)
	Peek(ownerKey, childSessionID string) (*session.PeekSnapshot, error)
}

// requiredStringArg extracts a required, non-blank string argument, or a
// descriptive error naming the missing/invalid field.
func requiredStringArg(args map[string]any, key string) (string, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", fmt.Errorf("%s is required", key)
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%s is required and must be a non-empty string", key)
	}
	return s, nil
}

// callerOwnerKey resolves the CALLING agent's own durable inbox key — the
// same ToolTranscriptSessionID(ctx) value that was captured as the child's
// SteeringSessionID at `run` time (D16). Every parent-side action
// (inbox/inbox_ack/steer/respond/cancel/follow_up/peek) uses this exact
// resolution so a caller can only ever address inboxes/sessions it itself
// spawned.
func callerOwnerKey(ctx context.Context) string {
	return strings.TrimSpace(ToolTranscriptSessionID(ctx))
}

type delegatePrincipalContextKey struct{}

// WithDelegatePrincipal carries an already-authenticated human principal from
// the gateway into a delegate steering action. Tools never manufacture human
// identity: callers that do not supply this value are evaluated as agents.
func WithDelegatePrincipal(ctx context.Context, principal steer.Principal) context.Context {
	return context.WithValue(ctx, delegatePrincipalContextKey{}, principal)
}

func delegateHumanPrincipal(ctx context.Context) (steer.Principal, bool) {
	principal, ok := ctx.Value(delegatePrincipalContextKey{}).(steer.Principal)
	if !ok || principal.Kind != steer.PrincipalKindHuman || strings.TrimSpace(principal.ID) == "" {
		return steer.Principal{}, false
	}
	return principal, true
}

// verifyCallerOwnsSession (ADR-057 W12/FR-039/FR-040) rejects a gated
// delegate action whose caller is not an ANCESTOR of rec — a direct parent,
// grandparent, and so on up to the configured max delegation depth
// (SetOwnershipWalkMaxDepth) — in the SteeringSessionID chain (defense in
// depth: a session_id alone is guessable/loggable; ownership must also
// match at the handler).
//
// Pre-ADR-057, a plain `caller == rec.SteeringSessionID()` equality check was
// correct because SteeringSessionID was shared across an entire subtree (a
// parent's key was literally re-inherited down every generation) — which
// ALSO meant it accidentally permitted sibling/cousin reach (FR-040's
// "MUST be removed": any two sessions sharing the SAME parent — or the same
// distant ancestor — carried the identical SteeringSessionID value and thus
// passed the equality check against EACH OTHER's records, not just their
// real parent's). U13's SteeringSessionID redefinition (pkg/session/lifecycle.go's
// own doc comment: "names its DIRECT parent only — it is NOT re-inherited
// down the chain") already closed that leak by construction — a sibling's
// target now carries the immediate parent's key, never the caller's own —
// but it also silently broke the LEGITIMATE root-over-subtree case
// (BDD-42): a chat A that spawned child B, which spawned grandchild D, can
// no longer reach D via one-hop equality, because D's SteeringSessionID
// names B, not A. This walk restores that reach without reopening the
// sibling/cousin one: it climbs ONE hop per iteration (rec's own
// SteeringSessionID is depth 1, its parent's SteeringSessionID is depth 2,
// …), matching each hop against the caller, and stops — rejecting — the
// moment it either exhausts the depth bound (BDD-43) or reaches a link with
// no further LifecycleRecord to load (the root chat has none of its own,
// which is exactly the terminal, no-match case; a Load failure is never
// treated as an ownership match).
func (t *DelegateTool) verifyCallerOwnsSession(ctx context.Context, rec *session.LifecycleRecord) error {
	_, err := t.verifyCallerPrincipal(ctx, rec)
	return err
}

// verifyCallerPrincipal proves steering authority and returns the identity
// that must accompany the resulting action. An authenticated human is global
// steering authority. An agent must be the target's direct or transitive
// steering ancestor, walked exclusively through the durable SteeredBy edge.
func (t *DelegateTool) verifyCallerPrincipal(ctx context.Context, rec *session.LifecycleRecord) (steer.Principal, error) {
	if principal, ok := delegateHumanPrincipal(ctx); ok {
		return principal, nil
	}
	caller := callerOwnerKey(ctx)
	if caller == "" {
		return steer.Principal{}, fmt.Errorf("session %s is not steered by the calling principal", rec.SessionID)
	}
	ancestor := ""
	if rec.SteeredBy != nil {
		ancestor = strings.TrimSpace(rec.SteeredBy.SteeringSessionID)
	}
	maxDepth := t.ownershipMaxDepth()
	for depth := 0; depth < maxDepth; depth++ {
		if ancestor == "" {
			break
		}
		if ancestor == caller {
			return steer.Principal{Kind: steer.PrincipalKindAgent, ID: caller}, nil
		}
		if t.lifecycle == nil {
			break
		}
		parentRec, err := t.lifecycle.Load(ancestor)
		if err != nil {
			if !errors.Is(err, session.ErrLifecycleNotFound) {
				// A genuine I/O error (truncated/corrupt .jsonl, a
				// disk-full partial write, permissions) is NOT the same
				// signal as the expected not-found case below — collapsing
				// both into silent chain-end previously meant a corrupt
				// record was logged NOWHERE, and the operator debugging the
				// resulting "session X is not owned by the calling session"
				// error had no way to distinguish it from a real
				// cross-tenant attempt. Both still fail closed identically
				// (this walk's fail-closed posture is intentional and MUST
				// NOT weaken) — this only adds diagnosability for the case
				// that deserves it.
				slog.Warn("delegate: verifyCallerOwnsSession: ancestor lifecycle record failed to load (denying ownership, fail-closed)",
					"ancestor_session_id", ancestor, "depth", depth, "target_session_id", rec.SessionID, "error", err)
			}
			// No further lifecycle record to climb — either the expected
			// not-found case (ancestor names the root chat, which, being a
			// plain chat session never itself a delegated child, has no
			// LifecycleRecord of its own) or the logged I/O error above.
			// The chain ends here with no match either way — a Load
			// failure of ANY kind is never treated as an ownership match.
			break
		}
		if parentRec.SteeredBy == nil {
			break
		}
		ancestor = strings.TrimSpace(parentRec.SteeredBy.SteeringSessionID)
	}
	return steer.Principal{}, fmt.Errorf("session %s is not steered by the calling principal", rec.SessionID)
}
