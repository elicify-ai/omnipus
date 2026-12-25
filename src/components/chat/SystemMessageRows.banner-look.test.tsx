// Notifications spec §11.2 row "Ordinary system banners" (#1604) and §11.1
// LK-2 to LK-4: a banner such as "Started a new chat." or a
// long help text is a grey information line drawn by SystemLine, live and after
// a reload. The pill goes, the full text and its line breaks stay, and the row
// is announced no more than before. Checked on both rendering paths: the live
// AssistantUI row (SystemMessage) and the history/reload row
// (VirtualSystemMessageRow). jsdom has no layout, so line breaks and clipping
// are checked through the CSS classes.
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, within } from '@testing-library/react'
import { Info } from '@phosphor-icons/react'
import type { ChatMessage } from '@/store/chat/types'
import { expectTypedLine, iconsOf, LIVE_REGIONS } from '@/test/errorLine'

// The live AssistantUI row: its message id and text part.
const liveRow = vi.hoisted(() => ({ id: 'sys-banner-line', text: '' }))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: liveRow.id, role: 'system', status: { type: 'complete' }, content: [{ type: 'text', text: liveRow.text }] }),
  MessagePrimitive: {
    Parts: ({ children }: { children?: unknown }) => typeof children === 'function'
      ? (children as (props: { part: { type: 'text'; text: string } }) => ReactNode)({ part: { type: 'text', text: liveRow.text } })
      : null,
  },
}))

const NEW_CHAT = 'Started a new chat.'
const HELP = [
  'Commands you can type here:',
  '/new — start a new chat with the same agent',
  '/clear — start again with a fresh context; the history of this chat is kept and you can still read it above',
  '/help — show this list',
].join('\n')

// Utilities that hide or cut text instead of wrapping it.
const CLIPPING = /(^|\s)(truncate|text-ellipsis|text-clip|whitespace-nowrap|overflow-hidden|overflow-x-hidden|overflow-clip|line-clamp-\d+|line-clamp-\[[^\]]*\])(?=\s|$)/
const KEEPS_BREAKS = /(^|\s)whitespace-(pre|pre-wrap|pre-line|break-spaces)(?=\s|$)/

const banner = (content: string): ChatMessage =>
  ({ id: liveRow.id, role: 'system', status: 'done', content, timestamp: '2026-12-25T05:00:00Z' }) as ChatMessage

async function renderRow(content: string, path: 'live' | 'history'): Promise<HTMLElement> {
  if (path === 'history') {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    return render(<VirtualSystemMessageRow message={banner(content)} />).container
  }
  const { useChatStore } = await import('@/store/chat')
  liveRow.text = content
  useChatStore.setState({ messagesById: { [liveRow.id]: banner(content) } } as never)
  const { SystemMessage } = await import('./SystemMessageRows')
  return render(<SystemMessage />).container
}

/** The text colour class that applies to `node`: its own, else the nearest one up to `line`. */
function colourOf(node: Element, line: Element): string | undefined {
  for (let current: Element | null = node; current; current = current.parentElement) {
    const colour = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/.exec(current.getAttribute('class') ?? '')?.[1]
    if (colour) return colour
    if (current === line) break
  }
  return undefined
}

/** What a sighted person reads on the line; a `<br>` counts as a line break. */
function visibleText(line: Element): string {
  const copy = line.cloneNode(true) as Element
  copy.querySelectorAll('.sr-only').forEach((node) => node.remove())
  copy.querySelectorAll('br').forEach((node) => node.replaceWith('\n'))
  return copy.textContent ?? ''
}

afterEach(() => cleanup())

describe.each(['history', 'live'] as const)('an ordinary system banner, %s row', (path) => {
  it.each([['a new chat', NEW_CHAT], ['help text', HELP]] as const)('%s: is a grey info line with the whole text and no pill', async (_name, content) => {
    const container = await renderRow(content, path)

    const line = container.querySelector<HTMLElement>('[data-line-type]')
    expect(line, 'the banner is drawn by the shared chat line').not.toBeNull()
    expectTypedLine(line!, 'info', Info, 'Info:')
    expect(line).not.toHaveAttribute('data-in-progress')
    const firstLine = content.split('\n')[0]!
    const holder = Array.from(line!.querySelectorAll<Element>('*')).reverse()
      .find((node) => !node.closest('.sr-only') && node.textContent?.includes(firstLine)) ?? line!
    expect(colourOf(iconsOf(line!, Info)[0]!, line!), 'a muted sign').toBe('--color-muted')
    expect(colourOf(holder, line!), 'muted text').toBe('--color-muted')
    expect(visibleText(line!), 'the whole text, nothing cut').toBe(content)
    expect(within(line!).queryByRole('button'), 'no action').toBeNull()
    expect(line!.querySelector(LIVE_REGIONS), 'announced as before: the row adds no announcement').toBeNull()
    expect(container.querySelector('.rounded-full'), 'no grey pill').toBeNull()
    expect(
      [line!, ...line!.querySelectorAll('*')].filter((element) => /(^|\s)(border|bg)(-|\[|\s|$)/.test(element.getAttribute('class') ?? '')),
      'no frame or background',
    ).toEqual([])
    expect(
      [line!, ...line!.querySelectorAll('*')].filter((element) => CLIPPING.test(element.getAttribute('class') ?? '')),
      'nothing cuts the text',
    ).toEqual([])
    if (content.includes('\n') && !line!.querySelector('br')) {
      let keeps = false
      for (let current: Element | null = holder; current && line!.contains(current); current = current.parentElement) {
        keeps ||= KEEPS_BREAKS.test(current.getAttribute('class') ?? '')
      }
      expect(keeps, 'the line breaks of the text are kept').toBe(true)
    }
  })
})
