// ExportChosenScreen — the export picker, version B (FE1, epic #1094 step 4;
// wireframe v2.6/v2.7 version B, founder 4 Dec 2026 Q1 A and Q2 A
// (decisions/2026-12-04-founder-export-wireframe-b-final.md); CA rulings 30,
// 54, 61, 62 and 68).
//
// The person adds items with "Add to export" (a search dialog over the
// catalog, filtered by kind) to a Chosen list. Each chosen item lists what
// comes with it; every row has a remove button (X); a removed part moves to
// "Left out" with "Add back"; the last removal can be undone. One export holds
// at most MAX_CHOSEN chosen items (ruling 68 (1)). Export asks the server for a
// plan (createPackageExportPlan with toRequest of the selection) and hands the
// plan and the selection up, as ExportPickScreen does.
//
// The rules live in exportChosen.ts and exportSelection.ts; this file only draws them.
import { useMemo, useState, type ReactNode } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { CaretDown, CaretRight, Plus, X } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { fetchAgents, type Agent } from '@/lib/api'
import { createPackageExportPlan, getPackageCatalog, packageErrorAgentId, packageErrorMessage, packageErrorText, type PackageCatalog } from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { IconButton } from '@/components/ui/icon-button'
import { Label } from '@/components/ui/label'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { SearchField } from '@/components/ui/search-field'
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control'
import { BusyNotice, InlineError, StepHeading } from './shared'
import { EXPORT_PICK_TEXT, showMoreText } from './ExportPickScreen'
import { canExport, startSelection, toRequest, type ExportSelection, type PreselectProblem } from './exportSelection'
import { isBuiltInAgent } from './ExportChooseStep'
import {
  MAX_CHOSEN,
  addBack,
  addChosen,
  blockedHits,
  chosenParts,
  leaveOut,
  removeChosen,
  roomLeft,
  searchHits,
  type ChosenPart,
  type SearchHit,
} from './exportChosen'
import { itemTypeIcon } from './itemTypeIcon'

export const EXPORT_CHOSEN_TEXT = {
  heading: 'Export',
  intro: 'Add what goes into one file.',
  chosen: (n: number) => `Chosen (${n})`,
  add: 'Add to export',
  emptyTitle: 'Nothing chosen yet',
  emptyHint: 'Press Add to export and search for an agent, skill, MCP server or workspace. What it needs comes with it.',
  listLabel: 'Chosen items',
  comesWith: 'Comes with it',
  full: `${MAX_CHOSEN} chosen, the most one export can hold. Remove some to add others, or use Back up everything to export it all.`,
  /** CA ruling 83 v3: the row's own "Comes with it" rows; no caption at 0. */
  comesCount: (n: number) => (n === 1 ? '1 comes with it' : `${n} come with it`),
  removed: (label: string) => `Removed ${label} from export.`,
  undo: 'Undo',
  leftOut: (label: string) => `Left out: ${label}`,
  addBack: 'Add back',
  /** Screen-reader name of each Add back button: names the part, so several Left out rows stay distinguishable. */
  addBackLabel: (part: string, owner: string) => `Add back ${part} of ${owner}`,
  /** Two offered items of one kind with the same name: the first eight ID characters tell them apart (FR-016). */
  nameWithId: (name: string, idPrefix: string) => `${name} (${idPrefix})`,
  removeItem: (name: string) => `Remove ${name} from export`,
  removePart: (part: string, owner: string) => `Remove ${part} of ${owner} from export`,
  partOf: (part: string, owner: string) => `${part} of ${owner}`,
  /** A row that cannot be exported, with the server's reason. */
  notInFile: (name: string, reason: string) => `Not in the file: ${name}.${reason ? ` ${reason}` : ''}`,
  /** The same in the search: the item cannot be added. */
  cannotAdd: (reason: string) => `Can't be exported.${reason ? ` ${reason}` : ''}`,
  show: (name: string) => `Show what comes with ${name}`,
  hide: (name: string) => `Hide what comes with ${name}`,
  pickOne: 'Add at least one item.',
  /** The total in the file is known only from the server plan (CA ruling 83 C-1), so the button names no number. */
  exportButton: 'Export',
  backupInstead: 'Back up everything instead',
  dialogDescription: 'Search by name. What an item needs comes with it.',
  kindLabel: 'Kind',
  matchesLabel: 'Matches',
  noMatchHint: 'Check the spelling, or search for part of a name.',
  matchCount: (shown: number, total: number) =>
    total > PAGE ? `Showing 1 to ${shown} of ${total} matches` : total === 1 ? '1 match' : `${total} matches`,
  selectAllMatches: (n: number) => `Select all ${n} matches`,
  alreadyChosen: 'Already chosen',
  comesWithItem: (name: string) => `Comes with ${name}`,
  tooMany: (chosen: number, room: number) =>
    `One export holds at most ${MAX_CHOSEN} chosen items. ${chosen === 1 ? '1 is' : `${chosen} are`} chosen, so you can add ${room} more. Select fewer, or use Back up everything to export it all.`,
  selected: (n: number, hidden: boolean) => `${n} selected${hidden ? ', including matches not shown yet' : ''}`,
  cancel: 'Cancel',
  addItems: (n: number) => (n === 1 ? 'Add 1 item' : `Add ${n} items`),
} as const

/** The Kind filter of the dialog (wireframe v2.6): catalog kind, label. */
const KINDS: ReadonlyArray<readonly [string, string]> = [
  ['all', 'All'],
  ['workspace', 'Workspaces'],
  ['agent', 'Agents'],
  ['skill', 'Skills'],
  ['connector', 'MCP servers'],
]

/** The dialog shows this many matches at a time, then Show more (CA ruling 68). */
const PAGE = 25

/** Kinds that are items in their own right; a part's row (memory, knowledge, work files) shows no kind word. */
const ROOT_KINDS: ReadonlySet<string> = new Set(['workspace', 'agent', 'skill', 'connector'])

export const muted = 'text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]'
export const caption = 'text-[length:var(--type-caption-size)] text-[var(--color-muted)]'
export const rowText = 'text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]'
export const row = 'flex min-h-[var(--target-touch-minimum)] items-center gap-[var(--space-2)]'
/** A row of the search list. The list is a scrolling column: without shrink-0 a row of two lines is squeezed and runs into the next one. */
const hitRowClass = cn(row, 'shrink-0 list-none px-[var(--space-1)]')
/** Around IconText: the icon at the top, the wrapping text beside it. */
const iconRow = 'flex min-w-0 flex-1 items-start gap-[var(--space-2)]'
/** The label of a switched-off box is faded by default; this one holds the reason, which must stay readable. */
const readableOff = 'peer-disabled:opacity-100'
export const removeButton = 'shrink-0 max-sm:h-[var(--target-touch-minimum)] max-sm:w-[var(--target-touch-minimum)]'

const noMatch = (query: string) => `Nothing matches “${query}”`

export interface ExportChosenScreenProps {
  /** The place the export was opened from: `<kind>:<id>` (Q4 B). */
  preselect?: string
  /** A notice from Download (EXPORT_STALE_NOTICE). */
  notice?: string
  /** The choice the person made before Download sent them back. */
  initialSelection?: ExportSelection
  onPlan: (planId: string, selection: ExportSelection) => void
  /** Opens Back up everything, with the choice made here so that it can be kept; the button is not shown without it. */
  onBackupEverything?: (selection: ExportSelection) => void
}

/** The kind's word as a caption ("Agent", "MCP server"), from the catalog. */
function kindWord(catalog: PackageCatalog, kind: string): string {
  const one = catalog.kinds.find((k) => k.kind === kind)?.label_one ?? kind
  return one.charAt(0).toUpperCase() + one.slice(1)
}

/**
 * The notice for a preselect that cannot be used (CA rulings 193 and 194).
 * Null while the agents list that decides an absent agent is still loading.
 */
function preselectNotice(problem: PreselectProblem | undefined, agents: Agent[] | undefined, agentsFailed: boolean): string | null {
  if (problem?.kind === 'refused') return problem.reason ?? EXPORT_PICK_TEXT.preselectGone
  if (problem?.kind !== 'absent_agent') return EXPORT_PICK_TEXT.preselectGone
  // The agents list could not be read: nothing tells built-in from deleted, so the generic notice.
  if (agentsFailed) return EXPORT_PICK_TEXT.preselectGone
  if (!agents) return null
  const agent = agents.find((a) => a.id === problem.id)
  return agent && isBuiltInAgent(agent) ? packageErrorText.core_agent_not_exportable : packageErrorText.agent_not_found
}

export function TypeIcon({ kind }: { kind: string }) {
  const I = itemTypeIcon(kind)
  return I ? <I size={16} className="shrink-0 text-[var(--color-muted)]" aria-hidden="true" /> : null
}

/**
 * The icon of an item with its name and captions. The icon stays beside the
 * first line; a long name and the captions wrap next to it.
 */
function IconText({ kind, children }: { kind: string; children: ReactNode }) {
  return (
    <>
      <span className="flex h-[1lh] shrink-0 items-center">
        <TypeIcon kind={kind} />
      </span>
      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-[var(--space-2)]">{children}</span>
    </>
  )
}

/**
 * The refusal text; an answer that names one agent (details.agent_id) is
 * prefixed with that agent's name (B2A-03, B2-S-007), as on the old Choose step.
 */
export function exportRefusalText(catalog: PackageCatalog, error: unknown): string {
  const base = packageErrorMessage(error, 'export', undefined, catalog)
  const refusedId = packageErrorAgentId(error)
  const refused = refusedId ? catalog.items.find((i) => i.kind === 'agent' && i.id === refusedId) : undefined
  return refused ? `${refused.name}: ${base}` : base
}

interface LeftOutRowProps {
  /** What was left out, as the line names it ("Work files of Research"). */
  label: string
  addBackLabel: string
  busy: boolean
  onAddBack: () => void
}

/** "Left out: Work files" with Add back. */
export function LeftOutRow({ label, addBackLabel, busy, onAddBack }: LeftOutRowProps) {
  return (
    <div className={cn(row, 'flex-wrap')}>
      <span className={caption}>{EXPORT_CHOSEN_TEXT.leftOut(label)}</span>
      <Button variant="ghost" size="sm" disabled={busy} aria-label={addBackLabel} onClick={onAddBack}>
        {EXPORT_CHOSEN_TEXT.addBack}
      </Button>
    </div>
  )
}

interface Removed {
  label: string
  before: ExportSelection
}

interface PartsProps {
  catalog: PackageCatalog
  parts: ChosenPart[]
  busy: boolean
  onRemove: (p: ChosenPart) => void
  onAddBack: (p: ChosenPart) => void
}

function PartRows({ catalog, parts, busy, onRemove, onAddBack }: PartsProps) {
  const kept = parts.filter((p) => p.inFile)
  const left = parts.filter((p) => !p.inFile && p.blocked === undefined)
  const blocked = parts.filter((p) => p.blocked !== undefined)
  return (
    <>
      <ul className="m-0 flex flex-col p-0">
        {kept.map((p) => (
          <li key={`${p.ownerName}/${p.ref}/${p.depth}`} className={cn(row, 'list-none', p.depth > 0 ? 'pl-[var(--space-5)]' : '')}>
            <span className={cn(iconRow, rowText)}>
              <IconText kind={p.kind}>
                <span>{p.name}</span>{' '}
                {ROOT_KINDS.has(p.kind) && <span className={caption}>{kindWord(catalog, p.kind)}</span>}
              </IconText>
            </span>
            <IconButton size="sm" className={removeButton} aria-label={EXPORT_CHOSEN_TEXT.removePart(p.name, p.ownerName)} disabled={busy} onClick={() => onRemove(p)}>
              <X size={14} aria-hidden="true" />
            </IconButton>
          </li>
        ))}
      </ul>
      {left.map((p) => (
        <LeftOutRow
          key={`${p.ownerName}/${p.ref}`}
          label={EXPORT_CHOSEN_TEXT.partOf(p.name, p.ownerName)}
          addBackLabel={EXPORT_CHOSEN_TEXT.addBackLabel(p.name, p.ownerName)}
          busy={busy}
          onAddBack={() => onAddBack(p)}
        />
      ))}
      {blocked.map((p) => (
        <p key={`${p.ownerName}/${p.ref}`} className={cn('m-0 py-[var(--space-1)]', caption)}>
          {EXPORT_CHOSEN_TEXT.notInFile(ROOT_KINDS.has(p.kind) ? p.name : EXPORT_CHOSEN_TEXT.partOf(p.name, p.ownerName), p.blocked ?? '')}
        </p>
      ))}
    </>
  )
}

interface AddDialogProps {
  catalog: PackageCatalog
  sel: ExportSelection
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdd: (refs: string[]) => void
}

function AddDialog({ catalog, sel, open, onOpenChange, onAdd }: AddDialogProps) {
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState('all')
  const [picked, setPicked] = useState<string[]>([])
  const [limit, setLimit] = useState(PAGE)

  const hits = useMemo(() => searchHits(catalog, sel, query, kind), [catalog, sel, query, kind])
  const blocked = useMemo(() => blockedHits(catalog, query, kind), [catalog, query, kind])
  const free = hits.filter((h) => h.status.state === 'free')
  const room = roomLeft(sel)
  const shown = hits.slice(0, limit)
  const shownRefs = new Set(shown.map((h) => h.ref))
  const hiddenPicked = picked.some((r) => !shownRefs.has(r))
  const n = picked.length

  function reset() {
    setQuery('')
    setKind('all')
    setPicked([])
    setLimit(PAGE)
  }
  function close(next: boolean) {
    if (!next) reset()
    onOpenChange(next)
  }
  function toggle(ref: string, on: boolean) {
    setPicked((p) => (on ? (p.includes(ref) ? p : [...p, ref]) : p.filter((r) => r !== ref)))
  }

  function hitRow(h: SearchHit) {
    const where = `${kindWord(catalog, h.kind)}${h.where ? ` in ${h.where}` : ''}`
    if (h.status.state !== 'free') {
      return (
        <li key={h.ref} className={hitRowClass}>
          <span className="w-4 shrink-0" aria-hidden="true" />
          <span className={cn(iconRow, muted)}>
            <IconText kind={h.kind}>
              <span>{h.idPrefix ? EXPORT_CHOSEN_TEXT.nameWithId(h.name, h.idPrefix) : h.name}</span>{' '}
              <span className={caption}>{where}</span>{' '}
              <span className="rounded-[var(--radius-small)] border border-[var(--color-border)] px-[var(--space-1)] text-[length:var(--type-caption-size)]">
                {h.status.state === 'chosen' ? EXPORT_CHOSEN_TEXT.alreadyChosen : EXPORT_CHOSEN_TEXT.comesWithItem(h.status.with)}
              </span>
            </IconText>
          </span>
        </li>
      )
    }
    const id = `export-add-${h.ref}`
    return (
      <li key={h.ref} className={hitRowClass}>
        <Checkbox id={id} checked={picked.includes(h.ref)} onCheckedChange={(c) => toggle(h.ref, c === true)} />
        <Label htmlFor={id} className={cn(iconRow, rowText)}>
          <IconText kind={h.kind}>
            <span>{h.idPrefix ? EXPORT_CHOSEN_TEXT.nameWithId(h.name, h.idPrefix) : h.name}</span>{' '}
            <span className={caption}>{where}</span>
          </IconText>
        </Label>
      </li>
    )
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{EXPORT_CHOSEN_TEXT.add}</DialogTitle>
          <DialogDescription>{EXPORT_CHOSEN_TEXT.dialogDescription}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-[var(--space-2)]">
          <Label htmlFor="export-add-search" className="text-[length:var(--type-caption-size)] font-semibold text-[var(--color-muted)]">
            {EXPORT_PICK_TEXT.searchLabel}
          </Label>
          {/* The kit SearchField (base and B2 component tables): its own Clear while there is text, and one Escape clears the text before it closes the dialog. */}
          <SearchField
            id="export-add-search"
            value={query}
            onValueChange={(v) => {
              setQuery(v)
              setLimit(PAGE)
            }}
            placeholder={EXPORT_PICK_TEXT.searchPlaceholder}
            aria-label={EXPORT_PICK_TEXT.searchLabel}
          />
          <SegmentedControl
            aria-label={EXPORT_CHOSEN_TEXT.kindLabel}
            value={kind}
            onValueChange={(k) => {
              setKind(k)
              setLimit(PAGE)
            }}
            className="flex-wrap"
          >
            {KINDS.map(([k, label]) => (
              <SegmentedControlItem key={k} value={k} className="gap-[var(--space-1)]">
                <TypeIcon kind={k} />
                {label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
          {hits.length === 0 && blocked.length === 0 ? (
            <div className="flex flex-col items-start gap-[var(--space-2)] py-[var(--space-3)]">
              <p className={cn('m-0 font-semibold', rowText)}>{noMatch(query.trim())}</p>
              <p className={cn('m-0', muted)}>{EXPORT_CHOSEN_TEXT.noMatchHint}</p>
              {/* With text, the SearchField's own Clear is the one clear button; without text only the Kind filter can be reset. */}
              {query === '' && kind !== 'all' && (
                <Button variant="outline" size="sm" onClick={() => setKind('all')}>
                  {EXPORT_PICK_TEXT.clearSearch}
                </Button>
              )}
            </div>
          ) : (
            <>
              <div className="flex flex-wrap items-center justify-between gap-[var(--space-2)]">
                <span className={caption} aria-live="polite">
                  {EXPORT_CHOSEN_TEXT.matchCount(shown.length, hits.length)}
                </span>
                {free.length > 1 && (
                  <Button variant="ghost" size="sm" onClick={() => setPicked(free.map((h) => h.ref))}>
                    {EXPORT_CHOSEN_TEXT.selectAllMatches(free.length)}
                  </Button>
                )}
              </div>
              <ul className="m-0 flex max-h-[45dvh] flex-col overflow-y-auto p-0" aria-label={EXPORT_CHOSEN_TEXT.matchesLabel}>
                {shown.map(hitRow)}
                {hits.length > limit && (
                  <li className="list-none">
                    <Button variant="ghost" size="sm" onClick={() => setLimit((l) => l + PAGE)}>
                      {showMoreText(Math.min(PAGE, hits.length - limit))}
                    </Button>
                  </li>
                )}
                {hits.length <= limit &&
                  blocked.map((i) => {
                    const id = `export-add-${i.ref}`
                    return (
                      <li key={i.ref} className={hitRowClass}>
                        <Checkbox id={id} checked={false} disabled />
                        <Label htmlFor={id} className={cn(iconRow, muted, readableOff)}>
                          <IconText kind={i.kind}>
                            <span>{i.name}</span>{' '}
                            <span className={caption}>{kindWord(catalog, i.kind)}</span>{' '}
                            <span className={caption}>{EXPORT_CHOSEN_TEXT.cannotAdd(i.reason ?? '')}</span>
                          </IconText>
                        </Label>
                      </li>
                    )
                  })}
              </ul>
            </>
          )}
        </div>
        <DialogFooter className="flex-wrap items-center">
          {n > room && (
            <Callout variant="warning" className="w-full">
              <CalloutDescription>{EXPORT_CHOSEN_TEXT.tooMany(sel.roots.length, room)}</CalloutDescription>
            </Callout>
          )}
          <span className={cn(caption, 'sm:mr-auto')} aria-live="polite">
            {EXPORT_CHOSEN_TEXT.selected(n, hiddenPicked)}
          </span>
          <Button variant="outline" onClick={() => close(false)}>
            {EXPORT_CHOSEN_TEXT.cancel}
          </Button>
          <Button
            disabled={n === 0 || n > room}
            onClick={() => {
              onAdd(picked)
              close(false)
            }}
          >
            {EXPORT_CHOSEN_TEXT.addItems(n)}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function ExportChosenScreen({ preselect, notice, initialSelection, onPlan, onBackupEverything }: ExportChosenScreenProps) {
  const catalogQuery = useQuery({ queryKey: ['packages', 'catalog'], queryFn: getPackageCatalog, retry: false })
  // Only the catalog's own rows: no memory row is made up on the page (CA ruling 83 C-4).
  const catalog = catalogQuery.data
  const start = useMemo(() => (catalog ? startSelection(catalog, { preselect }) : undefined), [catalog, preselect])
  // The app's agents query, read only for a preselected agent the catalog does not list (CA ruling 194).
  const absentAgent = start?.preselectProblem?.kind === 'absent_agent' && !initialSelection
  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents, enabled: absentAgent })

  // null until the person changes something: until then the entry point's start state.
  const [chosen, setChosen] = useState<ExportSelection | null>(initialSelection ?? null)
  const [removed, setRemoved] = useState<Removed | null>(null)
  const [closed, setClosed] = useState<Record<string, boolean>>({})
  const [dialog, setDialog] = useState(false)

  const plan = useMutation({
    mutationFn: (selection: ExportSelection) => createPackageExportPlan(toRequest(catalog as PackageCatalog, selection)),
    retry: false,
    onSuccess: (result, selection) => onPlan(result.plan_id, selection),
  })

  const heading = (
    <>
      <StepHeading>{EXPORT_CHOSEN_TEXT.heading}</StepHeading>
      <p className={rowText}>{EXPORT_CHOSEN_TEXT.intro}</p>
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
  if (catalogQuery.isError || !catalog || !start) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        {heading}
        <QueryErrorState layout="fill" message={EXPORT_PICK_TEXT.loadFailed} onRetry={() => void catalogQuery.refetch()} />
      </section>
    )
  }
  const cat = catalog
  const sel = chosen ?? start.selection
  const busy = plan.isPending
  const room = roomLeft(sel)
  const exportable = canExport(cat, sel)
  const roots = sel.roots.map((ref) => cat.items.find((i) => i.ref === ref)).filter((i): i is PackageCatalog['items'][number] => i !== undefined)

  const preselectText = preselectNotice(start.preselectProblem, agentsQuery.data, agentsQuery.isError)

  const refusalText = plan.isError ? exportRefusalText(cat, plan.error) : null

  function change(next: ExportSelection, undoLabel?: string) {
    plan.reset()
    setRemoved(undoLabel !== undefined ? { label: undoLabel, before: sel } : null)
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
      {start.preselectMissing && !initialSelection && preselectText !== null && (
        <Callout variant="info">
          <CalloutDescription>{preselectText}</CalloutDescription>
        </Callout>
      )}
      <div className="flex flex-col gap-[var(--space-2)] rounded-[var(--radius-medium)] border border-[var(--color-border)] p-[var(--space-3)]">
        <div className="flex flex-wrap items-center justify-between gap-[var(--space-2)] border-b border-[var(--color-border)] pb-[var(--space-2)]">
          <h3 className={cn('m-0 font-semibold', rowText)}>{EXPORT_CHOSEN_TEXT.chosen(roots.length)}</h3>
          <Button variant="outline" size="sm" disabled={room <= 0 || busy} onClick={() => setDialog(true)}>
            <Plus size={14} aria-hidden="true" />
            {EXPORT_CHOSEN_TEXT.add}
          </Button>
        </div>
        {room <= 0 && (
          <Callout variant="info">
            <CalloutDescription>{EXPORT_CHOSEN_TEXT.full}</CalloutDescription>
          </Callout>
        )}
        <div role="status" aria-live="polite">
          {removed && (
            <div className={cn(row, 'flex-wrap rounded-[var(--radius-small)] bg-[var(--color-surface-2)] px-[var(--space-2)]')}>
              <span className={muted}>{EXPORT_CHOSEN_TEXT.removed(removed.label)}</span>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                onClick={() => {
                  plan.reset()
                  setChosen(removed.before)
                  setRemoved(null)
                }}
              >
                {EXPORT_CHOSEN_TEXT.undo}
              </Button>
            </div>
          )}
        </div>
        {roots.length === 0 ? (
          <div className="flex flex-col items-start gap-[var(--space-2)] px-[var(--space-2)] py-[var(--space-4)]">
            <p className={cn('m-0 font-semibold', rowText)}>{EXPORT_CHOSEN_TEXT.emptyTitle}</p>
            <p className={cn('m-0', muted)}>{EXPORT_CHOSEN_TEXT.emptyHint}</p>
          </div>
        ) : (
          <ul className="m-0 flex flex-col p-0" aria-label={EXPORT_CHOSEN_TEXT.listLabel}>
            {roots.map((root) => {
              const parts = chosenParts(cat, sel, root.ref)
              const comes = parts.filter((p) => p.inFile).length
              const isOpen = closed[root.ref] !== true
              return (
                <li key={root.ref} className="list-none border-b border-[var(--color-border)] last:border-b-0">
                  <div className={row}>
                    <IconButton
                      size="sm"
                      aria-expanded={isOpen}
                      aria-label={isOpen ? EXPORT_CHOSEN_TEXT.hide(root.name) : EXPORT_CHOSEN_TEXT.show(root.name)}
                      onClick={() => setClosed((c) => ({ ...c, [root.ref]: isOpen }))}
                    >
                      {isOpen ? <CaretDown size={14} aria-hidden="true" /> : <CaretRight size={14} aria-hidden="true" />}
                    </IconButton>
                    <span className={cn(iconRow, rowText)}>
                      <IconText kind={root.kind}>
                        <span className="font-semibold">{root.name}</span>{' '}
                        <span className={caption}>{kindWord(cat, root.kind)}</span>{' '}
                        {comes > 0 && <span className={caption}>{EXPORT_CHOSEN_TEXT.comesCount(comes)}</span>}
                      </IconText>
                    </span>
                    <IconButton
                      size="sm"
                      className={removeButton}
                      aria-label={EXPORT_CHOSEN_TEXT.removeItem(root.name)}
                      disabled={busy}
                      onClick={() => change(removeChosen(cat, sel, root.ref), root.name)}
                    >
                      <X size={14} aria-hidden="true" />
                    </IconButton>
                  </div>
                  {isOpen && parts.length > 0 && (
                    <div className="pb-[var(--space-2)] pl-[var(--space-7)]">
                      <span className={caption}>{EXPORT_CHOSEN_TEXT.comesWith}</span>
                      <PartRows
                        catalog={cat}
                        parts={parts}
                        busy={busy}
                        onRemove={(p) => change(leaveOut(cat, sel, p.ref), EXPORT_CHOSEN_TEXT.partOf(p.name, p.ownerName))}
                        onAddBack={(p) => change(addBack(cat, sel, p.ref))}
                      />
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </div>
      <p className={cn('m-0', muted)}>{EXPORT_PICK_TEXT.keysNote}</p>
      <InlineError text={refusalText} />
      {busy && <BusyNotice>{EXPORT_PICK_TEXT.preparing}</BusyNotice>}
      <div className="flex flex-wrap items-center gap-[var(--space-2-5)]">
        <Button disabled={!exportable || busy} onClick={() => plan.mutate(sel)}>
          {EXPORT_CHOSEN_TEXT.exportButton}
        </Button>
        {!exportable && <span className={caption}>{EXPORT_CHOSEN_TEXT.pickOne}</span>}
        {onBackupEverything && (
          <Button variant="ghost" size="sm" disabled={busy} onClick={() => onBackupEverything(sel)}>
            {EXPORT_CHOSEN_TEXT.backupInstead}
          </Button>
        )}
      </div>
      <AddDialog catalog={cat} sel={sel} open={dialog} onOpenChange={setDialog} onAdd={(refs) => change(addChosen(cat, sel, refs))} />
    </section>
  )
}
