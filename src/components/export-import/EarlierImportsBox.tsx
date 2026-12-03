import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { isApiError } from '@/lib/api'
import type {
  PackageImportList,
  PackageImportSummary,
  PackageImportUndoResult,
} from '@/lib/api/generated/openapi-types'
import { packageErrorMessage } from '@/lib/api/packages'
import { importErrorTextFor } from './importErrors'
import { useImportPassword } from './ImportPasswordPrompt'

// "Earlier imports" on the Import page (#1094, CA ruling on wireframe Q2;
// WORK IN PROGRESS on BE1's contract commit 093d3dd87). It lists the imports
// GET /packages/imports returns (inside the 7 days Undo is offered, newest
// first) and offers one "Undo this import" per finished import (spec-b8
// B8R-22): the password step, then POST /packages/import/{id}/undo. The two
// requests come in as props (FE1's packages.ts holds them); nothing is sent
// by itself. With no earlier import the box shows nothing.

const QUERY_KEY = ['package-imports'] as const

export interface EarlierImportsBoxProps { // not-wire-format: React props
  listImports: () => Promise<PackageImportList>
  undoImport: (id: string, token: string) => Promise<PackageImportUndoResult>
  /** The finished undo, for the page to show its result (kept and removed items). */
  onUndone?: (result: PackageImportUndoResult) => void
  /** The clock; tests pass a fixed one. */
  now?: () => Date
}

// "3 Dec 2026", the date form of the wireframe.
function dayText(iso: string): string {
  return new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
}

function itemCount(row: PackageImportSummary): number {
  return Object.values(row.counts).reduce((sum, n) => sum + n, 0)
}

function undoFailureText(err: unknown): string {
  if (isApiError(err) && err.code) {
    const text = importErrorTextFor(err.code)
    if (text) return text
  }
  return packageErrorMessage(err, 'import')
}

function rowLine(row: PackageImportSummary, now: Date): string {
  if (row.state === 'undone') return 'This import was undone.'
  if (row.state === 'applying') return 'An undo of this import is running.'
  if (new Date(row.undo_until).getTime() <= now.getTime()) return `Undo was offered until ${dayText(row.undo_until)}.`
  return `You can undo it until ${dayText(row.undo_until)}.`
}

export function EarlierImportsBox({ listImports, undoImport, onUndone, now = () => new Date() }: EarlierImportsBoxProps) {
  const queryClient = useQueryClient()
  const query = useQuery({ queryKey: QUERY_KEY, queryFn: listImports })
  const [active, setActive] = useState<PackageImportSummary | null>(null)
  const activeId = useRef<string | null>(null)
  const [failures, setFailures] = useState<Record<string, string>>({})

  const { start, prompt } = useImportPassword<PackageImportUndoResult>({
    ask: active
      ? `This takes back the ${itemCount(active)} items this import added or changed. Items you changed since are kept.`
      : undefined,
    apply: (token) => {
      const id = activeId.current
      // The Import page exists only in the self-hosted edition, where the
      // password step always gives a token.
      if (!id || token === undefined) return Promise.reject(new Error('Undo needs the password step.'))
      return undoImport(id, token)
    },
    onApplied: (result) => {
      onUndone?.(result)
      void queryClient.invalidateQueries({ queryKey: QUERY_KEY })
    },
    onFailed: (err) => {
      const id = activeId.current
      if (id) setFailures((f) => ({ ...f, [id]: undoFailureText(err) }))
    },
  })

  if (query.isPending) {
    return (
      <p role="status" className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
        Loading earlier imports…
      </p>
    )
  }
  if (query.isError) {
    return (
      <QueryErrorState
        layout="fill"
        message="Earlier imports could not be loaded."
        onRetry={() => void query.refetch()}
        testId="earlier-imports-error"
      />
    )
  }
  const rows = query.data.imports
  if (rows.length === 0) return null

  const clock = now()
  return (
    <section aria-labelledby="earlier-imports-heading" className="space-y-[var(--space-2)]">
      <h2
        id="earlier-imports-heading"
        className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]"
      >
        Earlier imports
      </h2>
      <ul className="space-y-[var(--space-2)]">
        {rows.map((row) => {
          const offered = row.state === 'committed'
          const windowOpen = new Date(row.undo_until).getTime() > clock.getTime()
          return (
            <li
              key={row.id}
              data-testid="earlier-import-row"
              data-import-id={row.id}
              className="flex flex-wrap items-center justify-between gap-[var(--space-2)] rounded-md border border-[var(--color-border)] p-[var(--space-3)]"
            >
              <div className="min-w-0 space-y-[var(--space-0-5)]">
                <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                  {`Earlier import · ${dayText(row.imported_at)}`}
                </p>
                <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">{rowLine(row, clock)}</p>
                {failures[row.id] && (
                  <p role="alert" className="text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">
                    {failures[row.id]}
                  </p>
                )}
              </div>
              {offered && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!windowOpen}
                  onClick={() => {
                    activeId.current = row.id
                    setActive(row)
                    setFailures((f) => {
                      const next = { ...f }
                      delete next[row.id]
                      return next
                    })
                    start()
                  }}
                >
                  Undo this import
                </Button>
              )}
            </li>
          )
        })}
      </ul>
      {prompt}
    </section>
  )
}
