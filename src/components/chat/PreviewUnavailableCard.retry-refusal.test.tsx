// The duplicate-call-id Retry refusal (#1610) must reach the person through
// the real browser error path: the gateway answers the retry POST with HTTP
// 409, code `preview_call_id_not_unique` and the approved sentence, but the
// shared ApiError.fromResponse deliberately replaces a 409's message with the
// generic "This conflicts with the current state. Please refresh and try
// again." text. Only the HTTP response is stubbed here — retrySessionPreview,
// the request layer and ApiError.fromResponse all stay real — so the test
// proves the sentence the card actually displays, not one a hand-built
// ApiError would smuggle in. A genuine 404 control pins the existing
// unavailable-preview refusal next to it, so a wording fix for the duplicate
// case cannot silently replace it.

import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { MediaAttachment } from '@/store/chat'
import { PreviewUnavailableCard } from './PreviewUnavailableCard'

// Approved user-facing wording (#1610); also pkg/gateway/rest_preview_retry.go's
// previewRetryMsgDuplicateID. The card must show it exactly — no "Retry
// failed: " prefix.
const APPROVED_SENTENCE = 'This preview cannot be retried here. Ask the agent to preview the file again.'

function marker(): MediaAttachment {
  return {
    type: 'image',
    url: '',
    filename: 'report.docx',
    contentType: '',
    toolCallId: 'call-duplicate',
    presentation: 'page_thumbnails',
    unavailableReason: 'renderer_damaged',
  }
}

function renderCard() {
  return render(
    <PreviewUnavailableCard
      sessionId="sess-duplicate"
      toolCallId="call-duplicate"
      sourceName="report.docx"
      reason="renderer_damaged"
      marker={marker()}
    />,
  )
}

// The request layer's CSRF gate refuses a state-changing POST before fetch
// when no CSRF cookie is present (src/lib/api/http.ts::gateAndDispatch), so
// the Retry click could never reach the stubbed HTTP boundary without this.
// Same document.cookie override api.test.ts::stubCookie uses — jsdom exposes
// document.cookie as an unconfigurable getter/setter, so defineProperty it is.
function stubCookie(value: string) {
  Object.defineProperty(document, 'cookie', { configurable: true, get: () => value })
}

// The body shape the gateway actually writes for this refusal
// (pkg/gateway/rest.go::jsonErrCode): {"error": <msg>, "code": <code>} as
// application/json.
function refusalResponse(status: number, body: { error: string; code?: string }) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

afterEach(() => {
  vi.unstubAllGlobals()
  // Remove the override; jsdom reinstates its own descriptor on delete.
  delete (document as { cookie?: unknown }).cookie
})

describe('PreviewUnavailableCard duplicate-call-id Retry refusal (#1610)', () => {
  it('shows exactly the approved sentence and no Retry after the real 409 refusal', async () => {
    const user = userEvent.setup()
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(refusalResponse(409, { error: APPROVED_SENTENCE, code: 'preview_call_id_not_unique' })),
    )
    stubCookie('csrf=test-token')
    renderCard()
    await user.click(screen.getByRole('button', { name: /retry/i }))

    expect(screen.getByTestId('preview-retry-status').textContent).toBe(APPROVED_SENTENCE)
    // The refusal is final for this card: no further Retry button. Exact
    // equality above already rejects the shared generic 409 message.
    expect(screen.queryByRole('button', { name: /retry/i })).toBeNull()
  })

  it('keeps the existing no-longer-available refusal for a genuine 404', async () => {
    const user = userEvent.setup()
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(refusalResponse(404, { error: 'preview not found', code: 'not_found' })),
    )
    stubCookie('csrf=test-token')
    renderCard()
    await user.click(screen.getByRole('button', { name: /retry/i }))

    expect(screen.getByTestId('preview-retry-status').textContent).toBe('This preview is no longer available.')
    expect(screen.queryByRole('button', { name: /retry/i })).toBeNull()
  })
})
