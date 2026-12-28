// A history page over HTTP must present a parked tool call the same way the
// live stream does: the tool's work (asking) has happened, so the chip shows
// Done, never Running... or Failed. Whether the person answered is shown by
// the card beside it. Calls saved pending or running are still in progress.
//
// REAL request/validation/adapters and the real historical caller renderer;
// only global fetch/cookie are controlled. The fixture page is validated
// against the generated schema.
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { entry, expectValidPage, page, pos } from '../../../../tests/chat-history-paging/fixtures'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'

const SID = 'sid-history-parked-result'

beforeEach(() => {
  useChatPreferencesStore.setState({ verboseChatEnabled: true })
  vi.stubGlobal('fetch', vi.fn())
  Object.defineProperty(document, 'cookie', { configurable: true, get: () => '__Host-csrf=test-csrf-token' })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  sessionStorage.clear()
  Reflect.deleteProperty(document, 'cookie')
  vi.resetModules()
})

async function loadSavedCall(
  tool: string,
  savedStatus: 'parked' | 'pending' | 'running',
  text: string,
): Promise<ToolCall> {
  const callId = `call-${tool}`
  const fixture = page([entry(1, {
    id: callId, type: 'tool_call', role: 'assistant', content: '', agent_id: 'mia', turn_id: 'mia-turn-1',
    tool_calls: [{ id: callId, tool, status: savedStatus, parameters: {}, result: { text }, content_state: 'full' }],
  })], { sessionId: SID })
  expectValidPage(fixture, [pos(1)], 1)
  vi.mocked(fetch).mockResolvedValueOnce(
    new Response(JSON.stringify(fixture), { status: 200, headers: { 'Content-Type': 'application/json' } }),
  )
  const { fetchSessionMessages } = await import('@/lib/api/sessions')
  const result = await fetchSessionMessages(SID)
  const saved = result.entries.flatMap((row) => row.tool_calls ?? [])
  expect(saved.map((tc) => tc.id), 'instrument: the saved call arrived through the history page').toEqual([callId])
  return saved[0] as ToolCall
}

function renderSaved(tc: ToolCall) {
  render(<>{renderHistoricalToolCall({
    tc,
    callId: tc.id,
    inlineEvents: undefined,
    activeSessionId: SID,
    verboseChatEnabled: true,
    goalRecordEmpty: false,
    liteMode: false,
  })}</>)
}

describe('history page over HTTP: a parked call arrives as success and reads Done', () => {
  for (const tool of ['AskUserQuestion', 'request_secret']) {
    it(`${tool}: saved parked maps to success and the chip reads Done, never Running... or Failed`, async () => {
      const tc = await loadSavedCall(tool, 'parked', 'saved park-time result text')
      expect(tc.status, 'a saved parked call arrives as success, matching live').toBe('success')

      renderSaved(tc)
      const badge = screen.getByTestId('tool-call-badge')
      expect(badge.textContent, 'the finished chip reads Done').toContain('Done')
      expect(badge.textContent, 'never a waiting spinner').not.toContain('Running...')
      expect(badge.textContent, 'never Failed').not.toContain('Failed')
      expect(badge.textContent, 'no zero duration is invented').not.toContain('0ms')
    })
  }
})

describe('history page over HTTP: pending and running calls stay running', () => {
  for (const tool of ['AskUserQuestion', 'request_secret']) {
    for (const savedStatus of ['pending', 'running'] as const) {
      it(`${tool}: saved ${savedStatus} stays running`, async () => {
        const tc = await loadSavedCall(tool, savedStatus, 'still in progress')
        expect(tc.status, `a call saved ${savedStatus} has no outcome yet and stays running`).toBe('running')
      })
    }
  }
})
