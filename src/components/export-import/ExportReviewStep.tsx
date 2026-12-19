// ExportReviewStep — the server's review of the chosen agents (spec "Export ·
// Review", B2A-02): per agent its name and kind, the files with plain labels
// and sizes and the agent's size; with several agents also each agent's own
// left-out rows and secrets, then the rows that concern every agent; the
// free-text notice and the fixed "Never included" statement. The browser computes none of it (spec: the review is
// authoritative). A reload re-reads the review by its ID; a review the server
// no longer holds sends the person back to Choose with the expired notice.
import { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isApiError } from '@/lib/api-error'
import { getPackageExportPlan, PACKAGE_TEXT, type PackageExportPlan } from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { Spinner } from '@/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { BusyNotice, formatBytes, StepHeading } from './shared'

const FILE_LABELS: Record<string, string> = {
  'agent.json': 'Settings',
  'SOUL.md': 'Prompt',
  'AGENT.md': 'Instructions',
}

// Paths are full bundle paths (omnipus/agents/<id>/SOUL.md); the label is
// read from the file name, the path column keeps the full path.
function fileLabel(path: string): string {
  const base = path.slice(path.lastIndexOf('/') + 1)
  return FILE_LABELS[base] ?? path
}

const KIND_LABELS: Record<PackageExportPlan['elements'][number]['kind'], string> = {
  main: 'Main',
  worker: 'Worker',
  external_worker: 'External worker',
}

export const NEVER_INCLUDED =
  "Never included: passwords, API keys and tokens stored in Omnipus, provider keys, channel tokens, this install's settings file, and an external worker's program path, environment values and extra arguments."

/** A plan read the server answered 404: the review is no longer held. */
export function isPlanGone(err: unknown): boolean {
  return isApiError(err) && err.status === 404
}

/** True when the review's own expiry time has passed on this clock. */
export function planExpired(plan: PackageExportPlan): boolean {
  const expires = Date.parse(plan.expires_at)
  return Number.isNaN(expires) || Date.now() >= expires
}

interface ExportReviewStepProps {
  planId: string
  /** The agents chosen on Choose, in chosen order; handed back by Back when the review could not be read. */
  chosenIds?: string[]
  onBack: (agentIds?: string[]) => void
  onDownload: () => void
  onExpired: () => void
}

const sectionTitle = 'text-[length:var(--type-label-size)] font-semibold text-[var(--color-secondary)]'
const bodyText = 'text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]'

function FileTable({ files }: { files: PackageExportPlan['elements'][number]['files'] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Part</TableHead>
          <TableHead>File</TableHead>
          <TableHead>Size</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {files.map((file) => (
          <TableRow key={file.path}>
            <TableCell>{fileLabel(file.path)}</TableCell>
            <TableCell>
              <code className="font-mono text-[length:var(--type-code-size)]">{file.path}</code>
            </TableCell>
            <TableCell>{formatBytes(file.size)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** Left-out rows: the server's own messages, in its order, with the names concerned. */
function LeftOutList({ rows }: { rows: PackageExportPlan['left_out'] }) {
  if (rows.length === 0) return null
  return (
    <ul className="flex list-disc flex-col gap-[var(--space-2)] pl-[var(--space-4)]">
      {rows.map((row) => (
        <li key={`${row.type}-${row.reason}-${row.source_id ?? ''}`} className={bodyText}>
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
  )
}

/** Secrets to enter again after import (names only, never values). */
function SecretRows({ secrets }: { secrets: PackageExportPlan['needs_secrets'] }) {
  if (secrets.length === 0) return null
  return (
    <ul className="flex list-disc flex-col gap-[var(--space-1)] pl-[var(--space-4)]">
      {secrets.map((secret) => (
        <li key={`${secret.name}-${secret.used_by}`} className={bodyText}>
          <code className="font-mono text-[length:var(--type-code-size)]">{secret.name}</code>
          <span className="text-[var(--color-muted)]">{` · ${secret.used_by}`}</span>
        </li>
      ))}
    </ul>
  )
}

export function ExportReviewStep({ planId, chosenIds, onBack, onDownload, onExpired }: ExportReviewStepProps) {
  // Never retried: a 404 is the answer (the review is gone), and a network
  // failure gets an explicit Retry.
  const planQuery = useQuery({
    queryKey: ['packages', 'exportPlan', planId],
    queryFn: () => getPackageExportPlan(planId),
    retry: false,
    gcTime: 0,
  })

  const gone = planQuery.isError && isPlanGone(planQuery.error)
  useEffect(() => {
    if (gone) onExpired()
    // onExpired is a fresh closure each render; the 404 is acted on once.
  }, [gone])

  if (planQuery.isPending || gone) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <StepHeading>Review</StepHeading>
        <div className="flex items-center gap-[var(--space-2)]">
          <Spinner decorative />
          <BusyNotice>Preparing the review…</BusyNotice>
        </div>
      </section>
    )
  }

  if (planQuery.isError) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        <StepHeading>Review</StepHeading>
        <Callout variant="error">
          <CalloutDescription>{PACKAGE_TEXT.readFailed}</CalloutDescription>
        </Callout>
        <div className="flex flex-wrap gap-[var(--space-2)]">
          <Button variant="outline" onClick={() => onBack(chosenIds)}>
            Back
          </Button>
          <Button onClick={() => void planQuery.refetch()}>Retry</Button>
        </div>
      </section>
    )
  }

  const plan = planQuery.data
  const several = plan.elements.length > 1
  // One agent keeps the B1 layout (every left-out row and secret in the
  // bundle-wide lists); several agents get one section each with the rows
  // that name it (left_out[].source_id, needs_secrets[].used_by), and the
  // bundle-wide lists keep only the rows that name no agent (B2A-02).
  const agentIds = new Set(plan.elements.map((e) => e.source_id))
  const bundleLeftOut = several ? plan.left_out.filter((row) => !row.source_id || !agentIds.has(row.source_id)) : plan.left_out
  const bundleSecrets = several ? plan.needs_secrets.filter((secret) => !agentIds.has(secret.used_by)) : plan.needs_secrets

  return (
    <section className="flex flex-col gap-[var(--space-4)]">
      <StepHeading>Review</StepHeading>

      {plan.elements.map((element) => (
        <div key={element.source_id} className="flex flex-col gap-[var(--space-2)]">
          {several ? (
            <div className="flex flex-wrap items-baseline gap-x-[var(--space-2)]">
              <h3 className={sectionTitle}>{element.name}</h3>
              <span className="text-[length:var(--type-label-size)] text-[var(--color-muted)]">{`· ${KIND_LABELS[element.kind]}`}</span>
            </div>
          ) : (
            <p className={bodyText}>
              <span className="font-semibold">{element.name}</span>
              {' · '}
              <span className="text-[var(--color-muted)]">{KIND_LABELS[element.kind]}</span>
            </p>
          )}
          {!several && <h3 className={sectionTitle}>What goes into the bundle</h3>}
          <FileTable files={element.files} />
          <p className={bodyText}>{`About ${formatBytes(element.bytes)}`}</p>
          {several && (
            <LeftOutList rows={plan.left_out.filter((row) => row.source_id === element.source_id)} />
          )}
          {several && (
            <SecretRows secrets={plan.needs_secrets.filter((secret) => secret.used_by === element.source_id)} />
          )}
        </div>
      ))}

      {bundleLeftOut.length > 0 && (
        <div className="flex flex-col gap-[var(--space-2)]">
          <h3 className={sectionTitle}>{several ? 'Left out for every agent' : 'Left out'}</h3>
          <LeftOutList rows={bundleLeftOut} />
        </div>
      )}

      {bundleSecrets.length > 0 && (
        <div className="flex flex-col gap-[var(--space-2)]">
          <h3 className={sectionTitle}>Enter again after import</h3>
          <SecretRows secrets={bundleSecrets} />
        </div>
      )}

      {plan.disclosures.map((disclosure) => (
        <Callout key={disclosure.code} variant="warning">
          <CalloutDescription>{disclosure.message}</CalloutDescription>
        </Callout>
      ))}

      <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{NEVER_INCLUDED}</p>

      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button variant="outline" onClick={() => onBack(plan.elements.map((e) => e.source_id))}>
          Back
        </Button>
        <Button onClick={() => (planExpired(plan) ? onExpired() : onDownload())}>Download</Button>
      </div>
    </section>
  )
}
