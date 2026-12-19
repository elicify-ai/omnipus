// Session row words (FR-025/FR-026/FR-036). Restores the coverage the deleted
// Sidebar.lifecycle-labels tests gave: the exact lifecycle words, the stop
// cause wording, and "coarse status never drives the label".

import { describe, it, expect } from 'vitest'
import type { Session } from '@/lib/api'
import { lifecycleReadFailedSessionIds, sessionStatusLabel, sessionKindLabel } from './sessionLabels'

function session(overrides: Partial<Session>): Session {
  return {
    id: 's1', type: 'chat', agent_id: 'ava', title: 'T', status: 'active',
    created_at: '2026-10-10T00:00:00Z', updated_at: '2026-10-10T00:00:00Z',
    channel: 'webchat', partitions: [], stats: { tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 0 },
    ...overrides,
  } as Session
}

describe('sessionStatusLabel — lifecycle words', () => {
  it.each([
    ['working', 'Working', 'working'],
    ['waiting_for_answer', 'Waiting', 'waiting'],
    ['done', 'Done', 'done'],
    ['failed', 'Failed', 'failed'],
    ['interrupted', 'Interrupted', 'interrupted'],
  ] as const)('%s reads %s', (lifecycle_state, text, tone) => {
    expect(sessionStatusLabel(session({ lifecycle_state }))).toEqual({ text, tone })
  })

  it('Interrupted is its own tone, never the Failed one', () => {
    expect(sessionStatusLabel(session({ lifecycle_state: 'interrupted' }))!.tone).not.toBe('failed')
  })

  it('queued execution wins over a working lifecycle', () => {
    expect(sessionStatusLabel(session({ lifecycle_state: 'working', execution: 'queued' }))).toEqual({ text: 'Queued', tone: 'queued' })
  })

  it('coarse status never produces Working: an archived session with no lifecycle record is Done', () => {
    expect(sessionStatusLabel(session({ status: 'archived', message_count: 4 }))).toEqual({ text: 'Done', tone: 'done' })
    expect(sessionStatusLabel(session({ status: 'active', message_count: 0 }))?.text).not.toBe('Working')
  })
})

// #2060 (F34): a missing lifecycle record is normal, not a failure. The list
// endpoint names a real read failure with a `session=<id>:
// lifecycle_read_unavailable` token in partial_errors (contracts/openapi.yaml
// SessionPage.partial_errors); a missing record adds no token. A record is
// also pruned 90 days after a session last ran, so "no record" alone does
// not mean "never ran" - stats.message_count tells the two apart.
describe('sessionStatusLabel - no lifecycle record versus a read failure (#2060)', () => {
  it('a session that never ran (no record, no messages) reads No activity yet, never Unavailable', () => {
    expect(sessionStatusLabel(session({ status: 'active', message_count: 0 }))).toEqual({ text: 'No activity yet', tone: 'no_activity' })
  })

  it('a session that ran long ago (no record, messages kept) gets no status word: neither No activity yet nor Unavailable', () => {
    expect(sessionStatusLabel(session({ status: 'active', message_count: 4 }))).toBeNull()
    expect(sessionStatusLabel(session({ status: 'active', message_count: 1 }))).toBeNull()
  })

  it('a real lifecycle read failure reads Unavailable, whatever the message count', () => {
    expect(sessionStatusLabel(session({ status: 'active', message_count: 0 }), { lifecycleReadFailed: true })).toEqual({ text: 'Unavailable', tone: 'unavailable' })
    expect(sessionStatusLabel(session({ status: 'active', message_count: 7 }), { lifecycleReadFailed: true })).toEqual({ text: 'Unavailable', tone: 'unavailable' })
  })

  it('an explicit no-failure flag changes nothing', () => {
    expect(sessionStatusLabel(session({ status: 'active', message_count: 0 }), { lifecycleReadFailed: false })).toEqual({ text: 'No activity yet', tone: 'no_activity' })
  })
})

describe('lifecycleReadFailedSessionIds - reads the list page degradation tokens (#2060)', () => {
  it('collects only session-scoped lifecycle read failures, keeping ids that contain a colon', () => {
    const ids = lifecycleReadFailedSessionIds([
      'agent=mia: session_list_failed',
      'session=s-9: lifecycle_read_unavailable',
      'session=x:y: lifecycle_read_unavailable',
      'session=s-10: some_other_failure',
    ])
    expect([...ids].sort()).toEqual(['s-9', 'x:y'])
  })

  it('returns an empty set for no tokens', () => {
    expect(lifecycleReadFailedSessionIds([]).size).toBe(0)
  })
})

describe('sessionStatusLabel — stop cause wording', () => {
  const NOTE = { at: '2026-10-10T00:00:00Z', by: 'human:u1', seq: 1 }
  it('a stopped session without a note is just Stopped', () => {
    expect(sessionStatusLabel(session({ lifecycle_state: 'stopped' }))).toEqual({ text: 'Stopped', tone: 'stopped' })
  })
  it.each([
    ['stop', 'Stopped · stop'],
    ['redirect_pause', 'Stopped · redirect pause'],
    ['cascade', 'Stopped · cascade'],
    ['restart', 'Stopped · restart'],
    ['timeout', 'Stopped · timeout'],
  ] as const)('cause %s reads "%s"', (cause, text) => {
    expect(sessionStatusLabel(session({ lifecycle_state: 'stopped', stop_note: { ...NOTE, cause } }))).toEqual({ text, tone: 'stopped' })
  })
  it('a stop note on a session that is not stopped adds nothing', () => {
    expect(sessionStatusLabel(session({ lifecycle_state: 'working', stop_note: { ...NOTE, cause: 'cascade' } }))!.text).toBe('Working')
  })
})

describe('sessionKindLabel', () => {
  it('names the real kind, never the old HB abbreviation', () => {
    expect(sessionKindLabel('delegate')).toBe('Helper')
    expect(sessionKindLabel('main')).toBe('Main chat')
    expect(sessionKindLabel('scheduled')).toBe('Scheduled')
  })
})
