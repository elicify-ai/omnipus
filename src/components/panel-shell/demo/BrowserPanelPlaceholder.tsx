// BrowserPanelPlaceholder.tsx — the wave-0 Browser panel content (SP-31):
// the REAL BrowserLiveTabStrip chrome over fixture tabs, above a static
// viewport placeholder — "no live WebRTC required" per the demo scope.
// SP-19 lives here too: Escape inside the Browser panel NEVER closes the
// panel (the shell ignores it). The static preview holds no remote input.

import { useState } from 'react'
import { BrowserLiveTabStrip } from '@/components/browser/BrowserLiveTabStrip'
import { DEMO_BROWSER_TABS } from './fixtures'

export function BrowserPanelPlaceholder() {
  const [tabState, setTabState] = useState(DEMO_BROWSER_TABS)

  return (
    <div data-testid="panel-content-browser" className="flex h-full min-h-0 flex-col">
      <BrowserLiveTabStrip
        tabState={tabState}
        connected={false}
        onTabSwitch={(id) => setTabState((s) => ({ ...s, activeIndex: s.tabs.findIndex((t) => t.id === id) }))}
        onTabClose={(id) =>
          setTabState((s) => {
            const tabs = s.tabs.filter((t) => t.id !== id)
            const activeIndex = Math.max(0, Math.min(s.activeIndex, tabs.length - 1))
            return { tabs, activeIndex }
          })
        }
        onTabOpen={() =>
          setTabState((s) => {
            const id = `new-${Date.now()}`
            return {
              tabs: [...s.tabs, { id, title: `Tab ${s.tabs.length + 1}`, url: 'about:blank' }],
              activeIndex: s.tabs.length,
            }
          })
        }
      />
      <div
        tabIndex={0}
        data-testid="browser-preview-surface"
        aria-label="Browser preview"
        className="flex min-h-0 flex-1 flex-col items-center justify-center gap-[var(--space-2)] px-[var(--space-4)] text-center"
      >
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
          This preview is static.
        </p>
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          Escape leaves the panel open. Use the close button to close it.
        </p>
      </div>
    </div>
  )
}
