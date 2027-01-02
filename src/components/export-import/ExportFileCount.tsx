// ExportFileCount — the "what goes into the file" line once the server plan
// has answered (FE1, epic #1094 step 4; CA ruling 83 C-1, C-2).
//
// Count the same items as the filename. A top-level item includes its parts;
// when only memory travels, each memory with files is an item. A chosen item
// the server left out never counts. On a reload the total still comes from
// the held plan, but the original choices are not in the address.
// The plan is read with the same query key as the Download step, so the
// screen asks the server once.
import { useQuery } from '@tanstack/react-query'
import { getPackageExportPlan } from '@/lib/api/packages'
import { filenameItems } from './exportSelection'

export const fileCountText = (chosen: number, total: number) =>
  `${chosen} chosen, and ${total - chosen} that come with them: ${total} items go into the file.`

export const everythingCountText = (total: number) =>
  total === 1 ? '1 item goes into the file.' : `${total} items go into the file.`

interface ExportFileCountProps { // not-wire-format: React props
  planId: string
  /** The picked items, if still known. Back up everything has no picked items. */
  chosenRefs?: readonly string[]
}

export function ExportFileCount({ planId, chosenRefs }: ExportFileCountProps) {
  const query = useQuery({
    queryKey: ['package-export-plan', planId],
    queryFn: () => getPackageExportPlan(planId),
    retry: false,
    refetchOnWindowFocus: false,
  })
  const items = query.data?.items?.filter((i) => !i.owner || (i.file_count ?? 0) > 0)
  if (!items) return null
  const counted = filenameItems(items)
  const text = chosenRefs
    ? fileCountText(counted.filter((i) => chosenRefs.includes(i.ref)).length, counted.length)
    : everythingCountText(counted.length)
  return (
    <p className="m-0 text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
      {text}
    </p>
  )
}
