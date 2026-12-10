import { useMemo, useRef } from 'react'
import { createFileRoute, redirect, useLocation } from '@tanstack/react-router'
import { SettingsScreen } from '@/components/screens/SettingsScreen'
import { settingsSearchSchema } from '@/components/settings/settingsSearch'
import { resolveSettingsLink } from '@/components/settings/settingsSections'

// Re-exported so the route file still owns the name. The object lives in
// settingsSearch.ts because the screen parses the in-flight location with the
// same schema, and importing this route from the screen would be a cycle.
export { settingsSearchSchema }

// autoCodeSplitting (vite.config.ts) extracts this component into its own lazy
// chunk — no manual React.lazy/Suspense needed. Router-level
// defaultPendingComponent (src/main.tsx) supplies the loading skeleton.
export const Route = createFileRoute('/_app/settings')({
  validateSearch: settingsSearchSchema,
  beforeLoad: ({ search }) => {
    // The old Chat tab lives in Profile → Chat display now (D-3 row 10).
    if (search.tab === 'chat') {
      throw redirect({ to: '/profile', hash: 'chat-display', replace: true })
    }
    // FR-005: the God Mode button lives in Protection, so the focus link
    // names that section before the button consumes `focus`; otherwise the
    // address would fall back to the old tab and unmount the button.
    if (search.focus === 'god-mode' && search.tab !== 'protection') {
      throw redirect({ to: '/settings', search: { ...search, tab: 'protection' }, replace: true })
    }
  },
  component: SettingsRoute,
})

function SettingsRoute() {
  const search = Route.useSearch()
  const link = resolveSettingsLink(search)
  // FR-004/D-3 (U1-8): every arrival at a pre-fill address is a new request,
  // even with the same provider and model. That includes a push, a replace,
  // and browser Back or Forward to an earlier entry. The object keeps one
  // identity for one arrival, so the Limits form can tell a new request from
  // a re-render.
  // A replace that drops the prefill (phone Back) changes the history key
  // before the committed search drops the provider and model. That in-flight
  // window is not a new request for the row just left, so the same object
  // stays while the committed search still names that pair.
  // Once a visit with no provider and model has committed, that request is
  // over. Returning later, including to the same history key, is a new one.
  const location = useLocation()
  const navigationKey = location.state.__TSR_key ?? location.state.key
  const provider = link.prefillOverride?.provider
  const model = link.prefillOverride?.model
  const flight = location.search
  const flightHasThisPrefill =
    flight !== null &&
    typeof flight === 'object' &&
    Reflect.get(flight, 'provider') === provider &&
    Reflect.get(flight, 'model') === model
  const heldPrefill = useRef<{ key: unknown; provider?: string; model?: string; value?: { provider: string; model: string } }>({ key: undefined })
  const prefillOverride = useMemo(() => {
    if (!provider || !model) {
      heldPrefill.current = { key: undefined }
      return undefined
    }
    const held = heldPrefill.current
    if (!flightHasThisPrefill) {
      if (held.provider === provider && held.model === model) return held.value
    } else if (held.key === navigationKey && held.provider === provider && held.model === model && held.value) {
      return held.value
    }
    const value = { provider, model }
    heldPrefill.current = { key: navigationKey, provider, model, value }
    return value
  }, [provider, model, navigationKey, flightHasThisPrefill])
  return (
    <SettingsScreen
      section={link.section}
      requestedTab={search.tab}
      prefillOverride={prefillOverride}
      focusGodMode={link.focusGodMode}
      backupRemoved={link.backupRemoved}
      restarted={search.restarted !== undefined}
      targetRow={link.row}
      view={search.view}
    />
  )
}
