// SkillQuickExportButton — Quick Export on one skill row (Export & Import
// #1094 slice B3, B3S-27/B3S-30): an outline **Export** button that opens the
// Export page's Choose step with the skill already picked. Shown only when
// useSkillQuickExport offers an export (a skill of your own, source `global`,
// in the self-hosted edition; never built-in or workspace skills, D3-1); the
// rule and the address live in that hook only. It only navigates: no request,
// state or route of its own (CA F1/F7). Mounted beside More actions on each
// Skills & Tools skill row (SkillRowActions.tsx, CA ruling 170).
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
    <Button
      type="button"
      variant="outline"
      size="sm"
      aria-label={`Export ${skill.name}`}
      onClick={exportSkill}
    >
      Export
    </Button>
  )
}
