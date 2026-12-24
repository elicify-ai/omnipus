// system-lines.contract.test.ts — notifications spec T-48 / DS-FRAME, SPA side,
// for the chat-line shapes of §7.4 and §7.5 (rows 11 and 17 to 19) and the
// outage report of §7.3: one positive and one negative fixture per new frame
// variant and schema, checked by the generated Zod schemas and by the WsFrame
// union the SPA edge validator uses. The Go half is
// pkg/api/generated/system_lines_contract_1604_test.go. A schema that was not
// generated fails its rows by name.

import { describe, it, expect } from 'vitest'
import * as generated from '@/lib/api/generated/schemas'

type Parser = { safeParse: (value: unknown) => { success: boolean } }

function schema(name: string): Parser {
  const found = (generated as Record<string, unknown>)[name] as Parser | undefined
  if (!found) throw new Error(`BLOCKED: ${name} is not generated — required by notifications spec §7.4, §7.5`)
  return found
}

const accepts = (name: string, value: unknown) => expect(schema(name).safeParse(value).success, JSON.stringify(value)).toBe(true)
const refuses = (name: string, value: unknown) => expect(schema(name).safeParse(value).success, JSON.stringify(value)).toBe(false)

function without(value: Record<string, unknown>, key: string): Record<string, unknown> {
  return Object.fromEntries(Object.entries(value).filter(([k]) => k !== key))
}

const line = {
  line_id: 'sl-1',
  line_type: 'warning',
  text: "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
  min_level: 'normal',
  created_at: '2026-01-05T09:00:00Z',
}

const liveFrame = { type: 'system_line', session_id: 'sess-1', seq: 4, line }

const retryFrame = {
  type: 'provider_retry',
  session_id: 'sess-1',
  turn_id: 'turn-1',
  provider: 'openrouter',
  model: 'deepseek/deepseek-v4.1-flash',
  retry_at: '2026-01-05T09:00:08Z',
  retry_after_seconds: 8,
  sent_at: '2026-01-05T09:00:00Z',
  attempt: 2,
  max_attempts: 5,
  error_code: 'network',
  seq: 7,
  text: "I can't reach OpenRouter: connection refused.",
}

const fallbackFrame = {
  type: 'provider_fallback',
  session_id: 'sess-1',
  turn_id: 'turn-1',
  answered_model: 'mock-model-b',
  unavailable_model: 'mock-model-a',
  unavailable_code: 'rate_limited',
  seq: 9,
  text: 'mock-model-a is busy, so mock-model-b answered this reply.',
}

const llmError = {
  code: 'network',
  message: "I can't reach OpenRouter: connection refused.",
  retryable: true,
  provider_says: 'upstream connect error',
  failure_class: 'network',
  message_assembled: true,
}

describe('T-48: chat line shapes (§7.5)', () => {
  it('accepts a line with the five fields of FR-L2-1 and every line type', () => {
    accepts('SystemLine', line)
    for (const lineType of ['info', 'warning', 'error', 'resolved', 'needs_you']) accepts('SystemLine', { ...line, line_type: lineType })
    accepts('SystemLine', { ...line, min_level: 'verbose' })
  })

  it('refuses a line missing a field, with an unknown type or level, or with an extra field', () => {
    for (const field of ['line_id', 'line_type', 'text', 'min_level', 'created_at']) refuses('SystemLine', without(line, field))
    refuses('SystemLine', { ...line, line_type: 'notice' })
    refuses('SystemLine', { ...line, min_level: 'debug' })
    refuses('SystemLine', { ...line, text: '' })
    refuses('SystemLine', { ...line, colour: 'red' })
  })

  it('accepts the live and the historical frame and routes it through WsFrame', () => {
    accepts('SystemLineFrame', liveFrame)
    accepts('SystemLineFrame', { ...without(liveFrame, 'seq'), history_origin: { position: `hp1_${'a'.repeat(43)}` } })
    accepts('WsFrame', liveFrame)
  })

  it('refuses a historical copy without history_origin (DS-FRAME 11) and a frame without its line', () => {
    refuses('SystemLineFrame', without(liveFrame, 'seq'))
    refuses('SystemLineFrame', without(liveFrame, 'line'))
    refuses('WsFrame', without(liveFrame, 'line'))
  })
})

describe('T-48: retry and fallback frames carry the finished sentence (§7.4)', () => {
  it('accepts a retry frame with its sentence and typed facts', () => {
    accepts('ProviderRetryFrame', retryFrame)
    accepts('ProviderRetryFrame', { ...retryFrame, reason: 'connection_refused', http_status: 503, provider_says: 'upstream unavailable' })
  })

  it('refuses a retry frame without text (DS-FRAME 17), with an empty one or one over 4,096', () => {
    refuses('ProviderRetryFrame', without(retryFrame, 'text'))
    refuses('ProviderRetryFrame', { ...retryFrame, text: '' })
    refuses('ProviderRetryFrame', { ...retryFrame, text: 'a'.repeat(4097) })
  })

  it('accepts a fallback frame with its sentence and why the first model failed', () => {
    accepts('ProviderFallbackFrame', { ...fallbackFrame, provider_says: 'Rate limit exceeded', failure_class: 'api' })
  })

  it('refuses a fallback frame without text (DS-FRAME 18)', () => {
    refuses('ProviderFallbackFrame', without(fallbackFrame, 'text'))
    refuses('ProviderFallbackFrame', { ...fallbackFrame, failure_class: 'unknown' })
  })
})

describe('T-48: the provider error payload (§7.4)', () => {
  const live = { ...llmError, facts: { provider: 'OpenRouter', model: 'deepseek/deepseek-v4.1-flash', http_status: 503, host: 'openrouter.ai' } }

  it('accepts the new fields live', () => {
    accepts('LLMError', live)
  })

  it('refuses the removed provider_message flag (DS-FRAME 19) and values outside their bounds', () => {
    accepts('LLMError', live) // premise: each refusal below must be about its own change
    refuses('LLMError', { ...live, provider_message: true })
    refuses('LLMError', { ...live, failure_class: 'unknown' })
    refuses('LLMError', { ...live, facts: { host: 'h'.repeat(254) } })
  })

  it('replays provider_says, failure_class, host and message_assembled, and nothing live-only', () => {
    const replay = { ...llmError, facts: { host: 'openrouter.ai' } }
    accepts('LLMErrorReplay', replay)
    refuses('LLMErrorReplay', { ...replay, provider_message: true })
    refuses('LLMErrorReplay', { ...replay, detail: 'HTTP 503' })
    refuses('LLMErrorReplay', { ...replay, facts: { http_status: 503 } })
    refuses('LLMErrorReplay', { ...replay, facts: { request_id: 'r-1' } })
  })
})

describe('T-48: history and the outage report', () => {
  it('keeps the line shape on a REST history message', () => {
    const message = { id: 'm-1', timestamp: '2026-01-05T09:00:00Z', agent_id: 'mia', type: 'system', system_subtype: 'system_line', system_line: line }
    accepts('Message', message)
    refuses('Message', { ...message, system_line: without(line, 'text') })
  })

  // §7.3 also closes the object (no free-text field). The browser only sends this
  // type and the generated REST Zod objects are not strict, so that rule is checked
  // against the schema itself by the Go half (TestChatLineContract_ConnectionOutageReport).
  it('accepts an outage report and refuses a missing field, an unknown kind or a negative count', () => {
    const report = {
      report_id: '8f14e45f-ceea-4123-9e7a-1234567890ab',
      kind: 'server_unreachable',
      started_at: '2026-01-05T09:00:00Z',
      last_confirmed_at: '2026-01-05T08:59:59Z',
      ended_at: '2026-01-05T09:00:40Z',
      reconnect_attempts: 3,
      page_reloaded: false,
    }
    accepts('ConnectionOutageReport', report)
    for (const field of Object.keys(report)) refuses('ConnectionOutageReport', without(report, field))
    refuses('ConnectionOutageReport', { ...report, kind: 'wifi_off' })
    refuses('ConnectionOutageReport', { ...report, reconnect_attempts: -1 })
  })
})
