// exportEverything — the rules of the "Back up everything" overview (#1094,
// spec export-memory-and-full-backup FR-10 and FR-11; picture v2.7 27a).
//
// The selection is exportSelection's `everything` scope: no chosen items, and
// one choice per part type (memory, knowledge, work files). A part that is
// left out is every row of its type unticked; toRequest then names the types
// that stay.
//
// Pure: every function takes the catalog and the selection and returns a new value.
import type { PackageCatalog } from '@/lib/api/packages'
import { partName } from './exportChosen'
import { INCLUDE_TYPES, includeTypeOf, ownerUnlisted, rowState, type ExportSelection, type IncludeType } from './exportSelection'

type Item = PackageCatalog['items'][number]

/** One part of the backup: every row of one type, for all owners together. */
export interface EverythingPart { // not-wire-format: page state
  type: IncludeType
  /** The catalog kind of its rows, for the icon. */
  kind: string
  /** How many rows it has: knowledge bases, or owners that have memory or work files. */
  rows: number
  agents: number
  workspaces: number
  inFile: boolean
}

/** An item or part that cannot go along, as the overview names it. */
export interface NotIncluded { // not-wire-format: page state
  ref: string
  name: string
  reason: string
}

function typeOfRef(catalog: PackageCatalog, ref: string): IncludeType | undefined {
  return includeTypeOf(catalog, ref.slice(0, ref.indexOf(':')))
}

/** The part types the person left out. */
function leftOutTypes(catalog: PackageCatalog, sel: ExportSelection): Set<IncludeType> {
  const out = new Set<IncludeType>()
  for (const [ref, on] of Object.entries(sel.owned)) {
    const type = typeOfRef(catalog, ref)
    if (!on && type !== undefined) out.add(type)
  }
  return out
}

function rowsOf(catalog: PackageCatalog, type: IncludeType): Item[] {
  return catalog.items.filter((i) => i.owner !== undefined && i.exportable && includeTypeOf(catalog, i.kind) === type)
}

/** The kind of a row's owner; an owner the catalog does not list (a built-in agent) is read from its ref. */
function ownerKind(catalog: PackageCatalog, it: Item): string | undefined {
  const owner = it.owner ?? ''
  return catalog.items.find((o) => o.ref === owner)?.kind ?? (ownerUnlisted(catalog, it) ? owner.slice(0, owner.indexOf(':')) : undefined)
}

/**
 * Whether the memories of built-in agents go into this backup: the sentence
 * about them promises it only then. They are a built-in agent's own memory
 * (its owner is not in the list) and a workspace's memory row that only a
 * full backup carries, which holds nothing but their summaries.
 */
export function builtInMemoriesGoAlong(catalog: PackageCatalog, sel: ExportSelection): boolean {
  return catalog.items.some((i) => (ownerUnlisted(catalog, i) || i.everything_only === true) && rowState(catalog, sel, i.ref).ticked)
}

export function leaveOutType(catalog: PackageCatalog, sel: ExportSelection, type: IncludeType): ExportSelection {
  const owned = { ...sel.owned }
  for (const it of rowsOf(catalog, type)) owned[it.ref] = false
  return { ...sel, owned }
}

/** Back to the start state of that part, so a backup with every part names none in its request. */
export function addBackType(catalog: PackageCatalog, sel: ExportSelection, type: IncludeType): ExportSelection {
  return { ...sel, owned: Object.fromEntries(Object.entries(sel.owned).filter(([ref]) => typeOfRef(catalog, ref) !== type)) }
}

/**
 * The same choice on a list that was read again: a part the person left out
 * stays left out for rows that are new since (a new agent's memory).
 */
export function onNewList(catalog: PackageCatalog, sel: ExportSelection): ExportSelection {
  return [...leftOutTypes(catalog, sel)].reduce((s, type) => leaveOutType(catalog, s, type), sel)
}

/** The parts there is something of, in order. A row counts only under an owner that goes along. */
export function everythingParts(catalog: PackageCatalog, sel: ExportSelection): EverythingPart[] {
  const left = leftOutTypes(catalog, sel)
  return INCLUDE_TYPES.flatMap((type) => {
    const rows = rowsOf(catalog, type).filter((i) => !rowState(catalog, sel, i.ref).disabled)
    if (rows.length === 0) return []
    const ownedBy = (kind: string) => rows.filter((i) => ownerKind(catalog, i) === kind).length
    return [{ type, kind: rows[0].kind, rows: rows.length, agents: ownedBy('agent'), workspaces: ownedBy('workspace'), inFile: !left.has(type) }]
  })
}

/** How many items of a kind go into the file. */
export function countOf(catalog: PackageCatalog, sel: ExportSelection, kind: string): number {
  return catalog.items.filter((i) => i.kind === kind && rowState(catalog, sel, i.ref).ticked).length
}

/**
 * What cannot go along, with the server's reason. A part is named only when
 * its owner goes along and the person did not leave its type out.
 */
export function notIncluded(catalog: PackageCatalog, sel: ExportSelection): NotIncluded[] {
  const left = leftOutTypes(catalog, sel)
  return catalog.items.flatMap((it) => {
    if (it.exportable) return []
    const named = (name: string) => [{ ref: it.ref, name, reason: it.reason ?? '' }]
    if (it.owner === undefined) return named(it.name)
    const owner = catalog.items.find((o) => o.ref === it.owner)
    const type = includeTypeOf(catalog, it.kind)
    // A built-in agent's memory carries its own name ("Memory of Mia").
    if (ownerUnlisted(catalog, it)) return sel.scope !== 'everything' || (type !== undefined && left.has(type)) ? [] : named(it.name)
    if (!owner?.exportable || (type !== undefined && left.has(type))) return []
    return named(`${partName(catalog, it)} of ${owner.name}`)
  })
}
