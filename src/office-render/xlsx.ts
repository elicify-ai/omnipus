// Excel (.xlsx) drawing inside the render host page, for the agent's page
// pictures (#2054 stage 2, R2.1; ruling Q5). Only main.ts loads this file,
// and only for a capture request: in the Library, Excel is drawn in the page
// by XlsxPreview.tsx, not in the render frame.
//
// Same pieces as the Library: prepareXlsx (read, piece 1 formula results,
// piece 2 colour rules) and react-xlsx-viewer drawing the prepared workbook.
// One page per visible sheet: a fixed-size grid showing the sheet's
// top-left area, without the formula bar, tabs or status bar. Each page
// element carries the markers the gateway reads
// (pkg/tools/browser/office_render.go::readOfficeBoxes): data-office-page,
// data-sheet-name, data-rows-shown, data-cols-shown, data-rows-total,
// data-cols-total. What the preview leaves out is written under the grid, so
// the picture says it too.

import { createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { flushSync } from 'react-dom'
import { XlsxViewer } from 'react-xlsx-viewer'
import 'react-xlsx-viewer/styles.css'
import '@/components/library/preview/xlsxPreview.css'
import { prepareXlsx, type PreparedWorkbook } from '@/components/library/preview/xlsxPrepare'
import { viewerLocale } from '@/components/library/preview/xlsxSelection'

/** One sheet's grid, in CSS pixels. Inside the capture viewport (1600 x 1200,
 *  office_render.go) and under the 2,000-pixel picture limit, so the picture
 *  shows the whole grid and the rows and columns counted below. */
export const SHEET_GRID_WIDTH = 1500
export const SHEET_GRID_HEIGHT = 1000

/** How long one sheet may take to draw its cells. */
const DRAW_TIMEOUT_MS = 10_000

function nextFrame(): Promise<void> {
  return new Promise((resolve) => requestAnimationFrame(() => resolve()))
}

async function waitForCells(page: HTMLElement): Promise<void> {
  const start = performance.now()
  while (page.querySelector('[role="grid"]') === null || page.querySelector('[role="gridcell"]') === null) {
    if (performance.now() - start > DRAW_TIMEOUT_MS) {
      // An empty sheet draws a grid with no cells; that is a drawn sheet.
      if (page.querySelector('[role="grid"]') !== null) return
      throw new Error('Excel render: a sheet did not draw within 10 seconds')
    }
    await nextFrame()
  }
}

/** The rows and columns of the sheet's used area the grid shows in full,
 *  counted from the cells the viewer drew inside its scroll area. The totals
 *  are the used area's size (the viewer draws spare rows and columns past
 *  it, so its own row count is not the sheet's). */
function measure(page: HTMLElement, rowsTotal: number, colsTotal: number): { rowsShown: number; colsShown: number; rowsTotal: number; colsTotal: number } {
  const scroller = page.querySelector('.xv-scroll')
  if (!scroller) return { rowsShown: 0, colsShown: 0, rowsTotal, colsTotal }
  const view = scroller.getBoundingClientRect()
  let rowsShown = 0
  let colsShown = 0
  for (const cell of Array.from(page.querySelectorAll<HTMLElement>('[role="gridcell"][data-r][data-c]'))) {
    const r = cell.getBoundingClientRect()
    const inside = r.right <= view.right + 0.5 && r.bottom <= view.bottom + 0.5 && r.width > 0 && r.height > 0
    if (!inside) continue
    rowsShown = Math.max(rowsShown, Number(cell.dataset.r) + 1)
    colsShown = Math.max(colsShown, Number(cell.dataset.c) + 1)
  }
  return { rowsShown: Math.min(rowsShown, rowsTotal), colsShown: Math.min(colsShown, colsTotal), rowsTotal, colsTotal }
}

/** The lines written under one sheet's grid: the workbook's notices on every
 *  page (a picture may be seen on its own, so each one says what the preview
 *  leaves out), this sheet's charts, and the calculation stop on the sheet
 *  where it happened and on every sheet after it (one budget covers the
 *  whole workbook, so later sheets' formulas show their formula text too).
 *  `sheetIndex` is the sheet's position in the workbook. */
function captionLines(prepared: PreparedWorkbook, sheetName: string, sheetIndex: number): string[] {
  const lines: string[] = [...prepared.notShown]
  for (const chart of prepared.charts) {
    if (chart.sheet !== sheetName || chart.kind === 'chartsheet') continue
    lines.push(chart.count === 1 ? 'This sheet has a chart, not drawn in this preview.' : `This sheet has ${chart.count} charts, not drawn in this preview.`)
  }
  const stopped = prepared.formulas.stoppedAt
  const stoppedIndex = stopped ? prepared.workbook.sheets.findIndex((s) => s.name === stopped.sheet) : -1
  if (stopped && sheetIndex === stoppedIndex) {
    lines.push(
      `Calculation stopped early at row ${stopped.row} to keep the preview quick. Formulas from there on, including those on any later sheets, show their formula text; Excel shows their results.`,
    )
  } else if (stopped && stoppedIndex >= 0 && sheetIndex > stoppedIndex) {
    lines.push(
      `Calculation stopped early at row ${stopped.row} of “${stopped.sheet}” to keep the preview quick, so formulas on this sheet that the file saved no result for show their formula text too; Excel shows their results.`,
    )
  }
  return lines
}

function caption(lines: readonly string[]): HTMLElement {
  const list = document.createElement('ul')
  list.style.margin = 'var(--space-2) 0 0'
  list.style.paddingLeft = 'var(--space-4)'
  list.style.color = 'var(--color-secondary)'
  list.style.fontSize = 'var(--type-utility-xs-size)'
  for (const line of lines) {
    const item = document.createElement('li')
    item.textContent = line
    list.append(item)
  }
  return list
}

/** What renderXlsxPages drew: the host's "rendered" count, and whether the
 *  pictures show values of this moment (the host's `noCache`). */
export interface XlsxPagesOutcome {
  notShown: number
  noCache: boolean
}

/** True when the same file could be drawn differently next time: a volatile
 *  function was calculated, or the one time budget stopped the formulas or
 *  the colours early (#2054 AD-9: such pictures are never cached). */
export function drawnForThisMomentOnly(prepared: PreparedWorkbook): boolean {
  return prepared.formulas.volatileCalculated || prepared.formulas.stoppedAt !== null || prepared.coloursStopped
}

/**
 * Draws one page per visible sheet into `target` and returns how many
 * not-shown notices the workbook has (the host's "rendered" count) and
 * whether its pictures may be kept (drawnForThisMomentOnly). Throws when the
 * workbook cannot be read; the host then reports "failed".
 */
export async function renderXlsxPages(bytes: ArrayBuffer, target: HTMLElement): Promise<XlsxPagesOutcome> {
  const prepared = await prepareXlsx(bytes)
  const locale = viewerLocale()
  const roots: Root[] = []
  window.addEventListener('pagehide', () => roots.forEach((root) => root.unmount()), { once: true })

  const sheets = prepared.workbook.sheets
  for (let index = 0; index < sheets.length; index++) {
    const sheet = sheets[index]
    if ((sheet.state ?? 'visible') !== 'visible') continue

    const page = document.createElement('section')
    page.className = 'omnipus-xlsx'
    page.dataset.officePage = ''
    page.dataset.sheetName = sheet.name
    page.style.width = `${SHEET_GRID_WIDTH}px`
    page.style.padding = 'var(--space-2)'
    page.style.boxSizing = 'content-box'
    const grid = document.createElement('div')
    grid.style.width = `${SHEET_GRID_WIDTH}px`
    grid.style.height = `${SHEET_GRID_HEIGHT}px`
    grid.style.display = 'flex'
    page.append(grid)
    target.append(page)

    const root = createRoot(grid)
    roots.push(root)
    flushSync(() =>
      root.render(
        createElement(XlsxViewer, {
          source: prepared.workbook,
          sheet: index,
          locale,
          showFormulaBar: false,
          showSheetTabs: false,
          showStatusBar: false,
          'aria-label': `Sheet ${sheet.name}`,
          className: 'min-h-0 flex-1',
        }),
      ),
    )
    await waitForCells(page)

    const size = measure(page, sheet.rows.length, sheet.rows.reduce((m, row) => Math.max(m, row?.length ?? 0), 0))
    page.dataset.rowsShown = String(size.rowsShown)
    page.dataset.colsShown = String(size.colsShown)
    page.dataset.rowsTotal = String(size.rowsTotal)
    page.dataset.colsTotal = String(size.colsTotal)

    const lines = captionLines(prepared, sheet.name, index)
    if (lines.length > 0) page.append(caption(lines))
  }

  const chartCount = prepared.charts.reduce((n, c) => n + (c.kind === 'chartsheet' ? 1 : c.count), 0)
  return {
    notShown: prepared.notShown.length + chartCount + (prepared.formulas.stoppedAt ? 1 : 0),
    noCache: drawnForThisMomentOnly(prepared),
  }
}
