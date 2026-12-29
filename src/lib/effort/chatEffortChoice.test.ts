// chatEffortChoice.test.ts — the web /effort command while the agent list or
// the model list is not ready. A missing model must not ask the person to pick
// one while the agent list is still loading, and a refused command sets and
// stores nothing.

import { beforeEach, describe, expect, it } from 'vitest'
import { onlineManager } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import { PROVIDERS_CATALOG_QUERY_KEY } from '@/lib/providersCatalogQuery'
import type { Agent, ProvidersCatalog } from '@/lib/api'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import type { ChatMessage } from '@/store/chat/types'
import { runWebEffortCommand } from './chatEffortChoice'

const OLD_SENTENCE = 'Pick a model for this chat first; effort belongs to a model.'
const LOADING_SENTENCE = "This model's effort options are still loading. Try again in a moment."
const MODEL = 'effort-fixture/levels-model'
const STORAGE_KEY = 'omnipus.sessionModelChoice.v1'

function runCommand(argument = 'max'): ChatMessage[] {
  const replies: ChatMessage[] = []
  runWebEffortCommand(argument, (message) => replies.push(message))
  return replies
}

function expectRefusedWithoutSettingOrStoring(replies: ChatMessage[], sentence: string): void {
  expect(replies, 'one local system reply').toHaveLength(1)
  expect(replies[0]).toMatchObject({ role: 'system', content: sentence, status: 'done' })
  const chat = useChatStore.getState()
  expect(chat.nextEffort, 'no effort was set').toBe('')
  expect(chat.nextEffortByCommand, 'no command effort flag was set').toBe(false)
  expect(localStorage.getItem(STORAGE_KEY), 'no model choice was stored').toBeNull()
}

beforeEach(() => {
  onlineManager.setOnline(true)
  queryClient.clear()
  localStorage.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useSessionStore.setState({ activeSessionId: 'session-early-effort', activeAgentId: null })
})

describe('runWebEffortCommand — when no model is set', () => {
  it('answers that the effort options are still loading while the agent list is still loading', async () => {
    let resolveAgents: (agents: Agent[]) => void = () => undefined
    const agentsPromise = new Promise<Agent[]>((resolve) => {
      resolveAgents = resolve
    })
    const loading = queryClient.fetchQuery<Agent[]>({
      queryKey: ['agents'],
      queryFn: () => agentsPromise,
    })
    try {
      expect(queryClient.getQueryState(['agents'])?.status, 'fixture: the agent list is loading').toBe('pending')
      const replies = runCommand()
      expectRefusedWithoutSettingOrStoring(replies, LOADING_SENTENCE)
    } finally {
      resolveAgents([])
      await loading.catch(() => undefined)
    }
  })

  it('keeps the pick-a-model sentence while the agent list query is pending but paused with no network', async () => {
    queryClient.mount()
    onlineManager.setOnline(false)
    let resolveAgents: (agents: Agent[]) => void = () => undefined
    const agentsPromise = new Promise<Agent[]>((resolve) => {
      resolveAgents = resolve
    })
    const paused = queryClient.fetchQuery<Agent[]>({
      queryKey: ['agents'],
      queryFn: () => agentsPromise,
    })
    try {
      expect(
        queryClient.getQueryState(['agents']),
        'fixture: the agent list query is pending and paused',
      ).toMatchObject({ status: 'pending', fetchStatus: 'paused' })
      const replies = runCommand()
      expectRefusedWithoutSettingOrStoring(replies, OLD_SENTENCE)
    } finally {
      onlineManager.setOnline(true)
      resolveAgents([])
      await paused.catch(() => undefined)
      queryClient.unmount()
    }
  })

  it('keeps the pick-a-model sentence when the agent list is present', () => {
    queryClient.setQueryData<Agent[]>(['agents'], [{ id: 'agent-1', name: 'Agent' } as Agent])
    expect(queryClient.getQueryState(['agents'])?.status, 'fixture: the agent list is present').toBe('success')
    const replies = runCommand()
    expectRefusedWithoutSettingOrStoring(replies, OLD_SENTENCE)
  })

  it('explains that the agent model could not load and offers Retry', async () => {
    await queryClient
      .fetchQuery<Agent[]>({
        queryKey: ['agents'],
        queryFn: (): Promise<Agent[]> => Promise.reject(new Error('agents could not be loaded')),
        retry: false,
      })
      .catch(() => undefined)
    expect(queryClient.getQueryState(['agents'])?.status, 'fixture: the agent list failed').toBe('error')
    const replies = runCommand()
    expectRefusedWithoutSettingOrStoring(replies,
      "This agent's model could not be loaded, so its effort options are unknown. Open the model list and press Retry.")
  })
})

describe('runWebEffortCommand — when a model is set', () => {
  it('answers that the effort options are still loading while the model list is missing', () => {
    queryClient.setQueryData<Agent[]>(['agents'], [{ id: 'agent-1', name: 'Agent' } as Agent])
    useChatStore.setState({ nextModel: MODEL, nextModelProvider: 'openrouter' })
    expect(
      queryClient.getQueryData<ProvidersCatalog>(PROVIDERS_CATALOG_QUERY_KEY),
      'fixture: the model list is missing',
    ).toBeUndefined()
    const replies = runCommand()
    expectRefusedWithoutSettingOrStoring(replies, LOADING_SENTENCE)
  })
})
