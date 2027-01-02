import { afterEach, expect, it, vi } from 'vitest'
import { hasNoAnswerAtOutputLimit } from './truncation'
import { fetchSessionMessages } from './api'
import { wireHistoryPage } from '../../tests/chat-history-paging/legacy-wire'
import { SessionHistoryResponse as HistoryPageSchema } from '@/lib/api/generated/schemas'

// A saved chat opened again: the gateway stores the answer that never came as
// an entry of its own, without text and marked with the output limit.
afterEach(() => { vi.unstubAllGlobals() })

const saved = (id: string, content: string, extra: object = {}) => ({
  id, agent_id: 'jim', role: 'assistant', content, timestamp: '2026-12-28T10:00:00Z', status: 'ok', turn_id: 't1', ...extra,
})
const limit = { truncated: true, truncation_reason: 'max_output_tokens' }

it.each([
  ['no text', '', limit, true],
  ['white space only', ' \n ', limit, true],
  ['text', 'Here is the start of', limit, false],
  ['no text, stopped by a person', '', { ...limit, truncation_reason: 'cancelled' }, false],
])('saved answer with %s', async (_name, content, extra, noAnswer) => {
  const response = wireHistoryPage('sid-n1', [saved('a-1', 'Let me look for the sign-in page.'), saved('a-2', content, extra)], 2)
  HistoryPageSchema.parse(response)
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(response), { status: 200, headers: { 'Content-Type': 'application/json' } })))
  const { entries } = await fetchSessionMessages('sid-n1')
  expect(entries.map((entry) => entry.id)).toEqual(['a-1', 'a-2'])
  expect(entries.map(hasNoAnswerAtOutputLimit)).toEqual([false, noAnswer])
})
