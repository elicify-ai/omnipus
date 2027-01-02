// sessions.ts: Sessions, the message union, wire adapters and the session tree

import { maybeDevToast } from '../dev-toast'
import { displayToolResultText } from '@/lib/untrustedToolContent'
import { clearRedirectedTurnMarkers, normalizeTruncationReason, type TruncationReason } from '../truncation'
import type { ZodType } from 'zod'
import type { components } from '@/lib/api/generated/openapi-types'
import { z } from 'zod'
import {
  ClearAllSessionsResponse as ClearAllSessionsResponseSchema,
  // Wire-shape schemas used for raw-to-SPA transform validation:
  Message as WireMessageSchema,
  Session as WireSessionSchema,
  // ADR-057 FR-091/FR-098 (U10, W16e): GET /sessions now returns one named
  // SessionPage envelope ({sessions, next_cursor?, partial_errors?}) instead
  // of the retired two-variant oneOf (bare array | {sessions, partial_errors}).
  SessionPage as WireSessionPageSchema,
  OperationResult as OperationResultSchema,
  SessionDetail as WireSessionDetailSchema,
  PreviewRetryResponse as PreviewRetryResponseSchema,
} from '@/lib/api/generated/schemas'
import type {
  GoalOutcome as WireGoalOutcome,
  Session as WireSessionShape,
  Attachment,
  ClearAllSessionsResponse,
  OperationResult,
  JudgeVerdict,
  Message as WireMessage,
  PreviewRetryResponse,
  ToolCall as WireToolCall,
} from '@/lib/api/generated/openapi-types'
import type { SubagentEndFrame, SubagentMessageFrame, SubagentStartFrame, SubagentStateFrame } from '@/lib/api/generated/asyncapi-types'
import { _recordApiSchemaError, request } from './http'
import { historyProtocolError, historySchemaError, validateHistoryPage, withoutHistoryBody } from './history-validation'
import { carriesHistoryPreviewKey, isMalformedHistoryPreview } from '../historyPreview'
import type { HistoryPosition, SessionHistoryReadOptions, SessionDetailReadOptions, SessionHistoryPage, SessionHistoryEntry, SessionDetail, AvailableSessionDetail, UnavailableSessionDetail } from './history-types'
export type { HistoryPosition, SessionHistoryPageInfo, SessionHistoryMetadata, SessionHistoryEntry, SessionHistoryPage, SessionHistoryQuery, SessionHistoryReadOptions, SessionDetailReadOptions, SessionDetail, AvailableSessionDetail, UnavailableSessionDetail } from './history-types'
import type { UserDeliveryState } from '../userDeliveryState'
import { unionMedia } from '@/store/chat/media-identity'
import type { MediaAttachment } from '@/store/chat/types'

// ── Sessions ──────────────────────────────────────────────────────────────────

export interface Session { // not-wire-format: SPA transformation type produced by rawToSession(). Flattens the nested stats sub-object from the wire RawSession into top-level fields (message_count, total_tokens, total_cost). The wire shape is the generated Session schema; this SPA shape is intentionally different.
  id: string
  agent_id: string
  title: string
  // 'verifier' (ADR-052 FR-036) tags a verifier-role adjudication session
  // (the Judge). Hidden from GET /sessions by default; fetchSessions()'s
  // includeVerifier opt-in surfaces it (UsageScreen's "By session" tab only).
  // 'delegate' (ADR-057 FR-008/W2c) tags a subordinate session minted by a
  // delegation — it always carries a non-empty parent_session_id below.
  // Like 'scheduled'/'main'/'verifier' it is server-minted only.
  // Derived from the generated Session schema (contract-first #8) — 'main'
  // (FR-002, the one standing session for an eligible workspace/agent pair)
  // is a server-minted wire value, so the union is never hand-maintained.
  type: WireSessionShape['type']
  status?: WireSessionShape['status']
  task_id?: string
  workspace_id?: string
  created_at: string
  updated_at: string
  message_count: number
  total_tokens?: number
  total_cost?: number
  // Channel identifier that initiated this session (e.g. "webchat", "telegram").
  // Legacy sessions may omit this field; callers should treat undefined as "webchat".
  channel?: string
  // Multi-agent session fields — present on sessions created with the joined
  // session model. For legacy single-agent sessions these are absent; callers
  // should fall back to [agent_id] when agent_ids is undefined.
  agent_ids?: string[]      // all agents that participated in this session
  active_agent_id?: string  // the agent currently handling this session
  // Computed server-side (FR-028, A2/G-01): true while the heartbeat member
  // whose session_id matches this session's id has heartbeat.enabled = true.
  // When true the SPA pins the session at the top of the panel and hides its
  // delete (trash) button; DELETE /sessions/{id} returns 409 server-side.
  protected?: boolean
  // ADR-057 FR-008/FR-091. The direct parent's session id — present only on
  // a subordinate ('delegate') session. Absent (never empty-string) on a
  // root session. A session whose parent no longer resolves is surfaced by
  // GET /sessions as a ROOT rather than being silently dropped (BDD-106) —
  // so a session with parent_session_id set but not findable in a locally
  // held tree should be treated as "not yet expanded into", never as an
  // error.
  parent_session_id?: string
  // ADR-057 FR-091/FR-097/FR-104. Count of this session's DIRECT children,
  // resolved server-side from the in-memory parent index in O(1) per row.
  // Populated on GET /sessions (default roots-only listing, flat=true
  // listing, and parent_session_id-filtered listing); zero for a session
  // with no children. Not necessarily present on GET /sessions/{id} detail.
  child_count?: number
  // ADR-20260928 MAJ-009/T26 — exact helper-state display, passed through
  // verbatim from the wire Session schema (the 5-value display projection:
  // the server collapses queued/running→working, needs_input→
  // waiting_for_answer, completed→done). Absent for a session with no
  // lifecycle record — the sidebar renders no lifecycle label at all for it.
  // Coarse `status` above NEVER drives this display (a stopped helper has
  // status 'active', lifecycle_state 'stopped').
  lifecycle_state?: WireSessionShape['lifecycle_state']
  // ADR-20260928 MAJ-009 — the durable, lasting stop reason, present only
  // when lifecycle_state is 'stopped'. The stopped sidebar row shows its
  // cause alongside the Stopped label.
  stop_note?: WireSessionShape['stop_note']
  // Wave 1 Sessions. Projected queued/running classification, not a raw
  // lifecycle-record export. Present only when the same loaded lifecycle record's
  // canonical current-boot projection produces lifecycle_state: working:
  // queued for a queued record, running for a running record. Omitted for any
  // other projected display state, including Interrupted after a prior-boot root
  // execution, and when no usable lifecycle record is available.
  // lifecycle_state is authoritative. The Sessions Running filter matches running;
  // queued does not match. A nonmatching parent may remain as hierarchy context.
  execution?: WireSessionShape['execution']
  // How many background shell commands this session itself owns. Omitted when
  // the process table is unavailable (unknown, not zero). Zero means checked
  // and none. Not a roll-up of child sessions.
  background_command_count?: WireSessionShape['background_command_count']
  // FR-047 (C-ATTENTION): the server's read-only main-attention value.
  // Present as true or false on a valid main (including the default Admin
  // main), omitted on every other session — so absence stays absent
  // (unknown), and is never coerced to false here.
  needs_attention?: WireSessionShape['needs_attention']
}

interface _RawSessionInternal { // not-wire-format: SPA-internal adapter that renames nested stats fields before public Session type; the wire shape is validated via WireSessionSchema, this type only models the pre-transform intermediate
  id: string
  agent_id: string
  title: string
  // Derived from the generated Session schema (see the public Session above).
  type?: WireSessionShape['type']
  status?: WireSessionShape['status']
  task_id?: string
  workspace_id?: string
  created_at: string
  updated_at: string
  channel?: string
  agent_ids?: string[]
  active_agent_id?: string
  protected?: boolean
  parent_session_id?: string
  child_count?: number
  // ADR-20260928 MAJ-009 — wire pass-through (see public Session above).
  lifecycle_state?: WireSessionShape['lifecycle_state']
  stop_note?: WireSessionShape['stop_note']
  execution?: WireSessionShape['execution']
  background_command_count?: WireSessionShape['background_command_count']
  needs_attention?: WireSessionShape['needs_attention']
  stats?: {
    tokens_in: number
    tokens_out: number
    tokens_total: number
    cost: number
    tool_calls: number
    message_count: number
  }
}

// Alias for backward-compat within this file (rawToSession signature).
type RawSession = _RawSessionInternal

function rawToSession(raw: RawSession): Session {
  return {
    id: raw.id,
    agent_id: raw.agent_id,
    title: raw.title,
    // Legacy sessions without a type field default to 'chat'
    type: raw.type ?? 'chat',
    status: raw.status,
    task_id: raw.task_id,
    workspace_id: raw.workspace_id,
    created_at: raw.created_at,
    updated_at: raw.updated_at,
    message_count: raw.stats?.message_count ?? 0,
    total_tokens: raw.stats?.tokens_total,
    total_cost: raw.stats?.cost,
    channel: raw.channel,
    agent_ids: raw.agent_ids,
    active_agent_id: raw.active_agent_id,
    // Computed server-side: true while the heartbeat member is enabled (FR-028).
    protected: raw.protected,
    // ADR-057 FR-008/FR-091/FR-097: passed through verbatim — a root session
    // simply never has parent_session_id set (never empty-string per the
    // contract, so no coercion needed), and child_count defaults via the
    // consuming code's own `?? 0`, not here, so "absent" (detail endpoint)
    // and "explicitly zero" (list endpoint) stay distinguishable.
    parent_session_id: raw.parent_session_id,
    child_count: raw.child_count,
    // ADR-20260928 MAJ-009/T26: verbatim wire pass-through — absent stays
    // absent (a session with no lifecycle record shows no lifecycle label).
    lifecycle_state: raw.lifecycle_state,
    stop_note: raw.stop_note,
    // Absent stays absent. Do not coerce a missing execution to a value, and
    // do not turn a missing background count into 0 — unknown is not none.
    execution: raw.execution,
    background_command_count: raw.background_command_count,
    // FR-047: verbatim pass-through — true, false, or absent stays exactly
    // that. A main without the field (or any non-main, which never carries
    // it) must read as unknown downstream, never as a fabricated off.
    needs_attention: raw.needs_attention,
  }
}

// ── Role-discriminated Message union (#3) ─────────────────────────────────────
//
// Each role declares exactly the statuses that are legal for it:
//   user      — 'done' (normal) | 'error' (failed send, retriable via UserMessageRetryButton)
//   assistant — 'streaming' | 'done' | 'error' | 'interrupted'
//   system    — 'done' (informational banners; no error/streaming states)
//
// Using a discriminated union means that `(role:'user', status:'error')` is
// representable AND handled: TypeScript exhausts the union in switch/if blocks
// so adding a new role or status without updating renderers becomes a type error.
//
// Consumers that accept any message use the union alias `Message` (unchanged
// surface area). Narrowing by role gives the role-specific status set.

/**
 * provider-messages spec US-6/FB-1…FB-4 and paging spec D10 PF=A — the one
 * display marker for a provider-fallback note, set ONLY on the `role: 'system'`
 * row for a live `provider_fallback` frame, a `replay_provider_fallback` carrier
 * or a REST `type: provider_fallback` entry. Purely a render-time discriminator
 * (like `goalAckGoalId`/`browserHandoverNoticeId`) so the two system-row
 * renderers draw the grey event line. Never serialized to the wire.
 */
export type ProviderFallbackNoteMarker = { // not-wire-format: SPA display metadata derived from generated fields
  /** The exact §6 one-liner — SPA-assembled from the live frame's models, the saved text verbatim otherwise. */
  message: string
  /** D12 — true when `unavailable_code` is `model_retired`; adds the pick-a-new-model hint line. */
  pickNewModelHint?: boolean
  /** Recorded answering model of a REST-loaded note (generated `Message.model`); absent when unknown. */
  answeredModel?: WireMessage['model']
  /** Recorded unavailable primary of a REST-loaded note (generated `Message.unavailable_model`); absent when unknown. */
  unavailableModel?: WireMessage['unavailable_model']
  /** Notifications spec §7.4: the provider's own words on why the first model failed (live frame `provider_says`). */
  providerSays?: string
}

interface MessageBase { // not-wire-format
  historyPosition?: HistoryPosition
  /**
   * #1452 D2 A2.2: the wire `content_original_size_bytes` — present only when
   * `content` is a read-time display preview of a longer ordinary chat
   * message (the exact UTF-8 size of the full text).
   */
  contentOriginalSizeBytes?: number
  id: string
  session_id?: string
  content: string
  timestamp: string
  tokens?: number
  cost?: number
  /**
   * Authoring agent id (assistant messages). Carried through from the wire
   * `agent_id` so cold-load (REST) transcripts render each message under its
   * true author after a handover — matching the WS-replay path which already
   * populates ChatMessage.agentId from each frame's agent_id.
   */
  agentId?: string
  /**
   * The generated wire correlation id (`Message.client_message_id`,
   * #823 catch-up redesign): present on saved user entries that were
   * persisted with the client-supplied id, forwarded verbatim by
   * rawToMessage. Absent on entries written before the field existed and
   * on non-user entries.
   */
  clientMessageId?: string
  /**
   * Per-turn model record (Phase 1, FR-013). Only populated for assistant
   * messages that have a recorded model on the wire. Legacy turns and
   * non-assistant messages leave this undefined. Empty string is treated
   * the same as undefined at render time (per spec §18 Q6: no placeholder
   * text — just don't show anything when the field is empty).
   */
  model?: string
  /** Generated classifications whose thread visibility is gated by Verbose chat. */
  type?: Extract<WireMessage['type'], 'judge_verdict' | 'context_window_notice' | 'provider_fallback'>
  /**
   * #1452 S11a: a saved source that ends a turn segment although it may look
   * like ordinary text (a recorded `terminal_outcome` sentence or a
   * `turn_canceled` entry). Client-local classification, never sent.
   */
  historyBoundary?: 'turn_canceled' | 'terminal_outcome'
  /** See ProviderFallbackNoteMarker. Set on live, replayed and REST-loaded fallback notes. */
  providerFallbackNote?: ProviderFallbackNoteMarker
  /** The verdict payload when `type === 'judge_verdict'` (wire `Message.verdict`, same shape as the live `JudgeVerdictFrame` push minus the `type`/`session_id` discriminator fields). */
  verdict?: JudgeVerdict
  /** Retained Q33 diagnostic, shared by REST history and live/replayed notice frames. */
  contextWindowNotice?: WireMessage['context_window_notice']
  /**
   * K33 / FR-202: this main-chat entry is group-chat traffic — the room's
   * request to this agent, or this agent's answer into the room. Display and
   * navigation data only (generated `RoomRef`); rendered as a collapsed
   * "From group <name>: …" entry.
   */
  roomRef?: WireMessage['room_ref']
  /**
   * Goal outcome line (founder decision 2026-09-14): set on a `role: 'system'`
   * message that records how a goal ENDED — from the persisted
   * `system_subtype: goal_outcome` transcript entry on a cold REST load
   * (`rawToMessage`), or from the live/replayed `goal_outcome` WS frame
   * (store/chat.ts → `buildGoalOutcomeInsertion`, src/lib/goalOutcome.ts).
   * Renderers show `GoalOutcomeRow` for it, regardless of Verbose chat.
   */
  goalOutcome?: WireGoalOutcome
  /** Immutable helper-event payload; shared by the generated REST/WS shapes. */
  helperEvent?: WireMessage['helper_event']
  /** Notifications spec §7.5 history item 4: a saved system line (generated `Message.system_line`), drawn as this row by SystemMessageRows. */
  systemLine?: WireMessage['system_line']
  /**
   * ADR-087 D2 — set on the last assistant entry of an incomplete turn.
   * Only populated for assistant messages (only role the backend ever
   * stamps this on — `MarkLastEntryTruncated` writes the last assistant
   * transcript entry). Placed on the shared base (rather than only
   * `AssistantMessage`) matching the existing `model`/`verdict` pattern, so
   * the discriminated `Message` union stays trivially narrowable without a
   * role guard at every read site.
   */
  truncated?: boolean
  /**
   * ADR-087 D2/D1 — narrows why `truncated` is true. Drives the muted
   * footer suffix (`getMessageStatusSuffix`, src/lib/truncation.ts):
   * `'cancelled'` renders `(interrupted)`, `'max_output_tokens'` renders
   * `(cut off at the output limit)`. Already legacy-defaulted to
   * `'cancelled'` (ADR-087 D2) by the callers that set this field —
   * `rawToMessage` (cold-load) and the WS replay reducer
   * (`store/chat.ts`'s `case 'replay_message'`) — via
   * `normalizeTruncationReason`.
   */
  truncationReason?: TruncationReason
  /**
   * Turn-correlation id (wire `Message.turn_id`, stamped by the backend on
   * every real assistant entry). Forwarded by rawToMessage so
   * chat.ts's `mergeJudgeVerdictHistory` can anchor a cold-loaded
   * `judge_verdict` entry's thread position to the judged turn's assistant
   * message — the one stable per-turn correlator shared by the REST
   * transcript and the WS-replay path (replay frames carry `turn_id` but
   * no timestamp, so timestamps cannot order a replay-populated bucket;
   * see that action's doc comment).
   */
  turnId?: string
  /**
   * U8 participant label (session-core F15/F17) — who wrote a user-role
   * entry. The generated ChatParticipant shape (wire `Message.participant`),
   * forwarded verbatim by rawToMessage / the replay + user_message reducers:
   * a server-stamped DISPLAY record (kind, plain-text display_name, source
   * platform, agent pair) — never an id or a route, and never present on the
   * web user's own messages (F17: own bubbles carry no label, so its presence
   * is exactly the own-vs-other discriminator the thread renders by). The
   * backend strips control characters before stamping (pkg/agent/
   * participant.go), but this stays PLAIN TEXT at render time — never
   * markdown or HTML.
   */
  participant?: WireMessage['participant']
  /**
   * U8 reply pair (F15/F17) — who a reply went to (wire
   * `Message.reply_to_participant`, camelCase twin per the turnId convention).
   * Server-stamped from the addressing capture, so the model cannot name a
   * recipient. Present only on reply entries (assistant role); renders as the
   * "author → recipient" header.
   */
  replyToParticipant?: WireMessage['reply_to_participant']
  /**
   * U8 reply pair (F15/F17) — the request id a reply answers (wire
   * `Message.reply_to_message_id`). Pairs the reply bubble with the
   * send_message tool call that produced it (whose `reply_to` argument names
   * the same request id) — the pairing the thread uses to hide that chip —
   * and, with replyToParticipant absent, degrades the header to
   * "<author> → reply".
   */
  replyToMessageId?: string
}

export interface UserMessage extends MessageBase { // not-wire-format: SPA-internal user message. Status 'error' means the WS send failed; Retry button re-sends the content.
  role: 'user'
  /** 'done' — delivered to gateway. 'error' — WS send failed; show Retry. */
  status?: 'done' | 'error'
  /**
   * FR-024 (session-core) — the REST adapter (`rawToMessage`) stamps ONLY the
   * terminal 'discarded' value, from the wire
   * `input_disposition.state === 'discarded'` on a cold load: Stop discarded
   * this input before it was delivered, and the bubble must show the same
   * quiet "Not delivered" state the live `message_status` frame drives. The
   * type is nevertheless the FULL deliveryStatus set shared with
   * ChatMessage (src/store/chat/types.ts) - ONE alias in
   * src/lib/userDeliveryState.ts. ChatMessage intersects this
   * interface, so a narrower literal here would collapse the intersection and
   * break every store writer of the transient states ('queued'/'sending'/
   * 'received'/'working'/'failed' — store-only, never produced by the REST
   * path). Ruling S3-02 deleted the two /clear-only settled states
   * ('not-performed'/'unconfirmed'): a refusal is the wire's message_status
   * failed, and a held clear stays queued with no deadline. The union lives in
   * lib/userDeliveryState.ts, the single source.
   */
  deliveryStatus?: UserDeliveryState
  /**
   * The files saved with this message (generated wire `Message.attachments` /
   * `UserMessageFrame.attachments`), forwarded unchanged. The record names a
   * stored path, not an address: the row that draws it derives the address,
   * because only the row knows the chat's workspace.
   */
  attachments?: Attachment[]
  tool_calls?: never
}

export interface AssistantMessage extends MessageBase { // not-wire-format: SPA-internal assistant message. Status diverges from wire ('streaming'/'done' vs wire 'ok'/'error'). tool_calls uses params (not wire parameters). NOT the same as the generated Message schema.
  role: 'assistant'
  /** 'streaming' — turn in progress. 'done' — complete. 'error' — agent error. 'interrupted' — user cancelled. */
  status?: 'streaming' | 'done' | 'error' | 'interrupted'
  tool_calls?: ToolCall[]
  /** Ordinary attachments projected onto this row from the calls on a history page. */
  media?: MediaAttachment[]
  /**
   * A persisted subagent_start/state/message/end source entry (ADR-091
   * D7/I-4), carried as its generated frame. The row itself draws nothing;
   * paged history settles the frame onto the span's start row
   * (store/chat/history-merge.ts::settleHistorySpans), for REST pages and
   * snapshot replay alike.
   */
  historySpanFrame?: HistorySpanFrame
  /**
   * Effort levels FR-058: the answering candidate's effort record (wire
   * `Message.effort` / `ReplayMessageFrame.effort` / live `DoneStats.effort`),
   * forwarded unchanged. The per-turn note is a pure function of it.
   */
  effort?: WireMessage['effort']
  /**
   * Effort levels FR-024/FR-036: the turn's reported thinking-token sum
   * (wire `turn_reasoning_tokens`; live `DoneStats.reasoning_tokens`).
   * Absent = not reported; 0 = reported zero.
   */
  turnReasoningTokens?: number
}

export interface SystemMessage extends MessageBase { // not-wire-format: SPA-internal system/banner message.
  role: 'system'
  /**
   * 'done' for informational banners. B1 (fix round 1): 'error' is the saved
   * completion-error record (a background command's non-zero exit, timeout or
   * stop, saved with Status "error" and delivered live as a replay_error with
   * this entry's id) — the cold REST load must keep that identity so it binds
   * back to the live error row it was delivered as, instead of reloading as a
   * normal completed banner.
   */
  status?: 'done' | 'error'
  tool_calls?: never
}

/** Union of all SPA-internal message shapes. Discriminate on `role`. */ // not-wire-format
export type Message = UserMessage | AssistantMessage | SystemMessage

export type ToolCallMetadata = Pick<WireToolCall, 'started_at' | 'activity_description'> // not-wire-format: SPA projection of optional wire metadata.

/** Copy only present values. A fallback must describe the same call occurrence. */
export function toolCallMetadata(source: ToolCallMetadata, fallback?: ToolCallMetadata): ToolCallMetadata {
  const started_at = source.started_at ?? fallback?.started_at
  const activity_description = source.activity_description ?? fallback?.activity_description
  return {
    ...(started_at !== undefined ? { started_at } : {}),
    ...(activity_description !== undefined ? { activity_description } : {}),
  }
}

/** Fill gaps without changing the winning copy's other fields or identity if unchanged. */
export function retainToolCallMetadata<T extends ToolCallMetadata>(winner: T, fallback?: ToolCallMetadata): T {
  const metadata = toolCallMetadata(winner, fallback)
  return metadata.started_at === winner.started_at && metadata.activity_description === winner.activity_description
    ? winner
    : { ...winner, ...metadata }
}

export interface ToolCall extends ToolCallMetadata { // not-wire-format: SPA-internal tool call shape. Uses 'params' for the input parameters while the wire ToolCall schema uses 'parameters'. The status enum also differs (SPA adds 'running'; wire uses 'pending'/'denied'). This type is intentionally different from the generated ToolCall schema.
  id: string
  tool: string
  params: Record<string, unknown>
  result?: unknown
  status: 'running' | 'success' | 'error' | 'cancelled'
  duration_ms?: number
  error?: string
  /** Ordinary media carried on REST history pages, scoped to this call. */
  media?: MediaAttachment[]
  /**
   * R4 (fix round 2): when this call was loaded from a saved record whose
   * write time is known, that time verbatim (the record's own ISO timestamp
   * — REST: the entry's `timestamp`; socket snapshot: the carrier's
   * `history_origin.timestamp`). The finish-pill anchor reads it. Absent on
   * live calls and on saved records written with a zero time. Never
   * serialized back to the gateway.
   */
  savedAt?: string
  /**
   * R4: true when the call came from ANY saved history record, time known or
   * not — the provenance half of the savedAt pair above, so "saved but the
   * record carries no readable time" (anchored as already expired) stays
   * distinct from "live" (anchored at first observation). Not-wire-format.
   */
  savedFromHistory?: boolean
}

// ── Tool Results ──────────────────────────────────────────────────────────────
//
// Typed shapes for the JSON result payloads emitted by specific tools.
// These are parsed from ToolCall.result (which is `unknown` on the wire) by
// the tool-UI components in src/components/chat/tools/.
//
// Pre-unification result shapes: ServeWorkspaceResult, RunInWorkspaceResult.
// New tool-result code on the agent side emits `WebServeResult` (defined in
// WebServeUI.tsx); the two shapes here remain the iframe prop carriers that
// `WebServeBlock` casts into and that `IframePreview` consumes — so they
// are NOT dead. Replay paths (chat transcripts saved before unification)
// also rely on these shapes when rendering historical sessions.

/**
 * Result shape originally emitted by the legacy `serve_workspace` tool.
 *
 * Used as the static-mode iframe prop carrier on the canonical `web_serve`
 * code path: `WebServeBlock` casts the static-mode result of `web_serve`
 * into this shape and feeds it to `IframePreview` (kind=`'web_serve'`).
 * Also produced by the legacy `serve_workspace` tool in pre-unification
 * chat transcripts so the SPA can render historical sessions.
 *
 * Tool-result authors should produce `WebServeResult`; only this shape is
 * exposed to the iframe layer.
 *
 * `path` is the relative preview path (e.g. `"/preview/<agent>/<token>/"`
 * or the legacy `"/serve/<agent>/<token>/"`).
 * `url` is the absolute URL preserved for transcript replay safety — old
 * transcripts may contain legacy `0.0.0.0` URLs that the SPA rewrites via
 * `rewriteLegacyURL` in `src/lib/preview-url.ts`.
 */
export interface ServeWorkspaceResult { // not-wire-format: parsed from ToolCall.result (typed as unknown on the wire). Not a direct REST or WebSocket response schema — this is a tool-result payload shape that the SPA casts from the opaque result field. See WebServeBlock in chat/tools/.
  /** Relative preview path, e.g. `"/preview/<agent>/<token>/"`. */
  path: string
  /** Absolute URL — preserved for replay safety; may contain legacy hosts. */
  url: string
  /** ISO-8601 token expiry timestamp. */
  expires_at: string
  /**
   * ADR-094 FR-023: per-preview `*.localhost` URL (Mode 1) when minted.
   * Optional — absent on pre-ADR-094 transcripts and Mode-2-only serving.
   */
  isolated_url?: string
}

/**
 * Result shape originally emitted by the legacy `run_in_workspace` tool.
 *
 * Used as the dev-mode iframe prop carrier on the canonical `web_serve`
 * code path: `WebServeBlock` casts the dev-mode result of `web_serve`
 * into this shape and feeds it to `IframePreview` (kind=`'run_in_workspace'`,
 * which is a mode discriminator, not a current tool name). Also produced
 * by the legacy `run_in_workspace` tool in pre-unification chat transcripts.
 *
 * Tool-result authors should produce `WebServeResult`; only this shape is
 * exposed to the iframe layer.
 *
 * `path` is the relative dev preview path (e.g. `"/preview/<agent>/<token>/"`
 * or the legacy `"/dev/<agent>/<token>/"`).
 * `url` is the absolute URL preserved for transcript replay safety.
 * `command` is the command string that was executed.
 * `port` is the local port the dev server is listening on (inside the workspace).
 */
export interface RunInWorkspaceResult { // not-wire-format: parsed from ToolCall.result (typed as unknown on the wire). Not a direct REST or WebSocket response schema — this is a tool-result payload shape that the SPA casts from the opaque result field. See WebServeBlock in chat/tools/.
  /** Relative dev path, e.g. `"/preview/<agent>/<token>/"`. */
  path: string
  /** Absolute URL — preserved for replay safety; may contain legacy hosts. */
  url: string
  /** ISO-8601 token expiry timestamp. */
  expires_at: string
  /** The command string that was executed (e.g. `"npm run dev"`). */
  command: string
  /** Local port the dev server is listening on inside the workspace. */
  port: number
  /**
   * ADR-094 FR-023: per-preview `*.localhost` URL (Mode 1) when minted.
   * Optional — absent on pre-ADR-094 transcripts and Mode-2-only serving.
   */
  isolated_url?: string
}

// ── Wire ToolCall / Message adapters ─────────────────────────────────────────
//
// The wire ToolCall schema uses `parameters` (matching the Go struct tag
// `json:"parameters,omitempty"`). The SPA-internal ToolCall uses `params`.
// These adapter types are NOT new wire-format types — they are aliases over
// the generated Message/ToolCall wire shape used only in the transform layer.
// They carry a `// not-wire-format` marker as adapter aliases per CLAUDE.md #8.

interface RawToolCall extends ToolCallMetadata { // not-wire-format: adapter alias over the generated ToolCall wire schema. Used only in rawToToolCall() to rename `parameters`→`params` before the SPA consumer sees it. The wire name is `parameters` (Go json tag); the SPA-internal name is `params` (ToolCall interface above). Never sent to or received as a standalone type from the gateway.
  id: string
  tool: string
  status: WireToolCall['status']
  duration_ms?: number
  parameters?: Record<string, unknown>
  result?: unknown
  error?: WireToolCall['error']
  media?: WireToolCall['media']
  parent_tool_call_id?: string
}

/**
 * The four task tools whose calls the chat shows as task cards (docs/tasks.md,
 * "What you see in chat"). Defined here so the history reader
 * (rawToToolCall) and the card (components/chat/tools/TaskToolUI.tsx) share
 * one list.
 */
export const TASK_TOOL_NAMES = ['create_task', 'update_task', 'run_task', 'delete_task'] as const
export type TaskToolName = (typeof TASK_TOOL_NAMES)[number]

export function isTaskToolName(name: string): name is TaskToolName {
  return (TASK_TOOL_NAMES as readonly string[]).includes(name)
}

interface RawMessage { // not-wire-format: adapter alias over the generated Message wire schema. Used only in rawToMessage() to delegate ToolCall transformation. The wire `status` enum values differ from the SPA's ('ok'|'error'|'interrupted' vs 'streaming'|'done'|'error'|'interrupted'). Never sent to or received as a standalone type from the gateway.
  id: string
  type?: WireMessage['type']
  context_window_notice?: WireMessage['context_window_notice']
  /** PF=A: recorded facts of a `type: provider_fallback` note (generated Message fields). */
  unavailable_model?: WireMessage['unavailable_model']
  unavailable_code?: WireMessage['unavailable_code']
  /** #1452 S11a: a turn's distinct terminal outcome sentence (generated Message field). */
  terminal_outcome?: WireMessage['terminal_outcome']
  role?: 'user' | 'assistant' | 'system'
  content?: string
  /** #1452 D2: present only when `content` is a display preview (generated Message field). */
  content_original_size_bytes?: WireMessage['content_original_size_bytes']
  summary?: string
  timestamp: string
  /** Generated wire correlation id (`Message.client_message_id`) — present on saved user entries. */
  client_message_id?: string
  /** K33: the generated group-chat reference (`Message.room_ref`). */
  room_ref?: WireMessage['room_ref']
  /**
   * FR-024 (session-core) — read-only record that this user input was
   * DISCARDED by Stop before it was delivered into the agent's model input.
   * Present on discarded entries only; absent on every delivered message
   * (contracts/components/schemas/Message.yaml `input_disposition`).
   */
  input_disposition?: WireMessage['input_disposition']
  tokens?: number
  cost?: number
  status?: 'ok' | 'error' | 'interrupted'
  attachments?: Attachment[]
  tool_calls?: RawToolCall[]
  agent_id: string
  messages_compacted?: number
  /**
   * Per-turn model record (Phase 1, FR-013). Forwarded to AssistantMessage
   * so the UI can render which model produced each assistant turn. Absent
   * on legacy turns; legacy turns must NOT show any model info (no
   * placeholder text per spec §18 Q6).
   */
  model?: string
  /**
   * ADR-087 D2 — set on the last assistant entry when it is incomplete. See
   * `truncation_reason` for why. Forwarded to AssistantMessage/ChatMessage
   * so a cold-loaded transcript renders the same cut-off notice a live or
   * replayed turn would (rawToMessage below applies the legacy-default rule
   * via `normalizeTruncationReason`).
   */
  truncated?: boolean
  /**
   * ADR-087 D2 — narrows why `truncated` is true. Absent on a
   * `truncated: true` entry means `'cancelled'` (every entry written before
   * this field existed predates it and was always a cancel).
   */
  truncation_reason?: TruncationReason
  /** Effort levels FR-058: the answering candidate's stored effort record. */
  effort?: WireMessage['effort']
  /** Effort levels FR-036: the turn's stored thinking-token snapshot (absent = not reported). */
  turn_reasoning_tokens?: WireMessage['turn_reasoning_tokens']
  /**
   * Goal outcome line — present on a `type: system, system_subtype:
   * goal_outcome` entry (contracts/components/schemas/GoalOutcome.yaml).
   * Forwarded by rawToMessage so a reloaded thread shows how a goal ended.
   */
  goal_outcome?: WireGoalOutcome
  system_subtype?: WireMessage['system_subtype']
  helper_event?: WireMessage['helper_event']
  system_line?: WireMessage['system_line']
  subagent_start?: WireMessage['subagent_start']
  subagent_state?: WireMessage['subagent_state']
  subagent_message?: WireMessage['subagent_message']
  subagent_end?: WireMessage['subagent_end']
  /**
   * Judge verdict payload — present on a `type: judge_verdict, role: system`
   * entry (contracts/components/schemas/JudgeVerdict.yaml, wire
   * `Message.verdict`). Forwarded by rawToMessage so a cold-loaded (REST)
   * transcript can render `JudgeVerdictThreadCard`, gated by
   * `shouldRenderJudgeVerdictInThread` (toolVisibility.ts) — ADR-049
   * D2/D4/SD-C10. See rawToMessage's own comment on this field for why REST
   * is currently the only carrier that can populate the card.
   */
  verdict?: JudgeVerdict
  /**
   * Turn-correlation id (wire `Message.turn_id`) — see MessageBase.turnId.
   */
  turn_id?: string
  /**
   * U8 participant label (session-core F15/F17) — wire `Message.participant`,
   * present on server-written user-role entries only. See
   * MessageBase.participant for the display-record contract.
   */
  participant?: WireMessage['participant']
  /**
   * U8 reply pair — wire `Message.reply_to_participant`, present on reply
   * entries only. See MessageBase.replyToParticipant.
   */
  reply_to_participant?: WireMessage['reply_to_participant']
  /**
   * U8 reply pair — wire `Message.reply_to_message_id`, the request id the
   * reply answers. See MessageBase.replyToMessageId.
   */
  reply_to_message_id?: string
}

function rawToToolCall(raw: RawToolCall): ToolCall {
  // Map wire status → SPA status.
  // Wire values: the generated ToolCall status enum (contracts ToolCall.yaml).
  // SPA values:  'running' | 'success' | 'error' | 'cancelled'
  //
  // 'interrupted' → 'error': the call never finished (a restart cut it off,
  //   or a delegate's parent stopped mid-flight); it must never reload as a
  //   spinner. 'error' is what the snapshot/replay carrier already shows for
  //   it (pkg/gateway/replay.go::toolCallResultStatus), so both carriers agree.
  // 'pending' → 'running': the SPA uses 'running' for in-progress calls; in a
  //   completed transcript 'pending' should never occur, but we map it safely.
  // 'denied'  → 'cancelled': the tool call was rejected by policy — the SPA
  //   has no 'denied' state, so 'cancelled' is the closest accurate status.
  //   Except a task tool (#2084 F1-04): a refused task call shows the denial
  //   alert with the saved reason, the same live and on every reopen
  //   (docs/tasks.md, "What you see in chat"). The replay carrier already
  //   sends a denied call as 'error' with the reason as its result
  //   (pkg/gateway/replay.go::toolCallResultStatus), so 'error' keeps both
  //   carriers in agreement for the task card.
  let status: ToolCall['status']
  switch (raw.status) {
    case 'success':
    case 'error':
    case 'running':
    case 'cancelled':
      status = raw.status
      break
    case 'denied':
      status = isTaskToolName(raw.tool) ? 'error' : 'cancelled'
      break
    case 'interrupted':
      status = 'error'
      break
    // 'parked' → 'running' (same arm as 'pending'): the call (AskUserQuestion)
    // is waiting for the user's answer, not finished, so it is not a result and
    // must not show as Failed. Behaviour unchanged (#1229).
    case 'pending':
    case 'parked':
    default:
      status = 'running'
      break
  }
  return {
    id: raw.id,
    tool: raw.tool,
    status,
    params: raw.parameters ?? {},
    ...toolCallMetadata(raw),
    result: raw.result,
    duration_ms: raw.duration_ms,
    error: typeof raw.error === 'string' ? displayToolResultText(raw.error) : raw.error,
    ...(raw.media?.length ? { media: raw.media.map(part => ({
      type: part.type,
      url: part.url,
      filename: part.filename,
      contentType: part.content_type,
      ...(part.caption !== undefined ? { caption: part.caption } : {}),
      ...(part.library_ref ? { libraryRef: part.library_ref } : {}),
      ...(part.page_number !== undefined ? { pageNumber: part.page_number } : {}),
      // Match the live/replay identity: screenshots and sent files have no call ID.
      ...(raw.tool === 'create_image' ? { toolCallId: raw.id } : {}),
    })) } : {}),
  }
}

/** Persisted subagent_* lifecycle frames a history entry can carry. */ // not-wire-format: union of generated frame types, no new wire shape
export type HistorySpanFrame = SubagentStartFrame | SubagentStateFrame | SubagentMessageFrame | SubagentEndFrame

/** The generated frame a persisted subagent_* source entry carries, matched on its stamped subtype. */
function historySpanFrameOf(raw: RawMessage): HistorySpanFrame | undefined {
  switch (raw.system_subtype) {
    case 'subagent_start': return raw.subagent_start
    case 'subagent_state': return raw.subagent_state
    case 'subagent_message': return raw.subagent_message
    case 'subagent_end': return raw.subagent_end
    default: return undefined
  }
}

/** A persisted sub-agent lifecycle entry is a silent source row, exactly like
 * the socket's staged row for the same position; paged history settles its
 * frame onto the span's start row. */
function spanSourceMessage(raw: RawMessage): AssistantMessage | undefined {
  const spanFrame = historySpanFrameOf(raw)
  if (!spanFrame) return undefined
  return {
    id: raw.id, session_id: undefined, role: 'assistant', content: '', timestamp: raw.timestamp,
    agentId: raw.agent_id || undefined, status: 'done', historySpanFrame: spanFrame,
  }
}

function rawToMessage(raw: RawMessage): Message {
  if (raw.type === 'context_window_notice') {
    return {
      id: raw.id,
      session_id: undefined,
      role: 'system',
      type: raw.type,
      content: raw.context_window_notice?.message ?? raw.content ?? raw.summary ?? '',
      timestamp: raw.timestamp,
      status: 'done',
      agentId: raw.agent_id,
      turnId: raw.turn_id,
      contextWindowNotice: raw.context_window_notice,
    } satisfies SystemMessage
  }
  const spanRow = spanSourceMessage(raw)
  if (spanRow) return spanRow
  if (raw.type === 'provider_fallback') {
    // Paging spec D10 PF=A / seams Q4: a saved provider-fallback note is a
    // completed system information row carrying the existing display marker,
    // its text verbatim. The hint flag only for a recorded model_retired code;
    // facts the archive did not record stay absent (unknown), never invented.
    const content = raw.content ?? ''
    return {
      id: raw.id,
      session_id: undefined,
      role: 'system',
      type: raw.type,
      content,
      timestamp: raw.timestamp,
      status: 'done',
      agentId: raw.agent_id || undefined,
      turnId: raw.turn_id,
      providerFallbackNote: {
        message: content,
        ...(raw.unavailable_code === 'model_retired' ? { pickNewModelHint: true } : {}),
        ...(raw.model ? { answeredModel: raw.model } : {}),
        ...(raw.unavailable_model ? { unavailableModel: raw.unavailable_model } : {}),
      },
    } satisfies SystemMessage
  }
  const role = raw.role ?? 'assistant'
  const baseStatus = raw.status === 'ok' ? ('done' as const) : raw.status
  // #1452 S11a: a cancellation entry or a turn's terminal outcome ends the
  // turn segment; nothing else in the normalized row says so.
  const boundary = raw.type === 'turn_canceled' ? { historyBoundary: 'turn_canceled' as const }
    : raw.terminal_outcome === true ? { historyBoundary: 'terminal_outcome' as const } : {}
  // #3: construct the correct discriminated variant based on role.
  // Tool calls only appear on assistant messages per the wire schema, so the
  // cast here is correct and the compiler accepts it once role is narrowed.
  if (role === 'user') {
    return {
      id: raw.id,
      session_id: undefined,
      role: 'user',
      content: raw.content ?? raw.summary ?? '',
      timestamp: raw.timestamp,
      tokens: raw.tokens,
      cost: raw.cost,
      agentId: raw.agent_id || undefined,
      // The generated wire correlation id (`Message.client_message_id`,
      // present on saved user entries): lets client-side reconcilers match a
      // server row to the optimistic bubble that was sent under that id
      // (the /clear transcript re-read's merge does exactly that).
      clientMessageId: raw.client_message_id,
      status: (baseStatus === 'done' || baseStatus === 'error') ? baseStatus : 'done',
      // FR-024 — the wire `input_disposition` (present on discarded user
      // inputs only) maps onto the same quiet deliveryStatus the live
      // `message_status` frame stamps, so a reloaded thread shows the
      // identical "Not delivered" status — never an error. The message text
      // is kept (the archived bytes are preserved, BDD-07.3); an absent or
      // unknown disposition leaves the field undefined and today's rendering
      // unchanged.
      ...(raw.input_disposition?.state === 'discarded' ? { deliveryStatus: 'discarded' as const } : {}),
      // The saved files of a sent message. Without them a reloaded message
      // shows its text only, although it was sent with a picture or a file.
      ...(raw.attachments?.length ? { attachments: raw.attachments } : {}),
      // U8/F15/F17 — the server-stamped participant display record. Present
      // on server-written entries only (channel participants, peer requests):
      // the web user's own rows carry none, which is what keeps them
      // label-free, right-side bubbles. Forwarded verbatim — plain text is
      // the renderer's contract, never parsed as markup.
      ...(raw.participant ? { participant: raw.participant } : {}),
      ...(raw.room_ref ? { roomRef: raw.room_ref } : {}),
      ...(raw.content_original_size_bytes !== undefined ? { contentOriginalSizeBytes: raw.content_original_size_bytes } : {}),
      ...boundary,
    } satisfies UserMessage
  }
  if (role === 'system') {
    return {
      id: raw.id,
      session_id: undefined,
      role: 'system',
      content: raw.content ?? raw.summary ?? '',
      timestamp: raw.timestamp,
      tokens: raw.tokens,
      cost: raw.cost,
      agentId: raw.agent_id || undefined,
      // B1 (fix round 1): keep the wire's error status — a completion saved
      // with Status "error" must reload with that identity (it binds to the
      // live replay_error row carrying this entry id) instead of silently
      // becoming a completed banner. 'ok' stays 'done' as before.
      status: raw.status === 'error' ? 'error' : 'done',
      ...(raw.turn_id ? { turnId: raw.turn_id } : {}),
      ...(raw.goal_outcome ? { goalOutcome: raw.goal_outcome } : {}),
      // Parent-wake rows are discriminated by the stored subtype, never by
      // their sentence. Cold history has no live-announcement cue.
      ...(raw.system_subtype === 'helper_event' && raw.helper_event
        ? { helperEvent: raw.helper_event, content: raw.helper_event.text }
        : {}),
      // Notifications spec §7.5: the saved system line; this row (id = line_id) draws it in the message list.
      ...(raw.system_subtype === 'system_line' && raw.system_line ? { systemLine: raw.system_line } : {}),
      // ADR-049 D2/D4/SD-C10: a persisted `type: judge_verdict` entry cold-
      // loaded via REST must carry `type`/`verdict` through so ChatScreen's
      // `msg.type === 'judge_verdict'` branch can render
      // JudgeVerdictThreadCard. Before this fix `raw.type`/`raw.verdict`
      // were silently dropped here, so the card never appeared even when
      // Verbose chat was on. Live-thread-card fix (2026-09-14): the
      // live/replayed `judge_verdict` WS frame (store/chat.ts's `case
      // 'judge_verdict'`) now ALSO carries `session_id` for scope=task/
      // scope=goal (JudgeVerdictFrame.yaml) and inserts the same card
      // directly (src/lib/judgeVerdictThread.ts), keyed by this entry's own
      // id — so this REST path is no longer the only carrier; it remains
      // the fallback for scope=plan (no session_id) and for a cold-only
      // load with no live WS connection.
      ...(raw.type === 'judge_verdict' && raw.verdict ? { type: 'judge_verdict' as const, verdict: raw.verdict } : {}),
      ...boundary,
    } satisfies SystemMessage
  }
  // role === 'assistant' (default)
  // Per-turn model record (FR-013). Forwarded to AssistantMessage so the
  // UI can render which model produced each assistant turn. The wire
  // field is optional — legacy turns lack it; those must NOT show a
  // placeholder (spec §18 Q6). Empty string is normalized to undefined
  // here so the renderer's `if (model) ` check covers both cases.
  const rawModel = raw.model?.trim()
  const modelField = rawModel && rawModel.length > 0 ? rawModel : undefined
  // ADR-087 D2 — cold-load (REST) truncation plumbing, layer 3 of the SPA's
  // six-layer path (§7.2). `normalizeTruncationReason` applies the legacy
  // default (absent reason on a truncated entry means 'cancelled') so the
  // cold-load and WS-replay paths (store/chat.ts's `case 'replay_message'`)
  // derive the same value from the same rule.
  const truncationReason = normalizeTruncationReason(raw.truncated, raw.truncation_reason)
  // Each call keeps its own saved time, even if its row is folded into another.
  const toolCalls = raw.tool_calls?.map((call) => ({
    ...rawToToolCall(call),
    savedFromHistory: true,
    ...(raw.timestamp ? { savedAt: raw.timestamp } : {}),
  }))
  const media = toolCalls?.some(call => call.media?.length)
    ? unionMedia(toolCalls.flatMap(call => call.media ?? []))
    : undefined
  return {
    id: raw.id,
    session_id: undefined,
    role: 'assistant',
    content: raw.content ?? raw.summary ?? '',
    timestamp: raw.timestamp,
    tokens: raw.tokens,
    cost: raw.cost,
    // Carry the per-message authoring agent so a reloaded handover transcript
    // renders each assistant turn under its true author (not the active agent).
    agentId: raw.agent_id || undefined,
    // Wire status is 'ok'→'done' | 'error' | 'interrupted'. 'streaming' is SPA-only
    // (never on persisted wire messages) so this branch guards for undefined only.
    status: (baseStatus === 'done' || baseStatus === 'error' || baseStatus === 'interrupted') ? baseStatus : 'done',
    tool_calls: toolCalls,
    ...(media?.length ? { media } : {}),
    ...(raw.content_original_size_bytes !== undefined ? { contentOriginalSizeBytes: raw.content_original_size_bytes } : {}),
    ...(raw.turn_id ? { turnId: raw.turn_id } : {}),
    ...(modelField ? { model: modelField } : {}),
    ...(raw.truncated ? { truncated: true as const, truncationReason } : {}),
    // U8/F15/F17 — the reply pair: who the answer went to (server-held
    // capture, never model input) and the request id it answers (the chip
    // pairing key). Forwarded verbatim; absent on every non-reply entry.
    ...(raw.reply_to_message_id ? { replyToMessageId: raw.reply_to_message_id } : {}),
    ...(raw.reply_to_participant ? { replyToParticipant: raw.reply_to_participant } : {}),
    ...(raw.room_ref ? { roomRef: raw.room_ref } : {}),
    // Effort levels FR-058 / FR-036: the stored record and thinking snapshot, unchanged.
    ...(raw.effort ? { effort: raw.effort } : {}),
    ...(raw.turn_reasoning_tokens !== undefined ? { turnReasoningTokens: raw.turn_reasoning_tokens } : {}),
    ...boundary,
  } satisfies AssistantMessage
}

// The 3rd-arg opts object is opt-in and additive only — every existing
// zero/one/two-arg call site (Sidebar, SearchModal) is byte-for-byte
// unaffected and keeps excluding verifier sessions (and getting the default
// roots-only page) by construction, since `opts` is simply undefined.
//
// ADR-057 US-19/FR-091/FR-092/FR-104 (W16d/W16h): grew four more fields —
//   - parentSessionId: GET /sessions?parent_session_id=<id> — that node's
//     DIRECT children only, a page at a time, instead of roots. Mutually
//     exclusive with `flat` (server 400s if both are supplied).
//   - flat: GET /sessions?flat=true — every session (roots AND
//     subordinates) as one flat paged list, child_count still populated.
//     UsageScreen's "By session" tab passes this so delegated children's
//     spend stays auditable (FR-104) instead of silently disappearing
//     under the default roots-only listing.
//   - limit / offset: ADR-057 FR-092/FR-098 paging. Omitted uses the
//     server's default page size / first page.
// includeVerifier maps 1:1 to the generated `include_verifier` query param
// (contracts/openapi.yaml `listSessions`, ADR-052 FR-036): omitted/false
// excludes type:"verifier" sessions from the response; true opts them in.
// UsageScreen's "By session" tab is the one caller that passes true, so
// verifier LLM spend is auditable per-session there (SC-014), not just in
// the unfiltered token-stats aggregate.
export interface FetchSessionsOptions { // not-wire-format: client-side call-options bag for fetchSessionPage/fetchSessions; each field but `signal` becomes an individual query-string param on the request, never a serialized JSON object sent or received over the wire
  includeVerifier?: boolean
  /** ADR-057 FR-091/US-19: direct children of this session id, paged. */
  parentSessionId?: string
  /** ADR-057 FR-104: every session (roots + subordinates), flat, paged. */
  flat?: boolean
  /** ADR-057 FR-092: page size. Server default applies when omitted. */
  limit?: number
  /** ADR-057 FR-098: offset into the recency-ordered sequence, or a prior next_cursor's value. */
  offset?: number
  /** Ends the request, and in fetchSessions the whole walk: no further page is asked for. */
  signal?: AbortSignal
}

// ADR-057 FR-091/FR-098 (W16d): the paged envelope GET /sessions now always
// returns — SPA-shaped (Session[], not RawSession[]) so callers never see
// the wire's nested `stats`. This is the seam U24 consumes to drive the
// sidebar/search session tree's "load next page" and "expand this node"
// requests (cross-unit request, spec line ~1033) — fetchSessions() below
// remains the simple array-returning convenience wrapper for callers that
// don't need cursoring (Sidebar, SearchModal, UsageScreen all use that).
export interface SessionListPage { // not-wire-format: SPA-internal paged envelope produced by fetchSessionPage() from the wire SessionPage; sessions is post-mapped Session[] (not RawSession[]) and fields are camelCase (nextCursor/partialErrors) vs the wire's next_cursor/partial_errors
  sessions: Session[]
  /** Present unless this is the last page. Opaque — pass back as `offset`. */
  nextCursor?: string
  /** Sanitized per-store failure tokens from a partial legacy-store merge (FR-098). */
  partialErrors?: string[]
}

export async function fetchSessionPage(
  agentId?: string,
  type?: Session['type'],
  opts?: FetchSessionsOptions,
): Promise<SessionListPage> {
  const params: Record<string, string> = {}
  if (agentId) params.agent_id = agentId
  if (type) params.type = type
  if (opts?.includeVerifier) params.include_verifier = 'true'
  if (opts?.parentSessionId) params.parent_session_id = opts.parentSessionId
  if (opts?.flat) params.flat = 'true'
  if (opts?.limit !== undefined) params.limit = String(opts.limit)
  if (opts?.offset !== undefined) params.offset = String(opts.offset)
  const qs = Object.keys(params).length > 0 ? '?' + new URLSearchParams(params).toString() : ''
  // ADR-057 FR-091/grill2 M2-10: the historic two-variant oneOf (a bare
  // Session array, or {sessions, partial_errors}) is retired — the wire now
  // always returns one named SessionPage envelope
  // ({sessions, next_cursor?, partial_errors?}), validated against U10's
  // generated schema rather than a hand-rolled union.
  const resp = await request<{ sessions: RawSession[]; next_cursor?: string; partial_errors?: string[] }>(
    `/sessions${qs}`,
    opts?.signal ? { signal: opts.signal } : undefined,
    WireSessionPageSchema as ZodType<{ sessions: RawSession[]; next_cursor?: string; partial_errors?: string[] }>,
  )
  // A non-empty `partial_errors` means one or more agents failed to list
  // their sessions — `resp.sessions` is a real but INCOMPLETE enumeration,
  // not a full one. Silently returning it made a partial listing read as
  // complete everywhere fetchSessions is consulted (worst on UsageScreen's
  // spend-audit tab, which sums sessions to report cost/usage). Surface it
  // the same way a schema mismatch does (console.warn + dev toast) rather
  // than dropping it on the floor.
  if (resp.partial_errors && resp.partial_errors.length > 0) {
    console.warn('[api] GET /sessions returned partial_errors — the list is incomplete:', resp.partial_errors)
    void maybeDevToast(
      `[api] Session list incomplete: ${resp.partial_errors.length} agent(s) failed to enumerate`,
      'GET:/sessions:partial_errors',
    )
  }
  return {
    sessions: resp.sessions.map(rawToSession),
    nextCursor: resp.next_cursor,
    partialErrors: resp.partial_errors,
  }
}

// ADR-057 FR-091/FR-098 (post-review fix): GET /sessions is paginated
// server-side (default limit 50, pkg/gateway/rest.go's
// u18DefaultSessionPageLimit) — a single fetchSessionPage() call is no longer
// "every session". fetchSessions() is the "give me the COMPLETE set"
// convenience wrapper its three production callers (Sidebar's workspace
// accordion, SearchModal's cross-workspace search, UsageScreen's spend
// audit) have always relied on since before pagination existed — none of
// them implement their own paging loop, and two of them (SearchModal's find
// results, UsageScreen's cost totals) actively regress into silent data loss
// if handed only page 1. So this wrapper exhausts every page via
// `next_cursor` (a numeric offset, re-sent as the next `offset`) before
// returning, rather than reproducing the truncation one layer up.
// fetchSessionPage() remains the single-page primitive for callers that DO
// want to control paging themselves — SessionTree.tsx's useSessionForest
// fetches one node's children a page at a time by design (BDD-103).
// Coverage rides on the array itself so existing callers (Sidebar, Usage,
// session restore, pagination tests) keep using .map/.find/.length. The
// Sessions view reads partialErrors/incomplete and must not treat a partial
// list as proof that a parent is missing.
export interface SessionFetchCoverage { // not-wire-format: client-only flags derived while walking SessionPage cursors; not a wire object
  /** Sanitized per-store failure tokens gathered across every page. Empty when none reported any. */
  partialErrors: string[]
  /** True when any page reported partial_errors, or the max-page walk aborted. */
  incomplete: boolean
}

export type SessionListResult = Session[] & SessionFetchCoverage

export function readSessionFetchCoverage(sessions: readonly Session[] | undefined): SessionFetchCoverage {
  if (!sessions) return { partialErrors: [], incomplete: false }
  const extra = sessions as Partial<SessionFetchCoverage>
  return {
    partialErrors: Array.isArray(extra.partialErrors) ? extra.partialErrors : [],
    incomplete: extra.incomplete === true,
  }
}

function finishSessionFetch(sessions: Session[], partialErrors: string[], incomplete: boolean): SessionListResult {
  const result = sessions as SessionListResult
  result.partialErrors = partialErrors
  result.incomplete = incomplete
  return result
}

export async function fetchSessions(
  agentId?: string,
  type?: Session['type'],
  opts?: FetchSessionsOptions,
): Promise<Session[]> {
  const sessions: Session[] = []
  const partialErrors: string[] = []
  let incomplete = false
  let offset = opts?.offset
  // Safety valve, not a normal exit: the server's own default page size is
  // 50, so 1000 pages is at least 50,000 sessions — far past any real install. If a
  // buggy/malicious server never stops returning next_cursor, this stops the
  // tab from fetch-looping forever instead of quietly capping the result
  // (callers must not mistake "we gave up" for "here is the complete set").
  const MAX_PAGES = 1000
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = await fetchSessionPage(agentId, type, { ...opts, offset })
    sessions.push(...page.sessions)
    if (page.partialErrors && page.partialErrors.length > 0) {
      incomplete = true
      for (const token of page.partialErrors) {
        if (!partialErrors.includes(token)) partialErrors.push(token)
      }
    }
    if (!page.nextCursor) return finishSessionFetch(sessions, partialErrors, incomplete)
    opts?.signal?.throwIfAborted()
    offset = Number(page.nextCursor)
  }
  incomplete = true
  console.warn(`[api] fetchSessions: aborted after ${MAX_PAGES} pages — server kept returning next_cursor; result is INCOMPLETE`)
  void maybeDevToast(
    `[api] Session list exceeded ${MAX_PAGES} pages — showing a partial set`,
    'GET:/sessions:max-pages',
  )
  return finishSessionFetch(sessions, partialErrors, incomplete)
}

// ── Session tree assembly (ADR-057 US-19/FR-091/FR-097, W16d) ─────────────────
//
// GET /sessions never returns a whole forest — it pages over roots (or one
// node's direct children via parentSessionId, or a flat list under
// flat=true). The client assembles the tree incrementally as the user
// expands nodes; these are the pure, exported primitives U24 (sidebar tree,
// search tree — cross-unit request, spec line ~1033) builds that UI on top
// of. All three are immutable (return a new tree) so they drop directly
// into React/Zustand state without extra cloning at the call site.

export interface SessionTreeNode { // not-wire-format: SPA-internal tree node assembled client-side from paged GET /sessions responses; childrenLoaded is a UI-only fetch-state flag with no wire counterpart, never sent to or received from the gateway
  session: Session
  children: SessionTreeNode[]
  /**
   * True once this node's children have actually been fetched (vs merely
   * known about via child_count). A leaf (child_count === 0) starts
   * "loaded" with an empty array — there is nothing to fetch.
   */
  childrenLoaded: boolean
}

/** Wraps a flat page of sessions (roots, or any page) as top-level tree nodes with no children fetched yet. */
export function buildSessionTree(sessions: Session[]): SessionTreeNode[] {
  return sessions.map((session) => ({
    session,
    children: [],
    childrenLoaded: (session.child_count ?? 0) === 0,
  }))
}

/**
 * Finds the node for `sessionId` anywhere in the tree (any depth), or
 * undefined if it is not present — e.g. a session known only by id from a
 * search hit before its ancestor chain has been fetched.
 */
export function findSessionNode(tree: SessionTreeNode[], sessionId: string): SessionTreeNode | undefined {
  for (const node of tree) {
    if (node.session.id === sessionId) return node
    const found = findSessionNode(node.children, sessionId)
    if (found) return found
  }
  return undefined
}

/**
 * Returns a NEW tree with `children` attached under the node whose session
 * id is `parentId`, at whatever depth it is found (US-19 AS-3: a depth-3
 * tree expands one level at a time, each expansion touching only that
 * node). If `parentId` is not present anywhere in the tree, the tree is
 * returned unchanged — callers should have inserted that node (e.g. via
 * buildSessionTree for a freshly-expanded root, or insertOrphanSessionAsRoot
 * for BDD-106's orphan case) before attaching its children.
 */
export function attachSessionChildren(
  tree: SessionTreeNode[],
  parentId: string,
  children: Session[],
): SessionTreeNode[] {
  return tree.map((node) => {
    if (node.session.id === parentId) {
      return { ...node, children: buildSessionTree(children), childrenLoaded: true }
    }
    if (node.children.length > 0) {
      const updatedChildren = attachSessionChildren(node.children, parentId, children)
      if (updatedChildren !== node.children) {
        return { ...node, children: updatedChildren }
      }
    }
    return node
  })
}

/**
 * BDD-106: a session whose parent_session_id names a session that no longer
 * resolves is shown as a root-level row rather than silently dropped — "a
 * session that exists and is not reachable in the tree is the R-7 shape
 * again". The default roots-only listing already satisfies this for the
 * common case server-side (FR-091 returns such a session AS a root, so it
 * simply appears in the normal root page). This helper covers the narrower
 * client-side case: a session encountered as somebody's declared child (or
 * a search hit) whose own id is not yet present anywhere in the local tree
 * — it is appended as a new root rather than discarded. A no-op if the
 * session is already present anywhere in the tree.
 */
export function insertOrphanSessionAsRoot(tree: SessionTreeNode[], orphan: Session): SessionTreeNode[] {
  if (findSessionNode(tree, orphan.id)) return tree
  return [...tree, ...buildSessionTree([orphan])]
}

// ── Per-item message-list resilience (Issue 3 / library-uat HIGH) ────────────
//
// GET /sessions/{id}/messages, and the `messages` array nested inside
// GET /sessions/{id} (SessionDetail), are LIST responses. Before this fix
// both validated the ENTIRE array against z.array(WireMessageSchema) in one
// shot: a single malformed entry (e.g. a future/unknown EntryType, or — the
// case reproduced live by all three UAT testers — an attachment `type`
// value outside the Attachment enum) rejected the whole array, so one bad
// historical row made the ENTIRE session appear unrecoverably empty
// ("Could not load messages." + a Retry that can never succeed, since the
// same bad row comes back every time).
//
// Per CLAUDE.md hard-constraint #8, the SPA edge validates every incoming
// payload and on failure should drop + counter + dev-mode toast, with NO
// prod crash. That machinery already existed (_recordApiSchemaError below)
// but this call site still threw the whole batch. Fixed here by validating
// each element independently: keep the valid ones, and count + surface the
// invalid ones through the EXISTING _recordApiSchemaError path (no parallel
// counter — see fetchSkills/fetchCommands below for an older, simpler
// per-item pattern that predates _recordApiSchemaError and does NOT feed
// the shared counter; this one deliberately does).
//
// Scoping note: this degrade-per-item treatment applies ONLY to the
// `messages` LIST. The `session` object nested alongside it in
// SessionDetail is a single-object response and still fails loudly via the
// normal request()/ApiSchemaError path (see fetchSessionDetail below) —
// blanket-suppressing single-object validation failures would hide real
// contract drift instead of exposing it.
//
// Judgment call — placeholder vs. silent drop: a dropped item is replaced
// with a minimal placeholder SystemMessage ("This message could not be
// displayed") rather than vanishing without a trace. Silently omitting the
// row is itself a mild silent failure: message counts and scrollback shift
// with no visible signal, and a user/support conversation about "where did
// my upload go" becomes undebuggable. A visible placeholder costs a little
// transcript noise but tells the truth — something was here and couldn't
// be rendered — while the rest of the conversation still loads normally.

function placeholderMessage(raw: unknown, position: string): SystemMessage {
  const obj = (raw !== null && typeof raw === 'object') ? raw as Record<string, unknown> : {}
  const id = typeof obj.id === 'string' && obj.id.length > 0 ? obj.id : `unrenderable-${position}`
  const timestamp = typeof obj.timestamp === 'string' && obj.timestamp.length > 0
    ? obj.timestamp
    : '1970-01-01T00:00:00Z'
  return {
    id,
    session_id: undefined,
    role: 'system',
    content: 'This message could not be displayed.',
    timestamp,
    status: 'done',
  }
}

// Validates each element of a raw message-list body against the wire
// Message schema. Valid entries are transformed via rawToMessage(); invalid
// entries are counted through _recordApiSchemaError (endpoint + that item's
// own issue list) and replaced with placeholderMessage() so the list length
// and ordering the user sees still matches what the server actually holds.
// A single rate-limited dev toast summarises the drop (maybeDevToast is
// throttled per key, so a burst of bad items in one response doesn't spam
// the UI); production gets the existing _recordApiSchemaError telemetry.
// The generic wire Message makes the notice payload optional; Q33 requires it
// on classified diagnostics. #1452 D2 A2.2: a tool result carrying the
// reserved `_history_preview` key must be a valid marker (generated schema
// plus the 4,096-byte rule), otherwise the item is malformed.
function historyMessageSchema() {
  return WireMessageSchema
    .refine(
      (message) => message.type !== 'context_window_notice' || message.context_window_notice !== undefined,
      { message: 'Context window notice is missing its diagnostic payload.', path: ['context_window_notice'] },
    )
    .refine(
      (message) => !(message.tool_calls ?? []).some(call => isMalformedHistoryPreview(call.result)),
      { message: 'Tool result carries an invalid history preview marker.', path: ['tool_calls'] },
    )
}

function parseWireMessageList(items: WireMessage[], endpoint: string): SessionHistoryEntry[] {
  const messageSchema = historyMessageSchema()
  const messages: SessionHistoryEntry[] = []
  let dropped = 0
  let firstIssue: string | undefined
  items.forEach((item) => {
    const historyPosition = item.history_position!
    const result = messageSchema.safeParse(item)
    if (result.success) {
      messages.push({ ...rawToMessage(result.data as RawMessage), historyPosition })
      return
    }
    dropped++
    firstIssue ??= result.error.issues[0]?.message
    _recordApiSchemaError(endpoint, result.error.issues.length)
    messages.push({ ...placeholderMessage(item, historyPosition), historyPosition })
  })
  clearRedirectedTurnMarkers(messages, items)
  if (dropped > 0) {
    void maybeDevToast(
      `[api] Dropped ${dropped} malformed message${dropped === 1 ? '' : 's'} from ${endpoint}: ${firstIssue ?? 'unknown'}`,
      `${endpoint}:message-item-schema`,
    )
  }
  return messages
}

export async function fetchSessionMessages(sessionId: string, options?: SessionHistoryReadOptions): Promise<SessionHistoryPage> {
  const query = new URLSearchParams()
  for (const key of ['before', 'after', 'window_start', 'window_end', 'limit', 'min_rows'] as const) {
    if (options?.[key] !== undefined) query.set(key, String(options[key]))
  }
  const path = `/sessions/${encodeURIComponent(sessionId)}/messages${query.size ? `?${query}` : ''}`
  const endpoint = `GET /api/v1/sessions/${encodeURIComponent(sessionId)}/messages`
  // A generated-schema transform keeps staged item validation inside the
  // transport's validated path, rather than emitting an unchecked-read warning.
  const schema = z.unknown().transform(raw => validateHistoryPage(raw, sessionId, endpoint))
  const page = await withoutHistoryBody(endpoint, request<ReturnType<typeof validateHistoryPage>>(path, options?.signal ? { signal: options.signal } : undefined, schema as ZodType<ReturnType<typeof validateHistoryPage>>))
  if (!page) historyProtocolError(endpoint, ['entries'])
  return { ...page, entries: parseWireMessageList(page.entries, endpoint) }
}

/**
 * #1452 D2 A2.2 `getSessionHistoryEntry`: the full public projection of one
 * saved occurrence. Anything that is not exactly that occurrence's full
 * projection (schema failure, another position, a preview marker or a
 * shortened text) is a protocol error, which the display treats as a
 * recoverable failure.
 */
export async function fetchSessionHistoryEntry(sessionId: string, position: HistoryPosition, signal?: AbortSignal): Promise<SessionHistoryEntry> {
  const path = `/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(position)}`
  const endpoint = `GET /api/v1/sessions/${encodeURIComponent(sessionId)}/messages/{history_position}`
  const full = historyMessageSchema().refine(
    (message) => message.history_position === position && message.content_original_size_bytes === undefined &&
      !(message.tool_calls ?? []).some(call => carriesHistoryPreviewKey(call.result)),
    { message: 'Response is not the full projection of the requested occurrence.' },
  )
  // Validated inside the transport's schema step, so a rejection is counted
  // there once and its error never holds the saved entry (SEC-3).
  const schema = z.unknown().transform((raw) => {
    const parsed = full.safeParse(raw)
    if (!parsed.success) {
      _recordApiSchemaError(endpoint, parsed.error.issues.length)
      throw historySchemaError(endpoint, parsed.error.issues)
    }
    return parsed.data
  })
  const message = await withoutHistoryBody(endpoint, request(path, signal ? { signal } : undefined, schema as unknown as ZodType<WireMessage>))
  if (!message) historyProtocolError(endpoint, ['message'])
  return { ...rawToMessage(message as RawMessage), historyPosition: position }
}

export function isSessionHistoryAvailable(detail: SessionDetail): detail is AvailableSessionDetail {
  return detail.history_state.status === 'available'
}

export async function fetchSessionDetail(sessionId: string, options?: SessionDetailReadOptions): Promise<SessionDetail> {
  const path = `/sessions/${encodeURIComponent(sessionId)}`
  const endpoint = `GET /api/v1${path}`
  const schema = z.unknown().transform(raw => normalizeSessionDetail(raw, sessionId, endpoint))
  const detail = await withoutHistoryBody(endpoint, request<SessionDetail>(path, options?.signal ? { signal: options.signal } : undefined, schema as ZodType<SessionDetail>))
  if (!detail) historyProtocolError(endpoint, ['session'])
  return detail
}

function normalizeSessionDetail(raw: unknown, sessionId: string, endpoint: string): SessionDetail {
  if (!raw || typeof raw !== 'object') historyProtocolError(endpoint, ['session'])
  // Generated detail validation sees the real identity/state/metadata, but item
  // validation is staged so one malformed public row has a visible placeholder.
  const source = raw as Record<string, unknown>
  const parsed = WireSessionDetailSchema.safeParse({ ...source, ...('messages' in source ? { messages: [] } : {}) })
  if (!parsed.success) {
    _recordApiSchemaError(endpoint, parsed.error.issues.length)
    throw historySchemaError(endpoint, parsed.error.issues)
  }
  const detail = parsed.data
  if (detail.session.id !== sessionId) historyProtocolError(endpoint, ['session', 'id'])
  const base = { session: rawToSession(detail.session), ...(detail.agent_removed !== undefined ? { agent_removed: detail.agent_removed } : {}) }
  if (detail.history_state.status === 'unavailable') {
    for (const key of ['messages', 'page_info', 'has_earlier', 'has_later', 'next_before', 'next_after']) {
      if (Object.hasOwn(source, key)) historyProtocolError(endpoint, [key])
    }
    if (!detail.history_state.reason || !detail.history_state.message) historyProtocolError(endpoint, ['history_state'])
    return { ...base, history_state: detail.history_state } as UnavailableSessionDetail
  }
  if (detail.history_state.reason !== undefined || detail.history_state.message !== undefined) historyProtocolError(endpoint, ['history_state'])
  const { entries, session_id, ...metadata } = validateHistoryPage({
    session_id: sessionId, entries: source.messages,
    ...Object.fromEntries(['page_info', 'has_earlier', 'has_later', 'next_before', 'next_after'].filter(key => Object.hasOwn(source, key)).map(key => [key, source[key]])),
  }, sessionId, endpoint)
  void session_id
  return { ...base, history_state: { status: 'available' }, messages: parseWireMessageList(entries, endpoint), ...metadata }
}

/**
 * Create a session for an agent, optionally inside a workspace.
 *
 * `workspaceId` is the workspace the chat this session backs belongs to. Pass
 * it whenever the caller knows one — omit it only for the global/inbox chat,
 * which genuinely belongs to no workspace.
 *
 * It matters beyond bookkeeping: the live browser panel decides which
 * workspace's browser, and whose live logins, it shows by reading the
 * workspace off the attaching chat session's own meta on the server (ADR-075
 * FR-016/FR-017 — no workspace travels on the attach frame itself). A session
 * created without one leaves that read empty, and an agent on more than one
 * workspace's team is then refused as ambiguous. Sending it here means a chat
 * carries its workspace from birth instead of from its first message.
 *
 * #1428 step 2 (spec 4.4.2): a creation for a new-chat key passes the request
 * body itself, with `new_chat_key`, so the server binds the key to the new
 * session in the creation write. The positional form stays for creations
 * that belong to no new-chat key.
 */
export async function createSession(
  agentOrBody: string | components['schemas']['SessionCreateRequest'],
  workspaceArg?: string,
): Promise<Session> {
  const body = typeof agentOrBody === 'string' ? { agent_id: agentOrBody, workspace_id: workspaceArg } : agentOrBody
  const agentId = body.agent_id
  const workspaceId = body.workspace_id
  const newChatKey = typeof body.new_chat_key === 'string' && body.new_chat_key.length > 0 ? body.new_chat_key : undefined
  // agent_id is REQUIRED and nonblank on the wire (omnipus-system-agent K16):
  // there is no default agent, and the server refuses a missing or blank one
  // with 400 "an agent must be named". Fail fast with the same honesty instead
  // of spending the round-trip.
  const trimmedAgentId = typeof agentId === 'string' ? agentId.trim() : ''
  if (trimmedAgentId === '') {
    throw new Error('an agent must be named')
  }
  const trimmedWorkspaceId = typeof workspaceId === 'string' ? workspaceId.trim() : ''
  // Wire returns the wire Session shape (nested stats); transform to SPA Session.
  const raw = await request<RawSession>('/sessions', {
    method: 'POST',
    body: JSON.stringify({
      agent_id: trimmedAgentId,
      // Omitted entirely when absent: the contract caps it at 128 chars and
      // rejects a workspace that does not exist, and "" is not a workspace.
      ...(trimmedWorkspaceId.length > 0 && trimmedWorkspaceId.length <= 128
        ? { workspace_id: trimmedWorkspaceId }
        : {}),
      ...(newChatKey ? { new_chat_key: newChatKey } : {}),
    }),
  }, WireSessionSchema as ZodType<RawSession>)
  return rawToSession(raw)
}

// ClearAllSessionsResponse — re-exported from generated openapi-types
// (contract-first #8). See contracts/components/schemas/ClearAllSessionsResponse.yaml.
// DELETE returns HTTP 200 with a JSON body { status, count, warnings? } (not
// 204 No Content — see contracts/openapi.yaml clearAllSessions). `warnings`
// carries non-fatal per-agent removal failures (pkg/session/unified.go's
// ClearAll() aggregates them via errors.Join); callers must inspect it
// rather than assuming full success.
export function clearAllSessions(): Promise<ClearAllSessionsResponse> {
  return request<ClearAllSessionsResponse>('/sessions/all', { method: 'DELETE' }, ClearAllSessionsResponseSchema)
}

export async function renameSession(id: string, title: string): Promise<Session> {
  // Wire returns the wire Session shape (nested stats); transform to SPA Session.
  const raw = await request<RawSession>(`/sessions/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify({ title }),
  }, WireSessionSchema as ZodType<RawSession>)
  return rawToSession(raw)
}

export function deleteSession(id: string): Promise<OperationResult> {
  return request<OperationResult>(`/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }, OperationResultSchema as ZodType<OperationResult>)
}

// Office-preview spec §5.2 (FQ2 r2 A): re-render the page thumbnails of one
// earlier preview_document call whose thumbnails were unavailable. 202 means
// admitted and started — the result arrives later as a new `media` frame with
// the same tool_call_id, never in this response. Errors surface as ApiError:
// 409 code `preview_source_changed` (the file changed since the preview),
// 503 code `preview_renderer_unavailable`, 403 no access, 404 unknown preview.
export function retrySessionPreview(sessionId: string, toolCallId: string): Promise<PreviewRetryResponse> {
  return request<PreviewRetryResponse>(
    `/sessions/${encodeURIComponent(sessionId)}/previews/${encodeURIComponent(toolCallId)}/retry`,
    { method: 'POST' },
    PreviewRetryResponseSchema as ZodType<PreviewRetryResponse>,
  )
}
