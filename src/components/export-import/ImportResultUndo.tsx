// ImportResultWithUndo — the Result step with "Undo this import" wired (FE1,
// epic #1094 landing 1; B8R-16, B8R-22, B8R-27; Q128, Q139).
//
// One plain confirm (wireframe v2.3 screen 8): "Undo this import?", the
// item-count sentence and "Undo {n} items"; no password (CA ruling 55; the
// step is in the git history of ImportPasswordPrompt.tsx). One undo request per press. A
// refusal shows its text on the Result. A lost answer (no answer, or one that
// proves nothing) is read back with GET /packages/import/{staging_id} and
// never resent: undone shows the undone notice, committed offers Undo again,
// applying and a failed readback offer "Check again" (a GET only), expired
// says Undo is no longer offered. A plain 500 without a code changed nothing
// and keeps Undo offered (CA ruling 45); 500 import_rollback_incomplete
// finishes at the next start and hides it (B8R-22).
import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { isApiError } from '@/lib/api-error'
import {
  getPackageImport,
  invalidateAfterPackageImportUndo,
  PACKAGE_IMPORTS_QUERY_KEY,
  packageErrorMessage,
  undoAnswerKind,
  undoPackageImport,
  type PackageImportList,
  type PackageImportResult,
  type PackageImportState,
  type PackageImportUndoResult,
} from '@/lib/api/packages'
import { ImportResultStep, ImportUndoOutcome } from './ImportResultStep'
import { importErrorText } from './importErrors'
import { importChangeCount, undoButtonText, undoConfirmText, ITEM_ROWS_TEXT } from './itemRowsText'
import { BusyNotice, StepHeading } from './shared'

export const UNDO_READBACK_TEXT = {
  undone: 'This import was undone.',
  notUndone: 'The import was not undone. Nothing was changed. You can press Undo this import again.',
  running: 'An undo of this import is running. Check again in a moment.',
  lost: 'The answer to Undo did not arrive. Check again to see whether the import was undone.',
  checkAgain: 'Check again',
} as const

/** Refusals after which Undo is not offered again on this Result. */
const UNDO_CLOSED_CODES: readonly string[] = ['import_already_undone', 'import_not_found']

export interface ImportResultWithUndoProps { // not-wire-format: React props
  result: PackageImportResult
  stagingId: string
  workspaceName: string
  /** A full Result can include unchanged rows; use the authoritative list to count changes. */
  listImports?: () => Promise<PackageImportList>
  onOpenTeam: () => void
  onImportAnother: () => void
  onOpenChat: (agentId: string) => void
  onStartOver: () => void
  /** The import is undone (the wizard clears its tab record). Called once. */
  onUndone: () => void
}

type Phase =
  | { kind: 'result'; offered: boolean; notice?: string }
  | { kind: 'outcome'; outcome: PackageImportUndoResult }
  | { kind: 'undone' }
  | { kind: 'checking' }
  | { kind: 'running' }
  | { kind: 'lost' }

function itemCount(result: PackageImportResult): number {
  return result.items && result.items.length > 0 ? result.items.length : result.created.length
}

export function ImportResultWithUndo({
  result,
  stagingId,
  workspaceName,
  listImports,
  onOpenTeam,
  onImportAnother,
  onOpenChat,
  onStartOver,
  onUndone,
}: ImportResultWithUndoProps) {
  const [phase, setPhase] = useState<Phase>({ kind: 'result', offered: true })
  const [asking, setAsking] = useState<number | null>(null)
  const [readingCount, setReadingCount] = useState(false)
  const [sending, setSending] = useState(false)
  const queryClient = useQueryClient()

  // The undo removed the import's agents: the Export screen's catalog and
  // agents list are refetched, not served from the 30 s cache (CA ruling, #1094).
  const undone = () => {
    invalidateAfterPackageImportUndo(queryClient)
    onUndone()
  }

  const showState = (state: PackageImportState['state']) => {
    if (state === 'undone') {
      undone()
      setPhase({ kind: 'undone' })
    } else if (state === 'partly_undone') {
      undone()
      setPhase({ kind: 'result', offered: false, notice: 'This import was partly undone. Some items were kept because they changed after the import.' })
    } else if (state === 'committed') {
      setPhase({ kind: 'result', offered: true, notice: UNDO_READBACK_TEXT.notUndone })
    } else if (state === 'expired') {
      setPhase({ kind: 'result', offered: false, notice: importErrorText.import_not_found })
    } else if (state === 'applying') {
      setPhase({ kind: 'running' })
    } else {
      setPhase({ kind: 'lost' })
    }
  }

  // A GET only: reading the import's state never sends or repeats the undo.
  const readBack = () => {
    setPhase({ kind: 'checking' })
    getPackageImport(stagingId).then(
      (state) => showState(state.state),
      (err: unknown) => {
        if (isApiError(err) && err.status === 404 && err.code === 'import_not_found') showState('expired')
        else setPhase({ kind: 'lost' })
      },
    )
  }

  const onApplied = (outcome: PackageImportUndoResult) => {
    undone()
    setPhase({ kind: 'outcome', outcome })
  }
  const onFailed = (err: unknown) => {
      // A plain 500 without a code on a person undo: the policy write failed,
      // nothing changed and nothing was recorded (CA ruling 45).
      if (isApiError(err) && err.status === 500 && !err.code) {
        setPhase({ kind: 'result', offered: true, notice: UNDO_READBACK_TEXT.notUndone })
        return
      }
      const kind = undoAnswerKind(err)
      if (kind === 'unknown') {
        readBack()
        return
      }
      const code = isApiError(err) ? err.code : undefined
      const closed = kind === 'cleanup_pending' || (code !== undefined && UNDO_CLOSED_CODES.includes(code))
      setPhase({ kind: 'result', offered: !closed, notice: packageErrorMessage(err, 'import') })
  }

  const askUndo = async () => {
    if (readingCount) return
    if (!listImports) {
      // A caller supplying only changed items already has the exact count.
      setAsking(itemCount(result))
      return
    }
    const unavailable = 'The Undo count could not be loaded. Select Undo this import to try again.'
    setReadingCount(true)
    setPhase({ kind: 'result', offered: true })
    try {
      const { imports } = await queryClient.fetchQuery({
        queryKey: PACKAGE_IMPORTS_QUERY_KEY, queryFn: listImports, retry: false, staleTime: 0,
      })
      const summary = imports.find((imp) => imp.id === stagingId)
      if (!summary) setPhase({ kind: 'result', offered: true, notice: unavailable })
      else if (summary.state !== 'committed') showState(summary.state)
      else setAsking(importChangeCount(summary))
    } catch {
      setPhase({ kind: 'result', offered: true, notice: unavailable })
    } finally {
      setReadingCount(false)
    }
  }

  // The one undo request of a press; never resent.
  const sendUndo = () => {
    if (sending) return
    setSending(true)
    undoPackageImport(stagingId)
      .then(onApplied, onFailed)
      .finally(() => {
        setSending(false)
        setAsking(null)
      })
  }

  if (phase.kind === 'outcome') return <ImportUndoOutcome result={phase.outcome} onStartOver={onStartOver} />
  if (phase.kind === 'undone') {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <StepHeading>Import undone</StepHeading>
        <Callout variant="info">
          <CalloutDescription>{UNDO_READBACK_TEXT.undone}</CalloutDescription>
        </Callout>
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button onClick={onStartOver}>{ITEM_ROWS_TEXT.startOver}</Button>
        </div>
      </section>
    )
  }

  const notice =
    phase.kind === 'result'
      ? phase.notice
      : phase.kind === 'running'
        ? UNDO_READBACK_TEXT.running
        : phase.kind === 'lost'
          ? UNDO_READBACK_TEXT.lost
          : undefined
  const offered = phase.kind === 'result' && phase.offered
  return (
    <>
      <ImportResultStep
        result={result}
        workspaceName={workspaceName}
        onOpenTeam={onOpenTeam}
        onImportAnother={onImportAnother}
        onOpenChat={onOpenChat}
        onUndo={offered ? () => void askUndo() : undefined}
      />
      {readingCount && <BusyNotice>Checking what this import changed…</BusyNotice>}
      {notice && (
        <Callout variant="warning">
          <CalloutDescription>{notice}</CalloutDescription>
        </Callout>
      )}
      {(phase.kind === 'running' || phase.kind === 'lost' || phase.kind === 'checking') && (
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button variant="outline" disabled={phase.kind === 'checking'} onClick={readBack}>
            {UNDO_READBACK_TEXT.checkAgain}
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={asking !== null}
        onOpenChange={(open) => {
          if (!sending && !open) setAsking(null)
        }}
        title={ITEM_ROWS_TEXT.undoConfirmTitle}
        description={asking === null ? '' : undoConfirmText(asking)}
        confirmLabel={asking === null ? '' : undoButtonText(asking)}
        destructive
        pending={sending}
        onConfirm={sendUndo}
      />
    </>
  )
}
