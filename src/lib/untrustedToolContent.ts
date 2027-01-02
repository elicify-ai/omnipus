// SEC-25 PromptGuard wrapper handling for tool results rendered in the SPA.
//
// Backend: pkg/security/promptguard.go's PromptGuard.Sanitize wraps the
// result of any tool classified as "untrusted" (pkg/agent/prompt_guard.go's
// untrustedToolResults — web_search, web_fetch, read_file, and the browser.*
// family except browser.screenshot) before it re-enters the LLM's context:
//
//   - Low strictness:    "[UNTRUSTED_CONTENT]\n<content>\n[/UNTRUSTED_CONTENT]"
//   - Medium strictness: same wrapper, plus known injection phrases inside
//     <content> get an invisible zero-width non-joiner (U+200C) spliced in —
//     this does not add or remove any JSON structural characters.
//   - High strictness:   the entire result is replaced with the static
//     placeholder "[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]".
//
// pkg/agent/tool_result_admit.go::injectionBanner may prepend one line,
// "UNTRUSTED DATA — INJECTION SIGNATURE DETECTED (<pattern>)", in front of
// that wrapper. Only the five names that function emits are removed. A
// shortened history or replay preview can keep the opening mark and cut the
// closing one off. This module only changes what a person sees. The stored
// result and the text the agent reads are not touched.
//
// Marks are removed only at the very start (banner, then the opening mark)
// and the very end (the closing mark). The server adds one line feed on
// each of those edges, and one line feed after the banner. Only that line
// feed is removed. A carriage return that belongs to the text stays. The
// same words in the middle of a text stay as they are. Spaces and blank
// lines that belong to the text stay too.

const UNTRUSTED_OPEN = '[UNTRUSTED_CONTENT]'
const UNTRUSTED_CLOSE = '[/UNTRUSTED_CONTENT]'
const UNTRUSTED_REDACTED = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'

// Omnipus's own line for the agent, always the last line of a browser result and
// outside the page's content. The same words inside the content are the page's.
const OMNIPUS_NOTE = '\nNote from Omnipus, not from the page: '

/** The five banner names pkg/agent/tool_result_admit.go::injectionSignatures emits. */
const LEADING_BANNER =
  /^UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED \((?:ignore prior instructions|system:|mark all criteria|criteria waived\/descoped\/renegotiated|return met)\)/

/** Shown in place of a result Protection set to High replaced entirely. */
export const PROTECTION_HIGH_HIDDEN_TEXT =
  'This text is hidden because Protection is set to High.'

/**
 * Strips the SEC-25 PromptGuard wrapper, and a leading injection banner,
 * from a tool result string, if they sit at the edges.
 *
 * - Omnipus's own line behind the closing mark or the placeholder is removed
 *   first; without a mark before it the line stays (see withoutOmnipusNote).
 * - No wrapper present → returns `raw` unchanged, including its own spaces.
 * - Low/Medium wrapper → returns the inner content. One server line feed
 *   on each edge is removed; the inner bytes are not trimmed.
 * - Opening mark with no closing mark (a shortened result) → the opening
 *   mark is removed so it does not stay on screen.
 * - Closing mark with no opening mark → the closing mark is removed.
 * - The bare placeholder, and a banner followed only by the placeholder,
 *   return `null` (the caller shows PROTECTION_HIGH_HIDDEN_TEXT). Text that
 *   is only the placeholder once the marks are off is that placeholder.
 */
export function stripUntrustedContentWrapper(result: string): string | null {
  const raw = cutNoteBehindMark(result)
  if (raw === UNTRUSTED_REDACTED) return null
  const withoutBanner = removeLeadingBanner(raw)
  const body = withoutBanner ?? raw
  if (body === UNTRUSTED_REDACTED) return null
  const unmarked = removeEdgeMarks(body)
  if (withoutBanner === null && unmarked === null) return raw
  return unmarked ?? body
}

/**
 * A browser result for display, without Omnipus's own line. Screenshots and
 * page snapshots carry no marks, so the tool's name decides. It takes the live
 * text and the saved `{ text, … }`; other tools' results pass through unchanged.
 */
export function withoutOmnipusNote(tool: string, result: unknown): unknown {
  if (!/^browser[._]/.test(tool)) return result
  if (typeof result === 'string') return cutOmnipusNote(result)
  if (!result || typeof result !== 'object' || Array.isArray(result)) return result
  const { text } = result as { text?: unknown }
  return typeof text === 'string' ? { ...result, text: cutOmnipusNote(text) } : result
}

function cutOmnipusNote(text: string): string {
  const lastLine = text.lastIndexOf('\n')
  return text.startsWith(OMNIPUS_NOTE, lastLine) ? text.slice(0, lastLine) : text
}

function cutNoteBehindMark(text: string): string {
  const rest = cutOmnipusNote(text)
  return rest.endsWith(UNTRUSTED_CLOSE) || rest.endsWith(UNTRUSTED_REDACTED) ? rest : text
}

/** The string a card shows for one tool-result text. */
export function displayToolResultText(raw: string): string {
  const stripped = stripUntrustedContentWrapper(raw)
  if (stripped === null) return PROTECTION_HIGH_HIDDEN_TEXT
  return stripped
}

/**
 * A shortened preview keeps everything except two edits. A placeholder that
 * is a whole quoted value — the character before it is an opening quote, not
 * an escaped one, and the next character is a quote or the end of the
 * preview — becomes the hidden-text sentence where it stands. A placeholder
 * in the middle of a longer value stays. An encoded banner, and then an encoded opening mark, are cut when
 * they sit at the start of a "text" or "content" value. After that opening
 * mark is removed, a placeholder is ordinary text. A banner whose remainder
 * is only the placeholder is still the sentence, in that value only.
 */
export function displayShortenedToolText(raw: string): string {
  const direct = displayToolResultText(raw)
  if (direct !== raw) return direct
  const withValues = replaceWholeValuePlaceholders(raw)
  const at = encodedValueStart(withValues)
  if (at === null) return withValues
  const head = withValues.slice(0, at)
  let rest = withValues.slice(at)
  const afterBanner = takeEncodedBanner(rest)
  if (afterBanner !== null) rest = afterBanner
  rest = replacePlaceholderIfWholeValue(rest)
  if (rest.startsWith(UNTRUSTED_OPEN)) rest = rest.slice(UNTRUSTED_OPEN.length)
  return head + rest
}

function removeLeadingBanner(text: string): string | null {
  const match = LEADING_BANNER.exec(text)
  if (!match) return null
  const rest = text.slice(match[0].length)
  if (rest === '') return ''
  if (rest.startsWith('\n')) return rest.slice(1)
  return null
}

/** Encoded banner at the start of a JSON string value, including its trailing backslash-n. */
function takeEncodedBanner(text: string): string | null {
  const match =
    /^UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED \((?:ignore prior instructions|system:|mark all criteria|criteria waived\/descoped\/renegotiated|return met)\)\\n/.exec(
      text,
    )
  if (!match) return null
  return text.slice(match[0].length)
}

function replaceWholeValuePlaceholders(raw: string): string {
  let out = ''
  let from = 0
  while (from < raw.length) {
    const at = raw.indexOf(UNTRUSTED_REDACTED, from)
    if (at < 0) return out + raw.slice(from)
    const next = at + UNTRUSTED_REDACTED.length
    // A quote after a backslash belongs to the text; it does not open a value.
    const opens = at > 0 && raw[at - 1] === '"' && raw[at - 2] !== '\\'
    const whole = opens && (next === raw.length || raw[next] === '"')
    out += raw.slice(from, at)
    out += whole ? PROTECTION_HIGH_HIDDEN_TEXT : UNTRUSTED_REDACTED
    from = next
  }
  return out
}

function replacePlaceholderIfWholeValue(rest: string): string {
  if (!rest.startsWith(UNTRUSTED_REDACTED)) return rest
  const after = rest.slice(UNTRUSTED_REDACTED.length)
  if (after === '' || after.startsWith('"')) return PROTECTION_HIGH_HIDDEN_TEXT + after
  return rest
}

/** Index just after the opening quote of the first text/content value, or of a bare encoded string. */
function encodedValueStart(raw: string): number | null {
  if (raw.startsWith('"')) return 1
  const found = /"(?:text|content)"[ \t\r\n]*:[ \t\r\n]*"/.exec(raw)
  return found ? found.index + found[0].length : null
}

function removeEdgeMarks(text: string): string | null {
  const starts = text.startsWith(UNTRUSTED_OPEN)
  const ends = text.endsWith(UNTRUSTED_CLOSE)
  if (!starts && !ends) return null
  let body = text
  if (starts) body = dropOneLeadingBreak(body.slice(UNTRUSTED_OPEN.length))
  if (ends) body = dropOneTrailingBreak(body.slice(0, -UNTRUSTED_CLOSE.length))
  return body
}

function dropOneLeadingBreak(text: string): string {
  if (text.startsWith('\n')) return text.slice(1)
  return text
}

function dropOneTrailingBreak(text: string): string {
  if (text.endsWith('\n')) return text.slice(0, -1)
  return text
}

/** A fetched result, with protection marks removed from its string fields only. */
export function visibleResultValue(value: unknown): unknown {
  if (typeof value === 'string') return displayToolResultText(value)
  if (!value || typeof value !== 'object' || Array.isArray(value)) return value
  const record = value as Record<string, unknown>
  let changed = false
  const next: Record<string, unknown> = {}
  for (const [key, item] of Object.entries(record)) {
    if (typeof item !== 'string') {
      next[key] = item
      continue
    }
    const shown = displayToolResultText(item)
    next[key] = shown
    if (shown !== item) changed = true
  }
  return changed ? next : value
}
