package agent

import (
	"fmt"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// EventKind identifies a structured agent-loop event.
//
// MarshalJSON uses a value receiver and UnmarshalJSON uses a pointer receiver
// — the standard Go JSON codec pair. (recvcheck is disabled repo-wide for
// this forced pattern — see .golangci.yaml.) MarshalJSON cannot use a
// pointer receiver without breaking fmt.Stringer for value instances
// (e.g. range-loop variables).
type EventKind uint8

const (
	// EventKindTurnStart is emitted when a turn begins processing.
	EventKindTurnStart EventKind = iota
	// EventKindTurnEnd is emitted when a turn finishes, successfully or with an error.
	EventKindTurnEnd
	// EventKindLLMRequest is emitted before a provider chat request is made.
	EventKindLLMRequest
	// EventKindLLMDelta is emitted when a streaming provider yields a partial delta.
	EventKindLLMDelta
	// EventKindLLMResponse is emitted after a provider chat response is received.
	EventKindLLMResponse
	// EventKindLLMRetry is emitted when an LLM request is retried.
	EventKindLLMRetry
	// EventKindContextCompress is emitted when session history is forcibly compressed.
	EventKindContextCompress
	// EventKindToolExecStart is emitted immediately before a tool executes.
	EventKindToolExecStart
	// EventKindToolExecEnd is emitted immediately after a tool finishes executing.
	EventKindToolExecEnd
	// EventKindToolExecSkipped is emitted when a queued tool call is skipped.
	EventKindToolExecSkipped
	// EventKindSteeringInjected is emitted when queued steering is injected into context.
	EventKindSteeringInjected
	// EventKindFollowUpQueued is emitted when an async tool queues a follow-up system message.
	EventKindFollowUpQueued
	// EventKindInterruptReceived is emitted when a soft interrupt message is accepted.
	EventKindInterruptReceived
	// EventKindSubTurnSpawn is emitted when a sub-turn is spawned.
	EventKindSubTurnSpawn
	// EventKindSubTurnEnd is emitted when a sub-turn finishes.
	EventKindSubTurnEnd
	// EventKindSubTurnResultDelivered is emitted when a sub-turn result is delivered.
	EventKindSubTurnResultDelivered
	// EventKindSubTurnOrphan is emitted when a sub-turn result cannot be delivered.
	EventKindSubTurnOrphan
	// EventKindError is emitted when a turn encounters an execution error.
	EventKindError
	// EventKindTurnTimeout is emitted when a turn exceeds its configured timeout.
	EventKindTurnTimeout
	// EventKindEmptyResponseRetry is emitted when the LLM returns an empty response and a retry is attempted.
	EventKindEmptyResponseRetry
	// EventKindCompactionRetry is emitted when context compaction is triggered due to a timeout.
	EventKindCompactionRetry
	// EventKindBackgroundProcessKill is emitted when a background process is force-killed after exceeding its timeout.
	EventKindBackgroundProcessKill
	// EventKindRateLimit is emitted when an agent LLM or tool call is denied by a rate limit (SEC-26).
	EventKindRateLimit
	// EventKindWhatsAppPairing is emitted when the WhatsApp native channel produces
	// a linked-device pairing update (QR code or status) to surface in the SPA (#283).
	EventKindWhatsAppPairing
	// EventKindNotification is emitted when a user-facing notification is raised
	// (e.g. a scheduled run failed). Delivered live only to the recipient user's
	// WebSocket connections (#264).
	EventKindNotification
	// EventKindTaskStatusChanged is emitted when a workflow task transitions
	// status (queued→running→completed/failed). The WS forwarder turns it into a
	// task_status_changed frame so the SPA can invalidate its tasks cache.
	EventKindTaskStatusChanged
	// EventKindPlanStatusChanged is emitted when a Plan's state, plan_phase,
	// progress, or paused_reason changes (ADR-049 D4/D7, spec Part B R3). The
	// WS forwarder turns it into a plan_status frame, broadcast to every
	// connection (a Plan is workspace-scoped, not tied to one chat session —
	// mirrors EventKindTaskStatusChanged's broadcast, not EventKindNotification's
	// per-recipient filter).
	EventKindPlanStatusChanged
	// EventKindGoalStatusChanged is emitted whenever a session's `/goal` loop
	// state changes (set, round advance, met, bound reached, cleared —
	// ADR-049 D6/D7, spec Part B US-8). The WS forwarder turns it into a
	// goal_status frame, broadcast to every connection (mirrors
	// EventKindPlanStatusChanged/EventKindTaskStatusChanged's broadcast — the
	// SPA filters by session_id client-side).
	EventKindGoalStatusChanged
	// EventKindLoopStatusChanged is emitted whenever a session's `/loop` state
	// changes (set, run fired, run-cap reached, stop — ADR-049 D6/D7, spec
	// Part B US-9). The WS forwarder turns it into a loop_status frame,
	// broadcast to every connection.
	EventKindLoopStatusChanged
	// EventKindTaskRunStatus is emitted when a per-task-execution TaskRun
	// record (ADR-050, docs/internal/specs/task-run-history-spec.md §3.8 —
	// additive alongside Task.status/EventKindTaskStatusChanged) opens or
	// closes. A recurring occurrence's queued→in_progress→done transition
	// does not move Task.status between distinct values the calendar reads
	// (RD2), so the WS forwarder turns THIS event into a task_run_status
	// frame the calendar's per-occurrence chip can key off instead.
	EventKindTaskRunStatus
	// EventKindToolResultProjection is emitted when the D5 emptying pass
	// (ADR-066 FR-022, pkg/agent/empty_in_place.go) replaces an already
	// delivered tool result's content with the recall mark in the model's
	// window. The WS forwarder turns it into a tool_result_projection frame
	// (generated.ToolResultProjectionFrame) so the SPA can re-render the
	// matching tool call; on reload the same state is read from
	// ToolCall.content_state on the transcript.
	EventKindToolResultProjection
	// EventKindGoalOutcome is emitted once per goal ENDING, right after the
	// matching `system_subtype: goal_outcome` transcript entry was saved
	// (pkg/agent/goal_outcome.go). The WS forwarder turns it into a
	// goal_outcome frame (generated.GoalOutcomeFrame) — the lasting outcome
	// line in the chat thread — whose message id is that entry's id.
	EventKindGoalOutcome
	// EventKindJudgeVerdict is emitted once per Judge adjudication, right
	// after the matching `judge_verdict` transcript entry was saved
	// (TaskExecutor.writeJudgeVerdictTranscript / AgentLoop.writeGoalVerdict-
	// Transcript). The WS forwarder turns it into a live
	// generated.JudgeVerdictFrame push — the SAME conversion
	// (pkg/gateway/replay.go's toJudgeVerdictFrame) replay uses to
	// reconstruct the frame from the persisted entry, so a live push and a
	// replay of the same round can never disagree. Carries the verdict's own
	// session (task run session / goal session) so the SPA can anchor the
	// Verbose-chat-gated card in that specific chat thread, not just the
	// GLOBAL ActivityPanel.
	EventKindJudgeVerdict
	// EventKindSubagentMessage is emitted when a steered child reports
	// progress/checkpoint/blocker/question/goal_status to its steering
	// session (ADR-091 D7/I-4 — the ADR-053 subagent_message contract,
	// wired at last: "no emitter in Go and no consumer in the SPA today").
	// The WS forwarder turns it into a subagent_message frame
	// (generated.SubagentMessageFrame); the SAME event, persisted first,
	// is what the since-cursor replay returns after a reload.
	EventKindSubagentMessage
	// EventKindSubagentState is emitted on every lifecycle transition of a
	// steered child (queued -> running -> needs_input -> running ->
	// completed, etc. — ADR-091 D7/I-4). The WS forwarder turns it into a
	// subagent_state frame (generated.SubagentStateFrame); persisted first,
	// exactly like EventKindSubagentMessage.
	EventKindSubagentState

	// EventKindProviderRetry (provider-messages spec §7.4, C-8/MAJ-102) is
	// emitted by the fallback chain's per-candidate retry loop every time
	// it is ABOUT to re-call the same candidate after a rate-limit class
	// failure. The hub forwards it as a provider_retry frame built from
	// the payload's named fields only (C-2/MAJ-015: never the raw error
	// text — LLMRetryPayload.Error stays log-only).
	EventKindProviderRetry

	// EventKindProviderFallback (provider-messages spec §7.4, MIN-102/
	// MIN-103/C-18) is emitted when a fallback candidate ANSWERED after
	// the primary was unavailable — including the cooldown-skip path
	// (C-18). The hub forwards it as a provider_fallback frame and the
	// transcript note is persisted once per session per (unavailable,
	// answered) pair (derived from the transcript, per-turn scoped).
	EventKindProviderFallback
	// EventKindHelperEvent follows a durable immutable helper-event chat row.
	EventKindHelperEvent
	// EventKindProviderStatus (issues #1478, #1280) reports the state of the
	// provider call a running turn waits on: waiting (silent for a while),
	// responding (data again, or the call returned, after waiting) and
	// recovered (the call succeeded after automatic retries). Payload:
	// ProviderStatusPayload. The hub forwards it as a provider_status frame.
	EventKindProviderStatus

	// EventKindUserMessagePersisted (#1442) is emitted by ProcessScheduled
	// immediately AFTER a scheduled/heartbeat prompt's transcript append
	// succeeds. The gateway's session-hub sync tap translates it into exactly
	// one user_message frame (id, content and attribution taken verbatim
	// from the carried entry) for the viewers bound to that session, so the
	// run's live view shows the prompt without a reload. Interactive turns
	// never emit it: their echo stays websocket_chat.go's publishUserMessage,
	// so no turn is echoed twice. Payload: UserMessagePersistedPayload.
	EventKindUserMessagePersisted

	// EventKindSystemLine carries one server-written chat line that was
	// created and saved once (system_line.go, notifications spec §7.5); the
	// hub sends it as a system_line frame with its seq. Any system line uses
	// it. Payload: SystemLinePayload.
	EventKindSystemLine

	eventKindCount
)

// Compile-time assertion: eventKindNames must have exactly eventKindCount entries.
var _ [eventKindCount]string = eventKindNames

var eventKindNames = [...]string{
	"turn_start",
	"turn_end",
	"llm_request",
	"llm_delta",
	"llm_response",
	"llm_retry",
	"context_compress",
	"tool_exec_start",
	"tool_exec_end",
	"tool_exec_skipped",
	"steering_injected",
	"follow_up_queued",
	"interrupt_received",
	"subturn_spawn",
	"subturn_end",
	"subturn_result_delivered",
	"subturn_orphan",
	"error",
	"turn_timeout",
	"empty_response_retry",
	"compaction_retry",
	"background_process_kill",
	"rate_limit",
	"whatsapp_pairing",
	"notification",
	"task_status_changed",
	"plan_status_changed",
	"goal_status_changed",
	"loop_status_changed",
	"task_run_status",
	"tool_result_projection",
	"goal_outcome",
	"judge_verdict",
	"subagent_message",
	"subagent_state",
	"provider_retry",
	"provider_fallback",
	"helper_event",
	"provider_status",
	"user_message_persisted",
	"system_line",
}

// String returns the stable string form of an EventKind.
func (k EventKind) String() string {
	if k >= eventKindCount {
		return fmt.Sprintf("event_kind(%d)", k)
	}
	return eventKindNames[k]
}

// MarshalJSON emits the canonical string form of an EventKind so that
// subprocess hooks (and any other JSON consumer) see e.g. "tool_exec_start"
// rather than the underlying uint8 index 8. Without this, the wire payload
// for hook.event notifications was an integer that subprocess authors had
// to map manually — and the index would silently shift if a new EventKind
// was added in the middle of the enum.
//
// Regression guard for #164.
func (k EventKind) MarshalJSON() ([]byte, error) {
	return []byte(`"` + k.String() + `"`), nil
}

// UnmarshalJSON parses the canonical string form back into an EventKind.
// Round-trips with MarshalJSON. Returns an error for unknown names so a
// typo or stale schema gets surfaced instead of silently mapping to
// EventKindTurnStart (the zero value).
func (k *EventKind) UnmarshalJSON(data []byte) error {
	// Strip surrounding quotes.
	if len(data) < 2 || data[0] != '"' || data[len(data)-1] != '"' {
		return fmt.Errorf("EventKind: expected JSON string, got %s", data)
	}
	name := string(data[1 : len(data)-1])
	for i, n := range eventKindNames {
		if n == name {
			*k = EventKind(i)
			return nil
		}
	}
	return fmt.Errorf("EventKind: unknown name %q", name)
}

// Event is the structured envelope broadcast by the agent EventBus.
type Event struct {
	Kind    EventKind `json:"Kind"`
	Time    time.Time `json:"Time"`
	Meta    EventMeta `json:"Meta"`
	Payload any       `json:"Payload"`
}

// EventMeta contains correlation fields shared by all agent-loop events.
type EventMeta struct {
	AgentID      string `json:"AgentID"`
	TurnID       string `json:"TurnID"`
	ParentTurnID string `json:"ParentTurnID"`
	SessionKey   string `json:"SessionKey"`
	Iteration    int    `json:"Iteration"`
	TracePath    string `json:"TracePath"`
	Source       string `json:"Source"`
}

// TurnEndStatus describes the terminal state of a turn.
type TurnEndStatus string

const (
	// TurnEndStatusCompleted indicates the turn finished normally.
	TurnEndStatusCompleted TurnEndStatus = "completed"
	// TurnEndStatusError indicates the turn ended because of an error.
	TurnEndStatusError TurnEndStatus = "error"
	// TurnEndStatusAborted indicates the turn was hard-aborted and rolled back.
	TurnEndStatusAborted TurnEndStatus = "aborted"
	// TurnEndStatusParked indicates the turn stopped because a tool call
	// (message_parent kind=question wait=true) parked the calling session's
	// own durable LifecycleRecord in needs_input (ADR-053 §5.1), awaiting a
	// parent response via `delegate respond`. Deliberately distinct from
	// Aborted: there is no rollback and no error — the turn's history up to
	// and including the parking tool call's own recorded result is left
	// intact (runTurn returns immediately after finishing that bookkeeping),
	// so a later `respond` + steering-queue resume continues from exactly
	// this point rather than replaying or discarding anything. See
	// pkg/agent/loop.go's runTurn tool-execution loop (the
	// toolResult.ParksTurn check, tools.ToolResult's doc comment) — the sole
	// producer of this status — for the full defect this closes (C2/ADR-057
	// UAT 2026-08-03): before it existed, a successful park still left the
	// in-memory turn loop blind to its own session's lifecycle transition,
	// so the turn kept running additional LLM iterations/tool calls past the
	// park, eventually overwriting the durable needs_input record before any
	// `respond` could ever reach it.
	TurnEndStatusParked TurnEndStatus = "parked"
)

// TurnStartPayload describes the start of a turn.
type TurnStartPayload struct {
	// ChatNotice is internal plumbing: only the generated frame reaches viewers.
	ChatNotice *generated.ReplayMessageFrame `json:"-"`
	// SessionID is the turn's transcript session — the key
	// ActiveForegroundTurnInfo reads — and StartedAt the instant it reports.
	// The gateway names the turn to that chat's tabs from these (#1428 step 2
	// turn_started); never look the session up from ChatID.
	SessionID   string
	StartedAt   time.Time
	Channel     string
	ChatID      string
	UserMessage string
	MediaCount  int
	// IsRoot is true when this turn has no parent (parentTurnID == "").
	// It has NO consumer today: the WS forwarder's root-turn-ended latch,
	// which this used to reset (#605), was removed together with the
	// orphan watchdog under ADR-091 D1, and EventKindTurnStart now sits in
	// the forwarder's ignored list (websocket_forward.go). The field is
	// still populated because it is cheap, honest and the natural place to
	// reattach a root/child distinction if one is needed again — but do
	// not assume a reader exists; check before relying on it.
	IsRoot bool

	ordinaryToolSaveTerminal *ordinaryToolSaveTerminal
	ordinarySavedInputID     string
}

// TurnEndPayload describes the completion of a turn.
type TurnEndPayload struct {
	Status          TurnEndStatus
	Iterations      int
	Duration        time.Duration
	FinalContentLen int
	// ChatID is the chat session this turn belongs to. It was populated so
	// the WS watchdog could scope orphan detection to the correct
	// connection; that watchdog is gone (ADR-091 D1), so nothing in
	// pkg/gateway reads it today.
	ChatID string
	// SessionID is the transcript-store session ID for this turn, carried
	// end-to-end so a consumer need not do the sessionIDs reverse-lookup.
	// No non-test consumer reads it at present.
	SessionID string
	// IsRoot is true when this turn has no parent (parentTurnID == "").
	// It armed the orphan watchdog on root turn-end only, to avoid spurious
	// interrupts from sibling sub-turn completions. That watchdog was
	// retired under ADR-091 D1 — a delegated child is a session of its own
	// and is designed to outlive its parent's turn — so this field has no
	// reader today.
	IsRoot bool
}

// LLMRequestPayload describes an outbound LLM request.
type LLMRequestPayload struct {
	Model         string
	MessagesCount int
	ToolsCount    int
	MaxTokens     int
	Temperature   float64
}

// LLMResponsePayload describes an inbound LLM response.
type LLMResponsePayload struct {
	ContentLen   int
	ToolCalls    int
	HasReasoning bool
}

// LLMDeltaPayload describes a streamed LLM delta.
type LLMDeltaPayload struct {
	ContentDeltaLen   int
	ReasoningDeltaLen int
}

// LLMRetryPayload describes a retry of an LLM request.
type LLMRetryPayload struct {
	Attempt    int
	MaxRetries int
	Reason     string
	Error      string
	Backoff    time.Duration

	// Provider-messages spec §7.2/§7.4 (C-11/MAJ-108): the failing
	// attempt's identity, the wall-clock times the retry frame renders,
	// the per-turn attempt cap, and the session the frame is scoped to.
	// Additive — existing producers keep zero values and the delegated
	// path stays dark (§13: no provider_retry frame for it).
	Provider    string
	Model       string
	RetryAt     time.Time
	SentAt      time.Time
	MaxAttempts int
	SessionID   string
	// ChildSessionID (#1537 FR-001/002) is the helper's own chat when the
	// retrying turn's own chat differs from its top chat (SessionID). The hub
	// then publishes the retry twice: to this chat without identity fields,
	// and to SessionID as the named copy. Empty for a chat's own turn.
	ChildSessionID string

	// Text is the retry line's cause sentence without the retry clause
	// (notifications spec §7.4 ProviderRetryFrame.text), assembled by the
	// emitter from the failure it observed; read through FrameText.
	Text string

	// ContextWindowNotice is the already-persisted context diagnostic. The hub
	// publishes this generated frame once; no ordinary chat message is produced.
	ContextWindowNotice *generated.ContextWindowNoticeFrame
}

// ContextCompressReason identifies why emergency compression ran.
type ContextCompressReason string

const (
	// ContextCompressReasonProactive indicates compression before the first LLM call.
	ContextCompressReasonProactive ContextCompressReason = "proactive_budget"
	// ContextCompressReasonRetry indicates compression during context-error retry handling.
	ContextCompressReasonRetry ContextCompressReason = "llm_retry"
)

// ContextCompressPayload describes a forced history compression.
type ContextCompressPayload struct {
	Reason            ContextCompressReason
	DroppedMessages   int
	RemainingMessages int
}

// ToolExecStartPayload describes a tool execution request.
//
// tool_call_start is class (a) per the ADR-057 W5 audit (FR-089, BDD-16): a
// child turn genuinely emits it. See SessionID below.
type ToolExecStartPayload struct {
	ToolCallID session.ToolCallID
	ChatID     string
	// SessionID is the transcript-store session ID for this turn.
	//
	// The WS forwarder stamps the outbound tool_call_start frame's wire
	// session_id directly from this field. It therefore holds the producing
	// turn's own transcript identity.
	SessionID string
	Tool      string
	Arguments map[string]any
	// StartedAt is the admitted execution start, not the event timestamp.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// ActivityDescription is sanitized display metadata, not a tool argument.
	ActivityDescription string `json:"activity_description,omitempty"`
	// ParentSpawnCallID is non-empty when this tool call fires inside a sub-turn.
	// It equals the parent spawn tool call's ToolCall.ID (FR-H-002).
	// The WebSocket forwarder propagates this as parent_call_id on outbound frames (FR-H-005).
	ParentSpawnCallID session.ToolCallID
	// AgentID is the agent executing this tool call.
	// FR-I-008: live tool_call_start frames must carry agent_id to match replay frame parity.
	AgentID string
}

// ToolExecEndPayload describes the outcome of a tool execution.
//
// tool_call_result is class (a) per the ADR-057 W5 audit (FR-089, BDD-16): a
// child turn genuinely emits it. See SessionID below.
type ToolExecEndPayload struct {
	ToolCallID session.ToolCallID
	ChatID     string
	// SessionID is the transcript-store session ID for this turn.
	//
	// The WS forwarder stamps tool_call_result.session_id directly from this
	// producing turn's transcript identity.
	SessionID  string
	Tool       string
	Duration   time.Duration
	ForLLMLen  int
	ForUserLen int
	IsError    bool
	// DurationMeasured attests that Duration ends at the authoritative return
	// of the admitted synchronous invocation, not a refusal or launch receipt.
	DurationMeasured bool
	// StartedAt and ActivityDescription carry the same admitted facts as the
	// start event, so a result can be displayed without a preceding start.
	StartedAt           *time.Time `json:"started_at,omitempty"`
	ActivityDescription string     `json:"activity_description,omitempty"`
	// Cancelled is a terminal display outcome for this call, not a turn Stop.
	Cancelled bool
	Async     bool
	// Result is the tool's ForLLM content, forwarded to the browser via WebSocket
	// so rich tool UIs (e.g., browser screenshot preview) can render the result.
	Result string
	// ParentSpawnCallID is non-empty when this tool call fires inside a sub-turn.
	// It equals the parent spawn tool call's ToolCall.ID (FR-H-002).
	// The WebSocket forwarder propagates this as parent_call_id on outbound frames (FR-H-005).
	ParentSpawnCallID session.ToolCallID
	// AgentID is the agent executing this tool call.
	// FR-I-008: live tool_call_result frames must carry agent_id to match replay frame parity.
	AgentID string
	// OpenInLibrary is show_to_user's open request (chat-links "Tool-to-hub
	// seam"), copied from the tool result only on success. The gateway turns
	// it into the live-only open_in_library frame; it is never persisted, so
	// no replay can rebuild it. Nil for every other tool and every error.
	OpenInLibrary *tools.LibraryOpenTarget
}

// ToolExecSkippedPayload describes a skipped tool call.
type ToolExecSkippedPayload struct {
	Tool   string
	Reason string
	// DeniedAsk is set only when an asked (ask-policy) call does not run: a
	// person's Deny, an expired or a cancelled approval (denyAskedCall), a
	// policy that changed to deny after the approval (enforceExecutionPolicy),
	// or a Stop accepted after the approval (skipAfterStop).
	// The gateway forwards it to the live chat as the call's one
	// tool_call_result frame (#2084, CA ruling 2026-12-05 option 1). Nil for
	// every other skip.
	DeniedAsk *DeniedAskResult
}

// DeniedAskResult identifies a denied asked call and carries the text the
// transcript saved for it (its Result["text"]), so the live frame and a
// later replay show the same sentence from one source.
type DeniedAskResult struct {
	ToolCallID session.ToolCallID
	ChatID     string
	// SessionID is the tool-producing session's transcript identity, the
	// same value ToolExecEndPayload.SessionID carries.
	SessionID         string
	AgentID           string
	ParentSpawnCallID session.ToolCallID
	// Text is the value settleAskToolCallTranscript saved as Result["text"].
	Text string
}

// SteeringInjectedPayload describes steering messages appended before the next LLM call.
type SteeringInjectedPayload struct {
	Count           int
	TotalContentLen int
}

// FollowUpQueuedPayload describes an async follow-up queued back into the inbound bus.
type FollowUpQueuedPayload struct {
	SourceTool string
	Channel    string
	ChatID     string
	ContentLen int
}

type InterruptKind string

const (
	InterruptKindSteering InterruptKind = "steering"
	InterruptKindGraceful InterruptKind = "graceful"
	InterruptKindHard     InterruptKind = "hard_abort"
)

// InterruptReceivedPayload describes accepted turn-control input.
type InterruptReceivedPayload struct {
	Kind       InterruptKind
	Role       string
	ContentLen int
	QueueDepth int
	HintLen    int
}

// SubTurnStatus describes the terminal state of a sub-turn.
// Using a named type prevents accidental use of arbitrary strings at call sites.
// JSON marshaling is identical to a plain string.
type SubTurnStatus string

const (
	// SubTurnStatusSuccess indicates the sub-turn completed normally.
	SubTurnStatusSuccess SubTurnStatus = "success"
	// SubTurnStatusError indicates the sub-turn ended with an error.
	SubTurnStatusError SubTurnStatus = "error"
	// SubTurnStatusCancelled indicates THIS sub-turn's own cancel was
	// explicitly claimed — i.e. RequestCancel targeted the sub-turn
	// directly (childTS.cancelFired == true when its context was
	// canceled), not merely inherited via a parent's hard-abort cascade.
	// A later RequestCancel against that same session can find and cancel the
	// active turn directly. This is distinct from
	// SubTurnStatusInterrupted below, which covers the cascade case
	// (childTS.cancelFired stays false there — the parent's Finish(true)
	// cascades via Finish(true) directly on children, bypassing
	// ClaimCancel entirely).
	//
	//nolint:misspell // wire value "cancelled" matches frontend TS union in src/store/chat.ts, src/lib/ws.ts
	SubTurnStatusCancelled SubTurnStatus = "cancelled"
	// SubTurnStatusInterrupted indicates the sub-turn was interrupted by its
	// parent's hard-abort cascade (the common case — pre-ADR-091 this was
	// decided by the deleted spawnSubTurn's cleanup defer, via the
	// childCtx.Err()==context.Canceled check; today, steer_audience.go's
	// SteerUpwardDeliverer.Deliver maps steer.OutcomeInterrupted onto this
	// status — see steer_frames.go::deliverSubagentEnd). The wire contract's
	// SubagentEndFrame.reason field (surfaced from SubTurnEndPayload.Reason)
	// is DOCUMENTED as populated only for this status; see
	// SubTurnEndPayload.Reason's own field doc comment below for the ADR-091
	// fix lane RX-SUBTURN finding that nothing currently sets that field.
	SubTurnStatusInterrupted SubTurnStatus = "interrupted"
	// SubTurnStatusTimeout indicates the sub-turn exceeded its configured
	// timeout. Deliberately routed to SubTurnStatusError in practice, not
	// this value — pre-ADR-091, the deleted spawnSubTurn's cleanup defer
	// distinguished an external cancel (context.Canceled) from every other
	// error case, including a genuine context.DeadlineExceeded from the
	// sub-turn's own Timeout config expiring, which fell through to
	// SubTurnStatusError (a real failure, not a cancellation, from the
	// sub-turn's own point of view); today, deliverSubagentEnd
	// (steer_frames.go) maps steer.OutcomeTimedOut onto THIS status
	// directly — a change from the pre-ADR-091 routing this comment
	// describes, flagged here rather than silently reconciled. This value
	// remains declared for wire-contract completeness (the SPA's
	// SUBAGENT_END_STATUSES validation set already includes it) and as a
	// documented, intentional design choice, not an oversight.
	SubTurnStatusTimeout SubTurnStatus = "timeout"
	// SubTurnStatusParked indicates the sub-turn stopped because a
	// message_parent(kind="question", wait=true) call parked its own
	// session in needs_input (ADR-057 UAT defect C2 fix) — mirrors
	// TurnEndStatusParked (this file, above). Pre-ADR-091, the deleted
	// spawnSubTurn's endStatus switch (pkg/agent/subturn.go) checked
	// lastTurnStatus against TurnEndStatusParked to set this value; today,
	// steer_frames.go::deliverSubagentEnd maps steer.OutcomeParkedQuestion
	// onto this status directly. Named identically to TurnEndStatusParked's wire
	// value ("parked") end-to-end — turn status, this SubTurnStatus, and
	// the SubagentEndFrame.status wire enum all use the same literal — so
	// no per-layer translation is needed. Deliberately NOT named
	// "needs_input" to match the durable session-lifecycle state
	// (session.LifecycleNeedsInput): that state is long-lived and outlives
	// THIS span (a later `delegate respond` runs a fresh sub-turn with its
	// own new span_id, not a continuation of this one), whereas this value
	// describes only this one-shot span's own terminal outcome. Not an
	// error, not a success, not a cancellation, not a timeout — the SPA
	// must render it as a distinct "paused" state, not fall through to any
	// of those (see src/lib/toolStatusConfig.tsx's getSpanStatusDot).
	SubTurnStatusParked SubTurnStatus = "parked"
)

// SubTurnSpawnPayload describes the creation of a child turn.
// FR-H-004: carries span_id, parent_call_id, task_label, agent_id for the WS forwarder.
type SubTurnSpawnPayload struct {
	AgentID      string
	Label        string
	ParentTurnID string
	// SpanID is SubagentSpanID(ParentSpawnCallID, generation). Generation 1
	// is "span_" + the call id. Generation N >= 2 appends "_g<N>". The id
	// is not derivable from the call id alone; the generation is required.
	SpanID string
	// ParentSpawnCallID is the ToolCall.ID of the spawn tool call that triggered this sub-turn.
	// This is the correlation anchor for the subagent span.
	ParentSpawnCallID session.ToolCallID
	// TaskLabel is the human-readable label for the sub-turn task (from spawn tool's label param).
	TaskLabel string
	// ChatID is needed so the WS forwarder can route this event to the right connection.
	ChatID string
	// SessionID is the ROUTING session id (ADR-057 FR-011/FR-017), NOT this
	// child turn's own transcript session.
	//
	// FROZEN CONTRACT (ADR-057 Rule 7, this field owned by U23 — do not
	// "tidy" it to the child): sourced from the PARENT's turnState — today
	// parentTS.transcriptSessionID (U7, in the pre-ADR-091 subturn.go, since deleted); once
	// U3's turn.go role split (W4) lands, that becomes
	// parentTS.routingSessionID, still parent-scoped. subagent_start is
	// class (b) per the W5 audit (FR-089, BDD-98): emitted by the PARENT
	// about the child, so SessionID names the producing parent.
	// The child's own identity already rides this same payload as Label
	// (set to childID at the spawn call site) and SpanID/ParentSpawnCallID.
	// Repointing SessionID to the child here would split a delegation's
	// span from its own steps in the SPA's frame bucketing
	// (src/store/chat.ts, grill #2 finding C-2) on the live connection, on
	// the FIRST delegation — not merely after a reload.
	SessionID string
}

// SubTurnEndPayload describes the completion of a child turn.
// FR-H-004: carries span_id, status, duration_ms for the WS forwarder.
type SubTurnEndPayload struct {
	AgentID string
	Status  SubTurnStatus
	// SpanID matches the corresponding SubTurnSpawnPayload: SubagentSpanID
	// of ParentSpawnCallID and the generation, not the call id alone.
	SpanID string
	// ParentSpawnCallID is the ToolCall.ID of the spawn tool call that triggered this sub-turn.
	ParentSpawnCallID session.ToolCallID
	// DurationMS is the wall-clock duration of the sub-turn in milliseconds.
	DurationMS int64
	// ChatID is needed so the WS forwarder can route this event to the right connection.
	ChatID string
	// SessionID is the ROUTING session id (ADR-057 FR-011/FR-017), NOT this
	// child turn's own transcript session — sourced from the PARENT's
	// turnState, today parentTS.transcriptSessionID at
	// the pre-ADR-091 subturn.go (U7, since deleted). See SubTurnSpawnPayload.SessionID's
	// doc comment for the full frozen-contract rationale (ADR-057 Rule 7,
	// owned by U23), which applies identically here: subagent_end is class
	// (b) (FR-089, BDD-98), so producing_session_id would always equal this
	// field and is therefore always absent — do not repoint to the child.
	SessionID string
	// Reason was DOCUMENTED to be populated ONLY when Status ==
	// SubTurnStatusInterrupted (FIX 4, 7-reviewer-gate follow-up on the
	// Wave 3 fix pass), mirroring the wire contract's SubagentEndFrame.reason
	// field ("why the sub-turn was
	//nolint:misspell // documents the literal wire enum value, matches frontend TS union
	// interrupted by the parent" — parent_timeout | parent_cancelled |
	// parent_done_early | unknown). Pre-ADR-091, the deleted spawnSubTurn's
	// cleanup defer set this from the cheapest honest signal available at
	// that point (parentTS.cancelFired) — this does NOT yet distinguish a
	// live user cancel from a scheduled run's deadline force-abort, both of
	// which reach parentTS.cancelFired via the same RequestCancel path; a
	// finer split would require threading the canceller identity through
	// turnState, out of scope for the original fix. Empty for every other
	// Status value.
	//
	// ADR-091 fix lane RX-SUBTURN finding (comment-only; code unchanged):
	// steer_frames.go::deliverSubagentEnd, the ONLY current constructor of
	// this payload, never sets this field — grep confirms no assignment to
	// Reason (or SubTurnEndPayload{...Reason: ...}) anywhere in production
	// code. pkg/gateway/websocket_forward.go::onSubTurnEnd still forwards it
	// to the wire (`if p.Reason != "" { ... }`), and its own comment there
	// says the frontend (SubagentBlock.tsx) already renders it — so today
	// this field, and the wire's SubagentEndFrame.reason it feeds, appear to
	// always be empty for an interrupted sub-turn, where they previously
	// carried a real value. Flagged for the team to confirm and fix in
	// code; not fixed here (comment-only lane).
	Reason string
}

// SubTurnResultDeliveredPayload describes delivery of a sub-turn result.
type SubTurnResultDeliveredPayload struct {
	TargetChannel string
	TargetChatID  string
	ContentLen    int
}

// SubTurnOrphanPayload describes a sub-turn result that could not be delivered.
type SubTurnOrphanPayload struct {
	ParentTurnID string
	ChildTurnID  string
	Reason       string
}

// ErrorPayload describes an execution error inside the agent loop.
//
// ProviderError (ADR-051 §RD5 CRIT-001) carries the structured
// *ProviderError — status + body + wrapped error — so the classifier at
// the two choke points (appendErrorTranscript write + WS-forwarder
// EventKindError live) sees real provider data instead of a stringified
// message. Optional: non-provider error paths (hook aborts, internal
// model_switch failures, rate-limit denials) leave it nil and the
// classifier falls back to substring matching on Message.
//
// Detail is computed live at the forwarder (NEVER persisted); only the
// WS path surfaces it, behind Verbose Chat (operator Q2).
type ErrorPayload struct {
	// ChatNotice is internal; only this already-saved generated replay reaches viewers.
	ChatNotice *generated.ReplayMessageFrame `json:"-"`
	// ErrorNotice is internal (P6 fix round 1, B1): the already-saved
	// generated replay_error frame for a completion whose persisted transcript
	// entry carries status "error", so a live tab is delivered exactly what a
	// reload renders for the same entry (entry_id = the saved entry's id).
	// Handled by the gateway's hubError like ChatNotice; never a wire payload.
	ErrorNotice   *generated.ReplayErrorFrame `json:"-"`
	Stage         string
	Code          string
	Message       string
	ProviderError *ProviderError
	// Detail is an optional controller-authored diagnostic for a curated
	// Code whose Message is catalogue copy (e.g. judge_conclusion_failed):
	// WireLLMError builds the Verbose-only wire detail from it (scrubbed,
	// length-bounded) instead of from Message. Never shown as ordinary copy.
	Detail string
	// ProviderSays is the provider's own words the agent already extracted
	// and masked for the final failure (notifications spec §13.3), for a
	// failure with no HTTP answer for WireLLMError to re-read: a stream
	// error event, whose own error.message it is. Empty when the provider
	// said nothing.
	ProviderSays string
	// Retryable is the agent's own verdict on whether the final failure can
	// be retried, decided once in TranslateTurnError (a server fault inside
	// a stream has no HTTP status from which to read it again). WireLLMError
	// takes it as is; nil means no verdict, and the frame works it out from
	// the code and status as before.
	Retryable *bool
	// ChatID is needed so the WS event forwarder can route this event to the
	// originating connection via matchesChatID.
	ChatID string
	// SessionID is the routing session id (ADR-057). matchesEvent falls back
	// on this so a second tab or a reload attached to the same session still
	// receives the typed error. ChatID alone dies when ServeHTTP mints a new
	// webchat: uuid per connection. Not a wire-frame field — ErrorFrame is
	// .strict() and already has its own session_id.
	SessionID string
	// RefusedInput marks an error that refuses ONE person's message and ends
	// no turn (SFH-R5-2): the gateway sends it scoped to that message, so a
	// turn still streaming in another view of the chat keeps its answer. An
	// uncoded refused-input Message is an Omnipus sentence and is shown as
	// written.
	RefusedInput bool
	// RefusedInputEntryID is the saved transcript entry id of the refused
	// message; the gateway reads that entry's client message id from it.
	RefusedInputEntryID string
}

// TurnTimeoutPayload describes a provider request that timed out inside a
// turn (classified FailoverTimeout or a transient stream reset) and is being
// recovered. It is not a turn deadline — turns have none (issue #1306).
type TurnTimeoutPayload struct {
	Compacted bool
	Retried   bool
}

// EmptyResponseRetryPayload describes a retry triggered by an empty LLM response.
type EmptyResponseRetryPayload struct {
	Attempt    int
	MaxRetries int
}

// CompactionRetryPayload describes context compaction triggered during a timeout recovery.
type CompactionRetryPayload struct {
	DroppedMessages   int
	RemainingMessages int
}

// BackgroundProcessKillPayload describes a background process that was force-killed.
type BackgroundProcessKillPayload struct {
	PID             int
	MaxSeconds      int
	TerminatedClean bool
}

// RateLimitPayload describes a rate-limit denial for an LLM or tool call (SEC-26).
// ChatID routes the frame to the originating connection. SessionID is the
// fallback so a second tab or a reload attached to the same session still
// receives the denial after ServeHTTP mints a new webchat: uuid.
type RateLimitPayload struct {
	Scope             string  `json:"scope"`
	Resource          string  `json:"resource"` // "llm_call" or "tool_call"
	PolicyRule        string  `json:"policy_rule"`
	RetryAfterSeconds float64 `json:"retry_after_seconds"`
	AgentID           string  `json:"agent_id,omitempty"`
	ChatID            string  `json:"chat_id,omitempty"`
	// SessionID is the routing session id (ADR-057). matchesEvent falls
	// back on this so a second tab or a reload still receives the
	// dedicated rate_limit frame. ChatID alone dies when ServeHTTP mints
	// a new webchat: uuid per connection. Not a new wire field —
	// RateLimitFrame already has session_id.
	SessionID string `json:"session_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

// NotificationAdminBroadcast is the sentinel Recipient value used when a
// notification could not be routed to a specific user and must reach every
// connected client instead (single-user model — no role distinction; W-7
// fallback). The constant name is kept for historical/call-site continuity.
const NotificationAdminBroadcast = "*admin*"

// NotificationPayload carries a user-facing notification for the live WS push
// (#264). It is delivered ONLY to connections whose userID equals Recipient
// (or, when Recipient == NotificationAdminBroadcast, to every connected
// client — single-user model, no role distinction).
type NotificationPayload struct {
	// Recipient is the username the notification is for, or
	// NotificationAdminBroadcast to fan out to every connected client.
	Recipient        string `json:"recipient"`
	ID               string `json:"id"`
	NotificationType string `json:"notification_type"`
	Title            string `json:"title"`
	Body             string `json:"body,omitempty"`
	Severity         string `json:"severity"`
	Read             bool   `json:"read"`
	CreatedAtMs      int64  `json:"created_at_ms"`
	ScheduleID       string `json:"schedule_id,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	AgentID          string `json:"agent_id,omitempty"`

	// Frame selects the centre frame the forwarder sends (notifications spec
	// §7.2): notification_created (also when empty), notification_changed,
	// notification_deleted or notification_cleared.
	Frame string `json:"frame,omitempty"`
	// Change is the notification_changed kind: updated, read or resolved.
	Change string `json:"change,omitempty"`
	// Popup is the server's pop-up verdict on a created frame (§10.1).
	Popup bool `json:"popup,omitempty"`
	// Notification is the full stored entry for created/changed frames. When
	// nil on a created frame, the forwarder builds it from the flat fields
	// above.
	Notification *generated.Notification `json:"notification,omitempty"`
	// RemovedIDs and Revision carry a deleted (one id) or cleared (all ids of
	// one operation) frame; Revision is the store revision after the removal.
	RemovedIDs []string `json:"removed_ids,omitempty"`
	Revision   int64    `json:"revision,omitempty"`
}

// WhatsAppPairingPayload carries a WhatsApp native/QR linked-device pairing
// update for the SPA (#283). QR is populated only when
// Status == channels.PairingStatusCode.
type WhatsAppPairingPayload struct {
	ChannelID string                 `json:"channel_id"`
	Status    channels.PairingStatus `json:"status"`
	QR        string                 `json:"qr,omitempty"`
	Message   string                 `json:"message,omitempty"`
	// RequestID and SessionID correlate a chat-started pairing with the
	// request and chat that started it (K10, FR-081). Empty for a pairing
	// started elsewhere (e.g. the Channels screen).
	RequestID string `json:"request_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// Generation/Seq are assigned at acceptance under the channel order,
	// never on the wire. Cache and queue effects revalidate this pair and the
	// fixed AttemptID; a delayed emit is not permission to deliver old progress.
	Seq        uint64 `json:"-"`
	Generation uint64 `json:"-"`
	AttemptID  string `json:"-"`
	// RestartInterrupted marks the unowned result a gateway start records
	// for a pairing the restart cut off (never on the wire). The reconnect
	// cache keeps it, because every page reconnects after the restart and
	// must still see it (founder ruling 2026-10-21).
	RestartInterrupted bool `json:"-"`
}

// TaskStatusChangedPayload carries a workflow task status transition for the
// SPA. The WS forwarder turns this into a task_status_changed frame so the SPA
// invalidates its tasks TanStack Query cache. SessionID is the task's session
// (falls back to "task:<id>" when no session has been created yet so the
// contract-required session_id field is always populated).
type TaskStatusChangedPayload struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id,omitempty"`
}

// PlanStatusChangedPayload carries a Plan status/phase/progress transition for
// the SPA (ADR-049 D4/D7, spec Part B R3). The WS forwarder turns this into a
// plan_status frame (generated.PlanStatusFrame, canonical type literal
// "plan_status" per Round-1 Grill Reconciliation R3). Not session-scoped — a
// Plan is a standalone workspace-scoped entity. Emitted via
// AgentLoop.EmitPlanStatusChanged, which pkg/plan's Store.OnChange hook calls
// after every successful Create/Update so both the plan engine's internal
// mutations (dispatch/judge-round/idle-sweep/pause-resume) and the gateway's
// REST-driven mutations (approve/stop/edit) emit through the same path.
type PlanStatusChangedPayload struct {
	PlanID       string  `json:"plan_id"`
	State        string  `json:"state"`
	PlanPhase    string  `json:"plan_phase"`
	Progress     float64 `json:"progress"`
	PausedReason string  `json:"paused_reason,omitempty"`
}

// GoalStatusChangedPayload carries a session's `/goal` loop status for the
// SPA (ADR-049 D6/D7, spec Part B US-8). The WS forwarder turns this into a
// goal_status frame (generated.GoalStatusFrame). Session-scoped — SessionID
// is the transcript session the goal belongs to.
type GoalStatusChangedPayload struct {
	// ChatNotice is internal; viewers receive only the existing generated frame.
	ChatNotice *generated.ReplayMessageFrame `json:"-"`
	SessionID  string                        `json:"session_id"`
	// GoalID is the stable per-generation goal identifier (ADR-053 R§8.11,
	// UAT S3 fix) — see session.SessionMeta.GoalID's doc comment. Empty for a
	// legacy pre-upgrade goal that never had one minted; the WS forwarder
	// (pkg/gateway/websocket.go) omits GoalStatusFrame.GoalId in that case
	// (it is OPTIONAL on the wire).
	GoalID       string `json:"goal_id,omitempty"`
	Condition    string `json:"condition"`
	Round        int    `json:"round"`
	MaxRounds    int    `json:"max_rounds"`
	LatestReason string `json:"latest_reason"`
	ActiveLoops  int    `json:"active_loops"`
	Cap          int    `json:"cap"`
	State        string `json:"state"`
	// Criteria (ADR-074 D5.2 / judgment-first FR-011) is the compiled
	// acceptance-criteria breakdown behind Condition, carried on the
	// `queued` (pending-confirm) emission so the SPA's confirmation card
	// itemizes exactly what will run (commands verbatim). Empty on
	// round/lifecycle pushes. The WS forwarder maps it onto the wire
	// frame's optional `criteria` field.
	Criteria []task.AcceptanceCriterion `json:"criteria,omitempty"`
	// Definition (ADR-080 D-STATEMENT) is the compiled SMART restatement of
	// the goal (mirrors CompiledGoal.Definition / Goal.definition), carried
	// on the `queued` emission alongside Criteria/DoD so the confirm card can
	// render it BEFORE the criteria breakdown. Empty on round/lifecycle
	// pushes. The WS forwarder maps it onto the wire frame's optional
	// `definition` field.
	Definition string `json:"definition,omitempty"`
	// DoD (ADR-080 D-DOD) is the goal's Definition of Done breakdown,
	// DISTINCT from Criteria, carried on the `queued` emission so the
	// confirm card can flag `provenance == inferred` items for approve/drop.
	// Empty on round/lifecycle pushes. The WS forwarder maps it onto the
	// wire frame's optional `dod` field.
	DoD []task.AcceptanceCriterion `json:"dod,omitempty"`
}

// LoopStatusChangedPayload carries a session's `/loop` status for the SPA
// (ADR-049 D6/D7, spec Part B US-9). The WS forwarder turns this into a
// loop_status frame (generated.LoopStatusFrame). Session-scoped.
type LoopStatusChangedPayload struct {
	SessionID string `json:"session_id"`
	Mode      string `json:"mode"`
	Run       int    `json:"run"`
	MaxRuns   int    `json:"max_runs"`
	NextDelay *int   `json:"next_delay,omitempty"`
	State     string `json:"state"`
}

// TaskRunStatusPayload carries a per-execution TaskRun open/close transition
// (ADR-050 §3.8, docs/internal/specs/task-run-history-spec.md §3.8) for the
// SPA. The WS forwarder turns this into a task_run_status frame
// (generated.TaskRunStatusFrame) so the calendar's per-occurrence chip can
// update live without a full occurrences refetch — additive alongside
// TaskStatusChangedPayload, never a replacement for it (RD2: Task.status
// keeps its exact existing behavior and event).
//
// OccurrenceMs mirrors task.TaskRun.OccurrenceMs's own nullability: nil for
// an ad-hoc/once/manual run, non-nil for the RRULE instant a recurring fire
// realizes. Status is one of task.StatusInProgress/StatusDone/StatusFailed/
// task.StatusSkipped (task.IsValidRunStatus) — the narrower 4-state TaskRun
// vocabulary, not the full 7-state Task one. StatusSkipped is emitted by
// TaskTriggerScheduler (task_trigger.go's RunScheduled, via the same
// TaskExecutor.emitRunStatus function OpenRun/CloseRun already use) when the
// overlap guard records a skipped-occurrence run, not just by OpenRun/
// CloseRun's in_progress/done/failed transitions.
type TaskRunStatusPayload struct {
	TaskID       string `json:"task_id"`
	RunID        string `json:"run_id"`
	OccurrenceMs *int64 `json:"occurrence_ms,omitempty"`
	Status       string `json:"status"`
}

// ToolResultProjectionPayload is EventKindToolResultProjection's payload
// (ADR-066 D5 / FR-022). SessionID is the routing id on the wire's
// session_id (u9ToolExecSessionIDs), which is the producing session's own
// transcript identity.
type ToolResultProjectionPayload struct {
	ChatID     string
	SessionID  string
	ToolCallID session.ToolCallID
	// ArchiveLine is the zero-based archive line of the projected result;
	// with ToolCallID it is the projection-state key (FR-019).
	ArchiveLine int
	// ContentState is "emptied" (the only state the pass produces today;
	// the wire enum also admits "capped").
	ContentState string
	// Mark is the recall mark now standing in for the content.
	Mark string
	// AgentID is the agent whose window was emptied.
	AgentID string
}

// GoalOutcomePayload is EventKindGoalOutcome's payload: one goal ENDING, for
// the lasting outcome line in the chat thread (founder decision 2026-09-14;
// contracts/components/schemas/GoalOutcome.yaml). Emitted by
// pkg/agent/goal_outcome.go only after the matching `system_subtype:
// goal_outcome` transcript entry was saved. The WS forwarder turns it into a
// generated.GoalOutcomeFrame.
type GoalOutcomePayload struct {
	// SessionID is the session whose thread shows the line — the goal's
	// active session (a chat session, or a task's run session).
	SessionID string
	// MessageID is the saved transcript entry's own id, stamped verbatim onto
	// the frame so the live push, a replay and a cold load show one line.
	MessageID string
	// Outcome is the structured ending, identical to the persisted entry's.
	Outcome generated.GoalOutcome
}

// JudgeVerdictPayload is EventKindJudgeVerdict's payload: one Judge
// adjudication, for the live judge_verdict WS push. Emitted by
// TaskExecutor.writeJudgeVerdictTranscript (scope=task) and
// AgentLoop.writeGoalVerdictTranscript (scope=goal) only after their matching
// `judge_verdict` transcript entry was saved. The WS forwarder turns it into
// a generated.JudgeVerdictFrame via pkg/gateway/replay.go's
// toJudgeVerdictFrame — the same conversion replay uses.
type JudgeVerdictPayload struct {
	// SessionID is the verdict's owning chat session — the task run session
	// for scope=task, the /goal session for scope=goal. Empty for scope=plan
	// (a plan round has no single owning chat session; plan-scope verdicts
	// do not currently reach this event at all — plan_engine.go writes no
	// judge_verdict transcript entry).
	SessionID string
	// Verdict is the adjudication itself, identical to the persisted entry's.
	Verdict task.JudgeVerdict
}

// SubagentMessagePayload is EventKindSubagentMessage's payload: one
// progress/checkpoint/blocker/question/goal_status report from a steered
// child, for the parent's side-panel status line (ADR-091 D7/I-4). Emitted
// by steer_audience.go's SteerUpwardDeliverer.Deliver only after the
// matching `system_subtype: subagent_message` transcript entry was saved
// into the PARENT's own transcript (this payload's SessionID) — the same
// entry the since-cursor replay returns on reload.
type SubagentMessagePayload struct {
	// SessionID is the PARENT's own session — where this frame is persisted
	// and where the WS forwarder delivers it (never the child's).
	SessionID string
	// MessageID is the saved transcript entry's own id, stamped verbatim
	// onto the frame so a live push, a replay and a cold load agree.
	MessageID string
	// Frame is the wire shape itself, identical to the persisted entry's.
	Frame generated.SubagentMessageFrame
}

// UserMessagePersistedPayload is EventKindUserMessagePersisted's payload
// (#1442): the transcript entry ALREADY persisted for the scheduled prompt.
// The entry is carried verbatim so the gateway frame's id, content, timestamp
// and agent attribution ARE the persisted ones by construction, never
// re-derived.
type UserMessagePersistedPayload struct {
	SessionID string
	Entry     session.TranscriptEntry
}

// ProviderFallbackPayload is EventKindProviderFallback's payload
// (provider-messages spec §7.4): the fallback candidate answered after the
// primary candidate was unavailable. AnsweredModel/UnavailableModel are
// model ids; UnavailableCode is "rate_limited" or "model_retired" (the two
// unavailable-classes the frame's contract allows). SessionID is the
// session the frame and the transcript note are scoped to.
type ProviderFallbackPayload struct {
	SessionID        string
	TurnID           string
	AnsweredModel    string
	UnavailableModel string
	UnavailableCode  string
	// Text is the note sentence, byte-identical to the note saved for the
	// turn (notifications spec §11.4 item 3); the frame's `text`.
	Text string
}

// SubagentStatePayload is EventKindSubagentState's payload: one lifecycle
// transition of a steered child, for the parent's side-panel status
// (ADR-091 D7/I-4). Emitted only after the matching `system_subtype:
// subagent_state` transcript entry was saved into the PARENT's own
// transcript (this payload's SessionID).
type SubagentStatePayload struct {
	// SessionID is the PARENT's own session — see SubagentMessagePayload's
	// doc comment.
	SessionID string
	// MessageID is the saved transcript entry's own id.
	MessageID string
	// Frame is the wire shape itself, identical to the persisted entry's.
	Frame generated.SubagentStateFrame
}
