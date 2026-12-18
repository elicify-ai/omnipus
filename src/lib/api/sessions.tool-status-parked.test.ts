// #1229 (REST carrier half): a stored tool call with wire status "parked" —
// what an AskUserQuestion park persists (contracts ToolCall.yaml enum member) —
// must map to the SAME SPA state as "pending": "running", the waiting spinner.
// It must never present as error/failed. Oracle: the #1229 target behaviour
// (a parked card is waiting, not failed) and ToolCall.yaml, which admits
// "parked" as a stored status the history carrier legitimately carries; the
// #1229 contract fix itself is the replay carrier's "withhold the result
// frame" ruling, which leaves this mapper as the REST-side presenter.
// REAL request/validation/adapters; only global fetch/cookie are controlled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { entry, expectValidPage, page, pos, STAMP } from '../../../tests/chat-history-paging/fixtures'

const SID = 'sid-parked'

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn())
  Object.defineProperty(document, 'cookie', { configurable: true, get: () => '__Host-csrf=test-csrf-token' })
})
afterEach(() => {
  vi.unstubAllGlobals(); sessionStorage.clear(); Reflect.deleteProperty(document, 'cookie'); vi.resetModules()
})

// parked must land in exactly the state pending lands in ("running" — a call
// with no outcome yet), and the call row must be retained with its parameters.
it.each([
  { saved: 'parked', displayed: 'running' },
  { saved: 'pending', displayed: 'running' },
] as const)('GET /sessions/{id}/messages maps $saved to $displayed without dropping the call', async ({ saved, displayed }) => {
  const fixture = page([entry(1, {
    id: 'call_parked', type: 'tool_call', role: 'assistant', content: '', agent_id: 'mia', turn_id: 'mia-turn-9',
    tool_calls: [{ id: 'call_parked', tool: 'AskUserQuestion', status: saved, parameters: { questions: [] }, content_state: 'full' }],
  })], { sessionId: SID })
  expectValidPage(fixture, [pos(1)], 1)
  vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify(fixture), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  const { fetchSessionMessages } = await import('./sessions')
  const result = await fetchSessionMessages(SID)
  expect(result.entries.map(row => row.id), 'the validated page retains exactly the saved tool row').toEqual(['call_parked'])
  expect(result.entries.flatMap(row => row.tool_calls ?? []), 'parked must present as the same waiting state as pending — never error').toEqual([
    { id: 'call_parked', tool: 'AskUserQuestion', status: displayed, params: { questions: [] }, result: undefined, duration_ms: undefined, error: undefined,
      // Released saved-call provenance (R4): every call saved on this history
      // record carries the record's OWN write time — here the fixture entry's
      // default timestamp (fixtures.ts::STAMP), derived from the input record,
      // never from the mapper's output — plus its history origin.
      savedAt: STAMP, savedFromHistory: true },
  ])
})
