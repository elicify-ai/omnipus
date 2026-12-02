import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { ProvidersSection } from '@/components/settings/ProvidersSection'
import { IntegrationsSection } from '@/components/settings/IntegrationsSection'
import { SecuritySection } from '@/components/settings/SecuritySection'
import { GatewaySection } from '@/components/settings/GatewaySection'
import { DataSection } from '@/components/settings/DataSection'
import { AboutSection } from '@/components/settings/AboutSection'
import { DevicesSection } from '@/components/settings/DevicesSection'
import { PerformanceSection } from '@/components/settings/PerformanceSection'
import { ChatSection } from '@/components/settings/ChatSection'
import { NotificationsSection } from '@/components/settings/NotificationsSection'
import { MemorySection } from '@/components/settings/MemorySection'
import { ContextSection } from '@/components/settings/ContextSection'
import { SystemAgentsSection } from '@/components/settings/SystemAgentsSection'
import { ThirdPartyAgentsSection } from '@/components/settings/ThirdPartyAgentsSection'
import { ScreenHeader } from '@/components/layout/ScreenHeader'
import { fetchAboutInfo, isDevicePairingEnabled } from '@/lib/api'
// O4: the passive RestartBanner at the top of Settings is replaced by the
// modal-on-save flow (GatewaySection) + persistent Restart control in Gateway tab.
// Operators find the restart action under Settings → Gateway.

export type SettingsTab =
  | 'providers'
  | 'models'
  | 'system-agents'
  | 'third-party-agents'
  | 'integrations'
  | 'security'
  | 'gateway'
  | 'data'
  | 'memory'
  | 'devices'
  | 'performance'
  | 'chat'
  | 'notifications'
  | 'about'

export interface SettingsScreenProps { // not-wire-format: React props from the route's validated search params
  /** `?tab=` — which tab opens first (defaults to Providers). */
  initialTab?: SettingsTab
  /** `?provider=&model=` — T068-29 / ADR-068 X-08: pre-fill a Models → Model overrides row. */
  prefillOverride?: { provider: string; model: string }
  /** `?focus=god-mode` — scroll to and focus the God Mode control on the Gateway tab (target of the sidebar pill / corner dot). */
  focusGodMode?: boolean
}

export function SettingsScreen({ initialTab = 'providers', prefillOverride, focusGodMode }: SettingsScreenProps = {}) {
  const { data: aboutInfo, isError: aboutInfoError } = useQuery({
    queryKey: ['about'],
    queryFn: fetchAboutInfo,
  })
  // isDevicePairingEnabled treats a missing/undefined field as "off" (it's an
  // opt-in flag) — which is also what `aboutInfo` looks like on a fetch
  // failure. Without `aboutInfoError`, a transient gateway error would look
  // identical to "device pairing is disabled" and silently hide the Devices
  // tab instead of surfacing that the flag's real state is unknown.
  const devicePairingEnabled = isDevicePairingEnabled(aboutInfo)
  // The open tab, controlled so a plain click on a tab opens it as well as
  // the pointer press Radix listens to; a new `initialTab` (search params)
  // resets it.
  const [tab, setTab] = useState<string>(initialTab)
  const [tabFor, setTabFor] = useState(initialTab)
  if (tabFor !== initialTab) {
    setTabFor(initialTab)
    setTab(initialTab)
  }

  return (
    <div className="absolute inset-0 flex flex-col">
      <ScreenHeader title="Settings" />
      <div className="flex-1 overflow-y-auto pb-[env(safe-area-inset-bottom,var(--space-0))]">
      <div className="max-w-3xl mx-auto px-[var(--space-3)] py-[var(--space-4)]">
        {/* Header */}
        <div className="mb-[var(--space-4)]">
          <h1 className="font-headline text-2xl font-bold text-[var(--color-secondary)]">Settings</h1>
          <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
            Configure providers, system agents, integrations, gateway, security, and data management.
            Personal preferences live under Profile.
          </p>
          {aboutInfoError && (
            <p
              data-testid="settings-about-fetch-error"
              className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] mt-[var(--space-2)]"
            >
              Could not fetch gateway build info — gateway may be offline. Feature-flagged tabs
              (e.g. Devices) may be hidden or stale until this loads successfully.
            </p>
          )}
        </div>

        {/* key={initialTab}: Radix Tabs applies defaultValue only on mount,
            and TanStack Router RE-RENDERS (does not remount) this screen
            when only search params change — so a God Mode pill / corner-dot
            click that changes ?tab= while /settings is already open would
            otherwise be silently ignored (review round 2, finding 2).
            Keying on the tab remounts the Tabs onto the new defaultValue;
            ordinary in-page tab clicks never touch the URL, so they behave
            exactly as before. This also repairs the pre-existing
            ?provider=&model= deep link, which had the same flaw. */}
        <Tabs key={initialTab} value={tab} onValueChange={setTab}>
          {/* Sticky tab bar — stays visible while scrolling tab content */}
          <TabsList className="mb-[var(--space-4)] flex-wrap h-auto gap-[var(--space-1)] sticky top-0 z-10 bg-[var(--color-primary)] py-[var(--space-2)] -mx-[var(--space-1)] px-[var(--space-1)]">
            <TabsTrigger data-testid="settings-tab-providers" value="providers" onClick={() => setTab('providers')}>Providers</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-models" value="models" onClick={() => setTab('models')}>Models</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-system-agents" value="system-agents" onClick={() => setTab('system-agents')}>System agents</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-third-party-agents" value="third-party-agents" onClick={() => setTab('third-party-agents')}>Third-party agents</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-integrations" value="integrations" onClick={() => setTab('integrations')}>Integrations</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-security" value="security" onClick={() => setTab('security')}>Security</TabsTrigger>
            <TabsTrigger value="gateway" onClick={() => setTab('gateway')}>Gateway</TabsTrigger>
            <TabsTrigger value="data" onClick={() => setTab('data')}>Data</TabsTrigger>
            <TabsTrigger value="memory" onClick={() => setTab('memory')}>Memory</TabsTrigger>
            {devicePairingEnabled && <TabsTrigger value="devices" onClick={() => setTab('devices')}>Devices</TabsTrigger>}
            <TabsTrigger value="performance" onClick={() => setTab('performance')}>Performance</TabsTrigger>
            <TabsTrigger value="chat" onClick={() => setTab('chat')}>Chat</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-notifications" value="notifications" onClick={() => setTab('notifications')}>Notifications</TabsTrigger>
            <TabsTrigger data-testid="settings-tab-about" value="about" onClick={() => setTab('about')}>About</TabsTrigger>
          </TabsList>

          <TabsContent value="providers">
            <ProvidersSection />
          </TabsContent>

          {/* ADR-066 D9 / FR-037 — Settings → Models (context-budget controls) */}
          <TabsContent value="models">
            <ContextSection prefillOverride={prefillOverride} />
          </TabsContent>

          {/* omnipus-system-agent FR-106: Judge, Plan Supervisor and Omnipus
              through the shared agent editor; linked from Omnipus's chat header. */}
          <TabsContent value="system-agents">
            <SystemAgentsSection />
          </TabsContent>

          {/* T11 slice B (FR-6/FR-7): the program path and standard
              parameters a person sets per external CLI; the agent editor's
              Runtime tab links here. */}
          <TabsContent value="third-party-agents">
            <ThirdPartyAgentsSection />
          </TabsContent>

          <TabsContent value="integrations">
            <IntegrationsSection />
          </TabsContent>

          <TabsContent value="security">
            <SecuritySection />
          </TabsContent>

          <TabsContent value="gateway">
            <GatewaySection focusGodMode={focusGodMode} />
          </TabsContent>

          <TabsContent value="data">
            <DataSection />
          </TabsContent>

          <TabsContent value="memory">
            <MemorySection />
          </TabsContent>

          {devicePairingEnabled && (
            <TabsContent value="devices">
              <DevicesSection />
            </TabsContent>
          )}

          <TabsContent value="performance">
            <PerformanceSection />
          </TabsContent>

          <TabsContent value="chat">
            <ChatSection />
          </TabsContent>

          {/* Notifications #1604 §9.3: per-kind Notify me / Also pop up. */}
          <TabsContent value="notifications">
            <NotificationsSection />
          </TabsContent>

          <TabsContent value="about">
            <AboutSection />
          </TabsContent>
        </Tabs>
      </div>
      </div>
    </div>
  )
}
