import type {
  LLMError as GeneratedLLMError,
  LLMErrorReplay as GeneratedLLMErrorReplay,
} from '@/lib/api/generated/asyncapi-types'
import {
  llmErrorMessageVariants,
  llmErrorUserAttributions,
  llmErrorUserMessages,
  type LLMErrorAttribution,
} from '@/lib/api/generated/llm-error-messages'

/**
 * llm-error.ts — ADR-051 SPA-side error translation.
 *
 * The backend emits a typed `ErrorFrame` (live) and `ReplayErrorFrame`
 * (history replay) carrying an `llm_error` payload with a stable,
 * enumerated `code` and human-friendly `message`. This module is the
 * single SPA-side source of truth for translating those codes into
 * user-facing copy and for safely reading the typed payload off a
 * frame that may pre-date the contract (legacy frames lack it).
 *
 * Wire types live in `src/lib/api/generated/asyncapi-types.ts`
 * (`LLMError`, `LLMErrorReplay`) — this module aliases them so the chat
 * store can stay decoupled from the generated barrel's exact name while
 * remaining pinned to the regenerated enum union (compile-time gate via
 * `Record<LLMErrorCode, string>` below — adding a new code without
 * regenerating and updating the copy map fails `tsc -b --noEmit`).
 *
 * NOT a wire type (no `json:` tags, never crosses the gateway boundary) —
 * display-only. Per CLAUDE.md hard-constraint #8 the canonical wire types
 * are the generated ones; this file aliases them rather than mirroring
 * them so the manually-maintained surface can never drift from the spec.
 */
export type LLMError = GeneratedLLMError
export type LLMErrorReplay = GeneratedLLMErrorReplay
export type LLMErrorCode = GeneratedLLMError['code']

/**
 * Generic, user-facing copy per error code. Always shown regardless of the
 * verbose-chat preference — this is the minimum a user needs to understand
 * what went wrong. Provider-originated `message` text is NOT shown in the
 * bubble (it can leak provider internals / PII); verbose mode surfaces it
 * via the "Technical details" disclosure as `detail`. The exceptions are
 * described on `getLLMErrorDisplay` below.
 *
 * GENERATED CONTENT — re-exported from
 * `@/lib/api/generated/llm-error-messages`, which is emitted from the
 * `x-user-messages` block on `components.schemas.LLMError` in
 * `contracts/asyncapi.yaml`. To change a message, edit the contract and re-run
 * `make gen-contracts`. The Go catalogue that backs the persisted transcript
 * (`pkg/api/generated/llm_error_messages.gen.go`) is emitted from the same
 * block, so the bubble and the transcript cannot drift — previously these were
 * two hand-written maps that had to be edited in lockstep, and weren't.
 *
 * Attribution is written into each sentence rather than carried by a blanket
 * "From the model:" prefix. That prefix was deleted: it blamed the model for
 * every failure, including the ones Omnipus causes (an oversized request we
 * built) and the ones an operator fixes in Settings (a bad API key). The
 * machine-readable tag now lives in `codeToAttribution`.
 *
 * The `Record<LLMErrorCode, string>` annotation is retained as a compile-time
 * gate: a code in the generated AsyncAPI types with no catalogue entry (or an
 * entry for a code that no longer exists) fails `tsc -b --noEmit`.
 */
export const codeToDisplay: Record<LLMErrorCode, string> = llmErrorUserMessages

/**
 * Who owns the fault behind each code — `model`, `provider`, `product` (ours),
 * `config` (operator-fixable), `ambiguous`, or `unknown`. Generated from the
 * same contract block as `codeToDisplay`.
 *
 * Consumed by the copy-rule tests (a `product`/`config` message must never tell
 * the user to switch models, rephrase their content, or — for `config` — retry)
 * and available to any renderer that wants to style the bubble by fault owner
 * rather than by code.
 */
export const codeToAttribution: Record<LLMErrorCode, LLMErrorAttribution> =
  llmErrorUserAttributions

/**
 * #1857 D-A SPA layer — a literal catalogue slot (`{cli}`, `{model}`, `{n}`,
 * `{minutes}`, …). Only the server fills slots; the browser never composes
 * wording from facts (notifications spec §11.4), so any text still matching
 * this pattern must never reach the screen (§13.2).
 */
const SLOT_PATTERN = /\{[a-z_]+\}/

/** Tag of the one warning line the slot guard writes (code only, never text). */
const SLOT_GUARD_TAG = 'llm_error.slot_guard'

function warnSlotGuard(code: string): void {
  // The line names the code only: the rejected text may carry provider or
  // user content, so it is never logged.
  console.warn(SLOT_GUARD_TAG, { code })
}

/**
 * The catalogue copy for a code, without the guard's warning. `guarded` is
 * true when the code's own sentence carries a slot and the generic `unknown`
 * sentence was returned instead.
 */
function catalogueMessage(code: string | undefined): { text: string; guarded: boolean } {
  if (code && code in codeToDisplay) {
    const text = codeToDisplay[code as LLMErrorCode]
    if (SLOT_PATTERN.test(text)) return { text: codeToDisplay.unknown, guarded: true }
    return { text, guarded: false }
  }
  return { text: codeToDisplay.unknown, guarded: false }
}

/**
 * Resolve the user-facing copy for a code, with a safe fallback for an
 * unrecognized code (forward-compat: a newer backend may emit a code this
 * SPA build doesn't know yet — never throw, never render blank).
 *
 * #1857 D-A (chief ruling B): a code whose catalogue sentence carries a slot
 * returns the generic `unknown` sentence instead, because only the server can
 * fill the slots, and writes one `llm_error.slot_guard` warning naming the
 * code. Slot-free codes keep their own sentence.
 */
export function codeToMessage(code: string | undefined): string {
  const { text, guarded } = catalogueMessage(code)
  if (guarded) warnSlotGuard(code as string)
  return text
}

/**
 * True when a `model_unavailable` message is, word for word, one of that code's
 * slot-free catalogue variants. Such a sentence is our own generated copy, so
 * it needs no trust flag; any other text stays off the screen (#2366 FR-11).
 *
 * Only this code: its variant tells a refused turn (no reply) from one that
 * went on with the agent's own model. The codes tool_assembly_duplicate,
 * external_cli_invalid_config and delegation_not_resumable have slot-free
 * variants too; what people see for those was not part of #2366 and stays.
 */
function isModelUnavailableVariant(code: string, message: string): boolean {
  if (code !== 'model_unavailable' || SLOT_PATTERN.test(message)) return false
  return Object.values(llmErrorMessageVariants.model_unavailable ?? {}).includes(message)
}

/**
 * Compute the display shape for an LLM error.
 *
 * `message` is the generic code→display copy (stable, user-friendly, never
 * leaks provider internals), with three exceptions: a message the server flags
 * `provider_message`, a catalogue variant of `model_unavailable` (see
 * `isModelUnavailableVariant`), and `delegated_task_limit`. That last code is
 * emitted only by the delegation controller; its only variable fields are
 * task label/id, child session id, and the limit that fired. Showing that
 * controller-owned message lets an operator correlate concurrent delegated
 * work. `detail` is included ONLY when BOTH
 * `verboseChatEnabled` is true AND `le.detail` is a non-empty string —
 * otherwise it is `undefined`, and the renderer must omit the "Technical
 * details" disclosure entirely (not just hide it).
 *
 * The typed `LLMErrorReplay` (replay path) carries no `detail` field, so
 * for replay frames `detail` is always `undefined` regardless of the
 * verbose preference — this is by design (history never persists provider
 * internals).
 */
export function getLLMErrorDisplay(
  le: {
    code: string
    message: string
    retryable: boolean
    detail?: string
    /** Notifications spec §11.4 item 4: the server assembled this message with every slot filled. */
    message_assembled?: boolean
    /** Notifications spec §7.4: the provider's own words, extracted and masked by the server. */
    provider_says?: string
  },
  verboseChatEnabled: boolean,
): { message: string; detail?: string; providerSays?: string } {
  const delegatedLimitMessage = le.message.trim()
  // MAJ-104/C-14 — subtype trust gate: the SPA renders the server-assembled
  // `le.message` ONLY when the entry carries the explicit `message_assembled`
  // subtype flag — never keyed on error code alone. The own-limiter persists
  // `rate_limited` rows with its internal text ("rate limit:
  // llm_calls_per_minute (retry after Ns)") and NO flag, so that text can
  // never reach a bubble — live or replayed. The kept `delegated_task_limit`
  // exception is unchanged (controller-authored, always user-facing).
  // Notifications spec §11.4 item 4: the flag means "assembled with every
  // slot filled" for ANY code, so judge_conclusion_failed is no longer
  // excluded: its server sentence names the recorded reason.
  const providerMessageTrusted =
    le.message_assembled === true && delegatedLimitMessage.length > 0
  const delegatedLimitTrusted =
    le.code === 'delegated_task_limit' && delegatedLimitMessage.length > 0
  const trusted = providerMessageTrusted || delegatedLimitTrusted
  // #1857 D-A (chief ruling B): a trusted message that still carries a
  // literal slot was not filled by the server. It is rejected and takes the
  // untrusted path. Live and replay share this function, so both are guarded.
  // At most one guard line is written per call, however many checks fire.
  const trustedHasSlot = trusted && SLOT_PATTERN.test(le.message)
  let message: string
  if ((trusted && !trustedHasSlot) || isModelUnavailableVariant(le.code, le.message)) {
    message = le.message
  } else {
    const fallback = catalogueMessage(le.code)
    if (trustedHasSlot || fallback.guarded) warnSlotGuard(le.code)
    message = fallback.text
  }
  // Trim before the emptiness check — a whitespace-only detail carries no
  // information and would render as a blank "Technical details" disclosure.
  // Mirrors the renderer's own trim guard on `message.errorDetail`.
  const rawDetail = typeof le.detail === 'string' ? le.detail.trim() : ''
  const detail =
    verboseChatEnabled && rawDetail.length > 0 ? le.detail : undefined
  const providerSays = providerSaysForMainLine(le.provider_says, message)
  return {
    message,
    ...(detail ? { detail } : {}),
    ...(providerSays !== undefined ? { providerSays } : {}),
  }
}

/** Notifications spec §13.3: the provider's words on a main line are cut at 300 code points. */
export const PROVIDER_SAYS_MAX_CODE_POINTS = 300

/**
 * §13.3: cuts `text` at 300 code points (never inside a surrogate pair) and
 * adds "…" when cut. Cutting an already cut text changes nothing, so the
 * adapter and the renderer may both apply it.
 */
export function cutProviderSays(text: string): string {
  const codePoints = Array.from(text)
  if (codePoints.length <= PROVIDER_SAYS_MAX_CODE_POINTS) return text
  if (codePoints.length === PROVIDER_SAYS_MAX_CODE_POINTS + 1 && codePoints[PROVIDER_SAYS_MAX_CODE_POINTS] === '…') return text
  return `${codePoints.slice(0, PROVIDER_SAYS_MAX_CODE_POINTS).join('')}…`
}

/**
 * §11.1 "Provider message" / VOICE rule 3: the provider's own words, cut for
 * the main line, when they are not already part of `mainText`. A
 * server-assembled sentence (§11.4) usually quotes them itself; quoting them
 * a second time would repeat them. Returns undefined when there is nothing to
 * add: no words, blank words, or words the main line already carries. The
 * browser adds only the quote marks, never wording of its own.
 */
export function providerSaysForMainLine(providerSays: string | undefined, mainText: string): string | undefined {
  if (typeof providerSays !== 'string') return undefined
  const trimmed = providerSays.trim()
  if (trimmed.length === 0) return undefined
  const cut = cutProviderSays(trimmed)
  const withoutEllipsis = cut.endsWith('…') ? cut.slice(0, -1) : cut
  if (mainText.includes(trimmed) || mainText.includes(withoutEllipsis)) return undefined
  return cut
}

/** §7.4 `failure_class` in technical-details words. */
const FAILURE_CLASS_LABEL: Record<'network' | 'api', string> = {
  network: 'network (the provider could not be reached)',
  api: 'API (the provider answered with an error)',
}

/** One "Failure class: …" technical-details line, or undefined. Shared by the error and retry lines. */
export function failureClassDetail(failureClass: unknown): string | undefined {
  return isFailureClass(failureClass) ? `Failure class: ${FAILURE_CLASS_LABEL[failureClass]}` : undefined
}

/**
 * Notifications spec §12.2 L3/L9: the technical facts of an LLM error for the
 * "Technical details" disclosure (Verbose collapsed, Debug open, never at
 * Normal): the failure class, the HTTP status, the request ID and the masked
 * live `detail`.
 * One fact per line; undefined when there is none. The main line never shows
 * these (VOICE rule 6).
 */
export function llmErrorTechnicalDetails(le: {
  failure_class?: 'network' | 'api'
  detail?: string
  // `host` is accepted and not listed: the server sentence already names it.
  facts?: { request_id?: string; http_status?: number; host?: string }
}): string | undefined {
  const lines: string[] = []
  const failureClass = failureClassDetail(le.failure_class)
  if (failureClass !== undefined) lines.push(failureClass)
  // L3 / VS-2: the provider's HTTP status, sent live only (§11.4 item 5).
  const httpStatus = le.facts?.http_status
  if (typeof httpStatus === 'number') lines.push(`HTTP status: ${httpStatus}`)
  const requestId = le.facts?.request_id
  if (typeof requestId === 'string' && requestId.trim().length > 0) lines.push(`Request ID: ${requestId}`)
  const detail = typeof le.detail === 'string' ? le.detail.trim() : ''
  if (detail.length > 0) lines.push(formatErrorDetail(detail))
  return lines.length > 0 ? lines.join('\n') : undefined
}

// ─── Safe optional accessors ─────────────────────────────────────────────────
//
// Legacy frames (pre-ADR-051 backend, or frames that never carried the
// typed payload — e.g. a cancel-ack synthesized on the gateway side) don't
// have `payload.llm_error`. These accessors cast `unknown` → typed and
// return `undefined` for any shape mismatch, so the reducer's fallback to
// `frame.message` stays a one-liner.
//
// The shape guards are deliberately permissive (object + a string `code`):
// they only exist to confirm a typed payload is present, not to validate
// its full contract — Zod already did that at the WS boundary.

function isTypedLLMError(value: unknown): value is {
  code: string
  message: string
  retryable: boolean
  detail?: string
  message_assembled?: boolean
  provider_says?: string
  failure_class?: unknown
  facts?: GeneratedLLMError['facts']
} {
  if (typeof value !== 'object' || value === null) return false
  const v = value as Record<string, unknown>
  return typeof v.code === 'string' && typeof v.message === 'string' && typeof v.retryable === 'boolean'
}

/**
 * Read the typed `payload.llm_error` off a live `ErrorFrame`-shaped value.
 * Returns the (narrowed) `LLMError` shape when present and well-formed, else
 * `undefined`. The input is `unknown` so callers can pass a raw `frame`
 * without first narrowing the frame union.
 */
export function readLLMErrorFromFrame(frame: unknown): LLMError | undefined {
  if (typeof frame !== 'object' || frame === null) return undefined
  const f = frame as { payload?: unknown }
  const payload = f.payload
  if (typeof payload !== 'object' || payload === null) return undefined
  const p = payload as { llm_error?: unknown }
  if (!isTypedLLMError(p.llm_error)) return undefined
  // `detail` / `message_assembled` / `facts` are optional on the wire; copy
  // each through only when present (message_assembled only when true —
  // MAJ-104's trust flag is meaningful only in its affirmative form).
  const le = p.llm_error
  return {
    code: le.code as LLMErrorCode,
    message: le.message,
    retryable: le.retryable,
    ...(typeof le.detail === 'string' ? { detail: le.detail } : {}),
    ...(le.message_assembled === true ? { message_assembled: true as const } : {}),
    // Notifications spec §7.4: the provider's own words and the failure class.
    ...(typeof le.provider_says === 'string' ? { provider_says: le.provider_says } : {}),
    ...(isFailureClass(le.failure_class) ? { failure_class: le.failure_class } : {}),
    ...(le.facts ? { facts: le.facts } : {}),
  }
}

/**
 * Read the typed `payload.llm_error` off a `ReplayErrorFrame`-shaped value.
 * Replay payloads have no `detail`, so the returned shape is the narrower
 * `LLMErrorReplay`. Returns `undefined` for legacy frames / shape mismatch.
 */
export function readLLMErrorFromReplayFrame(frame: unknown): LLMErrorReplay | undefined {
  if (typeof frame !== 'object' || frame === null) return undefined
  const f = frame as { payload?: unknown }
  const payload = f.payload
  if (typeof payload !== 'object' || payload === null) return undefined
  const p = payload as { llm_error?: unknown }
  if (!isTypedLLMError(p.llm_error)) return undefined
  const le = p.llm_error
  return {
    code: le.code as LLMErrorCode,
    message: le.message,
    retryable: le.retryable,
    ...(le.message_assembled === true ? { message_assembled: true as const } : {}),
    // Notifications spec §7.4: provider_says and failure_class are persisted
    // and replayed (§11.4 item 5).
    ...(typeof le.provider_says === 'string' ? { provider_says: le.provider_says } : {}),
    ...(isFailureClass(le.failure_class) ? { failure_class: le.failure_class } : {}),
  }
}

function isFailureClass(value: unknown): value is 'network' | 'api' {
  return value === 'network' || value === 'api'
}

/**
 * Read the optional `entry_id` off a replay/error frame. Used for live↔replay
 * dedup so a live error bubble that already rendered isn't duplicated when
 * history is reloaded. Returns `undefined` for frames without one.
 */
export function readEntryIdFromFrame(frame: unknown): string | undefined {
  if (typeof frame !== 'object' || frame === null) return undefined
  const f = frame as { entry_id?: unknown }
  return typeof f.entry_id === 'string' ? f.entry_id : undefined
}

/**
 * D5 fix (UAT "Site 3") — a legacy/synthesized `ErrorFrame` (no typed
 * `llm_error` payload — an auth-handshake rejection, a workspace-setup
 * kickoff reject, a gateway-synthesized cancel-ack, etc.) falls back to the
 * raw wire `message` for display in `store/chat.ts`'s `case 'error'`. Most
 * of those ARE deliberately-authored, human-readable strings (see the
 * `Message:` literals in pkg/gateway/websocket.go) — but a raw Go-internal/
 * protocol string can still reach this fallback: an unwrapped backend error,
 * or any future ErrorFrame the backend hasn't wrapped in the typed payload
 * yet. This is the safety net for that path — it collapses anything that
 * LOOKS like internal protocol/Go-error shape into a generic, human message
 * instead of showing it verbatim:
 *   - a `{"type":"..."}` JSON-ish wire frame accidentally strung into the
 *     message field instead of being parsed, or
 *   - the Go `<component>: <verb...>` error-wrapping convention (a single
 *     lowercase/snake_case/dotted identifier immediately followed by
 *     `": "`, e.g. "browser_control: attach before requesting control",
 *     "browser_attach: agent_id and session_id are required") — a
 *     deliberately-authored user-facing sentence never starts this way (see
 *     the `Message:` literals above — "cancel failed: ...", "workspace
 *     setup has already run", etc. all have a SPACE, not a bare identifier,
 *     before their first colon or none at all), so this is a conservative,
 *     low-false-positive signal.
 *
 * The concrete leaking strings this UAT finding traced (the WS auth-
 * handshake rejection messages) were fixed at their SOURCE — see
 * `wsAuthErrBadFirstFrame`/`wsAuthErrInvalidToken`/`wsAuthErrNoUsers` in
 * pkg/gateway/websocket.go — this function is defense-in-depth for anything
 * else that reaches the same raw-fallback path.
 */
export function sanitizeLegacyErrorMessage(raw: string): string {
  const trimmed = raw.trim()
  if (trimmed === '') return raw
  if (/^\{"type"\s*:/.test(trimmed)) return 'Something went wrong — please try again.'
  if (/^[a-z][a-z0-9_]*(\.[a-z0-9_]+)*:\s/.test(trimmed)) return 'Something went wrong — please try again.'
  return raw
}

/**
 * C-21/OBS-102 — the error `detail` renders as INERT TEXT (a single React
 * text node inside a "Technical details" disclosure's <pre>), never
 * interpreted as HTML or markdown. The ONLY rendering behaviour is the JSON
 * pretty-print: when the FULL detail string parses as JSON, it is
 * re-stringified with a 2-space indent; anything else stays byte-identical
 * raw text. The try/catch is the gate — a string that merely LOOKS JSON-ish
 * ({"a": cut off, JSON5, a bare quoted string) falls through to raw, so the
 * disclosure never mangles a non-JSON provider payload. Shared by both
 * disclosure sites (MessageItem.tsx live path, ChatScreen.tsx
 * VirtualAssistantMessageRow replay path) — one formatter, never two.
 */
export function formatErrorDetail(detail: string): string {
  const trimmed = detail.trim()
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      return JSON.stringify(JSON.parse(detail), null, 2)
    } catch {
      // Not JSON — fall through to byte-identical raw text.
    }
  }
  return detail
}
