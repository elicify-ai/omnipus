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
// Tap regression: the same spec requires the reason to remain open after
// a tap, including the compatibility mouse/focus events a touch tap sends.
// A click on a never-focused, closed badge is a passing control, NOT proof
// of the reported click-close defect: Radix ignores a controlled close when
// its rendered open prop is already false. The focus-before-click path must
// be driven separately. The oracle below remains the spec, not Radix code.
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

// An OPEN kit tooltip only. Radix leaves a closing bubble mounted through its
// exit animation with role="tooltip" and data-state="closed"; that node is
// not the open reason (spec line 1029, ST-31 line 2641).
function openReasonTooltips(): HTMLElement[] {
  return screen.queryAllByRole('tooltip').filter((tip) => {
    const state = tip.getAttribute('data-state')
    return state === 'instant-open' || state === 'delayed-open'
  })
}

function expectReasonOpen(reason: string, why: string) {
  const states = screen.queryAllByRole('tooltip').map((tip) => tip.getAttribute('data-state') ?? 'none')
  const open = openReasonTooltips()
  expect(open, `${why} — tooltip data-state was [${states.join(', ') || 'none'}]`).toHaveLength(1)
  expect(within(open[0]).getByText(reason), why).toBeInTheDocument()
}

// A touch tap with no pointer travel and no focus. userEvent.click hovers
// first, so it opens the bubble before the click and cannot see the tap defect.
function touchTap(target: HTMLElement) {
  target.blur()
  expect(document.activeElement, 'precondition: the badge is not focused, so the focus-open path stays out').not.toBe(target)
  fireEvent.pointerDown(target, { pointerType: 'touch' })
  fireEvent.pointerUp(target, { pointerType: 'touch' })
  fireEvent.click(target, { pointerType: 'touch' })
  expect(document.activeElement, 'the tap must not focus the badge — focus would open the tooltip by the other path').not.toBe(target)
}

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
    expectReasonOpen(ASK_SENTENCE, 'line 1029: the tooltip reason opens on hover, inside the open tooltip and not the sr-only description')
    await user.unhover(allow)
    allow.focus()
    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: the tooltip reason opens on keyboard focus, inside the open tooltip')
  })

  it('a touch tap with no hover leaves the reason tooltip open, and the locked value does not change', async () => {
    const { allow, onChange } = await mountLockedRow()

    touchTap(allow)
    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: a touch tap on the locked badge leaves the reason tooltip open')
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: the tooltip opened by the tap is still open after the event loop settles')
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

    // Spec line 1029: the tooltip reason "opens on hover, keyboard focus and
    // tap". ST-31 line 2641: "the tooltip opens on tap and on focus".
    touchTap(trigger)

    expectReasonOpen(ASK_SENTENCE, 'ST-31: a first touch tap without focus opens the reason; this passing control alone does not pin the click-close regression')
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
    expectReasonOpen(ASK_SENTENCE, 'ST-31: the tooltip opened by the tap is still open after the event loop settles')
  })

  it('a touch tap with compatibility focus leaves the reason open after click and never changes the locked value', async () => {
    const onChange = vi.fn()
    render(
      <PolicyBadge policy="allow" onClick={onChange} active={false} lockedReason={ASK_SENTENCE} />,
    )
    const trigger = screen.getByRole('button', { name: /^allow$/i })
    expect(screen.queryByRole('tooltip'), 'the touch sequence starts with no tooltip').toBeNull()
    expect(document.activeElement, 'the touch sequence starts without keyboard focus').not.toBe(trigger)

    // A touchscreen tap sends compatibility mouse events after pointerup.
    // jsdom does not implement their default focus action, so perform it
    // explicitly, just as a browser does between mousedown and mouseup.
    // No hover is sent. Focus must finish before the following click.
    fireEvent.pointerDown(trigger, { pointerType: 'touch', pointerId: 1, isPrimary: true })
    fireEvent.pointerUp(trigger, { pointerType: 'touch', pointerId: 1, isPrimary: true })
    fireEvent.mouseDown(trigger)
    act(() => trigger.focus())
    expect(document.activeElement, 'the compatibility mouse event focuses the badge').toBe(trigger)
    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: focus opens the reason before the touch click')
    fireEvent.mouseUp(trigger)
    fireEvent.click(trigger, { pointerType: 'touch', pointerId: 1, isPrimary: true })

    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: the touch click must leave its reason OPEN, not close the reason opened by focus')
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
    expectReasonOpen(ASK_SENTENCE, 'line 1029/ST-31: the reason remains open after the touch event loop settles')
    expect(onChange, 'a locked tap never edits the permission').not.toHaveBeenCalled()
    expect(trigger).toHaveAttribute('aria-disabled', 'true')
    expect(trigger).toHaveAttribute('aria-pressed', 'false')
  })
})
