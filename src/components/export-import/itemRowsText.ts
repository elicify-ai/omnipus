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
// - Outcome unknown: the spec's "We could not tell …" breaks omnipus-voice
//   rule 1 (no "we" outside a chat); built as "It is not known …".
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
 * The places to check after a lost import answer, from the preview rows'
 * open_target, each once, in first-appearance order. Agents join the Team of
 * the chosen workspace (or the default one).
 */
export function outcomeUnknownPlaces(targets: Array<OpenTarget | undefined>, teamWorkspaceName?: string): string[] {
  const places: string[] = []
  for (const target of targets) {
    if (!target) continue
    const place =
      target === 'agent'
        ? `the Team of ${teamWorkspaceName || 'your default workspace'}`
        : target === 'skills'
          ? 'Skills'
          : target === 'mcp_servers'
            ? 'Skills, MCP servers'
            : 'Workspaces'
    if (!places.includes(place)) places.push(place)
  }
  return places
}

function joinPlaces(places: string[]): string {
  if (places.length === 1) return places[0]
  return `${places.slice(0, -1).join(', ')} and ${places[places.length - 1]}`
}

const OUTCOME_UNKNOWN_LEAD = "It is not known whether the import finished. Don't import the file again yet."

/** The outcome-unknown text (GB-14). No place: the lead alone, never an empty slot. */
export function outcomeUnknownText(places: string[]): string {
  if (places.length === 0) return OUTCOME_UNKNOWN_LEAD
  return `${OUTCOME_UNKNOWN_LEAD} Check ${joinPlaces(places)} to see whether the items arrived.`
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
} as const
