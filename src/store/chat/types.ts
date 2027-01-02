// types.ts: Chat, attachment, subagent-span, rate-limit, and per-session state contracts

import type { Message, ToolCall } from '@/lib/api'
import type { StoreApi } from 'zustand'
import type { DraftState } from './draft-state'
import type { ModelChoice, Submission } from '@/lib/bound-send'
import type { SessionHistoryQuery, SessionHistoryMetadata, SessionHistoryEntry, HistoryPosition } from '@/lib/api/history-types'
import type { WsConnection } from '@/lib/ws'
import type {
  GoalStatusFrame,
  LoopStatusFrame,
  AskUserQuestionCard,
  AskUserAnswerFrame,
  SubagentStateFrame,
  SubagentEndFrame,
  MessageFrame,
  CancelFrame,
  ServerFrame,
  LLMError as GeneratedLLMError,
  LibraryRef,
  WorkflowStart,
  MediaFrame,
  MediaPreview,
  ProviderStatusFrame,
} from '@/lib/api/generated/asyncapi-types'
import { type LLMErrorCode } from '@/lib/llm-error'
import type { UserDeliveryState } from '@/lib/userDeliveryState'
import type { SessionModelChoice } from './model-choice'

/**
 * #823 catch-up redesign (BE-DESIGN.md §6.1) — the SPA's per-session
 * position in the gateway's per-session event log (the "hub", Lane A's
 * `pkg/gateway/ws_session_hub.go`). Paired boot id + sequence number, sent
 * back as `attach_session{since_seq, boot_id}` on reconnect instead of a
 * full-bucket wipe. See `cursor.ts::gateFrameBySeq` for the apply rule this
 * type feeds.
 */
export interface SessionCursor {
  bootId: string
  seq: number
}

export interface MediaAttachment {
  type: 'image' | 'audio' | 'video' | 'file'
  url: string
  filename: string
  contentType: string
  caption?: string
  /**
   * Office-preview spec §5.2: the tool call whose result produced this media
   * (MediaFrame.tool_call_id). Absent for screenshots and uploads. Together
   * with `presentation: 'page_thumbnails'` it is the group key: one thumbnail
   * group per (message, tool call); the reducer dedupes on (toolCallId, url).
   */
  toolCallId?: string
  /** MediaFrame.presentation; absent means `inline` (screenshots, uploads). */
  presentation?: NonNullable<MediaFrame['presentation']>
  /** MediaPart.page_number — 1-based page of the source document. */
  pageNumber?: number
  /** MediaFrame.preview as delivered with the frame that carried this item. */
  preview?: MediaPreview
  /**
   * Set only on a group's state marker: a `page_thumbnails` frame whose
   * outcome is `unavailable` carries no parts, so the reducer stores one
   * marker entry (no image, `url` empty) that the chat renders as the
   * persistent "Page previews unavailable" card. `null` when the server sent
   * `outcome: unavailable` without a reason.
   */
  unavailableReason?: MediaPreview['unavailable_reason'] | null
  /** chat-links FR-021: the sent file's Library location (generated wire type), when it has one. */
  libraryRef?: LibraryRef
}

// FR-H-008/FR-H-009: a subagent span brackets one sub-turn.
// Discriminated union: 'running' vs terminal so TypeScript enforces that
// durationMs / finalResult / reason are only accessible on terminal spans.
//
// ADR-091 D7/D10: a child's own tool calls are never nested into this span
// any more — every frame a child session produces now carries the CHILD's
// own `session_id` (I-4), so it lands in the child's own bucket, not the
// parent's. The step-buffering mechanism that used to attach them here
// (`pendingByParentCallId`, `SpanStep`, `spanByParentCallId`) is deleted;
// the child's steps are visible only in the child's own session, opened via
// `childSessionId`.
interface SubagentSpanBase {
  spanId: string
  parentCallId: string
  taskLabel: string
  /**
   * Id of the agent running this sub-turn (the delegate), when the frame
   * carried one — used to resolve name/icon/type for display. Note:
   * pre-ADR-091, for native (non-external-CLI) delegation to a named target
   * agent, this reflected the PARENT's id due to a backend limitation in
   * the deleted pkg/agent/subturn.go — see the agent-resolution fallback in
   * useRunningActivity.ts (and that function's own ADR-091 fix lane
   * RX-SUBTURN note) which worked around this using the originating
   * delegate call's own agent_id param. Today's backend
   * (pkg/agent/steer_frames.go) sets this from the real target agent for
   * every delegation kind — the fallback's continued necessity is flagged
   * there, not re-verified here.
   */
  agentId?: string
  /**
   * ADR-091 D7/I-4: the real, store-backed child session this span's
   * sub-turn ran as (`SubagentStartFrame.child_session_id`, carried onto a
   * terminal span from `SubagentEndFrame.child_session_id` too — present
   * iff the gateway sent one). Absent on a transcript written before this
   * delivery (history-only), in which case the row renders without the open
   * control. Populated so the side panel's open control can navigate to the
   * child's own full session (`/sessions/{childSessionId}`, FR-046).
   */
  childSessionId?: string
  /**
   * ADR-091 D7/FR-E-004: the last `subagent_message.text` reduced onto this
   * span (progress/checkpoint/blocker/question/error/handback carry text;
   * `steer`/`respond` have none and are rendered as the literal string
   * 'steered' instead — see the ambiguity note on `reduceSubagentMessage` in
   * frames.ts). Truncated to 120 characters with an ellipsis (accepted
   * default, WP-E spec ambiguity table). Undefined until the child's first
   * `subagent_message` arrives.
   */
  statusLine?: string
  /**
   * ADR-091 D7/FR-E-004: the last `subagent_state.state` reduced onto this
   * span — the eight-value lifecycle domain (`queued`, `running`,
   * `needs_input`, `paused`, `completed`, `failed`, `cancelled`,
   * `timed_out`), distinct from this span's own running/terminal `status`
   * (which is driven by `subagent_start`/`subagent_end`, the PARENT's own
   * lifecycle events about the child — D7). The side panel row reads this
   * to show "queued" while the span itself is still `status: 'running'`
   * (a queued launch emits `subagent_start` immediately, before the child
   * actually starts executing — I-4).
   */
  lifecycleState?: SubagentStateFrame['state']
  /**
   * Sticky. True once a runnable `subagent_state` (`running`, `needs_input`,
   * `paused`, or `completed`) has been reduced onto this span. Never cleared
   * by a later terminal state. The last `lifecycleState` cannot say this: a
   * child that ran and then failed ends on `failed`, the same final shape as
   * one dropped from the queue before it ran (delegation chat surface D10).
   * Replay rebuilds it because every persisted state frame is reduced again.
   */
  hasRun?: boolean
  /**
   * FR-013 / U4: set when a `subagent_message` of kind `not_delivered` arrived
   * for this span — the server refused the child's report at an inbox cap and
   * did not save it. `text` is the server-authored line (never the refused
   * body). Sticky; Activity shows it as its own "Not delivered" row.
   */
  notDelivered?: { text?: string; at: string }
  /**
   * ADR-091 D7 table's own status-line example, "last update N s ago":
   * the ISO timestamp (`created_at`) of the last `subagent_message` OR
   * `subagent_state` frame reduced onto this span (also seeded at
   * `subagent_start`/`subagent_end`). Used by the side panel as the status
   * line's fallback text — ticking relative time — while no
   * `subagent_message.text` has arrived yet (accepted default for an
   * ambiguity the WP-E spec did not fully resolve; see this delivery's
   * final report).
   */
  lastUpdateAt?: string
}

export interface SubagentSpanRunning extends SubagentSpanBase {
  status: 'running'
}

export interface SubagentSpanTerminal extends SubagentSpanBase {
  /**
   * 'parked' (ADR-057 UAT defect C2 fix): the child stopped because a
   * message_parent(kind="question", wait=true) call parked it awaiting the
   * parent's answer — not a success, error, cancellation, or timeout. See
   * SubagentEndFrame.yaml for the full contract-level description.
   */
  status: 'success' | 'error' | 'cancelled' | 'interrupted' | 'timeout' | 'parked'
  durationMs: number
  finalResult?: string
  /** Reason populated when status is 'interrupted'. */
  reason?: 'parent_timeout' | 'parent_cancelled' | 'parent_done_early' | 'unknown'
}

export type SubagentSpan = SubagentSpanRunning | SubagentSpanTerminal

// #3: ChatMessage is the SPA-internal display type. It intersects Message (the
// discriminated union) with extra display-only fields so each role variant
// still carries its role-specific status constraints. Using a type alias (not
// interface extends) because TypeScript does not allow extending a union type.
//
// ADR-087 (Truncation is an outcome, not a silence) — `truncated`/
// `truncationReason` are inherited here from `Message`'s shared
// `MessageBase` (src/lib/api.ts), matching the existing `model`/`verdict`
// pattern rather than being redeclared on this intersection. They are
// populated by `rawToMessage` (cold-load/REST — layer 3, api.ts) and by the
// `case 'replay_message'` reducer below (WS replay — layer 6) via the same
// `normalizeTruncationReason` (src/lib/truncation.ts) legacy-default rule.
// `getMessageStatusSuffix` (same module) is the single render-layer
// consumer of both fields — see its D1 precedence doc comment.
// Local delivery recovery, never persisted or sent as a wire format.
export type FirstSendStatus = 'sending' | 'unconfirmed' | 'retrying' | 'checking_chat' | 'check_failed' | 'not_saved' | 'saved' | 'answer_not_started' | 'unfinished'

export interface PendingFirstSend {
  clientMessageId: string
  payload: MessageFrame
  workspaceId: string | null
  attemptGeneration: number
  sessionId: string | null
  assistantPlaceholderId: string
  status: FirstSendStatus
  /** Latest explicit choice in this pending chat, separate from the immutable payload.
   *  Only a correlated receipt for this message may save it under a real session ID. */
  modelChoice?: SessionModelChoice
}

export type ChatMessage = Message & {
  isStreaming?: boolean
  /** SPA-only arrival cue; absent on cold history and false during replay. */
  announceHelperEvent?: boolean
  /** SPA-only arrival cue of a server system line (§7.5, §11.1); absent on cold history, false during replay. */
  announceSystemLine?: boolean
  /** Original wire identity, independent of a replay-rekeyed display id. */
  clientMessageId?: string
  /** Ordinary first-send status only. */
  firstSendStatus?: FirstSendStatus
  /**
   * SPA-only acknowledgement state for a user-authored message. Ruling
   * S3-02 (2026-10-12): /clear outcomes are wire states — a refusal arrives
   * as 'failed' (message_status for the /clear's client_message_id, any
   * refusal path), a done clear applies the fresh marker projection, and a
   * HELD clear simply stays 'queued' with no deadline. The former
   * /clear-only 'not-performed' and 'unconfirmed' states (and the 90 s
   * bounded wait that produced the latter) are deleted.
   */
  deliveryStatus?: UserDeliveryState
  media?: MediaAttachment[]
  /**
   * #1449 (ADR-20261028 A3.1): SPA-only marks of a group-chat entry shown in
   * the shared rows. `afterPause`: the answer was posted after /pause and
   * keeps its muted "after pause" mark (FR-170/FR-217). Never serialized.
   */
  roomMarks?: { afterPause: boolean }
  /**
   * Review finding 17 — the `media://` refs (opts.mediaRefs) this user
   * message was originally SENT with. `media` above is display-only
   * (filename/contentType/a resolved preview `url` — see sendMessage's own
   * doc comment); it does not carry the wire ref an attachment needs to be
   * re-attached to a resend. SPA-only, never serialized to the wire — kept
   * alongside `media` purely so `resendMessage` (outbound-lifecycle.ts) can
   * resend a failed message WITH its original attachments instead of
   * silently dropping them.
   */
  mediaRefs?: string[]
  /**
   * The model and effort this user message was first sent with; absent when it
   * named neither. In-memory only: Retry sends the same choice again, whatever
   * is chosen in the open chat by then.
   */
  sentModel?: ModelChoice
  spans?: SubagentSpan[]
  /** Agent that produced this message (assistant messages only). */
  agentId?: string
  /**
   * Goal association (FR-039): the `goal_id` of the goal this message's
   * producing run/turn belongs to, stamped by the producer (the camelCase twin
   * of the wire `goal_id`, matching the `turnId`/`agentId` convention above).
   * The thinking/error indicators join on THIS exact id — `goalPills[goalId]`
   * via `isGoalRecordEmpty` — never the session's "latest goal" scalar. Absent
   * means an UNKNOWN association, which the indicators treat as neutral.
   */
  goalId?: string
  /**
   * Turn-correlation id (Fix 5c; wire field ReplayMessageFrame.turn_id, sourced
   * from TranscriptEntry.TurnID), stamped on assistant messages hydrated via WS
   * replay. Lets a later `turn_canceled` replay entry find and re-mark this
   * exact message as interrupted, without relying on stream adjacency — async
   * delegation can interleave other agents'/turns' frames in between, so "last
   * assistant message" is not a safe proxy for replay correlation. Not
   * populated for messages created via live token streaming (TokenFrame
   * carries no turn_id on the wire — live cancellation instead uses
   * markLastMessageInterrupted()'s last-assistant scan) or via the REST
   * cold-load path (fetchSessionMessages), whose persisted entries already carry the
   * true status directly and need no correlation.
   */
  turnId?: string
  /**
   * Text-join seam marker (live-UAT regression fix): set on a
   * still-streaming assistant bubble whenever a top-level tool call starts
   * while it holds text (see the non-spanned branch of `case 'tool_call_start'`).
   * A tool call — including a synchronous ("await") `delegate` call whose own
   * reply rides back on the SAME bubble because it shares the delegator's
   * agent_id / omits one — is a new logical unit starting. Without this, the
   * next `token` frame's content is glued directly onto the trailing
   * narration with no space or break (e.g. "...now.Now delegating..." or
   * "...inline:ping"). Consumed (cleared) by the `case 'token'` handler,
   * which inserts a paragraph break before appending when the flag is set.
   */
  pendingTextBoundary?: boolean
  /**
   * Ids of additional replay_message transcript entries that have been
   * MERGED (appended, with a paragraph break) into this bubble's content,
   * beyond the entry that created it — see the `replay_message` reducer's
   * same-turn/same-agent coalesce branch. Needed because a merge APPENDS
   * (not idempotently overwrites) content: without recording which entry
   * ids were already folded in, a WS reconnect re-replaying the same
   * transcript window (attach_session's `since` cursor) would append the
   * same segment a second time. The primary entry's own id is already
   * covered by messageOrder membership (the existing top-level dedup
   * check); this field covers the entries folded in AFTER that one.
   */
  mergedReplayIds?: string[]
  /**
   * #1452 D1 (chat-history-paging-spec S1/S7): the body-free ordered part
   * list of a row that combines several sources (every site that appends to
   * `mergedReplayIds` records the part). Lets a later saved record bind to
   * its own part instead of the whole row; see history-parts.ts. Client-local,
   * released with the row, never persisted or sent.
   */
  historyParts?: HistoryDisplayPart[]
  /**
   * #1452 S11 reading position: the stable client-local render identity of a
   * row whose display key or slot moved when a turn segment folded into it
   * (the drawn row it grew from). Never persisted or sent.
   */
  historyRenderKey?: string
  /**
   * #823 catch-up redesign, Opus review round 3 item N1 (BE-DESIGN.md §6.5):
   * set ONCE, directly, by the `catch_up_complete` reducer's own sweep — NOT
   * recomputed reactively from `turnId !== activeTurnId` on every render.
   * The reactive comparison was the actual N1 bug: `activeTurnId` is ONLY
   * ever populated by a `session_state.active_turn` frame, which for an
   * ORDINARY live turn that never disconnected never arrives mid-turn (only
   * the very first, turn-less `session_state{}` at connection bind does) —
   * so `activeTurnId` stays `null` for the ENTIRE duration of every normal
   * live turn, making `msg.turnId !== activeTurnId` true from the first
   * token onward and showing "couldn't be finished · Generate again" under
   * every streaming answer, disconnect or not (browser-confirmed at t006 of
   * a live turn). §6.5's real rule only makes sense evaluated ONCE, right
   * after a genuine `catch_up_complete` — the one moment `session_state`'s
   * `active_turn` is authoritative for messages that predate it. This flag
   * records that one-time judgment so the render layer never has to
   * re-derive (and re-break) it.
   */
  confirmedUnfinished?: boolean
  /**
   * ADR-051 — the typed LLM error code carried on a live `ErrorFrame` /
   * `ReplayErrorFrame` payload (`payload.llm_error.code`). SPA-only display
   * field (never serialized to the wire — the bubble is rendered from the
   * translated copy in `llm-error.ts::codeToDisplay`). Used by the
   * renderers to gate the "Technical details" disclosure; the visible
   * message text comes from `message.content`, which the reducer sets to
   * the code's generic display copy.
   */
  errorCode?: LLMErrorCode
  /**
   * ADR-051 — the verbose-only `payload.llm_error.detail` string. Surfaced
   * in the "Technical details" disclosure ONLY when `verboseChatEnabled` is
   * on; otherwise the renderer must omit the disclosure entirely. Replay
   * frames carry no detail, so this is set only on live error bubbles.
   */
  errorDetail?: string
  /**
   * ADR-051 — the transcript `entry_id` the live `ErrorFrame` / the
   * `ReplayErrorFrame` was stamped with, used for live→replay dedup: when a
   * session is reloaded, the replay of the same error must NOT push a
   * second bubble if the live bubble carrying the same `errorEntryId` is
   * still in the ring buffer. `undefined` for legacy frames (no typed
   * payload) — dedup then falls back to the existing content+role dedup.
   */
  errorEntryId?: string
  /**
   * provider-messages spec (MAJ-103/DG-4) — the optional `facts` object from
   * a live `ErrorFrame`'s `payload.llm_error.facts` (provider, model,
   * request_id — nothing else). Display-only (never serialized): rendered as
   * the verbose-only facts lines inside the "Technical details" disclosure
   * (`MessageItem.tsx`); request_id is surfaced ONLY under Verbose chat.
   * Replay frames carry no facts (the `LLMErrorReplay` wire type omits the
   * field), so this is set only on live error bubbles.
   */
  errorFacts?: GeneratedLLMError['facts']
  /**
   * A non-terminal error notice: a message-scoped refusal (frames.ts, C2) or
   * judge_conclusion_failed. Neither notice is the running turn's reply, so
   * busyFlagIsUnbacked looks past it; a real turn-ending error bubble remains
   * a reply and is not skipped. The legacy field name is retained.
   */
  refusalNotice?: boolean
  /**
   * Set on the empty "thinking" bubble a send adds for its answer: the client
   * message id of that send. A refused send finds its own bubble by it,
   * wherever the two rows ended up in the list. Local only, never on the wire.
   */
  placeholderFor?: string
  /**
   * Set on an error notice about saving or delivering that no saved record
   * repeats (unsaved-notices.ts), with the message it is about, if it is about
   * one. Page reads carry such a notice over. Local only, never on the wire.
   */
  unsavedNotice?: { clientMessageId?: string }
  /**
   * ADR-070 §2.4 — true when this assistant bubble was closed because a
   * mid-turn steer (a follow-up sent while it was still streaming) landed
   * after it, rather than because the reply/turn fully finished. Debugging/
   * bookkeeping only — deliberately NOT a new `AssistantMessage.status`
   * value (a union-member design was proposed and rejected; see the ADR for
   * why) and never serialized to the wire. Status stays `'done'`, identical
   * to an ordinarily-finished reply, so every existing UI/ARIA/Copy site
   * keeps its current, correct-for-`'done'` behavior unmodified. Consulted
   * only by: the C8 error-sweep (must not re-stamp it), and
   * `markLastMessageInterrupted` (must not re-stamp it as interrupted) —
   * both via `findOpenAssistantMessageId`'s eligibility check or an
   * equivalent explicit exclusion, never by a UI render branch.
   */
  closedBySteer?: boolean
  /**
   * Operator-reported UX fix (2026-09-08 — a `/goal` activation left the
   * user staring at a generic thinking indicator for 17 minutes with no
   * sign the goal had registered). Set ONLY on the synthetic `role:
   * 'system'` marker message the `case 'goal_status'` reducer inserts the
   * first time it sees an `active` frame for this goal_id — never on an
   * ordinary system banner (help text, `/new`, etc.), which carries no
   * goal_id at all. Purely a render-time discriminator (MessageItem.tsx /
   * ChatScreen.tsx's `SystemMessage`/`VirtualSystemMessageRow`) so the
   * `data-testid="goal-ack-line"` e2e hook lands on exactly this message
   * and not on every system banner. Never serialized to the wire — the
   * marker message itself is entirely SPA-synthesized, not a persisted
   * transcript entry (see the `case 'goal_status'` doc comment for the
   * durability tradeoff this implies).
   */
  goalAckGoalId?: string
  /**
   * ADR-085 BROWSER-FR-042/FR-044 (wave B8, `src/store/chat.ts` region 2 of
   * 2 — C-73). Set ONLY on the synthetic `role: 'system'` marker message
   * `case 'browser_handover_notice'` inserts via `buildBrowserHandoverInsertion`
   * — never on an ordinary system banner. Purely a render-time discriminator
   * (`ChatScreen.tsx`'s `SystemMessage`/`VirtualSystemMessageRow`, mirroring
   * `goalAckGoalId`'s identical role) so the `data-testid=
   * "browser-handover-notice"` e2e hook (C-90) lands on exactly this
   * message and nothing else. Never serialized to the wire. Unlike
   * `goalAckGoalId` (which stores the goal_id, a value the ack line's own
   * id is DERIVED from via `goalAckMessageId`), this field stores the SAME
   * string as `id` — the server-computed `message_id` (BROWSER-FR-044) IS
   * the de-dup key, there is no separate domain id to carry.
   */
  browserHandoverNoticeId?: string
  // providerFallbackNote is declared once on the API-normalized Message
  // (src/lib/api/sessions.ts::ProviderFallbackNoteMarker); ChatMessage inherits it.
}

export interface QueuedOutboundMessage {
  id: string
  content: string
  timestamp: string
  /** #1428: the chat this message was written in. Absent for the first message of a new chat, which has no chat id yet. */
  targetSessionId?: string
  /** #1428: order in which the app accepted the message; survives a bounce back into the queue, independent of the clock. */
  seq?: number
  /** #1428: client id of the unconfirmed first send this follow-up was typed under; only that send's chat may adopt it. */
  firstSendOwner?: string
  /** #1833: the unconfirmed chat this follow-up was typed under was abandoned. It is held, never sent, until the user discards it. */
  abandoned?: boolean
  /** #1428 step 2 (spec 4.6.1): the frozen submission; it drains through sendBound and its eligibility check. */
  submission?: Submission
}

/** Strings remain readable for persisted/test state created before #823. */
export type OutboundQueueItem = string | QueuedOutboundMessage

// Client-side truncation sentinel — parallel to server TruncatedResult/ToolResultRef shapes.
export interface ClientTruncatedResult {
  _truncated_client: true
  original_size_bytes: number
  preview: string
}

export interface RateLimitEventData {
  scope: 'agent' | 'channel' | 'global'
  resource: string
  policyRule: string
  retryAfterSeconds: number
  agentId?: string
  tool?: string
  /** Browser time (ms) when the event arrived; the store sets it. Lets the line show the wait that is left after the chat is opened again. */
  receivedAt?: number
  /** Id of the saved limit line that tells an EARLIER denial with the same sentence; the store sets it. That line stays visible beside this one. */
  earlierLineId?: string
}

/**
 * provider-messages spec §8 — the render state of one live `provider_retry`
 * frame, stored per session in its OWN slot (`SessionChatState
 * .providerRetryEvent`) — deliberately separate from the own-limiter's
 * `rateLimitEvent` slot, which it never reads or writes. `receivedAt` is the
 * client-clock time the frame was received, captured at reducer entry so the
 * indicator can derive a skew-corrected countdown (C-11) without ever
 * comparing clocks directly. `previousProvider`/`previousModel` carry the
 * chain's PREVIOUS candidate when this frame's candidate moved within the
 * SAME provider (MIN-104's model-switch qualifier); they are absent for the
 * turn's first frame or a cross-provider move.
 */
export interface ProviderRetryEventData {
  turnId: string
  provider: string
  model: string
  retryAt: string
  sentAt: string
  receivedAt: string
  attempt: number
  maxAttempts: number
  /**
   * The retry cause the backend classified this failure under (the
   * `provider_retry` frame's `error_code` — pkg/providers/retry_plan.go:
   * network, rate_limited, overloaded, stream_interrupted). The indicator
   * words the cause from this field in plain English; a missing or
   * unrecognized code renders the generic clause, never the code text
   * (issues #1280/#1478 wording round).
   */
  errorCode?: string
  previousProvider?: string
  previousModel?: string
  /** Notifications spec §7.4: the server's retry sentence (frame `text`); the indicator adds only the countdown clause. */
  text?: string
  /** §7.4 / §13.2: the network reason (frame `reason`), shown under Technical details. */
  reason?: string
  /** §7.4: the provider's HTTP status (frame `http_status`), shown under Technical details. */
  httpStatus?: number
  /** §7.4: the provider's own words (frame `provider_says`), masked by the server. */
  providerSays?: string
}

/**
 * Issues #1478/#1280 — the render state of a live `provider_status`
 * `waiting` frame, stored per session in its OWN slot
 * (`SessionChatState.providerStatusEvent`). Only `waiting` occupies the
 * slot: `responding` and `recovered` clear it (the notice disappears), and
 * `recovered` additionally appends the short recovered note and clears a
 * stale `providerRetryEvent` (a recovered call means no retry can still be
 * pending). `receivedAt` is the client-clock reading at reducer entry (the
 * C-11 receipt anchor, same as ProviderRetryEventData).
 */
export interface ProviderStatusEventData {
  state: 'waiting'
  turnId: string
  /** Server clock — the last provider activity (or the round's start). */
  silentSince: string
  /** Server clock — when the silence limit would end this attempt; absent when unknown. */
  stallAt?: string
  /** Issue #1664 B3 — frame `attempt` (1-based); absent when the frame does not count the call. */
  attempt?: ProviderStatusFrame['attempt']
  /** Issue #1664 B3 — frame `max_attempts`; absent when the frame does not count the call. */
  maxAttempts?: ProviderStatusFrame['max_attempts']
  sentAt: string
  receivedAt: string
}

/**
 * #1537 (helper-model-notices spec FR-005/006) — the one notice a main-chat
 * named helper row currently shows. A row shows the latest notice of its
 * helper turn: a retry countdown, a silence notice or the recovered line.
 */
export type ProviderHelperNotice =
  | { kind: 'retry'; retry: ProviderRetryEventData }
  | { kind: 'waiting'; waiting: ProviderStatusEventData }
  | { kind: 'recovered'; retries: number }

/**
 * #1537 — one named helper row of the main (top) chat, built only from
 * `provider_retry` / `provider_status` frames that carry BOTH
 * `child_session_id` and `agent_id` (the top-chat copy of a helper's
 * notice). Keyed by helper chat + helper turn (FR-007), never by agent or
 * name, so two copies of one agent keep separate rows. Array position in
 * `SessionChatState.providerHelperRows` is the turn's first-notice order
 * (FR-009). `notice: null` is a row a `responding` copy cleared: hidden and
 * uncounted, but it keeps its first-notice position until the turn's
 * `ended`, so a later notice of the same turn returns to the same place.
 */
export interface ProviderHelperRow {
  key: string
  childSessionId: string
  agentId: string
  turnId: string
  notice: ProviderHelperNotice | null
}

/**
 * #1537 FR-008 — the chat's server-clock estimate on this connection: the
 * largest (server time − client receipt time) seen over the frames received
 * for the chat (`provider_retry` / `provider_status` `sent_at` and
 * `session_state.emitted_at`). Server now = serverMs + (clientNow − clientMs).
 * It only ever moves forward, so an older sample cannot pull it back.
 */
export interface ProviderServerClock {
  serverMs: number
  clientMs: number
}

/** All per-session chat state for one concurrent session. */
/** #1534: see SessionChatState.appliedTokenPoints. */
export interface AppliedTokenPoints { // not-wire-format: client-side counter of applied token text, never sent as-is
  /** Last wire message_id whose token was applied to this bubble. */
  messageId: string
  /** turn_id carried by that token, when it had one. */
  turnId?: string
  /** Applied code points per wire message_id of this bubble. */
  codePoints: Record<string, number>
}

export interface SessionChatState {
  history: SessionHistoryState
  historyNotice?: string
  /** Release retains the live cursor, but the next visible attach needs a fresh page. */
  historyNeedsSnapshot?: boolean
  /** Body-free source/display aliases and hidden current-tail order, released on leave. */
  historySourceAliases?: Record<string, string>
  historyLiveOrder?: string[]
  /**
   * #1452 D2: saved text positions whose full text the user asked to see
   * ("Show the rest"). Flags only — the full text lives in the query cache,
   * never here. Released with the reader (D9).
   */
  historyExpandedText?: Record<string, true>
  /** Private source hydration only: a synthetic tool owner is not yet narration coverage. */
  historyPendingNarrationId?: string
  // Map-indexed ring buffer. Use getMessages(bucket) to get the ordered array.
  messagesById: Record<string, ChatMessage>
  messageOrder: string[]
  /** Number of messages trimmed from the front of messageOrder (evicted from the ring buffer). */
  trimmedCount: number

  /**
   * Tool calls whose `tool_call_start` found the busy flag DOWN, i.e. that
   * re-armed it themselves. Only such a start can be a straggler from a turn
   * that already ended (after Stop, done, a discarded send); a start that finds
   * the flag already up belongs to a turn in flight. The result releases the
   * flag only for an idle-armed call (see busyFlagIsUnbacked), so a mid-turn
   * tool result never blinks Stop off. Overlapping stragglers form one burst:
   * the marks are cleared together when no tool is running any more.
   */
  idleArmedToolCalls?: Record<string, true>
  toolCalls: Record<string, ToolCall & { call_id: string }>
  toolCallOrder: string[]
  textAtToolCallStart: Record<string, string>
  /**
   * Per-call-id message ownership, set at tool_call_start (mirrors
   * textAtToolCallStart's per-call bookkeeping). Once a turn produces more
   * than one assistant bubble (Fix 5a; the sync/await-mode delegate
   * attribution fix), "bake every pending tool call onto whichever message
   * is LAST" is no longer correct — a call must bake onto the SPECIFIC
   * bubble it actually started on. Consulted by every bake site (the
   * 'token' case's producer-boundary bake, `done`, `clearStreamingState`)
   * via bakeToolCallsByOwner(); falls back to "the last message" for
   * unmapped calls (legacy/pre-tracking, or an owner message evicted from
   * the ring buffer) so single-bubble turns are unaffected.
   *
   * Optional (not just "possibly empty"): several existing test fixtures
   * across the codebase construct a SessionChatState-shaped bucket by hand,
   * pre-dating this field. Every read site defensively falls back to `{}`
   * and every write site initializes it first, so those fixtures keep
   * working — a required field would force touching every such fixture for
   * a purely-internal bookkeeping addition with no test-visible behavior of
   * its own (it only changes WHICH bubble a bake targets).
   */
  toolCallOwnerMessageId?: Record<string, string>
  isStreaming: boolean
  /** True from attach_session until first done frame — disables send input during replay. */
  isReplaying: boolean
  /** Set when a done frame arrives while isReplaying was true. */
  replayCompletedForSession: string | null
  /**
   * Turn ids that had a still-open (isStreaming/status 'streaming')
   * assistant bubble at the moment a session_snapshot wipe erased it. A
   * full history rebuild always reconstructs a bubble as `status: 'done'`
   * via replay_message, even when the underlying turn was genuinely cut
   * short (e.g. a gateway crash mid-stream) — losing the one signal that
   * would otherwise mark it unfinished. Carried forward across the wipe
   * so catch_up_complete's confirmedUnfinished sweep can still flag a
   * turn matching one of these ids, and cleared once that sweep runs.
   */
  wipedOpenTurnIds?: string[]
  /**
   * #823 review round 9 — after a boot_mismatch (or equivalent
   * gateway-restarted) snapshot rebuild, the transcript's LAST entry
   * was a user message with no assistant reply and no active turn: the
   * turn was killed before a single token streamed, so no assistant
   * bubble was ever created for confirmedUnfinished to attach to. Set
   * by catch_up_complete's sweep (catchup-frames.ts) to the LAST user
   * message's id; the render layer uses it to show "couldn't be
   * finished · Generate again" for that exchange specifically.
   * Deliberately narrower than "any snapshot with no active turn":
   * retention_exceeded means old history was trimmed, not that a turn
   * was interrupted, so a trimmed reply must NOT show this.
   */
  unansweredLastUserMessageId?: string | null
  /**
   * #823 review round 9 — true for exactly one catch_up_complete cycle:
   * set by session_snapshot when frame.reason === 'boot_mismatch',
   * carried through the history wipe (like wipedOpenTurnIds), and read
   * (then cleared) by catch_up_complete's sweep. Never persisted beyond
   * that one cycle — a LATER, unrelated snapshot for this session must
   * not accidentally inherit a stale true from an earlier restart.
   */
  snapshotWasBootMismatch?: boolean
  /**
   * Compatibility display hint for the clear-divider UI, updated with the
   * committed history projection. Paging authority, source boundaries and
   * explicit clear-crossing controls belong to the existing history slice;
   * this display field does not define selectors or request ordering.
   */
  hasEarlierMessages?: boolean
  /**
   * SPA-only: a completed boot-mismatch attach confirmed a cut-off answer in
   * this tab. Keeps Interrupted independent of the optional REST lifecycle's
   * arrival. Retains boot identity through rebuilds so the same boot cannot
   * undo dismissal. Later confirmed progress clears it; a later cut can relatch it.
   */
  restartInterruptedBootId?: string
  /** Session-list cache version at confirmation; older cached values cannot clear the notice. */
  restartInterruptedListVersion?: number
  /**
   * I1: the user continued a chat whose saved lifecycle said `interrupted` (a
   * turn started for it in this tab). The Interrupted notice and the
   * suppression of the "couldn't be finished" statuses stay off until the saved
   * lifecycle is seen at any other value — a stale list that still says
   * `interrupted` after the user's own turn must never bring them back. See
   * components/chat/useRestartInterrupted.ts.
   */
  restartNoticeDismissed?: boolean
  /** Narrow recovery flag: unknown_position alone does not mean interrupted. */
  recoveredFirstSend?: { clientMessageId: string; attemptGeneration: number; reconciled: boolean }
  sessionTokens: number | undefined
  sessionCost: number
  rateLimitEvent: RateLimitEventData | null
  /**
   * provider-messages spec §8 — the session's latest `provider_retry` frame
   * (failover chain), or null. Deliberately a SEPARATE slot from the
   * own-limiter's `rateLimitEvent` — this slot is written only by the
   * `provider_retry`/`provider_fallback` handler
   * (slices/provider-frames.ts::handleProviderFrame) and cleared on the
   * fallback note; the parent (ChatScreen) removes the indicator at the
   * terminal line / on user stop by gating on the turn's streaming state.
   * Optional — see the fixture-compat note on goalStatus.
   */
  providerRetryEvent?: ProviderRetryEventData | null
  /**
   * Issues #1478/#1280 — the session's live `provider_status` `waiting`
   * notice facts, or null. Written only by the `provider_status` case of
   * slices/provider-frames.ts::handleProviderFrame: `waiting` sets it,
   * `responding` clears it, `recovered` clears it, appends the recovered
   * note and clears a stale `providerRetryEvent`. The parent (ChatScreen)
   * gates the notice on the turn's streaming state like the retry
   * indicator. Optional — see the fixture-compat note on goalStatus.
   */
  providerStatusEvent?: ProviderStatusEventData | null
  /**
   * #1537 — the chat's named helper rows (see ProviderHelperRow), in
   * first-notice order. Written only by slices/provider-frames.ts for frames
   * with helper identity, and replaced by a successful full-snapshot or
   * `live_only` attach (FR-014). Never touched by this chat's own turn end.
   */
  providerHelperRows?: ProviderHelperRow[]
  /**
   * #1537 FR-014 — the helper-row keys the current attach delivered, from its
   * `session_state` to its `catch_up_complete`; null outside an attach.
   */
  providerHelperAttachKeys?: string[] | null
  /** #1537 FR-008 — see ProviderServerClock. */
  providerServerClock?: ProviderServerClock | null
  /**
   * Notifications spec §11.4 item 5, S-107 — the (turn, unavailable,
   * answered) keys for which a fallback note is already visible in THIS chat
   * (live-appended by the `provider_fallback` case, or seeded by a
   * `replay_provider_fallback` carrier or a history page that names its
   * turn), keyed by fallbackNoteKey(). The live view's half of the
   * once-per-turn-and-pair rule: the backend emits the frame on every
   * same-pair fallback (a later iteration re-frames), so without this guard a
   * same-turn repeat renders duplicate notes live and then collapses to one
   * on reload. Matches the backend's per-turn transcript scan
   * (pkg/agent/fallback_note.go::sessionTranscriptHasFallbackNote): the set
   * only grows. A saved note without a turn seeds nothing. Reset with the
   * bucket (load/snapshot wipe); replay re-seeds it so a freshly-loaded chat
   * starts consistent with what replay showed.
   * Optional — see the fixture-compat note on goalStatus.
   */
  providerFallbackPairsSeen?: Set<string>
  /**
   * H1-FE: Unix timestamp (ms) when the most recent user message was sent for
   * this session. Used to guard against force-clearing isStreaming on the active
   * bucket when an unknown-sid done arrives — if the active session just sent a
   * user message recently it is very likely mid-stream, not a stale spinner.
   */
  lastUserMessageAt: number | null
  /**
   * B3: current cancel stage for this session, or null when no cancel is in
   * progress. Set by cancel_stage frames from the gateway:
   *   graceful  — cancel acknowledged; agent finishing current tool call.
   *   hard      — graceful deadline expired; force-killing the agent turn.
   *   detached  — session detached from the turn; treat as idle.
   * Cleared to null when a done frame arrives.
   */
  cancelStage: 'graceful' | 'hard' | 'detached' | null
  /**
   * ADR-092: this session's resolved per-chat Auto-approve state, or null
   * when no `session_mode_updated` ack has arrived yet for this session
   * (the header badge falls back to the global default in
   * that case). Set by `session_mode_updated` frames; there is no
   * "rejected" case to handle — the server always acknowledges a
   * `session_mode_update` send. Distinct from the wire's own
   * `auto_approve_effective: boolean` (never null) — the extra null state
   * here is purely "we haven't heard back yet", not a value the server
   * ever sends.
   */
  autoApproveEffective?: boolean | null
  /**
   * ISO timestamp of the most recent server frame the SPA has applied.
   * Used as the `since` cursor in attach_session to avoid replaying already-seen frames.
   */
  lastReceivedEventTime: string | null
  /**
   * O(1) index from span_id → { messageId, spanIdx } for the currently-running
   * subagent span. Added to address chat UI freeze under heavy
   * subagent/delegation activity: the subagent_end handler used to locate
   * its target span with a backward linear scan over `messageOrder × spans`,
   * which re-ran on every subagent_end frame for the whole duration of a
   * long turn. Written by subagent_start; consulted by subagent_message and
   * subagent_state (ADR-091 D7/FR-E-004, reducing the frame onto the span
   * record) while the span is still running; deleted the moment
   * subagent_end consumes it (once a span is terminal it is never looked up
   * by span_id again). ADR-091 D10 deleted its sibling index,
   * `spanByParentCallId` — the O(1) lookup by the ORIGINATING tool-call id
   * that fed the now-deleted child-step-nesting mechanism
   * (`pendingByParentCallId`); this index survives because subagent_end/
   * _message/_state all key off `span_id`, never `parent_call_id`.
   *
   * Optional for the same fixture-compat reason as `toolCallOwnerMessageId`
   * below: several existing test fixtures construct a SessionChatState-
   * shaped bucket by hand, pre-dating this field. Every read site
   * defensively falls back to `{}`/misses-and-falls-back-to-scan, and every
   * write site (`emptySessionState`, the subagent_start handler) initializes
   * or populates it.
   */
  spanBySpanId?: Record<string, { messageId: string; spanIdx: number }>
  /**
   * ADR-091 D7/I-4 (cross-family review finding 19): bounded per-session map
   * from span_id → the fields a `subagent_message`/`subagent_state` frame
   * would have reduced onto that span, captured when the frame arrives
   * BEFORE its span's own `subagent_start` — a genuine replay-gap ordering
   * (I-4 frames from concurrently running children can interleave on
   * reconnect), not a bug. Without this, that update used to be logged and
   * discarded outright, and the child's actual first status/state never
   * reached the row until (if ever) a later update arrived for the same
   * span_id.
   *
   * #2094 extends the same parking to an orphan `subagent_end` (live-only
   * attach, or a replay that delivers the end before its start): the
   * `end*` fields capture the terminal data and `subagent_start` settles
   * the span with them. Without this, the end used to be the one span
   * frame logged and discarded outright, and the helper stayed "running"
   * forever.
   *
   * Consulted and cleared by the `subagent_start` handler in frames.ts the
   * moment it creates the span (`PENDING_SPAN_UPDATE_CAP` bounds growth for
   * a span_id whose `subagent_start` never arrives — an old transcript
   * missing it, edge case table). Each field is written independently
   * (never overwriting an already-pending field with `undefined`) so a
   * message-only update and a later state-only update for the SAME span_id
   * both survive to be applied together.
   */
  pendingSpanUpdatesBySpanId?: Record<string, { statusLine?: string; lifecycleState?: SubagentStateFrame['state']; lastUpdateAt?: string; hasRun?: boolean; notDelivered?: { text?: string; at: string }; endStatus?: SubagentEndFrame['status']; endDurationMs?: number; endFinalResult?: string; endReason?: SubagentEndFrame['reason']; endAgentId?: string }>
  /**
   * Session-scoped record of every replay_message id that has EVER been
   * merged (via the `replay_message` same-turn/same-agent coalesce branch)
   * into ANY assistant bubble in this session — independent of which bubble
   * is currently the tail.
   *
   * Fixes a real duplicate-bubble bug (2 independent reviewers, hotfix/v0.1.1
   * 7-reviewer gate): the dedup check used to consult ONLY the current tail
   * bubble's `ChatMessage.mergedReplayIds`. That is correct at MERGE time (a
   * merge always targets the then-current tail) but wrong at DEDUP-CHECK
   * time: a WS reconnect can re-replay an already-merged entry id (call it
   * B) after a LATER turn has produced a new tail bubble (call it D) — at
   * that point `findLastAssistantMessageId` resolves to D, D's
   * `mergedReplayIds` never contained B (it was recorded on the earlier
   * bubble A), and the `sameTurn` check on the merge branch also fails (B
   * belongs to an earlier turn than D) — so B fell through and was pushed as
   * a brand-new standalone duplicate bubble. This session-level set is
   * checked instead, so "already merged" survives regardless of what has
   * become the tail since. Populated alongside (not instead of) the
   * per-bubble `ChatMessage.mergedReplayIds` field, which is kept for local
   * introspection on the bubble itself.
   *
   * Optional for the same reason as `toolCallOwnerMessageId` above: several
   * existing test fixtures construct a SessionChatState-shaped bucket by
   * hand, pre-dating this field. Every read site defensively falls back to
   * `{}` / `false` and every write site initializes it first.
   */
  mergedReplayMessageIds?: Record<string, true>
  /**
   * #1534: per assistant bubble id, the token text this client APPLIED to
   * it, counted in Unicode code points per wire message_id, plus the last
   * applied message_id and its turn. Read by markLastMessageInterrupted for
   * the Stop checkpoint (stop-checkpoint.ts). Kept on the bucket so it shares
   * the bucket's lifetime: a reset or replaced bucket never inherits counts.
   * Optional: absent until a keyed token is applied.
   */
  appliedTokenPoints?: Record<string, AppliedTokenPoints>
  /**
   * ADR-049 D6/US-12: latest `goal_status` frame for this session, or
   * null/undefined when no goal is active. Session-scoped — the frame
   * always carries `session_id` (`goal_status` is in
   * `SESSION_SCOPED_FRAME_TYPES`). Drives `GoalIndicator` (SD-C9): the
   * reducer here just stores whatever frame arrives verbatim (mirrors
   * `rateLimitEvent`'s "store the raw event, let the renderer decide"
   * pattern) — it never nulls this out on a `'cleared'` (or any other
   * terminal) state. CORRECTION (regression review, post-bc66345f):
   * GoalIndicator does NOT special-case `'cleared'` by hiding — it renders
   * a dedicated `cleared` branch via `describeNonActiveState` (a stale
   * comment here previously claimed otherwise). This field is a single
   * scalar (not a map), so it cannot leak the way `goalPills` below could;
   * it simply reflects the latest frame across all of the session's goals
   * until the next one arrives, with no cap/eviction needed.
   *
   * Optional for the same reason as `toolCallOwnerMessageId`/
   * `mergedReplayMessageIds` above: several existing test fixtures construct
   * a SessionChatState-shaped bucket by hand, pre-dating this field. Every
   * read site defensively falls back to `null` and every write site
   * (`emptySessionState`, the store's initial state) sets it explicitly.
   */
  goalStatus?: GoalStatusFrame | null
  /**
   * ADR-053 FE-1 / US-14: per-goal-id pill-state map. Each active goal in the
   * session gets its own entry, keyed by exactly `GoalStatusFrame.goal_id`
   * (DEL-F41 — no `'_default'` fallback: a frame omitting `goal_id` is an
   * unknown association and files nothing), so a session carrying 2 goals
   * renders 2 pills + 2 timers. The bottom-right `GoalPillTray` reads
   * this map; the legacy single `goalStatus` (above) is still maintained as a
   * derived "latest frame" for back-compat with any reader that hasn't
   * migrated yet — Stop's `isGoalRunning` is the live such reader. Optional
   * for the same fixture-compat reason as
   * `toolCallOwnerMessageId` above — pre-existing test fixtures construct a
   * `SessionChatState`-shaped bucket by hand; every read site falls back to
   * `{}` and every write site initializes it.
   *
   * BOUNDED (regression fix, bc66345f follow-up): before bc66345f the
   * backend never emitted `goal_id`, so every frame landed on the shared
   * `'_default'` key and simply overwrote it — cardinality was permanently
   * 1. bc66345f correctly minted a stable, unique-per-generation `goal_id`
   * (required for the multi-goal tray to work at all), which incidentally
   * changed this map's cardinality to unbounded — nothing ever deleted an
   * entry, so a long session accumulated one permanent, undismissable
   * tombstone per completed/failed/cleared goal. `evictGoalPillsOverCap`
   * (below) now caps cardinality at `GOAL_PILLS_CAP`, preferring to evict
   * the oldest TERMINAL (`done`/`failed`/`cleared`) entries first — a
   * terminal `goal_id` is retired for good (a new goal, `follow_up`, or
   * Play always mints a fresh id rather than reusing one) so it can never
   * receive another frame, making it safe to drop with no risk of
   * clobbering a still-live goal. This is a memory-lifecycle bound, not a
   * rendering decision: it does not touch whether/how a pill is displayed
   * (that's `GoalPillTray`'s own short-lived display timer) — see the
   * `case 'goal_status'` handler below for the full reasoning.
   */
  goalPills?: Record<string, GoalStatusFrame>
  /** ADR-049 D6/US-12: latest `loop_status` frame for this session. Same session-scoped/store-verbatim/optional-for-fixture-compat pattern as `goalStatus`. */
  loopStatus?: LoopStatusFrame | null
  /**
   * askuserquestion-tool-spec v3 (ADR-074 D4b): the session's latest
   * AskUserQuestion card — pending (renders the tabbed question zone +
   * locks the composer) or terminal (renders the collapsed record). Fed by
   * the session-scoped `ask_user_question` frame and the `session_state`
   * reconnect snapshot (`pending_asks`). One card per routing session by
   * server contract, so a single slot suffices. Optional for the same
   * fixture-compat reason as `goalStatus` above.
   */
  pendingAsk?: AskUserQuestionCard | null
  /**
   * ADR-082 D4/D5 (FR-008/FR-009): turn id of the in-flight turn most
   * recently announced via `session_state.active_turn` for this session,
   * or null/undefined when no turn is known to be in flight. Paired with
   * `activeTurnAgentId`. Set by the `session_state` handler when the frame
   * carries `active_turn` (a reconnecting/attaching connection learning a
   * turn is already running, or a bare re-broadcast confirming one is still
   * running — see the 'session_state' case's own S2 finished-turn guard);
   * cleared the moment the turn's OWN (non-replay) terminal frame —
   * `done` OR `error`, review S1/S7 — resolves it, or by
   * `clearStreamingState`/`cancelStream`/`markLastMessageInterrupted` on a
   * hard disconnect or explicit user cancel so a dead/abandoned turn can
   * never leave this wedged. Also cleared by a session_state snapshot that
   * carries NO `active_turn` for this session (review CR3/S2). Review
   * finding S1/CR1: the `done`/`error` cases classify their OWN frame
   * shape to decide whether they are the thing that finalizes a turn — they
   * never read `activeTurnId` to make that call, only to know WHICH
   * bubble/turn to finalize once they've already decided to. Optional for
   * the same fixture-compat reason as `toolCallOwnerMessageId` above.
   */
  activeTurnId?: string | null
  /** Agent id paired with `activeTurnId` — see its doc comment. */
  activeTurnAgentId?: string | null
  /**
   * #823 catch-up redesign (BE-DESIGN.md §6.1) — this bucket's position in
   * the gateway hub's per-session event log, or `null`/unset when no
   * sequenced frame has been applied yet (every frame before Lane A's hub
   * lands, and every frame the design deliberately keeps unsequenced —
   * §1.2's "Not sequenced" list). Advanced ONLY by `cursor.ts::gateFrameBySeq`
   * (called from `handleFrame` before the per-frame switch) and by the
   * terminal `session_started`/`catch_up_complete`/`session_snapshot` frames,
   * which mint it directly from their own `seq`/`boot_id` fields. Read by the
   * WS attach path (`src/store/session.ts`, `OmnipusRuntimeProvider.tsx`) to
   * send `{since_seq, boot_id}` on reconnect instead of a full-bucket wipe.
   */
  cursor?: SessionCursor | null
  /**
   * #823 catch-up redesign (BE-DESIGN.md §4.6/§6.2) — true from the moment a
   * `session_snapshot` frame wipes this bucket's history until the matching
   * `catch_up_complete` lands. Gates `ConnectionStatus.tsx`'s "couldn't be
   * finished" derivation (§6.5): an `unfinished` verdict must never render
   * mid-catch-up, only once the server's own post-catch-up
   * `session_state.active_turn` has actually been read for this attach.
   */
  awaitingCatchUp?: boolean
}

/**
 * Client-only extension of {@link ToolCall} carrying its interleaving
 * position within the owning message. `textOffset` is the character offset
 * into the owning message's FINAL `content` string where this call started
 * — SPA-internal (camelCase deliberately, NEVER crosses the wire;
 * ChatMessage/store shapes are not-wire-format), used by renderers to
 * interleave text segments and tool calls after finalize/replay.
 *
 * Undefined when no position could be determined (e.g. a reconnect edge
 * where the tool_call_start snapshot was never recorded — see
 * `stampToolCallOffset`). Renderers must fall back to the legacy
 * bottom-grouped rendering for those calls only; an absent offset must
 * never be defaulted to 0, which would misrepresent "position unknown" as
 * "started at the very beginning of the message".
 */
export type PositionedToolCall = ToolCall & { textOffset?: number }

/**
 * One source of a combined display row (#1452 D1, S1). `start` is the
 * part's offset in UTF-16 code units in the row's stored text, `joiner` the
 * exact text inserted before it (S2a), `position` its bound saved history
 * position once known, `text` whether it currently shows live or saved text.
 */
export interface HistoryDisplayPart { // not-wire-format: client-local display bookkeeping
  sourceId: string
  start: number
  joiner: string
  position?: string
  text: 'live' | 'saved'
  /** S9 (#1452 D2): the full text's UTF-8 size when the part shows a saved display preview. */
  originalSizeBytes?: number
  /** S10: tool-call anchors relative to this part, in UTF-16 units (call id -> offset). Body-free. */
  anchors?: Record<string, number>
  /** Ids of the tool calls recorded on this part's saved source (fetching a call's full result addresses this position). */
  callIds?: string[]
  /**
   * S11b: the joiner was derived while no text preceded this part, so it is
   * not yet a recorded seam and is derived again when earlier text arrives.
   */
  joinerOpen?: true
}

/**
 * Filter the span-index map (typed shape `{ messageId: string }`), returning
 * a NEW map with all entries whose `messageId` is in `evictedMessageIds`
 * removed.
 *
 * Returns the SAME reference (no allocation) when `index` is undefined so
 * callers whose `spanBySpanId` was never populated (older test fixtures)
 * stay undefined rather than being implicitly upgraded to `{}`.
 *
 * ADR-091 D10 deleted this function's sibling map, `spanByParentCallId` (the
 * child-step-nesting index) — `spanBySpanId` is now the only span index, so
 * the lockstep two-map filtering `evictSpanIndexEntries` used to do
 * collapses to filtering this one map alone; kept as its own named export
 * (rather than inlined at each call site) since three call sites
 * (`session.ts::applyMessageArray`, `messages.ts::evictMessageFromBucket`)
 * shared it before, and the unit test `removes spanBySpanId entries
 * pointing at the evicted message` locks the invariant.
 */
export function evictSpanIndexEntries<T extends { messageId: string }>(
  index: Record<string, T> | undefined,
  evictedMessageIds: Set<string>,
): Record<string, T> | undefined {
  if (index === undefined) return undefined
  const next: Record<string, T> = {}
  for (const [k, v] of Object.entries(index)) {
    if (!evictedMessageIds.has(v.messageId)) next[k] = v
  }
  return next
}

export type HistoryActionKind = 'older' | 'newer' | 'latest' | 'refresh'
export type HistoryPageSizing = Required<Pick<SessionHistoryQuery, 'limit' | 'min_rows'>>
export type SessionHistoryRange = Required<Pick<SessionHistoryQuery, 'window_start' | 'window_end'>>
export type HistoryRequestState = { status: 'idle' | 'loading' | 'error'; error: string | null; attempt: number }
export type SessionHistoryState = {
  viewGeneration: number
  viewMode: 'latest' | 'historical'
  serverState: import('@/lib/api/generated/openapi-types').SessionDetail['history_state'] | null
  historyLoaded: boolean
  liveControlsReady: boolean
  pageMetadata: SessionHistoryMetadata | null
  readerRange: SessionHistoryRange | null
  readerPositions: HistoryPosition[]
  tailEntries: SessionHistoryEntry[]
  openedClearPositions: HistoryPosition[]
  hasEarlier: boolean | null
  hasLater: boolean | null
  olderBoundary: HistoryPosition | null
  newerBoundary: HistoryPosition | null
  requests: Record<HistoryActionKind, HistoryRequestState>
}
export interface HistorySlice {
  loadLatestHistory(sessionId: string, sizing?: HistoryPageSizing): Promise<void>
  loadOlderHistory(sessionId: string, sizing?: HistoryPageSizing): Promise<void>
  loadNewerHistory(sessionId: string, sizing?: HistoryPageSizing): Promise<void>
  showEarlierHistory(sessionId: string, clearPosition: HistoryPosition, sizing?: HistoryPageSizing): Promise<void>
  returnToLatestHistory(sessionId: string, sizing?: HistoryPageSizing): Promise<void>
  refreshLoadedHistory(sessionId: string): Promise<void>
  retryHistory(sessionId: string, action: HistoryActionKind): Promise<void>
  enterHistoryReading(sessionId: string): void
  releaseSessionHistory(sessionId: string): void
  /** #1452 D2: show the full text of one shortened saved message part. */
  expandHistoryText(sessionId: string, position: string): void
}
export type HistorySliceContext = {
  get: StoreApi<import('@/store/chat/types').ChatStore>['getState']
  set: StoreApi<import('@/store/chat/types').ChatStore>['setState']
  withBucket: (sessionId: string | null, updater: (bucket: import('@/store/chat/types').SessionChatState) => Partial<import('@/store/chat/types').SessionChatState>) => void
}

export interface ChatStore extends HistorySlice {
  /** #1428 step 2 (spec 4.4.3): per-chat drafts and recovery state; read and written only through store/chat/drafts.ts. */
  draftState: DraftState
  acceptHistoryFallback(sessionId: string, page: import('@/lib/api/sessions').SessionHistoryPage, generation: number, baseline?: Record<string, ChatMessage>): void
  history: SessionHistoryState
  historyNotice?: string
  /** Per-session state buckets keyed by session_id. */
  sessionsById: Record<string, SessionChatState>

  // ── Foreground selectors (derived from sessionsById[activeSessionId]) ────────
  // These are convenience getters for the UI to read the active session's state.
  // They return stable empty values when no session is active.
  //
  // NOTE: `messages` is the COMPUTED ordered array derived from the active
  // bucket's messagesById + messageOrder. It is synced after every bucket
  // mutation. Consumers should NOT access sessionsById[id].messagesById or
  // sessionsById[id].messageOrder directly — use getMessages(bucket) instead
  // (or `messagesById` immediately below, for a single-id lookup).
  messages: ChatMessage[]
  /**
   * O(1) per-id lookup companion to `messages` above — the active bucket's
   * raw messagesById map, projected straight through (not rebuilt) by
   * bucketToForeground/syncChatForeground. A component that only cares
   * about ONE message should select `s.messagesById[id]` rather than
   * `s.messages.find((m) => m.id === id)`: `messages` gets a brand-new
   * array identity on every bucket mutation (bucketToForeground rebuilds it
   * via getMessages() every time), so subscribing to it re-renders on every
   * WS frame regardless of which message changed, and `.find()` re-scans
   * the whole array every render. `messagesById[id]`, by contrast, keeps
   * the SAME object reference across mutations that don't touch that
   * specific message — see VirtualAssistantMessageRow's memo comment for
   * the Immer structural-sharing guarantee this relies on. Added to address
   * chat UI freeze under heavy subagent/delegation activity:
   * AssistantMessage and SubagentSpansRenderer both used to subscribe to
   * the whole `messages` array just to `.find()`/`.filter()` their own
   * message out of it on every frame.
   */
  messagesById: Record<string, ChatMessage>
  /**
   * The id of the most recent, still-eligible-to-be-"the reply" assistant
   * message in the active session's bucket (null when none exists), derived
   * by bucketToForeground via findOpenAssistantMessageId (ADR-070 §2.7,
   * grill-spec round 2 NEW-002 — was findLastAssistantMessageId; routed
   * through the eligibility helper so a bubble closed by a mid-turn steer
   * cannot be mistaken for the turn's genuinely-final reply between the
   * steer and the next frame reopening one). Its only consumer today is
   * ChatScreen's ARIA "New response from {agent}" live-region announcement,
   * which must fire once per completed turn, not once per steered segment —
   * see the field's original doc reasoning below for why it exists as a
   * dedicated derived field at all. Companion to `messagesById` for any
   * consumer that previously did `[...messages].reverse().find((m) => m.role === 'assistant')`
   * — the ARIA live-region hook in ChatScreen used to do exactly that on
   * every WS frame: it subscribed to the whole `messages` array (which
   * gets a brand-new array identity on every bucket mutation) and then
   * allocated a reversed copy + linear scan per render. Selecting this
   * single id instead skips both the per-frame re-render (the id only
   * changes when the LAST assistant message itself changes — e.g. a new
   * turn starts — not on every frame of the turn) and the array work.
   * The full message object (for status reads) is then looked up via
   * `messagesById[id]` — the same O(1)-lookup idiom AssistantMessage and
   * SubagentSpansRenderer use.
   */
  lastAssistantMessageId: string | null
  isStreaming: boolean
  isReplaying: boolean
  replayCompletedForSession: string | null
  wipedOpenTurnIds?: string[]
  toolCalls: Record<string, ToolCall & { call_id: string }>
  toolCallOrder: string[]
  textAtToolCallStart: Record<string, string>
  sessionTokens: number | undefined
  sessionCost: number
  rateLimitEvent: RateLimitEventData | null
  /** provider-messages spec §8 — foreground projection of the session's `provider_retry` slot. Optional — see the SessionChatState field's doc comment. */
  providerRetryEvent?: ProviderRetryEventData | null
  /** Issues #1478/#1280 — foreground projection of the session's `provider_status` waiting slot. Optional — see the SessionChatState field's doc comment. */
  providerStatusEvent?: ProviderStatusEventData | null
  /** #1537 — foreground projection of the session's named helper rows. */
  providerHelperRows?: ProviderHelperRow[]
  /** #1537 — foreground projection of the session's attach key window. */
  providerHelperAttachKeys?: string[] | null
  /** #1537 FR-008 — foreground projection of the session's server-clock estimate. */
  providerServerClock?: ProviderServerClock | null
  /** ADR-049 D6/US-12: active session's latest `goal_status` frame, or null/undefined. Drives `GoalIndicator`. Optional — see SessionChatState.goalStatus's doc comment (fixture-compat). */
  goalStatus?: GoalStatusFrame | null
  /**
   * ADR-053 FE-1 / US-14: active session's per-goal-id pill-state map.
   * Drives `GoalPillTray` (bottom-right, one pill per goal-id). Each entry
   * is the latest `goal_status` frame for that goal-id. Empty object when
   * no goals are active. Optional — see SessionChatState.goalPills (fixture-compat).
   */
  goalPills?: Record<string, GoalStatusFrame>
  /** ADR-049 D6/US-12: active session's latest `loop_status` frame, or null/undefined. */
  loopStatus?: LoopStatusFrame | null
  /** askuserquestion-tool-spec v3: the active session's AskUserQuestion card (pending → question zone + composer lock; terminal → collapsed record). See SessionChatState.pendingAsk. */
  pendingAsk?: AskUserQuestionCard | null
  lastUserMessageAt: number | null
  /** B3: cancel progress stage for the active session, or null when idle. */
  cancelStage: 'graceful' | 'hard' | 'detached' | null
  /** ADR-092: active session's resolved per-chat Auto-approve state. See SessionChatState.autoApproveEffective. */
  autoApproveEffective?: boolean | null
  /** ISO timestamp of the most recent server frame for the active session. */
  lastReceivedEventTime: string | null
  /**
   * Phase 1 / FR-008/009/010: per-thread model override for the next
   * outgoing message. The composer model selector writes the picker's
   * value here; the AssistantUI runtime reads it in `onNew` and threads
   * it into `sendMessage` as `model_name` (forwarded to the server as
   * `metadata.model_name` in the WS frame). Never cleared after a send —
   * a pick stays sticky for the conversation's page life; on navigating
   * away and back (or a reload), the picker restores the session's latest
   * explicit choice (#1436, src/store/chat/model-choice.ts). null = nothing
   * picked: the picker shows the agent's present model and the message names
   * no model (spec phase-1-chat-model-and-errors, FR-009 and Q3).
   */
  nextModel: string | null
  /**
   * H6 (provider hotfix 2026-10-13): the provider id `nextModel` was picked
   * under — the ModelSelector's (provider, model) selection identity, so the
   * picker shows the check on ONLY the picked provider's row when two
   * providers serve the same model slug. null = no model is picked, or the
   * name was typed without a provider; the picker then derives the display
   * provider via `resolveUniqueModelProvider` — a row only when exactly ONE
   * usable provider serves the slug, no row when several do. Sent as
   * `metadata.provider` together with the model name.
   */
  nextModelProvider: string | null
  /** The key of the chat that nextModel, nextModelProvider and nextEffort belong to.
   *  A send for another chat reads that chat's own choice instead. null = not opened yet. */
  nextChoiceKey: string | null
  /**
   * Set the pair for the open chat's next message and note whose it is
   * (nextChoiceKey). source='user' marks the person's own pick or clear: in a
   * new chat it is also kept with that chat and with its first message on the
   * way. A restored choice omits it.
   */
  setNextModel: (model: string | null, provider?: string | null, source?: 'user') => void
  /**
   * Effort levels FR-055: the chat's effort for the next message, kept with
   * the per-chat model choice (same lifetime, SessionModelChoice.effort).
   * '' = Not set (the agent's setting applies). Kept and sent without a
   * picked model too; the agent's present model then uses it. Sent as
   * `metadata.reasoning_effort` when set.
   */
  nextEffort: string
  /** The value was set by `/effort` in this conversation (gold dot, "set for this conversation", S-41). */
  nextEffortByCommand: boolean
  /** Set the chat's effort. source='user' marks the person's own choice, kept as for setNextModel. */
  setNextEffort: (effort: string, byCommand: boolean, source?: 'user') => void

  // ── Actions that operate on the foreground session ───────────────────────────
  setReplaying: (value: boolean) => void
  setMessages: (messages: Message[]) => void
  /**
   * Backfills any `type: judge_verdict` entries from a REST-fetched
   * transcript (src/lib/api.ts's `rawToMessage`) into `sessionId`'s bucket,
   * WITHOUT touching anything else the WS live/replay path already
   * populated. ADR-049 D2/D4/SD-C10 — see the doc comment on this action's
   * implementation for the full rationale.
   *
   * Live-thread-card fix (2026-09-14): the live/replayed `judge_verdict` WS
   * frame now ALSO inserts a thread message directly, for scope=task/
   * scope=goal (which now carry `session_id` — `case 'judge_verdict'`,
   * `src/lib/judgeVerdictThread.ts`), keyed by the SAME id this REST path
   * produces (the persisted entry's own id) — so this backfill is now only
   * reached for: a scope this module doesn't cover (scope=plan has no
   * session_id and stays panel-only), or a session whose WS replay never
   * ran (e.g. a cold REST-only load with no live connection). Idempotent
   * (skips any id already present) so calling it on every `historyData`
   * resolution, and after the live/replay path already inserted the same
   * card, is always safe.
   */
  mergeJudgeVerdictHistory: (sessionId: string, historyMessages: Message[]) => void
  appendMessage: (message: ChatMessage) => void
  updateLastAssistantMessage: (content: string, done?: boolean) => void
  /**
   * Marks the target session's last assistant message as interrupted.
   * `sessionId` optionally scopes this to a specific (possibly background)
   * session — e.g. the browser panel's "Take over" pausing its own pinned
   * session. Omitted (the default) targets the active session, matching
   * every pre-existing call site (Stop button, Escape, `/cancel`).
   * Returns the #1534 checkpoint of the bubble it froze (what the screen
   * showed), or undefined when there is nothing to report
   * (stop-checkpoint.ts::shownCheckpointFor).
   */
  markLastMessageInterrupted: (sessionId?: string) => NonNullable<CancelFrame['shown']> | undefined

  startToolCall: (callId: string, tool: string, params: Record<string, unknown>) => void
  resolveToolCall: (callId: string, result: unknown, status: 'success' | 'error', durationMs?: number, error?: string) => void
  cancelToolCall: (callId: string) => void

  updateSessionStats: (tokens: number, cost: number) => void
  /** Merge recorded absolute usage without lowering a newer observation.
   * Explicit session IDs keep metadata hydration out of unrelated foregrounds.
   */
  seedSessionTokens: (total: number | undefined, sessionId?: string) => void
  setRateLimitEvent: (event: RateLimitEventData) => void
  clearRateLimitEvent: () => void

  // Resets only the foreground session bucket. Does NOT affect other sessions.
  resetSession: () => void

  // Wipes a specific session bucket and marks it as replaying so the next
  // replay frames rebuild from scratch. Used on WS reconnect to prevent
  // duplicate bubbles when the gateway re-replays the transcript.
  resetSessionForReplay: (sessionId: string) => void

  // ── Outbound queue (Fix 3) ────────────────────────────────────────────────────
  // Messages typed while the WS is disconnected are buffered here (max 5).
  // drainOutboundQueue() is called by OmnipusRuntimeProvider on reconnect.
  /** Pending outbound messages queued while WS was disconnected. Max 5. */
  outboundQueue: OutboundQueueItem[]
  /** Queue a message for when the WS reconnects. Returns false if queue is full. */
  enqueueOutboundMessage: (content: string, queuedMessage?: QueuedOutboundMessage, alreadyAccepted?: boolean) => boolean
  /** Send all queued messages now that the WS is connected. */
  drainOutboundQueue: () => void
  /** #1833: remove one queued message (by id) from both queue lists, e.g. a follow-up held because its chat was not saved. */
  discardQueuedMessage: (id: string) => void
  /**
   * BUG FIX (2026-07): messages handed off from `outboundQueue` by
   * `drainOutboundQueue()`, sent ONE AT A TIME. `sendMessage` only allows one
   * in-flight turn (`isStreaming`) — the previous implementation looped over
   * the whole queue synchronously, so every message after the first hit the
   * `isStreaming` guard and was silently dropped (no chat bubble, no error).
   * `drainOutboundQueue` now moves the queue here and sends only the head;
   * `maybeDrainNext()` (module-private, called from every place a turn ends —
   * the `done`/`error` frame handlers, `cancelStream`, `clearStreamingState`,
   * `markLastMessageInterrupted`, and the failed-send rollback in
   * `sendMessage` itself) pops and sends the next item once `isStreaming`
   * clears. Exposed on the store (not a closured helper) so tests can invoke
   * it directly if needed.
   */
  pendingDrainQueue: OutboundQueueItem[]
  /** The ordinary first message of a new chat. */
  pendingFirstSend: PendingFirstSend | null
  /** IDs abandoned in this tab, so late replies cannot affect a newer chat. */
  abandonedFirstSendIds: string[]
  firstSendGeneration: number
  retryFirstSend: () => void
  reattachFirstSend: (connection: Pick<WsConnection, 'send'>) => boolean
  markFirstSendDisconnected: () => void
  abandonPendingFirstSend: () => void
  /** Deliberate fresh-ID turn, only for a confirmed unanswered first message. */
  generateFirstSendAgain: (messageId: string) => void

  // ── Actions ───────────────────────────────────────────────────────────────────
  // opts.mediaRefs: optional media:// refs (e.g. uploaded images) threaded
  //   into the outbound message frame so the agent sees the attachment (#254).
  // opts.attachments: optional MediaAttachment[] rendered inline on the
  //   optimistic user bubble (display only — not sent on the wire).
  // opts.provider / opts.reasoning_effort: effort levels FR-045/FR-055 — the
  //   picked pair's provider and the chat's effort, sent with model_name as
  //   metadata.provider / metadata.reasoning_effort.
  // opts.model_name: optional model slug for THIS turn only (Phase 1, FR-010).
  //   The composer model selector writes the picker's value here; sendMessage
  //   forwards it as `metadata.model_name` in the WS message frame. The
  //   server honors it when present and falls back to the agent's `model`
  //   config when absent.
  /**
   * `workflowStart` (omnipus-system-agent K8, FR-012): target data a screen
   * button attaches to its message into Omnipus's main (W1 create an agent,
   * W18 set up a team, for a named workspace). Never an instruction.
   */
  sendMessage: (content: string, opts?: { mediaRefs?: string[]; attachments?: MediaAttachment[]; model_name?: string; provider?: string; reasoning_effort?: string; clientMessageId?: string; queuedAt?: string; queueSeq?: number; workflowStart?: WorkflowStart; submission?: Submission }) => void
  /** #1428 step 2 (spec 4.8): a refused message's optimistic bubble and placeholder are removed; other turns are untouched. */
  withdrawRefusedMessage: (sessionId: string | null, clientMessageId: string) => void
  /**
   * Review finding 17 — "Try again" on a failed user message used to call
   * `sendMessage(content)` with a brand-new id, which left the FAILED
   * bubble in place and appended a SECOND, duplicate bubble — and, since
   * only `content` (a plain string) was threaded through, silently dropped
   * any attachments the original message carried. `resendMessage` instead
   * looks the existing message up BY ID, resends its exact original content
   * AND `mediaRefs` and model choice under the SAME client_message_id, and flips its
   * deliveryStatus back to 'sending' IN PLACE — no second bubble, no
   * dropped attachments. A no-op if messageId does not resolve to an
   * existing, resend-eligible (role:'user') message.
   */
  resendMessage: (messageId: string) => void
  /**
   * D5 (FR-030/031 clear refresh): repeats the post-/clear transcript read
   * AND its merge application for the session's retained clear operation —
   * the screen's history-Retry recovery control. Never resends /clear.
   * No-op when no clear operation owes a refresh.
   */
  retryClearTranscript: (sessionId: string) => void
  /** Validate an outbound MessageFrame against the generated Zod schema. Logs and dev-toasts on failure but never blocks the send. `sessionId` (the sending session, or the pending-bucket key when no session exists yet) is threaded through into the production telemetry record for operator correlation. */
  _validateOutboundFrame: (payload: unknown, sessionId?: string | null) => void
  /**
   * Cancels the target session's in-flight turn (sends the `cancel` WS frame
   * and marks its last assistant message interrupted). `sessionId` optionally
   * scopes this to a specific session — e.g. the browser panel's "Take over"
   * pausing the RIGHT (pinned) session instead of whatever chat is
   * foreground. Omitted (the default) targets the active session, matching
   * every pre-existing call site (Stop button, Escape).
   *
   * `scope` (ADR-20260928 MAJ-002, generated `CancelFrame.scope`): omitted
   * means the wire default — `session`, a single-session stop that never
   * cascades (the frame goes out WITHOUT the key, byte-identical to the
   * pre-stop-all path). `'tree'` is the confirmed Stop all: the server stops
   * the session and every reachable descendant (ADR D7), never up or
   * sideways. Only the confirmed second activation (a second Stop, Esc or
   * `/stop` inside the 3 s window) and `/cancel` pass `'tree'`.
   *
   * Returns `false` only when the cancel could not be handed to the socket
   * (no connection, or the send was rejected — a visible error toast has
   * already been shown); `true` otherwise, including a completed turn with
   * nothing to send. The Stop window is armed only on a non-`false` result.
   */
  cancelStream: (sessionId?: string, scope?: CancelFrame['scope'], typed?: { kind: 'cancel' | 'stop'; text: string; originKey: string }) => boolean
  respondToPairing: (deviceId: string, decision: 'approve' | 'reject') => void
  /**
   * askuserquestion-tool-spec v3 §3: submit (or cancel) the pending
   * AskUserQuestion card over the WS (`ask_user_answer`). Validation is the
   * server's (first-valid-wins); a dropped connection surfaces a connection
   * error and leaves the card pending for the reconnect snapshot to
   * re-hydrate.
   */
  sendAskUserAnswer: (answer: Omit<AskUserAnswerFrame, 'type'>) => void
  /**
   * ADR-092: set or clear this session's per-chat Auto-approve modifier
   * (`session_mode_update`). A human-only action — nothing agent-facing
   * calls this. `true` turns Auto ON for this chat even when the
   * global default has it off (the one deliberate loosening
   * exception in this contract); `false` turns it off; `null` clears the
   * modifier and reverts to the global default (chat modifier, else global default). Always
   * acknowledged by a `session_mode_updated` frame — no rejection case.
   */
  sendSessionModeUpdate: (sessionId: string, autoApprove: boolean | null) => void
  /**
   * ADR-092 UX fix: a per-chat Auto-approve choice made in the composer
   * BEFORE this chat has a real, server-known session (a brand-new chat —
   * `session_mode_update` needs a session id the server already knows
   * about, which does not exist until the first message is sent). Storing
   * the choice here lets `AutoApprovePicker` stay usable and show the
   * choice immediately instead of greying out.
   *
   * Consumed by `sendMessage`'s no-active-session branch
   * (`src/store/chat/slices/outbound-lifecycle.ts`): sent as
   * `MessageFrame.auto_approve` on the very message that mints the session,
   * so the server records it (`SessionModeStore`) before the turn is
   * dispatched to the agent loop — the very first turn already runs under
   * the chosen mode, with no follow-up round trip needed. `session_started`
   * (the frame slice's own case) then reflects the same value into the new
   * session's bucket and clears this field. Also cleared by
   * `startNewSession`/`attachToSession` (`src/store/session.ts`, via
   * `registerChatClearPendingAutoApprove`) so a choice made and then
   * abandoned (no message ever sent) does not leak onto a LATER, unrelated
   * new chat.
   */
  pendingAutoApproveChoice: boolean | null
  /** Sets or clears `pendingAutoApproveChoice`. See its doc comment. */
  setPendingAutoApproveChoice: (choice: boolean | null) => void

  // C8: defensively clear in-flight/streaming state for every session bucket.
  // Called when the stream is terminated by something OTHER than a clean done
  // frame (WS close/disconnect, a terminal error frame, an error event). Without
  // this, a turn whose terminal frame is missed would leave isStreaming=true
  // forever — the composer stays disabled and the "thinking" spinner never
  // resolves (the "stuck chat stream" wedge). Marks any still-streaming
  // assistant message as 'done' so AssistantUI stops rendering it as running.
  clearStreamingState: () => void

  handleFrame: (frame: ServerFrame) => void
}

export const finishedTurnIdsBySession: Record<string, string[]> = {}
