// SkillQuickExportButton — Quick Export on one skill row (Export & Import
// #1094 slice B3, B3S-27/B3S-30): an outline **Export** button that opens the
// Export page with the skill already picked. When it shows and where it goes
// is useSkillQuickExport's one rule (self-hosted edition, a skill of your own).
// Today's Skills screen mounts it on each row. CA ruling 59: when Skills &
// Tools (#2051) replaces that screen, the row's "More actions" menu gets one
// Export item from the same hook and this button is deleted.
import { Button } from '@/components/ui/button'
import { useSkillQuickExport } from './useSkillQuickExport'

export interface SkillQuickExportButtonProps {
  /** `id` is the skill's slug (the folder name under skills/). */
  skill: { id: string; name: string; source?: 'builtin' | 'global' | 'workspace' }
}

export function SkillQuickExportButton({ skill }: SkillQuickExportButtonProps) {
  const exportSkill = useSkillQuickExport(skill)
  if (!exportSkill) return null
  return (
    <Button type="button" variant="outline" size="sm" aria-label={`Export ${skill.name}`} onClick={exportSkill}>
      Export
    </Button>
  )
}
