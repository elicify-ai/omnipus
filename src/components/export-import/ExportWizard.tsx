// ExportWizard — the export wizard shell (spec "Export · Choose agent",
// "Review", "Download"): the Stepper plus the current step.
//
// The step lives in the address (`wizard=export&step=…&plan_id=…`); see
// useAddressView for how the local view and the address stay together.
import type { ExportImportSearch } from '@/routes/_app/export-import'
import { EXPORT_STEPS, useAddressView, WizardStepper } from './shared'
import { EXPORT_EXPIRED_NOTICE } from './ExportChooseStep'
import { ExportChosenScreen } from './ExportChosenScreen'
import { ExportEverythingScreen } from './ExportEverythingScreen'
import { ExportFileCount } from './ExportFileCount'
import { EXPORT_STALE_NOTICE } from './ExportPickScreen'
import type { ExportSelection } from './exportSelection'
import { ExportReviewStep } from './ExportReviewStep'
import { ExportDownloadStep } from './ExportDownloadStep'

type ExportStep = 'choose' | 'review' | 'download'

interface ExportView {
  step: ExportStep
  planId?: string
  notice?: string
  /**
   * The agents chosen on Choose, in chosen order: carried through Review to
   * Download (the export posts all of them) and kept when going Back (spec
   * "Back navigation"). Not in the address: a reload re-reads the review.
   */
  chosenIds?: string[]
  /** Back up everything (the overview) instead of picking items; in the address as scope=everything. */
  everything?: boolean
  /** The picked items: kept for Download, for the way back on a stale plan (D1 = A) and while the overview is open. */
  selection?: ExportSelection
  /** The overview's choice (parts left out), kept the same way. */
  everythingSelection?: ExportSelection
}

function viewFromSearch(search: ExportImportSearch): ExportView {
  const step = search.step === 'review' || search.step === 'download' ? search.step : 'choose'
  const everything = search.scope === 'everything'
  // A Review or Download address without a review to read starts at Choose.
  if (step !== 'choose' && !search.plan_id) return { step: 'choose', everything }
  return { step, planId: search.plan_id, everything }
}

export function ExportWizard({ search }: { search: ExportImportSearch }) {
  const { view, go } = useAddressView(search, viewFromSearch)
  const preselect = search.preselect

  function goStep(next: ExportView, keepPreselect = true) {
    go(next, {
      wizard: 'export',
      step: next.step,
      scope: next.everything ? 'everything' : 'agents',
      ...(keepPreselect && preselect !== undefined ? { preselect } : {}),
      ...(next.planId ? { plan_id: next.planId } : {}),
    })
  }

  // The review is gone (expired, evicted, or the gateway restarted): back to
  // Choose with the notice; only a preselected agent stays ticked (through the address).
  function expired() {
    goStep({ step: 'choose', notice: EXPORT_EXPIRED_NOTICE })
  }

  // What stays while the person moves between the steps and the two choose screens.
  const choice = { everything: view.everything, selection: view.selection, everythingSelection: view.everythingSelection }
  // Show the actual picked count only when this wizard still holds the choice.
  const chosenRefs = view.everything ? undefined : view.selection?.roots

  const current = view.step === 'choose' ? 0 : view.step === 'review' ? 1 : 2

  return (
    <>
      <WizardStepper steps={EXPORT_STEPS} current={current} label="Export steps" />
      {view.step === 'choose' && view.everything && (
        <ExportEverythingScreen
          notice={view.notice}
          initialSelection={view.everythingSelection}
          onPlan={(planId, everythingSelection) => goStep({ ...choice, step: 'download', planId, everythingSelection })}
          onPickItems={(everythingSelection) => goStep({ ...choice, step: 'choose', everything: false, everythingSelection })}
        />
      )}
      {view.step === 'choose' && !view.everything && (
        <ExportChosenScreen
          preselect={preselect}
          notice={view.notice}
          initialSelection={view.selection}
          onPlan={(planId, selection) => goStep({ ...choice, step: 'download', planId, selection })}
          onBackupEverything={(selection) => goStep({ ...choice, step: 'choose', everything: true, selection })}
        />
      )}
      {view.step === 'review' && view.planId && (
        <ExportReviewStep
          planId={view.planId}
          chosenIds={view.chosenIds}
          onBack={(agentIds) => goStep({ step: 'choose', chosenIds: agentIds })}
          onDownload={() => goStep({ step: 'download', planId: view.planId, chosenIds: view.chosenIds })}
          onExpired={expired}
        />
      )}
      {view.step === 'download' && view.planId && (
        <ExportFileCount planId={view.planId} chosenRefs={chosenRefs} />
      )}
      {view.step === 'download' && view.planId && (
        <ExportDownloadStep
          planId={view.planId}
          // A stale or gone plan goes back to the screen it came from with the notice
          // and the same choice (D1 = A); after a reload only the notice remains.
          onStale={() => goStep({ ...choice, step: 'choose', notice: EXPORT_STALE_NOTICE })}
          // #2257: Change choice is the person's own way back (on the ready
          // page or the read-error page) — choice kept, no stale notice; only
          // a genuinely stale read may show it.
          onChangeChoice={() => goStep({ ...choice, step: 'choose' })}
          onExportAnother={() => goStep({ step: 'choose' }, false)}
          onDone={() => go({ step: 'choose' }, {})}
        />
      )}
    </>
  )
}
