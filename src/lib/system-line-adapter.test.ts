// system-line-adapter.test.ts — notifications spec §11.2: every carrier maps
// to SystemLine props through ONE adapter module ("one table, unit-tested row
// by row"). RED (landing 2 UI): the module does not exist yet — every test in
// this file is COMPILE-RED on `src/lib/system-line-adapter.ts` until the
// frontend Opus lands it (the same pattern ProviderRetryIndicator.test.tsx
// used in the provider-messages RED wave). The seam name is this test's PIN:
// `carrierToSystemLine(carrier, ctx?)` in src/lib/system-line-adapter.ts,
// next to the other pure carrier→display mapping (src/lib/llm-error.ts).
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §11.2 table: per-carrier line type / in progress / min level / action.
//   - §7.6: SystemLineAction kinds with their required ids; "Navigation never
//     trusts a carried id … Ids are never parsed from text and no session id
//     is fabricated" — an action whose required id has no carrier source is
//     not emitted (a switch_model without session_id is contract-invalid).
//   - §11.4 item 4 (trust): the SPA shows `message` only when
//     `message_assembled` is true — the judge_conclusion_failed exclusion is
//     REMOVED at landing 2; the own-limiter's internal rate_limited row never
//     carries the flag and never renders as the main line.
//   - §13.2 + §11.2 row 1: turn_canceled renders as info "You stopped this
//     reply."; fallback note: Normal while the turn runs, verbose after it
//     ends (D75/L8); context notice: normal while happening, verbose after.
//
// Open points reported to team-lead (NOT pinned here beyond what the spec
// states): (1) §11.2's "Open settings (judge_time_limit)" names no §7.6 kind
// — only the action's EXISTENCE is asserted; (2) the fallback row's "Pick a
// new model" cell names no kind — switch_model is pinned as the nearest kind,
// label read literally; (3) the RestartInterruptedNotice / UnavailableChatNotice
// / delegation / goal-ack / clear-context rows have store-internal carriers —
// GREEN's adapter table must cover them; no fixture here invents their shapes.

import { describe, it, expect } from 'vitest'
import { carrierToSystemLine } from './system-line-adapter'
import type {
  ErrorFrame,
  ProviderRetryFrame,
  ProviderFallbackFrame,
  ProviderFallbackNote,
  RateLimitFrame,
  ContextWindowNoticeFrame,
  CancelStageFrame,
  GoalOutcomeFrame,
  HelperEventFrame,
  BrowserHandoverNoticeFrame,
  SystemLineFrame,
} from '@/lib/api/generated/asyncapi-types'

const TURN_RUNNING = { turnRunning: true }
const TURN_ENDED = { turnRunning: false }

// §13.2 N2 lines — the server's finished sentences.
const NETWORK_RETRY_TEXT = "I can't reach OpenRouter: connection refused."
const ERROR_TEXT =
  'OpenRouter (api.openrouter.ai) answered with an error: "Insufficient balance". Fix: retry in a moment; if it repeats, switch model.'

function errorFrame(code: string, overrides: Record<string, unknown> = {}): ErrorFrame {
  return {
    type: 'error',
    session_id: 'sess-adapter',
    message: 'x',
    payload: {
      llm_error: {
        code,
        message: code === 'judge_conclusion_failed' ? 'The Judge could not conclude: its reason was recorded.' : ERROR_TEXT,
        retryable: false,
        message_assembled: true,
        facts: { provider: 'OpenRouter', model: 'deepseek/deepseek-v4.1-flash', host: 'api.openrouter.ai' },
      },
    },
    ...overrides,
  } as unknown as ErrorFrame
}

// ── Row: ErrorFrame / ReplayErrorFrame with LLMError ───────────────────────

describe('§11.2 adapter — ErrorFrame/ReplayErrorFrame (turn ended in failure)', () => {
  it('a provider code maps to an error line at Normal with the Switch model action carrying the frame session', () => {
    const line = carrierToSystemLine(errorFrame('network'))
    expect(line).not.toBeNull()
    expect(line!.line_type).toBe('error')
    expect(line!.in_progress).not.toBe(true)
    expect(line!.min_level).toBe('normal')
    expect(line!.action).toEqual({ kind: 'switch_model', label: 'Switch model', session_id: 'sess-adapter' })
  })

  it.each([
    'provider_rejected', 'rate_limited', 'model_retired', 'bad_model', 'media_unsupported',
    'request_too_large', 'context_too_long', 'content_policy', 'network', 'provider_error', 'unknown',
  ] as const)('code %s gets the Switch model action (§11.2 action column)', (code) => {
    expect(carrierToSystemLine(errorFrame(code))!.action?.kind).toBe('switch_model')
  })

  it.each([
    'provider_auth_failed', 'quota_billing', 'needs_provider', 'model_route_unavailable', 'context_window_unknown',
  ] as const)('code %s gets the Open provider settings action (§11.2 action column)', (code) => {
    expect(carrierToSystemLine(errorFrame(code))!.action?.kind).toBe('open_provider_settings')
  })

  it('judge_time_limit gets an action (§11.2 "Open settings") — the §7.6 kind is an open point, only existence is pinned', () => {
    expect(carrierToSystemLine(errorFrame('judge_time_limit'))!.action).not.toBeNull()
    expect(carrierToSystemLine(errorFrame('judge_time_limit'))!.action).toBeDefined()
  })

  it('delegated_task_limit gets the Open task action', () => {
    expect(carrierToSystemLine(errorFrame('delegated_task_limit'))!.action?.kind).toBe('open_task')
  })

  it('a code with "none otherwise" (turn_timed_out) gets no action', () => {
    expect(carrierToSystemLine(errorFrame('turn_timed_out'))!.action).toBeUndefined()
  })

  it('an unknown future code gets no action ("none otherwise", unchanged from round 0)', () => {
    expect(carrierToSystemLine(errorFrame('brand_new_code'))!.action).toBeUndefined()
  })

  it('turn_canceled maps to info "You stopped this reply." (§11.2 row 1)', () => {
    const line = carrierToSystemLine(errorFrame('turn_canceled'))
    expect(line!.line_type).toBe('info')
    expect(line!.text).toBe('You stopped this reply.')
    expect(line!.min_level).toBe('normal')
  })

  it('a switch_model code with NO session on the frame emits no action — §7.6 forbids fabricating the required id', () => {
    const line = carrierToSystemLine(errorFrame('network', { session_id: undefined }))
    expect(line!.line_type).toBe('error')
    expect(line!.action).toBeUndefined()
  })

  it('§11.4 item 4: judge_conclusion_failed with message_assembled shows the server message — the exclusion is removed at landing 2', () => {
    const line = carrierToSystemLine(errorFrame('judge_conclusion_failed'))
    expect(line!.text).toBe('The Judge could not conclude: its reason was recorded.')
  })

  it('§11.4 item 4 (R2-MAJ-007): the unflagged own-limiter rate_limited row is never the main line — its catalogue copy shows instead', () => {
    const internalRow = {
      type: 'error',
      session_id: 'sess-adapter',
      message: 'x',
      payload: {
        llm_error: {
          code: 'rate_limited',
          message: 'rate limit: llm_calls_per_minute (retry after 30s)',
          retryable: true,
          facts: {},
        },
      },
    } as unknown as ErrorFrame
    // Spec §11.4 item 4 (notifications-spec.md line 994 at 095a8520b): text
    // that did not pass the assembly — the own limiter's internal
    // rate_limited row — never carries the flag and is never shown as the
    // main line; the code's catalogue copy shows instead. Literal pin (CA
    // ruling 21:17Z, option (a)): contracts/components/schemas/LLMError.yaml
    // line 128 at 095a8520b (rate_limited message, no facts). The expected
    // text is never read from the generated catalogue constant — that would
    // pass by construction.
    const line = carrierToSystemLine(internalRow)
    expect(line!.text).toBe('The model provider is limiting requests. Retry in a moment, or switch model.')
    expect(line!.text).not.toBe('rate limit: llm_calls_per_minute (retry after 30s)')
    expect(line!.text).not.toContain('llm_calls_per_minute')
    expect(line!.line_type).toBe('warning')
  })

  it('every mapped line carries the §7.5 stable line_id — the id the de-dup and the in-place update key on (presence pinned; the per-carrier derivation is GREEN\'s table)', () => {
    const line = carrierToSystemLine(errorFrame('network'))!
    expect(typeof line.line_id).toBe('string')
    expect(line.line_id.length).toBeGreaterThan(0)
  })

  it('§11.2 error row: provider_says and details ride the mapped line as component-props fields (the §7.5 component-props set the CA trim kept on the component)', () => {
    const frame = errorFrame('http_status', {
      payload: {
        llm_error: {
          code: 'http_status',
          message: 'OpenRouter answered with an error.',
          retryable: false,
          message_assembled: true,
          provider_says: 'Insufficient balance',
          detail: 'http_status=402 request_id=req-1',
          facts: { provider: 'OpenRouter', host: 'api.openrouter.ai' },
        },
      },
    })
    const line = carrierToSystemLine(frame)!
    expect(line.provider_says).toBe('Insufficient balance')
    expect(line.details).toBe('http_status=402 request_id=req-1')
  })
})

// ── Row: ProviderRetryFrame ────────────────────────────────────────────────

describe('§11.2 adapter — ProviderRetryFrame', () => {
  const frame: ProviderRetryFrame = {
    type: 'provider_retry',
    session_id: 'sess-adapter',
    turn_id: 'turn-r',
    provider: 'OpenRouter',
    model: 'deepseek/deepseek-v4.1-flash',
    retry_at: '2026-12-03T09:14:08Z',
    retry_after_seconds: 8,
    sent_at: '2026-12-03T09:14:00Z',
    attempt: 2,
    max_attempts: 5,
    error_code: 'network',
    text: NETWORK_RETRY_TEXT,
  }

  it('maps to an in-progress warning at Normal (every level while the turn waits) with no action', () => {
    const line = carrierToSystemLine(frame)!
    expect(line.line_type).toBe('warning')
    expect(line.in_progress).toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })

  it('the line text is the frame text — the retry clause is composed at render from the typed facts (§7.4 R2-MAJ-006)', () => {
    expect(carrierToSystemLine(frame)!.text).toBe(NETWORK_RETRY_TEXT)
    expect(carrierToSystemLine(frame)!.text).not.toContain('Retrying in')
  })
})

// ── Row: ProviderFallbackFrame live / ProviderFallbackNote replay ──────────

describe('§11.2 adapter — fallback note (live frame and persisted note)', () => {
  const liveFrame: ProviderFallbackFrame = {
    type: 'provider_fallback',
    session_id: 'sess-adapter',
    turn_id: 'turn-f',
    answered_model: 'deepseek/deepseek-v4.1-flash',
    unavailable_model: 'openrouter/example-nonexistent',
    unavailable_code: 'model_retired',
    text: 'openrouter/example-nonexistent is not served, so I switched to deepseek/deepseek-v4.1-flash.',
  }
  const note: ProviderFallbackNote = {
    type: 'replay_provider_fallback',
    session_id: 'sess-adapter',
    entry_id: 'entry-f',
    timestamp: '2026-12-03T09:20:00Z',
    answered_model: 'deepseek/deepseek-v4.1-flash',
    unavailable_model: 'openrouter/example-nonexistent',
    unavailable_code: 'model_retired',
    message: 'openrouter/example-nonexistent is not served, so I switched to deepseek/deepseek-v4.1-flash.',
  }

  it('info line, not in progress, Normal while the turn runs (D75/L8)', () => {
    const line = carrierToSystemLine(liveFrame, TURN_RUNNING)!
    expect(line.line_type).toBe('info')
    expect(line.in_progress).not.toBe(true)
    expect(line.min_level).toBe('normal')
  })

  it('verbose after the reply ends — the fallback note hides at Normal once the reply ends (D75 b)', () => {
    expect(carrierToSystemLine(liveFrame, TURN_ENDED)!.min_level).toBe('verbose')
    expect(carrierToSystemLine(note, TURN_ENDED)!.min_level).toBe('verbose')
  })

  it('live text is the frame text; replay text is the persisted message — the same bytes (§7.4)', () => {
    expect(carrierToSystemLine(liveFrame)!.text).toBe(liveFrame.text)
    expect(carrierToSystemLine(note)!.text).toBe(note.message)
  })

  it('Pick a new model action only when the unavailable code is model_retired (§11.2 action column)', () => {
    expect(carrierToSystemLine(liveFrame)!.action?.kind).toBe('switch_model')
    expect(carrierToSystemLine(liveFrame)!.action?.label).toBe('Pick a new model')
    expect(carrierToSystemLine({ ...liveFrame, unavailable_code: 'rate_limited' })!.action).toBeUndefined()
  })
})

// ── Row: RateLimitFrame (own limiter, SEC-26) ──────────────────────────────

describe('§11.2 adapter — RateLimitFrame', () => {
  const frame: RateLimitFrame = {
    type: 'rate_limit',
    session_id: 'sess-adapter',
    scope: 'agent',
    resource: 'llm_calls_per_minute',
    policy_rule: 'agent-default',
    retry_after_seconds: 30,
  }

  it('warning, in progress until retry_after, at Normal, no action', () => {
    const line = carrierToSystemLine(frame)!
    expect(line.line_type).toBe('warning')
    expect(line.in_progress).toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })
})

// ── Row: ContextWindowNoticeFrame ──────────────────────────────────────────

describe('§11.2 adapter — ContextWindowNoticeFrame', () => {
  const frame: ContextWindowNoticeFrame = {
    type: 'context_window_notice',
    session_id: 'sess-adapter',
    turn_id: 'turn-c',
    agent_id: 'mia',
    entry_id: 'entry-c',
    timestamp: '2026-12-03T09:00:00Z',
    notice: { kind: 'mid_turn', message: 'Compacting the conversation.' },
  }

  it('info, in progress during compaction, Normal while happening', () => {
    const line = carrierToSystemLine(frame, TURN_RUNNING)!
    expect(line.line_type).toBe('info')
    expect(line.in_progress).toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })

  it('verbose after (§11.2: "normal while happening; verbose after")', () => {
    expect(carrierToSystemLine(frame, TURN_ENDED)!.min_level).toBe('verbose')
  })
})

// ── Row: CancelStageFrame ──────────────────────────────────────────────────

describe('§11.2 adapter — CancelStageFrame', () => {
  const frame: CancelStageFrame = {
    type: 'cancel_stage',
    session_id: 'sess-adapter',
    stage: 'graceful',
  }

  it('info, in progress, Normal, no action', () => {
    const line = carrierToSystemLine(frame)!
    expect(line.line_type).toBe('info')
    expect(line.in_progress).toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })
})

// ── Row: goal outcome entry ────────────────────────────────────────────────

describe('§11.2 adapter — goal outcome by ending', () => {
  const frame = (ending: GoalOutcomeFrame['outcome']['ending']): GoalOutcomeFrame => ({
    type: 'goal_outcome',
    session_id: 'sess-adapter',
    message_id: 'msg-goal',
    outcome: {
      goal_id: 'goal-1',
      goal_text: 'write the report',
      ending,
      rounds_used: 2,
      max_rounds: 4,
      ended_at: '2026-12-03T09:00:00Z',
    },
  })

  it.each([
    ['met', 'resolved'],
    ['rounds_exhausted', 'warning'],
    ['other', 'warning'],
    ['stopped_by_user', 'info'],
  ] as const)('ending %s → line type %s at Normal (L2), no action', (ending, lineType) => {
    const line = carrierToSystemLine(frame(ending))!
    expect(line.line_type).toBe(lineType)
    expect(line.in_progress).not.toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })
})

// ── Row: helper event entry ────────────────────────────────────────────────

describe('§11.2 adapter — helper event', () => {
  const frame = (kind: HelperEventFrame['helper_event']['kind']): HelperEventFrame => ({
    type: 'helper_event',
    session_id: 'sess-adapter',
    message_id: 'msg-helper',
    helper_event: {
      helper_session_id: 'sess-helper',
      kind,
      text: 'Helper update.',
      created_at: '2026-12-03T09:00:00Z',
    },
  })

  it('a finished helper event is an info line at Normal', () => {
    const line = carrierToSystemLine(frame('finished'))!
    expect(line.line_type).toBe('info')
    expect(line.min_level).toBe('normal')
  })

  it('a failed helper event is a warning line at Normal', () => {
    const line = carrierToSystemLine(frame('failed'))!
    expect(line.line_type).toBe('warning')
    expect(line.min_level).toBe('normal')
  })
})

// ── Row: browser handover notice ───────────────────────────────────────────

describe('§11.2 adapter — browser handover notice', () => {
  const frame: BrowserHandoverNoticeFrame = {
    type: 'browser_handover_notice',
    session_id: 'sess-adapter',
    message_id: 'msg-handover',
    text: 'Taking over the browser.',
  }

  it('info, not in progress, Normal, no action', () => {
    const line = carrierToSystemLine(frame)!
    expect(line.line_type).toBe('info')
    expect(line.in_progress).not.toBe(true)
    expect(line.min_level).toBe('normal')
    expect(line.action).toBeUndefined()
  })
})

// ── Row: SystemLineFrame passthrough (§7.5) ────────────────────────────────

describe('§11.2 adapter — SystemLineFrame (the new carriers)', () => {
  const line = {
    line_id: 'sl-stop-1',
    line_type: 'warning',
    text: "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
    min_level: 'normal',
    created_at: '2026-12-03T09:40:00Z',
  } as const

  it('the Stop outcome line passes through as-is: warning, not in progress, Normal, no action (§11.2 Stop row)', () => {
    const frame: SystemLineFrame = { type: 'system_line', session_id: 'sess-adapter', seq: 9, line }
    const mapped = carrierToSystemLine(frame)!
    expect(mapped.line_type).toBe('warning')
    expect(mapped.in_progress).not.toBe(true)
    expect(mapped.min_level).toBe('normal')
    expect(mapped.action).toBeUndefined()
    expect(mapped.text).toBe(line.text)
  })

  it('the retry-outcome record line passes through as resolved at verbose (§11.2 record row, R-SL-5)', () => {
    const frame: SystemLineFrame = {
      type: 'system_line',
      session_id: 'sess-adapter',
      seq: 10,
      line: { ...line, line_id: 'sl-rec-1', line_type: 'resolved', min_level: 'verbose', text: 'Connection to OpenRouter restored after 2 retries (14 s).' },
    }
    const mapped = carrierToSystemLine(frame)!
    expect(mapped.line_type).toBe('resolved')
    expect(mapped.min_level).toBe('verbose')
  })
})
