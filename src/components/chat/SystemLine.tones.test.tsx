// Notifications spec §11.1, chat-message look of 25 Dec 2026 (grey, amber,
// red): only the sign carries colour and only while the problem is open; the
// text is grey, bright only when the person must act; a line in progress
// shows a clock; a settled line is grey; a failed reply settles once the
// person has sent a newer message.
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { FailedReplyLine, SystemLine } from './SystemLine'
import { carrierToSystemLine, type SystemLineContent, type SystemLineType } from '@/lib/system-line-adapter'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { emptySessionState } from '@/store/chat/session'
import { makeBucketMessages } from '@/store/chat/messages'
import type { ChatMessage } from '@/store/chat/types'

const MUTED = 'text-[var(--color-muted)]'
const BRIGHT = 'text-[var(--color-secondary)]'
const RED = 'text-[var(--color-error)]'
const AMBER = 'text-[var(--color-warning)]'

function line(line_type: SystemLineType, extra: Partial<SystemLineContent> = {}): SystemLineContent {
  return { line_id: `tone-${line_type}`, line_type, text: `A ${line_type} line.`, min_level: 'normal', ...extra }
}

function sign(container: HTMLElement): Element {
  const icon = container.querySelector('[data-phosphor-icon]')
  if (!icon) throw new Error('no sign')
  return icon
}

afterEach(() => cleanup())

describe('SystemLine tones', () => {
  it.each([
    ['error', 'XCircle', RED, BRIGHT],
    ['warning', 'Warning', AMBER, MUTED],
    ['needs_you', 'Warning', AMBER, BRIGHT],
    ['info', 'Info', MUTED, MUTED],
    ['resolved', 'Check', MUTED, MUTED],
  ] as const)('%s: sign %s, sign colour and text colour', (type, iconName, signClass, textClass) => {
    const { container } = render(<SystemLine line={line(type)} provenance="history" testId="tone-line" />)
    expect(sign(container)).toHaveAttribute('data-phosphor-icon', iconName)
    expect(sign(container).getAttribute('class')).toContain(signClass)
    expect(screen.getByTestId('tone-line').className).toContain(textClass)
  })

  it('uses no blue, green or gold anywhere on the line', () => {
    for (const type of ['error', 'warning', 'needs_you', 'info', 'resolved'] as const) {
      const { container, unmount } = render(<SystemLine line={line(type)} provenance="history" />)
      const html = container.innerHTML
      expect(html).not.toContain('--color-info')
      expect(html).not.toContain('--color-success')
      expect(html).not.toContain('--color-accent')
      unmount()
    }
  })

  it('shows a clock in the type colour while the line is in progress', () => {
    const { container } = render(<SystemLine line={line('warning', { in_progress: true })} provenance="history" />)
    expect(sign(container)).toHaveAttribute('data-phosphor-icon', 'Clock')
    expect(sign(container).getAttribute('class')).toContain(AMBER)
  })

  it('draws a settled red line with a grey sign and grey text, keeping the hidden prefix', () => {
    const { container } = render(<SystemLine line={line('error')} provenance="history" testId="tone-line" settled />)
    expect(sign(container).getAttribute('class')).toContain(MUTED)
    expect(sign(container).getAttribute('class')).not.toContain(RED)
    expect(screen.getByTestId('tone-line').className).toContain(MUTED)
    expect(screen.getByText('Error:')).toBeInTheDocument()
  })

  it.each(['stopped', 'refused', 'bash_failed'] as const)('draws a %s helper line with a grey sign, keeping the hidden Warning prefix', (kind) => {
    const helper = carrierToSystemLine({ type: 'delegation_line', line_id: `helper-${kind}`, text: 'Mia stopped.', kind })
    if (!helper) throw new Error('no line')
    const { container } = render(<SystemLine line={helper} provenance="history" testId="tone-line" />)
    expect(screen.getByTestId('tone-line')).toHaveAttribute('data-line-type', 'warning')
    expect(sign(container).getAttribute('class')).toContain(MUTED)
    expect(sign(container).getAttribute('class')).not.toContain(AMBER)
    expect(screen.getByText('Warning:')).toBeInTheDocument()
  })

  it('draws bright text for an amber line marked as needing the person', () => {
    render(<SystemLine line={line('warning')} provenance="history" testId="tone-line" emphasis />)
    expect(screen.getByTestId('tone-line').className).toContain(BRIGHT)
  })

  it('draws an action as a link button right after the text', () => {
    render(
      <SystemLine
        line={line('error', { action: { kind: 'switch_model', label: 'Switch model', session_id: 's1' } })}
        provenance="history"
      />,
    )
    expect(screen.getByRole('button', { name: 'Switch model' })).toBeInTheDocument()
  })

  it('drops the action and the button of a settled red line, keeping text, hidden prefix and technical details', () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' } as never)
    try {
      const withAction = line('error', { action: { kind: 'switch_model', label: 'Switch model', session_id: 's1' }, details: 'status 502' })
      const button = { label: 'Generate again', onClick: () => {} }
      const open = render(<SystemLine line={withAction} provenance="history" testId="open-line" />)
      expect(screen.getByRole('button', { name: 'Switch model' })).toBeInTheDocument()
      open.unmount()

      const settledAction = render(<SystemLine line={withAction} provenance="history" testId="settled-line" settled />)
      expect(screen.queryByRole('button', { name: 'Switch model' })).toBeNull()
      expect(screen.getByTestId('settled-line')).toHaveTextContent('A error line.')
      expect(screen.getByText('Error:')).toBeInTheDocument()
      expect(screen.getByText('Technical details')).toBeInTheDocument()
      settledAction.unmount()

      const settledButton = render(<SystemLine line={line('error')} provenance="history" button={button} settled />)
      expect(screen.queryByRole('button', { name: 'Generate again' })).toBeNull()
      settledButton.unmount()

      // Only red lines lose it: a settled grey line keeps its button.
      render(<SystemLine line={line('info')} provenance="history" button={{ label: '[open]', onClick: () => {} }} settled />)
      expect(screen.getByRole('button', { name: '[open]' })).toBeInTheDocument()
    } finally {
      useChatPreferencesStore.setState({ detailLevel: 'normal' } as never)
    }
  })
})

describe('FailedReplyLine settles once the person carries on', () => {
  const failed: ChatMessage = {
    id: 'failed-1',
    role: 'assistant',
    content: 'I couldn\u2019t reach OpenRouter.',
    timestamp: '2026-12-25T03:00:00Z',
    status: 'error',
    isStreaming: false,
    errorCode: 'network',
    session_id: 'tone-session',
  } as ChatMessage
  const userBefore: ChatMessage = { id: 'user-0', role: 'user', content: 'Write the report.', timestamp: '2026-12-25T02:59:00Z', status: 'done', isStreaming: false } as ChatMessage
  const userAfter: ChatMessage = { id: 'user-1', role: 'user', content: 'Please continue.', timestamp: '2026-12-25T03:01:00Z', status: 'done', isStreaming: false } as ChatMessage

  function seed(messages: ChatMessage[]) {
    useChatStore.setState((state) => ({
      sessionsById: { ...state.sessionsById, 'tone-session': { ...emptySessionState(), ...makeBucketMessages(messages) } },
    }))
  }

  it('stays red while it is the latest thing in the chat', () => {
    seed([userBefore, failed])
    const { container } = render(<FailedReplyLine message={failed} />)
    expect(sign(container).getAttribute('class')).toContain(RED)
  })

  it('turns grey after a newer message from the person', () => {
    seed([userBefore, failed, userAfter])
    const { container } = render(<FailedReplyLine message={failed} />)
    expect(sign(container).getAttribute('class')).toContain(MUTED)
    expect(screen.getByTestId('failed-reply-line').className).toContain(MUTED)
  })
})
