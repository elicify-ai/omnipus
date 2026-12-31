// exportChosen — the Chosen list rules of the export picker, version B (#1094 step 4;
// wireframe v2.6 approved by the founder 4 Dec 2026 09:49Z; CA ruling 68).
//
// Version B: the person adds items with "Add to export" to a Chosen list. Each
// chosen item is a root of the one export selection (exportSelection.ts); what
// comes with it is read from the catalog (its own parts by owner, what it uses
// by requires, ruling 54 and 68 (3)), never worked out on the page. A part can
// be left out (an exclusion, or an owned row unticked) and added back.
//
// Pure: every function takes the catalog and the selection and returns a new value.
import type { PackageCatalog } from '@/lib/api/packages'
import { filenameItems, rowState, untickRow, type ExportSelection } from './exportSelection'

type Item = PackageCatalog['items'][number]

/** One export takes at most this many chosen items (contract roots maxItems, CA ruling 68 (1)). */
export const MAX_CHOSEN = 500

/** One row under a chosen item: a part of it or something it uses. */
export interface ChosenPart { // not-wire-format: page state
  ref: string
  name: string
  kind: string
  /** 0 under the chosen item; 1 under an agent the chosen workspace brings. */
  depth: number
  /** The name of the item this row comes with (for "Remove X of Y" and "Left out"). */
  ownerName: string
  /** Whether it goes into the file (false: left out). */
  inFile: boolean
  /** Set only on a row that cannot be exported: why (the server's sentence, may be empty). */
  blocked?: string
}

export type HitStatus = { state: 'free' } | { state: 'chosen' } | { state: 'comes_with'; with: string } // not-wire-format: page state

/** One match of the Add to export search. */
export interface SearchHit { // not-wire-format: page state
  ref: string
  name: string
  kind: string
  /** For an agent: the workspace it is in. */
  where?: string
  /** The first eight characters of the item ID, only when another offered item of the same kind has the same name (FR-016). */
  idPrefix?: string
  status: HitStatus
}

const AGENT = 'agent'
const WORKSPACE = 'workspace'

function itemOf(catalog: PackageCatalog, ref: string): Item | undefined {
  return catalog.items.find((i) => i.ref === ref)
}

function rootEligible(catalog: PackageCatalog, it: Item): boolean {
  return it.owner === undefined && catalog.kinds.some((k) => k.kind === it.kind && k.root_eligible === true)
}

function isMemory(catalog: PackageCatalog, it: Item): boolean {
  return catalog.kinds.find((k) => k.kind === it.kind)?.include_option === 'memory'
}

/** The row name: the memory part is "Agent memory" under an agent and "Shared memory" under a workspace (founder 4 Dec). */
export function partName(catalog: PackageCatalog, it: Item): string {
  if (it.owner !== undefined && isMemory(catalog, it)) {
    const ownerKind = itemOf(catalog, it.owner)?.kind
    if (ownerKind === AGENT) return 'Agent memory'
    if (ownerKind === WORKSPACE) return 'Shared memory'
  }
  // The server names a workspace's parts with their owner ("Work files of
  // Research"); every place that shows a part names the owner itself.
  const ownerName = it.owner !== undefined ? itemOf(catalog, it.owner)?.name : undefined
  if (ownerName !== undefined && it.name.endsWith(` of ${ownerName}`)) return it.name.slice(0, -` of ${ownerName}`.length)
  return it.name
}

function part(catalog: PackageCatalog, sel: ExportSelection, it: Item, depth: number, ownerName: string): ChosenPart {
  return {
    ref: it.ref,
    name: partName(catalog, it),
    kind: it.kind,
    depth,
    ownerName,
    inFile: rowState(catalog, sel, it.ref).ticked,
    ...(it.exportable ? {} : { blocked: it.reason ?? '' }),
  }
}

/** An item's own parts (by owner), then what it uses (by requires), each known; a row that cannot be exported stays, marked blocked. */
function directParts(catalog: PackageCatalog, owner: Item): Item[] {
  const own = catalog.items.filter((i) => i.owner === owner.ref && i.everything_only !== true)
  const uses = owner.requires.map((ref) => itemOf(catalog, ref)).filter((i): i is Item => i !== undefined)
  return [...own, ...uses]
}

/**
 * What comes with a chosen item, in order: its own parts, then what it uses;
 * an agent it brings lists that agent's parts one level deeper, unless the
 * agent itself is left out.
 */
export function chosenParts(catalog: PackageCatalog, sel: ExportSelection, rootRef: string): ChosenPart[] {
  const root = itemOf(catalog, rootRef)
  if (!root || !root.exportable) return []
  const out: ChosenPart[] = []
  for (const it of directParts(catalog, root)) {
    const row = part(catalog, sel, it, 0, root.name)
    out.push(row)
    if (it.kind === AGENT && row.inFile) {
      for (const sub of directParts(catalog, it)) out.push(part(catalog, sel, sub, 1, it.name))
    }
  }
  return out
}

/** Leave one part out: an owned part is unticked, anything else is excluded. */
export function leaveOut(catalog: PackageCatalog, sel: ExportSelection, ref: string): ExportSelection {
  const it = itemOf(catalog, ref)
  if (!it || !rowState(catalog, sel, ref).ticked) return sel
  if (it.owner !== undefined) return untickRow(catalog, sel, ref)
  if (sel.exclude.includes(ref)) return sel
  return { ...sel, exclude: [...sel.exclude, ref] }
}

/** Add a left-out part back, exactly as before (it does not become a chosen item). */
export function addBack(catalog: PackageCatalog, sel: ExportSelection, ref: string): ExportSelection {
  const it = itemOf(catalog, ref)
  if (!it) return sel
  if (it.owner !== undefined) return { ...sel, owned: { ...sel.owned, [ref]: true } }
  return { ...sel, exclude: sel.exclude.filter((r) => r !== ref) }
}

/** How many more items can be chosen. */
export function roomLeft(sel: ExportSelection): number {
  return Math.max(0, MAX_CHOSEN - sel.roots.length)
}

/** Add items to the Chosen list, in order, once each; nothing is added when they do not all fit. */
export function addChosen(catalog: PackageCatalog, sel: ExportSelection, refs: string[]): ExportSelection {
  const fresh: string[] = []
  for (const ref of refs) {
    const it = itemOf(catalog, ref)
    if (!it || !it.exportable || !rootEligible(catalog, it)) continue
    if (sel.roots.includes(ref) || fresh.includes(ref)) continue
    fresh.push(ref)
  }
  if (fresh.length === 0 || fresh.length > roomLeft(sel)) return sel
  // A chosen workspace brings its own parts (memory, knowledge, work files),
  // each listed under it and each can be left out (version B; ruling 53 R2,
  // the same as opening Export from the workspace page).
  const owned = { ...sel.owned }
  for (const ref of fresh) {
    if (itemOf(catalog, ref)?.kind !== WORKSPACE) continue
    for (const p of catalog.items) if (p.owner === ref && p.exportable && p.everything_only !== true) owned[p.ref] = true
  }
  return { ...sel, roots: [...sel.roots, ...fresh], exclude: sel.exclude.filter((r) => !fresh.includes(r)), owned }
}

/** Remove a chosen item; the choices about its parts go with it. */
export function removeChosen(catalog: PackageCatalog, sel: ExportSelection, ref: string): ExportSelection {
  if (!sel.roots.includes(ref)) return sel
  return untickRow(catalog, sel, ref)
}

/** Count travelling rows, or only those counted by the filename. */
export function fileCount(catalog: PackageCatalog, sel: ExportSelection, basis: 'rows' | 'filename' = 'rows'): number {
  const included = catalog.items.filter((i) => i.exportable && rowState(catalog, sel, i.ref).ticked)
  return (basis === 'filename' ? filenameItems(included) : included).length
}

/** The workspace an agent is in: the workspace whose requires lists it (ruling 54). */
function workspaceOf(catalog: PackageCatalog, agentRef: string): Item | undefined {
  return catalog.items.find((i) => i.kind === WORKSPACE && i.requires.includes(agentRef))
}

/** The chosen item a row comes with, if it is in the file because of one. */
function comesWith(catalog: PackageCatalog, sel: ExportSelection, ref: string): string | undefined {
  for (const root of sel.roots) {
    if (root === ref) continue
    const seen = new Set<string>()
    const queue = [root]
    while (queue.length > 0) {
      const next = queue.shift() as string
      if (seen.has(next)) continue
      seen.add(next)
      const it = itemOf(catalog, next)
      if (!it) continue
      if (next !== root && next === ref) return itemOf(catalog, root)?.name
      queue.push(...it.requires)
    }
  }
  return undefined
}

/** Items of their own that cannot be exported and match the search: shown with their reason, never offered. */
export function blockedHits(catalog: PackageCatalog, query: string, kind: string): Item[] {
  const q = query.trim().toLowerCase()
  return catalog.items.filter(
    (i) => !i.exportable && rootEligible(catalog, i) && (kind === 'all' || i.kind === kind) && (q === '' || i.name.toLowerCase().includes(q)),
  )
}

/** The Add to export search: exportable items that can be chosen, by part of the name (any case) and kind. */
export function searchHits(catalog: PackageCatalog, sel: ExportSelection, query: string, kind: string): SearchHit[] {
  const q = query.trim().toLowerCase()
  const offered = catalog.items.filter((i) => i.exportable && rootEligible(catalog, i))
  // Counted over every offered item, not only the matches, so a label does not change while typing.
  const sameName = new Map<string, number>()
  for (const i of offered) sameName.set(`${i.kind}:${i.name}`, (sameName.get(`${i.kind}:${i.name}`) ?? 0) + 1)
  return offered
    .filter((i) => kind === 'all' || i.kind === kind)
    .filter((i) => q === '' || i.name.toLowerCase().includes(q))
    .map((i) => {
      const via = sel.roots.includes(i.ref) ? undefined : comesWith(catalog, sel, i.ref)
      const status: HitStatus = sel.roots.includes(i.ref) ? { state: 'chosen' } : via !== undefined ? { state: 'comes_with', with: via } : { state: 'free' }
      const ws = i.kind === AGENT ? workspaceOf(catalog, i.ref) : undefined
      const twin = (sameName.get(`${i.kind}:${i.name}`) ?? 0) > 1
      return { ref: i.ref, name: i.name, kind: i.kind, ...(ws ? { where: ws.name } : {}), ...(twin ? { idPrefix: i.id.slice(0, 8) } : {}), status }
    })
}
