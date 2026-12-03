// itemRowsAdapter — generated wire rows to the ItemRows view data (FE1, epic
// #1094 landing 1, base 2.2 and Part 3). RED stubs.
import type { components } from '@/lib/api/generated/openapi-types'
import type { ItemMessage, ItemRowData, SkippedData } from './ItemRows'
import type { ItemTense, PlaceRow } from './itemRowsText'

type PackageItemRow = components['schemas']['PackageItemRow']
type PreviewWarning = components['schemas']['PackageImportPreview']['warnings'][number]
type ResultWarning = components['schemas']['PackageImportResult']['warnings'][number]
type SkippedElement = components['schemas']['PackageImportPreview']['skipped_elements'][number]

export function toItemRowData(_row: PackageItemRow, _tense: ItemTense): ItemRowData {
  throw new Error('not implemented')
}

export function toItemRows(_rows: PackageItemRow[] | undefined, _tense: ItemTense): ItemRowData[] {
  throw new Error('not implemented')
}

export function toItemMessages(_warnings: Array<PreviewWarning | ResultWarning> | undefined): ItemMessage[] {
  throw new Error('not implemented')
}

export function toSkippedData(_skipped: SkippedElement[] | undefined): SkippedData[] {
  throw new Error('not implemented')
}

export function toPlaceRows(_rows: PackageItemRow[] | undefined): PlaceRow[] {
  throw new Error('not implemented')
}
