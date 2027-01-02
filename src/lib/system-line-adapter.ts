// system-line-adapter.ts — notifications spec §11.2 (D79): every carrier of a
// chat system message maps, through this ONE table, into the props of the one
// renderer, `src/components/chat/SystemLine.tsx` (§11.1).
//
// Existing typed frames and transcript entries stay as they are on the wire;
// only lines with no carrier of their own travel as `SystemLineFrame` (§7.5).
// The browser never composes wording from facts (§11.4): every `text` below is
// the server's finished sentence, the code's catalogue sentence, or the text a
// renderer already showed for that carrier. The one exception, the retry
// clause, is added by `ProviderRetryIndicator` (§7.4), never here.
//
// Actions (§7.6): an action whose required id has no source on the carrier is
// not emitted. Ids are never parsed from text and never invented.

import type {
  BrowserHandoverNoticeFrame,
  ContextWindowNoticeFrame,
  GoalOutcomeFrame,
  HelperEventFrame,
  ProviderRetryFrame,
  RateLimitFrame,
  RoomDeliveryState,
  SystemLine as WireSystemLine,
  SystemLineFrame,
} from '@/lib/api/generated/asyncapi-types'
import { failureClassDetail, providerSaysForMainLine } from '@/lib/llm-error'
import { goalOutcomeHeadline } from '@/lib/goalOutcome'
import type { DelegationEventKind } from '@/lib/delegationEvents.types'

/** §7.5 `line_type` (R-SL-3). */
export type SystemLineType = WireSystemLine['line_type']

/** §7.5 `min_level`: the lowest detail level that shows the line. */
export type SystemLineMinLevel = WireSystemLine['min_level']

/** §7.5 `SystemLineAction` — required ids per kind in §7.6. */
export interface SystemLineAction { // not-wire-format: the §7.5 action joins the wire with its first producer (FR-L2-1); until then the adapter fills it from existing carriers
  kind: 'switch_model' | 'open_provider_settings' | 'open_task' | 'open_performance_settings' | 'review'
  label: string
  session_id?: string
  turn_id?: string
  task_id?: string
  workspace_id?: string
  provider_id?: string
}

/**
 * The `SystemLine` component props' `line`: every §7.5 field. The wire
 * `SystemLine` carries five of them (FR-L2-1); the rest are filled here from
 * the existing carriers.
 */
export interface SystemLineContent { // not-wire-format: component props (§7.5 field table), a superset of the generated wire SystemLine
  line_id: string
  line_type: SystemLineType
  in_progress?: boolean
  text: string
  provider_says?: string
  action?: SystemLineAction
  details?: string
  min_level: SystemLineMinLevel
  created_at?: string
  /** Browser-only: the line reports an event that is over, so its sign is grey (§11.1 LK-3). */
  settled?: boolean
}

/** Facts the carrier alone does not hold. */
export interface SystemLineAdapterContext { // not-wire-format: in-browser render facts passed to the adapter, never sent or stored
  /** True while the reply the carrier belongs to is still running. Default true. */
  turnRunning?: boolean
}

/** Store-internal carriers (§11.2 rows whose renderer reads store state, not a frame). */
export type StoreSystemCarrier = // not-wire-format: in-browser carrier descriptors for the store-internal §11.2 rows
  | { type: 'restart_interrupted'; session_id: string; text: string }
  | { type: 'unavailable_chat'; session_id: string; text: string }
  | { type: 'delegation_line'; line_id: string; text: string; kind: DelegationEventKind }
  | { type: 'goal_acknowledgement'; line_id: string; text: string }
  | { type: 'clear_context_divider'; line_id: string; text: string }
  | { type: 'connection_line'; state: 'unreachable' | 'offline' | 'gave_up' | 'gave_up_offline' | 'back'; text: string }
  | { type: 'working_step'; session_id: string; text: string }
  | { type: 'room_member_line'; room_id: string; agent_id: string; state: RoomDeliveryState['state']; text: string; attention: boolean }

export type SystemLineCarrier =
  | RateLimitFrame
  | ContextWindowNoticeFrame
  | GoalOutcomeFrame
  | HelperEventFrame
  | BrowserHandoverNoticeFrame
  | SystemLineFrame
  | StoreSystemCarrier

// §11.2 row 1, action column. Codes not listed get no action ("none otherwise").
const SWITCH_MODEL_CODES: ReadonlySet<string> = new Set([
  'provider_rejected', 'rate_limited', 'plan_used_up', 'model_retired', 'bad_model', 'media_unsupported',
  'request_too_large', 'context_too_long', 'content_policy', 'network', 'provider_error', 'unknown',
])
const PROVIDER_SETTINGS_CODES: ReadonlySet<string> = new Set([
  'provider_auth_failed', 'quota_billing', 'needs_provider', 'model_route_unavailable', 'context_window_unknown',
])

// §11.2 delegation line: a helper or background command that ended badly is
// a warning, one that finished is resolved, every other event is info.
const DELEGATION_WARNING_KINDS: ReadonlySet<DelegationEventKind> = new Set(['stopped', 'refused', 'bash_failed'])
const DELEGATION_RESOLVED_KINDS: ReadonlySet<DelegationEventKind> = new Set(['finished', 'bash_finished'])

// Helper events that report something went wrong or stayed unfinished.
const HELPER_WARNING_KINDS: ReadonlySet<string> = new Set([
  'verdict_unmet', 'not_verified', 'resume_refused', 'timed_out', 'blocker', 'failed',
])

/**
 * §13.2 `{reason}` words, used here only in technical details. `http_status`,
 * `invalid_response` and `unknown` have no reason words (§13.2) and show as
 * their code.
 */
const REASON_WORDS: Readonly<Record<string, string>> = {
  dns_failure: 'its address could not be found',
  connection_refused: 'connection refused',
  network_unreachable: 'the network is unreachable',
  tls_failure: 'the secure connection failed',
  timed_out: 'it did not answer in time',
  connection_dropped: 'the connection dropped',
}

/**
 * The server's finished sentence on a retry or fallback frame (§7.4 `text`),
 * when the frame carries one. `text` is not in the generated
 * ProviderRetryFrame / ProviderFallbackFrame yet: the contract adds it as
 * required together with its producer. Until then it is read as an optional
 * string and nothing else.
 */
export function serverFrameText(frame: object): string | undefined {
  const text = (frame as { text?: unknown }).text
  return typeof text === 'string' && text.trim().length > 0 ? text : undefined
}

/** §11.2 own-limiter label (SEC-26), the words `RateLimitIndicator` shows. */
export function rateLimitLabel(resource: string, tool?: string): string {
  const isToolCall = resource === 'tool_call' || !!tool
  return isToolCall ? `Tool call rate limited${tool ? ` (${tool})` : ''}` : 'LLM call rate limited'
}

/** Start of a saved tool-call limit line's id (pkg/agent/system_line.go::ToolCallLimitLineIDPrefix). */
export const TOOL_LIMIT_LINE_PREFIX = 'tool-limit:'

/** The place in `messages` of the newest saved tool-call limit line with this sentence, or -1. */
export function newestToolLimitLineIndex(
  messages: readonly { systemLine?: { line_id: string; text: string } | null }[],
  text: string,
): number {
  for (let i = messages.length - 1; i >= 0; i--) {
    const line = messages[i].systemLine
    if (line?.line_id.startsWith(TOOL_LIMIT_LINE_PREFIX) && line.text === text) return i
  }
  return -1
}

/**
 * §12.2 L8/L9: the technical facts of a retry attempt — the failure class
 * derived from the cause code, the observed reason and the HTTP status. Never
 * on the main line (VOICE rule 6). Undefined when the frame has none.
 */
export function retryTechnicalDetails(frame: Pick<ProviderRetryFrame, 'error_code' | 'reason' | 'http_status'>): string | undefined {
  const lines: string[] = []
  // §7.4: `error_code` may be `network` or `provider_error` on a retry frame;
  // those two codes are the failure class. Other cause codes carry no class.
  const failureClass = failureClassDetail(frame.error_code === 'network' ? 'network' : frame.error_code === 'provider_error' ? 'api' : undefined)
  if (failureClass !== undefined) lines.push(failureClass)
  if (frame.reason !== undefined) lines.push(`Reason: ${REASON_WORDS[frame.reason] ?? frame.reason}`)
  if (typeof frame.http_status === 'number') lines.push(`HTTP status: ${frame.http_status}`)
  return lines.length > 0 ? lines.join('\n') : undefined
}

function errorAction(code: string, sessionId: string | undefined): SystemLineAction | undefined {
  if (SWITCH_MODEL_CODES.has(code)) {
    // §7.6: switch_model requires session_id; without it no action is emitted.
    return sessionId ? { kind: 'switch_model', label: 'Switch model', session_id: sessionId } : undefined
  }
  if (PROVIDER_SETTINGS_CODES.has(code)) return { kind: 'open_provider_settings', label: 'Open provider settings' }
  // §11.2: `judge_time_limit` has no action — its limit is set only in
  // config.json and no screen holds it, so its sentence names the key.
  // `delegated_task_limit` has no action either: it is reserved and has no
  // producer (§13.7); an action is added only together with a producer.
  return undefined
}

/**
 * §11.2 row 1 for a failed reply the store already holds (live or
 * replayed). The store keeps the sentence and the code, not the frame, so
 * the line is built from those, with the action for its code. Technical
 * details stay with `ErrorDetailDisclosure`.
 */
export function failedReplyToSystemLine(
  message: { id: string; content?: string; errorCode?: string },
  sessionId: string | undefined,
): SystemLineContent {
  const lineId = `error:${message.id}`
  if (message.errorCode === 'turn_canceled') {
    // The stored sentence is the catalogue's turn_canceled message, shown as it was saved.
    return { line_id: lineId, line_type: 'info', text: message.content ?? '', min_level: 'normal' }
  }
  const action = message.errorCode !== undefined ? errorAction(message.errorCode, sessionId) : undefined
  return {
    line_id: lineId,
    line_type: 'error',
    text: message.content ?? '',
    min_level: 'normal',
    ...(action ? { action } : {}),
  }
}

function fromWireSystemLine(frame: SystemLineFrame): SystemLineContent {
  // The five wire fields pass through (FR-L2-1); component-only fields stay
  // absent until a producer adds them to the wire.
  const { line_id, line_type, text, min_level, created_at } = frame.line
  return { line_id, line_type, text, min_level, created_at }
}

function fromStoreCarrier(carrier: StoreSystemCarrier): SystemLineContent {
  switch (carrier.type) {
    case 'restart_interrupted':
      // Blocked: nothing continues until the person sends a message.
      return {
        line_id: `restart:${carrier.session_id}`,
        line_type: 'error',
        text: carrier.text,
        min_level: 'normal',
      }
    case 'unavailable_chat':
      return { line_id: `unavailable:${carrier.session_id}`, line_type: 'error', text: carrier.text, min_level: 'normal' }
    case 'delegation_line':
      // One event per line, so the line never shows progress (in_progress
      // false) and is settled: a stopped, refused or failed helper keeps its
      // warning type and hidden prefix with a grey sign (§11.1 LK-3).
      return {
        line_id: carrier.line_id,
        line_type: DELEGATION_WARNING_KINDS.has(carrier.kind) ? 'warning' : DELEGATION_RESOLVED_KINDS.has(carrier.kind) ? 'resolved' : 'info',
        in_progress: false,
        settled: true,
        text: carrier.text,
        min_level: 'normal',
      }
    case 'goal_acknowledgement':
    case 'clear_context_divider':
      return { line_id: carrier.line_id, line_type: 'info', text: carrier.text, min_level: 'normal' }
    case 'connection_line': {
      // R-SL-6: client-only, never persisted. Amber and in progress while the
      // page still tries; red once it has stopped trying; resolved "Up to
      // date" when back.
      const gaveUp = carrier.state === 'gave_up' || carrier.state === 'gave_up_offline'
      const trying = carrier.state === 'unreachable' || carrier.state === 'offline'
      return {
        line_id: 'connection',
        line_type: carrier.state === 'back' ? 'resolved' : gaveUp ? 'error' : 'warning',
        in_progress: trying,
        text: carrier.text,
        min_level: 'normal',
      }
    }
    case 'working_step':
      return { line_id: `working:${carrier.session_id}`, line_type: 'info', in_progress: true, text: carrier.text, min_level: 'normal' }
    case 'room_member_line': {
      // One line per group member. The text passes through unchanged; the
      // caller supplies "Ask again" on an interrupted member only (a failed
      // member has no action).
      const waiting = ROOM_MEMBER_WAITING_STATES.has(carrier.state)
      const needsYou = waiting && carrier.attention
      const running = ROOM_MEMBER_RUNNING_STATES.has(carrier.state) || (waiting && !carrier.attention)
      return {
        line_id: `room-member:${carrier.room_id}:${carrier.agent_id}`,
        line_type: needsYou ? 'needs_you' : ROOM_MEMBER_ERROR_STATES.has(carrier.state) ? 'error' : 'info',
        in_progress: running,
        text: carrier.text,
        min_level: 'normal',
      }
    }
  }
}

type RoomMemberState = RoomDeliveryState['state']
const ROOM_MEMBER_RUNNING_STATES: ReadonlySet<RoomMemberState> = new Set<RoomMemberState>(['working', 'admitted'])
const ROOM_MEMBER_WAITING_STATES: ReadonlySet<RoomMemberState> = new Set<RoomMemberState>(['waiting_on_user', 'awaiting_approval'])
const ROOM_MEMBER_ERROR_STATES: ReadonlySet<RoomMemberState> = new Set<RoomMemberState>(['failed', 'interrupted'])

/** The sentence saved notes of a retired model end with; the line shows it as its action instead. */
export const PICK_NEW_MODEL_HINT = "Pick a new model in the agent's settings."

/**
 * §11.2 fallback row for a note the store already holds (live, replayed or
 * loaded from history): Normal while the reply runs, Verbose once it has
 * ended (D75 b / L8), with Pick a new model for a retired first model.
 * A retired model's saved note ends with the pick-a-new-model sentence; the
 * line drops it from the text because the action says it.
 */
export function fallbackNoteToSystemLine(
  messageId: string,
  note: { message: string; pickNewModelHint?: boolean; providerSays?: string },
  sessionId: string | undefined,
  turnRunning: boolean,
): SystemLineContent | null {
  const action: SystemLineAction | undefined = note.pickNewModelHint && sessionId
    ? { kind: 'switch_model', label: 'Pick a new model', session_id: sessionId }
    : undefined
  // Without the action (no chat to act in) the saved sentence stays as text.
  const text = action && note.message.endsWith(PICK_NEW_MODEL_HINT)
    ? note.message.slice(0, -PICK_NEW_MODEL_HINT.length).trimEnd()
    : note.message
  if (text.trim().length === 0) return null
  const providerSays = providerSaysForMainLine(note.providerSays, note.message)
  return {
    line_id: `fallback:${messageId}`,
    line_type: 'info',
    text,
    min_level: turnRunning ? 'normal' : 'verbose',
    ...(providerSays !== undefined ? { provider_says: providerSays } : {}),
    ...(action ? { action } : {}),
  }
}

/**
 * §11.2: map one carrier to the `SystemLine` component's `line` props.
 * Returns null for a carrier that renders no line.
 */
export function carrierToSystemLine(carrier: SystemLineCarrier, ctx: SystemLineAdapterContext = {}): SystemLineContent | null {
  const turnRunning = ctx.turnRunning !== false
  switch (carrier.type) {
    case 'rate_limit':
      return {
        line_id: `rate-limit:${carrier.session_id}`,
        line_type: 'warning',
        in_progress: true,
        text: rateLimitLabel(carrier.resource, carrier.tool),
        min_level: 'normal',
      }
    case 'context_window_notice':
      return {
        line_id: `context:${carrier.entry_id}`,
        line_type: 'info',
        // The notice reports that the chat was shortened; it shows no progress.
        in_progress: false,
        text: carrier.notice.message,
        min_level: turnRunning ? 'normal' : 'verbose',
        created_at: carrier.timestamp,
      }
    case 'goal_outcome': {
      const ending = carrier.outcome.ending
      const lineType: SystemLineType = ending === 'met' ? 'resolved' : ending === 'stopped_by_user' ? 'info' : 'warning'
      return {
        line_id: `goal:${carrier.message_id}`,
        line_type: lineType,
        text: goalOutcomeHeadline(carrier.outcome),
        min_level: 'normal',
        created_at: carrier.outcome.ended_at,
      }
    }
    case 'helper_event':
      return {
        line_id: `helper:${carrier.message_id}`,
        line_type: HELPER_WARNING_KINDS.has(carrier.helper_event.kind) ? 'warning' : 'info',
        text: carrier.helper_event.text,
        min_level: 'normal',
        created_at: carrier.helper_event.created_at,
      }
    case 'browser_handover_notice':
      return { line_id: `handover:${carrier.message_id}`, line_type: 'info', text: carrier.text, min_level: 'normal' }
    case 'system_line':
      return fromWireSystemLine(carrier)
    default:
      return fromStoreCarrier(carrier)
  }
}
