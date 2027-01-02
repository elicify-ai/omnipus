// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package session provides day-partitioned JSONL session storage per
// Appendix E §E.5 and Wave 1 user story US-5.
package session

import (
	"bytes"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// EntryType classifies a transcript entry.
type EntryType string

const (
	// EntryTypeMessage is the default entry type for a user or assistant chat turn.
	EntryTypeMessage EntryType = "message"
	// EntryTypeCompaction marks a context-compaction summary entry.
	EntryTypeCompaction EntryType = "compaction"
	// EntryTypeSystem marks a system-level event entry.
	EntryTypeSystem EntryType = "system"
	// EntryTypeToolCall marks a tool invocation entry.
	EntryTypeToolCall EntryType = "tool_call"
	// EntryTypeProviderFallback marks the §7.4 fallback-model note entry:
	// the once-per-(session, pair) "Answered by the Fallback model ..." note
	// persisted after the assistant answer (MIN-103), with the pair facts
	// (unavailable/answered models, unavailable_code) the replay carrier
	// (replay_provider_fallback) renders back on session reload.
	EntryTypeProviderFallback EntryType = "provider_fallback"
	// EntryTypeTurnCancelled marks the JSONL entry written when a turn is canceled
	// mid-stream. Written once per fired cancel to transcript.jsonl (FR-15).
	EntryTypeTurnCancelled EntryType = "turn_canceled"
	// EntryTypeJudgeVerdict marks a transcript entry carrying a task.JudgeVerdict
	// (ADR-049, spec Part A §C/FR-025). Written alongside the worker's ADR-043
	// completion marker so the two cannot silently disagree — the Judge System
	// Agent's verdict is never inferred from absence (NFR-2).
	EntryTypeJudgeVerdict EntryType = "judge_verdict"
	// EntryTypeContextWindowNotice carries a classified, Verbose-only context
	// diagnostic, never an ordinary message or model-history entry.
	EntryTypeContextWindowNotice EntryType = "context_window_notice"
)

// ViewMembership values of a TranscriptEntry (session-core FR-004 / contract
// slice C-ARCHIVE): which view(s) of the single append-only archive an entry
// belongs to. See TranscriptEntry.ViewMembership.
const (
	ViewMembershipChat  = "chat"
	ViewMembershipModel = "model"
	ViewMembershipBoth  = "both"
)

// SessionStatus classifies the lifecycle state of a session.
type SessionStatus string

const (
	// StatusActive is a session that is currently in use. Also covers a
	// session that is working, waiting for an answer, or stopped — see
	// lifecycle_state (SessionLifecycleState) for the exact distinction
	// (sub-agent control plane ADR D4/MAJ-009).
	StatusActive SessionStatus = "active"
	// StatusArchived is a session that has been intentionally closed.
	StatusArchived SessionStatus = "archived"
	// StatusFailed mirrors a genuine landed lifecycle `failed` (sub-agent
	// control plane ADR D4/MAJ-009). An explicit RESUME of a done/failed
	// session resets coarse metadata back to StatusActive.
	StatusFailed SessionStatus = "failed"
	// StatusInterrupted is a session whose turn a gateway restart cut off.
	// Founder rule (2026-10-06): a session does not fail because of a
	// restart. pkg/agent/boot_sweep.go::reconcileUnifiedMetaStatus is its only
	// writer (a Stop never writes it); it is part of the Session.yaml::status
	// wire enum. An explicit RESUME resets it back to StatusActive.
	StatusInterrupted SessionStatus = "interrupted"
)

// PartitionStore manages day-partitioned JSONL session transcripts per Appendix E §E.5.
type PartitionStore struct {
	mu      sync.Mutex
	agentID string
	baseDir string // ~/.omnipus/agents/<agentID>/sessions/
}

// NewPartitionStore returns a PartitionStore for the given agent workspace.
func NewPartitionStore(agentWorkspaceDir, agentID string) *PartitionStore {
	return &PartitionStore{
		agentID: agentID,
		baseDir: filepath.Join(agentWorkspaceDir, "sessions"),
	}
}

// AttentionMark is the bounded shared attention state of a main (U11).
//
//   - OutcomeOrder is the saved order of the newest attention outcome (a goal
//     ending met, rounds_exhausted or other; stopped_by_user never raises it):
//     the outcome entry's saved timestamp in Unix MILLISECONDS, made strictly
//     increasing. Milliseconds, not nanoseconds: a nanosecond int64 exceeds
//     JavaScript's exact-integer range, and the SPA echoes this number back.
//   - SeenOrder is the one shared seen mark; it only ever moves up, and never
//     past OutcomeOrder.
type AttentionMark struct {
	OutcomeOrder int64 `json:"outcome_order"`
	SeenOrder    int64 `json:"seen_order"`
}

// ModelPick is what the person picked in the composer for one message. A blank
// field was not picked.
type ModelPick struct {
	Provider        string `json:"provider,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// SessionMeta is the meta.json file per Appendix E §E.5.1.
type SessionMeta struct {
	ID        string        `json:"id"`
	AgentID   string        `json:"agent_id"`
	Title     string        `json:"title,omitempty"`
	Status    SessionStatus `json:"status"` // StatusActive | StatusArchived | StatusInterrupted
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	Model     string        `json:"model,omitempty"`
	Provider  string        `json:"provider,omitempty"`
	// ReasoningEffort is the conversation's own effort override set by the
	// /effort command (effort-levels spec FR-039). "" (absent) = Not set:
	// the agent's setting applies. Never written by a model change.
	ReasoningEffort string       `json:"reasoning_effort,omitempty"`
	Stats           SessionStats `json:"stats"`
	WorkspaceID     string       `json:"workspace_id,omitempty"`
	TaskID          string       `json:"task_id,omitempty"`
	Channel         string       `json:"channel"`
	// InstanceID is the channel INSTANCE this session belongs to — the key in
	// cfg.Channels, e.g. "whatsapp.eu", not the bare type "whatsapp".
	//
	// Channel alone is not an identity. An install can hold many instances of
	// one platform — a hundred WhatsApp numbers, each bound to its own
	// (workspace, agent) pair under ADR-029 — and every one of their sessions
	// records Channel=="whatsapp". Without this field they are
	// indistinguishable, so anything that acts on "the sessions of this
	// channel" acts on all of them: re-binding one number's workspace would
	// relabel the other ninety-nine.
	//
	// Empty on sessions created before this field existed, and on non-channel
	// sessions. Callers that key on it MUST treat empty as "unknown", never as
	// a match.
	InstanceID string `json:"instance_id,omitempty"`
	// PeerID is the channel-native chat/peer identifier (e.g. Telegram user ID "7236886139").
	// Set for non-webchat sessions to allow per-peer session resumption.
	PeerID     string   `json:"peer_id,omitempty"`
	Partitions []string `json:"partitions"`

	LastCompactionSummary string `json:"last_compaction_summary,omitempty"`

	// Owner is the username of the authenticated user who created this session.
	// Empty means unowned/shared (agent-created or legacy sessions). Internal
	// use only — not serialized to any REST response or wire format.
	Owner string `json:"owner,omitempty"`

	// NewChatKey is the browser's new-chat key (contract SendOrigin.new_chat_key)
	// of the "no chat yet" screen this chat was created for (#1428 step 2,
	// spec 4.3.3). Written only in the creation write (NewSessionKeyed) and
	// never changed afterwards; the gateway's send-origin check reads it to
	// accept `origin {kind: new_chat}` follow-ups. Internal use only — never
	// mapped to the generated Session or any other response.
	NewChatKey string `json:"new_chat_key,omitempty"`

	// AutoApproveOff records that the person turned this chat's per-chat
	// Auto-approve switch OFF (#1604 Q2, CA ruling 241). Only OFF is kept, so
	// the chat stays OFF after a restart; a per-chat ON is session-only and
	// clearing or ON removes the key (false is never written). Server-only:
	// never mapped to the generated Session or any other response.
	AutoApproveOff bool `json:"auto_approve_off,omitempty"`

	// ModelPick is the model and effort the person picked on their latest
	// message in this chat (#2162). A turn that continues that message without a
	// new one (a helper finished, a card was answered) runs on it, also after a
	// restart. A message without a pick clears it. It is neither Model/Provider
	// above, which name no pick, nor ReasoningEffort, which /effort sets for the
	// whole conversation. Server-only: never mapped to the generated Session or any
	// other response.
	ModelPick ModelPick `json:"model_pick,omitzero"`

	// v2 multi-agent fields (joined session model)
	AgentIDs            []string          `json:"agent_ids,omitempty"`
	CompactionSummaries map[string]string `json:"compaction_summaries,omitempty"` // per-agent compaction

	// ParentSessionID names the DIRECT parent of a delegated child session
	// (ADR-057 FR-008/W2). Empty for a root (non-delegated) session. This is
	// the write side of the FR-097 in-memory parent index (pkg/session/
	// unified.go's u4IndexAddChild/ChildCount) — every writer that persists
	// this field (currently the identity-group targeted writer,
	// u5WriteIdentityLocked in unified_meta_files.go) MUST also call
	// u4IndexAddChild(ParentSessionID, ID) so the index stays in sync with
	// disk; skipping that call leaves ChildCount permanently 0 for real
	// children, a silent failure of exactly this ADR's governing shape. See
	// FR-091 for the sole reader (GET /api/v1/sessions' roots-only + nested
	// listing) — without a reader this field could ship write-only with
	// every test green (spec note on W2).
	ParentSessionID string `json:"parent_session_id,omitempty"`

	// Attention is a main's bounded attention mark (session-core U11, FR-047,
	// C-ATTENTION): the saved order of its newest attention outcome and the one
	// shared seen mark. Nil on every non-main and on a main that has never had an
	// attention outcome. Lives in meta.json (identity group).
	//
	// A VALUE, not a pointer, and excluded from this struct's own JSON (json:"-"):
	// it is persisted only through meta.json's identity group (u5IdentityFile),
	// and a value keeps UnifiedMeta.Clone a plain copy (no new reference field).
	Attention AttentionMark `json:"-"`

	// ADR-086 GOAL-FR-005 (wave S6, "the deletion half"): the goal loop
	// state that used to live here — GoalID, GoalCondition, GoalRoundsUsed,
	// GoalMaxRounds, GoalLatestReason, GoalStartedAt, GoalLastActivityAt,
	// GoalCriteriaJSON, GoalQuestionRoundsUsed, GoalZeroOutputPushes, and
	// the four GoalRoute* fields — is RETIRED from SessionMeta in full. The
	// goal is now its own stored entity (pkg/goal.Store, ADR-086); it is no
	// longer session-scoped state at all. PendingAskJSON, immediately below,
	// is the one field that historically sat among the Goal* group but was
	// never goal state — it stays.
	//
	// PendingAskJSON is the AskUserQuestion tool's durable pending question
	// set (askuserquestion-tool-spec.md §0.4, M-R2-1): a JSON-encoded
	// askuser.PendingSet, written by pkg/askuser's Registry when a question
	// set parks the owner session's turn, updated on every server-side state
	// change (a default-safe auto-resolution, the answered/cancelled
	// terminal record §0.6), and re-read on boot to re-arm the 30-minute
	// default-safe timers (US-6 S1). Empty means no set was ever asked on
	// this session; a terminal-status record (status answered/cancelled)
	// means "not pending" — the collapsed card record renders from it on
	// history reload. Session-scoped pending interaction state that must not
	// bump the session's composed recency — untouched by ADR-088 D9, which
	// belongs to the tool, not the deleted confirm-gate coupling.
	//
	// ADR-086 GOAL-FR-005 (wave S2): this field's NAME, JSON tag and
	// in-memory semantics on SessionMeta/UnifiedMeta/MetaPatch are
	// UNCHANGED — pkg/askuser and pkg/gateway/replay.go read and write it
	// exactly as before. Its UnifiedStore ON-DISK location moved in wave S2:
	// it used to be persisted inside the goal.json field group; it is now
	// persisted to its own pending_ask.json file (pendingAskTouched /
	// u5WritePendingAskLocked, unified.go; pending_ask.go) — it is
	// session-scoped, not goal-scoped, and it did not disappear when wave
	// S6 deleted goal.json wholesale (the rest of this doc comment block).
	PendingAskJSON string `json:"pending_ask,omitempty"`

	// Loop state (ADR-049 D6/D7, spec Part B US-9, `/loop`). LoopMode == ""
	// means no active loop. LoopMode is "interval" (cron `every` + `continue`)
	// or "self_paced" (agent-chosen one-shot `at` jobs, FR-072).
	LoopMode     string `json:"loop_mode,omitempty"`
	LoopPrompt   string `json:"loop_prompt,omitempty"`
	LoopRunCount int    `json:"loop_run_count,omitempty"`
	LoopMaxRuns  int    `json:"loop_max_runs,omitempty"`
	// LoopIntervalMS is set for interval mode (the fixed cadence); 0 for
	// self_paced mode (which instead carries LoopNextDelayMS per run).
	LoopIntervalMS int64 `json:"loop_interval_ms,omitempty"`
	// LoopNextDelayMS is the self-paced mode's most recently agent-chosen
	// next-run delay (FR-072), surfaced by `/loop status`. 0 until the first
	// self-paced run completes.
	LoopNextDelayMS int64 `json:"loop_next_delay_ms,omitempty"`
	// LoopJobID is the owning cron.CronJob.ID (pkg/agent's dedicated
	// LoopScheduler store) so /loop stop and the run-fired callback can find
	// and remove/reschedule the job.
	LoopJobID string `json:"loop_job_id,omitempty"`
	// LoopStartedAt is an RFC 3339 UTC timestamp, used for `/loop status`'s
	// elapsed wall-clock.
	LoopStartedAt string `json:"loop_started_at,omitempty"`
	// LoopLastActivityAt is the FR-064/D7 idle-expiry calendar-brake clock for
	// `/loop` (review r1): an RFC 3339 UTC timestamp bumped on genuine loop
	// activity (loop set, or a scheduled run that actually fired).
	LoopLastActivityAt string `json:"loop_last_activity_at,omitempty"`
}

// PostLoad backfills the participants list from the single owner field.
// Call after every JSON unmarshal of SessionMeta.
//
// A session's owner is its immutable AgentID. The retired handover owner
// (active_agent_id) no longer exists: a saved file that still carries the key
// has it ignored on read and dropped on the next write (session-core DEL-11).
func (m *SessionMeta) PostLoad() {
	if len(m.AgentIDs) == 0 && m.AgentID != "" {
		m.AgentIDs = []string{m.AgentID}
	}
}

// ModelTokens holds per-model token breakdown for a session.
// All fields are additive across turns that used the same model name.
type ModelTokens struct {
	In         int `json:"in"`
	Out        int `json:"out"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
	Total      int `json:"total"`
	// Pictures counts the pictures made with this model (never per provider).
	Pictures int `json:"pictures,omitempty"`
	// Reasoning is the sum of the reported reasoning-token counts of the
	// entries in this cell (effort-levels spec FR-024/FR-036): a subset of
	// Out, never added to Total; nil when no entry reported a count.
	Reasoning *int `json:"reasoning,omitempty"`
	// CacheHitRatio is cache_read / (in + cache_read + cache_write) when that
	// denominator is greater than zero, and nil when it is zero. Not filled yet.
	CacheHitRatio *float64 `json:"cache_hit_ratio,omitempty"`
}

// SessionStats aggregates usage across all partitions.
type SessionStats struct {
	// TokensIn is the running total of uncached prompt (input) tokens.
	// Two sources feed it (see accumulateEntryStats in entry_stats.go):
	// the provider's PromptTokens split on ASSISTANT entries — this is the
	// live, populated path in production, wired from turn.go's assistant
	// TranscriptEntry construction, which is what closed the RC-7 defect
	// this field used to describe — and entry.Tokens on any NON-assistant
	// (user/system) entry. That second source remains structurally
	// unpopulated: no production caller sets Tokens on a user/system-role
	// entry before appending it, so it never contributes in practice. See
	// TestSessionStatsAggregation and TestAppendMessage_TokensIn_
	// UnpopulatedByRealisticCaller in daypartition_test.go, and
	// TestAppendTranscriptStrict_RecordsInputOutputSplit /
	// TestAppendTranscriptStrict_InOutReconcilesWithTotal in
	// token_split_test.go for the assistant-side coverage.
	TokensIn     int     `json:"tokens_in"`
	TokensOut    int     `json:"tokens_out"`
	TokensTotal  int     `json:"tokens_total"`
	Cost         float64 `json:"cost"`
	ToolCalls    int     `json:"tool_calls"`
	MessageCount int     `json:"message_count"`
	// Cache token breakdown (Wave 1). Omitted from JSON when zero so legacy
	// meta.json files without these fields round-trip cleanly.
	TokensCacheRead  int `json:"tokens_cache_read,omitempty"`
	TokensCacheWrite int `json:"tokens_cache_write,omitempty"`
	// ByModel maps model name → per-model token breakdown.
	// nil on old sessions; the reader must treat nil as empty.
	ByModel map[string]ModelTokens `json:"by_model,omitempty"`
	// ByProvider maps a catalog provider id to the same cell shape as ByModel.
	// Nil until per-call provider ids are summed. The reader must treat nil as empty.
	ByProvider map[string]ModelTokens `json:"by_provider,omitempty"`
	// UnpricedTokens counts only the unpriced portion of calls, not the whole call.
	// A cost of 0 with UnpricedTokens > 0 is unpriced, not free.
	UnpricedTokens int `json:"unpriced_tokens,omitempty"`
	// SubscriptionTokens counts ChatGPT sign-in tokens. Those tokens recorded no
	// dollars and are excluded from Cost.
	SubscriptionTokens int `json:"subscription_tokens,omitempty"`
}

// TranscriptEntry represents one line in a partition JSONL file.
type TranscriptEntry struct {
	ID      string    `json:"id"`
	Type    EntryType `json:"type,omitempty"` // EntryTypeMessage | EntryTypeCompaction | EntryTypeSystem; empty = message
	Role    string    `json:"role,omitempty"` // "user" | "assistant" | "system"
	Content string    `json:"content,omitempty"`
	// ViewMembership classifies which view(s) of the single append-only archive
	// this entry belongs to (session-core FR-004 / contract slice C-ARCHIVE):
	// ViewMembershipChat ("chat" — rendered in the conversation),
	// ViewMembershipModel ("model" — part of the model context window) or
	// ViewMembershipBoth ("both"). Every canonical archive entry the store
	// writes carries exactly one of these; the writer defaults an empty value
	// to ViewMembershipBoth (an ordinary turn lives in both views). Empty is
	// tolerated on read for entries written before this field existed — the
	// reader treats absent as unknown, never re-deriving a view. It is a
	// per-entry classification on the one archive, never a second store.
	ViewMembership string `json:"view_membership,omitempty"`
	// ContextWindowNotice is required when Type is context_window_notice. The
	// generated payload survives REST history without becoming ordinary Content.
	ContextWindowNotice *generated.ContextWindowNotice `json:"context_window_notice,omitempty"`
	Summary             string                         `json:"summary,omitempty"` // for compaction entries
	Timestamp           time.Time                      `json:"timestamp"`
	Tokens              int                            `json:"tokens,omitempty"`
	Cost                float64                        `json:"cost,omitempty"`
	Status              string                         `json:"status,omitempty"` // "ok" | "error" | "interrupted"
	Attachments         []Attachment                   `json:"attachments,omitempty"`
	ToolCalls           []ToolCall                     `json:"tool_calls,omitempty"`
	AgentID             string                         `json:"agent_id"` // which agent produced this entry (FR-002)
	// ReplyToMessageID is set only on a guest reply (session-core FR-027): the
	// id of the admitted request this entry answers. The guest author is
	// AgentID. Projected as reply_to_message_id live and on replay.
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
	// Participant labels who wrote a left-side user-role entry, and
	// ReplyToParticipant who a reply went to (session-core F15). Display only,
	// stamped by the server from authenticated facts or the request capture —
	// never from model or tool input. Projected as participant /
	// reply_to_participant live, on replay and in REST.
	Participant        *generated.ChatParticipant `json:"participant,omitempty"`
	ReplyToParticipant *generated.ChatParticipant `json:"reply_to_participant,omitempty"`
	// RoomRef marks a main-session entry that is group-chat traffic
	// (omnipus-system-agent K33, FR-202, FR-215): the room's request to this
	// agent (role "request") or this agent's answer into the room (role
	// "answer"). Server-stamped display and navigation data only; it grants
	// nothing. Projected as room_ref live, on replay and in REST.
	RoomRef *generated.RoomRef `json:"room_ref,omitempty"`
	// Model records which model produced this assistant message. Populated
	// on every assistant message written via pkg/agent/turn.go (FR-013).
	// Empty for legacy turns written before this field existed; the UI
	// omits the model span entirely for those (FR-014) — there is no
	// "(model not recorded)" placeholder string rendered.
	Model string `json:"model,omitempty"`
	// ModelID is the verbatim model id used for this accounting call.
	ModelID string `json:"model_id,omitempty"`
	// ErrorCode is the translated LLMError.code (per ADR-051 Rev 3).
	// Populated by appendErrorTranscript and consumed by the replay path so
	// the SPA can render the same code/message regardless of the live wire.
	ErrorCode string `json:"error_code,omitempty"`
	// ErrorRetryable is the translated LLMError.retryable flag.
	ErrorRetryable bool `json:"error_retryable,omitempty"`
	// UnavailableModel / UnavailableCode carry the §7.4 fallback-note pair
	// facts on an EntryTypeProviderFallback entry (unavailable_code gates
	// the D12 pick-a-new-model hint; the models name the §6 note's slots).
	// Empty on every other entry type.
	UnavailableModel string `json:"unavailable_model,omitempty"`
	UnavailableCode  string `json:"unavailable_code,omitempty"`
	// ProviderMessage is the provider-messages spec §12/MAJ-104/C-14
	// persisted marker: true when this error entry's content is the §6
	// assembled sentence (a §6 template applied with the failing
	// attempt's identity). Written by the agent's provider stage
	// (pkg/agent/turn_transcript.go::persistErrorTranscript) and
	// round-tripped by the replay path (pkg/gateway/replay.go::
	// buildReplayErrorFrame) so the SPA renders the persisted entry
	// exactly like the live frame.
	ProviderMessage bool `json:"provider_message,omitempty"`
	// ErrorHost is the host name of the failing attempt's endpoint on an
	// error entry (notifications spec §7.4 facts.host, §11.4 item 5): no
	// port, user name or password. Persisted and replayed as facts.host.
	ErrorHost string `json:"error_host,omitempty"`
	// ErrorFailureClass is the error entry's failure class, "network" or
	// "api" (notifications spec §7.4, §11.4 item 5); replayed as
	// failure_class.
	ErrorFailureClass string `json:"error_failure_class,omitempty"`
	// ErrorProviderSays is the provider's own words on an error entry:
	// extracted, masked and capped (notifications spec §13.3), the same
	// bytes the live frame showed; replayed as provider_says. It is for
	// display only: the entry is a chat record and never part of what the
	// model reads. Empty, and absent from older entries, when the provider
	// said nothing.
	ErrorProviderSays string `json:"error_provider_says,omitempty"`
	// CacheReadTokens and CacheWriteTokens carry the provider cache split for
	// this assistant turn. Both are 0 for non-assistant entries and for legacy
	// entries written before Wave 1 token tracking. Used to accumulate
	// SessionStats.TokensCacheRead/Write and ByModel per-model breakdown.
	// PromptTokens and CompletionTokens carry the provider's input/output
	// split for this entry. Tokens (above) is the collapsed total and cannot
	// express the split, which is why SessionStats.TokensIn and the per-model
	// In/Out fields were structurally always 0 before these existed.
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`

	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	// ProviderID is the catalog provider id for this call. Empty on entries
	// written before prompt-caching accounting.
	ProviderID string `json:"provider_id,omitempty"`
	// BillingClass is "priced", "unpriced", or "subscription".
	BillingClass string `json:"billing_class,omitempty"`
	// UnpricedTokens is the unpriced portion of this call, not the whole call.
	// A mixed call stays BillingClass "priced" and still stores that portion.
	UnpricedTokens int `json:"unpriced_tokens,omitempty"`
	// CacheWrite5mTokens and CacheWrite1hTokens are the split write counts when
	// the provider reported them. CacheWriteTokens stays the sum of the two.
	CacheWrite5mTokens int `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens int `json:"cache_write_1h_tokens,omitempty"`

	// ReasoningTokens is this call's reported reasoning-token count
	// (effort-levels spec FR-024): a subset of CompletionTokens, nil when the
	// provider reported none, 0 when it reported zero. Booked per call.
	ReasoningTokens *int `json:"reasoning_tokens,omitempty"`
	// TurnReasoningTokens is the display-only snapshot of the turn's reported
	// reasoning-token sum, stored on the answering entry (FR-024). Never read
	// by any statistic.
	TurnReasoningTokens *int `json:"turn_reasoning_tokens,omitempty"`
	// Effort is the per-turn effort record of the answering call (FR-058).
	// Never carries reasoning text.
	Effort *generated.EffortRecord `json:"effort,omitempty"`

	// For compaction entries.
	MessagesCompacted int `json:"messages_compacted,omitempty"`

	// Truncated is set to true on the last assistant entry when the turn's
	// answer is incomplete — see TruncationReason for why. Only serialized
	// when true (FR-14). Only written to transcript.jsonl; context.jsonl is
	// never mutated (FR-14a).
	Truncated bool `json:"truncated,omitempty"`

	// TruncationReason narrows why Truncated is true: "cancelled" (the user
	// canceled mid-stream) or "max_output_tokens" (the provider's output
	// limit cut the answer off). Absent on a Truncated entry means
	// "cancelled" (legacy — every entry written before this field existed).
	// See ADR-087 D2.
	TruncationReason string `json:"truncation_reason,omitempty"`

	// TurnID preserves the producing turn for cancellations and classified
	// context-window diagnostics.
	TurnID string `json:"turn_id,omitempty"`

	// GoalID is the goal the producing turn was dispatched under (session-core
	// FR-039 / C-GOAL), captured once at turn start from the session's active
	// goal record and stamped onto every entry that turn writes. It is the
	// EXACT key the SPA joins this message to its keyed goal criteria
	// (goalPills[goal_id]) — never the latest-goal scalar. Empty means UNKNOWN
	// association (the turn ran under no proven goal); a later goal's frame must
	// never rebind an earlier entry. Additive/optional: entries written before
	// this field existed carry no value.
	GoalID string `json:"goal_id,omitempty"`

	// Cancel-specific fields — only populated for EntryTypeTurnCancelled entries
	// (FR-15). All are omitempty so they are invisible on other entry types.
	CancelledByUser      string   `json:"canceled_by_user,omitempty"`
	CancelledByChannel   string   `json:"canceled_by_channel,omitempty"`
	CancelMethod         string   `json:"cancel_method,omitempty"` // "graceful" | "hard"
	DescendantsCancelled []string `json:"descendants_canceled,omitempty"`

	// ParentSpawnCallID marks this entry as an assistant-text entry produced
	// by a CHILD delegation sub-turn, not a genuine top-level turn. It equals
	// the spawning "delegate"/"spawn" ToolCall.ID in the PARENT's own turn —
	// the same correlation anchor ToolCall.ParentToolCallID already uses to
	// nest child tool calls under a subagent span (FR-H-001) — mirrored here
	// for assistant TEXT entries, which have no ToolCall wrapper to carry
	// ParentToolCallID.
	//
	// Populated only by pkg/agent/turn.go's appendIntermediateAssistantTranscript
	// / appendAssistantTranscript and pkg/gateway/websocket.go's
	// wsStreamer.Finalize, from turnState.parentSpawnCallID — non-empty only
	// for a child turn correlated to a parent tool call.
	// Empty (and omitted from JSON) for every entry produced by a root
	// (non-delegated) turn, so existing/legacy transcripts round-trip
	// unchanged.
	//
	// [ADR-057 FR-037 doc correction] The paragraph that used to sit here
	// described the PRE-ADR-057 world and is retained below only as history,
	// because two of its load-bearing claims are now FALSE:
	//
	//   (1) "a delegated child sub-turn shares its parent's
	//       transcriptSessionID (spawnSubTurn sets
	//       TranscriptSessionID: parentTS.transcriptSessionID … there is no
	//       separate per-sub-turn transcript file)" — FALSE since FR-007.
	//       spawnSubTurn now sets TranscriptSessionID: childID
	//       (pkg/agent/subturn.go), so a delegated child owns its OWN
	//       store-backed session and its OWN transcript.jsonl. The parent's
	//       transcript is deliberately EMPTY of the child's writes. (What a
	//       child DOES inherit verbatim from its parent is the separate
	//       routingSessionID field — the cancel/interrupt reachability key
	//       (the pre-ADR-091 subturn.go, since deleted) — which is a different concept from this one and
	//       must not be conflated with it.)
	//
	//   (2) "replay.go uses it to withhold the entry from replay entirely" —
	//       FALSE since FR-034/FR-038. That skip is DELETED, not replaced,
	//       at all four former read sites. Because the child's narration no
	//       longer lands in the parent's transcript at all, there is nothing
	//       left for a read boundary to withhold, and FR-038 explicitly
	//       FORBIDS reintroducing a transcript visibility filter at any read
	//       boundary. See pkg/gateway/replay.go's streamReplay contract.
	//
	// THIS FIELD IS NOT DEAD — do not delete it on discovering that replay.go
	// no longer reads it. Post-ADR-057 it is written by three sites
	// (pkg/agent/turn.go's appendIntermediateAssistantTranscript :1328 and
	// appendAssistantTranscript :1394, plus pkg/gateway/websocket.go's
	// wsStreamer.Finalize :4471) and READ by pkg/tools/delegate.go's
	// recentActivityLines (:2173, ADR-057 FR-043), which reads the CHILD's
	// own durable session and filters to ParentSpawnCallID == spawnCallID so
	// a `delegate` status poll reports only THIS delegate call's activity.
	// Its post-057 job is therefore per-spawn-call attribution WITHIN a
	// child's own transcript, not parent/child separation ACROSS one shared
	// transcript. (Distinct from the identically-named ParentSpawnCallID on
	// the ToolExec*/SubTurnSpawn/SubTurnEnd event payloads —
	// pkg/agent/events.go:326/372/479/512, type session.ToolCallID — which
	// drives subagent span framing in websocket.go. Same name, different
	// field; changing one does not change the other.)
	//
	// HISTORICAL root cause (pre-ADR-057, retained because pkg/agent/turn.go
	// :896 and :1325 still cite this comment for it): when the child DID
	// share the parent's transcript, its narration landed in the same
	// transcript.jsonl as the delegator's real top-level messages,
	// indistinguishable by any OTHER field (Role, Content, AgentID, TurnID
	// were all populated normally). Live rendering never showed it as a chat
	// bubble — wsStreamer.Update withheld the live TokenFrame for a child
	// sub-turn's streaming (the "shadow-stream" ownership gate) while still
	// persisting via Finalize — so without this field replay.go had no signal
	// to replicate that suppression on reload: it flattened every entry with
	// non-empty Content into a top-level replay_message frame, doubling the
	// visible bubble count and leaking the delegate's raw internal report
	// text as if each were a separate top-level turn. The own-session split
	// (FR-007) removes that whole failure mode at the source.
	//
	// Backend-only: never serialized onto a wire frame.
	ParentSpawnCallID string `json:"parent_spawn_call_id,omitempty"`

	// ClientMessageID is the id the SENDING CLIENT generated for a USER
	// message, before the server ever assigned this entry's own ID — the
	// #823 catch-up-redesign field (contracts/components/schemas/
	// Message.yaml, AsyncAPI's UserMessageFrame.client_message_id). Only
	// ever populated on Role=="user" entries that arrived carrying one; a
	// legacy entry (written before this field existed) and every non-user
	// entry leave it empty.
	//
	// Persisted so a later snapshot replay's ReplayMessageFrame can carry
	// the SAME client_message_id back to the browser — letting the sending
	// tab reconcile its own optimistic "pending" bubble (tracked locally by
	// this id before the server round-trip) against the persisted entry,
	// instead of rendering a second, duplicate bubble for the message it
	// already sent (design §4.7). Unlike this entry's own ID (which the
	// SAME field carries as the live token/done message_id, see
	// pkg/agent/turn_transcript.go's roundMessageIDOrNew), ClientMessageID
	// is never used as a numbering or correlation key on the server side —
	// it exists purely to round-trip a client-owned value back to its
	// originator.
	//
	// Backend-only in the sense that no OTHER entry type ever carries it;
	// unlike ParentSpawnCallID above, it DOES cross the wire — on
	// ReplayMessageFrame and the REST Message resource — deliberately, by
	// design (contrast with ParentSpawnCallID's "never serialized onto a
	// wire frame").
	ClientMessageID string `json:"client_message_id,omitempty"`

	// InputDisposition is a READ-ONLY PROJECTION (session-core FR-024): set
	// only by ReadTranscriptWithDispositions for a user input Stop discarded
	// before delivery. It is never written to the archive.
	InputDisposition *InputDisposition `json:"input_disposition,omitempty"`

	// SystemSubtype discriminates an EntryTypeSystem entry by what kind of
	// system event it records (ADR-085 BROWSER-FR-043a, folded into this
	// wave per delivery-plan R-23 — a persisted-field dependency of wave
	// B123, not goal work; declared here so B123 only has to write and read
	// it, never define it). The single legal value today is
	// "browser_handover_notice": an operator taking the browser control
	// wheel from a running agent. Deliberately a dedicated typed field
	// rather than a prefix match on Content — FR-043a forbids
	// prefix-matching prose to classify a system entry. The deterministic
	// notice id for a handover notice rides the existing TranscriptEntry.ID
	// field, not a new one. Empty (and omitted from JSON) for every
	// non-system entry and for every system entry that predates this field.
	//
	// A second legal value, SystemSubtypeGoalOutcome ("goal_outcome"), marks
	// the one lasting line a goal's ending leaves in the thread; its
	// structured payload rides GoalOutcome below.
	SystemSubtype string `json:"system_subtype,omitempty"`

	// GoalOutcome is the structured goal ending carried by a
	// `type: system, system_subtype: goal_outcome` entry
	// (contracts/components/schemas/GoalOutcome.yaml, Message.goal_outcome):
	// written exactly once per goal ending by pkg/agent/goal_outcome.go, and
	// re-sent on replay as the goal_outcome WS frame with this entry's ID as
	// its message id. nil, and omitted from JSON, on every other entry.
	GoalOutcome *generated.GoalOutcome `json:"goal_outcome,omitempty"`
	// SystemLine is the line of a SystemSubtype "system_line" entry
	// (notifications spec §7.5): the five fields the live frame carried.
	SystemLine *generated.SystemLine `json:"system_line,omitempty"`
	// HelperEvent is an immutable event row, not a goal ending or model input.
	HelperEvent *generated.HelperEvent `json:"helper_event,omitempty"`

	// TerminalOutcome marks an assistant entry that is a turn's distinct
	// terminal outcome sentence — the text written AFTER the turn's earlier
	// narration was already persisted (the iteration-cap notice is the
	// canonical case). Live, the gateway closes the narration bubble with
	// done(<narration id>) before this entry arrives, so the SPA shows two
	// messages; replay carries no such boundary, so this flag is what lets a
	// reload keep them apart. Set only by wsStreamer.Finalize's
	// distinct-terminal-notice write; false (and omitted from JSON) on every
	// other entry, including every entry written before this field existed.
	TerminalOutcome bool `json:"terminal_outcome,omitempty"`

	// SubagentStart/SubagentState/SubagentMessage/SubagentEnd carry the four
	// ADR-091 D7/I-4 sub-agent lifecycle frames, persisted as events in the
	// PARENT's own transcript at the moment they happen — "no new store":
	// this file's existing SystemSubtype+dedicated-typed-field convention
	// (see GoalOutcome above), applied to the ADR-053 frame shapes
	// (contracts/asyncapi.yaml) generates. Keyed by
	// steer.Origin.CallID (the originating delegate/create_task tool-call
	// id — the span key), via each frame's own ParentCallId/SpanId field —
	// not a new TranscriptEntry field, so the existing since-cursor replay
	// (pkg/gateway/websocket_replay.go::loadReplay reads the transcript and
	// nothing else) returns them with no schema change beyond these four.
	// Exactly one of the four is non-nil per entry, discriminated by
	// SystemSubtype (SystemSubtypeSubagentStart etc.) — never Content.
	SubagentStart   *generated.SubagentStartFrame   `json:"subagent_start,omitempty"`
	SubagentState   *generated.SubagentStateFrame   `json:"subagent_state,omitempty"`
	SubagentMessage *generated.SubagentMessageFrame `json:"subagent_message,omitempty"`
	SubagentEnd     *generated.SubagentEndFrame     `json:"subagent_end,omitempty"`

	// displayContentOriginalSize is set only on a bounded history-page copy
	// whose ordinary message Content was shortened for display (chat-history
	// paging spec, Amendment 2026-10-27 D2, A2.1). Never persisted, never set
	// on a canonical, model or full-content read.
	displayContentOriginalSize int
	// displayUnavailable marks a bounded history-page stand-in for a record
	// the streamed display read could not read (A2.8): only ID and Role are
	// set and the projector shows the D4 per-item placeholder. Never
	// persisted, never set on a canonical, model or full-content read.
	displayUnavailable bool
}

// SystemSubtypeGoalOutcome is the TranscriptEntry.SystemSubtype value of a goal
// outcome entry — the discriminator replay reads, never Content.
const SystemSubtypeGoalOutcome = "goal_outcome"

// SystemSubtypeExpiryNotice is the SystemSubtype of the FR-007 agent expiry
// notice a retention sweep writes when it moves a session's window past expired
// content.
const SystemSubtypeExpiryNotice = "expiry_notice"

// ADR-091 D7/I-4 SystemSubtype values for the four persisted sub-agent
// lifecycle frames — see SubagentStart's own doc comment above.
const (
	SystemSubtypeSubagentStart   = "subagent_start"
	SystemSubtypeSubagentState   = "subagent_state"
	SystemSubtypeSubagentMessage = "subagent_message"
	SystemSubtypeSubagentEnd     = "subagent_end"
)

// Attachment represents a file attached to a message.
type Attachment struct {
	Type     string `json:"type"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	MIMEType string `json:"mime_type"`
}

// ToolCallID is the opaque identifier for a single tool invocation.
// Using a named type prevents accidental mixing with other string IDs
// (e.g., span IDs, session IDs) at Go call sites.
// JSON marshaling is identical to a plain string — the wire format is unchanged.
type ToolCallID string

// ToolCall represents one tool invocation within a message.
type ToolCall struct {
	ID         ToolCallID     `json:"id"`
	Tool       string         `json:"tool"`
	Status     string         `json:"status"` // "success" | "error" | "pending" | "denied"
	DurationMS int64          `json:"duration_ms,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
	Result     map[string]any `json:"result,omitempty"`
	// DurationMeasured records an explicit elapsed measurement, including zero.
	// A legacy nonzero DurationMS does not imply a measurement.
	DurationMeasured bool `json:"duration_measured,omitempty"`
	// StartedAt is the admitted execution start, not the transcript write time.
	// It is absent when the execution start is unknown or the call did not start.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// ActivityDescription is sanitized display metadata, separate from parameters.
	ActivityDescription string `json:"activity_description,omitempty"`
	// ParentToolCallID is set on tool calls that execute inside a sub-turn.
	// It equals the parent spawn tool call's ID, which is the correlation anchor
	// for the subagent span (FR-H-001). Empty for top-level tool calls.
	// The span id is agent.SubagentSpanID(ParentToolCallID, generation), not
	// "span_" + ParentToolCallID alone. Generation N >= 2 appends "_g<N>".
	// The generation is not stored on this call; it lives on the lifecycle
	// record and, for a persisted bracket, in the transcript entry id.
	ParentToolCallID ToolCallID `json:"parent_tool_call_id,omitempty"`
	// Error is a human-readable failure reason, set when Status is "error" and
	// no richer Result was already attached (media descriptors or a sync
	// delegate result — both already carry their own explanatory text).
	// Mirrors contracts/components/schemas/ToolCall.yaml's `error` property
	// and generated.ToolCall.Error (pkg/api/generated/openapi_types.gen.go).
	//
	// RC-5 (ADR-057 UAT root-cause fix): before this field existed, a failed
	// tool call persisted only {tool, status, duration_ms, parameters} with a
	// nil Result — the failure reason existed solely in the gateway's ERROR
	// log (ephemeral on some deployments) and in the live WS
	// ToolCallResultFrame, never in the durable transcript. The orchestrating
	// agent had no way to learn WHY a call failed and retried blindly. See
	// pkg/agent/loop.go's tcRecord construction (runTurn) for the writer and
	// pkg/gateway/replay.go's buildResult for the reader that restores
	// live/reload parity (RC-5c).
	Error string `json:"error,omitempty"`
	// ContentState is the ADR-066 D4/D5 projection state of this call's
	// result in the model's window — "capped" | "emptied"; empty means full
	// (the contract's default). Written by pkg/agent's choke point
	// (tool_result_admit.go) when it cuts a result at the door and by the
	// D5 emptying pass; mirrors ToolCall.yaml's `content_state`. Result then
	// holds the PROJECTED text the model saw; the full content stays on the
	// window archive line and in the gateway tool_results/ store.
	ContentState string `json:"content_state,omitempty"`

	// historyPreview is set only on a bounded history-page copy whose Result
	// was replaced by a display preview (A2.1); Result is then nil. Never
	// persisted, never set on a canonical, model or full-content read.
	historyPreview *HistoryResultDisplay
}

// NewSessionID generates a ULID-based session ID prefixed with "session_".
// Returns an error instead of panicking if ULID generation fails.
func NewSessionID() (string, error) {
	id, err := ulid.New(ulid.Timestamp(time.Now()), crand.Reader)
	if err != nil {
		return "", fmt.Errorf("session: generate ULID: %w", err)
	}
	return "session_" + id.String(), nil
}

// NewSession creates a new session directory, writes meta.json, and returns the metadata.
// Implements US-5 AC1.
func (ps *PartitionStore) NewSession(channel, model, provider string) (*SessionMeta, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	now := time.Now().UTC()
	sessionID, err := NewSessionID()
	if err != nil {
		return nil, err
	}
	meta := &SessionMeta{
		ID:        sessionID,
		AgentID:   ps.agentID,
		Status:    StatusActive,
		CreatedAt: now,
		UpdatedAt: now,
		Model:     model,
		Provider:  provider,
		Channel:   channel,
	}

	sessionDir := filepath.Join(ps.baseDir, meta.ID)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		return nil, fmt.Errorf("session: create dir %q: %w", sessionDir, err)
	}

	if err := writeMeta(sessionDir, meta); err != nil {
		return nil, err
	}

	slog.Debug("session: created", "id", meta.ID, "agent", ps.agentID, "channel", channel)
	return meta, nil
}

// AppendMessage appends a transcript entry to the correct day partition and
// updates meta.json stats. Creates a new partition file when the date changes.
// Implements US-5 AC2, AC3, AC4.
func (ps *PartitionStore) AppendMessage(sessionID string, entry TranscriptEntry) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return err
	}

	// Determine partition file for entry's timestamp (UTC day boundary).
	ts := entry.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
		entry.Timestamp = ts
	}
	partitionName := ts.UTC().Format("2006-01-02") + ".jsonl"
	partitionPath := filepath.Join(sessionDir, partitionName)

	// Register partition in meta if new.
	if !slices.Contains(meta.Partitions, partitionName) {
		meta.Partitions = append(meta.Partitions, partitionName)
	}

	// Append entry to JSONL partition (O_APPEND, atomic per POSIX).
	if err := fileutil.AppendJSONL(partitionPath, entry); err != nil {
		return fmt.Errorf("session: append to partition %q: %w", partitionPath, err)
	}

	// Update aggregated stats. See accumulateEntryStats (entry_stats.go) for
	// the full token-accounting convention this shares with UnifiedStore.
	// AppendTranscript and UnifiedStore.AppendTranscriptStrict.
	//
	// TokensIn is fed from two sources: the provider's uncached-prompt count
	// on ASSISTANT entries carrying the input/output split (turn.go
	// populates TranscriptEntry.PromptTokens/CompletionTokens from the
	// provider's usage response — this is the wiring that landed and is
	// what this whole fix is about), and entry.Tokens on any NON-assistant
	// entry (user/system) that happens to carry a Tokens value. That second
	// source remains structurally unpopulated in production — no caller
	// sets Tokens on a user/system-role entry before appending it, so a
	// session's TokensIn is entirely attributable to the assistant-side
	// split, never to a user/system entry. See
	// TestAppendMessage_TokensIn_UnpopulatedByRealisticCaller in
	// daypartition_test.go, which still pins that narrower gap.
	accumulateEntryStats(&meta.Stats, entry)
	meta.UpdatedAt = ts

	return writeMeta(sessionDir, meta)
}

// UpdateStats atomically updates the session stats (e.g., after a streaming
// response completes with final token counts).
func (ps *PartitionStore) UpdateStats(sessionID string, delta SessionStats) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return err
	}

	meta.Stats.TokensIn += delta.TokensIn
	meta.Stats.TokensOut += delta.TokensOut
	meta.Stats.TokensTotal += delta.TokensIn + delta.TokensOut
	meta.Stats.Cost += delta.Cost
	meta.Stats.ToolCalls += delta.ToolCalls
	meta.Stats.MessageCount += delta.MessageCount
	meta.Stats.TokensCacheRead += delta.TokensCacheRead
	meta.Stats.TokensCacheWrite += delta.TokensCacheWrite
	if delta.ByModel != nil {
		if meta.Stats.ByModel == nil {
			meta.Stats.ByModel = make(map[string]ModelTokens)
		}
		for model, d := range delta.ByModel {
			mt := meta.Stats.ByModel[model]
			mt.In += d.In
			mt.Out += d.Out
			mt.CacheRead += d.CacheRead
			mt.CacheWrite += d.CacheWrite
			mt.Total += d.Total
			mt.Pictures += d.Pictures
			meta.Stats.ByModel[model] = mt
		}
	}
	meta.UpdatedAt = time.Now().UTC()

	return writeMeta(sessionDir, meta)
}

// SetStatus updates the session status.
func (ps *PartitionStore) SetStatus(sessionID string, status SessionStatus) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return err
	}
	meta.Status = status
	meta.UpdatedAt = time.Now().UTC()
	return writeMeta(sessionDir, meta)
}

// SetTitle updates the title of an existing session.
func (ps *PartitionStore) SetTitle(sessionID string, title string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return err
	}
	meta.Title = title
	meta.UpdatedAt = time.Now().UTC()
	return writeMeta(sessionDir, meta)
}

// SetAgentID updates the agent_id on an existing session.
func (ps *PartitionStore) SetAgentID(sessionID string, agentID string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return err
	}
	meta.AgentID = agentID
	meta.UpdatedAt = time.Now().UTC()
	return writeMeta(sessionDir, meta)
}

// GetMeta returns the metadata for sessionID.
func (ps *PartitionStore) GetMeta(sessionID string) (*SessionMeta, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return readMeta(filepath.Join(ps.baseDir, sessionID))
}

// readMeta reads meta.json from sessionDir.
func readMeta(sessionDir string) (*SessionMeta, error) {
	data, err := os.ReadFile(filepath.Join(sessionDir, "meta.json"))
	if err != nil {
		return nil, fmt.Errorf("session: read meta.json in %q: %w", sessionDir, err)
	}
	var meta SessionMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("session: parse meta.json in %q: %w", sessionDir, err)
	}
	meta.PostLoad()
	return &meta, nil
}

// writeMeta writes meta atomically to sessionDir/meta.json.
func writeMeta(sessionDir string, meta *SessionMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("session: marshal meta: %w", err)
	}
	path := filepath.Join(sessionDir, "meta.json")
	if err := fileutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("session: write meta.json: %w", err)
	}
	return nil
}

// ListSessions returns all session metas in this store, sorted by UpdatedAt descending.
// Missing or unreadable meta files are skipped with a warning.
func (ps *PartitionStore) ListSessions() ([]*SessionMeta, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	entries, err := os.ReadDir(ps.baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("session: list sessions: %w", err)
	}

	var metas []*SessionMeta
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		meta, err := readMeta(filepath.Join(ps.baseDir, entry.Name()))
		if err != nil {
			slog.Warn("session: skipping unreadable session", "dir", entry.Name(), "error", err)
			continue
		}
		metas = append(metas, meta)
	}

	slices.SortFunc(metas, func(a, b *SessionMeta) int {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})

	return metas, nil
}

// ClearAll removes every session directory from the store.
// Returns the number of sessions removed.
func (ps *PartitionStore) ClearAll() (int, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	entries, err := os.ReadDir(ps.baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("session: clear all: read dir: %w", err)
	}

	removed := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(ps.baseDir, entry.Name())
		if err := os.RemoveAll(dir); err != nil {
			slog.Warn("session: clear all: remove session dir", "dir", dir, "error", err)
			continue
		}
		removed++
	}
	return removed, nil
}

// ReadMessages returns all transcript entries for sessionID, merged across all
// day partitions in chronological order. Missing partitions are skipped with a warning.
func (ps *PartitionStore) ReadMessages(sessionID string) ([]TranscriptEntry, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	sessionDir := filepath.Join(ps.baseDir, sessionID)
	meta, err := readMeta(sessionDir)
	if err != nil {
		return nil, err
	}

	var all []TranscriptEntry
	for _, partition := range meta.Partitions {
		entries, err := readPartition(filepath.Join(sessionDir, partition))
		if err != nil {
			slog.Warn(
				"session: skipping unreadable partition",
				"session_id",
				sessionID,
				"partition",
				partition,
				"error",
				err,
			)
			continue
		}
		all = append(all, entries...)
	}

	return all, nil
}

// readPartition reads all TranscriptEntry values from a JSONL file.
// Blank lines and malformed lines are silently skipped.
func readPartition(path string) ([]TranscriptEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("session: read partition %q: %w", path, err)
	}

	var entries []TranscriptEntry
	skipped := 0
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var entry TranscriptEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			slog.Warn("session: skipping malformed partition line", "path", path, "error", err)
			skipped++
			continue
		}
		entries = append(entries, entry)
	}
	if skipped > 0 {
		slog.Warn("session: partition had skipped malformed lines", "path", path, "skipped", skipped)
	}

	return entries, nil
}
