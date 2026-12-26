/**
 * agent-profile-sheet.harness.tsx — browser harness for the #2132 F1
 * locked-banner geometry regression (see the sibling .spec.ts).
 *
 * Mounts the REAL AgentProfile component exactly the way the vitest audit
 * suite does (src/components/agents/Finding-F61.locked-banner.audit.test.tsx:
 * QueryClientProvider + AgentProfile, no other providers) inside a real
 * Chromium page. There are no module mocks here — in a real browser the
 * component's own api module runs, and the Playwright spec stubs its
 * /api/v1 responses with page.route before navigation, so the page needs no
 * gateway.
 *
 * `?kind=system` renders the locked System agent ('judge'); any other value
 * renders the locked built-in core agent ('mia'). Both are locked, so both
 * render the catalogued info Callout carrying data-testid="locked-banner"
 * inside the sheet with data-testid="agent-profile-sheet".
 */
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRoot } from 'react-dom/client'
import { AgentProfile } from '@/components/agents/AgentProfile'
import '@/styles/globals.css'

const kind = new URLSearchParams(window.location.search).get('kind')
const agentId = kind === 'system' ? 'judge' : 'mia'

const client = new QueryClient({
  defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
})

const rootElement = document.getElementById('root')
if (!rootElement) throw new Error('harness page is missing its #root element')

createRoot(rootElement).render(
  <QueryClientProvider client={client}>
    <AgentProfile agentId={agentId} />
  </QueryClientProvider>,
)
