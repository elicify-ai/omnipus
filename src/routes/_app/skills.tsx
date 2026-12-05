import { createFileRoute } from '@tanstack/react-router'
import { SkillsToolsPage } from '@/components/skills/SkillsToolsPage'

// Skills & Tools (skills-tools-redesign spec FR-065): the route renders the
// tool permission grid, skill trust and Web & Search settings.
// `?tool=<name>` and `?skill=<key>` open that row (FR-023, ST-07, spec line
// 976); any other value is dropped, and an unknown name opens the page normally.
// autoCodeSplitting extracts this component into its own lazy chunk; the
// router-level defaultPendingComponent (src/main.tsx) supplies the fallback.
interface SkillsSearch {
  tool?: string
  skill?: string
}

function optionalText(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined
}

export const Route = createFileRoute('/_app/skills')({
  validateSearch: (search: Record<string, unknown>): SkillsSearch => ({
    tool: optionalText(search.tool),
    skill: optionalText(search.skill),
  }),
  component: SkillsRoute,
})

function SkillsRoute() {
  const { tool, skill } = Route.useSearch()
  return <SkillsToolsPage focusTool={tool} focusSkill={skill} />
}
