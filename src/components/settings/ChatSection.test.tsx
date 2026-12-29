/**
 * ChatSection tests.
 *
 * Covers the Settings → Chat tab's "Detail level" control: it reflects the
 * real useChatPreferencesStore state on render, and choosing a level calls the
 * store setter and updates the pressed option.
 *
 * Notifications spec §12.1 (S-61): the "Verbose chat"
 * switch is replaced by a Normal · Verbose · Debug segmented control, default
 * Normal, keyboard-operable like the switch it replaces.
 */

import { describe, it, expect, beforeEach } from 'vitest'
import { render, screen, act, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { ChatSection } from './ChatSection'

beforeEach(() => {
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
  })
})

function expectPressed(label: 'Normal' | 'Verbose' | 'Debug') {
  const group = screen.getByRole('group', { name: 'Detail level' })
  const buttons = within(group).getAllByRole('button')
  expect(buttons.map((button) => button.textContent)).toStrictEqual(['Normal', 'Verbose', 'Debug'])
  for (const button of buttons) {
    expect(button).toHaveAttribute('aria-pressed', String(button.textContent === label))
  }
}

describe('ChatSection — renders current store state', () => {
  it('renders Normal pressed when the level is normal', () => {
    render(<ChatSection />)
    expectPressed('Normal')
  })

  it('renders Verbose pressed when the level is verbose', () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    render(<ChatSection />)
    expectPressed('Verbose')
  })

  it('renders the Detail level label and full description, without a "Verbose chat" switch', () => {
    render(<ChatSection />)
    const label = screen.getByText('Detail level')
    expect(label).toBeInTheDocument()
    // §12.1 specifies the levels, not the paragraph. Pin the on-screen copy from ChatSection.tsx.
    const description = screen.getByText(
      "How much of the agent's work the chat shows. Normal shows the conversation, results, " +
      'requests that need you and a short line for each tool call. Verbose adds tool results, ' +
      'every delegation step, timings and cost, and technical details on problems. Debug also ' +
      'shows internal IDs and the full failure details.',
    )
    expect(label.nextElementSibling).toBe(description)
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByText('Verbose chat')).not.toBeInTheDocument()
  })

  it('renders the local-preference helper text', () => {
    render(<ChatSection />)
    expect(screen.getByText(/local, per-device display preference/)).toBeInTheDocument()
  })
})

describe('ChatSection — choosing a level calls the store setter and updates rendered state', () => {
  it('clicking Verbose sets the level to verbose and shows it pressed', () => {
    render(<ChatSection />)
    expectPressed('Normal')
    fireEvent.click(screen.getByRole('button', { name: 'Verbose' }))

    expect(useChatPreferencesStore.getState().detailLevel).toBe('verbose')
    expectPressed('Verbose')
  })

  it('clicking Normal sets the level back to normal and shows it pressed', () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    render(<ChatSection />)
    expectPressed('Verbose')
    fireEvent.click(screen.getByRole('button', { name: 'Normal' }))

    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
    expectPressed('Normal')
  })

  // Notifications spec §12.1: keyboard-operable as the existing control is.
  it('every level is reachable by Tab and chosen with Enter or Space', async () => {
    const user = userEvent.setup()
    render(<ChatSection />)
    await user.tab()
    expect(screen.getByRole('button', { name: 'Normal' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'Verbose' })).toHaveFocus()
    await user.keyboard('{Enter}')
    expectPressed('Verbose')
    await user.tab()
    expect(screen.getByRole('button', { name: 'Debug' })).toHaveFocus()
    await user.keyboard(' ')
    expectPressed('Debug')
    expect(useChatPreferencesStore.getState().detailLevel).toBe('debug')
  })
})
