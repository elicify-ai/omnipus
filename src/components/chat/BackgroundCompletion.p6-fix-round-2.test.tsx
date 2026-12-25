// Oracles: FIX-ROUND-2.md C1/R1/R5. Captured raw hub bytes come from the
// actual child/loop/hub test in p6_fix_round_2_contract_test.go (short + long).
// Raw JSON remains untrusted input: real WsConnection parsing, store and rows.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { getDroppedFrameCount, resetDroppedFrameCount, WsConnection } from '@/lib/ws'
import { getMessages, useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { queryClient } from '@/lib/queryClient'
import { entry, page } from '../../../tests/chat-history-paging/fixtures'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import captured from '../../../tests/p6-fix-round-2/hub-replay-errors.json'
import { MessageItem } from './MessageItem'
import { VirtualSystemMessageRow } from './SystemMessageRows'
import { expectErrorLines } from '@/test/errorLine'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
}))

class Socket {
  static OPEN = 1
  static CLOSED = 3
  static latest: Socket
  readyState = Socket.OPEN
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number; reason: string }) => void) | null = null
  onerror: (() => void) | null = null
  send = vi.fn()
  close = vi.fn()
  constructor() { Socket.latest = this }
}
let conn: WsConnection
function Rows({ sid }: { sid: string }) {
  const bucket = useChatStore((state) => state.sessionsById[sid])
  return <>{bucket && getMessages(bucket).map((message) => message.role === 'system'
    ? <VirtualSystemMessageRow key={message.id} message={message} />
    : <MessageItem key={message.id} message={message} />)}</>
}
function receive(raw: string) {
  act(() => { Socket.latest.onmessage?.({ data: raw }); vi.advanceTimersByTime(32) })
}
function messages(sid: string) {
  const bucket = useChatStore.getState().sessionsById[sid]
  return bucket ? getMessages(bucket) : []
}
function open(sid: string) {
  act(() => { useSessionStore.getState().setActiveSession(sid, 'mia') })
  seedCanonicalSession(sid, 'mia', 'p6-r2-errors-workspace')
  return render(<QueryClientProvider client={queryClient}><Rows sid={sid} /></QueryClientProvider>)
}
function altered(raw: string, fields: Record<string, unknown>) {
  // Adversarial input bytes, not a handwritten wire carrier or validator.
  const source: Record<string, unknown> = JSON.parse(raw)
  return JSON.stringify({ ...source, ...fields })
}
function unnumberedShort() {
  const source: Record<string, unknown> = JSON.parse(captured.short.raw)
  delete source.seq
  return JSON.stringify(source)
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('WebSocket', Socket)
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
  resetDroppedFrameCount()
  conn = new WsConnection({
    onFrames: (frames) => { for (const frame of frames) useChatStore.getState().handleFrame(frame) },
    onConnected: () => {}, onDisconnected: () => {}, onError: () => {},
  })
  conn.connect()
  Socket.latest.onopen?.()
})
afterEach(() => {
  cleanup()
  conn.disconnect()
  // Invalid-byte controls intentionally create development diagnostics. Their
  // real owner cancels its timers; do not hide leaked timers with clearAllTimers.
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  queryClient.clear()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('R1: actual hub bytes survive the real socket parser', () => {
  it('instrument: accepts and renders a short unnumbered error', () => {
    open(captured.short.sessionId)
    receive(unnumberedShort())
    expect(messages(captured.short.sessionId)).toHaveLength(1)
    expectErrorLines(document.body, captured.short.message) // §11.1 error line
    expect(getDroppedFrameCount()).toBe(0)
  })

  it.each(['short', 'long'] as const)('delivers the captured %s numbered completion as one error notice', (kind) => {
    const fixture = captured[kind]
    const view = open(fixture.sessionId)
    if (kind === 'long') expect(fixture.message.length, 'instrument: real child output exceeds the old 4096 limit').toBeGreaterThan(4096)
    receive(fixture.raw) // Original hub bytes, including seq; no direct handleFrame shortcut.
    expect.soft(getDroppedFrameCount(), 'C1/R1: a real numbered completion must not be schema-dropped').toBe(0)
    expect.soft(messages(fixture.sessionId), 'R1: socket delivery reaches chat').toHaveLength(1)
    expect.soft(messages(fixture.sessionId)[0], 'R1: full input text and saved error identity survive parsing').toMatchObject({
      content: fixture.message, status: 'error', errorEntryId: fixture.entryId,
    })
    expectErrorLines(document.body, fixture.message, 1, { soft: true }) // R1: error presentation, not neutral completion
    if (kind === 'long') expect.soft(view.container.textContent, 'R1: rendered long output is not truncated').toContain('x'.repeat(4097))
    receive(fixture.raw)
    expect.soft(messages(fixture.sessionId), 'R1: repeated durable entry stays one notice').toHaveLength(1)
  })

  it.each([4095, 4096, 4097])('accepts a %i-character message without the retired size cap', (length) => {
    open(captured.short.sessionId)
    const text = 'x'.repeat(length)
    receive(altered(unnumberedShort(), { message: text }))
    expect(getDroppedFrameCount(), 'C1: no message maximum, independent of seq').toBe(0)
    expect(messages(captured.short.sessionId)[0]?.content).toBe(text)
  })

  it.each([1, 2])('accepts positive integer seq %i', (seq) => {
    open(captured.short.sessionId)
    receive(altered(captured.short.raw, { seq }))
    expect(getDroppedFrameCount(), 'C1: minimum and minimum+1').toBe(0)
    expect(messages(captured.short.sessionId)[0]?.errorEntryId).toBe(captured.short.entryId)
  })

  it.each([0, -1, 1.5, '1'])('rejects invalid seq %s without delivering a notice', (seq) => {
    open(captured.short.sessionId)
    receive(altered(captured.short.raw, { seq }))
    expect(getDroppedFrameCount(), 'C1: bad seq remains a strict known-frame rejection').toBe(1)
    expect(messages(captured.short.sessionId)).toEqual([])
  })

  it('rejects an empty error message after the maximum is removed', () => {
    open(captured.short.sessionId)
    receive(altered(unnumberedShort(), { message: '' }))
    expect(getDroppedFrameCount(), 'C1: minLength 1 remains').toBe(1)
    expect(messages(captured.short.sessionId)).toEqual([])
  })
})

describe('R5: cold REST system/error uses the error presentation', () => {
  it.each(['latest', 'older', 'refresh'] as const)('%s history shows the saved error notice without a live owner', async (mode) => {
    const sid = `p6-r2-rest-error-${mode}`
    const text = 'Background session p6-r2-cold-child finished (exit code 7).'
    const saved = entry(2, { id: `${sid}-error`, role: 'system', type: 'system', status: 'error', content: text })
    open(sid)
    expect(messages(sid), 'instrument: no live error can bind and hide the cold-load defect').toEqual([])
    const history = page([saved], { sessionId: sid, info: { mode: mode === 'refresh' ? 'window_refresh' : mode, limit: mode === 'older' ? 20 : mode === 'refresh' ? 100 : 40 } })
    // All three public loaders use real HTTP parsing and history merging.
    if (mode !== 'latest') {
      // A row_target page genuinely contains its forty drawn user rows.
      // An underfilled synthetic page would be rejected before older loading.
      const prior = mode === 'older'
        ? Array.from({ length: 40 }, (_, index) => entry(index + 3, { id: `${sid}-later-${index}`, content: 'Later message.' }))
        : [{ ...saved, status: 'ok' as const, content: 'Earlier saved informational row.' }]
      const initial = page(prior, { sessionId: sid, earlier: mode === 'older' })
      vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(JSON.stringify(initial))))
      await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
      expect(useChatStore.getState().sessionsById[sid].history.hasEarlier, 'instrument: initial page really committed its earlier-page boundary').toBe(mode === 'older')
    }
    const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
      expect(url.pathname, 'instrument: addressed session HTTP request').toBe(`/api/v1/sessions/${sid}/messages`)
      return new Response(JSON.stringify(history), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    vi.stubGlobal('fetch', fetchHistory)
    await act(async () => {
      const store = useChatStore.getState()
      if (mode === 'older') await store.loadOlderHistory(sid)
      else if (mode === 'refresh') await store.refreshLoadedHistory(sid)
      else await store.loadLatestHistory(sid)
    })
    expect(fetchHistory, 'instrument: requested real REST history path').toHaveBeenCalledTimes(1)
    expect(messages(sid).find((message) => message.id === saved.id)).toMatchObject({ content: text, status: 'error' })
    expect(screen.getByText(text), 'R5: error text itself stays visible').toBeInTheDocument()
    // R5: a saved system/error is never a neutral grey pill. In the older page,
    // newer messages of the person's follow the error, so it is settled: muted
    // sign and text, error line kept (§11.1 LK-6).
    expectErrorLines(document.body, text, 1, { settled: mode === 'older' })
  })
})
