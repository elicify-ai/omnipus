// Notifications spec §11.1 R-SL-7 (at most one button on a line) and §11.2
// (rows whose button calls an existing function of the screen: Generate
// again, Retry, Try again, [open]). The one optional click handler on
// SystemLine: its label, its click, its tooltip, and that a line `action`
// wins over it.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SystemLine } from './SystemLine'
import type { SystemLineContent } from '@/lib/system-line-adapter'

const line: SystemLineContent = {
  line_id: 'button-line',
  line_type: 'warning',
  text: 'The restart cut this answer off. Send a message to continue.',
  min_level: 'normal',
}

afterEach(() => cleanup())

describe('SystemLine button', () => {
  it('shows the label as one button and calls the handler once per click', () => {
    const onClick = vi.fn()
    render(<SystemLine line={line} provenance="history" button={{ label: 'Generate again', onClick }} />)
    const buttons = screen.getAllByRole('button')
    expect(buttons).toHaveLength(1)
    expect(buttons[0]).toHaveTextContent('Generate again')
    fireEvent.click(buttons[0])
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('puts the test id on the button', () => {
    render(<SystemLine line={line} provenance="history" button={{ label: '[open]', onClick: () => {}, testId: 'button-line-open' }} />)
    expect(screen.getByTestId('button-line-open')).toHaveTextContent('[open]')
  })

  it('shows the tooltip text when the button gets keyboard focus', () => {
    render(
      <SystemLine
        line={line}
        provenance="history"
        button={{ label: 'Generate again', onClick: () => {}, tooltip: 'This may repeat work or tool actions.' }}
      />,
    )
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    act(() => screen.getByRole('button', { name: 'Generate again' }).focus())
    expect(screen.getByRole('tooltip')).toHaveTextContent('This may repeat work or tool actions.')
  })

  it('shows only the line action when the line has one (one button at most)', () => {
    const onClick = vi.fn()
    const onAction = vi.fn()
    render(
      <SystemLine
        line={{ ...line, action: { kind: 'switch_model', label: 'Switch model', session_id: 's1' } }}
        provenance="history"
        onAction={onAction}
        button={{ label: 'Generate again', onClick }}
      />,
    )
    const buttons = screen.getAllByRole('button')
    expect(buttons).toHaveLength(1)
    expect(buttons[0]).toHaveTextContent('Switch model')
    fireEvent.click(buttons[0])
    expect(onAction).toHaveBeenCalledTimes(1)
    expect(onClick).not.toHaveBeenCalled()
  })

  it('puts the data attributes on the line element beside its test id', () => {
    render(
      <SystemLine
        line={line}
        provenance="history"
        testId="button-line-row"
        dataAttributes={{ 'data-message-role': 'system', 'data-event-kind': 'finished' }}
      />,
    )
    const row = screen.getByTestId('button-line-row')
    expect(row).toHaveAttribute('data-message-role', 'system')
    expect(row).toHaveAttribute('data-event-kind', 'finished')
    expect(row).toHaveAttribute('data-line-id', 'button-line')
  })

  it('puts the text test id on the element that holds exactly the sentence', () => {
    render(<SystemLine line={line} provenance="history" textTestId="button-line-text" />)
    expect(screen.getByTestId('button-line-text').textContent).toBe(line.text)
  })

  it('shows no button without an action or a handler', () => {
    render(<SystemLine line={line} provenance="history" />)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })
})
