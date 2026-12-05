// XlsxPreview — the Excel wrapper of the Office preview (#2054 stage 1,
// spec part X; chief's direction check rulings 2, 4, 5, 9, 10, 11).
//
// Thin on purpose (X-4): bytes → prepare (read, our piece 1 formula results,
// our piece 2 colour rules) → react-xlsx-viewer draws the prepared workbook.
// The viewer can be swapped behind this file.
//
// Drawn in the page, not in the sandboxed frame (ruling 4, X-11): the viewer
// renders every cell as text, adds no markup or <style> from the file, runs
// nothing and fetches nothing; hyperlinks open only for http/https/mailto,
// after showing the address, in a new tab with noopener noreferrer. The
// stage-1 security review must name this case.
//
// View-only (X-3): no edit, save, filter or sort. The download read's version
// token is not kept: there is no save path for it to feed.
//
// Size (X-12, ruling 2): refused in the browser from LibraryEntry.size before
// any byte is fetched, and when the size is unknown.
//
// Mark & ask (stage 4): the viewer's own selection is the mark. The last
// range of the selection, with the text the viewer draws in its cells, goes
// to the mark-and-ask layer (xlsxSelection.ts).

import { useCallback, useEffect, useMemo, useState } from 'react'
import { SpinnerGap } from '@phosphor-icons/react'
import { XlsxViewer } from 'react-xlsx-viewer'
import type { RangeRef, Selection } from 'react-xlsx-viewer'
import 'react-xlsx-viewer/styles.css'
import './xlsxPreview.css'
import { Button } from '@/components/ui/button'
import { Callout, CalloutActions, CalloutDescription, CalloutTitle } from '@/components/ui/callout'
import { downloadLibraryFileVersioned, type LibraryEntry } from '@/lib/api'
import { getLibraryErrorMessage } from '../libraryErrorMessage'
import { MarkAsk } from '@/components/library/mark-ask/MarkAsk'
import { LibraryDownloadCard } from './LibraryDownloadCard'
import { displaySheet, excelMark, viewerLocale } from './xlsxSelection'
import { XLSX_PROBLEM_TEXT, XlsxPreviewError, prepareXlsx, problemForCode, sizeProblem } from './xlsxPrepare'
import type { PreparedWorkbook, XlsxProblem } from './xlsxPrepare'
import type { ChartPlacement } from './xlsxPackageParts'

export interface XlsxPreviewProps {
  workspaceId: string
  entry: LibraryEntry
  /** The pane's download action; offered in every error state. */
  onDownload: (entry: LibraryEntry) => void
}

type LoadState =
  | { status: 'loading' }
  | { status: 'ready'; prepared: PreparedWorkbook }
  | { status: 'error'; message: string; retry: boolean; problem?: XlsxProblem }

/** The problem sentence with the file named in place of "This workbook". */
function namedProblem(problem: XlsxProblem, fileName: string): string {
  return XLSX_PROBLEM_TEXT[problem].replace(/^This (?:workbook|file)/, `“${fileName}”`)
}

/** The sentence for a reader error code (X-13), naming the file. Never the
 *  raw code, never a stack. */
export function xlsxErrorMessage(code: string, fileName: string): string {
  return namedProblem(problemForCode(code), fileName)
}

function initialSheetIndex(prepared: PreparedWorkbook): number {
  const sheets = prepared.workbook.sheets
  const visible = (i: number) => sheets[i] !== undefined && (sheets[i].state ?? 'visible') === 'visible'
  const want = prepared.workbook.activeSheet ?? 0
  if (visible(want)) return want
  const first = sheets.findIndex((_, i) => visible(i))
  return first < 0 ? 0 : first
}

function chartLine(c: ChartPlacement): string {
  if (c.kind === 'chartsheet') return `“${c.sheet}” is a chart sheet.`
  const where = c.anchors.length > 0 ? ` (at ${c.anchors.join(', ')})` : ''
  return c.count === 1 ? `“${c.sheet}” has a chart${where}.` : `“${c.sheet}” has ${c.count} charts${where}.`
}

export function XlsxPreview({ workspaceId, entry, onDownload }: XlsxPreviewProps) {
  const refused = sizeProblem(entry.size)
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<LoadState>({ status: 'loading' })
  const [sheet, setSheet] = useState(0)
  const [selected, setSelected] = useState<RangeRef | null>(null)

  useEffect(() => {
    if (refused !== null) return
    const controller = new AbortController()
    setState({ status: 'loading' })
    ;(async () => {
      let data: ArrayBuffer
      try {
        ;({ data } = await downloadLibraryFileVersioned(workspaceId, entry.path, controller.signal))
      } catch (err) {
        if (controller.signal.aborted) return
        setState({ status: 'error', message: getLibraryErrorMessage(err, namedProblem('unknown', entry.name)), retry: true })
        return
      }
      if (controller.signal.aborted) return
      try {
        const prepared = await prepareXlsx(data, { signal: controller.signal })
        if (controller.signal.aborted) return
        setSheet(initialSheetIndex(prepared))
        setSelected(null)
        setState({ status: 'ready', prepared })
      } catch (err) {
        if (controller.signal.aborted) return
        if (err instanceof XlsxPreviewError) {
          setState({ status: 'error', message: namedProblem(err.problem, entry.name), retry: false, problem: err.problem })
        } else {
          // Not a file problem we can name: say so, keep Retry, and keep the
          // cause on the console for a bug report.
          console.error('Excel preview failed', err)
          setState({ status: 'error', message: namedProblem('unknown', entry.name), retry: true })
        }
      }
    })()
    return () => controller.abort()
  }, [workspaceId, entry.path, entry.name, entry.modified_at, refused, attempt])

  const prepared = state.status === 'ready' ? state.prepared : null
  const charts = useMemo(() => prepared?.charts ?? [], [prepared])
  const locale = useMemo(() => viewerLocale(), [])
  // The text the viewer draws, for the marked cells; built per sheet, read
  // per selection, so the mark keeps its identity until the selection moves.
  const display = useMemo(() => (prepared ? displaySheet(prepared.workbook, sheet, locale) : null), [prepared, sheet, locale])
  const excelSelection = useMemo(() => (display && selected ? excelMark(display, selected) : null), [display, selected])
  const onSelectionChange = useCallback((s: Selection) => setSelected(s.ranges.at(-1) ?? null), [])
  const onSheetChange = useCallback((next: number) => {
    setSheet(next)
    setSelected(null)
  }, [])

  let body
  if (refused !== null || state.status === 'error') {
    const message = refused !== null ? namedProblem(refused, entry.name) : state.status === 'error' ? state.message : ''
    const retry = refused === null && state.status === 'error' && state.retry
    // The download card's sentence: "too large" for a size refusal; for any
    // other failure (network, damaged, protected) the neutral one, since the
    // callout above already says what went wrong (F7).
    const problem = refused ?? (state.status === 'error' ? state.problem : undefined)
    const downloadReason = problem === 'too-large' || problem === 'limit' ? 'too_large' : 'preview_failed'
    body = (
      <div className="flex min-h-0 flex-1 flex-col overflow-auto">
        <div className="flex shrink-0 justify-center px-[var(--space-4)] pt-[var(--space-4)]" data-testid="office-preview-error">
          <Callout variant="error" className="max-w-lg">
            <CalloutTitle>This workbook is not previewed.</CalloutTitle>
            <CalloutDescription>{message}</CalloutDescription>
            {retry ? (
              <CalloutActions>
                <Button size="sm" variant="outline" onClick={() => setAttempt((n) => n + 1)} data-testid="xlsx-preview-retry">
                  Try again
                </Button>
              </CalloutActions>
            ) : null}
          </Callout>
        </div>
        <LibraryDownloadCard entry={entry} reason={downloadReason} onDownload={onDownload} />
      </div>
    )
  } else if (state.status === 'loading') {
    body = (
      <div
        className="flex flex-1 items-center justify-center gap-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]"
        data-testid="xlsx-preview-loading"
      >
        <SpinnerGap className="h-4 w-4 animate-spin" aria-hidden />
        <span>Opening {entry.name}…</span>
      </div>
    )
  } else {
    const { formulas, notShown } = state.prepared
    body = (
      <>
        <div className="flex shrink-0 flex-col gap-[var(--space-1)] px-[var(--space-2)] pt-[var(--space-2)] empty:hidden">
          {formulas.stoppedAt ? (
            <Callout variant="info" data-testid="xlsx-preview-calc-stopped">
              <CalloutDescription>
                Calculation stopped early at row {formulas.stoppedAt.row} of “{formulas.stoppedAt.sheet}” to keep the preview quick.
                Formulas from there on, including those on any later sheets, show their formula text; Excel shows their results.
              </CalloutDescription>
            </Callout>
          ) : null}
          {charts.length > 0 ? (
            <Callout variant="info" data-testid="xlsx-preview-chart-notice">
              <CalloutTitle>Charts cannot be drawn in this preview. Open the file in Excel to see them.</CalloutTitle>
              <CalloutDescription>
                <ul className="list-disc pl-[var(--space-3)]">
                  {charts.map((c) => (
                    <li key={`${c.kind}:${c.sheet}`}>{chartLine(c)}</li>
                  ))}
                </ul>
              </CalloutDescription>
            </Callout>
          ) : null}
          {notShown.length > 0 ? (
            <Callout variant="info" data-testid="xlsx-preview-not-shown">
              <CalloutTitle>Some content is not shown in this preview.</CalloutTitle>
              <CalloutDescription>
                <ul className="list-disc pl-[var(--space-3)]">
                  {notShown.map((line) => (
                    <li key={line}>{line}</li>
                  ))}
                </ul>
              </CalloutDescription>
            </Callout>
          ) : null}
        </div>
        <div className="flex min-h-0 flex-1 flex-col p-[var(--space-2)]">
          <XlsxViewer
            source={state.prepared.workbook}
            sheet={sheet}
            onSheetChange={onSheetChange}
            onSelectionChange={onSelectionChange}
            locale={locale}
            aria-label={`Preview of ${entry.name}`}
            className="min-h-0 flex-1"
          />
        </div>
      </>
    )
  }

  // Mark & ask is there while the workbook opens (the control shows, with
  // nothing to mark yet) and once it is drawn; not when it cannot be shown.
  // Its composer anchors to the bottom of this positioned root.
  const showMarkAsk = refused === null && state.status !== 'error'
  return (
    <div className="omnipus-xlsx relative flex h-full min-h-0 flex-1 flex-col" data-testid="office-preview-xlsx">
      {body}
      {showMarkAsk ? <MarkAsk workspaceId={workspaceId} entry={entry} format="xlsx" excelSelection={excelSelection} /> : null}
    </div>
  )
}

// Default export too, so the picker can load this file with React.lazy.
export default XlsxPreview
