// ImportConfirmStep — the workspace choice and the one Import request (spec
// "Import · Confirm", "Import record transitions", "No automatic resend").
// With more than one agent the step also shows the one-after-another notice
// and, above Import, the loss warning (B2A-20): always visible, never
// dismissable, on screen before any apply request is sent.
//
// The per-tab record moves to `apply_sent` BEFORE the apply request leaves.
// The answer is read by what it proves:
//   - a success → the record is `done` (the wizard stores the summary);
//   - a known refusal that leaves the upload usable → back to `previewed`,
//     the mapped text, and a deliberate Import again;
//   - the upload is gone (404 staging_not_found) → record cleared, File step;
//   - rolled back → record cleared; inside the wizard the Result step shows
//     the undone form with the removed agents (onUndone, B2A-21), else the
//     text and Start over here;
//   - rollback incomplete → record cleared, the restart text;
//   - anything else → the Outcome-unknown screen; the record stays
//     `apply_sent` and the apply is never sent again. When that answer
//     carried an `error` text, it is shown above the screen as an alert
//     (FR-029 unknown code → the server's text; FR-028 role="alert"). An
//     answer with a code this client does not know (CA rulings 128, 132)
//     shows the server's text, else the status sentence, then "The import
//     may have finished…"; an answer with no code adds neither. A 403
//     reauth_required is such an unknown code (CA ruling 81 addendum).
//
// Landing 1 (#1094): the mode choice (Add as new, Replace, Merge) on the
// RadioGroup. Replace and Merge re-plan the upload (POST …/preview) and show
// "Checking…" until that plan answers; Import sends the mode, the workspace and
// the plan's digest; no mode asks for a password (CA ruling 55; the step is in
// the git history of ImportPasswordPrompt.tsx). A changed plan (plan_digest_mismatch, the replan codes) is
// refused before any write: the text, a fresh plan, and Import again on purpose.
import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { isApiError } from '@/lib/api-error'
import {
  applyPackageImport,
  classifyApplyOutcome,
  hasUnknownPackageCode,
  invalidateAfterPackageImportChange,
  isNamedFileRefusal,
  isSessionRefusal,
  packageErrorMessage,
  packageErrorText,
  packageServerErrorText,
  packageUndoneDetails,
  PACKAGE_TEXT,
  refreshSession,
  replanPackageImport,
  type PackageImportDecision,
  type PackageImportPreview,
  type PackageImportResult,
  type PackageImportUndoneDetails,
} from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { Label } from '@/components/ui/label'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { clearImportRecord, readImportRecord, updateImportRecord, writeImportRecord } from './importRecord'
import { BusyNotice, InlineError, EXPORT_IMPORT_PATH, StepHeading, useOpenTeam } from './shared'
import { SeveralAgentsNotice } from './ImportPreviewStep'
import { ItemRows } from './ItemRows'
import { ImportApplyReadback } from './ImportApplyReadback'
import { decisionFor, rowsWithChoices, staleDecisionRefs, TargetPicker } from './TargetPicker'
import { toItemMessages, toItemRows, toPlaceRows, toSkippedData } from './itemRowsAdapter'
import { outcomeUnknownPlaces } from './itemRowsText'
import { ModeChoice, overwriteWarningText, type ImportMode } from './ModeChoice'
import { OverwriteWarnings } from './OverwriteWarnings'
import { replaceButtonLabel, replaceConfirmSentence, replaceTotals } from './replaceConfirmText'

interface ImportConfirmStepProps {
  stagingId: string
  preview: PackageImportPreview
  onApplied: (result: PackageImportResult, workspaceName: string) => void
  /** The apply was undone; the details can name removed agents and kept files. */
  onUndone?: (details: PackageImportUndoneDetails | undefined) => void
  onBack: () => void
  /**
   * The step sends the person back to File (the upload is gone, or Start
   * over); the wizard shows File, with the notice when there is one.
   */
  onToFile?: (notice?: string) => void
  /** Discard the upload from this step (the wizard sends the one cancel). */
  onCancel?: () => void
  cancelError?: string | null
  cancelling?: boolean
  /** The mode chosen when the step opens (Restore: replace, Q126 B). */
  initialMode?: 'replace'
}

/**
 * The lost-answer screen: the outcome read back with GET (B8R-16), else the
 * stored places; Open Team when a workspace is named.
 */
/** Shown with Add as new for a file that holds nothing Add as new takes. */
export const ONLY_BUILT_IN_MEMORY_TEXT =
  "Add as new can't import this file: it holds only memories of built-in agents. Choose Replace or Merge to add them."

/** Shown when the plan for this install holds no item and another mode is no help. */
export const NOTHING_TO_IMPORT_TEXT =
  'Nothing in this file can be imported this way. The lines above say what is left out and why.'

/**
 * A file whose every part belongs to an owner that is not in the file. Only the
 * memories of built-in agents may travel without their owner, and Add as new
 * leaves those out, so that mode would add nothing.
 */
function holdsOnlyBuiltInMemory(preview: PackageImportPreview): boolean {
  const elements = preview.manifest.elements
  const refs = new Set(elements.map((el) => el.ref))
  return elements.length > 0 && elements.every((el) => el.owner !== undefined && !refs.has(el.owner))
}

function UnknownOutcome({
  stagingId,
  record,
  workspaceId,
  workspaceName,
  openTeam,
  onApplied,
  onStartOver,
}: {
  stagingId: string
  record: ReturnType<typeof readImportRecord>
  workspaceId: string
  workspaceName: string
  openTeam: (workspaceId: string) => void
  onApplied: (result: PackageImportResult, workspaceName: string) => void
  onStartOver: () => void
}) {
  const teamId = record?.workspace_id ?? (workspaceId || undefined)
  const teamName = record?.workspace_name ?? workspaceName
  return (
    <ImportApplyReadback
      stagingId={stagingId}
      places={record?.places}
      onOpenTeam={teamId ? () => openTeam(teamId) : undefined}
      onResult={(result) => onApplied(result, teamName)}
      onStartOver={onStartOver}
    />
  )
}

/** Refused before any write because the plan changed or must be made again (GBR2-09). */
const PLAN_AGAIN_CODES: readonly string[] = [
  'plan_digest_mismatch',
  'plan_digest_required',
  'target_ambiguous',
  'target_not_allowed',
]

type Outcome =
  | { kind: 'refused'; text: string; tryAgain?: boolean }
  | { kind: 'rolled_back' }
  | { kind: 'rollback_incomplete' }
  | { kind: 'unknown'; serverText?: string; unknownCode?: boolean }

export function ImportConfirmStep({
  stagingId,
  preview,
  onApplied,
  onUndone,
  onBack,
  onToFile,
  onCancel,
  cancelError,
  cancelling,
  initialMode,
}: ImportConfirmStepProps) {
  const navigate = useNavigate()
  const openTeam = useOpenTeam()
  const queryClient = useQueryClient()
  // A committed import (its answer, or the read-back of a lost one) changes the
  // Export screen's catalog and agents list: they are refetched, not served
  // from the 30 s cache (CA ruling, #1094 line 290).
  const applied = (result: PackageImportResult, wsName: string) => {
    invalidateAfterPackageImportChange(queryClient)
    onApplied(result, wsName)
  }
  const [mode, setMode] = useState<ImportMode>(initialMode ?? 'new')
  // The person's per-item choices (target_choices), one per ref; a new mode drops them.
  const [decisions, setDecisions] = useState<Record<string, PackageImportDecision>>({})
  // Rows whose chosen target the latest plan no longer offers (announced).
  const [resetRefs, setResetRefs] = useState<string[]>([])
  const decisionList = useMemo(
    () => Object.values(decisions).sort((a, b) => a.ref.localeCompare(b.ref)),
    [decisions],
  )
  // The plan for the chosen mode and choices: the upload's own preview for Add
  // as new, a re-plan for Replace and Merge; every choice replans (B8R-25), and
  // an answer for older choices is never shown (the query key holds them).
  const planQuery = useQuery({
    queryKey: ['package-import-plan', stagingId, mode, decisionList],
    queryFn: () =>
      replanPackageImport(stagingId, decisionList.length > 0 ? { mode, decisions: decisionList } : { mode }),
    initialData: mode === 'new' ? preview : undefined,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  })
  const plan = planQuery.data

  // A chosen target the new plan no longer offers: its picker is reset and the
  // change is announced (B8R-25a, base Part 3).
  // Only the answer for the current choices is read (the key holds them).
  const planFetching = planQuery.isFetching
  useEffect(() => {
    if (!plan || planFetching || mode === 'new') return
    const stale = staleDecisionRefs(decisions, plan.items)
    if (stale.length === 0) return
    setDecisions((current) => {
      const next = { ...current }
      for (const ref of stale) delete next[ref]
      return next
    })
    setResetRefs(stale)
  }, [plan, planFetching, decisions, mode])
  const workspacesQuery = useQuery(activeWorkspacesQueryOptions)
  const workspaces = useMemo(() => workspacesQuery.data ?? [], [workspacesQuery.data])
  const [chosen, setChosen] = useState<string | null>(null)
  const [outcome, setOutcome] = useState<Outcome | null>(null)

  // Pre-chosen: the workspace the tab record names, else the default one.
  const preChosen = useMemo(() => {
    const recorded = readImportRecord()
    if (recorded?.staging_id === stagingId && recorded.workspace_id && workspaces.some((w) => w.id === recorded.workspace_id)) {
      return recorded.workspace_id
    }
    return workspaces.find((w) => w.is_default)?.id ?? ''
  }, [workspaces, stagingId])
  const workspaceId = chosen !== null && workspaces.some((w) => w.id === chosen) ? chosen : preChosen
  const workspaceName = workspaces.find((w) => w.id === workspaceId)?.name ?? ''

  // The server says whether anything of this plan needs a workspace chosen
  // here. Its "no" counts for every file; without an answer (an older build)
  // a workspace is asked for as before.
  const onlyBuiltInMemory = holdsOnlyBuiltInMemory(preview)
  const noWorkspace = plan?.needs_target_workspace === false

  function goToFile(notice?: string) {
    onToFile?.(notice)
    void navigate({ to: EXPORT_IMPORT_PATH, search: { wizard: 'import', step: 'file' } })
  }

  const apply = useMutation({
    mutationFn: ({ wsId }: { wsId: string; wsName: string }) =>
      applyPackageImport(stagingId, {
          mode,
          ...(wsId ? { workspace_id: wsId } : {}),
          ...(plan?.plan_digest ? { plan_digest: plan.plan_digest } : {}),
          ...(decisionList.length > 0 ? { decisions: decisionList } : {}),
      }),
    retry: false,
    onMutate: ({ wsId, wsName }) => {
      setOutcome(null)
      // Written before the request leaves (spec "Per-tab import record"), with
      // the places to check if the answer is lost (base Part 3, GB-14).
      const places = outcomeUnknownPlaces(toPlaceRows(plan?.items), wsName)
      writeImportRecord({
        staging_id: stagingId,
        phase: 'apply_sent',
        workspace_id: wsId || undefined,
        workspace_name: wsName,
        ...(places.length > 0 ? { places } : {}),
      })
    },
    onSuccess: (result, { wsName }) => applied(result, wsName),
    onError: (err) => {
      const kind = classifyApplyOutcome(err)
      if (kind === 'cleanup_pending') {
        clearImportRecord()
        setOutcome({ kind: 'rollback_incomplete' })
        return
      }
      if (kind === 'unknown') {
        setOutcome({
          kind: 'unknown',
          serverText: packageServerErrorText(err, 'import'),
          unknownCode: hasUnknownPackageCode(err),
        })
        return
      }
      const code = isApiError(err) ? err.code : undefined
      if (code === 'staging_not_found') {
        clearImportRecord()
        goToFile(packageErrorText.staging_not_found)
        return
      }
      if (code === 'import_rolled_back' || code === 'target_changed') {
        clearImportRecord()
        if (onUndone) {
          onUndone(packageUndoneDetails(err))
          return
        }
        setOutcome({ kind: 'rolled_back' })
        return
      }
      // The upload is still usable: back to previewed, Import again on purpose.
      updateImportRecord(stagingId, { phase: 'previewed' })
      if (isSessionRefusal(err)) {
        setOutcome({ kind: 'refused', text: PACKAGE_TEXT.sessionApply })
        void refreshSession()
        return
      }
      if (isApiError(err) && err.status === 413) {
        setOutcome({ kind: 'refused', text: PACKAGE_TEXT.applyTooLarge })
        return
      }
      if (code === 'workspace_not_found') void workspacesQuery.refetch()
      // The plan changed or must be made again: a fresh plan, never a resend.
      if (code !== undefined && PLAN_AGAIN_CODES.includes(code)) void planQuery.refetch()
      setOutcome({
        kind: 'refused',
        text: packageErrorMessage(err, 'import'),
        tryAgain: code === 'import_in_progress',
      })
    },
  })

  // The one Import: never sent while one is in flight, nor again once the tab
  // record says Import was sent for this upload (its outcome is unknown).
  function sendImport() {
    if (apply.isPending) return
    const record = readImportRecord()
    if (record?.staging_id === stagingId && record.phase === 'apply_sent') {
      setOutcome({ kind: 'unknown' })
      return
    }
    apply.mutate(noWorkspace ? { wsId: '', wsName: '' } : { wsId: workspaceId, wsName: workspaceName })
  }

  function chooseMode(next: ImportMode) {
    if (next === mode) return
    setOutcome(null)
    setDecisions({})
    setResetRefs([])
    setMode(next)
  }

  function chooseTarget(row: NonNullable<PackageImportPreview['items']>[number], value: string) {
    if (mode === 'new') return
    setOutcome(null)
    setResetRefs((refs) => refs.filter((ref) => ref !== row.ref))
    setDecisions((current) => ({ ...current, [row.ref]: decisionFor(row, value, mode) }))
  }

  function chooseWorkspace(id: string) {
    setChosen(id)
    const name = workspaces.find((w) => w.id === id)?.name
    updateImportRecord(stagingId, { workspace_id: id || undefined, workspace_name: name })
  }

  if (outcome?.kind === 'unknown') {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <StepHeading>Confirm</StepHeading>
        <InlineError text={outcome.serverText} />
        {outcome.unknownCode && outcome.serverText && (
          <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
            {PACKAGE_TEXT.importMayHaveFinished}
          </p>
        )}
        <UnknownOutcome
          stagingId={stagingId}
          record={readImportRecord()}
          workspaceId={workspaceId}
          workspaceName={workspaceName}
          openTeam={openTeam}
          onApplied={applied}
          onStartOver={() => {
            clearImportRecord()
            goToFile()
          }}
        />
      </section>
    )
  }

  if (outcome?.kind === 'rolled_back' || outcome?.kind === 'rollback_incomplete') {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <StepHeading>Confirm</StepHeading>
        <Callout variant="error">
          <CalloutDescription>
            {outcome.kind === 'rolled_back'
              ? packageErrorText.import_rolled_back
              : packageErrorText.import_rollback_incomplete}
          </CalloutDescription>
        </Callout>
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button onClick={() => goToFile()}>Start over</Button>
        </div>
      </section>
    )
  }

  const willAdd = preview.will_add
  const several = willAdd.length > 1
  const busy = apply.isPending || !!cancelling
  const checking = planQuery.isFetching
  // A file the import can't take is named here; Retry would not help.
  const fileRefused = planQuery.isError && isNamedFileRefusal(planQuery.error)
  const items = plan?.items && plan.items.length > 0 ? plan.items : undefined
  // Owned parts (memory, knowledge, work files) have no settings or instructions to overwrite.
  const changing = (plan?.items ?? []).filter(
    (row) => row.owner === undefined && (row.action === 'replace' || row.action === 'merge'),
  ).length
  const nothingAsNew = mode === 'new' && onlyBuiltInMemory
  // Replace or Merge would not add the memory of an agent that isn't here either.
  const noModeHelps =
    nothingAsNew && !!plan && plan.warnings.length > 0 && plan.warnings.every((w) => w.code === 'builtin_memory_agent_missing')
  // A plan without a single item imports nothing; its warnings say what is
  // left out and why, so they show without rows too.
  const nothingPlanned = mode !== 'new' && planQuery.isSuccess && !items
  // An answer without items (an older build) keeps the landed agents-only lines for Add as new.
  const legacy = mode === 'new' && !items
  // Rows with several matches wait for the person's choice before Import.
  const choiceRows = mode !== 'new' && planQuery.isSuccess ? rowsWithChoices(plan?.items) : []
  const undecided = choiceRows.some((row) => !decisions[row.ref])
  // Wireframe v2.6 "Confirmation" (security review condition 3): in Replace, one
  // sentence and the button name the mode, the items and the overwrites together.
  const totals = mode === 'replace' && planQuery.isSuccess ? replaceTotals(plan?.items ?? []) : undefined
  const replaceSentence = totals ? replaceConfirmSentence(totals) : ''
  const importLabel = totals ? replaceButtonLabel(totals) : 'Import'

  return (
    <section className="flex flex-col gap-[var(--space-3)]">
      <StepHeading>Confirm</StepHeading>
      <ModeChoice value={mode} onChange={chooseMode} disabled={busy} />
      <InlineError text={fileRefused ? packageErrorMessage(planQuery.error, 'import') : null} />
      {planQuery.isError && !fileRefused && (
        <QueryErrorState
          layout="fill"
          message="The preview for this choice could not be loaded."
          onRetry={() => void planQuery.refetch()}
        />
      )}
      {plan && (items || ((nothingPlanned || nothingAsNew) && plan.warnings.length > 0)) && (
        <ItemRows
          status="ready"
          tense="planned"
          rows={toItemRows(items, 'planned')}
          warnings={toItemMessages(plan.warnings)}
          skipped={toSkippedData(plan.skipped_elements)}
        />
      )}
      <TargetPicker rows={choiceRows} decisions={decisions} resetRefs={resetRefs} onChoose={chooseTarget} disabled={busy} />
      {mode !== 'new' && planQuery.isSuccess && changing > 0 && (
        <Callout variant="warning">
          <CalloutDescription>{overwriteWarningText(changing)}</CalloutDescription>
        </Callout>
      )}
      {mode === 'replace' && planQuery.isSuccess && items && <OverwriteWarnings rows={items} />}
      {legacy && willAdd.length === 1 && (
        <p className="text-[length:var(--type-body-compact-size)] font-semibold text-[var(--color-secondary)]">
          {willAdd[0].proposed_name}
        </p>
      )}
      {legacy && several && (
        <ul className="flex list-disc flex-col gap-[var(--space-1)] pl-[var(--space-4)] text-[length:var(--type-body-compact-size)] font-semibold text-[var(--color-secondary)]">
          {willAdd.map((item) => (
            <li key={item.source_id}>{item.proposed_name}</li>
          ))}
        </ul>
      )}
      {mode === 'new' && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
          Added as new. Existing agents are never changed.
        </p>
      )}
      <SeveralAgentsNotice count={willAdd.length} />

      {!noWorkspace && workspacesQuery.isPending && (
        <div className="flex items-center gap-[var(--space-2)]">
          <Spinner decorative />
          <BusyNotice>Loading workspaces…</BusyNotice>
        </div>
      )}
      {!noWorkspace && workspacesQuery.isError && (
        <QueryErrorState
          layout="fill"
          message="The workspace list could not be loaded."
          onRetry={() => void workspacesQuery.refetch()}
        />
      )}
      {!noWorkspace && workspacesQuery.isSuccess && workspaces.length === 0 && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">Create a workspace first.</p>
      )}
      {!noWorkspace && workspacesQuery.isSuccess && workspaces.length > 0 && (
        <div className="flex flex-col gap-[var(--space-1)]">
          <Label htmlFor="import-workspace">Workspace</Label>
          <Select value={workspaceId} onValueChange={chooseWorkspace} disabled={busy}>
            <SelectTrigger id="import-workspace">
              <SelectValue placeholder="Choose a workspace" />
            </SelectTrigger>
            <SelectContent>
              {workspaces.map((w) => (
                <SelectItem key={w.id} value={w.id}>
                  {w.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {nothingAsNew && !noModeHelps && (
        <Callout variant="warning">
          <CalloutDescription>{ONLY_BUILT_IN_MEMORY_TEXT}</CalloutDescription>
        </Callout>
      )}
      {(nothingPlanned || noModeHelps) && (
        <Callout variant="warning">
          <CalloutDescription>{NOTHING_TO_IMPORT_TEXT}</CalloutDescription>
        </Callout>
      )}
      <InlineError text={outcome?.kind === 'refused' ? outcome.text : null} />
      {cancelError && (
        <Callout variant="warning">
          <CalloutDescription>{cancelError}</CalloutDescription>
        </Callout>
      )}
      {several && (
        <Callout variant="warning">
          <CalloutDescription>{PACKAGE_TEXT.lossWarning}</CalloutDescription>
        </Callout>
      )}
      {apply.isPending && <BusyNotice>{several ? `Importing ${willAdd.length} agents…` : 'Importing…'}</BusyNotice>}

      {replaceSentence && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">{replaceSentence}</p>
      )}
      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button variant="outline" disabled={busy} onClick={onBack}>
          Back
        </Button>
        {onCancel && (
          <Button variant="outline" disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
        )}
        {(noWorkspace || (workspacesQuery.isSuccess && workspaces.length > 0)) && !planQuery.isError && (
          <Button
            disabled={(!workspaceId && !noWorkspace) || busy || checking || !planQuery.isSuccess || undecided || nothingAsNew || nothingPlanned}
            onClick={sendImport}
          >
            {checking ? 'Checking…' : outcome?.kind === 'refused' && outcome.tryAgain ? 'Try again' : importLabel}
          </Button>
        )}
      </div>
    </section>
  )
}
