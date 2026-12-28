// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package gateway — in-process tool-approval registry.
//
// This file implements the approval state machine specified in the
// "Approval State Table" section of docs/internal/specs/tool-registry-redesign-spec.md
// (revision 6).  The registry is purely in-process: gateway restart cancels
// all pending approvals (FR-013).
//
// State machine (8 states, 1 active, 7 terminal):
//
//	pending → approved            (allow / allow_once action, ADR-092 D4)
//	pending → denied_user         (deny action)
//	pending → denied_cancel       (cancel action)
//	pending → denied_timeout      (timer fires, configurable, default 600 s)
//	pending → denied_restart      (gateway shutdown)
//	pending → denied_saturated    (skip-pending path when cap exceeded)
//	pending → denied_batch_short_circuit (sibling in same batch denied/canceled)
//
// Any action on a terminal state returns HTTP 410 Gone (FR-018).

package gateway

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// ApprovalState is the lifecycle state of a single tool-approval request.
type ApprovalState string

const (
	// ApprovalStatePending is the sole active state.  The agent loop is paused.
	ApprovalStatePending ApprovalState = "pending"

	// ApprovalStateApproved and the other terminal states return HTTP 410 Gone on any action.
	ApprovalStateApproved                ApprovalState = "approved"
	ApprovalStateDeniedUser              ApprovalState = "denied_user"
	ApprovalStateDeniedTimeout           ApprovalState = "denied_timeout"
	ApprovalStateDeniedCancel            ApprovalState = "denied_cancel"
	ApprovalStateDeniedRestart           ApprovalState = "denied_restart"
	ApprovalStateDeniedSaturated         ApprovalState = "denied_saturated"
	ApprovalStateDeniedBatchShortCircuit ApprovalState = "denied_batch_short_circuit"

	// ApprovalStateDeniedMissingTurnID is a fail-closed refusal issued
	// BEFORE the entry is ever pending — see requestApproval's turnID==""
	// guard (D-03, ADR-092). Mirrors denied_saturated's "skip-pending path"
	// shape: the caller never sees a pending state at all, only this
	// terminal one, delivered synchronously via a pre-filled resultCh.
	ApprovalStateDeniedMissingTurnID ApprovalState = "denied_missing_turn_id"
)

// isTerminal returns true for every terminal state.
func (s ApprovalState) isTerminal() bool {
	switch s {
	case ApprovalStateApproved,
		ApprovalStateDeniedUser,
		ApprovalStateDeniedTimeout,
		ApprovalStateDeniedCancel,
		ApprovalStateDeniedRestart,
		ApprovalStateDeniedSaturated,
		ApprovalStateDeniedBatchShortCircuit,
		ApprovalStateDeniedMissingTurnID:
		return true
	case ApprovalStatePending:
		return false
	}
	return false
}

// ApprovalAction is this package's internal transition vocabulary — approve/deny/cancel —
// distinct from the wire enum (ToolApprovalActionRequestAction: allow/allow_once/deny/cancel,
// ADR-092 D4/FR-023). The gateway HTTP handler (rest_tool_registry.go) maps both wire values
// "allow" and "allow_once" onto ApprovalActionApprove — they share the identical state
// transition, differing only in whether a session grant is additionally recorded.
type ApprovalAction string

const (
	ApprovalActionApprove ApprovalAction = "approve"
	ApprovalActionDeny    ApprovalAction = "deny"
	ApprovalActionCancel  ApprovalAction = "cancel"
)

// approvalEntry holds the mutable state for one pending approval request.
// The loop blocks on resultCh until the entry resolves.
type approvalEntry struct {
	// Immutable fields set at creation.
	ApprovalID string
	ToolCallID string
	ToolName   string
	Args       map[string]any
	AgentID    string

	// Login is the website login this card asks to approve for a task; nil on
	// every other card. Immutable after creation.
	Login *agent.TaskLoginApproval

	// SessionID is the ACTING session id — the id of the session whose turn
	// is actually asking for approval (ADR-057 FR-080). For a delegated child
	// turn that is the CHILD's own session id, never the chat's.
	//
	// This is a routing-relevant distinction, not a naming preference.
	//
	// Wire mapping (corrected 2026-10-13, L1-AMENDMENTS-20261013 §1.3 note 4):
	// the ToolApprovalRequiredFrame wire type has no producing_session_id.
	// broadcastToolApprovalRequired (ws_tool_approval.go) sets the frame's
	// session_id from this field, so the wire `session_id` is the acting
	// (child) session id, never the chat's. The chat the inline approval
	// renders in is carried separately by the optional `root_session_id`
	// (server-derived root of the ParentSessionID chain, omitted when equal
	// to session_id; ws_tool_approval.go::approvalSessionContext).
	//
	// What is load-bearing: this field is read in-process (never round-tripped through
	// the wire frame) by cancelAllPendingForSessions and by the approve/deny
	// HTTP round trip. Two consequences follow from THAT and both are
	// load-bearing:
	//
	//  1. Cancellation matches on this field by exact equality (see
	//     cancelAllPendingForSessions), so a chat-level Stop must pass the
	//     chat's DESCENDANT SET, not the chat id alone — a chat id alone
	//     matches nothing once a child's entry carries the child's id.
	//  2. An approve/deny response MUST resolve by ApprovalID and never by
	//     this field (FR-081), because the responding client only ever saw the
	//     frame's routing `session_id`, which deliberately differs from it.
	SessionID string

	TurnID    string
	CreatedAt time.Time
	// ExpiresAt is when the card's time limit ends. It is zero for a card
	// without a time limit (see TaskRun).
	ExpiresAt time.Time
	// TaskRun is true when the acting session belongs to a task run, itself
	// or as a helper of one. Such a card has no time limit and counts
	// against the limit of waiting task runs, not against that of the chats.
	// Immutable after creation.
	TaskRun bool

	// RoomRef names the group chat of a room's pre-admission card
	// (omnipus-system-agent FR-251, K7) or of a member's own approval inside
	// a room-request turn (FR-169); both are raised in the member's main
	// chat. OriginLabel is the server-derived turn origin (spec §6.18): "for group
	// <name>" for both, "asked by <Agent>" for a turn that consumed a peer
	// request; empty for a plain web turn. Immutable after creation.
	RoomRef     *generated.RoomRef
	OriginLabel string
	// RoomPreAdmission marks a room's pre-admission card (FR-251): the
	// request is not admitted yet, so /pause, member removal and room
	// deletion cancel it and approving it awaits the admission. A member's
	// own approval inside a room-request turn carries RoomRef too, but is
	// the member's work (FR-169) and is not cancelled by those room events.
	RoomPreAdmission bool

	// Skill is the skill a Skill-load or install_skill card is about
	// (Skills & Tools C-9); nil on every other card. skillRecheck re-reads
	// its facts when the card is answered (C-24); nil when nothing can
	// change (an install binds its staged copy). Immutable after creation.
	Skill        *generated.ToolApprovalSkill
	skillRecheck func() string

	// Mutable — protected by the registry's mu.
	state ApprovalState

	// resultCh carries the resolved outcome to the blocked agent loop goroutine.
	// Buffered (cap 1) so the registry resolver never blocks.
	resultCh chan ApprovalOutcome

	// timer fires after the configured timeout and transitions pending→denied_timeout.
	// nil for a card without a time limit and once the card is settled.
	timer *time.Timer
}

// approvalExtras are the optional origin fields of a new approval.
type approvalExtras struct {
	// Login: the website login the card asks to approve for a task.
	Login            *agent.TaskLoginApproval
	RoomRef          *generated.RoomRef
	OriginLabel      string
	RoomPreAdmission bool
	// Skill and SkillRecheck: the skill the card is about and its
	// answer-time re-check (Skills & Tools C-9, C-24).
	Skill        *generated.ToolApprovalSkill
	SkillRecheck func() string
	// TaskRun marks a card raised by a task run or one of its helpers: no
	// time limit, counted apart from the cards of chats.
	TaskRun bool
}

// ApprovalOutcome is the result delivered to the blocked agent loop goroutine.
type ApprovalOutcome struct {
	Approved bool
	Reason   string // one of "approved","user","timeout","cancel","restart","saturated","batch_short_circuit","internal_error","session canceled"

	// RecordGrant is true only when Approved is true AND the human's wire
	// action was literally "allow" (not "allow_once") — review finding #5
	// (MEDIUM, 2026-09-23 security fix lane). Zero-value false on every
	// other outcome (deny/timeout/cancel/saturated/restart/etc.), which is
	// always the correct default: none of those approve anything, let alone
	// something worth persisting a session grant for. Threaded through
	// RequestApproval -> CheckGrantOrRequestApproval ->
	// ShellApprovalRequester.RequestShellApproval so pkg/tools' D7/D8
	// pre-flight escalations (enforceFSPreflight/enforceNetworkPreflight)
	// can tell "Allow once" (this call only) apart from "Allow" (persist a
	// session-wide PathGrant/network grant) — before this field existed,
	// BOTH wire actions resolved through the identical ApprovalActionApprove
	// transition and RequestApproval's old (bool, string) return gave the
	// D7/D8 call sites no way to see which one the human actually clicked,
	// so they recorded a persistent grant unconditionally on any approval.
	RecordGrant bool

	// Allowance is the timed allowance an "allow_for" answer recorded
	// before the release (C-26); nil otherwise, also when the shell tool
	// records the narrow allowance itself after the release.
	Allowance *timedAllowanceAnswer

	// AllowFor is the time an "allow_for" answer chose (C-26), zero for
	// every other answer. The shell file and network pre-flight cards store
	// their narrow allowance for this long when the call is released.
	AllowFor time.Duration

	// Stale is true when a skill card's answer was refused by its re-check
	// (C-24); Reason then holds the sentence the waiting call is given.
	Stale bool

	// ApproverUserID is the authenticated person who made an explicit
	// decision (approve, deny, cancel through the decision route); empty for
	// every system decision (timeout, restart, Stop, saturation, …). Used
	// only for the consent audit record (channels security S3).
	ApproverUserID string
}

// Denial-reason literals emitted by this file (ADR-058 spec §2.2, FR-058-04).
// "approved" (see resolve's ApprovalActionApprove case, below) carries
// Approved: true and is deliberately EXCLUDED from these constants and from
// allApprovalDenialReasons — it is not a denial (spec §2.2).
//
// denialReasonTimeout mirrors the literal fireTimeout emits (below) without
// replacing it there: ADR-058's spec states "fireTimeout is byte-for-byte
// unchanged" (FR-058-04) — its fail-closed behavior is explicitly correct
// and untouched by this change — so fireTimeout keeps its own inline
// "timeout" literal rather than referencing this constant. The constant
// exists so allApprovalDenialReasons can still enumerate the value it
// produces without editing that function.
const (
	denialReasonSaturated         = "saturated"
	denialReasonTimeout           = "timeout"
	denialReasonUser              = "user"
	denialReasonCancel            = "cancel"
	denialReasonBatchShortCircuit = "batch_short_circuit"
	denialReasonRestart           = "restart"

	// denialReasonInternalError mirrors the literal returned by
	// policy_approver.go::policyApproverAdapter.RequestApproval's nil-entry
	// branch ("internal_error") — a denial reason produced OUTSIDE this file
	// (ADR-058 spec §2.2) by policyApproverAdapter's defensive nil-entry
	// branch. It is collected into allApprovalDenialReasons here rather than
	// replacing the literal in policy_approver.go, which is outside this
	// unit's ownership (ADR-058 spec §9, work unit W3) and is left unchanged.
	denialReasonInternalError = "internal_error"

	// denialReasonSessionCanceled mirrors the literal
	// pkg/agent/cancel.go::AgentLoop.RequestCancel passes as the reason
	// argument to hooks.CancelPendingApprovals — which, via
	// pkg/gateway/websocket.go's buildCancelHooks closure, reaches this
	// package's cancelAllPendingForSession(s) as its reason parameter and is
	// delivered verbatim in ApprovalOutcome.Reason. Unlike
	// denialReasonSaturated/Timeout/User/Cancel/BatchShortCircuit/Restart,
	// this is NOT a literal this file emits itself: cancelAllPendingForSessions
	// accepts reason as a caller-supplied parameter (see its doc comment) and
	// "session canceled" is simply the one value every known production
	// caller passes today. It is collected here, mirroring
	// denialReasonInternalError's out-of-file pattern, rather than by
	// replacing the literal in cancel.go, which is outside this unit's
	// ownership.
	denialReasonSessionCanceled = "session canceled"

	// denialReasonMissingTurnID is requestApproval's fail-closed refusal
	// reason (D-03, ADR-092, 2026-09-24 UAT): an approval request with an
	// empty turn id can never reach a human — the wire contract
	// (contracts/components/schemas/ToolApprovalRequiredFrame.yaml)
	// requires turn_id at minLength 1, and the SPA's generated Zod schema
	// silently drops any tool_approval_required frame that fails that
	// check (src/lib/ws.ts's parseFrameSafe), before it ever reaches
	// useToolApprovalStore.enqueue. Unlike the pre-existing empty-
	// actingSessionID guard (which still creates a pending entry — merely
	// uncancellable, not invisible), a missing turn id means NO client can
	// ever render a card for the entry at all, so requestApproval refuses
	// it outright instead of leaving it to resolve on the 600s timeout.
	denialReasonMissingTurnID = "missing_turn_id"
)

// allApprovalDenialReasons is every denial reason this package can hand to
// agent.ClassifyDenial (ADR-058 FR-058-04): the seven literals emitted
// directly in this file, plus internal_error
// (policy_approver.go::policyApproverAdapter.RequestApproval's nil-entry
// branch) and session canceled (pkg/agent/cancel.go::AgentLoop.RequestCancel,
// via cancelAllPendingForSessions's caller-supplied reason parameter).
// "approved" is excluded (see above) because it is not a denial.
//
// Coverage caveat, stated honestly rather than implied: this slice is
// exhaustive over the reasons THIS FILE's own call sites are known to
// produce today — the seven inline literals plus the two out-of-file values
// above, each traced to its actual caller. It is NOT exhaustive over every
// string cancelAllPendingForSessions could theoretically be called with:
// that function's reason parameter is caller-supplied (see its doc
// comment) and nothing in this package enumerates or restricts what a
// future caller might pass. A pkg/gateway test
// (approval_denial_classification_test.go) asserts agent.ClassifyDenial(r)
// returns known == true for every member of THIS SLICE, so a new reason
// added to the slice with no matching pkg/agent/tool_denial.go table row
// fails a test rather than defaulting silently — but a new caller of
// cancelAllPendingForSessions passing a reason never added here is
// invisible to that guard, exactly as session canceled itself was before
// this comment was corrected.
var allApprovalDenialReasons = []string{
	denialReasonSaturated,
	denialReasonTimeout,
	denialReasonUser,
	denialReasonCancel,
	denialReasonBatchShortCircuit,
	denialReasonRestart,
	denialReasonInternalError,
	denialReasonSessionCanceled,
	denialReasonMissingTurnID,
}

// approvalRegistryV2 is the central in-process approval registry (FR-016, FR-070).
// It enforces the saturation cap (default 64) and the full Approval State Table.
//
// The V2 suffix is historical: it originally distinguished this registry from
// the legacy wsApprovalRegistry / exec_approval_request/response WS protocol
// (wsApprovalHook, pkg/gateway/ws_approval.go), which ADR-036 §3.4 retired —
// this registry is now the SOLE tool-approval mechanism.
type approvalRegistryV2 struct {
	mu      sync.Mutex
	entries map[string]*approvalEntry // approval_id → entry

	// approvedCalls correlates an approved exact-action call with its approval
	// for the writer-outcome audit record (channels security S3). It has its
	// own lock; see approvals_consent.go.
	approvedCalls approvedCallIndex

	// maxPending is the saturation cap (FR-016).  0 = unlimited (discouraged).
	// It holds for each of the two groups on its own: cards of chats, and
	// cards of task runs (approvalEntry.TaskRun).
	// Set once at construction; protected by maxPending atomic for fast reads.
	maxPendingAtomic atomic.Int64
	maxPending       int // canonical source
	timeout          time.Duration

	// terminalRetention is how long a terminal-state entry is kept in the map
	// before it is deleted. The retention window preserves FR-018 HTTP 410
	// Gone semantics for late actions (so a second POST to /api/v1/tool-approvals/{id}
	// after resolve still returns 410, not 404). After the window elapses, the
	// entry is removed to bound memory growth.
	//
	// Defaults to 60 s; tests set this directly to 0 to assert deletion
	// synchronously without waiting on a timer.
	terminalRetention time.Duration

	// pendingGauge is a snapshot updated under mu; used for the Prometheus gauge.
	pendingCount atomic.Int64

	// missingActingSessionID counts requestApproval calls that supplied an
	// empty acting session id (ADR-057 FR-080).
	//
	// An entry with an empty SessionID is unreachable by cancellation:
	// cancelAllPendingForSessions matches by exact equality, and no caller
	// ever asks to cancel "". Such an entry therefore survives every Stop and
	// only resolves when the gateway.go::defaultToolApprovalTimeout timeout
	// fires — a hung turn with no signal. Counting it turns that into an
	// observable defect rather than a mystery stall, and the counter is
	// asserted by test rather than a log scrape.
	missingActingSessionID atomic.Int64

	// missingTurnID counts requestApproval calls that supplied an empty
	// turn id (D-03, ADR-092). Unlike missingActingSessionID (which still
	// admits the entry as pending, merely uncancellable), a missing turn id
	// makes the resulting WS frame invisible to every client outright — see
	// denialReasonMissingTurnID's doc comment — so the request is refused
	// immediately rather than admitted; this counter is the observable
	// signal that a call site regressed and is asserted by test.
	missingTurnID atomic.Int64

	// resolutionListener, when non-nil, is told about EVERY pending→terminal
	// transition, whatever caused it: an explicit decision (resolve), the
	// timeout (fireTimeout), a batch short-circuit, a session Stop
	// (cancelAllPendingForSessions), the owning agent being deleted
	// (cancelAllPendingForAgent), or shutdown (cancelAllPendingForRestart).
	// Protected by mu; read under mu inside each transition and invoked AFTER
	// mu is released, so a listener may call back into the registry.
	//
	// Production wires it to WSHandler.broadcastToolApprovalResolved
	// (gateway.go). Before it existed, only the tab whose POST caused a
	// resolution learned of it; every other tab — and every tab after a
	// server-side resolution such as a Stop or a timeout — kept showing a
	// dialog whose buttons could only return 410, then 404 once
	// terminalRetention elapsed.
	resolutionListener func(entry *approvalEntry, state ApprovalState)
}

// setResolutionListener installs fn as the registry's resolution listener
// (see resolutionListener). Passing nil removes it.
func (r *approvalRegistryV2) setResolutionListener(fn func(entry *approvalEntry, state ApprovalState)) {
	r.mu.Lock()
	r.resolutionListener = fn
	r.mu.Unlock()
}

// defaultTerminalRetention is the grace window during which a terminal-state
// entry is retained in the map after its state transition. After this window
// expires, the entry is deleted to bound memory growth.
const defaultTerminalRetention = 60 * time.Second

// newApprovalRegistryV2 creates a registry with the given saturation cap and timeout.
// maxCap == 0 means unlimited (ShouldSaturate always returns false per FR-016).
// maxCap > 0 is the saturation limit. Negative maxCap must not reach here (caller
// must validate via policy.ValidateSaturationCap before constructing).
// timeout <= 0 selects defaultToolApprovalTimeout — the SAME constant the
// boot path uses (see gateway.go), deliberately shared so the two fallbacks
// cannot drift apart. This one existed as an independent literal `300 *
// time.Second` while boot used its own; raising only one would have left the
// effective default depending on which path constructed the registry.
func newApprovalRegistryV2(maxCap int, timeout time.Duration) *approvalRegistryV2 {
	if timeout <= 0 {
		timeout = defaultToolApprovalTimeout
	}
	r := &approvalRegistryV2{
		entries:           make(map[string]*approvalEntry),
		maxPending:        maxCap,
		timeout:           timeout,
		terminalRetention: defaultTerminalRetention,
	}
	r.maxPendingAtomic.Store(int64(maxCap))
	return r
}

// scheduleTerminalDelete arms a timer that removes the entry from r.entries
// after r.terminalRetention has elapsed. The deletion runs under r.mu so it
// is race-free with respect to resolve / get / pendingApprovals. If
// terminalRetention <= 0 the entry is deleted synchronously by the caller
// (used by tests and by cancelAllPendingForRestart on shutdown).
//
// MUST be called with r.mu held (it reads r.terminalRetention).
func (r *approvalRegistryV2) scheduleTerminalDelete(approvalID string) {
	retention := r.terminalRetention
	if retention <= 0 {
		// Caller (or shutdown path) requested immediate deletion; do it inline
		// while we still hold the lock.
		delete(r.entries, approvalID)
		return
	}
	time.AfterFunc(retention, func() {
		r.mu.Lock()
		delete(r.entries, approvalID)
		r.mu.Unlock()
	})
}

// requestApproval creates a new pending approval entry and returns it.
//
// actingSessionID MUST be the session id of the turn actually asking — for a
// delegated child turn, the CHILD's own session id, not the chat's routing key
// (ADR-057 FR-080; see approvalEntry.SessionID for why the two differ and what
// depends on the difference). The registry cannot derive it, so it records
// what the caller supplies and counts an empty one as a defect rather than
// creating a silently uncancellable entry.
//
// Returns (entry, true) if accepted.
// Returns (saturatedEntry, false) if the saturation cap is reached; the returned
// entry is already in denied_saturated state (FR-016, MAJ-009). Cards of chats
// and cards of task runs are counted apart, each against the same cap, so
// waiting tasks never take the last place of a chat and the other way round.
// Returns (missingTurnIDEntry, false) if turnID is empty; the returned entry
// is already in denied_missing_turn_id state (D-03, ADR-092) — see below.
//
// A card of a task run (approvalExtras.TaskRun) gets no timer: it waits until
// a person answers it, its run is stopped, its agent is deleted or the gateway
// shuts down.
func (r *approvalRegistryV2) requestApproval(
	toolCallID, toolName string,
	args map[string]any,
	agentID, actingSessionID, turnID string,
	extras ...approvalExtras,
) (*approvalEntry, bool) {
	var extra approvalExtras
	if len(extras) > 0 {
		extra = extras[0]
	}
	if turnID == "" {
		// Defense in depth (D-03, ADR-092, 2026-09-24 UAT tester t5): fail
		// CLOSED, unlike the actingSessionID=="" branch below, which still
		// admits the entry as pending. The difference is deliberate: an
		// empty acting session id merely makes an entry uncancellable (it
		// still resolves — on the human's click or, worst case, the 600s
		// timeout) because the WS frame still carries a valid turn id and a
		// client CAN render and answer the card. An empty turn id means NO
		// client can ever render a card for the entry at all — the wire
		// contract (contracts/components/schemas/ToolApprovalRequiredFrame.yaml)
		// requires turn_id at minLength 1, and the SPA's generated Zod
		// schema silently drops any frame that fails it (src/lib/ws.ts's
		// parseFrameSafe) before it ever reaches useToolApprovalStore.enqueue.
		// Admitting it as pending would leave the calling tool hanging on
		// "Running..." for the full timeout with nothing any operator could
		// ever see or answer — exactly the D-03 defect. So this refuses the
		// request immediately instead: no WS broadcast (accepted=false,
		// mirroring the saturated path below, whose caller also skips the
		// broadcast), an instantly-delivered denial, and a loud log so a
		// caller that regresses this again is caught immediately rather
		// than by a UAT tester watching a spinner.
		total := r.missingTurnID.Add(1)
		slog.Error("approval: refusing request with empty turn id — a tool_approval_required frame with turn_id:\"\" fails the wire contract's minLength:1 and is silently dropped client-side, so the request would hang until timeout with no card ever rendered; denying immediately instead",
			"tool", toolName,
			"tool_call_id", toolCallID,
			"agent_id", agentID,
			"acting_session_id", actingSessionID,
			"missing_turn_id_total", total)
		synthetic := &approvalEntry{
			ApprovalID: uuid.New().String(),
			ToolCallID: toolCallID,
			ToolName:   toolName,
			Args:       args,
			AgentID:    agentID,
			SessionID:  actingSessionID,
			TurnID:     turnID,
			CreatedAt:  time.Now(),
			RoomRef:    extra.RoomRef, OriginLabel: extra.OriginLabel, RoomPreAdmission: extra.RoomPreAdmission,
			TaskRun:  extra.TaskRun,
			state:    ApprovalStateDeniedMissingTurnID,
			resultCh: make(chan ApprovalOutcome, 1),
		}
		synthetic.resultCh <- ApprovalOutcome{Approved: false, Reason: denialReasonMissingTurnID}
		return synthetic, false
	}

	if actingSessionID == "" {
		total := r.missingActingSessionID.Add(1)
		slog.Warn("approval: request has no acting session id — the entry cannot be cancelled and will only resolve on timeout",
			"tool", toolName,
			"tool_call_id", toolCallID,
			"agent_id", agentID,
			"turn_id", turnID,
			"missing_acting_session_total", total)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Saturation check (FR-016, MAJ-009), within the card's own group.
	pendingCount := 0
	for _, e := range r.entries {
		if e.state == ApprovalStatePending && e.TaskRun == extra.TaskRun {
			pendingCount++
		}
	}
	maxCap := r.maxPending
	if maxCap > 0 && pendingCount >= maxCap {
		// Return a synthetic saturated entry — caller must NOT emit WS event.
		synthetic := &approvalEntry{
			ApprovalID: uuid.New().String(),
			ToolCallID: toolCallID,
			ToolName:   toolName,
			Args:       args,
			AgentID:    agentID,
			SessionID:  actingSessionID,
			TurnID:     turnID,
			CreatedAt:  time.Now(),
			RoomRef:    extra.RoomRef, OriginLabel: extra.OriginLabel, RoomPreAdmission: extra.RoomPreAdmission,
			TaskRun:  extra.TaskRun,
			state:    ApprovalStateDeniedSaturated,
			resultCh: make(chan ApprovalOutcome, 1),
		}
		// Pre-deliver the outcome so the caller can receive without blocking.
		synthetic.resultCh <- ApprovalOutcome{Approved: false, Reason: denialReasonSaturated}
		return synthetic, false
	}

	e := &approvalEntry{
		ApprovalID: uuid.New().String(),
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Args:       args,
		AgentID:    agentID,
		SessionID:  actingSessionID,
		TurnID:     turnID,
		CreatedAt:  time.Now(),
		RoomRef:    extra.RoomRef, OriginLabel: extra.OriginLabel, RoomPreAdmission: extra.RoomPreAdmission,
		Skill: extra.Skill, skillRecheck: extra.SkillRecheck,
		TaskRun:  extra.TaskRun,
		state:    ApprovalStatePending,
		resultCh: make(chan ApprovalOutcome, 1),
	}

	// Arm the timeout timer (FR-016, SC-006: default gateway.go::defaultToolApprovalTimeout).
	// A card of a task run has none.
	if !e.TaskRun {
		e.ExpiresAt = e.CreatedAt.Add(r.timeout)
		e.timer = time.AfterFunc(r.timeout, func() {
			r.fireTimeout(e.ApprovalID)
			r.notifyTimedOut(e)
		})
	}

	r.entries[e.ApprovalID] = e
	r.pendingCount.Add(1)
	e.Login = extra.Login
	return e, true
}

// fireTimeout is called by the entry's timer goroutine.
// It transitions pending→denied_timeout, delivers the outcome, and schedules
// the entry's removal from the map (FR-018 retention window then delete).
func (r *approvalRegistryV2) fireTimeout(approvalID string) {
	r.mu.Lock()
	e, ok := r.entries[approvalID]
	if !ok || e.state != ApprovalStatePending {
		r.mu.Unlock()
		return
	}
	e.state = ApprovalStateDeniedTimeout
	r.pendingCount.Add(-1)
	r.scheduleTerminalDelete(approvalID)
	r.mu.Unlock()

	slog.Info("approval: timeout fired", "approval_id", approvalID, "tool", e.ToolName)
	e.resultCh <- ApprovalOutcome{Approved: false, Reason: "timeout"}
}

// notifyTimedOut tells the resolution listener about a timeout transition.
// It sits beside fireTimeout rather than inside it because fireTimeout's body
// is held byte-for-byte unchanged by ADR-058 FR-058-04. Only fireTimeout ever
// sets ApprovalStateDeniedTimeout and each entry's timer fires at most once,
// so observing that state here means THIS timer made the transition; a
// resolution that won the race left a different terminal state and notified
// from its own path.
func (r *approvalRegistryV2) notifyTimedOut(e *approvalEntry) {
	r.mu.Lock()
	timedOut := e.state == ApprovalStateDeniedTimeout
	listener := r.resolutionListener
	r.mu.Unlock()
	if timedOut && listener != nil {
		listener(e, ApprovalStateDeniedTimeout)
	}
}

// resolve applies an explicit ApprovalAction (approve/deny/cancel) to a pending approval —
// see ApprovalAction's doc comment for the wire-to-internal mapping.
//
// Resolution is BY APPROVAL ID and by nothing else (ADR-057 FR-081). The
// registry map is keyed by approval id and this lookup is its only entry
// point, so the round trip is independent of the entry's SessionID. That
// independence is a requirement, not an accident: the client responding to a
// delegated child's request only ever saw the frame's routing `session_id`
// (the chat's), while the entry is keyed by the child's acting session id
// (FR-080). Any future variant that matched on session id would break the
// round trip on the first delegated approval.
//
// recordGrant is finding #5's own addition: true only when the caller's
// wire action was literally "allow" (as opposed to "allow_once"), and
// meaningful only when action==ApprovalActionApprove — ignored for every
// other action. Carried into the delivered ApprovalOutcome.RecordGrant so
// the blocked caller (ultimately pkg/tools' D7/D8 pre-flight escalations)
// can tell the two apart. HandleToolApprovals computes this BEFORE calling
// resolve (rest_tool_registry.go's own recordGrant local), so it is already
// known at the exact moment this function needs to embed it in the outcome
// delivered on entry.resultCh — no second round-trip.
//
// Returns:
//   - resolveOK=true  → the state transitioned; HTTP 200 expected.
//   - resolveOK=false, gone=true  → entry is already terminal; HTTP 410 expected.
//   - resolveOK=false, gone=false → entry not found; HTTP 404 expected.
func (r *approvalRegistryV2) resolve(
	approvalID string,
	action ApprovalAction,
	recordGrant bool,
) (resolveOK bool, gone bool) {
	return r.resolveBy(approvalID, action, recordGrant, "")
}

// resolveBy is resolve with the deciding person's authenticated user id
// (empty for a system decision), carried on the delivered outcome for the
// consent audit record (channels security S3).
func (r *approvalRegistryV2) resolveBy(
	approvalID string,
	action ApprovalAction,
	recordGrant bool,
	approverUserID string,
) (resolveOK bool, gone bool) {
	return r.resolveAnswer(approvalID, action, recordGrant, approverUserID, nil, 0)
}

// timedAllowanceAnswer is the timed allowance a card answer recorded before
// the call was released (C-26): its wire length and wall-clock end. Carried
// on the outcome for the consent audit record.
type timedAllowanceAnswer struct {
	Duration string
	EndsAt   time.Time
	// Action is the wire answer when it is not "allow_for" (a skill
	// card's "approve_version_allow_for", C-24).
	Action string
}

// resolveAnswer is resolveBy with the timed allowance the answer recorded
// (nil for every other answer) and the time an "allow_for" answer chose
// (zero for every other answer).
func (r *approvalRegistryV2) resolveAnswer(
	approvalID string,
	action ApprovalAction,
	recordGrant bool,
	approverUserID string,
	allowance *timedAllowanceAnswer,
	allowFor time.Duration,
) (resolveOK bool, gone bool) {
	r.mu.Lock()
	e, ok := r.entries[approvalID]
	if !ok {
		r.mu.Unlock()
		return false, false
	}
	if e.state.isTerminal() {
		r.mu.Unlock()
		return false, true // HTTP 410
	}

	var newState ApprovalState
	var outcome ApprovalOutcome
	switch action {
	case ApprovalActionApprove:
		newState = ApprovalStateApproved
		outcome = ApprovalOutcome{Approved: true, Reason: "approved", RecordGrant: recordGrant, Allowance: allowance, AllowFor: allowFor}
	case ApprovalActionDeny:
		newState = ApprovalStateDeniedUser
		outcome = ApprovalOutcome{Approved: false, Reason: denialReasonUser}
	case ApprovalActionCancel:
		newState = ApprovalStateDeniedCancel
		outcome = ApprovalOutcome{Approved: false, Reason: denialReasonCancel}
	default:
		r.mu.Unlock()
		return false, false
	}

	e.state = newState
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	r.pendingCount.Add(-1)
	r.scheduleTerminalDelete(approvalID)
	listener := r.resolutionListener
	r.mu.Unlock()

	outcome.ApproverUserID = approverUserID
	if outcome.Approved {
		r.approvedCalls.record(e)
	}
	e.resultCh <- outcome
	if listener != nil {
		listener(e, newState)
	}
	return true, false
}

// cancelBatchShortCircuit transitions a pending entry to denied_batch_short_circuit.
// Used when a prior call in the same batch was denied/canceled (FR-065).
// Returns false if the entry is already terminal or not found.
func (r *approvalRegistryV2) cancelBatchShortCircuit(approvalID string) bool {
	r.mu.Lock()
	e, ok := r.entries[approvalID]
	if !ok || e.state.isTerminal() {
		r.mu.Unlock()
		return false
	}
	e.state = ApprovalStateDeniedBatchShortCircuit
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	r.pendingCount.Add(-1)
	r.scheduleTerminalDelete(approvalID)
	listener := r.resolutionListener
	r.mu.Unlock()

	e.resultCh <- ApprovalOutcome{Approved: false, Reason: denialReasonBatchShortCircuit}
	if listener != nil {
		listener(e, ApprovalStateDeniedBatchShortCircuit)
	}
	return true
}

// isPending reports whether the approval is still waiting for an answer.
func (r *approvalRegistryV2) isPending(approvalID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[approvalID]
	return ok && !e.state.isTerminal()
}

// get looks up an entry by approval ID.  Thread-safe; returns nil if not found.
func (r *approvalRegistryV2) get(approvalID string) *approvalEntry {
	r.mu.Lock()
	e := r.entries[approvalID]
	r.mu.Unlock()
	return e
}

// pendingApprovals returns a snapshot of all pending entries whose time limit,
// if they have one, is not over.
// Used for the session_state WS event.
func (r *approvalRegistryV2) pendingApprovals() []*approvalEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	out := make([]*approvalEntry, 0)
	for _, e := range r.entries {
		if e.state == ApprovalStatePending && (e.ExpiresAt.IsZero() || now.Before(e.ExpiresAt)) {
			out = append(out, e)
		}
	}
	return out
}

// cancelAllPendingForRestart transitions every pending approval to denied_restart.
// Called during graceful shutdown (FR-013, FR-048).
// Returns the IDs and tool names of canceled approvals for audit logging.
//
// On shutdown the gateway is going down anyway, so each canceled entry is
// scheduled for deletion via the same retention path as resolve/fireTimeout.
// This keeps the contract uniform across all terminal-state transitions and
// prevents the entries from leaking if the process happens to live longer
// than expected (e.g. a slow shutdown sequence).
func (r *approvalRegistryV2) cancelAllPendingForRestart() []approvalEntry {
	r.mu.Lock()
	var canceled []approvalEntry
	cancelledIDs := make([]string, 0)
	for _, e := range r.entries {
		if e.state == ApprovalStatePending {
			e.state = ApprovalStateDeniedRestart
			if e.timer != nil {
				e.timer.Stop()
				e.timer = nil
			}
			canceled = append(canceled, *e)
			cancelledIDs = append(cancelledIDs, e.ApprovalID)
			r.pendingCount.Add(-1)
		}
	}
	for _, id := range cancelledIDs {
		r.scheduleTerminalDelete(id)
	}
	listener := r.resolutionListener
	r.mu.Unlock()

	for i := range canceled {
		canceled[i].resultCh <- ApprovalOutcome{Approved: false, Reason: denialReasonRestart}
		if listener != nil {
			listener(&canceled[i], ApprovalStateDeniedRestart)
		}
	}
	return canceled
}

// cancelAllPendingForSessions auto-denies every pending approval whose
// SessionID matches ANY id in sessionIDs, using ApprovalStateDeniedCancel as
// the terminal state. Called by the cancel handler after the agent loop's
// interrupt entry point so that any agent-loop goroutine blocked on a resultCh
// select is unblocked immediately (FR-7).
//
// # Why this takes a SET (ADR-057 FR-032)
//
// Matching is by exact equality on SessionID, and under ADR-057 a delegated
// child's pending entry carries the CHILD's own acting session id (FR-080),
// not the chat's. A chat-level Stop that passed only the chat id would
// therefore match nothing inside any child, and the child's goroutine would
// stay blocked until its gateway.go::defaultToolApprovalTimeout approval
// timeout fired. Callers MUST pass the
// cancelled session's DESCENDANT SET — the session itself plus every session
// beneath it — which is why the parameter is a slice.
//
// Empty ids in sessionIDs are ignored: no entry may be cancelled by "", or a
// single malformed caller would auto-deny every entry that also failed to
// record an acting session id.
//
// reason is the human-readable explanation delivered in ApprovalOutcome.Reason;
// callers SHOULD pass "session canceled" (per FR-7 / EC-8).
//
// Returns the count of approvals auto-denied (for audit / observability).
// Approvals that are already terminal when this function runs are unaffected
// (FR-8 contract: tools whose execution has already started are not killed here).
func (r *approvalRegistryV2) cancelAllPendingForSessions(sessionIDs []string, reason string) int {
	targets := make(map[string]struct{}, len(sessionIDs))
	for _, sid := range sessionIDs {
		if sid == "" {
			continue
		}
		targets[sid] = struct{}{}
	}
	if len(targets) == 0 {
		return 0
	}

	n := r.cancelPendingMatching(func(e *approvalEntry) bool {
		_, hit := targets[e.SessionID]
		return hit
	}, reason)
	slog.Info("approval: auto-denied pending approvals on session cancel",
		"session_ids", sessionIDs, "count", n, "reason", reason)
	return n
}

// cancelAllPendingForAgent auto-denies every pending approval raised by
// agentID, using ApprovalStateDeniedCancel and delivering reason verbatim.
// Called when the agent is deleted (pkg/gateway/rest.go's deleteAgent): its
// pending approvals can no longer be meaningfully granted, and leaving them
// pending strands the blocked turn and every open approval dialog until the
// timeout. An empty agentID matches nothing.
func (r *approvalRegistryV2) cancelAllPendingForAgent(agentID, reason string) int {
	if agentID == "" {
		return 0
	}
	n := r.cancelPendingMatching(func(e *approvalEntry) bool { return e.AgentID == agentID }, reason)
	slog.Info("approval: auto-denied pending approvals for deleted agent",
		"agent_id", agentID, "count", n, "reason", reason)
	return n
}

// cancelPendingMatching transitions every PENDING entry for which match
// returns true to ApprovalStateDeniedCancel, delivers {Approved: false,
// Reason: reason} to each blocked caller, and notifies the resolution
// listener once per entry. match runs under r.mu and must not call back into
// the registry. Returns the number of entries transitioned.
func (r *approvalRegistryV2) cancelPendingMatching(match func(e *approvalEntry) bool, reason string) int {
	return r.cancelMatchingApprovals(match, reason, false, nil).Canceled
}

// cancelMatchingApprovals keeps Stop's already-approved count in the same
// critical section as pending -> denied_cancel. Legacy callers count only
// cancellations and never inspect or match terminal entries.
func (r *approvalRegistryV2) cancelMatchingApprovals(match func(e *approvalEntry) bool, reason string, countApproved bool, selected map[string]*approvalEntry) stopApprovalResult {
	r.mu.Lock()
	var result stopApprovalResult
	var toDeliver []*approvalEntry
	entries := r.entries
	if countApproved {
		// Keep selected terminal entries observable even if their registry
		// retention expires while this Stop is paused. Entry state is still
		// guarded by this mutex; a replacement has a distinct approval ID.
		entries = selected
	}
	for _, e := range entries {
		if countApproved && e.state == ApprovalStateApproved && match(e) {
			result.AlreadyApproved++
		}
		if e.state != ApprovalStatePending || !match(e) {
			continue
		}
		e.state = ApprovalStateDeniedCancel
		if e.timer != nil {
			e.timer.Stop()
			e.timer = nil
		}
		toDeliver = append(toDeliver, e)
		r.pendingCount.Add(-1)
	}
	for _, e := range toDeliver {
		r.scheduleTerminalDelete(e.ApprovalID)
	}
	listener := r.resolutionListener
	r.mu.Unlock()

	for _, e := range toDeliver {
		e.resultCh <- ApprovalOutcome{Approved: false, Reason: reason}
		if listener != nil {
			listener(e, ApprovalStateDeniedCancel)
		}
	}
	result.Canceled = len(toDeliver)
	return result
}

// cancelAllPendingForSession is the single-id convenience form of
// cancelAllPendingForSessions.
//
// It is correct only for a session with no live descendants. A chat-level Stop
// MUST use the plural form with the descendant set (ADR-057 FR-032) — see that
// method's doc for why a chat id alone matches nothing inside a delegated
// child.
func (r *approvalRegistryV2) cancelAllPendingForSession(sessionID, reason string) int {
	return r.cancelAllPendingForSessions([]string{sessionID}, reason)
}

// pendingCount returns a current count of pending approvals for the Prometheus gauge.
func (r *approvalRegistryV2) pendingGaugeValue() int64 {
	return r.pendingCount.Load()
}

// expiresInMsField is the wire value of expires_in_ms, relative to now: nil,
// so the field is left out, for a card without a time limit.
func (e *approvalEntry) expiresInMsField() *int {
	if e.ExpiresAt.IsZero() {
		return nil
	}
	ms := int(e.expiresInMs())
	return &ms
}

// expiresInMs returns milliseconds until this entry expires (clamped to 0).
// Only meaningful for a card with a time limit; see expiresInMsField.
func (e *approvalEntry) expiresInMs() int64 {
	remaining := time.Until(e.ExpiresAt)
	if remaining < 0 {
		return 0
	}
	return remaining.Milliseconds()
}
