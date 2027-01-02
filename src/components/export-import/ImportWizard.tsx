// ImportWizard — the import wizard shell (spec "Import · Choose file",
// "Preview", "Confirm", "Result", "Reload mid-import", "Leaving the wizard
// cleans up silently", "What a cancel answer proves").
//
// The step lives in the address (`wizard=import&step=…&staging_id=…`) and the
// per-tab record (importRecord.ts) tells a reload which import it can read:
//   - Preview/Confirm address, record `apply_sent` → Outcome-unknown, no cancel;
//   - Preview/Confirm address, record `previewed` or none → exactly one cancel,
//     its answer read by what it proves;
//   - Result address with a matching `done` record → read the server's result.
// Leaving the wizard while the record is `previewed` sends one silent cancel;
// after Import was sent it sends none. A cancel is sent at most once per
// upload unless the session refused it (then it never ran).
import { useCallback, useEffect, useRef, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { skipToken, useQuery } from '@tanstack/react-query'
import { fetchWorkspace, workspacesQueryKeys } from '@/lib/api'
import { isApiError } from '@/lib/api-error'
import {
  cancelPackageImport,
  getPackageImport,
  isSessionRefusal,
  listPackageImports,
  undoPackageImport,
  packageErrorText,
  PACKAGE_TEXT,
  refreshSession,
  type PackageImportPreview,
  type PackageImportResult,
  type PackageImportUndoResult,
  type PackageImportUndoneDetails,
} from '@/lib/api/packages'
import { mainSessionIdOfMember } from '@/lib/nav/sessionCoreSeam'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { Spinner } from '@/components/ui/spinner'
import type { ExportImportSearch } from '@/routes/_app/export-import'
import {
  clearImportRecord,
  readImportRecord,
  updateImportRecord,
  writeImportRecord,
  type ImportRecordResult,
} from './importRecord'
import { addedAgentsText, addedWorkspaceCount } from './importPlacement'
import { ExportImportLanding } from './landing'
import { ImportApplyReadback } from './ImportApplyReadback'
import {
  BusyNotice,
  ImportUncertain,
  IMPORT_STEPS,
  setLandingNotice,
  StepHeading,
  useAddressView,
  useOpenTeam,
  WizardStepper,
} from './shared'
import { ImportFileStep } from './ImportFileStep'
import { ImportPreviewStep } from './ImportPreviewStep'
import { ImportConfirmStep } from './ImportConfirmStep'
import { ImportUndoneResult, ImportUndoOutcome } from './ImportResultStep'
import { EarlierImportsBox } from './EarlierImportsBox'
import { ImportResultWithUndo, UNDO_READBACK_TEXT } from './ImportResultUndo'
import { importErrorText } from './importErrors'

export const RELOAD_NOTICE = 'The page was reloaded. Choose the file again.'
export const RESULT_ADDRESS_NOTICE = 'This link shows an import result only in the tab where the import ran.'

type ImportView =
  | { kind: 'file'; notices: string[] }
  | { kind: 'reloading'; stagingId: string }
  | { kind: 'preview'; preview: PackageImportPreview }
  | { kind: 'confirm'; preview: PackageImportPreview }
  | { kind: 'result'; result: PackageImportResult; summary: ImportRecordResult; stagingId: string }
  | { kind: 'undone'; details: PackageImportUndoneDetails | undefined }
  | { kind: 'finished'; summary: ImportRecordResult; stagingId: string; workspaceId?: string }
  | { kind: 'uncertain'; workspaceId?: string }
  | { kind: 'unknown'; stagingId: string; workspaceId?: string }
  | { kind: 'landing'; notice?: string }

type CancelAnswer = 'cancelled' | 'cleanup_failed' | 'session' | 'uncertain'

/** Sends the one cancel and reads its answer (spec "What a cancel answer proves"). */
async function sendCancel(stagingId: string): Promise<CancelAnswer> {
  try {
    await cancelPackageImport(stagingId)
    return 'cancelled'
  } catch (err) {
    if (isSessionRefusal(err)) return 'session'
    if (isApiError(err) && err.status === 500 && err.code === 'staging_cleanup_failed') return 'cleanup_failed'
    return 'uncertain'
  }
}

/** The workspace the tab record names for this upload, if any. */
function recordedWorkspace(stagingId: string | undefined): string | undefined {
  const record = readImportRecord()
  return record && record.staging_id === stagingId ? record.workspace_id : undefined
}

/** Use the remembered name only when it belongs to the actual destination. */
function summarizeResult(result: PackageImportResult, knownWorkspaceId?: string, knownWorkspaceName?: string): ImportRecordResult {
  const first = result.created[0]
  const workspaceCount = addedWorkspaceCount(result.created)
  return {
    name: first?.name ?? '',
    new_id: first?.new_id ?? '',
    workspace_name: workspaceCount === 1 && first?.workspace_id === knownWorkspaceId ? knownWorkspaceName ?? '' : '',
    activation: result.activation,
    count: result.created.length,
    workspace_count: workspaceCount,
  }
}

const FILE_ADDRESS: ExportImportSearch = { wizard: 'import', step: 'file' }

export function ImportWizard({ search }: { search: ExportImportSearch }) {
  const navigate = useNavigate()
  const openTeam = useOpenTeam()
  // The preview of the upload this wizard holds, so an in-app move between
  // Preview and Confirm (browser Back) is not mistaken for a reload.
  const held = useRef<PackageImportPreview | null>(null)
  // Uploads this wizard already sent a cancel for (never twice).
  const cancelSent = useRef(new Set<string>())

  const seed = (s: ExportImportSearch): ImportView => {
    if (s.step === 'result') {
      const record = readImportRecord()
      if (record?.phase === 'done' && record.staging_id === s.staging_id && record.result) {
        return { kind: 'finished', summary: record.result, stagingId: record.staging_id, workspaceId: record.workspace_id }
      }
      // No finished record in this tab: the landing, with a notice saying why
      // no result is shown (claims nothing, sends nothing). The notice rides
      // this view only, never the shared handoff slot, so it cannot reach a
      // later normal landing.
      return { kind: 'landing', notice: RESULT_ADDRESS_NOTICE }
    }
    if ((s.step === 'preview' || s.step === 'confirm') && s.staging_id) {
      // The tab record outranks the held preview: once Import was sent for
      // this upload, Back/Forward shows the unknown outcome, never the form.
      const record = readImportRecord()
      if (record?.staging_id === s.staging_id && record.phase === 'apply_sent') {
        return { kind: 'unknown', stagingId: s.staging_id, workspaceId: record.workspace_id }
      }
      if (held.current?.staging_id === s.staging_id) {
        return { kind: s.step, preview: held.current }
      }
      return { kind: 'reloading', stagingId: s.staging_id }
    }
    return { kind: 'file', notices: [] }
  }
  const { view, go, show } = useAddressView(search, seed)

  const reload = view.kind === 'finished' ? view : undefined
  const reloadId = reload?.stagingId
  const readback = useQuery({
    queryKey: ['package-import-readback', reloadId],
    queryFn: reloadId ? () => getPackageImport(reloadId) : skipToken,
    // Attempt the read now rather than queuing it for reconnect.
    networkMode: 'always',
    retry: false,
    staleTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  // Only a fresh, settled answer can authorize Undo on this Result address.
  const reading = readback.fetchStatus !== 'idle'
  const state = !reading && readback.isFetchedAfterMount && readback.isSuccess ? readback.data : undefined
  const restored = state?.state === 'committed' && state.result
    ? { ...state.result, undo_until: state.undo_until }
    : undefined
  const undone = state?.state === 'undone'
  const partlyUndone = state?.state === 'partly_undone'
  const expired = state?.state === 'expired'
  const needsCheck = !restored && !undone && !partlyUndone && !expired
  const resultView = view.kind === 'result' ? view : reload && restored
    ? { result: restored, stagingId: reload.stagingId, summary: summarizeResult(restored, reload.workspaceId, reload.summary.workspace_name) }
    : undefined
  const firstWorkspace = resultView?.result.created[0]?.workspace_id
  const lookupId = resultView?.summary.workspace_count === 1 && !resultView.summary.workspace_name ? firstWorkspace : undefined
  const { data: resultWorkspace } = useQuery({
    queryKey: workspacesQueryKeys.detail(lookupId ?? ''),
    queryFn: lookupId ? () => fetchWorkspace(lookupId) : skipToken,
    retry: false,
  })
  const resolvedName = resultWorkspace?.id === lookupId ? resultWorkspace?.name : undefined
  const workspaceName = resultView?.summary.workspace_name || resolvedName || ''
  const completedId = resultView?.stagingId
  useEffect(() => {
    if (!completedId || !resolvedName) return
    const record = readImportRecord()
    if (record?.phase !== 'done' || record.staging_id !== completedId || record.workspace_id !== lookupId || !record.result) return
    updateImportRecord(completedId, {
      workspace_name: resolvedName,
      result: { ...record.result, workspace_name: resolvedName },
    })
  }, [completedId, lookupId, resolvedName])

  // An earlier import undone from the Earlier imports box: its outcome replaces the file step.
  const [earlierUndone, setEarlierUndone] = useState<PackageImportUndoResult | null>(null)
  const [cancelling, setCancelling] = useState(false)
  const [cancelError, setCancelError] = useState<string | null>(null)

  const toFile = useCallback(
    (notices: string[] = []) => go({ kind: 'file', notices }, FILE_ADDRESS),
    [go],
  )

  // A reload on Preview or Confirm: exactly one cancel, read by its answer.
  const reloadStaging = view.kind === 'reloading' ? view.stagingId : undefined
  useEffect(() => {
    if (!reloadStaging || cancelSent.current.has(reloadStaging)) return
    cancelSent.current.add(reloadStaging)
    const workspaceId = recordedWorkspace(reloadStaging)
    void sendCancel(reloadStaging).then((answer) => {
      if (answer === 'cancelled' || answer === 'cleanup_failed') {
        clearImportRecord()
        toFile(answer === 'cancelled' ? [RELOAD_NOTICE] : [RELOAD_NOTICE, packageErrorText.staging_cleanup_failed])
        return
      }
      // A session refusal on a reload proves nothing either; no second cancel.
      show({ kind: 'uncertain', workspaceId }, search)
    })
    // One cancel per reloaded upload; the answer decides the view.
  }, [reloadStaging])

  // Leaving the wizard: one silent cancel for an upload that was previewed
  // and never sent to Import. Scheduled after unmount and dropped when the
  // effect runs again (StrictMode mounts twice in development).
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => {
    if (leaveTimer.current !== undefined) {
      clearTimeout(leaveTimer.current)
      leaveTimer.current = undefined
    }
    const sent = cancelSent.current
    return () => {
      leaveTimer.current = setTimeout(() => {
        const record = readImportRecord()
        if (!record || record.phase !== 'previewed' || sent.has(record.staging_id)) return
        sent.add(record.staging_id)
        void sendCancel(record.staging_id).then((answer) => {
          const now = readImportRecord()
          if ((answer === 'cancelled' || answer === 'cleanup_failed') && now?.staging_id === record.staging_id) {
            clearImportRecord()
          }
        })
      }, 0)
    }
  }, [])

  // Cancel on Preview or Confirm: the one cancel, its answer decides.
  async function cancelUpload(stagingId: string) {
    // An Import already sent for this upload: no cancel, the outcome is unknown.
    const record = readImportRecord()
    if (record?.staging_id === stagingId && record.phase === 'apply_sent') {
      show({ kind: 'unknown', stagingId, workspaceId: record.workspace_id }, search)
      return
    }
    if (cancelSent.current.has(stagingId)) return
    cancelSent.current.add(stagingId)
    setCancelling(true)
    setCancelError(null)
    const answer = await sendCancel(stagingId)
    setCancelling(false)
    if (answer === 'session') {
      // The cancel never ran: the person may select Cancel again.
      cancelSent.current.delete(stagingId)
      setCancelError(PACKAGE_TEXT.sessionCancel)
      void refreshSession()
      return
    }
    if (answer === 'uncertain') {
      show({ kind: 'uncertain', workspaceId: recordedWorkspace(stagingId) }, search)
      return
    }
    clearImportRecord()
    held.current = null
    setLandingNotice(answer === 'cleanup_failed' ? packageErrorText.staging_cleanup_failed : undefined)
    go({ kind: 'landing' }, {})
  }

  function startOver() {
    clearImportRecord()
    held.current = null
    toFile()
  }

  // The import finished (its answer, or the read-back of a lost one, B8R-16):
  // the record says done with the summary, then the Result.
  function finishImport(stagingId: string, result: PackageImportResult) {
    const created = result.created[0]
    const record = readImportRecord()
    const selection = record?.staging_id === stagingId && record.phase === 'apply_sent' ? record : undefined
    const summary = summarizeResult(result, selection?.workspace_id, selection?.workspace_name)
    writeImportRecord({
      staging_id: stagingId,
      phase: 'done',
      workspace_id: created?.workspace_id ?? selection?.workspace_id,
      workspace_name: summary.workspace_name,
      result: summary,
    })
    held.current = null
    go({ kind: 'result', result, summary, stagingId }, { wizard: 'import', step: 'result', staging_id: stagingId })
  }

  function importAnother() {
    clearImportRecord()
    held.current = null
    toFile()
  }

  async function openChat(workspaceId: string, agentId: string) {
    let sessionId: string | undefined
    try {
      const workspace = await fetchWorkspace(workspaceId)
      sessionId = mainSessionIdOfMember(workspace.member_configs?.[agentId])
    } catch {
      // The workspace chat still opens; the person picks the agent there.
    }
    void navigate({
      to: '/workspaces/$workspaceId/chat',
      params: { workspaceId },
      search: sessionId ? { open: sessionId } : {},
    })
  }

  if (view.kind === 'landing') return <ExportImportLanding notice={view.notice} />

  const finishedText = view.kind === 'finished' && !undone && !partlyUndone
    ? addedAgentsText(view.summary.name, view.summary.count ?? (view.summary.name ? 1 : 0), view.summary.workspace_count ?? 1, view.summary.workspace_name)
    : ''
  const reloadNotice = undone
    ? UNDO_READBACK_TEXT.undone
    : partlyUndone
      ? 'This import was partly undone. Some items were kept because they changed after the import.'
      : expired
        ? importErrorText.import_not_found
        : 'Omnipus could not read whether this import can still be undone.'
  const stepIndex =
    view.kind === 'file'
      ? 0
      : view.kind === 'preview'
        ? 1
        : view.kind === 'confirm'
          ? 2
          : view.kind === 'result' || view.kind === 'finished' || view.kind === 'undone'
            ? 3
            : search.step === 'confirm'
              ? 2
              : 1

  return (
    <>
      <WizardStepper steps={IMPORT_STEPS} current={stepIndex} label="Import steps" />
      {view.kind === 'file' && earlierUndone && (
        <ImportUndoOutcome result={earlierUndone} onStartOver={() => setEarlierUndone(null)} />
      )}
      {view.kind === 'file' && !earlierUndone && (
        <>
        <ImportFileStep
          notices={view.notices}
          onUploaded={(preview) => {
            held.current = preview
            writeImportRecord({ staging_id: preview.staging_id, phase: 'previewed' })
            setCancelError(null)
            // The Restore preselect (`mode`) rides the address to the Confirm step (Q126 B).
            go(
              { kind: 'preview', preview },
              { wizard: 'import', step: 'preview', staging_id: preview.staging_id, mode: search.mode },
            )
          }}
        />
        {/* Earlier imports under the file picker (Q5 A); Undo sends no password token (CA ruling 55). */}
        <EarlierImportsBox listImports={listPackageImports} undoImport={(id) => undoPackageImport(id)} onUndone={setEarlierUndone} />
        </>
      )}
      {view.kind === 'reloading' && (
        <section className="flex flex-col gap-[var(--space-3)]">
          <StepHeading>Checking the upload</StepHeading>
          <div className="flex items-center gap-[var(--space-2)]">
            <Spinner decorative />
            <BusyNotice>Checking what happened to the upload…</BusyNotice>
          </div>
        </section>
      )}
      {view.kind === 'preview' && (
        <ImportPreviewStep
          preview={view.preview}
          cancelError={cancelError}
          cancelling={cancelling}
          onCancel={() => void cancelUpload(view.preview.staging_id)}
          onContinue={() =>
            go(
              { kind: 'confirm', preview: view.preview },
              { wizard: 'import', step: 'confirm', staging_id: view.preview.staging_id, mode: search.mode },
            )
          }
        />
      )}
      {view.kind === 'confirm' && (
        <ImportConfirmStep
          stagingId={view.preview.staging_id}
          preview={view.preview}
          initialMode={search.mode}
          cancelError={cancelError}
          cancelling={cancelling}
          onCancel={() => void cancelUpload(view.preview.staging_id)}
          onBack={() =>
            go(
              { kind: 'preview', preview: view.preview },
              { wizard: 'import', step: 'preview', staging_id: view.preview.staging_id, mode: search.mode },
            )
          }
          onToFile={(notice) => {
            held.current = null
            show({ kind: 'file', notices: notice ? [notice] : [] }, FILE_ADDRESS)
          }}
          onUndone={(details) => {
            // The record is already cleared: a reload of this Result address
            // finds no finished import and shows the landing.
            held.current = null
            go({ kind: 'undone', details }, { wizard: 'import', step: 'result', staging_id: view.preview.staging_id })
          }}
          onApplied={(result) => finishImport(view.preview.staging_id, result)}
        />
      )}
      {resultView && (
        <ImportResultWithUndo
          key={resultView.stagingId}
          result={resultView.result}
          stagingId={resultView.stagingId}
          workspaceName={workspaceName}
          listImports={listPackageImports}
          onOpenTeam={() => {
            if (firstWorkspace) openTeam(firstWorkspace)
          }}
          onImportAnother={importAnother}
          onOpenChat={(agentId) => {
            if (firstWorkspace) void openChat(firstWorkspace, agentId)
          }}
          onStartOver={startOver}
          // A late answer from this Result must not clear a newer import's record.
          onUndone={() => {
            if (readImportRecord()?.staging_id === resultView.stagingId) clearImportRecord()
          }}
        />
      )}
      {view.kind === 'undone' && <ImportUndoneResult details={view.details} onStartOver={startOver} />}
      {view.kind === 'finished' && !resultView && (
        <section className="flex flex-col gap-[var(--space-3)]">
          <StepHeading>{undone ? 'Import undone' : partlyUndone ? 'Import partly undone' : 'Import finished'}</StepHeading>
          {finishedText && (
            <p className="text-[length:var(--type-body-size)] text-[var(--color-secondary)]">{finishedText}</p>
          )}
          <Callout variant={needsCheck && !reading ? 'warning' : 'info'}>
            <CalloutDescription>{reloadNotice}</CalloutDescription>
          </Callout>
          <div className="flex flex-wrap gap-[var(--space-2)]">
            {needsCheck && (
              // Join a running read even if another click arrives before the button is disabled.
              <Button variant="outline" disabled={reading} onClick={() => void readback.refetch({ cancelRefetch: false })}>
                {UNDO_READBACK_TEXT.checkAgain}
              </Button>
            )}
            {view.workspaceId && !undone && !partlyUndone && (
              <Button variant="outline" onClick={() => openTeam(view.workspaceId as string)}>
                Open Team
              </Button>
            )}
            <Button variant="outline" onClick={importAnother}>
              Import another
            </Button>
          </div>
        </section>
      )}
      {view.kind === 'uncertain' && (
        <section className="flex flex-col gap-[var(--space-3)]">
          <StepHeading>Upload not confirmed</StepHeading>
          <ImportUncertain workspaceId={view.workspaceId} onStartOver={startOver} />
        </section>
      )}
      {view.kind === 'unknown' && (
        <section className="flex flex-col gap-[var(--space-3)]">
          <StepHeading>Import not confirmed</StepHeading>
          <ImportApplyReadback
            stagingId={view.stagingId}
            places={readImportRecord()?.places}
            onOpenTeam={view.workspaceId ? () => openTeam(view.workspaceId as string) : undefined}
            onResult={(result) => finishImport(view.stagingId, result)}
            onStartOver={startOver}
          />
        </section>
      )}
    </>
  )
}
