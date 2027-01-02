import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { Button } from './button'
import { ClickRing } from './click-ring'

// #2334: the decorative ring follows its coordinates without joining the focus order.
describe('ClickRing', () => {
  it('is hidden from assistive technology and placed at its position', async () => {
    const user = userEvent.setup()
    const surface = (x: number, y: number) => (
      <div className="relative">
        <Button>Before ring</Button>
        <ClickRing x={x} y={y} />
        <Button>After ring</Button>
      </div>
    )
    const { container, rerender } = render(surface(12, 34))
    const ring = container.querySelector<HTMLElement>('[data-click-ring]')!
    expect(ring).toHaveAttribute('aria-hidden', 'true')
    expect(ring).not.toHaveAttribute('role')
    expect(ring, 'initial position').toHaveStyle({ left: '12px', top: '34px' })

    await user.tab()
    expect(screen.getByRole('button', { name: 'Before ring' })).toHaveFocus()
    await user.tab()
    const after = screen.getByRole('button', { name: 'After ring' })
    expect(after, 'Tab skips the ring').toHaveFocus()
    ring.focus()
    expect(after, 'the ring cannot receive focus').toHaveFocus()

    rerender(surface(56, 78))
    expect(container.querySelector('[data-click-ring]'), 'updated position')
      .toHaveStyle({ left: '56px', top: '78px' })
  })
})
