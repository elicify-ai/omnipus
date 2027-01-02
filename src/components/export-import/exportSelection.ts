// exportSelection — the one export selection of the page, its rules and the
// pick list tree (FE1, epic #1094 landing 1; spec B7U-03, B7U-05, B7U-06,
// B7U-11 "Wizard selection state" and "Tick events", B7U-12; founder Q4 B and
// v2.2 feedback; CA rulings 30, 53 and 54).
//
// Pure: every function takes the catalog and the selection and returns a new
// value. Roots, exclusions and owned-row choices are kept apart; derived rows
// are recomputed from the catalog's requires closure of the roots after every
// event, because the rendered rows cannot rebuild that difference.
//
// Owned rows (memory, knowledge, work files) are child rows of their owner
// (ruling 54). Without a choice of the person, a row is ticked when:
//   - Everything: its option is in scopes[everything].default_types (Q130 A);
//   - Pick: its owner is an agent (Memory comes with the agent, ruling 54);
//     a workspace's own parts start unticked (Q4 B), except when the export
//     was opened from that workspace's page (ruling 53 R2).
// toRequest turns the ticked owned rows into types plus exclusions.
import type { PackageCatalog, PackageExportPlanRequest } from '@/lib/api/packages'

/** The one export selection of the page (B7U-11). Roots, exclusions and owned-row choices are kept apart. */
export interface ExportSelection { // not-wire-format: page state, sent only through toRequest
  scope: 'pick' | 'everything'
  roots: string[]
  /** Root-eligible rows left out (Everything, or a derived row in Pick). */
  exclude: string[]
  /** Owned rows (memory, knowledge, work files) the person ticked (true) or unticked (false). */
  owned: Record<string, boolean>
}

export interface StartResult { // not-wire-format: page state
  selection: ExportSelection
  /** The preselected item is not in the catalog or cannot be exported. */
  preselectMissing: boolean
  /** Why a missing preselect cannot be used; undefined when nothing is missing (CA rulings 193 and 194). */
  preselectProblem?: PreselectProblem
}

/**
 * Why a preselect cannot be used (CA rulings 193 and 194; PackageCatalog
 * lists no built-in item, and lists an item it cannot export with a reason):
 * - refused: an agent the catalog lists with exportable false; its reason is shown.
 * - absent_agent: an `agent:<id>` the catalog does not list; the agents list decides
 *   between a built-in agent and one that no longer exists.
 * - gone: anything else (another kind, a malformed address such as `agent:`, an owned part).
 */
export type PreselectProblem = // not-wire-format: page state
  | { kind: 'refused'; reason?: string }
  | { kind: 'absent_agent'; id: string }
  | { kind: 'gone' }

function preselectProblem(catalog: PackageCatalog, preselect: string): PreselectProblem {
  const it = itemOf(catalog, preselect)
  if (it && it.kind === AGENT && it.owner === undefined && !it.exportable) return { kind: 'refused', reason: it.reason }
  const agentId = /^agent:(.+)$/.exec(preselect)?.[1]
  if (!it && agentId !== undefined) return { kind: 'absent_agent', id: agentId }
  return { kind: 'gone' }
}

export interface RowState { // not-wire-format: page state
  ticked: boolean
  disabled: boolean
  /** Ticked only because a chosen item needs it (Pick). */
  derived: boolean
}

/** One line of the pick list: an item (ref) or a heading group (no ref). */
export interface TreeNode { // not-wire-format: page state
  key: string
  ref?: string
  label: string
  /** Why the item cannot be exported (catalog reason). */
  reason?: string
  /** The kind, where the name alone does not say it (a skill under an agent; a work-root knowledge base). */
  tag?: string
  children: TreeNode[]
}

export type GroupState = 'checked' | 'mixed' | 'unchecked' // not-wire-format: page state

type Item = PackageCatalog['items'][number]
export type IncludeType = 'memory' | 'knowledge' | 'files'

export const INCLUDE_TYPES: readonly IncludeType[] = ['memory', 'knowledge', 'files']
// The kinds the founder's grouping names (v2.2 feedback; ruling 53 names them too).
const AGENT = 'agent'
const WORKSPACE = 'workspace'

export const EXPORT_TREE_TEXT = {
  noWorkspace: 'Not in a workspace',
} as const

function itemOf(catalog: PackageCatalog, ref: string): Item | undefined {
  return catalog.items.find((i) => i.ref === ref)
}

function rootEligible(catalog: PackageCatalog, it: Item): boolean {
  return it.owner === undefined && catalog.kinds.some((k) => k.kind === it.kind && k.root_eligible === true)
}

/** The include option a kind belongs to (memory, knowledge, files), or undefined for an item of its own. */
export function includeTypeOf(catalog: PackageCatalog, kind: string): IncludeType | undefined {
  const option = catalog.kinds.find((k) => k.kind === kind)?.include_option
  return INCLUDE_TYPES.find((t) => t === option)
}

function includeOptionOf(catalog: PackageCatalog, it: Item): IncludeType | undefined {
  return includeTypeOf(catalog, it.kind)
}

/** The catalog defaults for Everything when the request names no parts. */
function everythingTypes(catalog: PackageCatalog): readonly string[] {
  return catalog.scopes.find((s) => s.scope === 'everything')?.default_types ?? []
}

function optionAvailable(catalog: PackageCatalog, type: IncludeType | undefined): boolean {
  return type !== undefined && catalog.options.some((o) => o.type === type && o.available)
}

/** The Pick closure: the roots and what they require (exportable, not excluded), each once. */
function pickClosure(catalog: PackageCatalog, sel: ExportSelection): { closure: Set<string>; derived: Set<string> } {
  const closure = new Set<string>()
  const derived = new Set<string>()
  const queue: Array<{ ref: string; root: boolean }> = sel.roots.map((ref) => ({ ref, root: true }))
  while (queue.length > 0) {
    const next = queue.shift() as { ref: string; root: boolean }
    const it = itemOf(catalog, next.ref)
    if (!it || !it.exportable) continue
    if (!next.root) {
      if (sel.exclude.includes(next.ref)) continue
      derived.add(next.ref)
    }
    if (closure.has(next.ref)) continue
    closure.add(next.ref)
    for (const req of it.requires) queue.push({ ref: req, root: false })
  }
  return { closure, derived }
}

/**
 * A part whose owner the catalog does not list: the memory of a built-in
 * agent. The agent itself never goes into a file, so only a full backup takes
 * the part along, and the normal choice has no row for it.
 */
export function ownerUnlisted(catalog: PackageCatalog, it: Item): boolean {
  return it.owner !== undefined && itemOf(catalog, it.owner) === undefined
}

/** Whether a root-eligible row is ticked (an owner for owned rows). */
function travels(catalog: PackageCatalog, sel: ExportSelection, ref: string, closure?: Set<string>): boolean {
  const it = itemOf(catalog, ref)
  if (!it || !it.exportable || !rootEligible(catalog, it)) return false
  if (sel.scope === 'everything') return !sel.exclude.includes(ref)
  return (closure ?? pickClosure(catalog, sel).closure).has(ref)
}

/** An owned row's tick when the person has not chosen (see the file comment). */
function ownedDefault(catalog: PackageCatalog, sel: ExportSelection, it: Item, type: IncludeType): boolean {
  if (sel.scope === 'everything') {
    return everythingTypes(catalog).includes(type)
  }
  return itemOf(catalog, it.owner as string)?.kind === AGENT
}

/** Whether the owner of an owned row goes along; an unlisted owner counts in a full backup only. */
function ownerGoes(catalog: PackageCatalog, sel: ExportSelection, it: Item, closure?: Set<string>): boolean {
  // A part only a full backup carries is no choice anywhere else.
  if (it.everything_only === true && sel.scope !== 'everything') return false
  if (ownerUnlisted(catalog, it)) return sel.scope === 'everything'
  return travels(catalog, sel, it.owner as string, closure)
}

function ownedTicked(catalog: PackageCatalog, sel: ExportSelection, it: Item, closure?: Set<string>): { ticked: boolean; enabled: boolean } {
  const type = includeOptionOf(catalog, it)
  const enabled = optionAvailable(catalog, type) && ownerGoes(catalog, sel, it, closure)
  if (!enabled) return { ticked: false, enabled }
  return { ticked: sel.owned[it.ref] ?? ownedDefault(catalog, sel, it, type as IncludeType), enabled }
}

function startPick(): ExportSelection {
  return { scope: 'pick', roots: [], exclude: [], owned: {} }
}

export function startSelection(
  catalog: PackageCatalog,
  address: { scope?: string; preselect?: string },
): StartResult {
  if (address.scope === 'everything') {
    return { selection: { scope: 'everything', roots: [], exclude: [], owned: {} }, preselectMissing: false }
  }
  if (!address.preselect) return { selection: startPick(), preselectMissing: false }
  const it = itemOf(catalog, address.preselect)
  if (!it || !it.exportable || !rootEligible(catalog, it)) {
    return { selection: startPick(), preselectMissing: true, preselectProblem: preselectProblem(catalog, address.preselect) }
  }
  const owned: Record<string, boolean> = {}
  // Opened from a workspace's page: its own parts come too (ruling 53 R2).
  if (it.kind === WORKSPACE) {
    for (const part of catalog.items) if (part.owner === it.ref && part.everything_only !== true) owned[part.ref] = true
  }
  return { selection: { scope: 'pick', roots: [it.ref], exclude: [], owned }, preselectMissing: false }
}

export function rowState(catalog: PackageCatalog, sel: ExportSelection, ref: string): RowState {
  const it = itemOf(catalog, ref)
  if (!it || !it.exportable) return { ticked: false, disabled: true, derived: false }
  if (it.owner !== undefined) {
    const { ticked, enabled } = ownedTicked(catalog, sel, it)
    return { ticked, disabled: !enabled, derived: false }
  }
  if (!rootEligible(catalog, it)) return { ticked: false, disabled: true, derived: false }
  if (sel.scope === 'everything') return { ticked: !sel.exclude.includes(ref), disabled: false, derived: false }
  const { closure, derived } = pickClosure(catalog, sel)
  return { ticked: closure.has(ref), disabled: false, derived: derived.has(ref) }
}

const without = (list: string[], ref: string) => list.filter((r) => r !== ref)
const withRef = (list: string[], ref: string) => (list.includes(ref) ? list : [...list, ref])

/** Drops the person's choices for the owned rows of an owner that no longer travels. */
function dropOrphanChoices(catalog: PackageCatalog, sel: ExportSelection): ExportSelection {
  const closure = sel.scope === 'pick' ? pickClosure(catalog, sel).closure : undefined
  const owned: Record<string, boolean> = {}
  for (const [ref, on] of Object.entries(sel.owned)) {
    const it = itemOf(catalog, ref)
    if (it?.owner !== undefined && ownerGoes(catalog, sel, it, closure)) owned[ref] = on
  }
  return { ...sel, owned }
}

export function tickRow(catalog: PackageCatalog, sel: ExportSelection, ref: string): ExportSelection {
  const state = rowState(catalog, sel, ref)
  if (state.disabled || state.ticked) return sel
  const it = itemOf(catalog, ref) as Item
  if (it.owner !== undefined) return { ...sel, owned: { ...sel.owned, [ref]: true } }
  if (sel.scope === 'everything') return { ...sel, exclude: without(sel.exclude, ref) }
  // Pick: a root (also the retick of an excluded derived row, which then survives its origin).
  return { ...sel, roots: withRef(sel.roots, ref), exclude: without(sel.exclude, ref) }
}

export function untickRow(catalog: PackageCatalog, sel: ExportSelection, ref: string): ExportSelection {
  const state = rowState(catalog, sel, ref)
  if (state.disabled || !state.ticked) return sel
  const it = itemOf(catalog, ref) as Item
  if (it.owner !== undefined) return { ...sel, owned: { ...sel.owned, [ref]: false } }
  if (sel.scope === 'everything') return dropOrphanChoices(catalog, { ...sel, exclude: withRef(sel.exclude, ref) })
  if (sel.roots.includes(ref)) return dropOrphanChoices(catalog, { ...sel, roots: without(sel.roots, ref) })
  // Pick, derived only.
  return dropOrphanChoices(catalog, { ...sel, exclude: withRef(sel.exclude, ref) })
}

/** Match the server's filename: count top-level items, or the memories in a backup with no top-level items. */
export function filenameItems<T extends { owner?: string }>(included: readonly T[]): readonly T[] {
  const roots = included.filter((item) => !item.owner)
  return roots.length > 0 ? roots : included
}

export function canExport(catalog: PackageCatalog, sel: ExportSelection): boolean {
  const closure = sel.scope === 'pick' ? pickClosure(catalog, sel).closure : undefined
  if (catalog.items.some((i) => travels(catalog, sel, i.ref, closure))) return true
  // A full backup of an install without own items still holds the built-in agents' memories.
  return catalog.items.some((i) => ownerUnlisted(catalog, i) && rowState(catalog, sel, i.ref).ticked)
}

function toElementRef(it: Item): { type: string; id: string } {
  return { type: it.kind, id: it.id }
}

/** Is `ref` required by a row that travels (Pick cleanup before sending). */
function requiredByClosure(catalog: PackageCatalog, closure: Set<string>, ref: string): boolean {
  for (const from of closure) if (itemOf(catalog, from)?.requires.includes(ref)) return true
  return false
}

/**
 * The rows that cannot be exported and that the server would take along
 * unless the request leaves them out: one such row refuses the whole export
 * (spec export-memory-and-full-backup FR-9, FR-11).
 * - an agent: Everything takes every own agent; in Pick a workspace brings its members;
 * - a part of an owner that goes along, whether or not the export takes its
 *   type: the server then names it with its real reason, and it stays out
 *   even if it can be read again by the time of the export. The owner of a
 *   built-in agent's memory is not in the list; it goes along in a full backup.
 * Not here, because the server has them in no selection and refuses their
 * exclusion: any other kind under Everything (it skips them itself).
 */
function refusedRows(catalog: PackageCatalog, sel: ExportSelection, closure: Set<string> | undefined): Item[] {
  return catalog.items.filter((it) => {
    if (it.exportable) return false
    if (it.owner !== undefined) return includeOptionOf(catalog, it) !== undefined && ownerGoes(catalog, sel, it, closure)
    if (closure === undefined) return it.kind === AGENT
    return requiredByClosure(catalog, closure, it.ref)
  })
}

/** Whether something that can own a part of this type goes along. */
function ownerOfTypeGoes(catalog: PackageCatalog, sel: ExportSelection, type: IncludeType): boolean {
  const kinds = catalog.options.find((o) => o.type === type)?.owner_kinds ?? []
  return catalog.items.some((it) => kinds.includes(it.kind) && travels(catalog, sel, it.ref))
}

export function toRequest(catalog: PackageCatalog, sel: ExportSelection): PackageExportPlanRequest {
  const closure = sel.scope === 'pick' ? pickClosure(catalog, sel).closure : undefined
  // Owned rows: the parts sent are the options with a ticked row; a row of a
  // sent option that is unticked under a travelling owner is excluded.
  const ownedRows = catalog.items
    .filter((i) => i.owner !== undefined && i.exportable)
    .map((i) => ({ it: i, type: includeOptionOf(catalog, i), ...ownedTicked(catalog, sel, i, closure) }))
    .filter((r) => r.enabled)
  // A full backup takes each of its parts unless the person left it out. A
  // part without a row in this list still goes along: the file can hold more
  // of it than the list shows, so its absence here is not a choice.
  const types = INCLUDE_TYPES.filter((t) => {
    const rows = ownedRows.filter((r) => r.type === t)
    if (rows.length > 0) return rows.some((r) => r.ticked)
    return sel.scope === 'everything' && everythingTypes(catalog).includes(t) && optionAvailable(catalog, t) && ownerOfTypeGoes(catalog, sel, t)
  })
  // An unticked memory is excluded by name even when no memory is sent, so
  // the download step can say whose memory is not in the file.
  const ownedExclude = ownedRows
    .filter((r) => !r.ticked && r.type !== undefined && (types.includes(r.type) || (sel.scope === 'pick' && r.type === 'memory')))
    .map((r) => r.it)
  const rowExclude = sel.exclude
    .map((ref) => itemOf(catalog, ref))
    .filter((it): it is Item => it !== undefined && rootEligible(catalog, it))
    .filter((it) => sel.scope === 'everything' || (closure !== undefined && requiredByClosure(catalog, closure, it.ref)))
  // Everything names its parts only after a change; until then the server's default applies.
  const chosen = Object.keys(sel.owned).length > 0
  const refused = refusedRows(catalog, sel, closure).filter((it) => !rowExclude.includes(it))
  const exclude = [...rowExclude, ...ownedExclude, ...refused].map(toElementRef)

  if (sel.scope === 'everything') {
    return { scope: 'everything', agent_ids: [], exclude, ...(chosen ? { types } : {}) }
  }
  const agentIds: string[] = []
  const roots: Array<{ type: string; id: string }> = []
  for (const ref of sel.roots) {
    const it = itemOf(catalog, ref)
    if (!it) continue
    if (it.kind === AGENT) agentIds.push(it.id)
    else roots.push(toElementRef(it))
  }
  return { scope: 'pick', agent_ids: agentIds, roots, exclude, types }
}

// ---- The pick list tree (founder v2.2 feedback, ruling 54) ----

function itemNode(it: Item, children: TreeNode[]): TreeNode {
  return { key: it.ref, ref: it.ref, label: it.name, ...(it.exportable ? {} : { reason: it.reason }), children }
}

function kindLabel(catalog: PackageCatalog, kind: string): string | undefined {
  return catalog.kinds.find((k) => k.kind === kind)?.label_one
}

/** An owner's parts; a part whose name is not its kind carries the kind (BE1 review: work-root knowledge vs Work files). */
function ownedNodes(catalog: PackageCatalog, ownerRef: string): TreeNode[] {
  return catalog.items
    .filter((i) => i.owner === ownerRef && i.everything_only !== true)
    .map((i) => {
      const tag = kindLabel(catalog, i.kind)
      return { ...itemNode(i, []), ...(tag !== undefined && tag !== i.name ? { tag } : {}) }
    })
}

/** An agent with what it uses (its requires) and its own parts (Memory). */
function agentNode(catalog: PackageCatalog, agent: Item): TreeNode {
  const uses = agent.requires
    .map((ref) => itemOf(catalog, ref))
    .filter((it): it is Item => it !== undefined)
    .map((it) => {
      const tag = kindLabel(catalog, it.kind)
      return { ...itemNode(it, []), ...(tag !== undefined ? { tag } : {}) }
    })
  return itemNode(agent, [...uses, ...ownedNodes(catalog, agent.ref)])
}

/**
 * Workspaces first, each with its agents and its own parts; then agents in no
 * workspace under one heading; then every other root-eligible kind under its
 * own heading (skills and MCP servers can be picked on their own).
 */
export function buildTree(catalog: PackageCatalog): TreeNode[] {
  const roots = catalog.items.filter((i) => i.owner === undefined)
  const workspaces = roots.filter((i) => i.kind === WORKSPACE)
  const agents = roots.filter((i) => i.kind === AGENT)
  const inWorkspace = new Set(workspaces.flatMap((w) => w.requires))

  const tree: TreeNode[] = workspaces.map((w) =>
    itemNode(w, [
      ...w.requires
        .map((ref) => agents.find((a) => a.ref === ref))
        .filter((a): a is Item => a !== undefined)
        .map((a) => agentNode(catalog, a)),
      ...ownedNodes(catalog, w.ref),
    ]),
  )
  const loose = agents.filter((a) => !inWorkspace.has(a.ref))
  if (loose.length > 0) {
    tree.push({ key: 'group:no-workspace', label: EXPORT_TREE_TEXT.noWorkspace, children: loose.map((a) => agentNode(catalog, a)) })
  }
  for (const kind of catalog.kinds) {
    if (kind.kind === AGENT || kind.kind === WORKSPACE || kind.root_eligible !== true) continue
    const rows = roots.filter((i) => i.kind === kind.kind)
    if (rows.length === 0) continue
    tree.push({ key: `group:${kind.kind}`, label: kind.label_many, children: rows.map((i) => itemNode(i, [])) })
  }
  return tree
}

/** The selectable rows directly under a heading group (rows that cannot be exported are ignored). */
function groupRows(catalog: PackageCatalog, sel: ExportSelection, node: TreeNode): string[] {
  return node.children
    .map((c) => c.ref)
    .filter((ref): ref is string => ref !== undefined && !rowState(catalog, sel, ref).disabled)
}

export function groupState(catalog: PackageCatalog, sel: ExportSelection, node: TreeNode): GroupState {
  if (node.ref !== undefined) return rowState(catalog, sel, node.ref).ticked ? 'checked' : 'unchecked'
  const rows = groupRows(catalog, sel, node)
  const on = rows.filter((ref) => rowState(catalog, sel, ref).ticked).length
  if (on === 0) return 'unchecked'
  return on === rows.length ? 'checked' : 'mixed'
}

export function tickGroup(catalog: PackageCatalog, sel: ExportSelection, node: TreeNode): ExportSelection {
  if (node.ref !== undefined) return tickRow(catalog, sel, node.ref)
  return groupRows(catalog, sel, node).reduce((s, ref) => tickRow(catalog, s, ref), sel)
}

export function untickGroup(catalog: PackageCatalog, sel: ExportSelection, node: TreeNode): ExportSelection {
  if (node.ref !== undefined) return untickRow(catalog, sel, node.ref)
  return groupRows(catalog, sel, node).reduce((s, ref) => untickRow(catalog, s, ref), sel)
}

/** Search (B7U-12): matching rows keep everything under them and the groups above them. */
export function filterTree(tree: TreeNode[], query: string): TreeNode[] {
  const q = query.trim().toLowerCase()
  if (q === '') return tree
  const walk = (nodes: TreeNode[]): TreeNode[] =>
    nodes.flatMap((n) => {
      if (n.label.toLowerCase().includes(q)) return [n]
      const children = walk(n.children)
      return children.length > 0 ? [{ ...n, children }] : []
    })
  return walk(tree)
}

// ---- Memory rows and counts (CA ruling 56; BE1 review catalog-for-tree.md) ----

/**
 * The catalog lists no memory rows yet (B5 Catalog is none). Every exportable
 * owner of a kind in options[memory].owner_kinds without one gets a Memory
 * row: ref {type: the kinds[] row whose include_option is memory, id: the
 * owner row's ref}. No kind name is known to the page.
 */
export function withMemoryRows(catalog: PackageCatalog): PackageCatalog {
  const memoryKinds = catalog.kinds.filter((k) => k.include_option === 'memory')
  const option = catalog.options.find((o) => o.type === 'memory')
  if (memoryKinds.length === 0 || !option) return catalog
  const kind = memoryKinds[0]
  const kindNames = new Set(memoryKinds.map((k) => k.kind))
  const listed = new Set(catalog.items.filter((i) => i.owner !== undefined && kindNames.has(i.kind)).map((i) => i.owner))
  const added: Item[] = catalog.items
    .filter((i) => i.owner === undefined && i.exportable && option.owner_kinds.includes(i.kind) && !listed.has(i.ref))
    .map((owner) => ({
      ref: `${kind.kind}:${owner.ref}`,
      kind: kind.kind,
      id: owner.ref,
      name: kind.label_one,
      exportable: true,
      requires: [],
      owner: owner.ref,
    }))
  return added.length === 0 ? catalog : { ...catalog, items: [...catalog.items, ...added] }
}

/** "N of M": ticked rows of the exportable rows under the nodes, each row once even when it shows twice. */
export function countRows(catalog: PackageCatalog, sel: ExportSelection, nodes: TreeNode[]): { on: number; of: number } {
  const refs = new Set<string>()
  const walk = (ns: TreeNode[]) => {
    for (const n of ns) {
      if (n.ref !== undefined && itemOf(catalog, n.ref)?.exportable) refs.add(n.ref)
      walk(n.children)
    }
  }
  walk(nodes)
  let on = 0
  for (const ref of refs) if (rowState(catalog, sel, ref).ticked) on++
  return { on, of: refs.size }
}
