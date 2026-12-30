import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ToolApprovalThreadTail } from '@/components/agents/ToolApprovalPanel'
import { ToolsAndPermissions } from '@/components/agents/ToolsAndPermissions'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useSessionStore } from '@/store/session'
import '@/styles/globals.css'

const scene = new URLSearchParams(location.search).get('scene')
const config = { builtin: { policies: { send_email: 'ask' as const } } }
const fields = [
  { role: 'textbox', name: 'Email', saved_login: 'username' },
  { selector: '#password', saved_login: 'password' },
]
const argsByScene = {
  form: { fields },
  single: { selector: '#password', saved_login: 'password' },
  plain: { fields: [{ selector: '#city', text: 'Example city' }] },
  invalid: { fields: [{ selector: '#password', saved_login: true }] },
  other: { fields },
  notArray: { fields: fields[0] },
  wrongValue: { fields: [{ selector: '#password', saved_login: 'other' }] },
  noLocator: { fields: [{ saved_login: 'password' }] },
  mixedValues: { fields: [{ selector: '#password', text: 'Example text', saved_login: 'password' }] },
  index: { fields: [{ selector: '#password', index: 0.5, saved_login: 'password' }] },
  timed: { fields },
}
function Approval() {
  return <main className="flex h-dvh flex-col overflow-hidden" data-active-session-id="run-chat">
    <div className="mx-auto w-full max-w-4xl flex-1 px-[var(--space-3)] pt-[var(--space-3)]">
      <p className="text-[var(--color-secondary)]">Mia is waiting for your decision below.</p>
    </div>
    <ToolApprovalThreadTail />
  </main>
}
function Permissions() {
  return <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <main className="mx-auto max-w-4xl space-y-[var(--space-4)] p-[var(--space-4)]">
      <h1 className="text-lg font-semibold">Tools &amp; permissions</h1>
      <ToolsAndPermissions agentType="Main" agentId="agent-mia" tools={config} onChange={() => {}} />
    </main>
  </QueryClientProvider>
}
if (scene !== 'permissions') {
  if (!scene || !Object.hasOwn(argsByScene, scene)) throw new Error(`Unknown scene ${scene}`)
  useSessionStore.setState({ activeSessionId: 'run-chat', activeAgentId: 'mia' })
  useToolApprovalStore.getState().enqueue({
    type: 'tool_approval_required', approval_id: 'a1', tool_call_id: 'c1', turn_id: 't1', session_id: 'run-chat', root_session_id: 'run-chat', agent_id: 'mia', acting_agent_name: 'Mia',
    tool_name: scene === 'other' ? 'browser_select_option' : 'browser_type',
    args: argsByScene[scene as keyof typeof argsByScene],
    offered_actions: scene === 'timed' ? ['allow_once', 'allow_for', 'deny', 'cancel'] : ['allow_once', 'deny', 'cancel'],
    allow_durations: scene === 'timed' ? ['1h', '3h', '1d'] : [],
    ...(scene === 'timed' ? { expires_in_ms: 600_000 } : {}),
  } as Parameters<ReturnType<typeof useToolApprovalStore.getState>['enqueue']>[0])
}
createRoot(document.getElementById('root')!).render(scene === 'permissions' ? <Permissions /> : <Approval />)
