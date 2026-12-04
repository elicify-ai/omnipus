/**
 * RS-S07 — keepFocusAboveSaveBar as a repository test (Settings #1519 lane B
 * test author; closes CHECK round S row RS-S07; fix list S-07 / spec line 545
 * family, WCAG 2.2 SC 2.4.11 Focus Not Obscured (Minimum): a focused control
 * is scrolled into view above the sticky Save bar).
 *
 * jsdom has no layout, so the test SUPPLIES the geometry
 * (getBoundingClientRect) and records every way a scroll container can
 * scroll (scrollBy, scrollTo, a scrollTop write) — the oracle: a control
 * that takes focus with its bottom edge below the sticky bar's top edge
 * makes its container scroll up by at least the overlap; a control already
 * clear of the bar, or a control inside the bar itself, scrolls nothing
 * (the two negatives stop the test from passing on "always scroll").
 *
 * Real shell, router, Gateway section and Save bar; geometry and scroll
 * primitives are the injected edges. Gap closure over release code — a red
 * run against the release is NOT the expected result here.
 */
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'

interface Scroll { via: string; down: number; el: HTMLElement }
const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
const scrolls: Scroll[] = []
const saved: Array<[object, string, PropertyDescriptor | undefined]> = []

function define(target: object, name: string, desc: PropertyDescriptor) {
  saved.push([target, name, Object.getOwnPropertyDescriptor(target, name)])
  Object.defineProperty(target, name, { configurable: true, ...desc })
}
const amount = (a?: ScrollToOptions | number, b?: number) => (typeof a === 'number' ? (b ?? 0) : (a?.top ?? 0))

beforeEach(() => {
  browserEdgesU2()
  scrolls.length = 0
  define(HTMLElement.prototype, 'scrollBy', { writable: true, value(this: HTMLElement, a?: ScrollToOptions | number, b?: number) { scrolls.push({ via: 'scrollBy', down: amount(a, b), el: this }) } })
  define(HTMLElement.prototype, 'scrollTo', { writable: true, value(this: HTMLElement, a?: ScrollToOptions | number, b?: number) { scrolls.push({ via: 'scrollTo', down: amount(a, b), el: this }) } })
  let top = 0
  define(HTMLElement.prototype, 'scrollTop', {
    get() { return top },
    set(this: HTMLElement, v: number) { scrolls.push({ via: 'scrollTop', down: v - top, el: this }); top = v },
  })
})
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  for (const [target, name, desc] of saved.splice(0).reverse()) {
    if (desc) Object.defineProperty(target, name, desc)
    else delete (target as Record<string, unknown>)[name]
  }
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

// A dirty Gateway form is what makes the sticky Save bar show.
async function dirtyGateway() {
  transportG1()
  const view = await appG1('/settings?tab=gateway'); clients.push(view.client)
  const bind = await screen.findByRole('combobox', { name: 'Bind address' })
  await userEvent.selectOptions(bind, '0.0.0.0')
  const bar = await screen.findByTestId('settings-save-bar')
  return { bind, bar }
}

// Supply the geometry, move focus onto `target`, and return the scrolls that
// happened on a container holding it.
async function focusWith(target: HTMLElement, bar: HTMLElement, targetRect: { top: number; bottom: number }, barRect: { top: number; bottom: number }) {
  const rects = new Map<Element, { top: number; bottom: number }>([[target, targetRect], [bar, barRect]])
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    const r = rects.get(this) ?? { top: 0, bottom: 0 }
    return { x: 0, y: r.top, top: r.top, bottom: r.bottom, left: 0, right: 0, width: 0, height: r.bottom - r.top, toJSON: () => ({}) } as DOMRect
  })
  await act(async () => { (document.activeElement as HTMLElement | null)?.blur() })
  scrolls.length = 0
  await act(async () => { target.focus() })
  expect(document.activeElement, 'instrument: the target really holds focus').toBe(target)
  return scrolls.filter(s => s.el.contains(target))
}

it('S-07: focus below the top of the Save bar scrolls its container up by at least the overlap', async () => {
  const { bind, bar } = await dirtyGateway()
  // bottom 700 against a bar whose top is 650: 50 px of the control sit behind the bar.
  const mine = await focusWith(bind, bar, { top: 670, bottom: 700 }, { top: 650, bottom: 740 })
  expect(mine.length, 'S-07: a control behind the sticky bar must make its container scroll').toBeGreaterThan(0)
  expect(Math.max(...mine.map(s => s.down)), 'S-07: the scroll must clear the 50 px overlap').toBeGreaterThanOrEqual(50)
  expect(mine.filter(s => s.down < 0), 'S-07: never scroll the wrong way').toEqual([])
})

it('S-07: focus already clear of the Save bar scrolls nothing', async () => {
  const { bind, bar } = await dirtyGateway()
  // bottom 640 against a bar top of 650: the control is clear of the bar.
  const mine = await focusWith(bind, bar, { top: 600, bottom: 640 }, { top: 650, bottom: 740 })
  expect(mine, 'S-07: no overlap, no scroll').toEqual([])
})

it('S-07: focus on a control inside the Save bar scrolls nothing', async () => {
  const { bar } = await dirtyGateway()
  const save = within(bar).getByRole('button', { name: 'Save changes' })
  // The Save button sits inside the bar; its bottom (740) is below the bar top (650) by construction.
  const mine = await focusWith(save, bar, { top: 700, bottom: 740 }, { top: 650, bottom: 740 })
  expect(mine, 'S-07: the bar must not scroll itself away from its own controls').toEqual([])
})
