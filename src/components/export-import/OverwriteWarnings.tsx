// OverwriteWarnings — one warning per Replace row that overwrites files
// (FE1, epic #1094 landing 1; founder Q3 B "overwrite, but warn"; CA rulings
// 66 and 68; wireframe v2.6 "Review step: overwrite warning"). Placed between
// the item rows and Import so it is read just before pressing.
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription, CalloutTitle } from '@/components/ui/callout'
import type { components } from '@/lib/api/generated/openapi-types'
import { moreFilesText, namesAllInText, overwriteCount, overwriteText, overwriteTitle, showFilesLabel } from './overwriteWarningText'

type PackageItemRow = components['schemas']['PackageItemRow']

function OverwriteWarning({ row }: { row: PackageItemRow }) {
  const [open, setOpen] = useState(false)
  const names = row.overwrites ?? []
  const count = overwriteCount(names, row.overwrite_count)
  const item = row.target_name ?? row.name
  const more = count - names.length
  return (
    <Callout variant="warning">
      <CalloutTitle>{overwriteTitle(count)}</CalloutTitle>
      <CalloutDescription>{overwriteText(item, names, count)}</CalloutDescription>
      {!namesAllInText(count) && (
        <div>
          <Button variant="outline" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
            {showFilesLabel(count, names.length)}
          </Button>
        </div>
      )}
      {open && (
        <ul className="flex flex-col gap-[var(--space-0-5)] pl-[var(--space-4)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
          {names.map((name) => (
            <li key={name}>{name}</li>
          ))}
          {more > 0 && <li>{moreFilesText(more)}</li>}
        </ul>
      )}
    </Callout>
  )
}

/** Only Replace rows that list overwritten files; Merge and Add never overwrite. */
export function OverwriteWarnings({ rows }: { rows: readonly PackageItemRow[] }) {
  const warned = rows.filter((row) => row.action === 'replace' && (row.overwrites?.length ?? 0) > 0)
  if (warned.length === 0) return null
  return (
    <>
      {warned.map((row) => (
        <OverwriteWarning key={row.ref} row={row} />
      ))}
    </>
  )
}
