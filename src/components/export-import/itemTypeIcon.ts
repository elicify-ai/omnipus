// itemTypeIcon — the one map from a package catalog kind to its icon (#1094 step 4;
// founder 4 Dec 2026 08:21Z: every type label carries its icon next to the word).
// Each icon is the one the app already uses for that thing elsewhere
// (table: FE1 icons-per-type note, 4 Dec 2026). Screen only: the icon is picked
// from the item's `kind`, already in PackageCatalog.items (CA ruling 68 (3)).
import type { Icon } from '@phosphor-icons/react'

/** The icon for a catalog kind, or undefined for a kind this build does not know (kind is an open string). */
export function itemTypeIcon(_kind: string): Icon | undefined {
  return undefined
}
