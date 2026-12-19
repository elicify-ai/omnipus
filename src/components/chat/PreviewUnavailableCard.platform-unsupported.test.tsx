// Windows has no Office page pictures in this version: the MediaPreview
// unavailable_reason `platform_unsupported` must show its own text and NO
// Retry button (a Retry cannot succeed on this platform). The older
// browser_missing row keeps its text and its no-Retry behaviour.

import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { MediaAttachment } from '@/store/chat'
import type { MediaPreview } from '@/lib/api/generated/asyncapi-types'
import { PreviewUnavailableCard } from './PreviewUnavailableCard'

type Reason = NonNullable<MediaPreview['unavailable_reason']>

// `platform_unsupported` is not yet in the generated union; the cast keeps
// this file compiling before and after the contract gains the value.
const PLATFORM_UNSUPPORTED = 'platform_unsupported' as unknown as Reason

function marker(reason: Reason): MediaAttachment {
  return {
    type: 'image',
    url: '',
    filename: 'report.docx',
    contentType: '',
    toolCallId: 'call-platform',
    presentation: 'page_thumbnails',
    unavailableReason: reason,
  }
}

function renderCard(reason: Reason) {
  return render(
    <PreviewUnavailableCard
      sessionId="sess-platform"
      toolCallId="call-platform"
      sourceName="report.docx"
      reason={reason}
      marker={marker(reason)}
    />,
  )
}

describe('PreviewUnavailableCard platform_unsupported', () => {
  it('says page pictures are not available on Windows in this version', () => {
    renderCard(PLATFORM_UNSUPPORTED)
    expect(
      screen.getByText('Page previews unavailable — page pictures are not available on Windows in this version'),
    ).toBeTruthy()
  })

  it('shows no Retry button', () => {
    renderCard(PLATFORM_UNSUPPORTED)
    expect(screen.queryByRole('button', { name: /retry/i })).toBeNull()
    expect(screen.queryByText('Retry')).toBeNull()
  })
})

describe('PreviewUnavailableCard browser_missing (unchanged)', () => {
  it('keeps its text and shows no Retry button', () => {
    renderCard('browser_missing')
    expect(screen.getByText('Page previews unavailable — no browser is available to draw the pages')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /retry/i })).toBeNull()
  })

  it('a retryable reason still shows Retry (guards the no-Retry assertions)', () => {
    renderCard('renderer_failed')
    expect(screen.getByRole('button', { name: /retry/i })).toBeTruthy()
  })
})
