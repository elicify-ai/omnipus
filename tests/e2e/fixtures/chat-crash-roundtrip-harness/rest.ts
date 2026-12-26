import { expect, type Page } from '@playwright/test'

export const SAVED_LIST = '[data-testid="virtualized-message-list"]'
export async function observeSavedRest(page: Page) {
  return page.evaluate(async selector => {
    const list = document.querySelector<HTMLElement>(selector)
    if (!list) return { phase: 'list-gone' as const, frames: [], mutationCount: 0, movements: 0, maximumGap: 0, controlAdded: 0, controlRemoved: 0 }
    let pending = 0, mutationCount = 0, movements = 0, maximumGap = 0, controlAdded = 0, controlRemoved = 0
    const collect = (records: MutationRecord[]) => {
      pending += records.length
      mutationCount += records.length
      for (const record of records) {
        for (const node of record.addedNodes) if (node instanceof HTMLElement && node.dataset.historyPosition === 'instrument-transient') controlAdded++
        for (const node of record.removedNodes) if (node instanceof HTMLElement && node.dataset.historyPosition === 'instrument-transient') controlRemoved++
      }
    }
    const observer = new MutationObserver(collect)
    observer.observe(list, { childList: true, subtree: true, attributes: true, characterData: true })
    const started = performance.now()
    let quietStarted = started
    type Frame = { at: number; top: number; height: number; covered: number; expected: number; rows: { key: string; top: number; height: number }[] }
    let anchor: Frame | null = null
    let frames: Frame[] = []
    const sample = (): Frame | null => {
      if (!list.isConnected || document.querySelector(selector) !== list) return null
      const box = list.getBoundingClientRect()
      const top = box.top + (list.scrollTop <= 1 ? 16 : 0)
      const bottom = box.top + list.clientHeight - (list.scrollHeight - list.scrollTop - list.clientHeight <= 1 ? 8 : 0)
      const rows = [...list.querySelectorAll<HTMLElement>('[data-index]')].filter(row => row.isConnected)
      const rects = rows.map(row => row.getBoundingClientRect())
      const bands = rects.filter(rect => rect.height > 0).map(rect => [Math.max(top, rect.top), Math.min(bottom, rect.bottom)] as const).filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])
      let covered = 0, end = top
      for (const [a, b] of bands) { covered += Math.max(0, b - Math.max(a, end)); end = Math.max(end, b) }
      maximumGap = Math.max(maximumGap, bottom - top - covered)
      return { at: performance.now() - started, top: list.scrollTop, height: list.scrollHeight, covered, expected: bottom - top,
        rows: rows.map((row, index) => ({ key: row.dataset.historyPosition ?? row.dataset.historyAnchor ?? `aux:${row.dataset.index}`, top: rects[index]!.top - box.top, height: rects[index]!.height })) }
    }
    const different = (left: Frame, right: Frame) => Math.abs(left.top - right.top) > 1 || Math.abs(left.height - right.height) > 1 || left.rows.length !== right.rows.length
      || left.rows.some((row, index) => row.key !== right.rows[index]?.key || Math.abs(row.top - right.rows[index]!.top) > 1 || Math.abs(row.height - right.rows[index]!.height) > 1)
    try {
      for (;;) {
        await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
        collect(observer.takeRecords())
        const frame = sample()
        if (!frame) return { phase: 'list-gone' as const, frames, mutationCount, movements, maximumGap, controlAdded, controlRemoved }
        const now = performance.now()
        const moved = anchor !== null && different(anchor, frame)
        if (!anchor || pending || moved) {
          if (moved) movements++
          quietStarted = now
          anchor = frame
          frames = []
        }
        pending = 0
        if (now - quietStarted >= 1000) frames.push(frame)
        if (now - quietStarted >= 2025) return { phase: 'rest' as const, frames, mutationCount, movements, maximumGap, controlAdded, controlRemoved }
        if (now - started >= 10000) return { phase: 'never-quiet' as const, frames, mutationCount, movements, maximumGap, controlAdded, controlRemoved }
      }
    } finally { observer.disconnect() }
  }, SAVED_LIST)
}

export function expectSavedRest(trace: Awaited<ReturnType<typeof observeSavedRest>>): void {
  expect(trace.phase, 'the saved list finds and keeps an uninterrupted quiet period without further input').toBe('rest')
  expect(trace.frames.length, 'real browser frames cover the final quiet second').toBeGreaterThan(1)
  expect(trace.frames.at(-1)!.at - trace.frames[0]!.at, 'the observed quiet samples span a real second, not one snapshot').toBeGreaterThanOrEqual(900)
  const first = trace.frames[0]!
  for (const frame of trace.frames) {
    expect(frame.expected, 'the real viewport has a positive independent coverage band').toBeGreaterThan(0)
    expect(frame.covered, `saved messages cover the visible chat at rest at${frame.at}ms`).toBeGreaterThanOrEqual(frame.expected - 1)
    expect(frame.rows.map(row => row.key), 'the exact saved identities stay drawn throughout rest').toEqual(first.rows.map(row => row.key))
    for (const [index, row] of frame.rows.entries()) expect(Math.abs(row.top - first.rows[index]!.top), `saved identity${row.key} does not move during rest`).toBeLessThanOrEqual(1)
  }
}

export async function checkSavedRestInstrument(page: Page): Promise<void> {
  await page.setContent(`<div data-testid="virtualized-message-list" style="height:749px;width:1180px;overflow:auto;padding:16px 0 8px;box-sizing:border-box"><div>${Array.from({ length: 30 }, (_, index) => `<div data-index="${index}" data-history-position="instrument-${index}" style="height:80px">Synthetic paragraph${index}</div>`).join('')}</div></div>`)
  await page.evaluate(selector => {
    const list = document.querySelector<HTMLElement>(selector)!
    list.scrollTop = 300
    setTimeout(() => {
      const row = list.querySelector<HTMLElement>('[data-index="6"]')!
      row.style.transform = 'translateY(20px)'
      const transient = document.createElement('span')
      transient.dataset.historyPosition = 'instrument-transient'
      list.appendChild(transient)
      transient.remove()
      setTimeout(() => { row.style.transform = '' }, 200)
    }, 1100)
  }, SAVED_LIST)
  const trace = await observeSavedRest(page)
  expect(trace.movements, 'the same physical recorder sees a transient move even though its endpoints restore').toBeGreaterThan(0)
  expect(trace.maximumGap, 'the same physical coverage measurement sees the transient20px blank strip').toBeGreaterThanOrEqual(19)
  expect(trace.controlAdded, 'the same observer sees the same-task synthetic row addition').toBe(1)
  expect(trace.controlRemoved, 'the same observer sees the same-task synthetic row removal').toBe(1)
  expectSavedRest(trace)
}
