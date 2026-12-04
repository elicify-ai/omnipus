// exportSelection — RED stub (FE1, epic #1094 landing 1, one-screen export
// step 2; spec B7U-03, B7U-05, B7U-06, B7U-11, B7U-12; founder Q4 B and v2.2
// feedback; CA rulings 30, 53, 54). The rules are not built yet.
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
  children: TreeNode[]
}

export type GroupState = 'checked' | 'mixed' | 'unchecked' // not-wire-format: page state

export function startSelection(
  _catalog: PackageCatalog,
  _address: { scope?: string; preselect?: string },
): StartResult {
  return { selection: { scope: 'pick', roots: [], exclude: [], owned: {} }, preselectMissing: false }
}

export function rowState(_catalog: PackageCatalog, _sel: ExportSelection, _ref: string): RowState {
  return { ticked: false, disabled: false, derived: false }
}

export function tickRow(_catalog: PackageCatalog, sel: ExportSelection, _ref: string): ExportSelection {
  return sel
}

export function untickRow(_catalog: PackageCatalog, sel: ExportSelection, _ref: string): ExportSelection {
  return sel
}

export function canExport(_catalog: PackageCatalog, _sel: ExportSelection): boolean {
  return false
}

export function toRequest(_catalog: PackageCatalog, sel: ExportSelection): PackageExportPlanRequest {
  return { scope: sel.scope, agent_ids: [] }
}

export function buildTree(_catalog: PackageCatalog): TreeNode[] {
  return []
}

export function groupState(_catalog: PackageCatalog, _sel: ExportSelection, _node: TreeNode): GroupState {
  return 'unchecked'
}

export function tickGroup(_catalog: PackageCatalog, sel: ExportSelection, _node: TreeNode): ExportSelection {
  return sel
}

export function untickGroup(_catalog: PackageCatalog, sel: ExportSelection, _node: TreeNode): ExportSelection {
  return sel
}

export function filterTree(tree: TreeNode[], _query: string): TreeNode[] {
  return tree
}
