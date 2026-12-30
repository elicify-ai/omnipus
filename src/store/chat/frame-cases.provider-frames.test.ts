// frame-cases.provider-frames.test.ts: provider-messages spec §8 failover-chain
// frame reducers — provider-frames.ts::handleProviderFrame — driven through the
// REAL useChatStore.handleFrame (frame-cases.catchup.test.ts precedent, not a
// hand-rolled reducer double). Expected values derive from the spec (§6 exact
// templates, §7.4, MIN-104 qualifier, D12 hint gate) and from the notifications
// spec §11.4 item 5 and S-107 (one note per turn, unavailable model and
// answering model; the frame is sent on every fallback) — never from the
// implementation under test.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from './store'
import { useSessionStore } from '@/store/session'
import { logDiagnostic } from '@/lib/telemetry'
import { assembleFallbackNoteMessage } from './slices/provider-frames'
import type { ServerFrame } from '@/lib/ws'
import type { ProviderStatusFrame } from '@/lib/api/generated/asyncapi-types'

// Partial module mock: the telemetry sink is a process edge (mock at edges
// only) — everything else in the module stays real. logDiagnostic is a no-op
// in test mode, so a spy is the only way to observe the skip was logged.
vi.mock('@/lib/telemetry', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/telemetry')>()
  return { ...actual, logDiagnostic: vi.fn() }
})

const SID = 'session-provider-frames'

// Spec §6 exact template (derived from the spec table row, not the code):
// "Answered by the Fallback model ({answered_model}) because
// {unavailable_model} was unavailable." — never "backup".
const EXPECTED_NOTE_TEXT =
  'Answered by the Fallback model (fallback-x) because primary-y was unavailable.'

beforeEach(() => {
  vi.mocked(logDiagnostic).mockClear()
  useSessionStore.setState({ activeSessionId: SID })
  useChatStore.setState({ sessionsById: {}, messages: [], messagesById: {} } as never)
})

function bucket() {
  return useChatStore.getState().sessionsById[SID]
}

/** All fallback notes visible in the bucket, in message order. */
function fallbackNotes() {
  const b = bucket()
  return b.messageOrder
    .map((id) => b.messagesById[id])
    .filter((m) => m.providerFallbackNote != null)
    .map((m) => ({ id: m.id, content: m.content, note: m.providerFallbackNote }))
}

function providerRetryFrame(fields: {
  seq: number
  turnId?: string
  provider?: string
  model?: string
  attempt?: number
  errorCode?: string
}): ServerFrame {
  return {
    type: 'provider_retry',
    session_id: SID,
    turn_id: fields.turnId ?? 'turn-1',
    provider: fields.provider ?? 'openrouter',
    model: fields.model ?? 'glm-5.3-flash',
    retry_at: '2026-09-27T00:00:30Z',
    retry_after_seconds: 30,
    sent_at: '2026-09-27T00:00:00Z',
    attempt: fields.attempt ?? 2,
    max_attempts: 3,
    error_code: fields.errorCode ?? 'rate_limited',
    seq: fields.seq,
  } as unknown as ServerFrame
}

function providerFallbackFrame(fields: {
  seq: number
  turnId?: string
  answered?: string
  unavailable?: string
  code?: 'rate_limited' | 'model_retired'
  /** The server's own note sentence, when the frame carries one. */
  text?: string
}): ServerFrame {
  return {
    type: 'provider_fallback',
    session_id: SID,
    turn_id: fields.turnId ?? 'turn-1',
    answered_model: fields.answered ?? 'fallback-x',
    unavailable_model: fields.unavailable ?? 'primary-y',
    unavailable_code: fields.code ?? 'rate_limited',
    ...(fields.text ? { text: fields.text } : {}),
    seq: fields.seq,
  } as unknown as ServerFrame
}

function replayFallbackFrame(fields: {
  entryId: string
  timestamp?: string
  answered?: string
  unavailable?: string
  message?: string
  code?: 'rate_limited' | 'model_retired'
  /** The turn the saved note belongs to (its own turn_id); absent on older notes. */
  turnId?: string
}): ServerFrame {
  return {
    type: 'replay_provider_fallback',
    session_id: SID,
    entry_id: fields.entryId,
    timestamp: fields.timestamp ?? '2026-09-27T00:00:00Z',
    answered_model: fields.answered ?? 'fallback-x',
    unavailable_model: fields.unavailable ?? 'primary-y',
    unavailable_code: fields.code ?? 'rate_limited',
    message: fields.message ?? EXPECTED_NOTE_TEXT,
    ...(fields.turnId ? { turn_id: fields.turnId } : {}),
  } as unknown as ServerFrame
}

describe('provider_retry — fact threading (§7.1 item 3 / §8 item 2)', () => {
  it('threads every frame fact into ProviderRetryEventData; receivedAt is a real client-clock instant (C-11)', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1 }))

    const ev = bucket().providerRetryEvent
    expect(ev).toEqual({
      turnId: 'turn-1',
      provider: 'openrouter',
      model: 'glm-5.3-flash',
      retryAt: '2026-09-27T00:00:30Z',
      sentAt: '2026-09-27T00:00:00Z',
      receivedAt: expect.any(String),
      attempt: 2,
      maxAttempts: 3,
      errorCode: 'rate_limited',
    })
    // C-11: the receipt anchor exists and parses as an instant (client clock
    // at reducer entry — its exact value is nondeterministic by design).
    expect(Number.isNaN(Date.parse(ev!.receivedAt))).toBe(false)
  })

  it('MIN-104: same turn + same provider + model switch carries previousProvider/previousModel', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, model: 'glm-5.3-flash' }))
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 2, model: 'glm-5.3-air' }))

    expect(bucket().providerRetryEvent).toEqual({
      turnId: 'turn-1',
      provider: 'openrouter',
      model: 'glm-5.3-air',
      retryAt: '2026-09-27T00:00:30Z',
      sentAt: '2026-09-27T00:00:00Z',
      receivedAt: expect.any(String),
      attempt: 2,
      maxAttempts: 3,
      errorCode: 'rate_limited',
      previousProvider: 'openrouter',
      previousModel: 'glm-5.3-flash',
    })
  })

  it('MIN-104: a provider switch within the turn carries NO previous candidate', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, provider: 'openrouter', model: 'glm-5.3-flash' }))
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 2, provider: 'anthropic', model: 'claude-x' }))

    expect(bucket().providerRetryEvent).toEqual({
      turnId: 'turn-1',
      provider: 'anthropic',
      model: 'claude-x',
      retryAt: '2026-09-27T00:00:30Z',
      sentAt: '2026-09-27T00:00:00Z',
      receivedAt: expect.any(String),
      attempt: 2,
      maxAttempts: 3,
      errorCode: 'rate_limited',
    })
  })

  it("MIN-104: a NEW turn's first frame carries no qualifier (no previous candidate at all)", () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, model: 'glm-5.3-flash' }))
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 2, turnId: 'turn-2', model: 'glm-5.3-air' }))

    expect(bucket().providerRetryEvent).toEqual({
      turnId: 'turn-2',
      provider: 'openrouter',
      model: 'glm-5.3-air',
      retryAt: '2026-09-27T00:00:30Z',
      sentAt: '2026-09-27T00:00:00Z',
      receivedAt: expect.any(String),
      attempt: 2,
      maxAttempts: 3,
      errorCode: 'rate_limited',
    })
  })

  it('MIN-104: same turn + same provider + SAME model (attempt N+1 of one candidate) carries no qualifier', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, attempt: 2 }))
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 2, attempt: 3 }))

    expect(bucket().providerRetryEvent).toEqual({
      turnId: 'turn-1',
      provider: 'openrouter',
      model: 'glm-5.3-flash',
      retryAt: '2026-09-27T00:00:30Z',
      sentAt: '2026-09-27T00:00:00Z',
      receivedAt: expect.any(String),
      attempt: 3,
      maxAttempts: 3,
      errorCode: 'rate_limited',
    })
  })
})

describe('provider_fallback — live path, one note per turn and model pair (notifications spec §11.4 item 5, S-107)', () => {
  it('appends exactly one §6 note; a repeat frame for the SAME pair in ONE turn adds no second note', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10 }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 11 }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(1)
    expect(notes[0].content).toBe(EXPECTED_NOTE_TEXT)
    expect(notes[0].note).toStrictEqual({ message: EXPECTED_NOTE_TEXT })
    expect(bucket().providerRetryEvent).toBeNull()
  })

  it('S-107: the same pair in a later turn of the same chat gets its own note, each with its own cause', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, turnId: 'turn-1', text: 'Note quoting "overloaded".' }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 11, turnId: 'turn-2', text: 'Note quoting "rate limit exceeded".' }))

    const notes = fallbackNotes()
    expect(notes.map((n) => n.content)).toStrictEqual(['Note quoting "overloaded".', 'Note quoting "rate limit exceeded".'])
  })

  it('a changed pair appends a second note (only a pair change re-notes, §7.4/D17)', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10 }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 11, unavailable: 'primary-z' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(2)
    expect(notes[0].content).toBe('Answered by the Fallback model (fallback-x) because primary-y was unavailable.')
    expect(notes[1].content).toBe('Answered by the Fallback model (fallback-x) because primary-z was unavailable.')
  })

  it('a note already shown by replay is not added again by a live frame of the same turn (no double note after a load)', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1', turnId: 'turn-1' }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, turnId: 'turn-1' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(1)
    // The survivor is the REPLAYED row — proving the live frame appended nothing.
    expect(notes[0].id).toBe('e1')
  })

  it('S-107: after a replayed note, a later turn with the same pair still gets its own note', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1', turnId: 'turn-1' }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, turnId: 'turn-2' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(2)
    expect(notes[0].id).toBe('e1')
    expect(notes[1].content).toBe(EXPECTED_NOTE_TEXT)
  })

  it('S-107: the saved note replayed while the live one is shown adds no second note (reconnect)', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, turnId: 'turn-1' }))
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1', turnId: 'turn-1' }))

    expect(fallbackNotes().map((n) => n.content)).toStrictEqual([EXPECTED_NOTE_TEXT])
  })

  it('S-107: a saved note without a turn id never hides a live note by its model pair', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1' }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, turnId: 'turn-1' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(2)
    expect(notes[0].id).toBe('e1')
  })

  it('S-107: saved notes without a turn id are told apart by their entry id, not their pair', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1' }))
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e2' }))
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1' }))

    expect(fallbackNotes().map((n) => n.id)).toStrictEqual(['e1', 'e2'])
  })

  it('S-107: two saved notes for the same pair from different turns both show after a reload', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1', turnId: 'turn-1', message: 'Note quoting "overloaded".' }))
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e2', turnId: 'turn-2', message: 'Note quoting "rate limit exceeded".' }))

    expect(fallbackNotes().map((n) => [n.id, n.content])).toStrictEqual([
      ['e1', 'Note quoting "overloaded".'],
      ['e2', 'Note quoting "rate limit exceeded".'],
    ])
  })

  it('a deduped repeat still clears the retry-indicator slot (the guard dedupes the note, not the frame)', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 5 }))
    expect(bucket().providerRetryEvent).not.toBeNull()
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 6 }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 7 }))

    expect(bucket().providerRetryEvent).toBeNull()
    expect(fallbackNotes()).toHaveLength(1)
  })

  it('contract violation: a frame missing answered_model is skipped + logged, and renders no invented copy', () => {
    const violated = {
      type: 'provider_fallback',
      session_id: SID,
      turn_id: 'turn-1',
      answered_model: undefined,
      unavailable_model: 'primary-y',
      unavailable_code: 'rate_limited',
      seq: 10,
    } as unknown as ServerFrame
    useChatStore.getState().handleFrame(violated)

    expect(fallbackNotes()).toHaveLength(0)
    expect(vi.mocked(logDiagnostic)).toHaveBeenCalledWith('chatProviderFallbackNoteSkipped', {
      sessionId: SID,
      turnId: 'turn-1',
    })
    expect(bucket().providerRetryEvent).toBeNull()
  })

  it('D12: pickNewModelHint is set only when unavailable_code is model_retired', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, code: 'model_retired' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(1)
    expect(notes[0].note).toStrictEqual({ message: EXPECTED_NOTE_TEXT, pickNewModelHint: true })
  })

  it('D12 negative: a rate_limited fallback carries no pickNewModelHint key at all', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10, code: 'rate_limited' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(1)
    // toStrictEqual: distinguishes key-absent from key-present-undefined —
    // the hint must be absent, not merely falsy.
    expect(notes[0].note).toStrictEqual({ message: EXPECTED_NOTE_TEXT })
  })

  it('D17: a pair that changes only in the ANSWERED model is a fresh pair (a different model answering re-notes)', () => {
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 10 }))
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 11, answered: 'fallback-w' }))

    const notes = fallbackNotes()
    expect(notes).toHaveLength(2)
    expect(notes[1].content).toBe('Answered by the Fallback model (fallback-w) because primary-y was unavailable.')
  })

  it('a live frame deduped as the FIRST fallback still clears the retry-indicator slot (replay-seeded pair)', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 5 }))
    expect(bucket().providerRetryEvent).not.toBeNull()
    // The replay carrier renders the note and seeds the guard; it does not
    // touch the live retry slot.
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1', turnId: 'turn-1' }))
    expect(bucket().providerRetryEvent).not.toBeNull()
    useChatStore.getState().handleFrame(providerFallbackFrame({ seq: 6 }))

    // Deduped (same turn and pair) — yet the frame itself still clears the slot.
    expect(bucket().providerRetryEvent).toBeNull()
    expect(fallbackNotes()).toHaveLength(1)
  })
})

describe('replay_provider_fallback — persisted-note carrier (FB-2)', () => {
  it('renders the persisted note exactly; a duplicate carrier (same entry_id) appends nothing (idempotence guard)', () => {
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1' }))
    useChatStore.getState().handleFrame(replayFallbackFrame({ entryId: 'e1' }))

    expect(fallbackNotes()).toHaveLength(1)
    expect(bucket().messagesById['e1']).toEqual({
      id: 'e1',
      role: 'system',
      content: EXPECTED_NOTE_TEXT,
      timestamp: '2026-09-27T00:00:00Z',
      status: 'done',
      isStreaming: false,
      providerFallbackNote: { message: EXPECTED_NOTE_TEXT },
    })
  })

  it('a carrier missing message AND both models is skipped + logged (no invented copy)', () => {
    const violated = {
      type: 'replay_provider_fallback',
      session_id: SID,
      entry_id: 'e-skip',
      timestamp: '2026-09-27T00:00:00Z',
      message: '',
    } as unknown as ServerFrame
    useChatStore.getState().handleFrame(violated)

    expect(fallbackNotes()).toHaveLength(0)
    expect(vi.mocked(logDiagnostic)).toHaveBeenCalledWith('chatProviderFallbackNoteSkipped', {
      sessionId: SID,
      entryId: 'e-skip',
    })
  })
})

describe('provider_retry — error_code threading (issues #1280/#1478 wording round)', () => {
  it('threads the frame error_code into ProviderRetryEventData (the indicator words the cause from it)', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, errorCode: 'network' }))

    expect(bucket().providerRetryEvent).toEqual(
      expect.objectContaining({ errorCode: 'network' }),
    )
  })

  it('threads rate_limited (the gateway maps the C-8 "rate_limit" reason before the frame ships)', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1, errorCode: 'rate_limited' }))

    expect(bucket().providerRetryEvent).toEqual(expect.objectContaining({ errorCode: 'rate_limited' }))
  })
})

describe('provider_status — waiting shows the notice, responding clears it, recovered clears it and notes recovery (issues #1478/#1280)', () => {
  function providerStatusFrame(fields: {
    seq: number
    state: 'waiting' | 'responding' | 'recovered'
    turnId?: string
    silentSince?: string
    stallAt?: string
    retries?: number
  }): ServerFrame {
    return {
      type: 'provider_status',
      session_id: SID,
      turn_id: fields.turnId ?? 'turn-1',
      state: fields.state,
      sent_at: '2026-09-27T00:00:40Z',
      ...(fields.silentSince != null ? { silent_since: fields.silentSince } : {}),
      ...(fields.stallAt != null ? { stall_at: fields.stallAt } : {}),
      ...(fields.retries != null ? { retries: fields.retries } : {}),
      seq: fields.seq,
    } as unknown as ServerFrame
  }

  it('waiting stores the notice facts; receivedAt is a real client-clock instant (C-11)', () => {
    useChatStore.getState().handleFrame(
      providerStatusFrame({
        seq: 1,
        state: 'waiting',
        silentSince: '2026-09-27T00:00:10Z',
        stallAt: '2026-09-27T00:05:10Z',
      }),
    )

    const ev = bucket().providerStatusEvent
    expect(ev).toEqual({
      state: 'waiting',
      turnId: 'turn-1',
      silentSince: '2026-09-27T00:00:10Z',
      stallAt: '2026-09-27T00:05:10Z',
      sentAt: '2026-09-27T00:00:40Z',
      receivedAt: expect.any(String),
    })
    expect(Number.isNaN(Date.parse(ev!.receivedAt))).toBe(false)
  })

  it('waiting with no known silence limit stores no stallAt key at all', () => {
    useChatStore.getState().handleFrame(
      providerStatusFrame({ seq: 1, state: 'waiting', silentSince: '2026-09-27T00:00:10Z' }),
    )

    expect(bucket().providerStatusEvent).toEqual({
      state: 'waiting',
      turnId: 'turn-1',
      silentSince: '2026-09-27T00:00:10Z',
      sentAt: '2026-09-27T00:00:40Z',
      receivedAt: expect.any(String),
    })
    expect(bucket().providerStatusEvent).not.toHaveProperty('stallAt')
  })

  it('waiting stores the frame attempt and max_attempts when the generated frame carries both (issue #1664 B3, CHECK F2)', () => {
    // CHECK F2 (round 3): the round-2 waiting fixture never supplied the new
    // fields and its expected state never asserted them, so deleting the
    // frame→store transfer (mutant m05) passed 29/29. This test feeds a
    // GENERATED-TYPE waiting frame carrying both values through the real
    // store and asserts both survive into the slot the screen reads.
    const frame: ProviderStatusFrame = {
      type: 'provider_status',
      session_id: SID,
      turn_id: 'turn-1664-b3',
      state: 'waiting',
      sent_at: '2026-09-27T00:00:40Z',
      silent_since: '2026-09-27T00:00:10Z',
      stall_at: '2026-09-27T00:00:17Z',
      attempt: 1,
      max_attempts: 3,
      seq: 1,
    }
    useChatStore.getState().handleFrame(frame)

    const ev = bucket().providerStatusEvent
    expect(ev?.attempt).toBe(1)
    expect(ev?.maxAttempts).toBe(3)
    expect(ev?.turnId).toBe('turn-1664-b3')
  })

  it('waiting advances from attempt 1 through attempts 2 and 3 of 3 from successive generated frames (issue #1664 R3-10)', () => {
    for (const attempt of [1, 2, 3]) {
      const frame: ProviderStatusFrame = {
        type: 'provider_status',
        session_id: SID,
        turn_id: 'turn-1664-later-attempts',
        state: 'waiting',
        sent_at: '2026-09-27T00:00:40Z',
        silent_since: '2026-09-27T00:00:10Z',
        stall_at: '2026-09-27T00:00:17Z',
        attempt,
        max_attempts: 3,
        seq: attempt,
      }
      useChatStore.getState().handleFrame(frame)
      const ev = bucket().providerStatusEvent
      expect(ev?.attempt, `waiting frame ${attempt} must replace the preceding count`).toBe(attempt)
      expect(ev?.maxAttempts).toBe(3)
      expect(ev?.turnId).toBe('turn-1664-later-attempts')
    }
  })

  it('responding clears the waiting notice', () => {
    useChatStore.getState().handleFrame(
      providerStatusFrame({ seq: 1, state: 'waiting', silentSince: '2026-09-27T00:00:10Z' }),
    )
    expect(bucket().providerStatusEvent).not.toBeNull()
    useChatStore.getState().handleFrame(providerStatusFrame({ seq: 2, state: 'responding' }))

    expect(bucket().providerStatusEvent).toBeNull()
  })

  // Notifications spec §11.3: the server saves the one recovered record line,
  // so the browser adds no note of its own on recovery.
  it('recovered clears BOTH the waiting notice and a stale provider_retry line, and adds no message', () => {
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 1 }))
    expect(bucket().providerRetryEvent).not.toBeNull()
    useChatStore.getState().handleFrame(
      providerStatusFrame({ seq: 2, state: 'waiting', silentSince: '2026-09-27T00:00:10Z' }),
    )
    // The announced retry has FIRED (a call is running — silence is measured
    // inside it), so the waiting frame already retired the stale same-turn
    // retry line; the waiting notice itself is up.
    expect(bucket().providerRetryEvent).toBeNull()
    expect(bucket().providerStatusEvent).not.toBeNull()

    const before = [...bucket().messageOrder]

    useChatStore.getState().handleFrame(providerStatusFrame({ seq: 3, state: 'recovered', retries: 2 }))

    expect(bucket().providerStatusEvent).toBeNull()
    expect(bucket().providerRetryEvent).toBeNull()
    expect(bucket().messageOrder, 'the browser adds no note of its own').toEqual(before)
  })

  it('recovered with both notices up clears both and adds no message', () => {
    useChatStore.getState().handleFrame(
      providerStatusFrame({ seq: 1, state: 'waiting', silentSince: '2026-09-27T00:00:10Z' }),
    )
    useChatStore.getState().handleFrame(providerRetryFrame({ seq: 2 }))
    expect(bucket().providerStatusEvent, 'SETUP: the waiting notice is up').not.toBeNull()
    expect(bucket().providerRetryEvent, 'SETUP: the retry line is up').not.toBeNull()
    const before = [...bucket().messageOrder]

    useChatStore.getState().handleFrame(providerStatusFrame({ seq: 3, state: 'recovered', retries: 1 }))

    expect(bucket().providerStatusEvent).toBeNull()
    expect(bucket().providerRetryEvent).toBeNull()
    expect(bucket().messageOrder, 'the browser adds no note of its own').toEqual(before)
  })

  it('contract violation: an unknown state (or a recovered with no retry count) is skipped + logged, rendering no invented copy', () => {
    useChatStore.getState().handleFrame(providerStatusFrame({ seq: 1, state: 'recovered' }))

    const violated = { ...providerStatusFrame({ seq: 2, state: 'waiting' }), state: 'silent' } as unknown as ServerFrame
    useChatStore.getState().handleFrame(violated)

    expect(bucket().providerStatusEvent).toBeNull()
    expect(bucket().messageOrder.map((id) => bucket().messagesById[id].content).filter((c) => c.includes('came back'))).toHaveLength(0)
    expect(vi.mocked(logDiagnostic)).toHaveBeenCalledWith('chatProviderStatusSkipped', {
      sessionId: SID,
      frameState: 'silent',
    })
  })
})

describe('assembleFallbackNoteMessage — §6 template + contract-violation guard', () => {
  it('returns the exact §6 template with both model names', () => {
    expect(assembleFallbackNoteMessage('fallback-x', 'primary-y')).toBe(EXPECTED_NOTE_TEXT)
  })

  it('returns null for an undefined answered model (never invented copy)', () => {
    expect(assembleFallbackNoteMessage(undefined, 'primary-y')).toBeNull()
  })

  it('returns null for an empty-string answered model', () => {
    expect(assembleFallbackNoteMessage('', 'primary-y')).toBeNull()
  })

  it('returns null for a missing unavailable model (both names are required by the template)', () => {
    expect(assembleFallbackNoteMessage('fallback-x', undefined)).toBeNull()
    expect(assembleFallbackNoteMessage('fallback-x', '')).toBeNull()
  })
})
