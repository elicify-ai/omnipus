// The renderer_missing card must tell the user how to register the PDF
// renderer: the command name AND the folder placeholder. Dropping either
// leaves guidance the user cannot act on.

import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { MediaAttachment } from '@/store/chat'
import { PreviewUnavailableCard } from './PreviewUnavailableCard'

const marker: MediaAttachment = {
  type: 'image',
  url: '',
  filename: 'report.docx',
  contentType: '',
  toolCallId: 'call-guidance',
  presentation: 'page_thumbnails',
  unavailableReason: 'renderer_missing',
}

describe('PreviewUnavailableCard renderer_missing guidance', () => {
  it('names "omnipus pdf-renderer register <folder>" with the folder', () => {
    render(
      <PreviewUnavailableCard
        sessionId="sess-guidance"
        toolCallId="call-guidance"
        sourceName="report.docx"
        reason="renderer_missing"
        marker={marker}
      />,
    )
    const code = screen.getByTestId('preview-install-guidance').querySelector('code')
    expect(code).not.toBeNull()
    expect(code?.textContent).toBe('omnipus pdf-renderer register <folder>')
  })
})
