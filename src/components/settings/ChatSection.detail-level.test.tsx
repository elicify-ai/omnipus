// ChatSection.detail-level.test.tsx — notifications spec §12.1: "Settings →
// Chat → Detail level: a segmented-control Normal · Verbose · Debug replacing
// the Verbose-chat switch in src/components/settings/ChatSection.tsx."
// RED (landing 2 UI): ChatSection still renders the verbose-chat Switch
// (data-testid="chat-verbose-switch") — every assertion below is red until
// the segmented control replaces it.
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md
// §12.1):
//   - a segmented control with exactly the three levels Normal · Verbose ·
//     Debug (the catalogued SegmentedControl — design system rule 14: a
//     recurring UI job uses a catalogued component);
//   - the selection drives useChatPreferencesStore.detailLevel;
//   - the old boolean switch is gone;
//   - per device: the selection survives a remount (persisted, §12.1 "per
//     device, like today's switch");
//   - design system rule 12: adjacent narrow segments carry the touch minimum
//     under a coarse pointer — the later sibling must not win the overlap, so
//     each item rides the pointer-coarse touch-minimum token.

import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ChatSection } from './ChatSection'
import { useChatPreferencesStore } from '@/store/chatPreferences'

const STORAGE_KEY = 'omnipus-chat-preferences'

beforeEach(() => {
  localStorage.clear()
  act(() => useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true))
})

afterEach(() => {
  localStorage.clear()
})

describe('§12.1 — the Detail level segmented control replaces the Verbose-chat switch', () => {
  it('renders Normal, Verbose and Debug as the three segments', () => {
    render(<ChatSection />)
    expect(screen.getByText('Normal')).not.toBeNull()
    expect(screen.getByText('Verbose')).not.toBeNull()
    expect(screen.getByText('Debug')).not.toBeNull()
  })

  it('the old boolean switch is gone', () => {
    render(<ChatSection />)
    expect(screen.queryByTestId('chat-verbose-switch')).toBeNull()
  })

  it('Normal is selected by default (aria-pressed on the Normal segment only)', () => {
    render(<ChatSection />)
    expect(screen.getByText('Normal').closest('button')?.getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Verbose').closest('button')?.getAttribute('aria-pressed')).toBe('false')
    expect(screen.getByText('Debug').closest('button')?.getAttribute('aria-pressed')).toBe('false')
  })

  it('selecting Verbose sets the store level; selecting Debug sets debug (R-DL-3: every user may pick Debug)', async () => {
    const user = userEvent.setup()
    render(<ChatSection />)
    await user.click(screen.getByText('Verbose'))
    expect(useChatPreferencesStore.getState().detailLevel).toBe('verbose')
    await user.click(screen.getByText('Debug'))
    expect(useChatPreferencesStore.getState().detailLevel).toBe('debug')
  })

  it('the selection persists per device and survives a remount', async () => {
    const user = userEvent.setup()
    const { unmount } = render(<ChatSection />)
    await user.click(screen.getByText('Debug'))
    await Promise.resolve()
    unmount()
    const raw = localStorage.getItem(STORAGE_KEY)
    expect(raw).not.toBeNull()
    expect(JSON.parse(raw as string).state.detailLevel).toBe('debug')
    render(<ChatSection />)
    expect(useChatPreferencesStore.getState().detailLevel).toBe('debug')
    expect(screen.getByText('Debug').closest('button')?.getAttribute('aria-pressed')).toBe('true')
  })

  it('every segment rides the catalogued primitive and its coarse-pointer touch minimum (design system rule 12)', () => {
    render(<ChatSection />)
    for (const label of ['Normal', 'Verbose', 'Debug']) {
      const button = screen.getByText(label).closest('button')
      expect(button?.hasAttribute('data-ds-action')).toBe(true)
      expect(button?.getAttribute('class')).toMatch(/pointer-coarse:h-\[var\(--target-touch-minimum\)\]/)
    }
  })

  it('changing the level updates the selection immediately — no reload (§12.1)', async () => {
    const user = userEvent.setup()
    render(<ChatSection />)
    await user.click(screen.getByText('Verbose'))
    expect(screen.getByText('Verbose').closest('button')?.getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Normal').closest('button')?.getAttribute('aria-pressed')).toBe('false')
  })
})
