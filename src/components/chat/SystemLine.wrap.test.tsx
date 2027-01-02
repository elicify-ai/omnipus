// Notifications spec §11.2 (ordinary banners row): in the wrap layout a
// multi-line help text keeps its line breaks; a single-line text is drawn
// exactly as before.
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { SystemLine } from './SystemLine'
import type { SystemLineContent } from '@/lib/system-line-adapter'

function line(text: string): SystemLineContent {
  return { line_id: 'wrap-line', line_type: 'info', text, min_level: 'normal' }
}

afterEach(() => cleanup())

describe('SystemLine wrap layout', () => {
  it('keeps two line breaks, so the text reads as three lines', () => {
    const text = 'Sign-in failed.\nCheck the key in Settings.\nThen try again.'
    render(<SystemLine line={line(text)} provenance="history" textLayout="wrap" textTestId="wrap-text" />)
    const element = screen.getByTestId('wrap-text')
    expect(element.className.split(/\s+/)).toContain('whitespace-pre-line')
    expect(element.textContent).toBe(text)
    expect(element.textContent?.split('\n')).toHaveLength(3)
  })

  it('draws a single-line text unchanged, with no added space or break', () => {
    const text = 'The provider answered slowly.'
    render(<SystemLine line={line(text)} provenance="history" textLayout="wrap" textTestId="wrap-text" />)
    expect(screen.getByTestId('wrap-text').textContent).toBe(text)
  })

  it('keeps breaks only in the wrap layout', () => {
    render(<SystemLine line={line('One.\nTwo.')} provenance="history" textTestId="plain-text" />)
    expect(screen.getByTestId('plain-text').className.split(/\s+/)).not.toContain('whitespace-pre-line')
  })
})
