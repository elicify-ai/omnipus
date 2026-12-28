// Oracle: a preview_document call renders the same readable result after a
// reload as it did live. Live, the tool result frame carries the result text
// with the saved preview record (media, presentation, preview, text) added
// for display; a reloaded transcript keeps that record as the saved result.
// The Result pane must show the saved result text, not the saved record as
// raw JSON.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'
import { GenericToolCall } from './GenericToolCall'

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

function resultPane(): HTMLElement {
  const panes = screen.getAllByRole('region', { name: 'Tool output' })
  expect(panes, 'an arguments pane and a Result pane').toHaveLength(2)
  return panes[1]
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
    useChatPreferencesStore.setState({ verboseChatEnabled: true })
  })
})

afterEach(() => {
  cleanup()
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

  it('control: a reloaded plain text result keeps showing its text', () => {
    const text = 'notes/plan.md:3:harbour lamp checked'
    const { container } = render(reloadedCard('grep', { pattern: 'lamp' }, { text }))
    openAll(container)
    expect(resultPane().textContent).toBe(text)
  })
})
