// Oracle: #2059 (visual audit F07), hands-on round 3 (VA-01b) — a helper's
// hand-back line ("<helper> handed back …", HelperEventRow) is a standalone
// line between messages, so it follows the same rule as every other chat
// notice: it sits in the composer's centred column (ChatColumn: mx-auto,
// w-full, max-w-3xl) and fills it, with the column's 16 px inset applied once
// (no second inset from the row wrapper, no narrower max-w-2xl cap). Its whole
// sentence is in the DOM. Checked on both real rendering paths: the live
// AssistantUI row (SystemMessage) and the history/reload row
// (VirtualSystemMessageRow). jsdom has no layout, so the oracle is the class
// contract the browser lays out from.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import type { ChatMessage } from '@/store/chat/types'

const ROW_ID = 'helper-event-column'
const LONG = 'Researcher handed back: the migration plan is drafted, every table has a rollback step, and the two open questions about the archive retention window and the audit export format are written down for you to decide before anything runs.'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: ROW_ID, role: 'system', status: { type: 'complete' }, content: [] }),
}))

const INSET = 'px-[var(--space-3)]'

function row(): ChatMessage {
  return {
    id: ROW_ID,
    role: 'system',
    content: LONG,
    timestamp: '2026-12-04T05:00:00Z',
    helperEvent: { helper_session_id: 'helper-1', kind: 'finished', text: LONG, created_at: '2026-12-04T05:00:00Z' },
  } as ChatMessage
}

function expectFillsComposerColumn(container: HTMLElement) {
  const line = screen.getByTestId('helper-event-line')
  const column = line.closest<HTMLElement>('[data-chat-column]')
  expect(column, 'the hand-back line sits in the chat column, not a centred 588 px box').not.toBeNull()
  expect(column!.className.split(/\s+/)).toEqual(expect.arrayContaining(['mx-auto', 'w-full', 'max-w-3xl']))
  expect(line.className.split(/\s+/), 'the line fills the column').toContain('w-full')
  expect(line.className, 'no narrower cap than the column').not.toMatch(/(^|\s)max-w-/)
  // Walk every ancestor up to the render container — through the column AND
  // the message row wrapper above it (SystemMessage / VirtualSystemMessageRow),
  // so a padding or centring put back on that wrapper is caught too.
  expect(container.contains(column), 'instrument: the walk reaches the row wrapper above the column').toBe(true)
  let insets = 0
  let passedColumn = false
  for (let el: HTMLElement | null = line; el && el !== container; el = el.parentElement) {
    const classes = el.className.split(/\s+/)
    if (classes.includes(INSET)) insets++
    expect(classes, `no centred wrapper on <${el.tagName.toLowerCase()}> around the line`).not.toContain('justify-center')
    if (el === column) passedColumn = true
  }
  expect(passedColumn, 'instrument: the walk went through the column').toBe(true)
  expect(insets, 'the 16 px inset is applied once (the column\'s), so the line spans the composer card').toBe(1)
  expect(line.textContent, 'the whole sentence is rendered').toContain(LONG)
}

afterEach(() => {
  cleanup()
})

describe('#2059 — the helper hand-back line sits in the composer column', () => {
  it('history/reload row', async () => {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    const { container } = render(<VirtualSystemMessageRow message={row()} />)
    expectFillsComposerColumn(container)
  })

  it('live row', async () => {
    const { useChatStore } = await import('@/store/chat')
    useChatStore.setState({ messagesById: { [ROW_ID]: row() } } as never)
    const { SystemMessage } = await import('./SystemMessageRows')
    const { container } = render(<SystemMessage />)
    expectFillsComposerColumn(container)
  })
})
