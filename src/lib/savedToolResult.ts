/**
 * The saved form of a tool result, read the way the live frame carried it.
 *
 * A saved history page carries a tool result as `{ text }`, plus
 * `error: true` on a failure (pkg/agent/tool_result_transcript.go::
 * projectRecordedResult, pkg/agent/delegate_result.go). The text is what the
 * live `tool_call_result` frame carried bare (#2059 VA-01c: after a reload the
 * refusal lost its reason, background commands lost their lines and their
 * Activity rows, and a queued run read as delegated, because the envelope,
 * not its text, was parsed).
 *
 * Single level and narrow: only an object whose keys are exactly `text`
 * (a string) and optionally `error` is unwrapped. Anything else, including
 * a result with media or any other key, passes through unchanged.
 */
export function savedResultText(result: unknown): unknown {
  if (!result || typeof result !== 'object' || Array.isArray(result)) return result
  const record = result as Record<string, unknown>
  const envelope = typeof record.text === 'string' && Object.keys(record).every((key) => key === 'text' || key === 'error')
  return envelope ? record.text : result
}

/**
 * Preview metadata feeds the thumbnail group, not the tool row's result text.
 * A record without `text` had an empty result: pkg/agent/document_preview_display.go::
 * previewToolRecord leaves the key out then. Live, that result is ''.
 */
export function savedDocumentPreviewText(toolName: string, result: unknown): string | undefined {
  if (toolName !== 'preview_document' || !result || typeof result !== 'object' || Array.isArray(result)) return undefined
  const record = result as Record<string, unknown>
  if (record.presentation !== 'page_thumbnails') return undefined
  if (record.text === undefined) return ''
  return typeof record.text === 'string' ? record.text : undefined
}

/**
 * The structured payload inside a saved FAILURE envelope, for readers that
 * match a result object (the refusal sentinels). Live, a structured refusal
 * arrives as the object, and the gateway builds that object only for a failed
 * call (pkg/gateway/websocket_forward_hub.go::hubToolExecEnd); saved, it is
 * that object's JSON as the text of { error: true, text }. So only an
 * envelope whose `error` is boolean true and whose text is a JSON object is
 * opened. A successful call's { text } stays as it is even when its text looks
 * like a refusal (a command that printed one, review F4), exactly as live.
 */
export function savedResultObject(result: unknown): unknown {
  const text = savedResultText(result)
  if (text === result || typeof text !== 'string') return result
  if ((result as Record<string, unknown>).error !== true) return result
  try {
    const value: unknown = JSON.parse(text.trim())
    return value && typeof value === 'object' && !Array.isArray(value) ? value : result
  } catch {
    // Not JSON: the envelope holds prose, which no sentinel matches.
    return result
  }
}
