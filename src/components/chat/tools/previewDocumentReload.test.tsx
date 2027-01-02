// Oracle: a preview_document call renders the same readable result after a
// reload as it did live. Live, the tool result frame carries the result text
// with the saved preview record (media, presentation, preview, text) added
// for display; a reloaded transcript keeps that record as the saved result.
// The Result pane must show the saved result text, not the saved record as
// raw JSON.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { releaseHistoryEntryReads, useHistoryEntryReadStore } from '@/lib/historyEntryReads'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { entry, pos } from '../../../../tests/chat-history-paging/fixtures'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'
import { GenericToolCall } from './GenericToolCall'
import { ToolCallBadge } from '../ToolCallBadge'
import { HistoryPreviewToolCall } from './HistoryPreviewToolCall'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

const resultText = [
  'report.pdf (version a1b2c3d4e5f6)',
  'pages 1–3 of 3',
  'thumbnails stored: 3 of 3',
  '[document content is sent to the model for this turn only; not retained; call preview_document again]',
].join('\n')

const previewRecord = {
  media: [
    {
      ref: 'media://page-1',
      filename: 'page-1.png',
      content_type: 'image/png',
      type: 'image',
      caption: 'report.pdf · page 1 of 3',
      page_number: 1,
    },
    {
      ref: 'media://page-2',
      filename: 'page-2.png',
      content_type: 'image/png',
      type: 'image',
      caption: 'report.pdf · page 2 of 3',
      page_number: 2,
    },
    {
      ref: 'media://page-3',
      filename: 'page-3.png',
      content_type: 'image/png',
      type: 'image',
      caption: 'report.pdf · page 3 of 3',
      page_number: 3,
    },
  ],
  presentation: 'page_thumbnails',
  preview: {
    source_name: 'report.pdf',
    source_version: 'a1b2c3d4e5f6',
    page_count: 3,
    first_page: 1,
    last_page: 3,
    outcome: 'complete',
  },
  text: resultText,
}

const args = { file: 'report.pdf' }

function openAll(container: HTMLElement): void {
  for (let guard = 0; guard < 5; guard++) {
    const closed = [...container.querySelectorAll('[aria-expanded="false"]')]
    if (closed.length === 0) return
    for (const toggle of closed) fireEvent.click(toggle)
  }
}

// A tool card draws an arguments pane and a Result pane; the expanded badge
// labels its Result pane only. The caller states which it expects.
function resultPane(expectedPanes = 2): HTMLElement {
  const panes = screen.getAllByRole('region', { name: 'Tool output' })
  expect(panes, 'the number of output panes this card draws').toHaveLength(expectedPanes)
  const results = panes.filter((pane) => pane.previousElementSibling?.textContent?.trim() === 'Result')
  expect(results, 'exactly one pane sits under the Result label').toHaveLength(1)
  return results[0]
}

function liveCard(result: unknown) {
  return (
    <GenericToolCall
      toolName="preview_document"
      args={args}
      result={result}
      status={{ type: 'complete' }}
      isError={false}
      durationMs={12}
      sessionId="sess-preview"
    />
  )
}

function reloadedCard(tool: string, params: Record<string, unknown>, result: unknown) {
  const tc: ToolCall = { id: `call-${tool}`, tool, params, status: 'success', result, duration_ms: 12 }
  return (
    <>
      {renderHistoricalToolCall({
        tc,
        callId: tc.id,
        inlineEvents: undefined,
        activeSessionId: 'sess-preview',
        verboseChatEnabled: true,
        goalRecordEmpty: false,
        liteMode: false,
      })}
    </>
  )
}

beforeEach(() => {
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
  })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useHistoryEntryReadStore.setState({ generations: {}, refused: {} })
  vi.unstubAllGlobals()
})

// A preview with no result text is saved without the `text` key
// (pkg/agent/document_preview_display.go::previewToolRecord), while the live
// frame carried the empty text itself.
const textlessRecord = Object.fromEntries(Object.entries(previewRecord).filter(([key]) => key !== 'text'))

function outputPanes(): Array<{ label: string; text: string }> {
  return screen.queryAllByRole('region', { name: 'Tool output' }).map((pane) => ({
    label: pane.previousElementSibling?.textContent?.trim() ?? '',
    text: pane.textContent ?? '',
  }))
}

function badge(result: unknown) {
  const tc: ToolCall & { call_id: string } = {
    id: 'call-badge-textless', call_id: 'call-badge-textless', tool: 'preview_document',
    params: args, status: 'success', result, duration_ms: 12,
  }
  return <ToolCallBadge toolCall={tc} />
}

// CHANGELOG, "A document preview's result stays readable after a reload": "Now
// it shows the same text as before." docs/documents.md: "it reads the same
// after a reload."
describe('preview_document reload of a result with no text', () => {
  it.each([
    ['tool card', () => liveCard(''), () => reloadedCard('preview_document', args, textlessRecord)],
    ['expanded badge', () => badge(''), () => badge(textlessRecord)],
  ])('the reloaded %s shows what the live one shows, not the saved record', (_name, liveView, reloadedView) => {
    const live = render(liveView())
    openAll(live.container)
    expect(live.container.querySelector('[aria-expanded="true"]'), 'instrument: the live row is open').not.toBeNull()
    const livePanes = outputPanes()
    live.unmount()

    const { container } = render(reloadedView())
    openAll(container)
    expect(container.querySelector('[aria-expanded="true"]'), 'instrument: the reloaded row is open').not.toBeNull()
    expect(outputPanes()).toStrictEqual(livePanes)
    expect(container.textContent, 'the saved record is not printed as raw JSON').not.toContain('"presentation"')
  })

  it('a shortened history row loads the textless record and shows no raw data', async () => {
    const sid = 'sess-preview-textless'
    const position = pos(1)
    const marker = { _history_preview: true as const, original_size_bytes: 51201, preview: 'preview shortened by history paging' }
    const tc: ToolCall = {
      id: 'call-history-textless', tool: 'preview_document', params: args,
      status: 'success', result: marker, duration_ms: 12,
    }
    const full = entry(1, {
      id: 'textless-owner', role: 'assistant', content: '',
      tool_calls: [{ id: tc.id, tool: tc.tool, status: 'success', content_state: 'full', parameters: args, result: textlessRecord }],
    })
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(full), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    })))
    const { container } = render(<HistoryPreviewToolCall tc={tc} marker={marker} sessionId={sid} historyPosition={position} />)
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    expect(screen.getByRole('region', { name: 'Tool output preview' }), 'instrument: not loaded yet').toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Tool output preview' })).toBeNull())
    // Live, this call's result text is empty.
    expect(outputPanes().map((pane) => pane.text).join('')).toBe('')
    expect(container.textContent, 'the saved record is not printed as raw JSON').not.toContain('"presentation"')
    releaseHistoryEntryReads(sid)
  })
})

describe('preview_document reload result', () => {
  it('a reloaded preview call shows its result text, not the saved record as JSON', () => {
    const live = render(liveCard(resultText))
    openAll(live.container)
    const liveText = resultPane().textContent
    expect(liveText, 'instrument: the live card shows the result text').toBe(resultText)
    live.unmount()

    const { container } = render(reloadedCard('preview_document', args, previewRecord))
    openAll(container)
    const reloadedText = resultPane().textContent
    expect(reloadedText, 'the reloaded preview card shows the same readable result as live').toBe(liveText)
    expect(reloadedText, 'the saved record is not printed as raw JSON').not.toContain('"presentation"')
    expect(reloadedText).not.toContain('"media"')
    expect(reloadedText).not.toContain('"preview"')
  })

  it('an expanded ToolCallBadge shows the readable preview text, not the saved record as JSON', () => {
    const tc: ToolCall & { call_id: string } = {
      id: 'call-badge-preview', call_id: 'call-badge-preview', tool: 'preview_document',
      params: args, status: 'success', result: previewRecord, duration_ms: 12,
    }
    const { container } = render(<ToolCallBadge toolCall={tc} />)
    openAll(container)
    const text = resultPane(1).textContent
    expect(text, 'the expanded badge shows the same readable result as live').toBe(resultText)
    expect(text, 'the saved record is not printed as raw JSON').not.toContain('"presentation"')
    expect(text).not.toContain('"media"')
    expect(text).not.toContain('"preview"')
  })

  it('a shortened history row loads the full record and shows the readable preview text', async () => {
    const sid = 'sess-preview-history'
    const position = pos(1)
    const marker = {
      _history_preview: true as const,
      original_size_bytes: 51201,
      preview: 'report.pdf preview shortened by history paging',
    }
    const tc: ToolCall = {
      id: 'call-history-preview', tool: 'preview_document', params: args,
      status: 'success', result: marker, duration_ms: 12,
    }
    const full = entry(1, {
      id: 'preview-owner', role: 'assistant', content: '',
      tool_calls: [{
        id: tc.id, tool: tc.tool, status: 'success', content_state: 'full',
        parameters: args, result: previewRecord,
      }],
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      expect(String(input), 'the shortened row reads the occurrence it belongs to').toBe(
        `/api/v1/sessions/${sid}/messages/${position}`,
      )
      return new Response(JSON.stringify(full), {
        status: 200, headers: { 'Content-Type': 'application/json' },
      })
    }))
    render(<HistoryPreviewToolCall tc={tc} marker={marker} sessionId={sid} historyPosition={position} />)
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    const region = await screen.findByRole('region', { name: 'Tool output' })
    await waitFor(() => expect(region.textContent).toBe(resultText))
    expect(region.textContent, 'the loaded full record shows readable text, not raw JSON').not.toContain('"presentation"')
    expect(region.textContent).not.toContain('"media"')
    expect(region.textContent).not.toContain('"preview"')
    releaseHistoryEntryReads(sid)
  })

  it('control: a reloaded plain text result keeps showing its text', () => {
    const text = 'notes/plan.md:3:harbour lamp checked'
    const { container } = render(reloadedCard('grep', { pattern: 'lamp' }, { text }))
    openAll(container)
    expect(resultPane().textContent).toBe(text)
  })
})
