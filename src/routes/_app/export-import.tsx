import { useContext, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { QueryClient, QueryClientContext, QueryClientProvider } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import { currentIdentityMode } from '@/lib/api/identityMode'
import { ExportImportLanding, ExportImportUnavailable } from '@/components/export-import/landing'
import { ExportWizard } from '@/components/export-import/ExportWizard'
import { ImportWizard } from '@/components/export-import/ImportWizard'

// /export-import — the Export & Import page (epic #1094 slice B1, issue
// #1967). The URL state is the validated search of the spec's "Address
// (URL) state" table: wizard, step, scope, preselect, mode, plan_id, staging_id.
// Unknown or invalid values drop per the table, never to an error screen.
// The page is offered only when the gateway reported the self-hosted
// (local) identity mode; anything else, including not yet known, shows the
// unavailable notice and sends no package request.

// The four scopes of the contract (base r7 S12); `workspace` is a label the
// server treats as `pick`.
const SCOPES = ['agents', 'pick', 'workspace', 'everything'] as const
export type ExportImportScope = (typeof SCOPES)[number] // not-wire-format: address value only

export interface ExportImportSearch { // not-wire-format: validated address search of the /export-import page, never sent
  wizard?: 'export' | 'import'
  step?: string
  scope?: ExportImportScope
  preselect?: string
  // Import only: Replace pre-chosen on the Mode step (founder Q126 B,
  // R-B7-13). A front-end default; the server default stays `new`.
  mode?: 'replace'
  plan_id?: string
  staging_id?: string
}

function isScope(value: unknown): value is ExportImportScope {
  return typeof value === 'string' && (SCOPES as readonly string[]).includes(value)
}

const STEPS = {
  export: ['choose', 'review', 'download'],
  import: ['file', 'preview', 'confirm', 'result'],
} as const

function nonEmpty(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined
}

export function validateExportImportSearch(search: Record<string, unknown>): ExportImportSearch {
  const out: ExportImportSearch = {}
  const wizard = search.wizard === 'export' || search.wizard === 'import' ? search.wizard : undefined
  if (wizard) {
    out.wizard = wizard
    if (search.step !== undefined) {
      const steps: readonly string[] = STEPS[wizard]
      out.step = typeof search.step === 'string' && steps.includes(search.step) ? search.step : steps[0]
    }
  }
  // The four contract scopes are kept (base r7 S12, B7U-11); any other value
  // is read as agents, as in B1.
  if (search.scope !== undefined) out.scope = isScope(search.scope) ? search.scope : 'agents'
  // A malformed preselect is kept: the Choose step explains why nothing is chosen.
  if (typeof search.preselect === 'string') out.preselect = search.preselect
  // Only `replace`, and only on the import wizard; anything else is dropped.
  if (wizard === 'import' && search.mode === 'replace') out.mode = 'replace'
  const planId = nonEmpty(search.plan_id)
  if (planId) out.plan_id = planId
  const stagingId = nonEmpty(search.staging_id)
  if (stagingId) out.staging_id = stagingId
  return out
}

export const Route = createFileRoute('/_app/export-import')({
  validateSearch: validateExportImportSearch,
  component: ExportImportPage,
})

function ExportImportPage() {
  // In the app the page shares the app's QueryClient. Mounted outside the
  // app's provider it is self-contained: its own client with the app's
  // defaults, so no cached list outlives the mount.
  const ambient = useContext(QueryClientContext)
  const [ownClient] = useState(() =>
    ambient ? null : new QueryClient({ defaultOptions: queryClient.getDefaultOptions() }),
  )
  if (ambient || !ownClient) return <ExportImportContent />
  return (
    <QueryClientProvider client={ownClient}>
      <ExportImportContent />
    </QueryClientProvider>
  )
}

function ExportImportContent() {
  const search = Route.useSearch()
  if (currentIdentityMode() !== 'local') return <ExportImportUnavailable />

  let body
  if (search.wizard === 'export') {
    body = <ExportWizard search={search} />
  } else if (search.wizard === 'import') {
    // Every valid import address goes to the wizard. Its seed keeps the
    // claim rule: a Result address without this tab's finished record shows
    // the landing, while a result the wizard itself just reached (for
    // example the undone form after a rolled-back apply) stays on screen.
    body = <ImportWizard search={search} />
  } else {
    body = <ExportImportLanding />
  }
  // The app shell's <main> does not scroll; like the other full screens
  // (ProfileScreen, SkillsScreen) the page fills it and owns the one
  // vertical scroll area, so tall steps stay reachable.
  return (
    <div className="absolute inset-0 overflow-y-auto pb-[env(safe-area-inset-bottom,var(--space-0))]">
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-[var(--space-4)] px-[var(--space-3)] py-[var(--space-4)]">
        {body}
      </div>
    </div>
  )
}
