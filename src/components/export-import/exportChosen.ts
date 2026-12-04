// exportChosen — the Chosen list rules of the export picker, version B (#1094 step 4).
// RED stub: every function answers nothing yet.
import type { PackageCatalog } from '@/lib/api/packages'
import type { ExportSelection } from './exportSelection'

type Item = PackageCatalog['items'][number]

export const MAX_CHOSEN = 0

export interface ChosenPart { // not-wire-format: page state
  ref: string
  name: string
  kind: string
  depth: number
  ownerName: string
  inFile: boolean
}

export type HitStatus = { state: 'free' } | { state: 'chosen' } | { state: 'comes_with'; with: string } // not-wire-format: page state

export interface SearchHit { // not-wire-format: page state
  ref: string
  name: string
  kind: string
  where?: string
  status: HitStatus
}

export function partName(_catalog: PackageCatalog, it: Item): string {
  return it.ref
}
export function chosenParts(_catalog: PackageCatalog, _sel: ExportSelection, _root: string): ChosenPart[] {
  return []
}
export function leaveOut(_catalog: PackageCatalog, sel: ExportSelection, _ref: string): ExportSelection {
  return sel
}
export function addBack(_catalog: PackageCatalog, sel: ExportSelection, _ref: string): ExportSelection {
  return sel
}
export function addChosen(_catalog: PackageCatalog, sel: ExportSelection, _refs: string[]): ExportSelection {
  return sel
}
export function removeChosen(_catalog: PackageCatalog, sel: ExportSelection, _ref: string): ExportSelection {
  return sel
}
export function roomLeft(_sel: ExportSelection): number {
  return 0
}
export function fileCount(_catalog: PackageCatalog, _sel: ExportSelection): number {
  return -1
}
export function searchHits(_catalog: PackageCatalog, _sel: ExportSelection, _query: string, _kind: string): SearchHit[] {
  return []
}
