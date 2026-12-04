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
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RegistryTool } from '@/lib/api'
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
