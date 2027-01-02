// itemRowsText — the texts the generic-row screens build themselves (epic
// #1094 landing 1, base spec r3 Part 3: "Action words", "Templates",
// "Outcome unknown", message-placement groups). Every other row text
// (details, left-out messages, exclude_effect, warnings) is written by the
// server and shown as sent.
//
// Open wording points (questions for the Chief Architect, FE1 report):
// - T1's second form ("… and {n} other …") leaves the noun open: "item"/"items".
// - T3 is named "count line" only: "{n} items" / "1 item", plus ", about
//   {size}" when a size is known.
// - replace/merge without target_name: "the existing item" (voice rule 12,
//   no empty slot).
// Outcome unknown follows base r7 Part 3 (stored places, generic fallback)
// and B6 r8 RQ5.
import type { PackageImportSummary } from '@/lib/api/packages'
import { formatBytes } from './shared'

/** The row actions the base contract names (r3 I16: no `skip`). */
export type ItemAction = 'export' | 'add' | 'replace' | 'merge' | 'removed' | 'restore'

/** Preview and review speak of what will happen; the result of what happened. */
export type ItemTense = 'planned' | 'done'

/** The kinds of agent the B1 screens label. */
export type AgentKind = 'main' | 'worker' | 'external_worker'

/** Where a result row's "Open" goes (PackageItemRow.open_target). */
export type OpenTarget = 'agent' | 'workspace' | 'skills' | 'mcp_servers'

export interface ActionWordOptions { // not-wire-format: in-browser text-builder options, never sent or received
  /** The new name when the item is renamed (proposed_name / final_name). */
  renamedTo?: string
  /** The existing item Replace or Merge acts on (target_name). */
  targetName?: string
}

const EXISTING_ITEM = 'the existing item'

/** Part 3 action words; `export` has none. */
export function actionWord(action: ItemAction, tense: ItemTense, opts: ActionWordOptions = {}): string | null {
  const planned = tense === 'planned'
  const target = opts.targetName || EXISTING_ITEM
  switch (action) {
    case 'add':
      if (opts.renamedTo) return planned ? `Will be added as ${opts.renamedTo}` : `Added as ${opts.renamedTo}`
      return planned ? 'Will be added' : 'Added'
    case 'replace':
      return planned ? `Will replace ${target}` : `Replaced ${target}`
    case 'merge':
      return planned ? `Will be merged into ${target}` : `Merged into ${target}`
    case 'removed':
      return 'Removed again'
    case 'restore':
      return 'Put back as it was'
    case 'export':
      return null
  }
}

function items(n: number): string {
  return n === 1 ? '1 item' : `${n} items`
}

/** Template T1: why a dependency was ticked; `names` are the rows that pulled it in. */
export function includedBecause(names: string[]): string | null {
  if (names.length === 0) return null
  if (names.length === 1) return `Included because ${names[0]} uses it.`
  const others = names.length - 1
  return `Included because ${names[0]} and ${others} other ${others === 1 ? 'item' : 'items'} use it.`
}

/** Template T3: the count line ("12 items, about 3.4 MB"). */
export function countLine(count: number, bytes?: number): string {
  return bytes === undefined ? items(count) : `${items(count)}, about ${formatBytes(bytes)}`
}

/** spec-b7 "After unticking": "{n} items left out." */
export function leftOutCountLine(count: number): string {
  return `${items(count)} left out.`
}

/** The row line for secrets to enter again (names only, never values). */
export function secretsToEnterAgain(names: string[]): string | null {
  return names.length === 0 ? null : `Enter again after import: ${names.join(', ')}`
}

/** The ID part of a ref ("<kind>:<id>", split at the first colon). */
export function refId(ref: string): string {
  const at = ref.indexOf(':')
  return at < 0 ? ref : ref.slice(at + 1)
}

const AGENT_KIND_LABELS: Record<AgentKind, string> = {
  main: 'Main',
  worker: 'Worker',
  external_worker: 'External worker',
}

export function agentKindLabel(kind: AgentKind): string {
  return AGENT_KIND_LABELS[kind]
}

/**
 * A place the outcome-unknown text names (base r7 Part 3). The page stores
 * these when Import is pressed, so they hold no item name, ID or secret; the
 * team place keeps the chosen workspace's name only.
 */
export type OutcomePlace = // not-wire-format: browser session record entry and text-builder input, never sent
  | { place: 'team'; workspace?: string }
  | { place: 'skills' | 'mcp' | 'workspaces' | 'agents' }

/** A preview row as the places builder reads it (ref, open_target, requires). */
export interface PlaceRow { // not-wire-format: view of a generated preview row, never sent
  ref: string
  openTarget?: OpenTarget
  requires?: string[]
}

function samePlace(a: OutcomePlace, b: OutcomePlace): boolean {
  return a.place === b.place && (a.place !== 'team' || (b.place === 'team' && a.workspace === b.workspace))
}

/**
 * The places to check after a lost import answer, from the preview rows'
 * open_target, each once, in first-appearance order. An agent joins the Team
 * of the chosen workspace (or the default one), unless a bundled workspace
 * row requires it: it then joins that workspace, named under Workspaces
 * (B6 RQ5), never under the chosen workspace.
 */
export function outcomeUnknownPlaces(rows: PlaceRow[], teamWorkspaceName?: string): OutcomePlace[] {
  const bundledTeam = new Set<string>()
  for (const row of rows) {
    if (row.openTarget === 'workspace') for (const ref of row.requires ?? []) bundledTeam.add(ref)
  }
  const places: OutcomePlace[] = []
  for (const row of rows) {
    let place: OutcomePlace
    switch (row.openTarget) {
      case undefined:
        continue
      case 'agent':
        if (bundledTeam.has(row.ref)) place = { place: 'workspaces' }
        else place = teamWorkspaceName ? { place: 'team', workspace: teamWorkspaceName } : { place: 'team' }
        break
      case 'skills':
        place = { place: 'skills' }
        break
      case 'mcp_servers':
        place = { place: 'mcp' }
        break
      case 'workspace':
        place = { place: 'workspaces' }
        break
    }
    if (!places.some((p) => samePlace(p, place))) places.push(place)
  }
  return places
}

function placeLabel(p: OutcomePlace): string {
  switch (p.place) {
    case 'team':
      return `the Team of ${p.workspace || 'your default workspace'}`
    case 'skills':
      return 'Skills'
    case 'mcp':
      return 'Skills, MCP servers'
    case 'workspaces':
      return 'Workspaces'
    case 'agents':
      return 'Agents'
  }
}

function joinPlaces(labels: string[]): string {
  if (labels.length === 1) return labels[0]
  return `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}`
}

const OUTCOME_UNKNOWN_LEAD = 'The result is not known. Do not import the file again yet.'
const GENERIC_PLACES: OutcomePlace[] = [{ place: 'agents' }, { place: 'skills' }, { place: 'workspaces' }]

/** The outcome-unknown text; with no stored place, the generic safe places. */
export function outcomeUnknownText(places: OutcomePlace[] | undefined): string {
  const named = places && places.length > 0 ? places : GENERIC_PLACES
  return `${OUTCOME_UNKNOWN_LEAD} Check ${joinPlaces(named.map(placeLabel))} to see whether the items arrived.`
}

function itemsWere(n: number): string {
  return n === 1 ? '1 item was' : `${n} items were`
}

/** spec-b8 "Undo window", in the wireframe date form ("10 Dec 2026"; never the wire string). */
export function undoUntilText(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return `You can undo this import until ${iso}.`
  const day = date.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
  return `You can undo this import until ${day}.`
}

/** The same changed-item count for both Undo entry points. */
export function importChangeCount(row: PackageImportSummary): number {
  return Object.values(row.counts).reduce((sum, n) => sum + n, 0)
}

const UNDO_KIND_NAMES = new Map([
  ['agent', 'Agent'], ['workspace', 'Workspace'], ['skill', 'Skill'],
  ['connector', 'MCP server'], ['agent_memory', 'Memory'],
  ['work_files', 'Work files'], ['knowledge', 'Knowledge base'],
])

export function undoItemName(item: { name: string; kind: string }): string {
  const kind = UNDO_KIND_NAMES.get(item.kind) ?? 'Item'
  if (!item.name) return kind
  if (item.name === kind || item.name.startsWith(`${kind} of `)) return item.name
  return `${item.name} (${kind})`
}

/** spec-b8 "Undo button / confirm", naming the number of items (B8R-27). */
export function undoConfirmText(count: number): string {
  return `This takes back the ${items(count)} this import added or changed. Items you changed since are kept.`
}

/** spec-b8 "Undo, partly"; with nothing kept only the first sentence. */
export function undoOutcomeText(putBack: number, kept: string[]): string {
  const lead = `${itemsWere(putBack)} put back.`
  if (kept.length === 0) return lead
  const why =
    kept.length === 1
      ? 'it changed after the import or holds something that did'
      : 'they changed after the import or hold something that did'
  return `${lead} ${itemsWere(kept.length)} kept because ${why}: ${kept.join(', ')}.`
}

const KEPT_FILE_PREFIX = 'unverified_addition:'

/**
 * The files an undo kept and lists by their place (the answer's leftovers,
 * "unverified_addition:<ref>/<path>"; the ref never holds a "/"): each path
 * with the name its item has in the answer. count is the full number, the list
 * holds at most 50. Undefined when there is none.
 */
export function undoKeptFilesText(
  leftovers: string[] | undefined,
  count: number | undefined,
  items: readonly { ref: string; name: string }[],
): string | undefined {
  const names = new Map(items.map((item) => [item.ref, item.name]))
  const files = (leftovers ?? [])
    .filter((entry) => entry.startsWith(KEPT_FILE_PREFIX))
    .map((entry) => {
      const rest = entry.slice(KEPT_FILE_PREFIX.length)
      const slash = rest.indexOf('/')
      const name = names.get(rest.slice(0, slash))
      const path = rest.slice(slash + 1)
      return name ? `${path} (${name})` : path
    })
  if (files.length === 0) return undefined
  const rest = Math.max(0, (count ?? 0) - (leftovers?.length ?? 0))
  const more = rest > 0 ? ` and ${rest} more` : ''
  return files.length + rest === 1
    ? `This file was kept too: ${files[0]}. Check it, and delete it yourself if you don't need it.`
    : `These files were kept too: ${files.join(', ')}${more}. Check them, and delete the ones you don't need yourself.`
}

/** Fixed group headings and state texts. */
export const ITEM_ROWS_TEXT = {
  leftOut: 'Left out',
  skipped: 'Skipped',
  notes: 'Notes',
  bundleWide: 'Warnings',
  loading: 'Loading your items…',
  loadFailed: 'Your items could not be loaded.',
  nothingToExport: 'Nothing to export yet.',
  startOver: 'Start over',
  undoConfirmTitle: 'Undo this import?',
} as const

/** The Undo confirm button says what happens (wireframe v2.3 screen 8): "Undo 14 items". */
export function undoButtonText(count: number): string {
  return `Undo ${items(count)}`
}
