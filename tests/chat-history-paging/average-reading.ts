// Physical browser inputs and saved-entry observations only. The real list,
// history store, measurements and virtualizer decide the resulting geometry.
import { act, fireEvent, waitFor } from '@testing-library/react'
import { expect } from 'vitest'
import { useChatStore } from '@/store/chat'

export function savedReadingPlace(region: HTMLElement): { position: string; top: number } {
  const viewport = region.getBoundingClientRect()
  const first = [...region.querySelectorAll<HTMLElement>('[data-index][data-history-position]')]
    .filter(row => {
      const rect = row.getBoundingClientRect()
      return row.isConnected && rect.height > 0 && rect.bottom > viewport.top && rect.top < viewport.bottom
    })
    .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)[0]
  expect(first, 'the historical reader has a physically visible saved entry').toBeDefined()
  return { position: first!.dataset.historyPosition!, top: first!.getBoundingClientRect().top - viewport.top }
}

export function expectSavedReadingPlace(region: HTMLElement, before: ReturnType<typeof savedReadingPlace>, label: string): void {
  const after = savedReadingPlace(region)
  expect(after.position, `${label}: the same saved entry stays first visible`).toBe(before.position)
  expect(after.top, `${label}: the saved text keeps its exact physical place`).toBe(before.top)
}

export async function expectNoNewDrawnSources(region: HTMLElement, loadAndObserve: () => Promise<void>): Promise<void> {
  const selector = '[data-index][data-history-position]'
  const before = [...region.querySelectorAll<HTMLElement>(selector)].map(row => row.dataset.historyPosition!)
  const known = new Set(before)
  const introduced = new Set<string>()
  const collect = (records: MutationRecord[]) => {
    for (const record of records) for (const node of record.addedNodes) {
      if (!(node instanceof HTMLElement)) continue
      const rows = [...(node.matches(selector) ? [node] : []), ...node.querySelectorAll<HTMLElement>(selector)]
      for (const row of rows) if (!known.has(row.dataset.historyPosition!)) introduced.add(row.dataset.historyPosition!)
    }
  }
  const observer = new MutationObserver(collect)
  observer.observe(region, { subtree: true, childList: true })
  try {
    await loadAndObserve()
    collect(observer.takeRecords())
    expect([...introduced], 'the saved-page load introduces no first draw that could legitimately change a retained estimate').toStrictEqual([])
    expect([...region.querySelectorAll<HTMLElement>(selector)].map(row => row.dataset.historyPosition), 'the saved-page load keeps the same drawn source identities').toStrictEqual(before)
  } finally { observer.disconnect() }
}

export async function returnByOrdinaryScroll(region: HTMLElement, observeLayout: () => Promise<void>): Promise<void> {
  expect(useChatStore.getState().history.viewMode, 'return starts with a genuine historical reader').toBe('historical')
  expect(useChatStore.getState().history.hasLater, 'the loaded reader really reaches the saved latest boundary').toBe(false)
  await act(async () => {
    fireEvent.wheel(region, { deltaY: region.scrollHeight })
    region.scrollTop = region.scrollHeight
    fireEvent.scroll(region)
  })
  await observeLayout()
  await observeLayout()
  await waitFor(() => expect(useChatStore.getState().history.viewMode, 'ordinary downward scroll resumes latest-following').toBe('latest'))
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the real browser position stays at the latest end after takeover').toBeLessThanOrEqual(1)
}
