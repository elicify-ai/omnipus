/**
 * A result shortened in the browser. A person never sees the protection
 * marks, and what was saved stays unchanged. Oracles are the requirement:
 * the wrapped text itself, and the decided High sentence.
 */
import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ClientTruncatedDisplay } from './toolResultDisplay'
import type { ClientTruncatedResult } from '@/store/chat'

const OPEN = '[UNTRUSTED_CONTENT]'
const HIGH = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
const HIDDEN = 'This text is hidden because Protection is set to High.'
const MARK = /UNTRUSTED_CONTENT|INJECTION SIGNATURE/

describe('a result shortened in the browser', () => {
  it('shows the exact shortened text and keeps the marker unchanged', () => {
    const preview = `${OPEN}\nfirst line\n  indented line\n\nlast line`
    const sentinel: ClientTruncatedResult = {
      _truncated_client: true,
      original_size_bytes: 8192,
      preview,
    }
    const saved = JSON.stringify(sentinel)
    render(<ClientTruncatedDisplay sentinel={sentinel} />)
    const shown = screen.getByTestId('result-client-truncated')
    expect(shown.querySelector('pre')?.textContent).toBe('first line\n  indented line\n\nlast line')
    const line = screen.getByText(/Truncated client-side/)
    expect(line.textContent ?? '').toContain('Truncated client-side')
    expect(line.textContent ?? '').toContain('8.0 KiB')
    expect(document.body.textContent ?? '').not.toMatch(MARK)
    expect(JSON.stringify(sentinel)).toBe(saved)
  })

  it('shows the High sentence when the preview is the High placeholder', () => {
    const sentinel: ClientTruncatedResult = {
      _truncated_client: true,
      original_size_bytes: 8192,
      preview: HIGH,
    }
    const saved = JSON.stringify(sentinel)
    render(<ClientTruncatedDisplay sentinel={sentinel} />)
    expect(screen.getByTestId('result-client-truncated').querySelector('pre')?.textContent).toBe(HIDDEN)
    expect(document.body.textContent ?? '').not.toMatch(MARK)
    expect(JSON.stringify(sentinel)).toBe(saved)
  })
})
