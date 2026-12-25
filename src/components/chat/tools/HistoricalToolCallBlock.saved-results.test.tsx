// Oracle: #2059 round 10 (review R8-C1/F5 and R8-C2/F6) -- a reloaded tool
// call reaches the same card, showing the same content, as it did live.
//
// The reload path here is the real historical dispatcher
// (renderHistoricalToolCall, which ChatScreen's saved rows call). Saved
// results are the { text } envelope pkg/agent/tool_result_transcript.go::
// projectRecordedResult writes around the tool's text. "Live" is what the
// live AssistantUI registration renders for the same call: the dedicated
// BrowserNavigateBlock / DraftLinkBlock (OmnipusRuntimeProvider registers
// browser.navigate, browser_navigate, create_email_draft and
// create-email-draft), fed the bare tool text the live frame carries.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'
import { BrowserNavigateBlock } from './BrowserNavigate'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

function savedCall(tool: string, params: Record<string, unknown>, text: string): ToolCall {
  return { id: `call-${tool}`, tool, params, status: 'success', result: { text }, duration_ms: 12 }
}

function dispatch(tc: ToolCall) {
  return renderHistoricalToolCall({
    tc,
    callId: tc.id,
    inlineEvents: undefined,
    activeSessionId: 'sess-reload',
    verboseChatEnabled: true,
    goalRecordEmpty: false,
    liteMode: false,
  })
}

function openAll(container: HTMLElement): void {
  for (let guard = 0; guard < 5; guard++) {
    const closed = [...container.querySelectorAll('[aria-expanded="false"]')]
    if (closed.length === 0) return
    for (const toggle of closed) fireEvent.click(toggle)
  }
}

beforeEach(() => {
  act(() => { useChatPreferencesStore.setState({ detailLevel: 'verbose' }) })
})

afterEach(() => {
  cleanup()
})

describe('#2059 round 10 -- a reloaded generic result shows the tool text', () => {
  it('a multiline grep shows its lines, not the saved wrapper', () => {
    const text = 'notes.md:3:harbour lamp checked\nnotes.md:9:breakwater lamp out'
    const { container } = render(<>{dispatch(savedCall('grep', { pattern: 'lamp' }, text))}</>)
    expect(screen.getByTestId('tool-call-badge'), 'instrument: grep is drawn by the generic card').toBeInTheDocument()
    openAll(container)
    // The generic card labels both its arguments pane and its Result pane "Tool output"; the Result pane is the second.
    const panes = screen.getAllByRole('region', { name: 'Tool output' })
    expect(panes, 'instrument: an arguments pane and a Result pane').toHaveLength(2)
    expect(panes[1].textContent, 'the Result pane shows the text exactly, as live').toBe(text)
  })
})

describe('#2059 round 10 -- a reloaded navigation reaches its own card', () => {
  const text = '{"url":"https://example.com/","title":"Example Domain"}'
  const args = { url: 'https://example.com/' }

  for (const tool of ['browser.navigate', 'browser_navigate']) {
    it(`${tool}: the same card as live, with the page title`, () => {
      const live = render(<BrowserNavigateBlock toolName={tool} args={args} result={text} isRunning={false} />)
      openAll(live.container)
      const liveHtml = live.container.innerHTML
      expect(liveHtml, 'instrument: the live card shows the page title').toContain('Example Domain')
      live.unmount()

      const { container } = render(<>{dispatch(savedCall(tool, args, text))}</>)
      expect(screen.queryByTestId('tool-call-badge'), 'not the generic card').toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line'), 'no name-only generic line either').toBeNull()
      openAll(container)
      expect(container.innerHTML, 'the reloaded call renders exactly as the live card').toBe(liveHtml)
    })
  }
})

describe('#2059 round 10 (hands-on VA-12) -- the captured browser_navigate call matches live after a reload', () => {
  // Verbatim from the validator transcript (session main-session-01M8ZW6MNADTQJYJMPQVVAWVP9+mia):
  // the tool's text carries the untrusted-content markers; live the Result pane shows that text.
  const text = '[UNTRUSTED_CONTENT]\n{"redirected_from":"https://example.com","title":"Example Domain","url":"https://example.com/"}\n[/UNTRUSTED_CONTENT]'
  const args = { url: 'https://example.com' }

  it('the reloaded card is the live card, with no {"text": wrapper', () => {
    const live = render(<BrowserNavigateBlock toolName="browser_navigate" args={args} result={text} isRunning={false} />)
    openAll(live.container)
    const liveHtml = live.container.innerHTML
    expect(live.container.textContent, 'instrument: live shows the page title').toContain('Example Domain')
    live.unmount()

    const { container } = render(<>{dispatch(savedCall('browser_navigate', args, text))}</>)
    openAll(container)
    expect(container.textContent).not.toContain('"text"')
    expect(container.innerHTML, 'the reloaded call renders exactly as the live card').toBe(liveHtml)
  })
})

describe('#2059 round 10 -- a reloaded email draft reaches its own card', () => {
  const text = '{"created":true,"message_id":"<draft-1@example.test>","uid":7,"uidvalidity":3,"chat_link":"/#/workspaces/ws-1/mail/mia/drafts/3-7"}'
  const args = { to: 'ana@example.test', subject: 'Harbour log' }

  for (const tool of ['create_email_draft', 'create-email-draft']) {
    it(`${tool}: the draft card with Open draft, as live`, async () => {
      render(<>{dispatch(savedCall(tool, args, text))}</>)
      expect(await screen.findByTestId('draft-link-toggle'), 'the draft card, not the generic one').toBeInTheDocument()
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
      expect(screen.getByText('Open draft'), 'the created draft can be opened, as live').toBeInTheDocument()
    })
  }
})
