import { useChatPreferencesStore } from '@/store/chatPreferences'
import { act } from 'react'
/**
 * Full reads, failed-call text, and a saved preview on a row that is still
 * streaming. The network is replaced. The components and the history mapper
 * stay real. Oracles are the decided sentences and the server's own bytes.
 */
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

const fetchTool = vi.hoisted(() => vi.fn())

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, fetchToolResult: (sessionId: string, ref: string) => fetchTool(sessionId, ref) }
})
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { FileReadBlock } from './FileReadPreview'
import { GenericToolCall } from './GenericToolCall'
import { HistoryPreviewToolCall } from './HistoryPreviewToolCall'
import { ToolResultRefDisplay, PROTECTED_FILE_REFUSAL_TEXT } from './toolResultDisplay'
import { applyToolCallResultFrame } from '@/store/chat/slices/frames'
import { EMPTY_BUCKET } from '@/store/chat/runtime-state'
import { historyRowsPatch } from '@/store/chat/history-state'
import { fetchSessionHistoryEntry } from '@/lib/api/sessions'
import { queryClient } from '@/lib/queryClient'
import { releaseHistoryEntryReads } from '@/lib/historyEntryReads'
import type { ToolResultRef } from '@/lib/api/generated/asyncapi-types'
import type { ChatMessage } from '@/store/chat/types'
import { entry, pos, SID } from '../../../../tests/chat-history-paging/fixtures'

const OPEN = '[UNTRUSTED_CONTENT]'
const CLOSE = '[/UNTRUSTED_CONTENT]'
const HIGH = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
const BANNER = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)'
const HIDDEN = 'This text is hidden because Protection is set to High.'
const BODY = 'alpha\nbeta'

function wrap(body: string): string {
  return `${OPEN}\n${body}\n${CLOSE}`
}

function respond(body: unknown) {
  vi.mocked(fetch).mockResolvedValueOnce(
    new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }),
  )
}

describe('full reads and failed-call text', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    queryClient.clear()
  })

  afterEach(() => {
    releaseHistoryEntryReads(SID)
    queryClient.clear()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('a loaded history envelope shows the exact body and no marks', async () => {
    const text = `${BANNER}\n${wrap(BODY)}`
    const wire = entry(1, {
      role: 'assistant', content: '',
      tool_calls: [{ id: 'c1', tool: 'read_file', status: 'success', content_state: 'full', parameters: { path: 'a.txt' }, result: { text } }],
    })
    const saved = JSON.stringify(wire)
    respond(wire)
    render(
      <HistoryPreviewToolCall
        tc={{ id: 'c1', tool: 'read_file', status: 'success', params: { path: 'a.txt' } }}
        marker={{ _history_preview: true, original_size_bytes: 80000, preview: '{"text":"' }}
        sessionId={SID}
        historyPosition={pos(1)}
      />,
    )
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    const full = await screen.findByRole('region', { name: 'Tool output' })
    expect(full.textContent).toBe(BODY)
    expect(screen.queryByRole('region', { name: 'Tool output preview' })).toBeNull()
    expect(full.textContent).not.toMatch(/UNTRUSTED|INJECTION SIGNATURE/)
    expect(JSON.stringify(wire)).toBe(saved)
    expect((wire.tool_calls?.[0].result as { text: string }).text).toBe(text)
  })

  it('a loaded High envelope shows only the High sentence', async () => {
    const wire = entry(1, {
      role: 'assistant', content: '',
      tool_calls: [{ id: 'c1', tool: 'read_file', status: 'success', content_state: 'full', parameters: {}, result: { text: HIGH } }],
    })
    respond(wire)
    render(
      <HistoryPreviewToolCall
        tc={{ id: 'c1', tool: 'read_file', status: 'success', params: {} }}
        marker={{ _history_preview: true, original_size_bytes: 80, preview: '{"text":"' }}
        sessionId={SID}
        historyPosition={pos(1)}
      />,
    )
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    expect((await screen.findByRole('region', { name: 'Tool output' })).textContent).toBe(HIDDEN)
  })

  it('a failed full read can be retried, and the recovered body is cleaned', async () => {
    const text = wrap(BODY)
    vi.mocked(fetch)
      .mockResolvedValueOnce(new Response('nope', { status: 500, headers: { 'Content-Type': 'text/plain' } }))
      .mockResolvedValueOnce(new Response(JSON.stringify(entry(1, {
        role: 'assistant', content: '',
        tool_calls: [{ id: 'c1', tool: 'read_file', status: 'success', content_state: 'full', parameters: {}, result: { text } }],
      })), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    render(
      <HistoryPreviewToolCall
        tc={{ id: 'c1', tool: 'read_file', status: 'success', params: {} }}
        marker={{ _history_preview: true, original_size_bytes: 80000, preview: 'preview' }}
        sessionId={SID}
        historyPosition={pos(1)}
      />,
    )
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    expect(await screen.findByText("Couldn't load the full content.")).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    expect((await screen.findByRole('region', { name: 'Tool output' })).textContent).toBe(BODY)
  })

  it('keeps the saved error bytes and shows the cleaned line, live and after reload', async () => {
    const wrapped = wrap('the path is missing')
    const high = HIGH
    const frame = {
      type: 'tool_call_result' as const,
      call_id: 'c1',
      tool: 'read_file',
      status: 'error' as const,
      error: wrapped,
      session_id: SID,
    }
    const live = applyToolCallResultFrame(
      { ...EMPTY_BUCKET, toolCalls: { c1: { id: 'c1', call_id: 'c1', tool: 'read_file', status: 'running', params: {} } }, toolCallOrder: ['c1'] },
      frame as Parameters<typeof applyToolCallResultFrame>[1],
      undefined,
    )
    expect(live.toolCalls?.c1.error).toBe('the path is missing')
    expect(frame.error).toBe(wrapped)

    const highFrame = { ...frame, error: high }
    const highLive = applyToolCallResultFrame(
      { ...EMPTY_BUCKET, toolCalls: { c1: { id: 'c1', call_id: 'c1', tool: 'read_file', status: 'running', params: {} } }, toolCallOrder: ['c1'] },
      highFrame as Parameters<typeof applyToolCallResultFrame>[1],
      undefined,
    )
    expect(highLive.toolCalls?.c1.error).toBe(HIDDEN)
    expect(highFrame.error).toBe(high)

    const wire = entry(1, {
      role: 'assistant', content: '',
      tool_calls: [{ id: 'c1', tool: 'read_file', status: 'error', content_state: 'full', parameters: {}, error: wrapped }],
    })
    const saved = JSON.stringify(wire)
    respond(wire)
    const mapped = await fetchSessionHistoryEntry(SID, pos(1))
    expect(mapped.tool_calls?.[0].error).toBe('the path is missing')
    expect(JSON.stringify(wire)).toBe(saved)
    expect(wire.tool_calls?.[0].error).toBe(wrapped)

    render(<FileReadBlock toolName="read_file" args={{ path: 'a.txt' }} result={undefined} isRunning={false} isError error={mapped.tool_calls?.[0].error} />)
    fireEvent.click(screen.getByTestId('file-read-toggle'))
    expect(document.querySelector('pre')?.textContent).toBe('the path is missing')
    expect(document.body.textContent).not.toMatch(/UNTRUSTED_CONTENT/)
  })

  it('cleans the error on a row that is already on screen and leaves the frame bytes', () => {
    const wrapped = wrap('the path is missing')
    const frame = {
      type: 'tool_call_result' as const,
      call_id: 'c1',
      tool: 'read_file',
      status: 'error' as const,
      error: wrapped,
      session_id: SID,
    }
    const row = {
      id: 'm1', role: 'assistant', content: '', timestamp: '2026-12-26T00:00:00Z', status: 'done',
      isStreaming: false,
      tool_calls: [{ id: 'c1', tool: 'read_file', status: 'running', params: {} }],
    } as unknown as ChatMessage
    const patch = applyToolCallResultFrame(
      { ...EMPTY_BUCKET, messagesById: { m1: row }, messageOrder: ['m1'] },
      frame as Parameters<typeof applyToolCallResultFrame>[1],
      undefined,
    )
    expect(patch.messagesById?.m1.tool_calls?.[0].error).toBe('the path is missing')
    expect(frame.error).toBe(wrapped)
  })

  it('cleans an unmatched failed call and leaves the frame bytes', () => {
    const wrapped = wrap('the path is missing')
    const frame = {
      type: 'tool_call_result' as const,
      call_id: 'c-missing',
      tool: 'read_file',
      status: 'error' as const,
      error: wrapped,
      session_id: SID,
    }
    const patch = applyToolCallResultFrame(
      { ...EMPTY_BUCKET },
      frame as Parameters<typeof applyToolCallResultFrame>[1],
      undefined,
    )
    const notices = Object.values(patch.messagesById ?? {})
    expect(notices).toHaveLength(1)
    expect(notices[0]?.tool_calls?.[0].error).toBe('the path is missing')
    expect(frame.error).toBe(wrapped)
  })

  it('still treats a wrapped protected-file refusal as that refusal, and shows it without marks', () => {
    const reason = "notes.txt is inside Omnipus's protected internal files"
    render(<FileReadBlock toolName="read_file" args={{ path: 'notes.txt' }} result={undefined} isRunning={false} isError error={wrap(reason)} />)
    fireEvent.click(screen.getByTestId('file-read-toggle'))
    expect(screen.getByText(PROTECTED_FILE_REFUSAL_TEXT)).toBeInTheDocument()
    expect(screen.getByText(reason)).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/UNTRUSTED_CONTENT/)
  })
})

describe('a saved preview merged into a row that is still streaming', () => {
  it('cleans the generic card and leaves the saved preview bytes in place', () => {
    const prefix = '{"media":[{"ref":"m1"}],"text":"'
    const preview = prefix + BANNER + '\\nBody continues'
    const marker = { _history_preview: true, original_size_bytes: 60000, preview }
    const row = {
      id: 'm1', role: 'assistant', content: '', timestamp: '2026-12-26T00:00:00Z', status: 'streaming',
      isStreaming: true, historyPosition: 'p1',
      tool_calls: [{ id: 'c1', tool: 'mcp_widget', status: 'success', params: {}, result: marker }],
    } as unknown as ChatMessage
    const patch = historyRowsPatch(
      {
        ...EMPTY_BUCKET,
        isStreaming: true,
        toolCalls: { c1: { id: 'c1', call_id: 'c1', tool: 'mcp_widget', status: 'running', params: {} } },
        toolCallOrder: ['c1'],
        toolCallOwnerMessageId: { c1: 'm1' },
      },
      [row],
      ['p1'],
    )
    expect(patch.messagesById?.m1).toBe(row)
    expect(row.isStreaming).toBe(true)
    expect(patch.toolCalls?.c1.result).toBe(marker)
    // Notifications spec :1048,2234. Use the unit preference fixture and restore its previous state.
    const priorLevel = useChatPreferencesStore.getState().detailLevel
    try {
      act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' }))
      const { container } = render(<GenericToolCall toolName="mcp_widget" result={patch.toolCalls?.c1.result} status={{ type: 'complete' }} />)
      expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'mcp_widget')
      expect(container.textContent?.trim()).toBe('Mcp widget')
      expect(screen.queryByTestId('tool-call-toggle')).not.toBeInTheDocument()
      act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
      fireEvent.click(screen.getByTestId('tool-call-toggle'))
      const shown = screen.getByRole('region', { name: 'Tool output preview' }).textContent ?? ''
      expect(shown).toContain(prefix + 'Body continues')
      expect(shown).not.toContain('INJECTION SIGNATURE')
      expect(marker.preview).toBe(preview)
    } finally {
      act(() => useChatPreferencesStore.setState({ detailLevel: priorLevel }))
    }
  })
})

describe('a fetched full output', () => {
  afterEach(() => { fetchTool.mockReset() })

  it('cleans the screen and leaves the fetched object byte for byte', async () => {
    const fetched = { note: 'keep', text: wrap(BODY) }
    const saved = JSON.stringify(fetched)
    fetchTool.mockResolvedValue(fetched)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <ToolResultRefDisplay
          sentinel={{ _ref: true, ref: 'r1', original_size_bytes: 100, preview: 'x' } as ToolResultRef}
          sessionId="s1"
        />
      </QueryClientProvider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Show full output' }))
    const seen = JSON.stringify({ note: 'keep', text: BODY }, null, 2)
    await waitFor(() => expect(document.querySelector('pre')?.textContent).toBe(seen))
    const shown = document.querySelector('pre')?.textContent ?? ''
    expect(shown).toBe(seen)
    expect(shown).not.toMatch(/UNTRUSTED_CONTENT|INJECTION SIGNATURE/)
    expect(JSON.stringify(fetched)).toBe(saved)
    expect(fetched.text).toBe(wrap(BODY))
  })
})
