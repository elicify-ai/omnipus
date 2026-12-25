// Notifications spec §11.2: a helper event is drawn as a system line of its
// kind's type, warning for verdict_unmet, not_verified, resume_refused,
// timed_out, blocker and failed, info for stopped, restarted, finished and
// question. §11.1 gives each type its icon and its visually hidden prefix, and
// says a live line is announced once and history is never announced. The row
// keeps its test id and data- attributes, and long text stays folded in a
// native details/summary (parent-wake visibility spec §19). #1604.
//
// The icons are recognised by their drawn shapes and the prefix by the hidden
// text, so no new attribute of the implementation is relied on. jsdom has no
// layout, so folding is checked through the classes the browser lays out from.
import { cleanup, fireEvent, render, screen, act, waitFor } from '@testing-library/react'
import { Info, Warning, type Icon, type IconWeight } from '@phosphor-icons/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore, type ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import type { ServerFrame } from '@/lib/ws'
import { SystemMessage, VirtualSystemMessageRow } from './SystemMessageRows'

const live = vi.hoisted(() => ({ messageId: '' }))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: live.messageId, role: 'system', status: { type: 'complete' }, content: [] }),
}))

type Kind = NonNullable<ChatMessage['helperEvent']>['kind']
type Level = 'warning' | 'info'

// Typed by the contract's kinds, so a kind added there fails the typecheck here.
const LEVEL_OF: Record<Kind, Level> = {
  verdict_unmet: 'warning',
  not_verified: 'warning',
  resume_refused: 'warning',
  timed_out: 'warning',
  blocker: 'warning',
  failed: 'warning',
  stopped: 'info',
  restarted: 'info',
  finished: 'info',
  question: 'info',
}
const KINDS = Object.entries(LEVEL_OF) as [Kind, Level][]
// §11.1 table.
const STYLE: Record<Level, { glyph: Icon; prefix: string }> = {
  warning: { glyph: Warning, prefix: 'Warning:' },
  info: { glyph: Info, prefix: 'Info:' },
}

const SID = 'helper-row-system-line'
const sentenceFor = (kind: Kind) => `Researcher reports a ${kind.replace(/_/g, ' ')} event.`
const LONG = 'Researcher handed back: the migration plan is drafted, every table has a rollback step, and the two open questions about the archive retention window and the audit export format are written down for you to decide before anything runs.'

const LIVE_REGIONS = '[aria-live]:not([aria-live="off"]), [role="status"], [role="alert"], [role="log"]'

function regionsSaying(sentence: string): Element[] {
  return Array.from(document.body.querySelectorAll(LIVE_REGIONS)).filter((node) => (node.textContent ?? '').includes(sentence))
}

/** What a sighted person reads: the text without the visually hidden parts. */
function visibleText(root: HTMLElement): string {
  const copy = root.cloneNode(true) as HTMLElement
  copy.querySelectorAll('.sr-only').forEach((element) => element.remove())
  return (copy.textContent ?? '').replace(/\s+/g, ' ').trim()
}

function hiddenPrefixes(root: HTMLElement): string[] {
  return Array.from(root.querySelectorAll('.sr-only'))
    .filter((element) => !element.matches(LIVE_REGIONS))
    .map((element) => (element.textContent ?? '').trim())
}

const ICON_WEIGHTS: IconWeight[] = ['thin', 'light', 'regular', 'bold', 'fill', 'duotone']

/** The drawn shapes of one icon, in every weight it can be drawn. */
function shapesOf(Glyph: Icon): string[] {
  return ICON_WEIGHTS.map((weight) => {
    const view = render(<Glyph weight={weight} />)
    const shape = view.container.querySelector('svg')?.innerHTML ?? ''
    view.unmount()
    return shape
  })
}

function drawn(root: HTMLElement, shapes: string[]): number {
  return Array.from(root.querySelectorAll('svg')).filter((svg) => shapes.includes(svg.innerHTML)).length
}

function frameFor(kind: Kind, messageId: string, text: string): ServerFrame {
  return {
    type: 'helper_event',
    session_id: SID,
    message_id: messageId,
    helper_event: { helper_session_id: 'helper-1', kind, text, created_at: '2026-12-24T12:00:00Z' },
  } as unknown as ServerFrame
}

/** The frame goes through the real store while the chat is open. */
function arriveLive(kind: Kind, messageId = `live-${kind}`, text = sentenceFor(kind)): ChatMessage {
  act(() => {
    useChatStore.getState().handleFrame(frameFor(kind, messageId, text))
  })
  const stored = useChatStore.getState().messagesById[messageId]
  expect(stored?.helperEvent?.kind, 'instrument: the live frame became a helper row').toBe(kind)
  return stored as ChatMessage
}

/** A saved entry as history loads it after a reload: no announcement cue. */
function fromHistory(kind: Kind, id = `saved-${kind}`, text = sentenceFor(kind)): ChatMessage {
  return {
    id,
    role: 'system',
    content: text,
    status: 'done',
    timestamp: '2026-12-24T12:00:00Z',
    helperEvent: { helper_session_id: 'helper-1', kind, text, created_at: '2026-12-24T12:00:00Z' },
  } as ChatMessage
}

function renderLive(message: ChatMessage) {
  live.messageId = message.id
  return render(<SystemMessage />)
}

async function settle(): Promise<void> {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 50))
  })
}

beforeEach(() => {
  useSessionStore.setState({ activeSessionId: SID })
  useChatStore.setState({ sessionsById: {}, messages: [], messagesById: {} } as never)
  useChatPreferencesStore.setState({ detailLevel: 'normal' } as never)
})

afterEach(() => {
  cleanup()
})

describe('the two helper line styles can be told apart', () => {
  it('has distinct Info and Warning shapes, so the icon checks can fail', () => {
    const info = shapesOf(Info)
    const warning = shapesOf(Warning)
    expect([...info, ...warning].every((shape) => shape.length > 0), 'every icon draws a shape').toBe(true)
    expect(info.filter((shape) => warning.includes(shape))).toEqual([])
  })
})

describe.each(KINDS)('a %s helper event is a %s line', (kind, level) => {
  const other: Level = level === 'warning' ? 'info' : 'warning'
  const text = sentenceFor(kind)

  async function expectLineOfItsType(container: HTMLElement) {
    const own = shapesOf(STYLE[level].glyph)
    const wrong = shapesOf(STYLE[other].glyph)
    await waitFor(() => expect(visibleText(container), 'the sentence shows once, as sent').toBe(text))
    const row = screen.getByTestId('helper-event-line')
    expect(row.getAttribute('data-helper-event-kind')).toBe(kind)
    expect(row.hasAttribute('data-repair-pending'), 'a saved row is not marked as waiting').toBe(false)
    expect(drawn(container, own), `the ${level} icon`).toBe(1)
    expect(drawn(container, wrong), `no ${other} icon`).toBe(0)
    const hidden = hiddenPrefixes(container)
    expect(hidden.filter((value) => value.startsWith(STYLE[level].prefix)), `screen readers hear "${STYLE[level].prefix}"`).toHaveLength(1)
    expect(hidden.filter((value) => value.startsWith(STYLE[other].prefix))).toEqual([])
  }

  it('live', async () => {
    const { container } = renderLive(arriveLive(kind))

    await expectLineOfItsType(container)
    await waitFor(() => expect(regionsSaying(text), 'announced once').toHaveLength(1))
  })

  it('after a reload', async () => {
    const { container } = render(<VirtualSystemMessageRow message={fromHistory(kind)} />)

    await expectLineOfItsType(container)
    await settle()
    expect(regionsSaying(text), 'history is never announced').toHaveLength(0)
  })
})

describe('what a helper row keeps', () => {
  it('announces a live row once, also when it is mounted again', async () => {
    const message = arriveLive('failed')
    const text = sentenceFor('failed')
    const first = renderLive(message)
    await waitFor(() => expect(regionsSaying(text)).toHaveLength(1))
    first.unmount()

    const again = renderLive(message)
    await settle()
    expect(regionsSaying(text), 'the same row mounted again stays silent').toHaveLength(0)
    again.unmount()

    // It moves from the live tail to the history list, which also remounts it.
    render(<VirtualSystemMessageRow message={message} />)
    await settle()
    expect(regionsSaying(text), 'and silent in the history list').toHaveLength(0)

    // Control: the count can see an announcement, because a new event makes one.
    const next = arriveLive('blocker')
    renderLive(next)
    await waitFor(() => expect(regionsSaying(sentenceFor('blocker'))).toHaveLength(1))
  })

  it('marks a row still waiting to be saved', async () => {
    render(<VirtualSystemMessageRow message={fromHistory('question', 'repair-pending-question')} />)

    const row = screen.getByTestId('helper-event-line')
    expect(row.getAttribute('data-repair-pending')).toBe('true')
    expect(row.getAttribute('data-helper-event-kind')).toBe('question')
  })

  it('keeps long text folded until opened, and unfolds all of it', () => {
    const { container } = render(<VirtualSystemMessageRow message={fromHistory('finished', 'saved-long', LONG)} />)
    const summary = container.querySelector('summary')
    expect(summary, 'the text sits in a native summary').not.toBeNull()
    expect(summary!.textContent).toContain(LONG)
    const details = summary!.closest('details')!
    expect(details.open, 'closed at first').toBe(false)
    const clipped = Array.from(summary!.querySelectorAll('*')).filter(
      (element) => (element.textContent ?? '').includes(LONG) && /(^|\s)(truncate|line-clamp-\d+)(\s|$)/.test(element.getAttribute('class') ?? ''),
    )
    expect(clipped.length, 'the closed row clips the text').toBeGreaterThan(0)

    fireEvent.click(summary!)
    expect(details.open).toBe(true)
    for (const element of clipped) {
      const classes = element.getAttribute('class') ?? ''
      const stillClipped = /(^|\s)(truncate|line-clamp-\d+)(\s|$)/.test(classes)
      expect(
        !stillClipped || /group-open:(whitespace-pre-wrap|whitespace-normal|line-clamp-none|overflow-visible)/.test(classes),
        'opening shows the whole text',
      ).toBe(true)
    }
  })
})
