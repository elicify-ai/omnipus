/**
 * RS-S05 — the Settings skip link reveals the section BEFORE it focuses it
 * (Settings #1519 lane B test author; closes CHECK round S row RS-S05;
 * S-05 / FR-068: on the phone the content box starts hidden — list first —
 * and `focus()` on a `display: none` box does nothing in a real browser, so
 * the handler must show the section first and flush it before focusing).
 *
 * jsdom focuses hidden boxes happily, so the oracle is a spy on
 * HTMLElement.prototype.focus that records the target's computed display AT
 * THE CALL: with the flush kept synchronous the content box is displayed by
 * the time focus is called; a plain state update (the S-05 fault) calls
 * focus while the box still has `display: none`. The `.hidden` Tailwind
 * class is given real CSS in the test, since jsdom ships no stylesheet.
 *
 * Real shell, router and sections; viewport and matchMedia are the injected
 * edges (the UAT sizes, not evidence of native layout). Gap closure over
 * release code — a red run against the release is NOT the expected result.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, screen } from '@testing-library/react'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { viewportR52 } from '../../../tests/helpers/settings-r52'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
const focusCalls: Array<{ target: Element; display: string }> = []
let savedFocus: PropertyDescriptor | undefined
let style: HTMLStyleElement | null = null

beforeEach(() => {
  browserEdgesU2()
  focusCalls.length = 0
  // Tailwind semantics for jsdom, which ships no stylesheet: `hidden` hides.
  // (`md:block` stays untranslated on purpose — at 390 px the media query is
  // false, so it must not display anything.)
  style = document.createElement('style')
  style.textContent = '.hidden { display: none !important; }'
  document.head.appendChild(style)
  savedFocus = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'focus')
  Object.defineProperty(HTMLElement.prototype, 'focus', {
    configurable: true,
    value(this: HTMLElement) {
      focusCalls.push({ target: this, display: window.getComputedStyle(this).display })
      savedFocus?.value?.call(this)
    },
  })
})
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  style?.remove(); style = null
  if (savedFocus) Object.defineProperty(HTMLElement.prototype, 'focus', savedFocus)
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

describe('RS-S05 — the skip link focuses visible content', () => {
  it('on the phone list screen, clicking the skip link shows the content box before focusing it', async () => {
    viewportR52(390)
    transportG1()
    const view = await appG1('/settings'); clients.push(view.client)
    await screen.findByRole('heading', { name: 'Settings' })

    const content = document.getElementById('settings-content')
    expect(content, 'instrument: the settings content box is rendered').not.toBeNull()
    expect(window.getComputedStyle(content!), 'instrument: on the phone list screen the content box starts hidden')
      .toHaveProperty('display', 'none')

    await act(async () => { fireEvent.click(screen.getByRole('link', { name: 'Skip to settings content' })) })

    const call = focusCalls.find(c => c.target === content)
    expect(call, 'S-05: the skip link focuses the settings content box').toBeDefined()
    expect(call!.display, 'S-05: at the moment focus() is called the content box must already be displayed, not display:none')
      .not.toBe('none')
    expect(document.activeElement, 'S-05: focus lands on the settings content box').toBe(content)
  })

  it('with the section open, the skip link focuses the already-visible content box', async () => {
    viewportR52(390)
    transportG1()
    const view = await appG1('/settings?tab=gateway'); clients.push(view.client)
    await screen.findByRole('heading', { name: 'Gateway', level: 2 })

    const content = document.getElementById('settings-content')
    focusCalls.length = 0
    await act(async () => { fireEvent.click(screen.getByRole('link', { name: 'Skip to settings content' })) })

    const call = focusCalls.find(c => c.target === content)
    expect(call, 'S-05: the skip link focuses the settings content box').toBeDefined()
    expect(call!.display, 'S-05: an open section is visible when focused').not.toBe('none')
    expect(document.activeElement, 'S-05: focus lands on the settings content box').toBe(content)
  })
})
