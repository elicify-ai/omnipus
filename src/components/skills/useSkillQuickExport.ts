// useSkillQuickExport — stub for the RED step (#1094 FE2). Returns nothing yet.
import type { Skill } from '@/lib/api/generated/openapi-types'

export function useSkillQuickExport(_skill: Pick<Skill, 'id' | 'source'>): (() => void) | null {
  return null
}
