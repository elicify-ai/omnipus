// A stored tool call with wire status "parked" — what an AskUserQuestion or
// request_secret park persists (contracts ToolCall.yaml enum member) — maps to
// "success" only for those two card tools: their asking/submitting work has
// happened, while the card beside the row tracks the response. A parked call
// on any other tool keeps the released waiting state ("running"), and so does
// "pending". Neither presents as error/failed. Oracle: ToolCall.yaml admits
// "parked" as a stored status the history carrier legitimately carries, the
// two card tools finish their own work when they park, and other tools have no
// outcome yet.
//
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

type ParkedCase = {
  label: string
  tool: string
  saved: 'parked' | 'pending'
  durationMS: number | undefined
  /** Duration the loaded call must show; absent for "no duration". */
  shownMS: number | undefined
  displayed: 'success' | 'running'
}

// A saved duration of 0 is normally omitted on the history wire (omitempty),
// and the schema also admits a literal 0. Both shapes are covered: a card tool
// shows no duration for either, another tool keeps exactly what arrived.
const CASES: ParkedCase[] = [
  { label: 'AskUserQuestion parked positive duration', tool: 'AskUserQuestion', saved: 'parked', durationMS: 37, shownMS: 37, displayed: 'success' },
  { label: 'AskUserQuestion parked zero duration', tool: 'AskUserQuestion', saved: 'parked', durationMS: undefined, shownMS: undefined, displayed: 'success' },
  { label: 'request_secret parked positive duration', tool: 'request_secret', saved: 'parked', durationMS: 41, shownMS: 41, displayed: 'success' },
  { label: 'request_secret parked zero duration', tool: 'request_secret', saved: 'parked', durationMS: undefined, shownMS: undefined, displayed: 'success' },
  { label: 'another tool parked stays running', tool: 'bash', saved: 'parked', durationMS: 6, shownMS: 6, displayed: 'running' },
  { label: 'another tool parked with zero duration stays running', tool: 'bash', saved: 'parked', durationMS: undefined, shownMS: undefined, displayed: 'running' },
  { label: 'AskUserQuestion parked literal zero on the wire', tool: 'AskUserQuestion', saved: 'parked', durationMS: 0, shownMS: undefined, displayed: 'success' },
  { label: 'request_secret parked literal zero on the wire', tool: 'request_secret', saved: 'parked', durationMS: 0, shownMS: undefined, displayed: 'success' },
  { label: 'another tool parked keeps a literal zero and stays running', tool: 'bash', saved: 'parked', durationMS: 0, shownMS: 0, displayed: 'running' },
  { label: 'pending stays running', tool: 'AskUserQuestion', saved: 'pending', durationMS: undefined, shownMS: undefined, displayed: 'running' },
]

it.each(CASES)('GET /sessions/{id}/messages maps $label', async ({ tool, saved, durationMS, shownMS, displayed }) => {
  const fixture = page([entry(1, {
    id: 'call_parked', type: 'tool_call', role: 'assistant', content: '', agent_id: 'mia', turn_id: 'mia-turn-9',
    tool_calls: [{
      id: 'call_parked', tool, status: saved, parameters: { questions: [] }, content_state: 'full',
      ...(durationMS === undefined ? {} : { duration_ms: durationMS }),
    }],
  })], { sessionId: SID })
  expectValidPage(fixture, [pos(1)], 1)
  vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify(fixture), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  const { fetchSessionMessages } = await import('./sessions')
  const result = await fetchSessionMessages(SID)
  expect(result.entries.map(row => row.id), 'the validated page retains exactly the saved tool row').toEqual(['call_parked'])
  expect(result.entries.flatMap(row => row.tool_calls ?? []), `${tool} saved ${saved} maps to ${displayed} while the call row and its fields stay intact`).toEqual([
    { id: 'call_parked', tool, status: displayed, params: { questions: [] }, result: undefined, duration_ms: shownMS, error: undefined,
      // Released saved-call provenance (R4): every call saved on this history
      // record carries the record's OWN write time — here the fixture entry's
      // default timestamp (fixtures.ts::STAMP), derived from the input record,
      // never from the mapper's output — plus its history origin.
      savedAt: STAMP, savedFromHistory: true },
  ])
})
