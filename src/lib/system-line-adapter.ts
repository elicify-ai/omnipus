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
  CancelStageFrame,
  ContextWindowNoticeFrame,
  ErrorFrame,
  GoalOutcomeFrame,
  HelperEventFrame,
  ProviderFallbackFrame,
  ProviderFallbackNote,
  ProviderRetryFrame,
  RateLimitFrame,
  ReplayErrorFrame,
  SystemLine as WireSystemLine,
  SystemLineFrame,
} from '@/lib/api/generated/asyncapi-types'
import { failureClassDetail, getLLMErrorDisplay, llmErrorTechnicalDetails, providerSaysForMainLine } from '@/lib/llm-error'
import { goalOutcomeHeadline } from '@/lib/goalOutcome'

/** §7.5 `line_type` (R-SL-3). */
export type SystemLineType = WireSystemLine['line_type']

/** §7.5 `min_level`: the lowest detail level that shows the line. */
export type SystemLineMinLevel = WireSystemLine['min_level']

/** §7.5 `SystemLineAction` — required ids per kind in §7.6. */
export interface SystemLineAction { // not-wire-format: the §7.5 action joins the wire with its first producer (FR-L2-1); until then the adapter fills it from existing carriers
  kind: 'switch_model' | 'open_provider_settings' | 'open_task' | 'open_performance_settings' | 'retry_reply' | 'review'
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
  replaces_line_id?: string
  created_at?: string
}

/** Facts the carrier alone does not hold. */
export interface SystemLineAdapterContext { // not-wire-format: in-browser render facts passed to the adapter, never sent or stored
  /** True while the reply the carrier belongs to is still running. Default true. */
  turnRunning?: boolean
}

/** Store-internal carriers (§11.2 rows whose renderer reads store state, not a frame). */
export type StoreSystemCarrier = // not-wire-format: in-browser carrier descriptors for the store-internal §11.2 rows
  | { type: 'restart_interrupted'; session_id: string; text: string; retry_turn_id?: string }
  | { type: 'unavailable_chat'; session_id: string; text: string }
  | { type: 'delegation_line'; line_id: string; text: string; running: boolean }
  | { type: 'goal_acknowledgement'; line_id: string; text: string }
  | { type: 'clear_context_divider'; line_id: string; text: string }
  | { type: 'connection_line'; state: 'unreachable' | 'offline' | 'back'; text: string }
  | { type: 'working_step'; session_id: string; text: string }

export type SystemLineCarrier =
  | ErrorFrame
  | ReplayErrorFrame
  | ProviderRetryFrame
  | ProviderFallbackFrame
  | ProviderFallbackNote
  | RateLimitFrame
  | ContextWindowNoticeFrame
  | CancelStageFrame
  | GoalOutcomeFrame
  | HelperEventFrame
  | BrowserHandoverNoticeFrame
  | SystemLineFrame
  | StoreSystemCarrier

// §11.2 row 1, action column. Codes not listed get no action ("none otherwise").
const SWITCH_MODEL_CODES: ReadonlySet<string> = new Set([
  'provider_rejected', 'rate_limited', 'model_retired', 'bad_model', 'media_unsupported',
  'request_too_large', 'context_too_long', 'content_policy', 'network', 'provider_error', 'unknown',
])
const PROVIDER_SETTINGS_CODES: ReadonlySet<string> = new Set([
  'provider_auth_failed', 'quota_billing', 'needs_provider', 'model_route_unavailable', 'context_window_unknown',
])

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

function fromErrorCarrier(frame: ErrorFrame | ReplayErrorFrame): SystemLineContent {
  const sessionId = frame.session_id
  const le = frame.payload?.llm_error
  const idBase = frame.type === 'replay_error' ? frame.entry_id : `${sessionId ?? 'unknown'}:${frame.seq !== undefined ? frame.seq : 'live'}`
  const lineId = `error:${idBase}`
  const createdAt = frame.type === 'replay_error' ? { created_at: frame.timestamp } : {}
  if (!le) {
    // A frame without the typed payload: its own message is the only text
    // there is (sanitised upstream, as before).
    return { line_id: lineId, line_type: 'error', text: frame.message, min_level: 'normal', ...createdAt }
  }
  if (le.code === 'turn_canceled') {
    // A stopped turn is an info line with the catalogue sentence, not an error.
    return { line_id: lineId, line_type: 'info', text: getLLMErrorDisplay(le, false).message, min_level: 'normal', ...createdAt }
  }
  // Details are always carried; the renderer decides by level (L9, FR-040).
  const display = getLLMErrorDisplay(le, false)
  const details = llmErrorTechnicalDetails({
    failure_class: le.failure_class,
    detail: 'detail' in le ? le.detail : undefined,
    facts: 'facts' in le ? le.facts : undefined,
  })
  const action = errorAction(le.code, sessionId)
  return {
    line_id: lineId,
    line_type: 'error',
    text: display.message,
    min_level: 'normal',
    ...(display.providerSays !== undefined ? { provider_says: display.providerSays } : {}),
    ...(action ? { action } : {}),
    ...(details ? { details } : {}),
    ...createdAt,
  }
}

/**
 * §11.2 row 1 for a failed reply the store already holds (live or
 * replayed). The store keeps the sentence and the code, not the frame, so
 * the line is built from those: same type, level and action as
 * `fromErrorCarrier`. Technical details stay with `ErrorDetailDisclosure`.
 */
export function failedReplyToSystemLine(
  message: { id: string; content?: string; errorCode?: string },
  sessionId: string | undefined,
): SystemLineContent {
  const lineId = `error:${message.id}`
  if (message.errorCode === 'turn_canceled') {
    // The stored sentence is the catalogue's "This turn was stopped before it finished."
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
      return {
        line_id: `restart:${carrier.session_id}`,
        line_type: 'warning',
        text: carrier.text,
        min_level: 'normal',
        ...(carrier.retry_turn_id
          ? { action: { kind: 'retry_reply', label: 'Retry reply', session_id: carrier.session_id, turn_id: carrier.retry_turn_id } satisfies SystemLineAction }
          : {}),
      }
    case 'unavailable_chat':
      return { line_id: `unavailable:${carrier.session_id}`, line_type: 'error', text: carrier.text, min_level: 'normal' }
    case 'delegation_line':
      return { line_id: carrier.line_id, line_type: 'info', in_progress: carrier.running, text: carrier.text, min_level: 'normal' }
    case 'goal_acknowledgement':
    case 'clear_context_divider':
      return { line_id: carrier.line_id, line_type: 'info', text: carrier.text, min_level: 'normal' }
    case 'connection_line':
      // R-SL-6: client-only, never persisted; resolved "Up to date" when back.
      return {
        line_id: 'connection',
        line_type: carrier.state === 'back' ? 'resolved' : 'warning',
        in_progress: carrier.state !== 'back',
        text: carrier.text,
        min_level: 'normal',
      }
    case 'working_step':
      return { line_id: `working:${carrier.session_id}`, line_type: 'info', in_progress: true, text: carrier.text, min_level: 'normal' }
  }
}

function fromRetryCarrier(frame: ProviderRetryFrame): SystemLineContent | null {
  // §7.4: the line is the server's cause sentence plus the one fixed retry
  // clause, which the renderer fills from the typed facts. Without the
  // server's sentence there is no line for this table to give; the
  // indicator keeps rendering the frame itself.
  const text = serverFrameText(frame)
  if (text === undefined) return null
  const details = retryTechnicalDetails(frame)
  const providerSays = providerSaysForMainLine(frame.provider_says, text)
  return {
    line_id: `retry:${frame.turn_id}`,
    line_type: 'warning',
    in_progress: true,
    text,
    // L8: every level while the turn waits.
    min_level: 'normal',
    ...(providerSays !== undefined ? { provider_says: providerSays } : {}),
    ...(details ? { details } : {}),
  }
}

/** The sentence saved notes of a retired model end with; the line shows it as its action instead. */
export const PICK_NEW_MODEL_HINT = "Pick a new model in the agent's settings."

/**
 * §11.2 fallback row for a note the store already holds (live, replayed or
 * loaded from history): same type, level and action as `fromFallbackCarrier`.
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

function fromFallbackCarrier(carrier: ProviderFallbackFrame | ProviderFallbackNote, turnRunning: boolean): SystemLineContent | null {
  // Live: the frame's `text`; after reload: the persisted `message` — the
  // same bytes (§7.4). A live frame without `text` gives no line here.
  const text = carrier.type === 'provider_fallback' ? serverFrameText(carrier) : carrier.message
  if (text === undefined || text.trim().length === 0) return null
  const sessionId = carrier.session_id
  const action: SystemLineAction | undefined =
    carrier.unavailable_code === 'model_retired' && sessionId
      ? { kind: 'switch_model', label: 'Pick a new model', session_id: sessionId }
      : undefined
  const providerSays = providerSaysForMainLine(carrier.provider_says, text)
  const details = failureClassDetail(carrier.failure_class)
  return {
    line_id: carrier.type === 'provider_fallback' ? `fallback:${carrier.turn_id}` : `fallback:${carrier.entry_id}`,
    line_type: 'info',
    text,
    // D75 b / L8: Normal while the reply runs, Verbose once it has ended.
    min_level: turnRunning ? 'normal' : 'verbose',
    ...(providerSays !== undefined ? { provider_says: providerSays } : {}),
    ...(action ? { action } : {}),
    ...(details ? { details } : {}),
    ...(carrier.type === 'replay_provider_fallback' ? { created_at: carrier.timestamp } : {}),
  }
}

/**
 * §11.2: map one carrier to the `SystemLine` component's `line` props.
 * Returns null for a carrier that renders no line.
 */
export function carrierToSystemLine(carrier: SystemLineCarrier, ctx: SystemLineAdapterContext = {}): SystemLineContent | null {
  const turnRunning = ctx.turnRunning !== false
  switch (carrier.type) {
    case 'error':
    case 'replay_error':
      return fromErrorCarrier(carrier)
    case 'provider_retry':
      return fromRetryCarrier(carrier)
    case 'provider_fallback':
    case 'replay_provider_fallback':
      return fromFallbackCarrier(carrier, turnRunning)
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
        in_progress: turnRunning,
        text: carrier.notice.message,
        min_level: turnRunning ? 'normal' : 'verbose',
        created_at: carrier.timestamp,
      }
    case 'cancel_stage':
      return {
        line_id: `cancel:${carrier.session_id}`,
        line_type: 'info',
        in_progress: true,
        // The stop control's own word; the renderer adds the animated
        // ellipsis of an in-progress line.
        text: 'Stopping',
        min_level: 'normal',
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
