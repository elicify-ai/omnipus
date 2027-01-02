// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// processOptions is the per-turn option carrier for runAgentLoop.
// Split verbatim out of loop.go (2026-09-27, message_parent
// delegate-session-id wiring): loop.go is pinned at its exact line count
// in scripts/budgets/files.txt (shrink-only), so new fields are added here
// rather than grown into the pinned file — "do not add to one, extract
// first" (founder size-budget ruling).

package agent

import (
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// processOptions configures how a message is processed
type processOptions struct {
	SessionKey        string // Session identifier for history/context
	Channel           string // Target channel for tool execution
	ChatID            string // Target chat ID for tool execution
	SenderID          string // Current sender ID for dynamic context
	SenderDisplayName string // Current sender display name for dynamic context
	// InputOrigin is who the turn's triggering input came from (§6.18):
	// a channel person on a connection, or another agent's request.
	InputOrigin inputOrigin
	// ConsumedInputOrigins are the origins of queued inputs a continuation
	// turn was started to consume after the previous turn retired (the
	// post-turn drain). They are recorded like InputOrigin, so consuming a
	// channel person's queued message makes the new turn channel-triggered.
	ConsumedInputOrigins []inputOrigin
	// UserID is the authenticated gateway principal that initiated this turn,
	// threaded from the WS connection (websocket.go wc.userID) via the dedicated
	// bus.InboundMessage.GatewayUserID carrier (FR-017). It is stamped onto
	// turn-scoped audit.Entry.User so CLI runs (principal "cli") and admin browser
	// sessions are attributable. Empty for channel-originated turns (the platform
	// sender in Sender.Username is not a gateway principal and is never read here)
	// and unauthenticated env-token / dev-bypass paths — never guessed.
	UserID      string // Authenticated gateway principal (FR-017)
	UserMessage string // User message content (may include prefix)
	// InputAlreadyArchived marks UserMessage as an instruction re-read from this
	// session's archive by reconstructSteeredTurn (a launch or revive
	// instruction). When it is also the newest line of the model window, the turn
	// keeps using the text (routing, goal claim, external CLI) but neither adds it
	// to the window a second time nor archives it again (turnState.userInputInWindow).
	InputAlreadyArchived    bool
	ForcedSkills            []string            // Skills explicitly requested for this message
	Media                   []string            // media:// refs from inbound message
	InitialSteeringMessages []providers.Message // Steering messages from refactor/agent
	// InitialSteeringCorrelationIDs (issue #870) is the parallel correlation-id
	// slice for InitialSteeringMessages — index i's id belongs to message i,
	// "" where none. Carried separately rather than folded into
	// providers.Message: that struct is the literal LLM provider request
	// wire shape, never a receipt-bookkeeping carrier.
	InitialSteeringCorrelationIDs []string
	DefaultResponse               string // Response when LLM returns empty
	SendResponse                  bool   // Whether to send response via bus
	SuppressToolFeedback          bool   // Whether to suppress inline tool call and result feedback
	NoHistory                     bool   // If true, don't load session history (for heartbeat)
	SkipInitialSteeringPoll       bool   // If true, skip the steering poll at loop start (used by Continue)
	// ExternalCLIResume marks a turn that must deliver its steering instruction
	// to an EXISTING native CLI conversation by resume rather than starting a
	// fresh external-CLI run (FR-043). Set ONLY by the post-turn steering drain
	// (steer_turn_drain.go::continueSteeredTurn), i.e. exactly when a queued
	// follow-up instruction is delivered to a session whose external-CLI turn
	// already ran; every other turn leaves it false (a first dispatch, a task
	// run, a wake), so an ordinary external-CLI run is unchanged.
	ExternalCLIResume   bool
	TranscriptSessionID string                // Session ID for transcript tool call recording (empty = disabled)
	TranscriptStore     *session.UnifiedStore // Store for transcript tool call recording (nil = disabled)
	// OriginKind identifies the durable execution origin when this turn does
	// not have a lifecycle record to supply it. The zero value is an ordinary
	// interactive turn. Publication policy resolves the record first.
	OriginKind session.OriginKind

	// WorkspaceID is the Spec-1 Workspace identifier for this turn.
	// When set, the memory store uses the shared workspace room
	// ($OMNIPUS_HOME/workspaces/<id>/.omnipus/) for memories scoped to "shared".
	// Empty means no workspace is associated (private room only).
	WorkspaceID string

	// AutoDenyAsk, when true, makes every `ask`-policy tool call auto-DENIED
	// without ever requesting human approval (issue #264, FR-009): heartbeats,
	// /loop, schedules made through the API, the Judge, turns that wake a
	// plan's owner, finished runs the system wakes. The run of a task leaves
	// it false, its approvals wait for a person. applyTurnAttendance has the
	// last word.
	AutoDenyAsk bool

	// ScheduledRun says that nobody is there in this turn: no question, no
	// secure card and no handover reaches a person now. It is set wherever
	// AutoDenyAsk is, and also in the run of a task that no person started.
	// applyTurnAttendance works it out from who started the root.
	ScheduledRun bool

	// WebchatLiveStream marks a turn whose live view is the webchat session
	// hub even though no channel owns the turn (#1442): ProcessScheduled sets
	// it for scheduled/heartbeat runs, whose sessions render in the web UI
	// like any chat. Read ONLY through turnState.streamerChannel (the turn's
	// streamer lookups), so the answer's token/done frames and the
	// final-answer/notice streamers reach the session's viewers. It
	// deliberately does NOT change Channel: goal routing, connector
	// intake/egress, tool-media delivery and response sends keep treating
	// the run as channel-less, exactly as before #1442.
	WebchatLiveStream bool

	// askRefusalReason is the denial reason an unattended turn refuses an
	// unsettled Ask-policy call with (#1263 R4). Set only by
	// applyTurnAttendance when the turn is built; empty means the headless
	// scheduled reason.
	askRefusalReason string
	// askRefusalCause explains an unresolved ancestry walk behind the refusal
	// (gate round 1, SF-05); carried into the refusal's audit context.
	askRefusalCause string
	// systemWake marks a turn started by a system message (processSystemMessage):
	// a background result, notifier or goal follow-up — never a person's
	// input. #2181 B4 (CA U3 13:58Z): such a re-entry into a FINISHED task or
	// plan root has no person driving it and is refused, case (c).
	systemWake bool
	// rootFinishedRefusal is set by applyTurnAttendance when it refused this
	// turn under the systemWake rule above (a finished task or plan root that
	// a person was there for).
	rootFinishedRefusal bool

	// approvalOrigin is the server-derived origin every approval this turn
	// raises carries (spec §6.18, K7 origin_label / room_ref): "while
	// answering <person> on <connection>" for a channel message, "asked by
	// <Agent>" for a peer agent's request, "for group <name>" plus the room
	// reference for a group-chat room request. Zero for a plain web turn.
	approvalOrigin approvalOrigin

	// Metadata carries the inbound message metadata (bus.InboundMessage.Metadata)
	// through to the turn flow. The agent loop reads Metadata["model_name"] to
	// detect a per-thread model switch (FR-011) and apply switch-time
	// compress before the next LLM call.
	Metadata map[string]string

	// continuesChat marks a turn that carries on the person's latest message in
	// this chat without a new one (bus.InboundMessage.ContinuesChat, a system
	// message, input left over after a turn). It runs on the model the person
	// picked on that message (loadContinuedModelPick). False means the model
	// Metadata names, else the agent's configured model.
	continuesChat bool
	// modelPickErr is why the pick of the message that starts this turn could
	// not be saved. The turn reports it and ends before any model call: later
	// turns of the chat would run on the wrong model.
	modelPickErr error

	// InitialDelegationDepth seeds the root turnState depth for a task run. A
	// task created from within another task run carries a non-zero generation
	// (task.Task.DelegationDepth); processTaskDirect seeds it here so the
	// per-workspace delegation-graph edge's depth gate (currentDelegationDepth)
	// trips on onward await/background delegation even though a task run
	// otherwise starts a fresh turn at depth 0. Interactive/chat turns leave
	// this 0.
	InitialDelegationDepth int

	// IsTaskRun marks a turn as a native task-dispatch run (set by
	// processTaskDirect's runAgentLoop call; false for interactive chat,
	// heartbeat, and the external-CLI task path, which never reaches
	// assembleMessages at all). assembleMessages reads it to decide whether to
	// append a terse TASK_STATUS/TASK_SUMMARY marker reminder to the
	// breadcrumb block (review B3): a task's marker instruction lives only in
	// its first user turn (buildPrompt, task_executor.go), and windowTrim
	// (ADR-028) can evict that turn on a long, tool-heavy task run — this flag
	// is what lets the reminder re-surface exactly when (and only when) that
	// eviction has actually happened, piggybacking on the breadcrumb's own
	// eviction-survives-everything delivery mechanism rather than adding a
	// second, parallel injection path.
	IsTaskRun bool

	// RunningTaskID names the unified task this turn is executing (founder
	// decision 2026-09-14: last-activity on task cards). processTaskDirect
	// sets it from the tools.WithRunningTaskID context the task executor
	// already stamps on the run; AgentLoop.TaskLiveLastActivity matches on
	// it to expose the turn's live progress stamp for exactly this task.
	// Empty for every non-task turn.
	RunningTaskID string

	// UserInitiated threads bus.InboundMessage.UserInitiated into the turn
	// (ADR-049 Gap #8/r2, spec Part B FR-075/SD-B6/R6) — see that field's doc
	// comment for the fail-closed origin contract. handleCommand reads this
	// (never msg.UserInitiated directly, for the same "read the dedicated
	// processOptions carrier, not the raw inbound field" discipline
	// UserID/gatewayPrincipal already establishes) to decide whether /goal
	// and /loop action or pass through inert as ordinary text. Every
	// processOptions literal NOT built from userInitiated(msg) — ProcessScheduled,
	// processTaskDirect, processTaskDirectExternalCLI, processSystemMessage —
	// leaves this at its zero value (false), which is the correct fail-closed
	// answer for every one of those non-user origins. Pre-ADR-091, the
	// deleted spawnSubTurn did too, for a delegated child. ADR-091 fix lane
	// RX-SUBTURN finding (comment-only; code unchanged): today's replacement
	// entry point, steer_reconstruct.go::reconstructSteeredTurn, instead sets
	// `UserInitiated: wake == nil` — TRUE for a steered session's first turn
	// (delegate child, task child, etc.), by its own doc comment's
	// deliberate design ("mark it as user-originated for the session-owned
	// goal loop"). Whether that is an intentional broadening of this field's
	// fail-closed contract for a launched child, or an unreviewed departure
	// from the invariant this comment states, needs a team check — flagged,
	// not resolved here.
	UserInitiated bool

	// SteeredSessionID is the session's own LifecycleRecord.SessionID when
	// this turn belongs to a steered/delegated session, "" otherwise — the
	// delegate-session-id context carrier's source (registerTurnContext
	// stamps it via tools.WithDelegateSessionID). Set only by
	// steer_reconstruct.go::reconstructSteeredTurn, gated on rec.SteeredBy
	// != nil (ADR-093 D3's standing-root test); every other turn — root
	// chat, heartbeat, scheduled, task — leaves it "" and stays unstamped.
	SteeredSessionID string

	// executionDisposition carries canonical admission ownership separately
	// from routing, transcript containment and delegate tool authority.
	executionDisposition *executionDisposition
	// The exact saved input of an ordinary browser message, and the already
	// classified audience of its own chat. Neither travels on the wire.
	ordinarySavedInputID string
	ordinaryChatAudience bool
	// goalWake is an ordinary system input's expected pre-admission identity.
	goalWake *ordinaryGoalWake
	// goalReminderGoalID identifies only keeper reminders, not claim steers.
	goalReminderGoalID string
	// goalReminderFrame is the durable chat row carried by this turn's start.
	goalReminderFrame *generated.ReplayMessageFrame

	// roomCost owns handed-over room inputs before execution, independently
	// of later pricing polls. Ordinary, system-wake and continuation turns all
	// collect inputs/cost and settle their owned requests on exit (§6.14).
	roomCost *roomCostMeter
}
