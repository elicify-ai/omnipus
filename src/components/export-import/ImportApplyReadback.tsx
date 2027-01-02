// ImportApplyReadback — a lost Import answer read back (FE1, epic #1094
// landing 1; spec-b8 B8R-16, base 2.3 getPackageImport, base Part 3
// "Outcome unknown").
//
// The page reads GET /packages/import/{staging_id} once and shows what it
// says; it never sends Import or Cancel again:
//   - committed with its result → the normal Result (onResult);
//   - undone → "This import was undone.";
//   - applying → the stored places with "still running" and Check again;
//   - anything else (committed without a result, staging, expired, 404, a
//     failed read) → the stored places, and Check again.
import { useEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { getPackageImport, type PackageImportResult } from '@/lib/api/packages'
import { ItemsOutcomeUnknown } from './ItemRows'
import { ITEM_ROWS_TEXT, type OutcomePlace } from './itemRowsText'
import { BusyNotice } from './shared'

export const APPLY_READBACK_TEXT = {
  checking: 'Checking whether the import finished…',
  running: 'The import is still running. Check again in a moment.',
  undone: 'This import was undone.',
  checkAgain: 'Check again',
} as const

export interface ImportApplyReadbackProps {
  stagingId: string
  /** The places stored with the apply_sent record; absent after a reload that lost them. */
  places: OutcomePlace[] | undefined
  onOpenTeam?: () => void
  /** The import finished and its result was read back: show the normal Result. */
  onResult: (result: PackageImportResult) => void
  onStartOver: () => void
}

export function ImportApplyReadback({ stagingId, places, onOpenTeam, onResult, onStartOver }: ImportApplyReadbackProps) {
  const query = useQuery({
    queryKey: ['package-import-readback', stagingId],
    queryFn: () => getPackageImport(stagingId),
    retry: false,
    staleTime: 0,
    gcTime: 0,
  })
  const state = query.data
  const finished = state?.state === 'committed' && state.result ? state.result : undefined

  // The result is handed on once, never again on a re-render.
  const handed = useRef(false)
  useEffect(() => {
    if (finished && !handed.current) {
      handed.current = true
      onResult(finished)
    }
  }, [finished, onResult])

  if (finished) return <BusyNotice>{APPLY_READBACK_TEXT.checking}</BusyNotice>

  if (state?.state === 'undone' || state?.state === 'partly_undone') {
    const notice = state.state === 'partly_undone'
      ? 'This import was partly undone. Some items were kept because they changed after the import.'
      : APPLY_READBACK_TEXT.undone
    return (
      <div className="flex flex-col gap-[var(--space-3)]">
        <Callout variant="info">
          <CalloutDescription>{notice}</CalloutDescription>
        </Callout>
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button onClick={onStartOver}>{ITEM_ROWS_TEXT.startOver}</Button>
        </div>
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-[var(--space-3)]">
      <ItemsOutcomeUnknown places={places} onOpenTeam={onOpenTeam} onStartOver={onStartOver} />
      {query.isFetching ? (
        <BusyNotice>{APPLY_READBACK_TEXT.checking}</BusyNotice>
      ) : (
        <div className="flex flex-col items-start gap-[var(--space-2)]">
          {state?.state === 'applying' && <BusyNotice>{APPLY_READBACK_TEXT.running}</BusyNotice>}
          <Button variant="outline" onClick={() => void query.refetch()}>
            {APPLY_READBACK_TEXT.checkAgain}
          </Button>
        </div>
      )}
    </div>
  )
}
