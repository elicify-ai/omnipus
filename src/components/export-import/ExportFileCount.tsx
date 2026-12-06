// ExportFileCount — the "what goes into the file" line once the server plan
// has answered (FE1, epic #1094 step 4; CA ruling 83 C-1, C-2).
//
// t = the rows of PackageExportPlan.items (every reviewed item; left-out
// things are in left_out); n = the rows whose ref is one of the chosen items
// the person sent (a chosen item the server left out is not counted);
// m = t - n. No count is worked out on the page before the plan answers.
// The plan is read with the same query key as the Download step, so the
// screen asks the server once.
import { useQuery } from '@tanstack/react-query'
import { getPackageExportPlan } from '@/lib/api/packages'

export const fileCountText = (chosen: number, total: number) =>
  `${chosen} chosen, and ${total - chosen} that come with them: ${total} items go into the file.`

export function ExportFileCount({ planId, chosenRefs }: { planId: string; chosenRefs: readonly string[] }) {
  const query = useQuery({ queryKey: ['package-export-plan', planId], queryFn: () => getPackageExportPlan(planId), retry: false })
  const items = query.data?.items
  if (!items) return null
  const total = items.length
  const chosen = items.filter((i) => chosenRefs.includes(i.ref)).length
  return <p className="m-0 text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">{fileCountText(chosen, total)}</p>
}
