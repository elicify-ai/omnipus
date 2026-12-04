// PolicyBadge.lockedA11y.r8.test.tsx — R8 RED (V-4, ST-31).
//
// Oracle: Accessibility and Keyboard (spec line 1029) — "a locked badge is
// `aria-disabled` and stays focusable; its tooltip reason opens on hover,
// keyboard focus and tap and is referenced by `aria-describedby`"; FR-023's
// tooltip sentences. ST-31 drives the same rules with the keyboard ("the
// tooltip opens on tap and on focus; the link is reachable by Tab").
//
// The Mac hands-on fail: the locked Allow badge is natively `disabled` with
// only a native `title`, so it cannot take focus and has no real tooltip.
// This pins the line-1029 contract on the real editor row. Clicking a
// locked badge must not change the value (the lock's whole point).
//
// RED today: the badge carries native disabled (not aria-disabled), never
// receives focus, and no tooltip bubble exists on hover/focus/click.
//
// Second pin (steer, lane A FE run3 finding, facts
// /workspace/logs/skills-tools-1519f/fix-r8/visual/run3/, screenshot
// r8c-390-v4-lock-tooltip-tap.png): TAPPING a locked badge must LEAVE the
// reason tooltip open — spec line 1029 "its tooltip reason opens on hover,
// keyboard focus and tap"; ST-31 line 2641 "the tooltip opens on tap and on
// focus". Today the locked badge's own onClick sets the controlled tooltip
// open, but the kit TooltipTrigger composes its own onClick with
// context.onClose (node_modules @radix-ui/react-tooltip 1.2.14:
// `onClick: composeEventHandlers(props.onClick, context.onClose)`), which
// closes the tooltip in the same event that opened it. The badge holds the
// open state (lane A's controlled-open plan), so the one-line fix is
// event.preventDefault() in the locked click handler — lane A FE's to build;
// never edited here.
import { describe, it, expect, vi } from 'vitest'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import type { RegistryTool } from '@/lib/api'
import { PolicyBadge } from './PolicyBadge'
import { ToolPolicyEditor } from './ToolPolicyEditor'

const tools: RegistryTool[] = [
  {
    name: 'bash',
    description: 'Run a shell command.',
    scope: 'core',
    category: 'shell',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  },
]

const ASK_SENTENCE = 'The global setting is Ask. Set it to Allow on Skills & Tools first.'

async function mountLockedRow() {
  const onChange = vi.fn()
  const { userEvent } = await import('@testing-library/user-event')
  const user = userEvent.setup()
  render(
    <ToolPolicyEditor
      tools={tools}
      value={{ policies: { bash: 'allow' } }}
      globalPolicies={{ policies: { bash: 'ask' } }}
      onChange={onChange}
    />,
  )
  const trigger = screen
    .getAllByRole('button', { name: /shell/i })
    .find((b) => b.getAttribute('aria-expanded') !== undefined)
  if (trigger && trigger.getAttribute('aria-expanded') === 'false') {
    await user.click(trigger)
  }
  const row = screen.getByTestId('tool-row-bash')
  const allow = within(row).getByRole('button', { name: /^allow$/i })
  return { user, row, allow, onChange }
}

describe('V-4 — a locked badge is aria-disabled, focusable, with a real tooltip (line 1029, ST-31)', () => {
  it('the locked Allow badge is aria-disabled, not natively disabled, and takes focus', async () => {
    const { allow } = await mountLockedRow()

    expect(allow).toHaveAttribute('aria-disabled', 'true')
    expect(allow).not.toBeDisabled()
    // Focusability: the badge can hold focus (ST-31: reachable with the
    // keyboard), unlike a natively disabled control.
    allow.focus()
    expect(document.activeElement).toBe(allow)
  })

  it('the tooltip reason opens on hover and on keyboard focus, referenced by aria-describedby', async () => {
    const { user, allow } = await mountLockedRow()

    expect(allow.getAttribute('aria-describedby'),
      'line 1029: the tooltip reason is referenced by aria-describedby').toBeTruthy()
    await user.hover(allow)
    expect(await screen.findByText(ASK_SENTENCE, {}, { timeout: 3000 }),
      'line 1029: the tooltip reason opens (hover)').toBeInTheDocument()
    await user.unhover(allow)
    allow.focus()
    expect(await screen.findByText(ASK_SENTENCE, {}, { timeout: 3000 }),
      'line 1029/ST-31: the tooltip reason opens on keyboard focus').toBeInTheDocument()
  })

  it('the tooltip opens on tap and a locked click changes nothing', async () => {
    const { user, allow, onChange } = await mountLockedRow()

    await user.click(allow)
    expect(await screen.findByText(ASK_SENTENCE, {}, { timeout: 3000 }),
      'line 1029/ST-31: the tooltip opens on tap').toBeInTheDocument()
    expect(onChange).not.toHaveBeenCalled()
    expect(within(screen.getByTestId('tool-row-bash')).getByRole('button', { name: /^allow$/i }))
      .toHaveAttribute('aria-disabled', 'true')
  })
})

// The tap pin. PolicyBadge is mounted DIRECTLY with `lockedReason` (no
// editor row around it): the reason string then exists nowhere else in the
// document, so no sr-only span and no row text can satisfy the assertions —
// only real open tooltip content can. fireEvent (not userEvent) drives the
// tap: no pointer travel (no hover-open) and no focus management (no
// focus-open) — the tap is the ONLY path that may open the tooltip, which is
// exactly what ST-31 pins.
describe('V-4/ST-31 — a tap on a locked badge LEAVES the reason tooltip open', () => {
  it('a pointer tap without hover or focus opens the tooltip and it is still open after the event loop settles', async () => {
    const onChange = vi.fn()
    render(
      <PolicyBadge policy="allow" onClick={onChange} active={false} lockedReason={ASK_SENTENCE} />,
    )
    const trigger = screen.getByRole('button', { name: /^allow$/i })

    // Preconditions (the escape paths this pin exists to exclude): the badge
    // holds no focus and no tooltip is open before the tap.
    expect(document.activeElement,
      'precondition: the badge must not be focused — the focus-open path must stay out of this pin').not.toBe(trigger)
    expect(screen.queryByRole('tooltip'),
      'precondition: no tooltip is open before the tap').toBeNull()

    // A bare tap: pointer down, pointer up, click — no pointer travel, no
    // focus. Spec line 1029: the tooltip reason "opens on hover, keyboard
    // focus and tap"; ST-31 line 2641: "the tooltip opens on tap and on
    // focus".
    fireEvent.pointerDown(trigger)
    fireEvent.pointerUp(trigger)
    fireEvent.click(trigger)

    // The tooltip must be OPEN now...
    expect(screen.queryByRole('tooltip'),
      'ST-31: tapping the locked badge must leave the reason tooltip open — today the kit TooltipTrigger composes context.onClose into onClick (composeEventHandlers(props.onClick, context.onClose), @radix-ui/react-tooltip 1.2.14), which closes the tooltip in the same event that the badge\'s locked onClick opens it (lane A FE run3 finding, r8c-390-v4-lock-tooltip-tap.png); the one-line fix is event.preventDefault() in the locked click handler').not.toBeNull()
    expect(within(screen.getByRole('tooltip')).getByText(ASK_SENTENCE),
      'line 1029/ST-31: the open tooltip shows the reason as real content (role="tooltip"), not a sr-only span').toBeInTheDocument()

    // ...and still open after the event loop settles — the close must not
    // arrive late either.
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
    expect(screen.queryByRole('tooltip'),
      'ST-31: the tooltip opened on tap is still open after the event loop settles').not.toBeNull()
    expect(within(screen.getByRole('tooltip')).getByText(ASK_SENTENCE),
      'ST-31: the reason is still readable after the event loop settles').toBeInTheDocument()
  })
})
