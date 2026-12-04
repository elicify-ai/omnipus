/**
 * useReturnFocus — the four branches CHECK round S row RS-S09 left without a
 * case (Settings #1519 lane B test author; FR-069 / S-09):
 *   1. refind — the opener was replaced by an equal element while the dialog
 *      was open (the Save bar redraws its buttons): focus the replacement;
 *   2. hand-on — the dialog opened while another (closing) dialog had focus:
 *      focus returns to the OUTER opener, not into the removed dialog;
 *   3. heading fallback — opener gone and no dialog open: the section
 *      heading (shell.focusHeading);
 *   4. still-open dialog — opener gone while another dialog stays open: its
 *      first focusable control.
 *
 * The hook is driven through its own callbacks (the same objects Radix is
 * given); only the shell context is a stub. Gap closures over release code —
 * a red run against the release is NOT the expected result here.
 */
import { useEffect, useRef, type ReactElement } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { SettingsShellContext, type SettingsShellApi } from './SettingsShellContext'
import { useReturnFocus } from './useReturnFocus'

// Real focus (not fireEvent.focus, which only dispatches the event without
// moving focus), and a CANCELABLE close event: the hook cancels Radix's
// trigger restore with preventDefault, which a non-cancelable event swallows.
// Plain synchronous focus — NO act(): the hook's callbacks touch DOM focus
// and refs, never React state, and an UNAWAITED act() here left React's act
// scope overlapping the next test's render (its container committed EMPTY —
// test 1 passed, every later test died at mountHook).
const focusEl = (el: HTMLElement) => { el.focus() }
const closeEvent = () => new Event('close', { cancelable: true })

function shellWith(focusHeading: () => void): SettingsShellApi {
  return {
    announce: () => {}, setDraftCount: () => {}, offerRestart: () => {}, refreshPendingRestart: () => {},
    requestPassword: async () => null, saveBarVisible: false, setSaveBarVisible: () => {},
    focusHeading,
  }
}

/** Renders nothing visible; hands the hook's callbacks to the test. The
 * shell Provider wraps the probe from OUTSIDE (in mountHook): the hook runs
 * in the probe component itself, so a Provider inside it would sit BELOW the
 * context read and the hook would see the bare default — where focusHeading
 * does not exist (that cost the heading-fallback case its call). */
function HookProbe({ onReady }: {
  onReady: (ret: ReturnType<typeof useReturnFocus>) => void
}): ReactElement {
  const ret = useReturnFocus()
  const done = useRef(false)
  useEffect(() => {
    if (!done.current) { done.current = true; onReady(ret) }
  })
  return <div data-testid="hook-probe" />
}

async function mountHook(focusHeading: () => void) {
  let ret: ReturnType<typeof useReturnFocus> | null = null
  render(
    <SettingsShellContext.Provider value={shellWith(focusHeading)}>
      <HookProbe onReady={(r) => { ret = r }} />
    </SettingsShellContext.Provider>,
  )
  await screen.findByTestId('hook-probe')
  return ret!
}

describe('useReturnFocus — RS-S09 branches', () => {
  it('1. refind: an opener replaced by an equal element is focused again', async () => {
    const ret = await mountHook(() => {})
    const container = document.createElement('div')
    document.body.appendChild(container)
    const opener = document.createElement('button')
    opener.id = 'ta-s09-opener'
    opener.setAttribute('data-testid', 'ta-s09-save')
    opener.textContent = 'Save changes'
    container.appendChild(opener)
    focusEl(opener)

    ret.onOpenAutoFocus()

    // The Save bar redraws: a NEW element, same identity, old one detached.
    const replacement = document.createElement('button')
    replacement.id = 'ta-s09-opener'
    replacement.setAttribute('data-testid', 'ta-s09-save')
    replacement.textContent = 'Save changes'
    container.replaceChild(replacement, opener)

    const event = closeEvent()
    ret.onCloseAutoFocus(event)
    expect(event.defaultPrevented, 'Radix trigger restore stays cancelled').toBe(true)
    expect(document.activeElement, 'S-09: the replacement button is focused, not the heading')
      .toBe(replacement)
    container.remove()
  })

  it('2. hand-on: a dialog opened from inside a closing dialog returns to the outer opener', async () => {
    const ret = await mountHook(() => {})
    const container = document.createElement('div')
    document.body.appendChild(container)
    const outerOpener = document.createElement('button')
    outerOpener.textContent = 'Rotate master key'
    container.appendChild(outerOpener)
    focusEl(outerOpener)
    ret.onOpenAutoFocus() // the password prompt opened from the outer opener

    // The password prompt is closing (data-state closed) and a control
    // inside it still has focus when the next surface opens.
    const closing = document.createElement('div')
    closing.setAttribute('role', 'dialog')
    closing.setAttribute('data-state', 'closed')
    const inner = document.createElement('button')
    inner.textContent = 'Confirm'
    closing.appendChild(inner)
    container.appendChild(closing)
    focusEl(inner)

    ret.onOpenAutoFocus() // Rotate master key opened from inside the prompt
    closing.remove()

    const event = closeEvent()
    ret.onCloseAutoFocus(event)
    expect(document.activeElement, 'S-09: focus returns to the OUTER opener, never into the removed dialog')
      .toBe(outerOpener)
    container.remove()
  })

  it('3. heading fallback: opener gone and no dialog open focuses the section heading', async () => {
    const focusHeading = vi.fn()
    const ret = await mountHook(focusHeading)
    const container = document.createElement('div')
    document.body.appendChild(container)
    const opener = document.createElement('button')
    opener.textContent = 'Open the picker'
    container.appendChild(opener)
    focusEl(opener)
    ret.onOpenAutoFocus()
    container.remove() // the opener is gone, no dialog stays open

    ret.onCloseAutoFocus(closeEvent())
    expect(focusHeading, 'FR-069: with the opener gone the section heading takes focus').toHaveBeenCalledTimes(1)
  })

  it('4. a dialog that is still open takes the focus into its first control', async () => {
    const ret = await mountHook(() => {})
    const container = document.createElement('div')
    document.body.appendChild(container)
    const opener = document.createElement('button')
    opener.textContent = 'Open the editor'
    container.appendChild(opener)
    focusEl(opener)
    ret.onOpenAutoFocus()

    const stillOpen = document.createElement('div')
    stillOpen.setAttribute('role', 'dialog')
    stillOpen.setAttribute('data-state', 'open')
    const inertWrapper = document.createElement('div')
    inertWrapper.setAttribute('inert', '')
    const disabled = document.createElement('button')
    disabled.textContent = 'Disabled first'
    disabled.disabled = true
    inertWrapper.appendChild(disabled)
    stillOpen.appendChild(inertWrapper)
    const firstUsable = document.createElement('button')
    firstUsable.textContent = 'First usable control'
    stillOpen.appendChild(firstUsable)
    container.appendChild(stillOpen)
    container.removeChild(opener)

    ret.onCloseAutoFocus(closeEvent())
    expect(document.activeElement, 'S-09: the first FOCUSABLE control of the still-open dialog is focused')
      .toBe(firstUsable)
    stillOpen.remove()
    container.remove()
  })
})
