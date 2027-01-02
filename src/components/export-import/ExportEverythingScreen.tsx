// ExportEverythingScreen — the "Back up everything" overview (#1094, spec
// export-memory-and-full-backup FR-10 to FR-12; picture v2.7 27a).
//
// No Chosen list: one line says what goes into the file, and the three parts
// (memory, knowledge, work files) can each be left out with the X and brought
// back with Add back, the pattern of ExportChosenScreen. What cannot go along
// is named with its reason before Export.
//
// The rules live in exportEverything.ts and exportSelection.ts; this file only draws them.
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { X } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { createPackageExportPlan, getPackageCatalog, type PackageCatalog } from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { IconButton } from '@/components/ui/icon-button'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { BusyNotice, InlineError, StepHeading } from './shared'
import { LeftOutRow, TypeIcon, caption, exportRefusalText, muted, removeButton, row, rowText } from './ExportChosenScreen'
import { EXPORT_PICK_TEXT } from './ExportPickScreen'
import { fileCount } from './exportChosen'
import { addBackType, builtInMemoriesGoAlong, countOf, everythingParts, leaveOutType, notIncluded, onNewList, type EverythingPart } from './exportEverything'
import { canExport, startSelection, toRequest, type ExportSelection, type IncludeType } from './exportSelection'

const counted = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** "3 workspaces, 43 agents and 1 skill"; a count of 0 is left out. */
function listed(parts: ReadonlyArray<readonly [number, string, string]>): string {
  const words = parts.filter(([n]) => n > 0).map(([n, one, many]) => counted(n, one, many))
  if (words.length < 2) return words.join('')
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`
}

const PART_NAMES: Record<IncludeType, string> = {
  memory: 'Agent and shared memory',
  knowledge: 'Knowledge',
  files: 'Work files',
}

export const EXPORT_EVERYTHING_TEXT = {
  heading: 'Export',
  intro: 'Back up everything into one file.',
  title: 'Everything',
  summary: (items: number, kinds: string, withParts: boolean) =>
    kinds === ''
      ? `Everything of your own: ${counted(items, 'item', 'items')}, in the parts below.`
      : `Everything of your own: ${counted(items, 'item', 'items')}. That is ${kinds}${withParts ? ', with the parts below' : ''}.`,
  parts: PART_NAMES,
  partsLabel: 'Parts of the backup',
  /** Whose memory or work files: "of 4 agents and 2 workspaces". */
  owners: (agents: number, workspaces: number) =>
    `of ${listed([[agents, 'agent', 'agents'], [workspaces, 'workspace', 'workspaces']])}`,
  knowledgeBases: (n: number) => counted(n, 'knowledge base', 'knowledge bases'),
  leaveOut: (part: string) => `Leave ${part} out of the backup`,
  addBackLabel: (part: string) => `Add back ${part}`,
  /** What cannot go along, with the server's reason. */
  notIncluded: (name: string, reason: string) => `Not in the backup: ${name}.${reason ? ` ${reason}` : ''}`,
  /** The second sentence only when their memories are in this backup. */
  builtIn: (memories: boolean) =>
    `Built-in agents are on every install and are not included.${memories ? ` Their memories go along with ${PART_NAMES.memory}.` : ''}`,
  exportButton: (n: number) => (n === 0 ? 'Export' : `Export ${counted(n, 'item', 'items')}`),
  pickInstead: 'Pick items instead',
} as const

export interface ExportEverythingScreenProps {
  /** A notice from Download (EXPORT_STALE_NOTICE). */
  notice?: string
  /** The choice the person made here before. */
  initialSelection?: ExportSelection
  onPlan: (planId: string, selection: ExportSelection) => void
  /** Opens the normal choice, with the choice made here so that it can be kept. */
  onPickItems: (selection: ExportSelection) => void
}

function partDetail(p: EverythingPart): string {
  return p.type === 'knowledge' ? EXPORT_EVERYTHING_TEXT.knowledgeBases(p.rows) : EXPORT_EVERYTHING_TEXT.owners(p.agents, p.workspaces)
}

export function ExportEverythingScreen({ notice, initialSelection, onPlan, onPickItems }: ExportEverythingScreenProps) {
  const catalogQuery = useQuery({ queryKey: ['packages', 'catalog'], queryFn: getPackageCatalog, retry: false })
  const catalog = catalogQuery.data
  // null until the person changes something: until then everything goes along.
  const [chosen, setChosen] = useState<ExportSelection | null>(initialSelection ?? null)

  const plan = useMutation({
    mutationFn: (selection: ExportSelection) => createPackageExportPlan(toRequest(catalog as PackageCatalog, selection)),
    retry: false,
    onSuccess: (result, selection) => onPlan(result.plan_id, selection),
  })

  const heading = (
    <>
      <StepHeading>{EXPORT_EVERYTHING_TEXT.heading}</StepHeading>
      <p className={rowText}>{EXPORT_EVERYTHING_TEXT.intro}</p>
    </>
  )

  if (catalogQuery.isPending) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        {heading}
        <p role="status" className={caption}>
          {EXPORT_PICK_TEXT.loading}
        </p>
      </section>
    )
  }
  if (catalogQuery.isError || !catalog) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        {heading}
        <QueryErrorState layout="fill" message={EXPORT_PICK_TEXT.loadFailed} onRetry={() => void catalogQuery.refetch()} />
      </section>
    )
  }

  const sel = onNewList(catalog, chosen ?? startSelection(catalog, { scope: 'everything' }).selection)
  const busy = plan.isPending
  const exportable = canExport(catalog, sel)
  const parts = everythingParts(catalog, sel)
  const kept = parts.filter((p) => p.inFile)
  const left = parts.filter((p) => !p.inFile)
  const total = fileCount(catalog, sel, 'filename')
  const kinds = listed([
    [countOf(catalog, sel, 'workspace'), 'workspace', 'workspaces'],
    [countOf(catalog, sel, 'agent'), 'agent', 'agents'],
    [countOf(catalog, sel, 'skill'), 'skill', 'skills'],
    [countOf(catalog, sel, 'connector'), 'MCP server', 'MCP servers'],
  ])

  function change(next: ExportSelection) {
    plan.reset()
    setChosen(next)
  }

  return (
    <section className="flex flex-col gap-[var(--space-4)]">
      {heading}
      {notice && (
        <Callout variant="warning">
          <CalloutDescription>{notice}</CalloutDescription>
        </Callout>
      )}
      <div className="flex flex-col gap-[var(--space-2)] rounded-[var(--radius-medium)] border border-[var(--color-border)] p-[var(--space-3)]">
        <h3 className={cn('m-0 border-b border-[var(--color-border)] pb-[var(--space-2)] font-semibold', rowText)}>
          {EXPORT_EVERYTHING_TEXT.title}
        </h3>
        <p className={cn('m-0', muted)}>
          {exportable ? EXPORT_EVERYTHING_TEXT.summary(total, kinds, kept.length > 0) : EXPORT_PICK_TEXT.nothingOwn}
        </p>
        {kept.length > 0 && (
          <ul className="m-0 flex flex-col p-0" aria-label={EXPORT_EVERYTHING_TEXT.partsLabel}>
            {kept.map((p) => (
              <li key={p.type} className={cn(row, 'list-none')}>
                <span className={cn('flex min-w-0 flex-1 flex-wrap items-center gap-x-[var(--space-2)]', rowText)}>
                  <TypeIcon kind={p.kind} />
                  <span>{EXPORT_EVERYTHING_TEXT.parts[p.type]}</span>{' '}
                  <span className={caption}>{partDetail(p)}</span>
                </span>
                <IconButton
                  size="sm"
                  className={removeButton}
                  aria-label={EXPORT_EVERYTHING_TEXT.leaveOut(EXPORT_EVERYTHING_TEXT.parts[p.type])}
                  disabled={busy}
                  onClick={() => change(leaveOutType(catalog, sel, p.type))}
                >
                  <X size={14} aria-hidden="true" />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
        <div aria-live="polite">
          {left.map((p) => (
            <LeftOutRow
              key={p.type}
              label={EXPORT_EVERYTHING_TEXT.parts[p.type]}
              addBackLabel={EXPORT_EVERYTHING_TEXT.addBackLabel(EXPORT_EVERYTHING_TEXT.parts[p.type])}
              busy={busy}
              onAddBack={() => change(addBackType(catalog, sel, p.type))}
            />
          ))}
        </div>
        {notIncluded(catalog, sel).map((m) => (
          <p key={m.ref} className={cn('m-0', muted)}>
            {EXPORT_EVERYTHING_TEXT.notIncluded(m.name, m.reason)}
          </p>
        ))}
        <p className={cn('m-0', muted)}>{EXPORT_EVERYTHING_TEXT.builtIn(builtInMemoriesGoAlong(catalog, sel))}</p>
      </div>
      <p className={cn('m-0', muted)}>{EXPORT_PICK_TEXT.keysNote}</p>
      <InlineError text={plan.isError ? exportRefusalText(catalog, plan.error) : null} />
      {busy && <BusyNotice>{EXPORT_PICK_TEXT.preparing}</BusyNotice>}
      <div className="flex flex-wrap items-center gap-[var(--space-2-5)]">
        <Button disabled={!exportable || busy} onClick={() => plan.mutate(sel)}>
          {EXPORT_EVERYTHING_TEXT.exportButton(total)}
        </Button>
        <Button variant="ghost" size="sm" disabled={busy} onClick={() => onPickItems(sel)}>
          {EXPORT_EVERYTHING_TEXT.pickInstead}
        </Button>
      </div>
    </section>
  )
}
