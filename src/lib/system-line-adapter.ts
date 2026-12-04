// system-line-adapter.ts — notifications spec §11.2 (D79): every carrier of a
// chat system message maps, through this ONE table, into the props of the one
// renderer, `src/components/chat/SystemLine.tsx` (§11.1).
//
// Existing typed frames and transcript entries stay as they are on the wire;
// only lines with no carrier of their own travel as `SystemLineFrame` (§7.5).
// The browser never composes wording from facts (§11.4): every `text` below is
// the server's finished sentence, the code's catalogue sentence, or the text a
// renderer already showed for that carrier before landing 2.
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
import { getLLMErrorDisplay, type LLMErrorCode } from '@/lib/llm-error'
import { goalOutcomeHeadline } from '@/lib/goalOutcome'
import { rateLimitLabel } from '@/components/chat/RateLimitIndicator'

/** §7.5 `line_type` (R-SL-3). */
export type SystemLineType = WireSystemLine['line_type']

/** §7.5 `min_level`: the lowest detail level that shows the line. */
export type SystemLineMinLevel = WireSystemLine['min_level']

/** §7.5 `SystemLineAction` — required ids per kind in §7.6. */
export interface SystemLineAction { // not-wire-format: the §7.5 action joins the wire with its first producer (CA 2026-12-02); today the adapter fills it from existing carriers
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
 * `SystemLine` carries five of them (CA landing-2 spec check 2026-12-02); the
 * rest are filled here from the existing carriers.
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
export interface SystemLineAdapterContext {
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

function errorAction(code: string, sessionId: string | undefined): SystemLineAction | undefined {
  if (SWITCH_MODEL_CODES.has(code)) {
    // §7.6: switch_model requires session_id; without it no action is emitted.
    return sessionId ? { kind: 'switch_model', label: 'Switch model', session_id: sessionId } : undefined
  }
  if (PROVIDER_SETTINGS_CODES.has(code)) return { kind: 'open_provider_settings', label: 'Open provider settings' }
  // §11.2 "Open settings (judge_time_limit)": §7.6 names no plain settings
  // kind. The Judge time limit lives under Settings → Limits, the screen
  // open_performance_settings opens (proposed; open point in ta-report).
  if (code === 'judge_time_limit') return { kind: 'open_performance_settings', label: 'Open settings' }
  // §7.6: open_task requires workspace_id and task_id; the error frame
  // carries neither, so the label is kept and the ids stay absent until a
  // producer adds them (Navigation never trusts a guessed id).
  if (code === 'delegated_task_limit') return { kind: 'open_task', label: 'Open task' }
  return undefined
}

function technicalDetails(parts: Array<string | undefined>): string | undefined {
  const present = parts.filter((part): part is string => typeof part === 'string' && part.trim().length > 0)
  return present.length > 0 ? present.join('\n') : undefined
}

function fromErrorCarrier(frame: ErrorFrame | ReplayErrorFrame): SystemLineContent {
  const sessionId = frame.session_id
  const le = frame.payload?.llm_error
  const idBase = frame.type === 'replay_error' ? frame.entry_id : `${sessionId ?? 'unknown'}:${'seq' in frame && frame.seq !== undefined ? frame.seq : 'live'}`
  const lineId = `error:${idBase}`
  if (!le) {
    // A legacy frame without the typed payload: the frame's own message is
    // the only text there is (sanitised upstream, as before landing 2).
    return { line_id: lineId, line_type: 'error', text: frame.message, min_level: 'normal' }
  }
  if (le.code === 'turn_canceled') {
    return { line_id: lineId, line_type: 'info', text: 'You stopped this reply.', min_level: 'normal' }
  }
  const liveDetail = 'detail' in le ? le.detail : undefined
  // Details are always carried; the renderer decides by level (L9).
  const display = getLLMErrorDisplay(le, false)
  const facts = 'facts' in le ? (le.facts as { request_id?: string; http_status?: number } | undefined) : undefined
  const details = technicalDetails([
    facts?.http_status !== undefined ? `HTTP status: ${facts.http_status}` : undefined,
    facts?.request_id !== undefined ? `Request ID: ${facts.request_id}` : undefined,
    liveDetail,
  ])
  const action = errorAction(le.code as LLMErrorCode, sessionId)
  return {
    line_id: lineId,
    line_type: 'error',
    text: display.message,
    min_level: 'normal',
    ...(action ? { action } : {}),
    ...(details ? { details } : {}),
    ...(frame.type === 'replay_error' ? { created_at: frame.timestamp } : {}),
  }
}

function fromWireSystemLine(frame: SystemLineFrame): SystemLineContent {
  // The wire line passes through; component-only fields ride along when a
  // later producer adds them to the wire (replaces_line_id, action, …).
  return { ...(frame.line as SystemLineContent) }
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
          ? { action: { kind: 'retry_reply', label: 'Retry reply', session_id: carrier.session_id, turn_id: carrier.retry_turn_id } as SystemLineAction }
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
      // The retry clause is composed at render from the typed facts (§7.4).
      return {
        line_id: `retry:${carrier.turn_id}`,
        line_type: 'warning',
        in_progress: true,
        text: carrier.text,
        min_level: 'normal',
        ...(carrier.provider_says ? { provider_says: carrier.provider_says } : {}),
      }
    case 'provider_fallback':
    case 'replay_provider_fallback': {
      const text = carrier.type === 'provider_fallback' ? carrier.text : carrier.message
      const sessionId = carrier.session_id
      const action: SystemLineAction | undefined =
        carrier.unavailable_code === 'model_retired' && sessionId
          ? { kind: 'switch_model', label: 'Pick a new model', session_id: sessionId }
          : undefined
      return {
        line_id: carrier.type === 'provider_fallback' ? `fallback:${carrier.turn_id}` : `fallback:${carrier.entry_id}`,
        line_type: 'info',
        text,
        // D75 b / L8: Normal while the reply runs, Verbose once it has ended.
        min_level: turnRunning ? 'normal' : 'verbose',
        ...(action ? { action } : {}),
        ...(carrier.type === 'replay_provider_fallback' ? { created_at: carrier.timestamp } : {}),
      }
    }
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
        // The stop control's own wording (OmnipusComposer "Stopping...");
        // the renderer adds the animated ellipsis of an in-progress line.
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
