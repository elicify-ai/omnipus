// useSkillQuickExport — the one rule for exporting a skill from its row
// (Export & Import #1094 slice B3, B3S-27; CA ruling 59). It returns the
// action that opens the Export page with the skill picked, or null when the
// skill cannot be exported from here: only a skill of your own (source
// `global`) in the self-hosted (local) edition; never a built-in or workspace
// skill (D3-1), never a platform or still-unknown edition. It only navigates:
// no request, state or route of its own (CA F1/F7). SkillQuickExportButton,
// mounted beside More actions on each Skills & Tools skill row (CA ruling
// 170), renders only when this returns a function.
import { useNavigate } from '@tanstack/react-router'
import type { Skill } from '@/lib/api/generated/openapi-types'
import { currentIdentityMode } from '@/lib/api/identityMode'
import type { ExportImportSearch } from '@/routes/_app/export-import'

export function useSkillQuickExport(skill: Pick<Skill, 'id' | 'source'>): (() => void) | null {
  const navigate = useNavigate()
  if (currentIdentityMode() !== 'local' || skill.source !== 'global') return null
  // `id` is the skill's slug (the folder name under skills/).
  const search: ExportImportSearch = { wizard: 'export', step: 'choose', scope: 'pick', preselect: `skill:${skill.id}` }
  return () => void navigate({ to: '/export-import', search })
}
