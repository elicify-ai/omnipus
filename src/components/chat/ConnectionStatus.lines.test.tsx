// Notifications spec §11.2 rows "Browser to server loss" and "Restart-interrupted
// notice", chat-message look of 25 Dec 2026, FR-034: the connection line is
// amber while the page still tries and red once it has stopped trying; an
// online device then reads the stopped-trying sentence, an offline device
// keeps its own sentence. The app-wide indicator reads the same sentence.
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ChatNoticeLines, connectionLossKind, CONNECTION_LOSS_TEXT, deriveConnectionDisplay } from './ConnectionStatus'
import { useConnectionStore } from '@/store/connection'

const STOPPED_TRYING = "Can't reach the server, and this page has stopped trying. Check that Omnipus is running, then try again."
const STILL_TRYING = "Can't reach the server right now. This page reconnects on its own when it's back."

const base = {
  isConnected: false,
  reconnectPhase: 'gave_up' as const,
  disconnectedAt: 1_000,
  reconnectedAt: null,
  lastDisconnectDurationMs: null,
  lastDisconnectWasTerminal: false,
  hasInterruptedAnswer: false,
  deviceOnline: true,
  sessionHasActiveTurn: false,
  awaitingCatchUp: false,
  now: 2_000,
}

afterEach(() => cleanup())

describe('the chat connection state after the page has stopped trying', () => {
  it('is gave_up for an online device', () => {
    expect(deriveConnectionDisplay(base).chat).toBe('gave_up')
  })

  it('is gave_up_offline for an offline device', () => {
    expect(deriveConnectionDisplay({ ...base, deviceOnline: false }).chat).toBe('gave_up_offline')
  })

  it('stays unreachable while the page still tries', () => {
    expect(deriveConnectionDisplay({ ...base, reconnectPhase: 'slow', now: 1_000 + 120_000 }).chat).toBe('unreachable')
  })
})

describe('the app-wide connection indicator', () => {
  it('reads the stopped-trying sentence once the page has stopped trying on an online device', () => {
    const kind = connectionLossKind(false, 'gave_up', true)
    expect(kind).toBe('gave_up')
    expect(CONNECTION_LOSS_TEXT[kind!]).toBe(STOPPED_TRYING)
  })

  it('keeps the offline sentence on an offline device', () => {
    expect(connectionLossKind(false, 'gave_up', false)).toBe('offline')
  })

  it('keeps the still-trying sentence while the page still tries', () => {
    expect(connectionLossKind(false, 'slow', true)).toBe('unreachable')
  })
})

describe('ChatNoticeLines connection line', () => {
  function seed(state: Partial<ReturnType<typeof useConnectionStore.getState>>) {
    useConnectionStore.setState({
      isConnected: false,
      reconnectedAt: null,
      disconnectedAt: Date.now() - 200_000,
      disconnectedAssistantMessageId: null,
      ...state,
    })
  }

  it('is a red line with the stopped-trying sentence and Try again once the page has stopped trying', () => {
    const reconnect = vi.fn()
    seed({ reconnectPhase: 'gave_up', reconnect })
    const { container } = render(<ChatNoticeLines />)
    const row = screen.getByTestId('connection-status-line')
    expect(row).toHaveAttribute('data-line-type', 'error')
    expect(row).toHaveTextContent(STOPPED_TRYING)
    expect(container.querySelector('[data-phosphor-icon]')?.getAttribute('class')).toContain('text-[var(--color-error)]')
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(reconnect).toHaveBeenCalledTimes(1)
  })

  it('is an amber line in progress with the still-trying sentence while the page still tries', () => {
    seed({ reconnectPhase: 'slow', reconnect: vi.fn() })
    render(<ChatNoticeLines />)
    const row = screen.getByTestId('connection-status-line')
    expect(row).toHaveAttribute('data-line-type', 'warning')
    expect(row).toHaveAttribute('data-in-progress', 'true')
    expect(row).toHaveTextContent(STILL_TRYING)
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })
})
