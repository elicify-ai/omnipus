// The "@" list of the real composer when the team could not be read again and
// nothing in the last known team matches: the person must see that the list may
// be out of date, or a new member seems not to exist. The hooks, the queries and
// the menu are real; only the requests and the chat library are replaced.
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import * as React from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { queryClient } from '@/lib/queryClient'
import { useAgentsCrossTabRefresh } from '@/hooks/useAgentsCrossTabRefresh'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { makeAgent } from '@/test/factories'
import { MockButton, MockTextarea } from '@/test/assistantUiMock'
import { OmnipusComposer } from './ChatScreen'

const { readTeams } = vi.hoisted(() => ({ readTeams: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: vi.fn(async () => [
    makeAgent({ id: 'mia', name: 'Mia', description: '' }), makeAgent({ id: 'nora', name: 'Nora', description: '' }),
  ]),
  fetchWorkspaces: readTeams,
  fetchCommands: vi.fn(async () => []),
  fetchSkills: vi.fn(async () => []),
  fetchProviders: vi.fn(async () => []),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('./composer/AutoApprovePicker', () => ({ AutoApprovePicker: () => null }))
vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))
vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  ThreadPrimitive: {
    Viewport: ({ children, className }: { children: React.ReactNode; className?: string }) =>
              React.createElement('div', { className }, children),
  },
  ComposerPrimitive: {
    Root: ({ children, className, onSubmit }: { children: React.ReactNode; className?: string; onSubmit?: (e: React.FormEvent) => void }) =>
              React.createElement('form', { className, onSubmit, 'data-testid': 'composer-form' }, children),
    Input: ({ disabled, placeholder, className, onChange, onKeyDown, onBlur, 'data-testid': testId }: {
              disabled?: boolean; placeholder?: string; className?: string;
              onChange?: (e: React.ChangeEvent<HTMLTextAreaElement>) => void;
              onKeyDown?: (e: React.KeyboardEvent<HTMLTextAreaElement>) => void;
              onBlur?: () => void; 'data-testid'?: string;
            }) =>
              React.createElement(MockTextarea, {
                disabled, placeholder, className,
                onChange, onKeyDown, onBlur,
                'data-testid': testId ?? 'chat-input',}),
    Send: ({ disabled, children, className, 'data-testid': testId, 'aria-label': ariaLabel }: {
              disabled?: boolean; children?: React.ReactNode; className?: string;
              'data-testid'?: string; 'aria-label'?: string;
            }) =>
              React.createElement(MockButton, {
                type: 'button', disabled, className,
                'data-testid': testId ?? 'chat-send',
                'aria-label': ariaLabel, children: children}),
    AddAttachment: ({ disabled, children, className, 'aria-label': ariaLabel }: {
              disabled?: boolean; children?: React.ReactNode; className?: string; 'aria-label'?: string
            }) =>
              React.createElement(MockButton, { type: 'button', disabled, className, 'aria-label': ariaLabel, 'data-testid': 'add-attachment', children: children}),
  },
  AttachmentPrimitive: {
    Remove: ({ children, className, 'aria-label': ariaLabel }: { children?: React.ReactNode; className?: string; 'aria-label'?: string }) =>
              React.createElement(MockButton, { type: 'button', className, 'aria-label': ariaLabel, children: children}),
  },
  ActionBarPrimitive: {
    Root: ({ children, className }: { children: React.ReactNode; className?: string }) =>
              React.createElement('div', { className }, children),
  },
  useComposerRuntime: vi.fn(() => ({
          getState: () => ({ text: '' }),
          setText: vi.fn(),
          addAttachment: vi.fn(),
          subscribe: vi.fn(() => vi.fn()),
        })),
  useMessage: () => ({
          id: 'msg_1',
          role: 'assistant',
          status: { type: 'complete' },
          content: [],
        }),
}))

const WARNING = 'Could not refresh the team. This list may be out of date.'
const team = (...members: string[]) => [{ id: 'ws-1', name: 'Test Workspace', core_team: members }]
const offered = () => screen.queryAllByTestId('agent-mention-item').map((row) => row.textContent)
const type = (value: string) => act(() => { fireEvent.change(screen.getByTestId('chat-input'), { target: { value } }) })

function Page() {
  useAgentsCrossTabRefresh()
  return <OmnipusComposer />
}

/** The team was read once with Mia only; `teamFails` makes the next read of it fail. */
async function openPage({ teamFails }: { teamFails: boolean }) {
  render(<QueryClientProvider client={queryClient}><Page /></QueryClientProvider>)
  await waitFor(() => expect(readTeams).toHaveBeenCalled())
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  if (teamFails) readTeams.mockRejectedValue(new TypeError('Failed to fetch'))
  const before = readTeams.mock.calls.length
  act(() => { window.dispatchEvent(new Event('focus')) })
  await waitFor(() => expect(readTeams.mock.calls.length).toBeGreaterThan(before))
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
}

const defaults = queryClient.getDefaultOptions()
beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  Element.prototype.scrollIntoView = () => {}
  queryClient.clear()
  queryClient.setDefaultOptions({ ...defaults, queries: { ...defaults.queries, retry: false } })
  readTeams.mockReset().mockResolvedValue(team('mia'))
  act(() => {
    useChatStore.setState({ messages: [], isStreaming: false, isReplaying: false, toolCalls: {} })
    useConnectionStore.setState({ connection: null, isConnected: true, connectionError: null })
    useSessionStore.setState({ activeSessionId: 'chat-1', activeAgentId: 'jim' })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
  })
})
afterEach(() => {
  cleanup()
  queryClient.clear()
  queryClient.setDefaultOptions(defaults)
  vi.unstubAllGlobals()
})

it('says that the team may be out of date when no known member matches, and Retry shows the new member', async () => {
  await openPage({ teamFails: true })
  type('@No')
  expect(screen.getByRole('alert')).toHaveTextContent(WARNING)
  expect(offered()).toEqual([])
  expect(screen.queryByRole('listbox'), 'no empty list box').not.toBeInTheDocument()

  readTeams.mockResolvedValue(team('mia', 'nora'))
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(offered()).toEqual(['@Nora']))
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('shows nothing for a name without a match while the team is up to date', async () => {
  await openPage({ teamFails: false })
  type('@No')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
})

it('stays away while the message to a known member is written', async () => {
  await openPage({ teamFails: true })
  type('@Mia')
  expect(screen.getByRole('alert')).toBeInTheDocument()
  expect(offered()).toEqual(['@Mia'])
  type('@Mia can you look at this')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it.each([
  ['the message field', () => screen.getByTestId('chat-input')],
  ['the Retry button', () => screen.getByRole('button', { name: 'Retry' })],
])('while a reply is written, Escape in %s closes the warning first, and the next Escape stops the reply', async (_place, focused) => {
  await openPage({ teamFails: true })
  const cancelStream = vi.fn()
  const realCancelStream = useChatStore.getState().cancelStream
  act(() => { useChatStore.setState({ isStreaming: true, cancelStream }) })
  try {
    type('@No')
    expect(screen.getByRole('alert')).toHaveTextContent(WARNING)
    const place = focused()
    act(() => { place.focus() })

    act(() => { fireEvent.keyDown(place, { key: 'Escape' }) })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(cancelStream).not.toHaveBeenCalled()

    act(() => { fireEvent.keyDown(screen.getByTestId('chat-input'), { key: 'Escape' }) })
    expect(cancelStream).toHaveBeenCalledTimes(1)
  } finally {
    act(() => { useChatStore.setState({ isStreaming: false, cancelStream: realCancelStream }) })
  }
})
