// Notifications spec §11.2 delegation row and §11.1 look rules LK-1 to LK-5,
// #1604. A delegation line is drawn by the one system-line component, its type
// set by the event kind. Each line reports one finished event, so no sign is
// coloured (LK-3), the text is muted (LK-4), nothing pulses and nothing is
// announced; the existing test ids, sentences and [open] stay.
import { cleanup, render, screen, within } from '@testing-library/react'
import { Warning } from '@phosphor-icons/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { iconsOf, LIVE_REGIONS } from '@/test/errorLine'
import type { DelegationEvent, DelegationEventKind } from '@/lib/delegationEvents.types'
import { DelegationEventLine } from './DelegationEventLine'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))

afterEach(() => cleanup())

type LineType = 'info' | 'warning' | 'resolved'

// §11.2: warning for stopped, refused and a failed command; resolved for a
// finished agent or command; information for every other kind.
const LINE_TYPES: Record<DelegationEventKind, LineType> = {
  delegated: 'info',
  started: 'info',
  finished: 'resolved',
  stopped: 'warning',
  steered: 'info',
  answered: 'info',
  cancelled: 'info',
  follow_up: 'info',
  refused: 'warning',
  bash_launched: 'info',
  bash_finished: 'resolved',
  bash_failed: 'warning',
  bash_stopped: 'info',
}
const PREFIX: Record<LineType, string> = { info: 'Info:', warning: 'Warning:', resolved: 'Resolved:' }

const event = (kind: DelegationEventKind): DelegationEvent => ({
  id: `${kind}:1`, kind, sessionId: 'parent', at: 1,
  agentName: 'Ray', title: 'Check the numbers', command: 'make test', exitCode: 2,
  reason: 'too many helpers',
  ...(kind.startsWith('bash') || kind === 'refused' ? {} : { childSessionId: 'child-1' }),
})

/** The shared system line of a delegation row: the row itself, or the line inside it. */
function lineOf(row: HTMLElement): HTMLElement {
  const line = row.matches('[data-line-type]') ? row : row.querySelector<HTMLElement>('[data-line-type]')
  expect(line, 'the delegation line is drawn by the shared chat line (LK-1)').not.toBeNull()
  return line!
}

function colourOf(node: Element, root: Element): string | undefined {
  for (let current: Element | null = node; current; current = current.parentElement) {
    const colour = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/.exec(current.getAttribute('class') ?? '')?.[1]
    if (colour) return colour
    if (current === root) break
  }
  return undefined
}

const kinds = Object.keys(LINE_TYPES) as DelegationEventKind[]

describe.each(kinds)('the %s delegation line', (kind) => {
  it('is a system line of its type: muted, still and not announced', () => {
    render(<DelegationEventLine event={event(kind)} />)
    const row = screen.getByTestId('delegation-event-line')
    expect(row).toHaveAttribute('data-event-kind', kind)
    const line = lineOf(row)
    const type = LINE_TYPES[kind]

    expect(line).toHaveAttribute('data-line-type', type)
    expect(line).not.toHaveAttribute('data-in-progress')
    const hidden = Array.from(line.querySelectorAll('.sr-only')).filter((node) => !node.matches(LIVE_REGIONS))
    expect(hidden.map((node) => node.textContent?.trim())).toEqual([PREFIX[type]])
    const signs = Array.from(line.querySelectorAll('svg'))
    expect(signs, 'one sign').toHaveLength(1)
    expect(colourOf(signs[0]!, line), 'a muted sign').toBe('--color-muted')
    if (type === 'warning') expect(iconsOf(line, Warning), 'the warning sign').toHaveLength(1)
    const text = Array.from(line.querySelectorAll('span')).find((span) => !span.matches('.sr-only') && (span.textContent ?? '').length > 0)
    expect(text, 'the sentence').toBeDefined()
    expect(colourOf(text!, line), 'muted text').toBe('--color-muted')
    // The catalogued button keeps one empty status region; an empty region says nothing.
    const announced = Array.from(document.body.querySelectorAll(LIVE_REGIONS)).map((region) => region.textContent?.trim()).filter(Boolean)
    expect(announced, 'not announced').toEqual([])
    expect(line.querySelector('[class*="animate-"]'), 'nothing moves').toBeNull()
  })
})

describe('the [open] link of a delegation line', () => {
  it('stays, as a link-style button (LK-5)', () => {
    render(<DelegationEventLine event={event('finished')} />)
    const open = within(screen.getByTestId('delegation-event-line')).getByRole('button', { name: '[open]' })

    expect(open).toHaveAttribute('data-testid', 'delegation-event-open')
    expect(open.className).toContain('underline-offset-4')
    expect(open.className).toContain('hover:underline')
  })
})
