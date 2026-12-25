// Notifications spec §11.2 (one adapter table maps every existing carrier onto a
// chat line), §11.4 (which sentence is trusted, the saved backup note), §7.6 (ids
// per action), §12.2 rows L8 and L9 (minimum level), S-54, S-55, S-107 and S-117.
// Test plan T-19: one row per carrier. The `system_overload` row belongs to the
// second step (landing spec §3.1) and is not here.
//
// Where the other §11.2 rows are tested: the retry line in
// ProviderRetryIndicator.test.tsx, the failed reply's live and reloaded routes in
// FailedReply.system-line.test.tsx, and which sentence a failed reply may show
// (S-132) in llm-error.test.ts.
import { describe, expect, it } from 'vitest'
import { llmErrorCodes } from '@/lib/api/generated/llm-error-messages'
import { getMessages, useChatStore } from '@/store/chat'
import type { DelegationEventKind } from './delegationEvents.types'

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
  failedReplyToSystemLine?: (
    message: { id: string; content?: string; errorCode?: string },
    sessionId: string | undefined,
  ) => Line
  fallbackNoteToSystemLine?: (
    messageId: string,
    note: { message: string; pickNewModelHint?: boolean; providerSays?: string },
    sessionId: string | undefined,
    turnRunning: boolean,
  ) => Line | null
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

/** The line of a failed reply the chat already holds (live or reloaded), in chat s-1. */
function failedReply(errorCode: string, content = 'The server sentence.'): Line {
  const adapt = adapterModules['./system-line-adapter.ts']?.failedReplyToSystemLine
  if (!adapt) {
    throw new Error('BLOCKED: the failed-reply line is not implemented — required by notifications spec §11.2')
  }
  return adapt({ id: 'm-err', content, errorCode }, 's-1')
}

/** The line of a saved backup-model note, in chat s-1. */
function fallbackNote(
  note: { message: string; pickNewModelHint?: boolean; providerSays?: string },
  turnRunning: boolean,
): Line {
  const adapt = adapterModules['./system-line-adapter.ts']?.fallbackNoteToSystemLine
  if (!adapt) {
    throw new Error('BLOCKED: the backup-model note line is not implemented — required by notifications spec §11.2')
  }
  const result = adapt('n-1', note, 's-1', turnRunning)
  expect(result, 'the note becomes a chat line').not.toBeNull()
  return result as Line
}

/** Feeds one server frame about a backup model into the chat store and returns the note it saved. */
function noteFromStore(sessionId: string, frame: Record<string, unknown>) {
  useChatStore.getState().handleFrame({ ...frame, session_id: sessionId } as never)
  const bucket = useChatStore.getState().sessionsById[sessionId]
  const note = bucket ? getMessages(bucket).find((message) => message.providerFallbackNote) : undefined
  if (!note?.providerFallbackNote) throw new Error('the chat store keeps no backup-model note for this frame')
  return note.providerFallbackNote
}

/** Everything a reader sees on the main line: the sentence plus any quoted provider words. */
const mainLine = (line: Line) => `${line.text} ${line.provider_says ?? ''}`

describe('a turn that ended in a failure (the failed reply)', () => {
  const SWITCH_MODEL = [
    'provider_rejected', 'rate_limited', 'model_retired', 'bad_model', 'media_unsupported', 'request_too_large',
    'context_too_long', 'content_policy', 'network', 'provider_error', 'unknown',
  ]
  const PROVIDER_SETTINGS = [
    'provider_auth_failed', 'quota_billing', 'needs_provider', 'model_route_unavailable', 'context_window_unknown',
  ]
  // `judge_time_limit` has no action: the limit is only in config.json, which no
  // screen shows. `delegated_task_limit` is reserved and has no producer
  // (§13.7), so it has none either (notifications-spec.md §11.2).
  const WITH_ACTION = [...SWITCH_MODEL, ...PROVIDER_SETTINGS]
  const NO_ACTION = llmErrorCodes.filter((code) => !WITH_ACTION.includes(code))

  it('covers only codes the contract has', () => {
    expect(llmErrorCodes).toEqual(expect.arrayContaining(WITH_ACTION))
    expect(NO_ACTION).toContain('turn_canceled')
  })

  it.each(SWITCH_MODEL)('offers Switch model for %s', (code) => {
    const line = failedReply(code)

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.in_progress ?? false).toBe(false)
    expect(line.action).toMatchObject({ kind: 'switch_model', label: 'Switch model', session_id: 's-1' })
  })

  it.each(PROVIDER_SETTINGS)('offers the provider settings for %s', (code) => {
    const line = failedReply(code)

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.action?.kind).toBe('open_provider_settings')
  })

  it('names the button Open provider settings for a rejected key (§11.2)', () => {
    expect(failedReply('provider_auth_failed').action?.label).toBe('Open provider settings')
  })

  it.each(NO_ACTION.filter((code) => code !== 'turn_canceled'))('offers nothing for %s', (code) => {
    const line = failedReply(code)

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal' })
    expect(line.action).toBeUndefined()
  })

  it('reads a stopped turn as a plain note (§11.2, 2026-12-24)', () => {
    const line = failedReply('turn_canceled', 'This turn was stopped before it finished.')

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text: 'This turn was stopped before it finished.' })
    expect(line.action).toBeUndefined()
  })
})

describe('a backup model answered (the saved note)', () => {
  const SENTENCE = 'model-a was busy, so model-b answered this reply.'
  const fallback = {
    type: 'provider_fallback',
    turn_id: 't-1',
    answered_model: 'model-b',
    unavailable_model: 'model-a',
    unavailable_code: 'rate_limited',
    failure_class: 'api',
  }

  it('shows at Normal while the reply runs and quotes why the first model failed (S-107)', () => {
    const line = fallbackNote({ message: SENTENCE, providerSays: 'overloaded' }, true)

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal', text: SENTENCE })
    expect(line.in_progress ?? false).toBe(false)
    expect(mainLine(line)).toContain('overloaded')
    expect(line.action).toBeUndefined()
  })

  it('moves to Verbose once the reply has ended', () => {
    expect(fallbackNote({ message: SENTENCE }, false).min_level).toBe('verbose')
  })

  it('offers Pick a new model when the first model was retired', () => {
    const note = noteFromStore('s-retired', { ...fallback, unavailable_code: 'model_retired', text: SENTENCE })

    const line = fallbackNote(note, true)

    expect(line.action).toMatchObject({ kind: 'switch_model', label: 'Pick a new model' })
  })

  it('shows the persisted note word for word after a reload', () => {
    // The saved message is the server's finished sentence, quoting the first
    // model's error (§11.4 items 3 and 5).
    const saved = 'Answered by the Fallback model (model-b) because model-a was unavailable: "rate limit exceeded".'
    const note = noteFromStore('s-reload', {
      ...fallback,
      type: 'replay_provider_fallback',
      entry_id: 'e-2',
      timestamp: '2026-01-05T09:00:01Z',
      provider_says: 'rate limit exceeded',
      message: saved,
    })

    const line = fallbackNote(note, false)

    expect(line).toMatchObject({ line_type: 'info', min_level: 'verbose', text: saved })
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

  it('shows a context window notice at Normal while the reply runs, not in progress', () => {
    const line = mapped(contextNotice, { turnRunning: true })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'normal' })
    expect(line.text).toContain(contextNotice.notice.message)
    // §11.2 ContextWindowNoticeFrame row: there is no start or end signal, so
    // the line never shows as running.
    expect(line.in_progress ?? false).toBe(false)
  })

  it('keeps a context window notice for Verbose once the reply has ended', () => {
    const line = mapped(contextNotice, { turnRunning: false })

    expect(line).toMatchObject({ line_type: 'info', min_level: 'verbose' })
    expect(line.in_progress ?? false).toBe(false)
  })

  it('makes no line for a Stop stage: the stop button shows it (§11.2, row struck 2026-12-24)', () => {
    const adapt = adapterModules['./system-line-adapter.ts']?.carrierToSystemLine
    if (!adapt) {
      throw new Error('BLOCKED: the carrier-to-line adapter is not implemented — required by notifications spec §11.2')
    }

    expect(adapt({ type: 'cancel_stage', session_id: 's-1', stage: 'graceful' }) ?? null).toBeNull()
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

  // §11.2: the line type follows the helper event kind.
  it.each([
    ['verdict_unmet', 'warning'], ['not_verified', 'warning'], ['resume_refused', 'warning'],
    ['timed_out', 'warning'], ['blocker', 'warning'], ['failed', 'warning'],
    ['stopped', 'info'], ['restarted', 'info'], ['finished', 'info'], ['question', 'info'],
  ])('shows a helper %s event with line type %s', (kind, lineType) => {
    const line = mapped({
      type: 'helper_event',
      session_id: 's-1',
      message_id: 'm-2',
      helper_event: { helper_session_id: 's-2', kind, text: `The helper reported ${kind}.`, created_at: '2026-01-05T09:00:04Z' },
    })

    expect(line.line_type).toBe(lineType)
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
  const restartNotice = { type: 'restart_interrupted', session_id: 's-1', text: 'Omnipus restarted while this reply was running.' }

  it('gives the restart-interrupted notice no action of its own: the notice keeps its own button (§11.2)', () => {
    const line = mapped(restartNotice)

    expect(line.action).toBeUndefined()
    expect(line).toMatchObject({ min_level: 'normal', text: restartNotice.text })
    expect(line.in_progress ?? false).toBe(false)
  })

  // §11.2 lists this row as a warning line, while §11.1 LK-3 gives a restart
  // cut-off the error sign. This case follows the §11.2 table until the spec
  // settles the two.
  it('draws the restart-interrupted notice as a warning line (§11.2 row "Restart-interrupted notice")', () => {
    expect(mapped(restartNotice)).toMatchObject({ line_type: 'warning', min_level: 'normal' })
  })

  it('shows an unavailable linked chat as an error', () => {
    const line = mapped({ type: 'unavailable_chat', session_id: 's-1', text: 'This chat is not available.' })

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal', text: 'This chat is not available.' })
  })

  // §11.2 delegation line: the line type follows the event kind, and each line
  // reports one event, so it is never in progress.
  const DELEGATION_LINE_TYPES: Record<DelegationEventKind, 'warning' | 'resolved' | 'info'> = {
    stopped: 'warning', refused: 'warning', bash_failed: 'warning',
    finished: 'resolved', bash_finished: 'resolved',
    delegated: 'info', started: 'info', steered: 'info', answered: 'info', cancelled: 'info',
    follow_up: 'info', bash_launched: 'info', bash_stopped: 'info',
  }

  it.each(Object.entries(DELEGATION_LINE_TYPES))('shows a %s delegation event as a %s line, not in progress', (kind, lineType) => {
    const line = mapped({ type: 'delegation_line', line_id: 'd-1', text: 'Delegated to Researcher.', kind })

    expect(line).toMatchObject({ line_type: lineType, min_level: 'normal', text: 'Delegated to Researcher.' })
    expect(line.in_progress ?? false).toBe(false)
    expect(line.action).toBeUndefined()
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

  // §11.1 LK-8: once the page has stopped trying, the line carries the error
  // sign; a device that is offline keeps the offline sentence.
  it('shows the connection as an error line once the page has stopped trying', () => {
    const text = "Can't reach the server, and this page has stopped trying. Check that Omnipus is running, then try again."
    const line = mapped({ type: 'connection_line', state: 'gave_up', text })

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal', text })
    expect(line.in_progress ?? false).toBe(false)
  })

  it('keeps the offline sentence on an error line when the device is offline after the page stopped trying', () => {
    const text = "Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept."
    const line = mapped({ type: 'connection_line', state: 'gave_up_offline', text })

    expect(line).toMatchObject({ line_type: 'error', min_level: 'normal', text })
  })

  it('shows the step the agent is working on in progress', () => {
    const line = mapped({ type: 'working_step', session_id: 's-1', text: 'Working — reading the CRM export' })

    expect(line).toMatchObject({ line_type: 'info', in_progress: true, min_level: 'normal' })
    expect(line.text).toBe('Working — reading the CRM export')
  })
})
