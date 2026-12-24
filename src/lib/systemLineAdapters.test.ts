// Notifications spec §11.2 (one adapter table maps every existing carrier onto a
// chat line), §11.4 item 4 (which sentence is trusted), §7.6 (ids per action),
// §12.2 rows L8 and L9 (minimum level), S-54, S-55, S-107, S-117 and S-132.
// Test plan T-19: one row per carrier. The `system_overload` row belongs to the
// second step (landing spec §3.1) and is not here.
import { describe, expect, it } from 'vitest'
import { llmErrorCodes, llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'

interface LineAction {
  kind: string
  label: string
  session_id?: string
  turn_id?: string
}
interface Line {
  line_id: string
  line_type: string
  in_progress?: boolean
  text: string
  provider_says?: string
  action?: LineAction
  min_level: string
  created_at?: string
}

const adapterModules = import.meta.glob<{
  carrierToSystemLine?: (carrier: unknown, context?: { turnRunning?: boolean }) => Line | null
}>('./system-line-adapter.ts', { eager: true })

const storeModules = import.meta.glob<{
  handleSystemLineFrame?: (frame: { type: string }) => boolean
  getSystemLines?: (sessionId: string) => readonly Line[]
}>('/src/store/chat/system-lines.ts', { eager: true })

function mapped(carrier: unknown, context?: { turnRunning?: boolean }): Line {
  const adapt = adapterModules['./system-line-adapter.ts']?.carrierToSystemLine
  if (!adapt) {
    throw new Error('BLOCKED: the carrier-to-line adapter is not implemented — required by notifications spec §11.2')
  }
  const result = adapt(carrier, context)
  expect(result, 'the carrier becomes a chat line').not.toBeNull()
  return result as Line
}

/** Everything a reader sees on the main line: the sentence plus any quoted provider words. */
const mainLine = (line: Line) => `${line.text} ${line.provider_says ?? ''}`

describe('a turn that ended in a failure (ErrorFrame, ReplayErrorFrame)', () => {
  const failed = (code: string, extra: Record<string, unknown> = {}) => ({
    type: 'error',
    session_id: 's-1',
    message: 'turn failed',
    payload: { llm_error: { code, message: 'The server sentence.', retryable: false, ...extra } },
  })

  const SWITCH_MODEL = [
    'provider_rejected', 'rate_limited', 'model_retired', 'bad_model', 'media_unsupported', 'request_too_large',
    'context_too_long', 'content_policy', 'network', 'provider_error', 'unknown',
  ]
  const PROVIDER_SETTINGS = [
    'provider_auth_failed', 'quota_billing', 'needs_provider', 'model_route_unavailable', 'context_window_unknown',
  ]
  const WITH_ACTION = [...SWITCH_MODEL, ...PROVIDER_SETTINGS, 'judge_time_limit', 'delegated_task_limit']
  const NO_ACTION = llmErrorCodes.filter((code) => !WITH_ACTION.includes(code))

  it('covers only codes the contract has', () => {
    expect(llmErrorCodes).toEqual(expect.arrayContaining(WITH_ACTION))
    expect(NO_ACTION).toContain('turn_canceled')
  })

  it.each(SWITCH_MODEL)('offers Switch model for %s', (code) => {
    const line = mapped(failed(code))

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.in_progress ?? false).toBe(false)
    expect(line.action).toMatchObject({ kind: 'switch_model', label: 'Switch model', session_id: 's-1' })
  })

  it.each(PROVIDER_SETTINGS)('offers the provider settings for %s', (code) => {
    const line = mapped(failed(code))

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.action?.kind).toBe('open_provider_settings')
  })

  it('names the button Open settings for a rejected key (S-50)', () => {
    expect(mapped(failed('provider_auth_failed')).action?.label).toBe('Open settings')
  })

  it('offers Open settings for the Judge time limit', () => {
    const line = mapped(failed('judge_time_limit'))

    expect(line.line_type).toBe('error')
    expect(line.action).toMatchObject({ kind: 'open_performance_settings', label: 'Open settings' })
  })

  // §7.6: open_task needs workspace_id and task_id, or the button can open
  // nothing. No carrier field supplies them yet, so this row stays red until
  // the contract gives the error frame a source for them.
  it('offers Open task for a delegated task limit', () => {
    const line = mapped(failed('delegated_task_limit'))

    expect(line.line_type).toBe('error')
    expect(line.action, 'Open task with the ids §7.6 requires').toMatchObject({
      kind: 'open_task',
      label: 'Open task',
      workspace_id: expect.any(String),
      task_id: expect.any(String),
    })
  })

  it.each(NO_ACTION.filter((code) => code !== 'turn_canceled'))('offers nothing for %s', (code) => {
    const line = mapped(failed(code))

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.action).toBeUndefined()
  })

  it('reads a stop by the person as a plain note', () => {
    const line = mapped(failed('turn_canceled'))

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text: 'You stopped this reply.' })
    expect(line.action).toBeUndefined()
  })

  it('maps the replayed copy the same way', () => {
    const line = mapped({
      type: 'replay_error',
      session_id: 's-1',
      entry_id: 'e-1',
      timestamp: '2026-01-05T09:00:00Z',
      kind: 'error',
      message: 'turn failed',
      payload: { llm_error: { code: 'provider_auth_failed', message: 'The server sentence.', retryable: false } },
    })

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.action?.kind).toBe('open_provider_settings')
  })

  it('shows the sentence the server assembled (S-132)', () => {
    const sentence = "Omnipus couldn't save the Judge's conclusion: the disk is full."
    const line = mapped(failed('judge_conclusion_failed', { message: sentence, message_assembled: true }))

    expect(line.text).toBe(sentence)
  })

  it('never shows internal text that the server did not assemble (S-132)', () => {
    const internal = 'tool call blocked: policy_rule=agent.max_llm_calls_per_hour scope=agent'
    const line = mapped(failed('rate_limited', { message: internal }))

    expect(line.text).not.toContain('policy_rule')
    expect(line.text).toBe(llmErrorUserMessages.rate_limited)
  })
})

describe('the server waits for a provider (ProviderRetryFrame)', () => {
  const frame = {
    type: 'provider_retry',
    session_id: 's-1',
    turn_id: 't-1',
    provider: 'P',
    model: 'model-a',
    retry_at: '2026-01-05T09:00:08Z',
    retry_after_seconds: 8,
    sent_at: '2026-01-05T09:00:00Z',
    attempt: 2,
    max_attempts: 5,
    error_code: 'network',
    reason: 'connection_refused',
    text: "I can't reach P: connection refused.",
  }

  it('is a warning in progress at every level, with no action', () => {
    const line = mapped(frame, { turnRunning: true })

    expect(line).toMatchObject({ line_type: 'warning', in_progress: true, min_level: 'normal' })
    expect(line.text.startsWith(frame.text), 'the server sentence is shown as sent').toBe(true)
    expect(line.action).toBeUndefined()
  })
})

describe('a backup model answered (ProviderFallbackFrame, replayed note)', () => {
  const SENTENCE = 'model-a was busy, so model-b answered this reply.'
  const live = (extra: Record<string, unknown> = {}) => ({
    type: 'provider_fallback',
    session_id: 's-1',
    turn_id: 't-1',
    answered_model: 'model-b',
    unavailable_model: 'model-a',
    unavailable_code: 'rate_limited',
    provider_says: 'overloaded',
    failure_class: 'api',
    text: SENTENCE,
    ...extra,
  })

  it('shows at Normal while the reply runs and quotes why the first model failed (S-107)', () => {
    const line = mapped(live(), { turnRunning: true })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text: SENTENCE })
    expect(line.in_progress ?? false).toBe(false)
    expect(mainLine(line)).toContain('overloaded')
    expect(line.action).toBeUndefined()
  })

  it('moves to Verbose once the reply has ended', () => {
    expect(mapped(live(), { turnRunning: false }).min_level).toBe('verbose')
  })

  it('offers Pick a new model when the first model was retired', () => {
    const line = mapped(live({ unavailable_code: 'model_retired' }), { turnRunning: true })

    expect(line.action).toMatchObject({ kind: 'switch_model', label: 'Pick a new model' })
  })

  it('shows the persisted note word for word after a reload', () => {
    const line = mapped(
      {
        type: 'replay_provider_fallback',
        session_id: 's-1',
        entry_id: 'e-2',
        timestamp: '2026-01-05T09:00:01Z',
        answered_model: 'model-b',
        unavailable_model: 'model-a',
        unavailable_code: 'rate_limited',
        provider_says: 'rate limit exceeded',
        failure_class: 'api',
        message: SENTENCE,
      },
      { turnRunning: false },
    )

    expect(line).toMatchObject({ line_type: 'info', min_level: 'verbose', text: SENTENCE })
    expect(mainLine(line)).toContain('rate limit exceeded')
  })
})

describe('other live notices', () => {
  it("turns Omnipus's own rate limit into a warning in progress", () => {
    const line = mapped({
      type: 'rate_limit',
      session_id: 's-1',
      scope: 'agent',
      resource: 'llm_calls_per_hour',
      policy_rule: 'agent.max_llm_calls_per_hour',
      retry_after_seconds: 30,
    })

    expect(line).toMatchObject({ line_type: 'warning', in_progress: true, min_level: 'normal' })
    expect(line.action).toBeUndefined()
    expect(line.text.length).toBeGreaterThan(0)
  })

  const contextNotice = {
    type: 'context_window_notice',
    session_id: 's-1',
    turn_id: 't-1',
    agent_id: 'a-1',
    entry_id: 'e-3',
    timestamp: '2026-01-05T09:00:02Z',
    notice: { kind: 'mid_turn', message: 'Older messages were shortened to fit this model.' },
  }

  it('shows a context window notice at Normal while the reply runs', () => {
    const line = mapped(contextNotice, { turnRunning: true })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal' })
    expect(line.text).toContain(contextNotice.notice.message)
  })

  it('keeps a context window notice for Verbose once the reply has ended', () => {
    const line = mapped(contextNotice, { turnRunning: false })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'verbose' })
    expect(line.in_progress ?? false).toBe(false)
  })

  it('shows a Stop in progress', () => {
    const line = mapped({ type: 'cancel_stage', session_id: 's-1', stage: 'graceful' })

    expect(line).toMatchObject({ line_type: 'info', in_progress: true, min_level: 'normal' })
  })

  it.each([
    ['met', 'resolved'],
    ['rounds_exhausted', 'warning'],
    ['other', 'warning'],
    ['stopped_by_user', 'info'],
  ])('shows a goal that ended %s as a %s line', (ending, lineType) => {
    const line = mapped({
      type: 'goal_outcome',
      session_id: 's-1',
      message_id: 'm-1',
      outcome: { goal_id: 'g-1', goal_text: 'Tidy the report', ending, rounds_used: 1, max_rounds: 3, ended_at: '2026-01-05T09:00:03Z' },
    })

    expect(line).toMatchObject({ line_type: lineType, min_level: 'normal' })
    expect(line.in_progress ?? false).toBe(false)
  })

  // §11.2 says "info or warning by event" without naming which event is which.
  it.each([
    'verdict_unmet', 'not_verified', 'stopped', 'restarted', 'resume_refused', 'timed_out', 'finished', 'question',
    'blocker', 'failed',
  ])('shows a helper %s event as an information or warning line', (kind) => {
    const line = mapped({
      type: 'helper_event',
      session_id: 's-1',
      message_id: 'm-2',
      helper_event: { helper_session_id: 's-2', kind, text: `The helper reported ${kind}.`, created_at: '2026-01-05T09:00:04Z' },
    })

    expect(['info', 'warning']).toContain(line.line_type)
    expect(line.min_level).toBe('normal')
    expect(line.text).toContain(`The helper reported ${kind}.`)
  })

  it('shows a browser handover notice as sent', () => {
    const line = mapped({ type: 'browser_handover_notice', session_id: 's-1', message_id: 'm-3', text: 'The browser is yours now.' })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text: 'The browser is yours now.' })
    expect(line.action).toBeUndefined()
  })
})

describe('new lines that only the server writes (SystemLineFrame)', () => {
  const systemLine = (line: Record<string, unknown>) => ({ type: 'system_line', session_id: 's-1', seq: 4, line })

  it.each([
    ['the recovery record, kept for Verbose', 'resolved', 'verbose', 'Connection to P restored after 2 retries (14 s).'],
    ['the Stop outcome (S-117)', 'warning', 'normal', 'Some work could not be stopped.'],
  ])('passes %s through unchanged', (_name, lineType, minLevel, text) => {
    const line = mapped(
      systemLine({ line_id: 'sl-1', line_type: lineType, text, min_level: minLevel, created_at: '2026-01-05T09:00:14Z' }),
    )

    expect(line).toMatchObject({ line_id: 'sl-1', line_type: lineType, text, min_level: minLevel, created_at: '2026-01-05T09:00:14Z' })
    expect(line.in_progress ?? false).toBe(false)
    expect(line.action).toBeUndefined()
  })

  it('shows one line when the same record arrives live and again from history (S-55)', () => {
    const store = storeModules['/src/store/chat/system-lines.ts']
    if (!store?.handleSystemLineFrame || !store.getSystemLines) {
      throw new Error('BLOCKED: the chat line store is not implemented — required by notifications spec §7.5')
    }
    const record = {
      line_id: 'sl-dedupe',
      line_type: 'resolved',
      text: 'Connection to P restored after 1 retries (3 s).',
      min_level: 'verbose',
      created_at: '2026-01-05T09:00:20Z',
    }

    store.handleSystemLineFrame({ type: 'system_line', session_id: 's-dedupe', seq: 9, line: record } as { type: string })
    store.handleSystemLineFrame({
      type: 'system_line',
      session_id: 's-dedupe',
      history_origin: { position: '9', entry_id: 'e-9' },
      line: record,
    } as { type: string })

    expect(store.getSystemLines('s-dedupe')).toHaveLength(1)
    expect(store.getSystemLines('s-dedupe')[0]).toMatchObject({ line_id: 'sl-dedupe', text: record.text })
  })
})

describe('lines the browser makes from what it already has', () => {
  it('offers Retry reply for a reply the restart interrupted', () => {
    const line = mapped({
      type: 'restart_interrupted',
      session_id: 's-1',
      text: 'Omnipus restarted while this reply was running.',
      retry_turn_id: 't-9',
    })

    expect(line).toMatchObject({ line_type: 'warning', min_level: 'normal' })
    expect(line.action).toMatchObject({ kind: 'retry_reply', label: 'Retry reply', session_id: 's-1', turn_id: 't-9' })
  })

  it('shows an unavailable linked chat as an error', () => {
    const line = mapped({ type: 'unavailable_chat', session_id: 's-1', text: 'This chat is not available.' })

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal', text: 'This chat is not available.' })
  })

  it.each([[true], [false]])('shows delegation as an information line, in progress while it runs (%s)', (running) => {
    const line = mapped({ type: 'delegation_line', line_id: 'd-1', text: 'Delegated to Researcher.', running })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal' })
    expect(line.in_progress ?? false).toBe(running)
  })

  it.each([
    ['goal_acknowledgement', 'Goal set.'],
    ['clear_context_divider', 'Context cleared.'],
  ])('shows the %s as a plain information line', (type, text) => {
    const line = mapped({ type, line_id: `${type}-1`, text })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text })
    expect(line.in_progress ?? false).toBe(false)
  })

  it.each([
    ['unreachable', 'warning', true, "Can't reach the server right now. This page reconnects on its own when it's back."],
    ['offline', 'warning', true, "You're offline."],
    ['back', 'resolved', false, 'Up to date'],
  ])('shows the connection %s state as a %s line', (state, lineType, inProgress, text) => {
    const line = mapped({ type: 'connection_line', state, text })

    expect(line).toMatchObject({ line_type: lineType, min_level: 'normal', text })
    expect(line.in_progress ?? false).toBe(inProgress)
  })

  it('shows the step the agent is working on in progress', () => {
    const line = mapped({ type: 'working_step', session_id: 's-1', text: 'Working — reading the CRM export' })

    expect(line).toMatchObject({ line_type: 'info', in_progress: true, min_level: 'normal' })
    expect(line.text).toBe('Working — reading the CRM export')
  })
})
