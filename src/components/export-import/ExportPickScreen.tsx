// ExportPickScreen — export as one screen (FE1, epic #1094 landing 1; wireframe
// v2.3 screen 2, founder v2.2 feedback, B7U-02/03/05/06/12, Q4 B, CA rulings
// 30, 53, 54 and 56).
//
// The person ticks items in a tree (workspaces with their agents and parts,
// then agents in no workspace, then every other kind on its own), searches it,
// and presses Export. Export asks the server for a plan
// (createPackageExportPlan with toRequest of the selection) and hands the plan
// and the selection up; there is no Review step. The parent keeps the
// selection, so when Download sends the person back (plan_stale) the screen
// shows EXPORT_STALE_NOTICE with the same ticks (D1 = A).
//
// The rules live in exportSelection.ts; this file only draws them. Rows are
// nested lists with real checkboxes and expand buttons, not an ARIA tree
// (wireframe review v2.3: no arrow-key handling in the kit yet).
import { useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { CaretDown, CaretRight, Check, Minus } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { createPackageExportPlan, getPackageCatalog, packageErrorMessage, type PackageCatalog } from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { SearchField } from '@/components/ui/search-field'
import { BusyNotice, InlineError, StepHeading } from './shared'
import {
  buildTree,
  canExport,
  countRows,
  filterTree,
  groupState,
  rowState,
  startSelection,
  tickGroup,
  tickRow,
  toRequest,
  untickGroup,
  untickRow,
  withMemoryRows,
  type ExportSelection,
  type TreeNode,
} from './exportSelection'

export const EXPORT_STALE_NOTICE = 'Your items changed since you pressed Export. Check your choice and press Export again.'

export const EXPORT_PICK_TEXT = {
  heading: 'Export',
  intro: 'Pick what goes into one file.',
  loading: 'Loading your items…',
  loadFailed: 'The item list could not be loaded.',
  nothingOwn: 'You have nothing of your own to export yet.',
  preselectGone: 'That item is no longer on this install.',
  searchLabel: 'Search',
  searchPlaceholder: 'Agents, skills, MCP servers, workspaces',
  selectAll: 'Select all',
  selectAllMatches: 'Select all matches',
  expandAll: 'Expand all',
  collapseAll: 'Collapse all',
  sharedNote: 'Skills and MCP servers are also listed under each agent that uses them. Ticking one ticks both.',
  keysNote: 'Stored keys and passwords never go into the file. Text you wrote is copied as written, so a key pasted into it goes too.',
  noMatchHint: 'Check the spelling, or search for part of a name. Skills and MCP servers are listed by name.',
  clearSearch: 'Clear search',
  pickOne: 'Pick at least one item.',
  preparing: 'Preparing the file…',
} as const

/** The long-list button: how many rows the next page adds (wireframe v2.3 long state). */
export const showMoreText = (n: number) => `Show ${n} more`

const noMatch = (query: string) => `Nothing matches “${query}”`
const selectedLine = (on: number, of: number) => `${on} of ${of} selected`
const exportLabel = (n: number) => (n === 0 ? 'Export' : n === 1 ? 'Export 1 item' : `Export ${n} items`)

/** Groups with more rows than this start closed (B7U-02). */
const LONG_GROUP = 20

/** A list shows this many rows at a time, then Show more (wireframe v2.3 long state). */
const PAGE = 25

export interface ExportPickScreenProps {
  /** The address scope: everything (Back up everything) or a pick screen. */
  scope?: string
  /** The place the export was opened from: `<kind>:<id>` (Q4 B). */
  preselect?: string
  /** A notice from Download (EXPORT_STALE_NOTICE). */
  notice?: string
  /** The choice the person made before Download sent them back. */
  initialSelection?: ExportSelection
  onPlan: (planId: string, selection: ExportSelection) => void
}

const muted = 'text-[length:var(--type-caption-size)] text-[var(--color-muted)]'
const rowText = 'text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]'

/** Every node key with children, as path keys (a row can show under several parents). */
function parentKeys(nodes: TreeNode[], path = ''): string[] {
  return nodes.flatMap((n) => {
    const key = `${path}/${n.key}`
    return n.children.length > 0 ? [key, ...parentKeys(n.children, key)] : []
  })
}

function longKeys(nodes: TreeNode[], path = ''): string[] {
  return nodes.flatMap((n) => {
    const key = `${path}/${n.key}`
    return [...(n.children.length > LONG_GROUP ? [key] : []), ...longKeys(n.children, key)]
  })
}

function allRefs(nodes: TreeNode[]): string[] {
  const out = new Set<string>()
  const walk = (ns: TreeNode[]) => {
    for (const n of ns) {
      if (n.ref) out.add(n.ref)
      walk(n.children)
    }
  }
  walk(nodes)
  return [...out]
}

interface BoxProps {
  label: string
  checked: boolean
  mixed?: boolean
  disabled: boolean
  onChange: (tick: boolean) => void
}

/**
 * A native checkbox in the catalogued Checkbox's look (as ExportChooseStep):
 * the tree reads the box's own checked, mixed and disabled state, which the
 * Radix Checkbox does not expose as element properties.
 */
function Box({ label, checked, mixed = false, disabled, onChange }: BoxProps) {
  return (
    <span className={cn('relative flex h-4 w-4 shrink-0', disabled ? 'opacity-50' : '')}>
      <input
        type="checkbox"
        tabIndex={0}
        aria-label={label}
        checked={checked}
        disabled={disabled}
        ref={(el) => {
          if (el) el.indeterminate = mixed
        }}
        onChange={(event) => onChange(event.target.checked)}
        className="peer m-0 h-4 w-4 shrink-0 cursor-pointer appearance-none rounded-sm border border-[var(--color-border)] bg-[var(--color-surface-1)] checked:border-[var(--color-accent)] checked:bg-[var(--color-accent)] indeterminate:border-[var(--color-accent)] indeterminate:bg-[var(--color-accent)] checked:forced-colors:border-[HighlightText] checked:forced-colors:bg-[Highlight] disabled:cursor-not-allowed"
      />
      {mixed ? (
        <Minus size={10} weight="bold" aria-hidden="true" className="pointer-events-none absolute inset-0 m-auto text-[var(--color-primary)]" />
      ) : (
        <Check
          size={10}
          weight="bold"
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 m-auto hidden text-[var(--color-primary)] peer-checked:block peer-checked:forced-colors:text-[HighlightText]"
        />
      )}
    </span>
  )
}

interface TreeProps {
  catalog: PackageCatalog
  sel: ExportSelection
  nodes: TreeNode[]
  path: string
  /** The label of the group these rows belong to (none at the top). */
  groupLabel?: string
  isOpen: (key: string) => boolean
  toggleOpen: (key: string) => void
  /** How many rows of the list at this path are shown. */
  limit: (path: string) => number
  showMore: (path: string) => void
  busy: boolean
  change: (next: ExportSelection) => void
}

function TreeRows({ catalog, sel, nodes, path, groupLabel, isOpen, toggleOpen, limit, showMore, busy, change }: TreeProps) {
  const shown = limit(path)
  const next = Math.min(PAGE, nodes.length - shown)
  return (
    <ul className={cn('flex flex-col', path === '' ? '' : 'pl-[var(--space-6)]')}>
      {nodes.slice(0, shown).map((node) => {
        const key = `${path}/${node.key}`
        const hasChildren = node.children.length > 0
        const open = hasChildren && isOpen(key)
        const state = node.ref !== undefined ? rowState(catalog, sel, node.ref) : undefined
        const group = groupState(catalog, sel, node)
        const disabled = busy || (state ? state.disabled : false)
        const count = hasChildren ? countRows(catalog, sel, [node]) : undefined
        return (
          <li key={key} data-testid={hasChildren ? `group-${node.key}` : undefined}>
            <div className="flex min-h-[44px] items-center gap-[var(--space-2)]">
              {hasChildren ? (
                <IconButton
                  size="sm"
                  aria-label={node.label}
                  aria-expanded={open}
                  onClick={() => toggleOpen(key)}
                  className="shrink-0 text-[var(--color-muted)]"
                >
                  {open ? <CaretDown size={12} aria-hidden="true" /> : <CaretRight size={12} aria-hidden="true" />}
                </IconButton>
              ) : (
                <span className="w-8 shrink-0" aria-hidden="true" />
              )}
              <label className="flex min-w-0 flex-1 cursor-pointer flex-wrap items-center gap-x-[var(--space-2)] gap-y-[var(--space-1)] has-[:disabled]:cursor-not-allowed">
                <Box
                  label={node.label}
                  checked={group === 'checked'}
                  mixed={node.ref === undefined && group === 'mixed'}
                  disabled={disabled}
                  onChange={(tick) => change(tick ? tickGroup(catalog, sel, node) : untickGroup(catalog, sel, node))}
                />
                <span className={cn(rowText, hasChildren ? 'font-semibold' : '')}>{node.label}</span>
                {node.tag && <span className={muted}>{node.tag}</span>}
                {node.reason && <span className={muted}>{node.reason}</span>}
              </label>
              {count && <span className={cn(muted, 'shrink-0')}>{`${count.on} of ${count.of}`}</span>}
            </div>
            {open && (
              <TreeRows
                catalog={catalog}
                sel={sel}
                nodes={node.children}
                path={key}
                groupLabel={node.label}
                isOpen={isOpen}
                toggleOpen={toggleOpen}
                limit={limit}
                showMore={showMore}
                busy={busy}
                change={change}
              />
            )}
          </li>
        )
      })}
      {next > 0 && (
        <li className="flex min-h-[44px] items-center gap-[var(--space-2)]">
          <span className="w-8 shrink-0" aria-hidden="true" />
          <Button
            variant="ghost"
            size="sm"
            aria-label={groupLabel ? `${showMoreText(next)} in ${groupLabel}` : undefined}
            onClick={() => showMore(path)}
          >
            {showMoreText(next)}
          </Button>
        </li>
      )}
    </ul>
  )
}

export function ExportPickScreen({ scope, preselect, notice, initialSelection, onPlan }: ExportPickScreenProps) {
  const catalogQuery = useQuery({ queryKey: ['packages', 'catalog'], queryFn: getPackageCatalog, retry: false })
  const catalog = useMemo(() => (catalogQuery.data ? withMemoryRows(catalogQuery.data) : undefined), [catalogQuery.data])
  const tree = useMemo(() => (catalog ? buildTree(catalog) : []), [catalog])
  const start = useMemo(() => (catalog ? startSelection(catalog, { scope, preselect }) : undefined), [catalog, scope, preselect])

  // null until the person changes a tick: until then the entry point's start state.
  const [chosen, setChosen] = useState<ExportSelection | null>(initialSelection ?? null)
  const [query, setQuery] = useState('')
  // Path keys of groups the person opened or closed; the rest follow the default.
  const [toggled, setToggled] = useState<Record<string, boolean>>({})
  const longGroups = useMemo(() => new Set(longKeys(tree)), [tree])
  // Pages shown per list path, beyond the first (Show more).
  const [pages, setPages] = useState<Record<string, number>>({})

  const plan = useMutation({
    mutationFn: (selection: ExportSelection) => createPackageExportPlan(toRequest(catalog as PackageCatalog, selection)),
    retry: false,
    onSuccess: (result, selection) => onPlan(result.plan_id, selection),
  })

  const heading = (
    <>
      <StepHeading>{EXPORT_PICK_TEXT.heading}</StepHeading>
      <p className={rowText}>{EXPORT_PICK_TEXT.intro}</p>
    </>
  )

  if (catalogQuery.isPending) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        {heading}
        <p role="status" className={muted}>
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
  if (!catalog.items.some((i) => i.exportable)) {
    return (
      <section className="flex flex-col gap-[var(--space-3)]">
        {heading}
        <p className={rowText}>{EXPORT_PICK_TEXT.nothingOwn}</p>
      </section>
    )
  }

  const sel = chosen ?? start.selection
  const searching = query.trim() !== ''
  const shown = filterTree(tree, query)
  const total = countRows(catalog, sel, tree)
  const shownRefs = allRefs(shown)
  const shownCount = countRows(catalog, sel, shown)
  const allShownTicked = shownCount.of > 0 && shownCount.on === shownCount.of
  const someShownTicked = shownCount.on > 0
  const sharedRows = tree.some((n) => n.children.some((c) => c.tag !== undefined))
  const exportable = canExport(catalog, sel)
  const busy = plan.isPending

  function change(next: ExportSelection) {
    plan.reset()
    setChosen(next)
  }

  function selectAll(tick: boolean) {
    if (tick) {
      change(shownRefs.reduce((s, ref) => tickRow(catalog as PackageCatalog, s, ref), sel))
    } else if (!searching && sel.scope === 'pick') {
      change({ scope: 'pick', roots: [], exclude: [], owned: {} })
    } else {
      change(shownRefs.reduce((s, ref) => untickRow(catalog as PackageCatalog, s, ref), sel))
    }
  }

  const isOpen = (key: string) => searching || (toggled[key] ?? !longGroups.has(key))
  const toggleOpen = (key: string) => setToggled((t) => ({ ...t, [key]: !isOpen(key) }))
  const limit = (path: string) => (pages[path] ?? 1) * PAGE
  const showMore = (path: string) => setPages((p) => ({ ...p, [path]: (p[path] ?? 1) + 1 }))
  const setAll = (open: boolean) => setToggled(Object.fromEntries(parentKeys(tree).map((k) => [k, open])))

  return (
    <section className="flex flex-col gap-[var(--space-4)]">
      {heading}
      {notice && (
        <Callout variant="warning">
          <CalloutDescription>{notice}</CalloutDescription>
        </Callout>
      )}
      {start.preselectMissing && !initialSelection && (
        <Callout variant="info">
          <CalloutDescription>{EXPORT_PICK_TEXT.preselectGone}</CalloutDescription>
        </Callout>
      )}
      <div className="flex flex-col gap-[var(--space-3)] rounded-[var(--radius-medium)] border border-[var(--color-border)] p-[var(--space-4)]">
        <label htmlFor="export-pick-search" className="text-[length:var(--type-label-size)] font-semibold text-[var(--color-secondary)]">
          {EXPORT_PICK_TEXT.searchLabel}
        </label>
        <SearchField
          id="export-pick-search"
          value={query}
          onValueChange={setQuery}
          placeholder={EXPORT_PICK_TEXT.searchPlaceholder}
          aria-label={EXPORT_PICK_TEXT.searchLabel}
        />
        <div className="flex min-h-[44px] flex-wrap items-center gap-[var(--space-3)] border-b border-[var(--color-border)] pb-[var(--space-2)]">
          <label className="flex flex-1 cursor-pointer items-center gap-[var(--space-2)]">
            <Box
              label={searching ? EXPORT_PICK_TEXT.selectAllMatches : EXPORT_PICK_TEXT.selectAll}
              checked={allShownTicked}
              mixed={someShownTicked && !allShownTicked}
              disabled={busy || shownRefs.length === 0}
              onChange={selectAll}
            />
            <span className={cn(rowText, 'font-semibold')}>
              {searching ? EXPORT_PICK_TEXT.selectAllMatches : EXPORT_PICK_TEXT.selectAll}
            </span>
          </label>
          <span aria-live="polite" className={muted}>
            {selectedLine(total.on, total.of)}
          </span>
          {!searching && (
            <>
              <Button variant="ghost" size="sm" onClick={() => setAll(true)}>
                {EXPORT_PICK_TEXT.expandAll}
              </Button>
              <Button variant="ghost" size="sm" onClick={() => setAll(false)}>
                {EXPORT_PICK_TEXT.collapseAll}
              </Button>
            </>
          )}
        </div>
        {shown.length === 0 ? (
          <div data-testid="pick-no-match" className="flex flex-col items-start gap-[var(--space-2)]">
            <p className={cn(rowText, 'font-semibold')}>{noMatch(query.trim())}</p>
            <p className={muted}>{EXPORT_PICK_TEXT.noMatchHint}</p>
            <Button variant="outline" size="sm" onClick={() => setQuery('')}>
              {EXPORT_PICK_TEXT.clearSearch}
            </Button>
          </div>
        ) : (
          <TreeRows
            catalog={catalog}
            sel={sel}
            nodes={shown}
            path=""
            isOpen={isOpen}
            toggleOpen={toggleOpen}
            limit={limit}
            showMore={showMore}
            busy={busy}
            change={change}
          />
        )}
        {sharedRows && <p className={muted}>{EXPORT_PICK_TEXT.sharedNote}</p>}
      </div>
      <p className={muted}>{EXPORT_PICK_TEXT.keysNote}</p>
      <InlineError text={plan.isError ? packageErrorMessage(plan.error, 'export', undefined, catalog) : null} />
      {busy && <BusyNotice>{EXPORT_PICK_TEXT.preparing}</BusyNotice>}
      <div className="flex flex-wrap items-center gap-[var(--space-2-5)]">
        <Button disabled={!exportable || busy} onClick={() => plan.mutate(sel)}>
          {exportLabel(exportable ? total.on : 0)}
        </Button>
        {!exportable && <span className={muted}>{EXPORT_PICK_TEXT.pickOne}</span>}
      </div>
    </section>
  )
}
