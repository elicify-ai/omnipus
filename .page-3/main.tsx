import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ToolApprovalThreadTail } from '@/components/agents/ToolApprovalPanel'
import { ToolApprovalModal } from '@/components/agents/ToolApprovalModal'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useSessionStore } from '@/store/session'
import '@/styles/globals.css'
const query = new URLSearchParams(location.search)
const login = query.get('scene') === 'login'
const modal = query.get('surface') === 'modal'
useSessionStore.setState({ activeSessionId: 'run-chat', activeAgentId: 'mia' })
useToolApprovalStore.getState().enqueue({
  type: 'tool_approval_required', approval_id: 'a1', tool_call_id: 'c1', turn_id: 't1', session_id: 'run-chat', root_session_id: 'run-chat', agent_id: 'mia', acting_agent_name: 'Mia',
  tool_name: 'browser_type',
  args: { fields: [{ selector: '#password', ...(login ? { saved_login: 'password' } : { text: 'Example text' }) }, { selector: '#keep-signed-in', checked: false }] },
  offered_actions: ['allow_once', 'deny', 'cancel'], allow_durations: [],
} as Parameters<ReturnType<typeof useToolApprovalStore.getState>['enqueue']>[0])
createRoot(document.getElementById('root')!).render(<QueryClientProvider client={new QueryClient()}>
  <main className="flex h-dvh flex-col overflow-hidden" data-active-session-id="run-chat">
    <div className="mx-auto w-full max-w-3xl flex-1 px-[var(--space-3)] pt-[var(--space-3)]">
      <p className="text-[var(--color-secondary)]">Mia is waiting for your decision below.</p>
    </div>
    {modal ? <ToolApprovalModal /> : <ToolApprovalThreadTail />}
  </main>
</QueryClientProvider>)
