import type { Meta, StoryObj } from '@storybook/react-vite'
import { expect, fireEvent, within } from 'storybook/test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { SandboxStatus } from '@/lib/api'
import { AutoApproveControl } from './SecuritySection'

/**
 * AutoApproveControl — Security tab's Auto-approve card
 * (SecuritySection.tsx).
 *
 * The old "Needs the sandbox — not available
 * on Windows" line (implying Auto is switched OFF without one) is replaced
 * by a caveat that Auto still works, shown as a caution (warning-colored)
 * when the server reports no enforcing kernel sandbox, muted otherwise.
 *
 * Seeds ['sandbox-config'], ['sandbox-status'] and ['app-state'] directly
 * into a react-query cache (`staleTime: Infinity` — a static Storybook
 * build has no backend to refetch from), the same approach
 * the other Auto-approve stories use, rather than mocking `fetch`.
 */

function sandboxStatus(overrides: Partial<SandboxStatus> = {}): SandboxStatus {
  return {
    backend: 'landlock',
    available: true,
    kernel_level: true,
    policy_applied: true,
    seccomp_enabled: true,
    bind_ports_count: 0,
    ...overrides,
  }
}

const ASK_TOOLS = [
  { name: 'delete_task', description: 'Delete a task.', scope: 'general', category: 'tasks', source: 'builtin', auto_approve: 'asks', visibility: 'full', visibility_locked: false, permission_fixed: false },
  { name: 'delete_agent', description: 'Delete an agent.', scope: 'general', category: 'agents', source: 'builtin', auto_approve: 'asks', visibility: 'full', visibility_locked: false, permission_fixed: false },
  { name: 'delete_workspace', description: 'Delete a workspace.', scope: 'general', category: 'workspaces', source: 'builtin', auto_approve: 'asks', visibility: 'full', visibility_locked: false, permission_fixed: false },
  { name: 'send_email', description: 'Send an email.', scope: 'general', category: 'communication', source: 'builtin', auto_approve: 'asks_in_chats', visibility: 'full', visibility_locked: false, permission_fixed: false },
  { name: 'list_tasks', description: 'List tasks.', scope: 'general', category: 'tasks', source: 'builtin', auto_approve: 'runs', visibility: 'full', visibility_locked: false, permission_fixed: false },
] as const

function seed(status: SandboxStatus, autoApprove: boolean) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  queryClient.setQueryData(['sandbox-config'], { auto_approve: autoApprove })
  queryClient.setQueryData(['sandbox-status'], status)
  queryClient.setQueryData(['registry-tools'], ASK_TOOLS)
  queryClient.setQueryData(['app-state'], {
    onboarding_complete: true,
    identity: { mode: 'platform', edition: 'hosted', signed_in: true },
  })
  return queryClient
}

// The control is a draft on Protection's Save bar; the story shows it on.
const STORY_DRAFT = { value: true, onChange: () => {}, fieldId: 'settings-protection-auto_approve' }

const meta = {
  title: 'Settings/Auto-approve control',
  component: AutoApproveControl,
  args: { draft: STORY_DRAFT },
} satisfies Meta<typeof AutoApproveControl>
export default meta
type Story = StoryObj<typeof meta>

async function checkNewCard(canvasElement: HTMLElement, cautionClass: string) {
  const canvas = within(canvasElement)
  await expect(
    await canvas.findByText(
      /Agents work without asking\. They still ask before they change the setup, send an email from a chat or destroy something\. Each chat can turn this off with its Auto button\. Tasks don.t follow this switch\. Each task has its own setting\./,
    ),
  ).toBeVisible()
  const other = canvas.getByTestId('auto-approve-other-actions')
  await expect(other).toHaveTextContent('Shell commands ask before they throw away git work.')
  await expect(other).toHaveTextContent('Actions of connected services ask if the service marks them as destructive. Without a mark they run.')
  const caution = await canvas.findByText(
    /Deleting files outside the workspace and its connected folders is refused or asks first\./,
  )
  await expect(caution.className).toContain(cautionClass)
  fireEvent.click(canvas.getByTestId('auto-approve-ask-list-trigger'))
  const list = await canvas.findByTestId('auto-approve-ask-list-content')
  await expect(list).toHaveTextContent('Delete agent (delete_agent)')
  await expect(list).toHaveTextContent('Delete task (delete_task)')
  await expect(list).toHaveTextContent('Delete workspace (delete_workspace)')
  await expect(list).toHaveTextContent('Send email (send_email), in chats')
  await expect(list).not.toHaveTextContent('list_tasks')
  await expect(canvas.queryByText('list_tasks')).toBeNull()
}

export const EnforcingSandbox: Story = {
  render: () => {
    const queryClient = seed(sandboxStatus({ kernel_sandbox_active: true }), true)
    return (
      <QueryClientProvider client={queryClient}>
        <AutoApproveControl draft={STORY_DRAFT} />
      </QueryClientProvider>
    )
  },
  play: async ({ canvasElement }) => {
    await checkNewCard(canvasElement, 'text-[var(--color-muted)]')
  },
}

export const NoSandboxCaution: Story = {
  render: () => {
    const queryClient = seed(sandboxStatus({ kernel_sandbox_active: false }), true)
    return (
      <QueryClientProvider client={queryClient}>
        <AutoApproveControl draft={STORY_DRAFT} />
      </QueryClientProvider>
    )
  },
  play: async ({ canvasElement }) => {
    await checkNewCard(canvasElement, 'text-[var(--color-warning)]')
  },
}
