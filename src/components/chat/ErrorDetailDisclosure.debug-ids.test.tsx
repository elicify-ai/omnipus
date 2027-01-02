// Notifications spec §12.2 L11 and S-64: at Debug, a failed reply's Technical
// details show the chat ID and the turn ID the browser holds, also after a
// reload (no failure detail); an unknown ID is left out; at Verbose a
// reloaded failed reply still shows no Technical details.
import { cleanup, render, screen } from '@testing-library/react'
import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ErrorDetailDisclosure } from './ErrorDetailDisclosure'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'

const reloaded = { status: 'error', errorCode: 'network', session_id: 'chat-41', turnId: 'turn-7' }

function level(detailLevel: 'normal' | 'verbose' | 'debug') {
  act(() => useChatPreferencesStore.setState({ detailLevel } as never))
}

beforeEach(() => {
  act(() => useSessionStore.setState({ activeSessionId: null }))
})

afterEach(() => {
  cleanup()
  level('normal')
})

describe('Technical details IDs (S-64)', () => {
  it('shows the chat ID and the turn ID at Debug for a reloaded failed reply', () => {
    level('debug')
    render(<ErrorDetailDisclosure message={reloaded} verboseChatEnabled openByDefault />)
    expect(screen.getByTestId('error-detail-disclosure')).toHaveAttribute('open')
    expect(screen.getByText('Technical details')).toBeInTheDocument()
    expect(screen.getByTestId('error-detail-ids').textContent).toBe('Chat ID: chat-41Turn ID: turn-7')
  })

  it('leaves out an ID the browser does not know', () => {
    level('debug')
    render(<ErrorDetailDisclosure message={{ status: 'error', errorCode: 'network', session_id: 'chat-41' }} verboseChatEnabled openByDefault />)
    expect(screen.getByText('Chat ID: chat-41')).toBeInTheDocument()
    expect(screen.queryByText(/Turn ID/)).toBeNull()
  })

  it('takes the open chat as the chat ID when the message carries none', () => {
    level('debug')
    act(() => useSessionStore.setState({ activeSessionId: 'chat-open' }))
    render(<ErrorDetailDisclosure message={{ status: 'error', errorCode: 'network', turnId: 'turn-7' }} verboseChatEnabled openByDefault />)
    expect(screen.getByTestId('error-detail-ids').textContent).toBe('Chat ID: chat-openTurn ID: turn-7')
  })

  it('shows nothing at Debug when no ID and no detail is known', () => {
    level('debug')
    render(<ErrorDetailDisclosure message={{ status: 'error', errorCode: 'network' }} verboseChatEnabled openByDefault />)
    expect(screen.queryByTestId('error-detail-disclosure')).toBeNull()
  })

  it('shows no Technical details at Verbose for a reloaded failed reply', () => {
    level('verbose')
    render(<ErrorDetailDisclosure message={reloaded} verboseChatEnabled />)
    expect(screen.queryByTestId('error-detail-disclosure')).toBeNull()
    expect(screen.queryByText(/Chat ID/)).toBeNull()
  })

  it('adds no IDs at Verbose to a live failed reply with detail', () => {
    level('verbose')
    render(<ErrorDetailDisclosure message={{ ...reloaded, errorDetail: 'upstream 502' }} verboseChatEnabled />)
    expect(screen.getByTestId('error-detail-disclosure')).toBeInTheDocument()
    expect(screen.queryByTestId('error-detail-ids')).toBeNull()
  })
})
