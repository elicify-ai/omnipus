// ExportDownloadStep — the export's last screen (#1094, spec-base Part 3
// "Download step", BASE-24, K27; wireframe v2 screen 3; FE1's plan D1 = A).
//
// The pick screen has already made the plan (createPackageExportPlan with the
// person's choice). This step reads that plan once to show its file name, its
// size estimate, included agents and workspaces, and what is left out, then offers a plain link to
// GET /packages/export/plan/{plan_id}/file that opens in a new tab: no
// `download` attribute, no scripted fetch, no copy of the file in the page.
// The server streams the file and answers 409 plan_stale before any byte when
// the plan is unknown, expired or changed. A plan that is gone, stale or past
// its expiry time leads back to the pick screen through onStale (the parent
// keeps the ticks and shows the stale notice). The Change choice buttons (the
// ready page's and the read-error page's) go back through onChangeChoice
// instead (#2257): a press is the person's own way back, never a stale
// detection — on the read-error page the plan was not confirmed good at all —
// so the parent keeps the ticks and shows no notice.
import { useEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isApiError } from '@/lib/api'
import type { PackageExportPlan } from '@/lib/api/generated/openapi-types'
import { exportPlanFileUrl, getPackageExportPlan, packageErrorMessage } from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Spinner } from '@/components/ui/spinner'
import { BusyNotice, StepHeading } from './shared'
import { sizeText } from './importErrors'

/** The server's notice that saved notes are in the file as written; present only when the file holds memory. */
const MEMORY_COPIED = 'memory_copied'

const bodyText = 'text-[length:var(--type-body-compact-size)]'

interface ExportDownloadStepProps { // not-wire-format: React props
  /** The plan the pick screen made with createPackageExportPlan. */
  planId: string
  /** Back to the pick screen because the plan is stale, expired or gone (#2257: the parent shows the stale notice on this path only). */
  onStale: () => void
  /** Back to the pick screen because the person pressed Change choice (#2257): a press is the person's own way back, never a stale detection, so the parent keeps the choice and shows no notice. */
  onChangeChoice: () => void
  onExportAnother: () => void
  onDone: () => void
}

/** The plan can no longer be downloaded: the server no longer holds it (404) or says it is stale (409). */
function isPlanUnusable(err: unknown): boolean {
  return isApiError(err) && (err.status === 404 || err.code === 'plan_stale')
}

/** True when the plan's own expiry time has passed on this clock. */
function planExpired(plan: PackageExportPlan): boolean {
  const expires = Date.parse(plan.expires_at)
  return Number.isNaN(expires) || Date.now() >= expires
}

/** Names from the held plan, not from the catalog or the left-out list. */
function IncludedNames({ items }: { items: PackageExportPlan['items'] }) {
  const included = items?.filter((item) => item.kind === 'agent' || item.kind === 'workspace')
  if (!included?.length) return null
  return (
    <section
      aria-labelledby="export-included-heading"
      className="flex flex-col gap-[var(--space-2)] rounded-md border border-[var(--color-border)] p-[var(--space-4)]"
    >
      <h3 id="export-included-heading" className={`${bodyText} font-medium text-[var(--color-secondary)]`}>
        In the file
      </h3>
      <ul aria-label="Included agents and workspaces" className={`flex list-disc flex-col gap-[var(--space-1)] pl-[var(--space-4)] ${bodyText}`}>
        {included.map((item) => <li key={item.ref}>{item.name}</li>)}
      </ul>
    </section>
  )
}

/** "Left out of the file": the server's own messages, in its order, with the names concerned. */
function LeftOutBox({ rows }: { rows: PackageExportPlan['left_out'] }) {
  if (rows.length === 0) return null
  return (
    <section
      aria-labelledby="export-left-out-heading"
      className="flex flex-col gap-[var(--space-2)] rounded-md border border-[var(--color-border)] p-[var(--space-4)]"
    >
      <h3 id="export-left-out-heading" className={`${bodyText} font-medium text-[var(--color-secondary)]`}>
        Left out of the file
      </h3>
      <ul className="flex list-disc flex-col gap-[var(--space-2)] pl-[var(--space-4)]">
        {rows.map((row, index) => (
          <li key={`${row.type}-${row.reason}-${row.ref ?? row.source_id ?? ''}-${index}`} data-testid="left-out-row" className={bodyText}>
            <span>{row.message}</span>
            {row.items && row.items.length > 0 && (
              <ul className="mt-[var(--space-1)] flex flex-wrap gap-[var(--space-2)]">
                {row.items.map((item) => (
                  <li key={item} className="text-[var(--color-muted)]">
                    {item}
                  </li>
                ))}
              </ul>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

export function ExportDownloadStep({ planId, onStale, onChangeChoice, onExportAnother, onDone }: ExportDownloadStepProps) {
  const query = useQuery({
    queryKey: ['package-export-plan', planId],
    queryFn: () => getPackageExportPlan(planId),
    retry: false,
    refetchOnWindowFocus: false,
  })

  const plan = query.data
  const unusable = (query.isError && isPlanUnusable(query.error)) || (plan !== undefined && planExpired(plan))
  // onStale once per plan, never on every render.
  const leftFor = useRef<string | null>(null)
  useEffect(() => {
    if (unusable && leftFor.current !== planId) {
      leftFor.current = planId
      onStale()
    }
  }, [unusable, planId, onStale])

  if (unusable) return null

  if (query.isPending) {
    return (
      <section className="flex flex-col gap-[var(--space-2)] rounded-md border border-[var(--color-border)] p-[var(--space-4)]">
        <div role="status" className="flex items-center gap-[var(--space-2)]">
          <Spinner decorative />
          <BusyNotice>Preparing your file…</BusyNotice>
        </div>
        <p className={`${bodyText} text-[var(--color-muted)]`}>
          A large file can take a few minutes before your browser shows the download.
        </p>
      </section>
    )
  }

  if (query.isError) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <QueryErrorState
          layout="fill"
          message={packageErrorMessage(query.error, 'export', 'read')}
          onRetry={() => void query.refetch()}
          testId="export-download-error"
        />
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button variant="outline" onClick={onChangeChoice}>
            Change choice
          </Button>
        </div>
      </section>
    )
  }

  // Neither pending nor failed: the query holds the plan.
  if (plan === undefined) return null
  const size = plan.size_estimate_bytes
  const memoryNotice = plan.disclosures.find((d) => d.code === MEMORY_COPIED)?.message
  return (
    <section className="flex flex-col gap-[var(--space-4)]">
      <div className="flex flex-col gap-[var(--space-1)]">
        <StepHeading>Your file is ready</StepHeading>
        <p className={`${bodyText} text-[var(--color-muted)]`}>
          {typeof size === 'number' ? `${plan.file_name} · about ${sizeText(size)}` : plan.file_name}
        </p>
      </div>
      {memoryNotice && (
        <Callout variant="warning">
          <CalloutDescription>{memoryNotice}</CalloutDescription>
        </Callout>
      )}
      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button asChild>
          <a href={exportPlanFileUrl(planId)} target="_blank" rel="noopener noreferrer">
            Download file
          </a>
        </Button>
        <Button variant="outline" onClick={onChangeChoice}>
          Change choice
        </Button>
      </div>
      <IncludedNames items={plan.items} />
      <LeftOutBox rows={plan.left_out} />
      <p className={`${bodyText} text-[var(--color-muted)]`}>
        If nothing appears in your browser's download list after a few minutes, press Download file again.
      </p>
      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button variant="ghost" onClick={onExportAnother}>
          Export another
        </Button>
        <Button variant="ghost" onClick={onDone}>
          Done
        </Button>
      </div>
    </section>
  )
}
