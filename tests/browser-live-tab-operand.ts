import type { BrowserTabsFrame } from '../src/lib/api/generated/asyncapi-types'

// Fixture identities are deliberately unrelated to display order or title.
export const tabId = { a: 'charcoal', b: 'amber', c: 'fern' } as const

type Tab = BrowserTabsFrame['tabs'][number]

export function tabFixture(id: Tab['id'], fields: Omit<Tab, 'id'> = {}): Tab {
  return { ...fields, id }
}

export function firstBrowserTabs(sessionId = 's1'): BrowserTabsFrame {
  return { type: 'browser_tabs', session_id: sessionId, active_index: 0, tabs: [tabFixture(tabId.a)] }
}

export function tabOperand(id: Tab['id']) {
  return { tab_id: id }
}

export function tabButtonId(id: Tab['id']) {
  return `browser-tab-${id}`
}

export function tabCloseButtonId(id: Tab['id']) {
  return `browser-tab-close-${id}`
}
