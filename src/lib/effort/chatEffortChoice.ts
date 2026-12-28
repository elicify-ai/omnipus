// chatEffortChoice.ts — the chat's effort outside React: saving it with the
// per-chat model choice (FR-055) and the web `/effort` command (FR-023,
// S-41: delivery client, handled in the browser, no server message, no
// agent write).

import { queryClient } from '@/lib/queryClient'
import { generateId } from '@/lib/constants'
import { PROVIDERS_CATALOG_QUERY_KEY } from '@/lib/providersCatalogQuery'
import type { Agent, Config, ProvidersCatalog } from '@/lib/api'
import { chatInheritedEffort, decideWebEffort } from '@/lib/effort/chatEffort'
import { findServedRow } from '@/lib/effort/servedReasoning'
import { agentModelPair } from '@/lib/agents/modelToProvider'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { chosenInChat, endEffortOnlyChoice, warnModelChoiceStorageFailure, writeSessionModelChoice } from '@/store/chat/model-choice'
import type { ChatMessage } from '@/store/chat/types'

/** Saves the person's choice in this session: the picked pair, its effort, or an effort alone. */
export function saveChatChoice(sessionId: string | null | undefined): void {
  const { nextModel, nextModelProvider, nextEffort, nextEffortByCommand } = useChatStore.getState()
  const choice = chosenInChat(nextModel, nextModelProvider, nextEffort, nextEffortByCommand)
  warnModelChoiceStorageFailure(choice ? writeSessionModelChoice(sessionId, choice) : endEffortOnlyChoice(sessionId))
}

/** The agent setting a Not set chat inherits, from the cached agents and configuration. */
export function cachedChatInheritedEffort(agentId: string | null): string {
  const agents = queryClient.getQueryData<Agent[]>(['agents']) ?? []
  const config = queryClient.getQueryData<Config>(['config'])
  const agent = agents.find((a) => a.id === agentId)
  return chatInheritedEffort(agent, config?.agents?.defaults?.default_model?.reasoning_effort)
}

function reply(appendMessage: (message: ChatMessage) => void, content: string): void {
  appendMessage({ id: generateId(), role: 'system', content, timestamp: new Date().toISOString(), status: 'done' })
}

/**
 * `/effort [level|on|off|default|reset]` typed in the web composer. Replies
 * locally; a valid value becomes this conversation's effort ("set for this
 * conversation", gold dot). Nothing goes to the server. Without a picked model
 * the level list of the agent's present model decides.
 */
export function runWebEffortCommand(argument: string, appendMessage: (message: ChatMessage) => void): void {
  const loadingReply = "This model's effort options are still loading. Try again in a moment."
  const { nextModel, nextModelProvider, nextEffort, setNextEffort } = useChatStore.getState()
  const { activeAgentId, activeSessionId } = useSessionStore.getState()
  const agent = queryClient.getQueryData<Agent[]>(['agents'])?.find((a) => a.id === activeAgentId)
  const { model, provider } = nextModel ? { model: nextModel, provider: nextModelProvider } : agentModelPair(agent)
  if (!model) {
    const agentsState = queryClient.getQueryState(['agents'])
    const agentsLoading = agentsState?.status === 'pending' && agentsState.fetchStatus === 'fetching'
    const agentsFailed = !agent && agentsState?.status === 'error'
    reply(appendMessage, agentsLoading ? loadingReply
      : agentsFailed ? "This agent's model could not be loaded, so its effort options are unknown. Open the model list and press Retry."
        : 'Pick a model for this chat first; effort belongs to a model.')
    return
  }
  const catalog = queryClient.getQueryData<ProvidersCatalog>(PROVIDERS_CATALOG_QUERY_KEY)
  if (!catalog) {
    reply(appendMessage, loadingReply)
    return
  }
  const decision = decideWebEffort(
    {
      model,
      row: findServedRow(catalog, provider ?? '', model),
      current: nextEffort,
      agentSetting: cachedChatInheritedEffort(activeAgentId),
    },
    argument,
  )
  if (decision.change) {
    setNextEffort(decision.change.value, decision.change.value !== '', 'user')
    saveChatChoice(activeSessionId)
  }
  reply(appendMessage, decision.reply)
}
