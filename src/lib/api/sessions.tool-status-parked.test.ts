// A stored tool call with wire status "parked" — what an AskUserQuestion park
// persists (contracts ToolCall.yaml enum member) — has finished the tool's own
// work (asking), so it maps to "success", the same finished chip as live;
// whether the person answered is shown by the card beside it. "pending" stays
// "running", the waiting spinner. Neither presents as error/failed. Oracle:
// ToolCall.yaml admits "parked" as a stored status the history carrier
// legitimately carries, and the replay carrier presents the same parked call
// as success.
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

// A parked call arrived as success (the tool's work is done); pending has no
// outcome yet and stays running. The call row must be retained with its
// parameters.
it.each([
  { saved: 'parked', displayed: 'success' },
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
  expect(result.entries.flatMap(row => row.tool_calls ?? []), 'a parked call is finished (success) and pending stays running — never error').toEqual([
    { id: 'call_parked', tool: 'AskUserQuestion', status: displayed, params: { questions: [] }, result: undefined, duration_ms: undefined, error: undefined,
      // Released saved-call provenance (R4): every call saved on this history
      // record carries the record's OWN write time — here the fixture entry's
      // default timestamp (fixtures.ts::STAMP), derived from the input record,
      // never from the mapper's output — plus its history origin.
      savedAt: STAMP, savedFromHistory: true },
  ])
})
