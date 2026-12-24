import { z } from 'zod'

// Settings redesign #1519. `?tab=` names the open section (FR-002). Old tab
// names keep working (FR-003, Dataset D-3): they are resolved to the section
// that holds those settings now by resolveSettingsLink, never refused here, so
// any string is accepted and an unknown value falls back to Providers.
// `?provider=&model=` pre-fills a Limits → Model overrides row (FR-004);
// `?focus=god-mode` lands on the God Mode button in Protection (FR-005);
// `?restarted=1` is the landing link after a port change (FR-063); the
// router's search parser reads the bare 1 as a number, so both forms count;
// `?row=<row id>` scrolls to and highlights one setting row (FR-075).
// `?view=list` is the phone list (FR-008). The section stays in `tab` so the
// list can highlight it. This is SPA route state, not a gateway wire format.
export const settingsSearchSchema = z.object({
  tab: z.string().max(64).optional().catch(undefined),
  provider: z.string().min(1).max(64).optional().catch(undefined),
  model: z.string().min(1).max(256).optional().catch(undefined),
  focus: z.string().max(32).optional().catch(undefined),
  restarted: z.union([z.literal(1), z.literal('1')]).optional().catch(undefined),
  row: z.string().max(64).optional().catch(undefined),
  view: z.literal('list').optional().catch(undefined),
})
