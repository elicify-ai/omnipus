// OverwriteWarnings — one warning per Replace row that overwrites files
// (FE1, epic #1094 landing 1; founder Q3 B; CA rulings 66 and 68; wireframe v2.6).
// RED stub: renders nothing until the GREEN commit.
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

export function OverwriteWarnings(_props: { rows: readonly PackageItemRow[] }) {
  return null
}
