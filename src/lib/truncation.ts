// truncation.ts — ADR-087 (Truncation is an outcome, not a silence), WP F.
//
// The backend persists two fields on the last assistant transcript entry of
// an incomplete turn: `truncated` (boolean, "this entry is incomplete") and
// `truncation_reason` (`'cancelled' | 'max_output_tokens'`, why). The reason
// is explicit on the wire (DEL-F36): an absent reason on a `truncated: true`
// entry is NOT defaulted to `'cancelled'` — no reason is invented for an
// unexplained truncated entry.
//
// `normalizeTruncationReason` is the single place that rule is applied, so
// the cold-load (REST `Message`) and WS-replay (`ReplayMessageFrame`) paths
// derive the same value from the same wire shape instead of re-implementing
// the rule twice and risking drift.
//
// This module is display/normalization-only — not-wire-format. The wire
// shapes it reads (`truncated?: boolean`, `truncation_reason?: 'cancelled' |
// 'max_output_tokens'`) are the generated `Message` / `ReplayMessageFrame`
// fields (src/lib/api/generated/*), per CLAUDE.md hard-constraint #8.

import { llmErrorUserMessages } from './api/generated/llm-error-messages'
import type { SystemLineFrame } from './api/generated/asyncapi-types'
import { isClearContextMarker } from './clearMarker'

export type TruncationReason = 'cancelled' | 'max_output_tokens'

/**
 * Derive the effective truncation reason from the raw wire fields. The reason
 * is explicit: a `truncated: true` entry with no `truncation_reason` yields
 * `undefined` (no invented `'cancelled'`). Returns `undefined` when the entry
 * isn't truncated at all.
 */
export function normalizeTruncationReason(
  truncated: boolean | undefined,
  reason: TruncationReason | undefined,
): TruncationReason | undefined {
  if (!truncated) return undefined
  return reason
}

export interface StatusSuffixInput { // not-wire-format: render-layer pick of ChatMessage fields consumed by getMessageStatusSuffix
  role?: string
  status?: string
  truncationReason?: TruncationReason
  id?: string
  turnId?: string
  content?: string
  errorCode?: string
  historyBoundary?: 'turn_canceled' | 'terminal_outcome'
  systemLine?: SystemLineFrame['line']
}

/** Catalogue copy shared with the stopped-turn info line. */
export const INTERRUPTED_SUFFIX_TEXT = llmErrorUserMessages.turn_canceled
/** Exact suffix text D1 requires for a provider output-token-limit cutoff. */
export const CUT_OFF_SUFFIX_TEXT = '(cut off at the output limit)'

/**
 * True when a message records a cancelled (stopped) turn. `status ===
 * 'interrupted'` is the pre-existing (FR-21) signal; `truncationReason ===
 * 'cancelled'` is the ADR-087 signal for the same outcome arriving via the
 * `truncated`/`truncation_reason` fields instead of (or in addition to)
 * `status` — a reloaded or replayed cancelled turn carries only the latter.
 * Either one alone is sufficient. The single rule shared by the suffix below
 * and the row status (`omnipus-runtime.ts::buildTerminalMessageStatus`), so
 * a row can never show a stop note while reporting itself complete (#1671).
 */
export function isCancelledTurn(message: Pick<StatusSuffixInput, 'status' | 'truncationReason'>): boolean {
  return message.status === 'interrupted' || message.truncationReason === 'cancelled'
}

/** A row that already explains the end, rather than a silent history marker. */
function isTurnEndingLine(message: StatusSuffixInput): boolean {
  const line = message.systemLine
  if (line) {
    return line.min_level === 'normal' && (line.line_type === 'info' || line.line_type === 'error') && !!line.text.trim()
  }
  if (!message.content?.trim() || message.historyBoundary === 'turn_canceled') return false
  return message.status === 'error' || message.historyBoundary === 'terminal_outcome' || isClearContextMarker(message)
    || (message.errorCode === 'turn_canceled' && message.content === INTERRUPTED_SUFFIX_TEXT)
}

/**
 * One pass over loaded, stored messages (before visibility/virtualization).
 * A turn maps to null if it already has a line, otherwise to its last stopped
 * reply. A row without a turn id can never change another row's footer.
 */
export function indexTurnEndingNotices(messages: readonly StatusSuffixInput[]): ReadonlyMap<string, string | null> {
  const endings = new Map<string, string | null>()
  for (const message of messages) {
    const turn = message.turnId
    if (!turn || message.role === 'user' || endings.get(turn) === null) continue
    if (isTurnEndingLine(message)) endings.set(turn, null)
    else if (message.id && message.role === 'assistant' && isCancelledTurn(message)) endings.set(turn, message.id)
  }
  return endings
}

/** ADR-087 D1: a stop wins over a cutoff, even when a line owns the stop note. */
export function getMessageStatusSuffix(message: StatusSuffixInput, endingNoticeOwner?: string | null): string | null {
  if (message.role !== 'assistant') return null
  if (isCancelledTurn(message)) {
    // The reply itself can have become the notice, including when it has no turn id.
    if (isTurnEndingLine(message)) return null
    if (message.turnId && (endingNoticeOwner === null || (endingNoticeOwner !== undefined && endingNoticeOwner !== message.id))) return null
    return INTERRUPTED_SUFFIX_TEXT
  }
  if (message.truncationReason === 'max_output_tokens') {
    return CUT_OFF_SUFFIX_TEXT
  }
  return null
}

export interface NoAnswerInput extends StatusSuffixInput { // not-wire-format: render-layer pick of ChatMessage fields consumed by hasNoAnswerAtOutputLimit
  content?: string
  tool_calls?: readonly { id: string; textOffset?: number }[]
}

/**
 * True when the turn hit the output limit without writing an answer: nothing
 * but white space after the last tool step. Text before a step ("Let me look
 * …") is not the answer. It sits in the same bubble while the person watches
 * and in an earlier one after a reload, so counting it would make the two
 * differ. A step without a known place leaves the whole text counting.
 */
export function hasNoAnswerAtOutputLimit(message: NoAnswerInput): boolean {
  if (getMessageStatusSuffix(message) !== CUT_OFF_SUFFIX_TEXT) return false
  const lastStep = Math.max(0, ...(message.tool_calls ?? []).map((call) => call.textOffset ?? 0))
  return (message.content ?? '').slice(lastStep).trim() === ''
}

/**
 * Said in place of the answer. It names what the person can change, because the
 * same request unchanged would end the same way; the effort level only where
 * the chat's model has one.
 */
export function noAnswerText(hasEffortLevel: boolean): string {
  const choice = hasEffortLevel ? 'Choose a lower effort level or another model' : 'Choose another model'
  return `No answer: the model reached its output limit before it could answer. ${choice}, then send your message again.`
}

/**
 * Id prefix of the user entry the gateway stores for a `/stop-redirect`
 * instruction (pkg/agent/stop_redirect_root.go::continueOrdinaryAfterStop:
 * `"redirect-" + uuid`). It is the one existing signal in stored history that
 * a cancelled turn was redirected rather than stopped.
 */
export const REDIRECT_INSTRUCTION_ID_PREFIX = 'redirect-'

export function isRedirectInstructionId(id: string | undefined): boolean {
  return typeof id === 'string' && id.startsWith(REDIRECT_INSTRUCTION_ID_PREFIX)
}

/** The fields {@link clearRedirectedTurnMarker} reads and may reset. */
export interface RedirectMarkerFields extends StatusSuffixInput { // not-wire-format: render-layer pick of ChatMessage/Message fields read and reset by clearRedirectedTurnMarker, never sent or received
  id?: string
  truncated?: boolean
}

/**
 * Founder ruling 2026-10-07: a redirected turn is not an interruption. Resets
 * the cancel markers (`status: 'interrupted'`, `truncationReason:
 * 'cancelled'`) on an assistant message, keeping its text. Other truncation
 * reasons (output-limit cutoff) are left alone.
 */
export function clearRedirectedTurnMarker(message: RedirectMarkerFields): void {
  if (message.status === 'interrupted') message.status = 'done'
  if (message.truncationReason === 'cancelled') {
    delete message.truncated
    delete message.truncationReason
  }
}

/**
 * Walk back from `index` to the assistant chat message the entry at `index`
 * continues, over `entries` (each read as `{role, type}`): non-chat rows
 * (the role-less `turn_canceled` entry pkg/agent/cancel.go writes, role-less
 * `tool_call` rows, fallback notes, ...) are skipped, the first assistant
 * entry of type `message` (or no type) is the answer, and any user entry stops
 * the walk — a user message in between means the entry does not continue that
 * assistant turn. Returns -1 when there is none.
 */
export function findPrecedingAssistantIndex(
  entries: readonly { role?: string; type?: string }[],
  index: number,
): number {
  for (let j = index - 1; j >= 0; j--) {
    const e = entries[j]
    if (e.role === 'user') return -1
    if (e.role === 'assistant' && (e.type === undefined || e.type === 'message')) return j
  }
  return -1
}

/**
 * Cold-load (REST) history pass. `messages[i]` is the parsed form of
 * `rawEntries[i]` (same length, same order). Every redirect instruction entry
 * (`redirect-…` user id) clears the cancel markers of the assistant message it
 * continues; the raw `role`/`type` decide what that message is because the
 * parsed form maps the role-less `turn_canceled` / `tool_call` rows to role
 * assistant.
 *
 * Known limit (no wire field exists to tell them apart): a plain Stop followed
 * later, on an idle chat, by a redirect with no user message in between is
 * stored exactly like a redirected turn, so that earlier Stop marker is lost
 * on reload.
 */
export function clearRedirectedTurnMarkers(
  messages: readonly RedirectMarkerFields[],
  rawEntries: readonly unknown[],
): void {
  const entries = rawEntries.map((r) => {
    const o = (typeof r === 'object' && r !== null ? r : {}) as { role?: unknown; type?: unknown; id?: unknown }
    return {
      role: typeof o.role === 'string' ? o.role : undefined,
      type: typeof o.type === 'string' ? o.type : undefined,
      id: typeof o.id === 'string' ? o.id : undefined,
    }
  })
  entries.forEach((e, i) => {
    if (e.role !== 'user' || !isRedirectInstructionId(e.id)) return
    const j = findPrecedingAssistantIndex(entries, i)
    if (j >= 0 && messages[j]) clearRedirectedTurnMarker(messages[j])
  })
}
