// SkillQuickExportButton — Quick Export on one skill row (Export & Import
// #1094 slice B3, B3S-27/B3S-30): an outline **Export** button that opens the
// Export page's Choose step with the skill already picked. Shown only for a
// skill of your own (source `global`) in the self-hosted (local) edition;
// built-in and workspace skills are not exportable in B3 (D3-1). It only
// navigates: no request, state or route of its own (CA F1/F7). Today's
// Skills screen mounts it on each row; Team B's Skills & Tools page mounts the
// same component when it replaces that screen (CA ruling point 9).
import { useNavigate } from '@tanstack/react-router'
import { currentIdentityMode } from '@/lib/api/identityMode'
import { Button } from '@/components/ui/button'
import type { ExportImportSearch } from '@/routes/_app/export-import'

export interface SkillQuickExportButtonProps {
  /** `id` is the skill's slug (the folder name under skills/). */
  skill: { id: string; name: string; source?: 'builtin' | 'global' | 'workspace' }
}

export function SkillQuickExportButton({ skill }: SkillQuickExportButtonProps) {
  const navigate = useNavigate()
  if (currentIdentityMode() !== 'local') return null
  if (skill.source !== 'global') return null
  // `scope=pick` and `preselect=skill:<slug>` join the /export-import address
  // validator with FE1's route change in #1094; until then the route type
  // knows only `agents`, so the search is typed through the route's own type.
  const search = {
    wizard: 'export',
    step: 'choose',
    scope: 'pick',
    preselect: `skill:${skill.id}`,
  } as unknown as ExportImportSearch
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      aria-label={`Export ${skill.name}`}
      onClick={() => void navigate({ to: '/export-import', search })}
    >
      Export
    </Button>
  )
}
