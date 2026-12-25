// Notifications landing-2 spec U37: "Open <name>'s main chat" opens that chat,
// so the line's control is a real link with the chat's address; a line whose
// button carries no address keeps the link-style button (§11.1 LK-5).
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SystemLine } from './SystemLine'
import type { SystemLineContent } from '@/lib/system-line-adapter'

const LINE: SystemLineContent = {
  line_id: 'link-line', line_type: 'needs_you', text: 'Jim is waiting for you in its main chat.', min_level: 'normal',
}
const HREF = '/sessions/main-jim-sales'

afterEach(() => cleanup())

function drawLink(onClick: () => void) {
  render(<SystemLine line={LINE} provenance="history" button={{ label: "Open Jim's main chat", href: HREF, onClick }} />)
  return screen.getByRole('link', { name: "Open Jim's main chat" })
}

describe('SystemLine link control', () => {
  it('is a link with the address, and no button', () => {
    const link = drawLink(vi.fn())
    expect(link.tagName).toBe('A')
    expect(link.getAttribute('href')).toBe(HREF)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(link.className).toContain('underline-offset-4')
  })

  it('a plain click navigates inside the app instead of loading the page', () => {
    const onClick = vi.fn()
    const link = drawLink(onClick)
    const notPrevented = fireEvent.click(link, { button: 0 })
    expect(onClick).toHaveBeenCalledTimes(1)
    expect(notPrevented, 'the browser default is prevented').toBe(false)
  })

  it.each([
    ['ctrl', { ctrlKey: true }],
    ['meta', { metaKey: true }],
    ['shift', { shiftKey: true }],
    ['alt', { altKey: true }],
  ] as const)('a %s-click keeps the browser behaviour and does not navigate in the app', (_name, modifier) => {
    const onClick = vi.fn()
    const link = drawLink(onClick)
    const notPrevented = fireEvent.click(link, { button: 0, ...modifier })
    expect(onClick).not.toHaveBeenCalled()
    expect(notPrevented).toBe(true)
  })

  it('a button without an address stays a button', () => {
    render(<SystemLine line={LINE} provenance="history" button={{ label: 'Ask again', onClick: vi.fn() }} />)
    expect(screen.getByRole('button', { name: 'Ask again' })).toBeInTheDocument()
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
  })
})
