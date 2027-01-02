import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PermissionDenied, ServerFrame, ToolResultRef } from '@/lib/api/generated/asyncapi-types'
import { useChatStore, type ChatMessage } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { VirtualAssistantMessageRow } from './ChatScreen'
import { MessageItem } from './MessageItem'

// Stub only the optional checklist history read; keep React Query and the
// store, grouping, disclosure, and result renderers real.
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))

const SID = 'session-step-review-2313'
const REPLY = 'reply-step-review-2313'
const TURN = 'turn-step-review-2313'
const FAILURE = /\b(?:failed|failure|error)\b/i
const STEP_FAILURE = /(?=.*\bstep\b)(?=.*\b(?:failed|failure|error)\b)/i
const LIVE_REGION = '[aria-live="polite"], [aria-live="assertive"], [role~="alert"], [role~="status"], [role~="log"]'

function send(...frames: ServerFrame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function start(tool: string, params: Record<string, unknown> = {}): ServerFrame {
  return { type: 'tool_call_start', session_id: SID, call_id: `call-${tool}`, tool, params }
}

function finish(tool: string, status: 'success' | 'error', result: unknown): ServerFrame {
  return { type: 'tool_call_result', session_id: SID, call_id: `call-${tool}`, tool, result, status }
}

function beginReply() {
  send({ type: 'token', session_id: SID, message_id: REPLY, turn_id: TURN, content: 'I will check the available context.' })
}

function renderWithQuery(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [])
  client.setQueryData(['workspaces'], [])
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

function renderFrameReply() {
  const message = useChatStore.getState().messages.find(({ id }) => id === REPLY)
  if (!message) throw new Error('Expected the token frame to create the assistant reply')
  renderWithQuery(<VirtualAssistantMessageRow message={message} liteMode={false} delegationEvents={[]} pairedReplyToIds={new Set()} />)
  return within(screen.getByRole('article'))
}

type ReplyQueries = ReturnType<typeof within>

function expectAccessibleFailure(reply: ReplyQueries) {
  const step = reply.getByRole('button', { name: /\bstep\b/i, expanded: false })
  expect(
    reply.queryByRole('button', { name: STEP_FAILURE, expanded: false }) ??
    reply.queryByRole('button', { name: /\bstep\b/i, description: FAILURE, expanded: false }),
    'the collapsed Step exposes a generic non-color failure cue',
  ).toBe(step)
  return step
}

beforeEach(() => {
  useSessionStore.setState({ activeSessionId: SID })
  useChatStore.getState().resetSession()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
})

afterEach(() => {
  useChatStore.getState().resetSession()
  useSessionStore.setState({ activeSessionId: null })
})

describe('#2313 — Normal Step review regressions', () => {
  it('shows a failed offloaded result as a safe preview only after disclosure, without a full-output action', async () => {
    const preview = 'Context lookup could not finish.'
    // A replay ToolResultRef carries the first 4 KiB of the encoded result.
    // The existing shortened-preview policy replaces whole-value redactions.
    const previewBytes = 4 * 1024
    const redaction = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
    const encoded = JSON.stringify({ reason: preview, text: redaction, details: 'x'.repeat(64 * 1024) })
    const offloaded: ToolResultRef = {
      _ref: true,
      ref: 'existing-result-reference',
      original_size_bytes: encoded.length, // All fixture bytes are ASCII.
      preview: encoded.slice(0, previewBytes),
    }
    beginReply()
    send(start('recall_memory', { query: 'context' }), finish('recall_memory', 'error', offloaded))
    const reply = renderFrameReply()
    const step = expectAccessibleFailure(reply)
    expect(reply.queryByText(preview, { exact: false })).not.toBeInTheDocument()
    expect(step).not.toHaveAccessibleName(/Context lookup/i)
    expect(step).not.toHaveAccessibleDescription(/Context lookup/i)

    const user = userEvent.setup()
    await user.click(step)
    expect(step).toHaveAttribute('aria-expanded', 'true')
    const shown = reply.getByText(preview, { exact: false })
    expect(shown).toBeVisible()
    expect(shown.textContent, 'keep the preview and present the redaction in plain language').toBe(
      offloaded.preview.replace(redaction, 'This text is hidden because Protection is set to High.'),
    )
    expect(reply.queryByRole('button', { name: /show full output/i })).not.toBeInTheDocument()
    expect(reply.queryByRole('link', { name: /show full output/i })).not.toBeInTheDocument()

    await user.click(step)
    expect(step).toHaveAttribute('aria-expanded', 'false')
    expect(reply.queryByText(preview, { exact: false })).not.toBeInTheDocument()
  })

  it('shows masked inline JSON failure detail only after disclosure, without a full-output action', async () => {
    const reason = 'Saved notes could not be indexed.'
    const redaction = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
    const masked = 'This text is hidden because Protection is set to High.'
    // An ordinary JSON object, not a result reference or a saved text envelope.
    // The result frame signals failure by status alone, with no error string.
    beginReply()
    send(start('recall_memory', { query: 'notes' }), finish('recall_memory', 'error', { reason, text: redaction }))
    const reply = renderFrameReply()
    const article = screen.getByRole('article')
    const step = expectAccessibleFailure(reply)
    expect(article).not.toHaveTextContent(reason)
    expect(article).not.toHaveTextContent(masked)
    expect(article).not.toHaveTextContent(redaction)
    expect(step).not.toHaveAccessibleName(/Saved notes/i)
    expect(step).not.toHaveAccessibleDescription(/Saved notes/i)

    const user = userEvent.setup()
    await user.click(step)
    expect(step).toHaveAttribute('aria-expanded', 'true')
    expect(reply.getByText(reason, { exact: false })).toBeVisible()
    expect(reply.getByText(masked, { exact: false })).toBeVisible()
    expect(article).not.toHaveTextContent(redaction)
    expect(reply.queryByRole('button', { name: /show full output/i })).not.toBeInTheDocument()
    expect(reply.queryByRole('link', { name: /show full output/i })).not.toBeInTheDocument()
  })

  it('keeps the fallback MessageItem Step neutral when a cancelled saved call retains a stale denial', async () => {
    const denial: PermissionDenied = {
      error: 'permission_denied',
      tool: 'recall_memory',
      message: 'Access to the saved notes was denied.',
      reason: 'The previous policy check denied access.',
      permanent: true,
    }
    // The persisted failure envelope can coexist with the authoritative
    // cancelled status; there is deliberately no matching live call.
    const message: ChatMessage = {
      id: REPLY,
      session_id: SID,
      role: 'assistant',
      content: 'I stopped checking the saved notes.',
      timestamp: '2026-12-29T00:00:00Z',
      status: 'done',
      tool_calls: [{
        id: 'call-recall_memory', tool: 'recall_memory', params: { query: 'context' }, status: 'cancelled',
        result: { error: true, text: JSON.stringify(denial) },
      }],
    }
    renderWithQuery(<MessageItem message={message} />)
    const step = screen.getByRole('button', { name: /\bstep\b/i, expanded: false })
    expect.soft(step).toHaveAccessibleName('Step · Recall memory')
    expect.soft(step).not.toHaveAccessibleDescription(/failed|failure|error/i)

    await userEvent.setup().click(step)
    expect(screen.getByText('Cancelled')).toBeVisible()
    expect(screen.queryByText('Permission denied')).not.toBeInTheDocument()
    expect(screen.queryByText(denial.reason)).not.toBeInTheDocument()
  })

  it('updates the running action and count outside live regions but still exposes the collapsed failure cue', () => {
    beginReply()
    send(start('get_usage'))
    const reply = renderFrameReply()
    const article = screen.getByRole('article')
    const expectQuietLabel = (label: RegExp) => {
      const step = reply.getByRole('button', { name: label, expanded: false })
      expect(step).toHaveTextContent(label)
      const liveCopy = [...article.querySelectorAll(LIVE_REGION)].map((region) => region.textContent ?? '')
      expect.soft(step.closest(LIVE_REGION), `no live region around ${label}`).toBeNull()
      expect.soft(liveCopy.filter((text) => /get token usage|recall memory|\+\d+ more/i.test(text)),
        `no live copy of the running action or count for ${label}`,
      ).toEqual([])
    }

    expectQuietLabel(/^step\s*·\s*get token usage$/i)
    send(start('recall_memory', { query: 'context' }))
    expectQuietLabel(/^step\s*·\s*get token usage \+1 more$/i)
    send(finish('get_usage', 'success', { tokens: 12 }))
    expectQuietLabel(/^step\s*·\s*recall memory$/i)

    const reason = 'Saved notes lookup failed.'
    send(finish('recall_memory', 'error', reason))
    const failedStep = expectAccessibleFailure(reply)
    expect(failedStep).not.toHaveAccessibleName(/recall memory/i)
    expect(reply.queryByText(reason)).not.toBeInTheDocument()
  })
})
