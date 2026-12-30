// ItemRows — the generic item list of the Export & Import screens (epic #1094
// landing 1, base spec r3 Part 3; BASE-17). One list for every kind: rows are
// grouped by their kind label in arrival order, owned rows sit under their
// owner, and each row shows its name, agent kind, action word, size, the
// server's detail lines, the secrets to enter again, T1 and its warnings.
// Message placement (GB-12): left-out rows always in Left out, skipped
// elements in Skipped, a warning under its row, a warning or owned row whose
// ref matches nothing in Notes (named by the ID), other messages in the
// bundle-wide section. The memory of a built-in agent has no owner row by
// design: it is a row of its own group and shows no ID.
//
// Application component, not published to the UI kit. Props are plain view
// data; a thin adapter maps the generated PackageItemRow onto them.
import type { ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { CollectionState } from '@/components/ui/collection-state'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Spinner } from '@/components/ui/spinner'
import { BusyNotice, formatBytes } from './shared'
import {
  actionWord,
  agentKindLabel,
  includedBecause,
  outcomeUnknownText,
  refId,
  secretsToEnterAgain,
  ITEM_ROWS_TEXT,
  type AgentKind,
  type ItemAction,
  type ItemTense,
  type OutcomePlace,
} from './itemRowsText'

/** One item line, as the screen shows it. */
export interface ItemRowData { // not-wire-format: view data for ItemRows, mapped from the generated PackageItemRow
  ref: string
  kindLabel: string
  name: string
  action: ItemAction
  /** Ref of the owning row; the row is shown under it. */
  owner?: string
  /** The owner is a built-in agent of this install, never a row: the row stands in its own group, under its own name. */
  ownerBuiltIn?: boolean
  agentKind?: AgentKind
  /** The name the item gets when it is renamed. */
  renamedTo?: string
  /** The existing item Replace or Merge acts on. */
  targetName?: string
  bytes?: number
  details?: string[]
  secretNames?: string[]
  /** Refs of the rows that pulled this item in (T1). */
  requiredBy?: string[]
}

/** A server message, about one item when it has a ref. */
export interface ItemMessage { // not-wire-format: view data for ItemRows, mapped from preview/result warnings
  ref?: string
  text: string
}

export interface LeftOutData { // not-wire-format: view data for ItemRows, mapped from left_out rows
  key: string
  text: string
  items?: string[]
  excludeEffect?: string
}

export interface SkippedData { // not-wire-format: view data for ItemRows, mapped from skipped_elements
  key: string
  name: string
}

export interface PlacedRow { // not-wire-format: in-browser placement result, never sent or received
  row: ItemRowData
  warnings: ItemMessage[]
  children: PlacedRow[]
}

export type PlacedNote =
  | { kind: 'row'; id: string; row: PlacedRow }
  | { kind: 'message'; id: string; message: ItemMessage }

export interface PlacedItems { // not-wire-format: in-browser placement result, never sent or received
  groups: Array<{ label: string; rows: PlacedRow[] }>
  notes: PlacedNote[]
  bundleWide: ItemMessage[]
}

/** Groups rows and places each message (Part 3, GB-12). Pure. */
export function placeItemMessages(rows: ItemRowData[], messages: ItemMessage[]): PlacedItems {
  const byRef = new Map<string, PlacedRow>()
  for (const row of rows) byRef.set(row.ref, { row, warnings: [], children: [] })

  const groups: PlacedItems['groups'] = []
  const notes: PlacedNote[] = []
  for (const row of rows) {
    const placed = byRef.get(row.ref) as PlacedRow
    if (row.owner !== undefined && !row.ownerBuiltIn) {
      const owner = byRef.get(row.owner)
      if (owner) owner.children.push(placed)
      else notes.push({ kind: 'row', id: refId(row.owner), row: placed })
      continue
    }
    let group = groups.find((g) => g.label === row.kindLabel)
    if (!group) {
      group = { label: row.kindLabel, rows: [] }
      groups.push(group)
    }
    group.rows.push(placed)
  }

  const bundleWide: ItemMessage[] = []
  for (const message of messages) {
    if (message.ref === undefined) {
      bundleWide.push(message)
      continue
    }
    const target = byRef.get(message.ref)
    if (target) target.warnings.push(message)
    else notes.push({ kind: 'message', id: refId(message.ref), message })
  }
  return { groups, notes, bundleWide }
}

const groupTitle = 'text-[length:var(--type-label-size)] font-semibold text-[var(--color-secondary)]'
const bodyText = 'text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]'
const metaText = 'text-[length:var(--type-caption-size)] text-[var(--color-muted)]'
const listClass = 'flex flex-col gap-[var(--space-2)]'

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-[var(--space-2)]">
      <h3 className={groupTitle}>{title}</h3>
      {children}
    </div>
  )
}

function Row({ placed, tense, names }: { placed: PlacedRow; tense: ItemTense; names: Map<string, string> }) {
  const { row } = placed
  const word = actionWord(row.action, tense, { renamedTo: row.renamedTo, targetName: row.targetName })
  const because = includedBecause((row.requiredBy ?? []).map((ref) => names.get(ref) ?? refId(ref)))
  const secrets = secretsToEnterAgain(row.secretNames ?? [])
  return (
    <li className={`flex flex-col gap-[var(--space-1)] ${bodyText}`}>
      <div className="flex flex-wrap items-baseline gap-x-[var(--space-2)]">
        <span className="font-semibold">{row.name}</span>
        {row.agentKind && <span className={metaText}>{agentKindLabel(row.agentKind)}</span>}
        {word && <span>{word}</span>}
        {row.bytes !== undefined && <span className={metaText}>{formatBytes(row.bytes)}</span>}
      </div>
      {because && <p className={metaText}>{because}</p>}
      {(row.details ?? []).map((line, i) => (
        <p key={`d${i}`} className={metaText}>
          {line}
        </p>
      ))}
      {secrets && <p className={metaText}>{secrets}</p>}
      {placed.warnings.map((w, i) => (
        <p key={`w${i}`} className="text-[length:var(--type-caption-size)] text-[var(--color-warning)]">
          {w.text}
        </p>
      ))}
      {placed.children.length > 0 && (
        <ul className={`${listClass} pl-[var(--space-4)]`}>
          {placed.children.map((child) => (
            <Row key={child.row.ref} placed={child} tense={tense} names={names} />
          ))}
        </ul>
      )}
    </li>
  )
}

export interface ItemRowsProps {
  /** Loading, failed or ready (the caller's query state). */
  status: 'loading' | 'error' | 'ready'
  /** `planned` for the review and preview, `done` for the result. */
  tense: ItemTense
  rows: ItemRowData[]
  warnings?: ItemMessage[]
  leftOut?: LeftOutData[]
  skipped?: SkippedData[]
  /** Error text; default "Your items could not be loaded." */
  errorText?: string
  onRetry?: () => void
  /** Empty text; default "Nothing to export yet." */
  emptyText?: string
  /** The empty state's way forward (for example the link to Agents). */
  emptyAction?: ReactNode
}

export function ItemRows({
  status,
  tense,
  rows,
  warnings = [],
  leftOut = [],
  skipped = [],
  errorText,
  onRetry,
  emptyText,
  emptyAction,
}: ItemRowsProps) {
  const placed = placeItemMessages(rows, warnings)
  const empty = rows.length === 0 && leftOut.length === 0 && skipped.length === 0 && warnings.length === 0
  const names = new Map(rows.map((row) => [row.ref, row.name]))
  const state = status === 'loading' ? 'initial-loading' : status === 'error' ? 'error' : empty ? 'empty' : 'ready'

  return (
    <CollectionState
      state={state}
      className="flex flex-col gap-[var(--space-4)]"
      loading={
        <div className="flex items-center gap-[var(--space-2)]">
          <Spinner decorative />
          <BusyNotice>{ITEM_ROWS_TEXT.loading}</BusyNotice>
        </div>
      }
      error={<QueryErrorState layout="fill" message={errorText ?? ITEM_ROWS_TEXT.loadFailed} onRetry={onRetry} />}
      empty={
        <div className="flex flex-col gap-[var(--space-2)]">
          <p className={bodyText}>{emptyText ?? ITEM_ROWS_TEXT.nothingToExport}</p>
          {emptyAction}
        </div>
      }
    >
      {placed.groups.map((group) => (
        <Group key={group.label} title={group.label}>
          <ul className={listClass}>
            {group.rows.map((p) => (
              <Row key={p.row.ref} placed={p} tense={tense} names={names} />
            ))}
          </ul>
        </Group>
      ))}

      {leftOut.length > 0 && (
        <Group title={ITEM_ROWS_TEXT.leftOut}>
          <ul className={listClass}>
            {leftOut.map((row) => (
              <li key={row.key} className={`flex flex-col gap-[var(--space-1)] ${bodyText}`}>
                <span>{row.text}</span>
                {row.items && row.items.length > 0 && (
                  <ul className="flex flex-wrap gap-[var(--space-2)]">
                    {row.items.map((item) => (
                      <li key={item} className="text-[var(--color-muted)]">
                        {item}
                      </li>
                    ))}
                  </ul>
                )}
                {row.excludeEffect && <p className={metaText}>{row.excludeEffect}</p>}
              </li>
            ))}
          </ul>
        </Group>
      )}

      {skipped.length > 0 && (
        <Group title={ITEM_ROWS_TEXT.skipped}>
          <ul className={listClass}>
            {skipped.map((item) => (
              <li key={item.key} className={bodyText}>
                {item.name}
              </li>
            ))}
          </ul>
        </Group>
      )}

      {placed.notes.length > 0 && (
        <Group title={ITEM_ROWS_TEXT.notes}>
          <ul className={listClass}>
            {placed.notes.map((note, i) => (
              <li key={`${note.id}-${i}`} className={`flex flex-col gap-[var(--space-1)] ${bodyText}`}>
                <span className="font-mono text-[length:var(--type-code-size)]">{note.id}</span>
                {note.kind === 'message' ? (
                  <span>{note.message.text}</span>
                ) : (
                  <ul className={listClass}>
                    <Row placed={note.row} tense={tense} names={names} />
                  </ul>
                )}
              </li>
            ))}
          </ul>
        </Group>
      )}

      {placed.bundleWide.length > 0 && (
        <Group title={ITEM_ROWS_TEXT.bundleWide}>
          <ul className={listClass}>
            {placed.bundleWide.map((m, i) => (
              <li key={`b${i}`} className={bodyText}>
                {m.text}
              </li>
            ))}
          </ul>
        </Group>
      )}
    </CollectionState>
  )
}

export interface ItemsOutcomeUnknownProps {
  /** The places stored when Import was pressed; absent after a reload that lost them. */
  places: OutcomePlace[] | undefined
  /** Opens the chosen workspace's Team; offered only when the record names one (B1). */
  onOpenTeam?: () => void
  onStartOver: () => void
}

/**
 * The lost-answer screen (GB-14): names the stored places (or the generic
 * ones), never offers Import again and never cancels; stores nothing.
 */
export function ItemsOutcomeUnknown({ places, onOpenTeam, onStartOver }: ItemsOutcomeUnknownProps) {
  return (
    <div className="flex flex-col gap-[var(--space-3)]">
      <Callout variant="warning">
        <CalloutDescription>{outcomeUnknownText(places)}</CalloutDescription>
      </Callout>
      <div className="flex flex-wrap gap-[var(--space-2)]">
        {onOpenTeam && (
          <Button variant="outline" onClick={onOpenTeam}>
            Open Team
          </Button>
        )}
        <Button onClick={onStartOver}>{ITEM_ROWS_TEXT.startOver}</Button>
      </div>
    </div>
  )
}
