// Oracle: #2062 (visual audit F14), review round 1 item I1 — the list opens
// on the current model, ticked, also when it is long. Above 100 catalogue
// models (FR-030) the list is virtualised: only a window of rows is in the
// DOM, so the current model's row does not exist until the list scrolls to
// it. This case never searches. The current model starts far below the first
// window; the test asserts its row appears, ticked, because the list moved to
// it. It then scrolls away, closes and reopens: the list must open on it again
// on every opening. Real Radix popover (closing unmounts the list), real cmdk,
// real virtualiser; jsdom only gets the geometry it cannot compute.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render } from '@testing-library/react'
import { ModelSelector } from './model-selector'
import type { ModelCatalogGroup } from '@/lib/providerModelGroups'
import type { CatalogModel } from '@/lib/api/generated/openapi-types'

const COUNT = 150
const CHOSEN = 'acme/model-120'

function catalogModel(id: string): CatalogModel {
  return {
    id,
    name: id,
    context_window: 200000,
    max_output_tokens: 8192,
    input_modalities: ['text'],
    tool_call: true,
    status: 'active',
  }
}

// Zero-padded ids, one vendor and no release dates: id order is render order.
const GROUPS: ModelCatalogGroup[] = [{
  providerId: 'p',
  providerName: 'P',
  status: 'connected',
  models: Array.from({ length: COUNT }, (_, i) => catalogModel(`acme/model-${String(i).padStart(3, '0')}`)),
}]

const restore: Array<() => void> = []

beforeEach(() => {
  class ResizeObserverStub {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  const beforeScrollIntoView = Element.prototype.scrollIntoView
  Element.prototype.scrollIntoView = function () {}
  restore.push(() => { Element.prototype.scrollIntoView = beforeScrollIntoView })
  // The geometry jsdom cannot compute (it hard-codes these to 0): the list's
  // 300 px viewport (the virtualiser reads offsetHeight/offsetWidth), and its
  // scroll height — the virtualiser's own sizer element, whose inline height
  // is the total of all rows; the virtualiser caps a scroll at
  // scrollHeight - clientHeight, so without it every scroll lands on 0.
  const listGeometry: Record<'offsetHeight' | 'offsetWidth' | 'clientHeight' | 'scrollHeight', (list: HTMLElement) => number> = {
    offsetHeight: () => 300,
    clientHeight: () => 300,
    offsetWidth: () => 448,
    scrollHeight: (list) => {
      const sizer = list.querySelector<HTMLElement>('[style*="position: relative"]')
      return Math.max(300, parseFloat(sizer?.style.height ?? '0') || 0)
    },
  }
  for (const prop of Object.keys(listGeometry) as Array<keyof typeof listGeometry>) {
    const proto = prop === 'offsetHeight' || prop === 'offsetWidth' ? HTMLElement.prototype : Element.prototype
    const before = Object.getOwnPropertyDescriptor(proto, prop)
    Object.defineProperty(proto, prop, {
      configurable: true,
      get(this: HTMLElement) {
        if (this.hasAttribute('cmdk-list')) return listGeometry[prop](this)
        return before?.get ? before.get.call(this) : 0
      },
    })
    restore.push(() => { if (before) Object.defineProperty(proto, prop, before) })
  }
  // jsdom has no Element.scrollTo: move the list and fire the scroll event the
  // virtualiser listens for, as a browser does.
  const beforeScrollTo = Element.prototype.scrollTo
  Element.prototype.scrollTo = function (this: Element, options?: ScrollToOptions | number) {
    if (typeof options === 'object' && typeof options.top === 'number') {
      this.scrollTop = options.top
      this.dispatchEvent(new Event('scroll'))
    }
  } as Element['scrollTo']
  restore.push(() => { Element.prototype.scrollTo = beforeScrollTo })
})

afterEach(async () => {
  // virtual-core's 150 ms isScrollingResetDelay debounce is not cleared by
  // its scroll-listener cleanup. Let it finish inside act while jsdom exists;
  // 200 ms covers that default before this file's environment is torn down.
  await act(() => new Promise<void>((resolve) => setTimeout(resolve, 200)))
  cleanup()
  while (restore.length) restore.pop()!()
  vi.unstubAllGlobals()
})

const list = () => document.querySelector<HTMLElement>('[cmdk-list]')
const chosenRow = () => document.querySelector<HTMLElement>('[cmdk-item][data-chosen]')
const tickStyle = (row: HTMLElement) => row.querySelector('svg')?.getAttribute('style') ?? ''

function Harness({ open }: { open: boolean }) {
  return (
    <ModelSelector
      models={[]}
      value={CHOSEN}
      valueProvider="p"
      onChange={() => {}}
      constrainToCatalog
      catalogGroups={GROUPS}
      open={open}
      onOpenChange={() => {}}
    />
  )
}

async function expectOpenOnChosen() {
  const row = await vi.waitFor(() => {
    const found = chosenRow()
    expect(found, "the current model's row is in view").not.toBeNull()
    return found!
  })
  expect(row.textContent).toContain(CHOSEN)
  expect(tickStyle(row), 'the current model is ticked').toMatch(/opacity:\s*1/)
}

describe('ModelSelector — #2062 a long (virtualised) list opens on the current model', () => {
  it('shows the current model, ticked, on every opening', async () => {
    const view = render(<Harness open />)
    await vi.waitFor(() => expect(list()).not.toBeNull())
    await expectOpenOnChosen()
    const rendered = document.querySelectorAll('[cmdk-item]').length
    expect(rendered, 'instrument: the list is virtualised, not rendered whole').toBeLessThan(COUNT)
    expect(rendered, 'instrument: the window is not empty').toBeGreaterThan(0)

    // Scroll back to the top: the current model is not in the first window,
    // and the list does not snap back while it stays open.
    act(() => { list()!.scrollTo({ top: 0 }) })
    await vi.waitFor(() => expect(chosenRow(), 'instrument: the current model is outside the first window').toBeNull())
    expect(document.querySelector('[cmdk-item]')?.textContent).toContain('acme/model-000')

    // Close (the list unmounts) and reopen: it opens on the current model again.
    view.rerender(<Harness open={false} />)
    await vi.waitFor(() => expect(list()).toBeNull())
    view.rerender(<Harness open />)
    await vi.waitFor(() => expect(list()).not.toBeNull())
    await expectOpenOnChosen()
  })
})
