// #2054 AD-9 / CA 2026-12-05 D1 and the shared formula/colour budget ruling.
// Real OOXML reader -> preparation -> viewer -> returned cache flag. Only the
// process clock is controlled. No spy/mock of prepareXlsx or renderXlsxPages.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act } from '@testing-library/react'
import { buildXlsxBytes } from '@/components/library/preview/testdata/xlsxTestBytes'
import { renderXlsxPages } from './xlsx'

function targetForCacheContract(): HTMLElement {
  const target = document.createElement('div')
  document.body.appendChild(target)
  return target
}

async function drawForCacheContract(bytes: Uint8Array, target: HTMLElement) {
  let finished = false
  let drawing!: ReturnType<typeof renderXlsxPages>
  const frame = () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve()))
  await act(async () => {
    drawing = renderXlsxPages(bytes.buffer.slice(0) as ArrayBuffer, target)
    // Observe settlement only; return the original promise below so drawing
    // errors still reject the test with their actual cause.
    void drawing.then(() => { finished = true }, () => { finished = true })
    await frame()
  })
  await vi.waitFor(async () => {
    // Do not await drawing inside act: it waits for cells which React must
    // commit when this finite frame's act scope closes.
    await act(async () => { await frame() })
    expect(finished, 'instrument: the actual reader/viewer finished drawing').toBe(true)
  })
  return await drawing
}

function expirePreparationBudget(target: HTMLElement): void {
  const realNow = performance.now.bind(performance)
  let elapsed = 0
  let drawingStarted: number | undefined
  vi.spyOn(performance, 'now').mockImplementation(() => {
    if (drawingStarted === undefined && target.querySelector('section[data-office-page]') === null) {
      const at = elapsed
      elapsed += 4000 // independently exceeds the specified 3000 ms preparation budget
      return at
    }
    // The visible page marks the end of preparation. Keep the clock monotonic
    // and let the separate 10-second draw watchdog measure real elapsed time,
    // not another artificial four seconds on every React/watchdog read.
    drawingStarted ??= realNow()
    return elapsed + realNow() - drawingStarted
  })
}

function assertDrawnSheet(target: HTMLElement, value: string): HTMLElement {
  const pages = Array.from(target.querySelectorAll<HTMLElement>('section[data-office-page]'))
  expect(pages.map((page) => page.dataset.sheetName), 'instrument: the actual reader/viewer drew the one authored sheet').toEqual(['Values'])
  const a1 = pages[0].querySelector('[role="gridcell"][data-r="0"][data-c="0"]')
  expect(a1?.textContent, 'X-5/X-B2: the exact authored value or fallback belongs in A1, not a row label or formula description').toBe(value)
  return pages[0]
}

afterEach(async () => {
  await act(async () => {
    window.dispatchEvent(new Event('pagehide')) // the renderer owns React-root teardown
  })
  vi.restoreAllMocks()
  document.body.replaceChildren()
})

describe('Office cache contract — actual Excel sheet pictures', () => {
  it('a plain workbook returns a cacheable result after drawing its cells', async () => {
    const bytes = await buildXlsxBytes({ sheets: [{ name: 'Values', rows: [[7]] }] })
    vi.spyOn(performance, 'now').mockReturnValue(0)
    const target = targetForCacheContract()
    expect(await drawForCacheContract(bytes, target)).toEqual({ notShown: 0, noCache: false })
    assertDrawnSheet(target, '7')
    expect(target.querySelectorAll('ul li')).toHaveLength(0)
  })

  it('a calculated volatile value returns a do-not-cache result', async () => {
    const bytes = await buildXlsxBytes({ sheets: [{ name: 'Values', rows: [[null]], extraCells: { A1: '<f>RANDBETWEEN(7,7)</f>' } }] })
    vi.spyOn(performance, 'now').mockReturnValue(0)
    const target = targetForCacheContract()
    // Equal inclusive random endpoints make the numerical oracle exactly 7.
    expect(await drawForCacheContract(bytes, target)).toEqual({ notShown: 0, noCache: true })
    const page = assertDrawnSheet(target, '7')
    expect(page.querySelector('[role="gridcell"][data-r="0"][data-c="0"]')?.textContent,
      'instrument: A1 shows its calculated result, not formula-text fallback').not.toContain('=RANDBETWEEN(7,7)')
  })

  it('a saved volatile formula result stays cacheable and keeps the saved value', async () => {
    const bytes = await buildXlsxBytes({ sheets: [{ name: 'Values', rows: [[null]], extraCells: { A1: '<f>NOW()</f><v>17</v>' } }] })
    vi.spyOn(performance, 'now').mockReturnValue(0)
    const target = targetForCacheContract()
    expect(await drawForCacheContract(bytes, target)).toEqual({ notShown: 0, noCache: false })
    const page = assertDrawnSheet(target, '17')
    expect(page.querySelector('[role="gridcell"][data-r="0"][data-c="0"]')?.textContent,
      'X-B2: A1 keeps its saved result, not formula-text fallback').not.toContain('=NOW()')
  })

  it('a formula-budget stop alone prevents caching and visibly leaves formula text', async () => {
    const bytes = await buildXlsxBytes({ sheets: [{ name: 'Values', rows: [[null]], extraCells: { A1: '<f>2*3</f>' } }] })
    // Test-controlled elapsed 4000 ms exceeds X-18's 3000 ms preparation
    // budget; drawing keeps its real watchdog. No colour rules exist.
    const target = targetForCacheContract()
    expirePreparationBudget(target)
    expect(await drawForCacheContract(bytes, target)).toEqual({ notShown: 1, noCache: true })
    const page = assertDrawnSheet(target, '=2*3')
    expect(Array.from(page.querySelectorAll('ul li'), (li) => li.textContent)).toEqual([
      'Calculation stopped early at row 1 to keep the preview quick. Formulas from there on, including those on any later sheets, show their formula text; Excel shows their results.',
    ])
  })

  it('a colour-budget stop alone prevents caching even with no formulas', async () => {
    const bytes = await buildXlsxBytes({
      sheets: [{ name: 'Values', rows: [[7]] }],
      rules: [{ sqref: 'A1', operator: 'greaterThan', formulae: ['0'], priority: 1 }],
      dxfs: [{ bgColour: 'FFC6EFCE' }],
    })
    const target = targetForCacheContract()
    expirePreparationBudget(target)
    expect(await drawForCacheContract(bytes, target)).toEqual({ notShown: 1, noCache: true })
    const page = assertDrawnSheet(target, '7')
    expect(Array.from(page.querySelectorAll('ul li'), (li) => li.textContent)).toEqual([
      'The preview ran out of time while colouring cells, so colour rules are not shown from that point on.',
    ])
    // Exact one-line list above proves this is NOT the formula-stop case.
  })
})
