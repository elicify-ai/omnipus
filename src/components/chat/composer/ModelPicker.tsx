import { useCallback, useLayoutEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ModelSelector } from '@/components/ui/model-selector'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { fetchAgents, fetchProviders } from '@/lib/api'
import { isProviderUsable } from '@/lib/providerStatus'
import { agentModelPair, resolveUniqueModelProvider } from '@/lib/agents/modelToProvider'
import { writeSessionModelChoice, warnModelChoiceStorageFailure } from '@/store/chat/model-choice'
import { NO_CHAT_KEY, readChatChoice } from '@/store/chat/drafts'
import { cn } from '@/lib/utils'
import { useOpenDraftKey } from './useSessionDraftBinding'
import { ComposerEffortChip, useComposerEffort } from './ComposerEffortChip'
import { saveChatChoice } from '@/lib/effort/chatEffortChoice'

/**
 * ModelPicker — the per-message model selector + its data wiring.
 *
 * The box follows one rule: a model the person picked in this chat is shown,
 * kept and sent; without such a pick the box shows the agent's present model
 * as its placeholder and nothing is written to the store, so the message names
 * no model and the agent's own model answers. The value is never taken from
 * earlier answers. Same testid (`composer-model-selector`).
 */
export function ModelPicker({
  className,
  disabled = false,
  tabIndex,
}: {
  className?: string
  /** Read-only mode (e.g. agentRemoved) — disables the underlying ModelSelector trigger. */
  disabled?: boolean
  /** Explicit tab-order position — composer tab ring, see the map in ChatControls.tsx. */
  tabIndex?: number
}) {
  const activeAgentId = useSessionStore((s) => s.activeAgentId)
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const nextModel = useChatStore((s) => s.nextModel)
  const nextEffort = useChatStore((s) => s.nextEffort)
  // H6 (provider hotfix 2026-10-13): the provider row an explicit pick was
  // made under — the (provider, model) selection identity. null = none recorded.
  const nextModelProvider = useChatStore((s) => s.nextModelProvider)
  const setNextModel = useChatStore((s) => s.setNextModel)
  const setNextEffort = useChatStore((s) => s.setNextEffort)
  const addToast = useUiStore((s) => s.addToast)
  const modelSelectorOpen = useUiStore((s) => s.modelSelectorOpen)
  const setModelSelectorOpen = useUiStore((s) => s.setModelSelectorOpen)

  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })
  const { data: agents = [] } = agentsQuery

  const providersQuery = useQuery({ queryKey: ['providers'], queryFn: fetchProviders })
  const { data: providers = [] } = providersQuery
  // Subscription providers (openai-chatgpt et al.) are `signed_in`, never
  // `connected` (ADR-068 FR-034) — filter on USABILITY (connected OR
  // signed_in, via the one predicate in providerStatus.ts), not on a key
  // being connected, or every subscription provider's models silently
  // vanish from the picker.
  const usableProviders = providers.filter((p) => isProviderUsable(p.status))
  const availableModels = usableProviders.flatMap((p) => p.models ?? [])
  // H6: `providerId` on each group is what makes the selector's
  // `resolveProviderId`/`onPairChange` emit the real routing key — without it
  // every pick emitted provider:'' and the picked provider was unknowable.
  const providerGroups = usableProviders
    .filter((p) => (p.models ?? []).length > 0)
    .map((p) => ({
      providerName: p.display_name ?? p.name ?? p.id,
      providerId: p.id,
      models: p.models ?? [],
    }))
  const activeAgent = agents.find((a) => a.id === activeAgentId)
  const agentPair = agentModelPair(activeAgent)

  // Opening another chat, saved or not, shows the choice the person made there,
  // or none. Later messages, history and agent lists never touch the choice.
  // A layout effect, so the box never paints the previous chat's choice.
  const chatKey = useOpenDraftKey()
  const opened = useRef({ chatKey: '', sessionId: null as string | null, agentId: null as string | null, pendingMessageId: null as string | null })
  useLayoutEffect(() => {
    // A placeholder screen without a chat of its own cannot send and has no choice.
    if (activeSessionId === '__pending' && chatKey === NO_CHAT_KEY) return
    const previous = opened.current
    if (previous.chatKey === chatKey && previous.sessionId === activeSessionId && previous.agentId === activeAgentId) return
    opened.current = {
      chatKey, sessionId: activeSessionId, agentId: activeAgentId,
      pendingMessageId: activeSessionId === '__pending' ? useChatStore.getState().pendingFirstSend?.clientMessageId ?? null : null,
    }
    if (previous.chatKey === chatKey) {
      // A change of agent keeps the person's choice in a saved chat or under a
      // message on its way. A new chat without a message starts afresh.
      if (activeSessionId || previous.agentId === activeAgentId) return
      setNextModel(null, null, 'user')
      setNextEffort('', false)
      return
    }
    // A chat the server opened on its own, without the person's first message,
    // keeps the choice made while it was opening. Nothing else is carried over.
    const openedByServer = previous.sessionId === '__pending' && !!activeSessionId && previous.pendingMessageId === null
      && useSessionStore.getState().attachedSessionType === null
    const own = readChatChoice(chatKey)
    warnModelChoiceStorageFailure(own.failure)
    const choice = own.choice ?? (openedByServer ? readChatChoice(previous.chatKey).choice : null)
    setNextModel(choice?.model ?? null, choice?.provider ?? null)
    // A chat never inherits another chat's effort (S-41).
    setNextEffort(choice?.effort ?? '', choice?.effortByCommand === true)
  }, [chatKey, activeSessionId, activeAgentId, setNextModel, setNextEffort])

  function clearModelField() {
    setNextModel(null, null, 'user')
    // Clear the session's explicit choice at once; no send or response required.
    warnModelChoiceStorageFailure(writeSessionModelChoice(activeSessionId, null))
    setNextEffort('', false)
    // The note of an earlier switch speaks of an effort that is gone now.
    effort.setNote(null)
    addToast({ message: 'Reverted to agent default for next message', variant: 'default' })
  }

  // H6 (provider hotfix 2026-10-13): the pick is the (provider, model) PAIR —
  // record which provider row it was made under so only that row shows the
  // check when two providers serve the same slug. NOT called for free-text
  // picks (none exist here — the picker is constrained to the catalog).
  // Effort levels FR-047/FR-055: every pick goes through the shared
  // model-and-effort switch (map, note or the blocked step); this commits the
  // chosen pair once the switch completes. The effort is set right after and
  // saved with the pair by saveChatChoice.
  const commitPair = useCallback((pair: { model: string; provider: string }) => {
    if (!pair.model) return
    setNextModel(pair.model, pair.provider || null, 'user')
  }, [setNextModel])

  // The model that answers the next message: the person's pick, else the
  // agent's. A provider that was never recorded resolves only when exactly one
  // usable provider serves the model; otherwise it stays unknown. One case is
  // known all the same: a saved model without a provider that is the agent's
  // own model is answered by the agent's provider, because the server changes
  // nothing for a message that names the loaded model and no provider. Shown
  // only; the saved choice is not touched.
  const ownProvider = nextModelProvider ?? (nextModel === agentPair.model ? agentPair.provider : null)
  const answering = nextModel ? { model: nextModel, provider: ownProvider } : agentPair
  const answeringModel = answering.model ?? ''
  const displayProvider = answering.provider ?? resolveUniqueModelProvider(usableProviders, answeringModel)
  const effort = useComposerEffort({
    agent: activeAgent,
    model: answeringModel,
    provider: displayProvider,
    commitPair: (pair) => {
      commitPair(pair)
      // #1436: the grouped pick's (provider, model) pair is the recorded
      // identity — restoring it lands the check on exactly the row it was
      // chosen under, even when the slug is served by more than one provider.
      queueMicrotask(() => saveChatChoice(activeSessionId))
    },
  })

  // Without a known model the box says why. A list that failed to load, or to
  // refresh, keeps the known model on screen and offers Retry in the list.
  const placeholder = agentPair.model
    ?? (agentsQuery.isPending ? 'Loading model…' : agentsQuery.isError ? 'Could not load models' : 'Select a model…')
  const listFailed = agentsQuery.isError || providersQuery.isError
  const mayBeOutdated = agentsQuery.isError && !nextModel && !!agentPair.model
  function retryLists() {
    if (agentsQuery.isError) void agentsQuery.refetch()
    if (providersQuery.isError) void providersQuery.refetch()
  }

  // The agent's own model stays on offer when no usable provider lists it: as
  // the first row, with the usual default mark. It is added only once both
  // lists are loaded, so a list that is late or failed never looks as if the
  // model were missing from it. A listed agent model is left exactly as it is,
  // and so is an empty list: its hint and the way to type a name stay.
  // The agent's default is a pair: with a known provider only that provider's
  // listing counts, so the same name under another provider does not hide the
  // row. Without a known provider the name under any provider counts.
  const listsLoaded = !listFailed && !agentsQuery.isPending && !providersQuery.isPending
  const agentModel = agentPair.model ?? ''
  const nameListed = availableModels.includes(agentModel)
  const agentModelListed = agentPair.provider
    ? usableProviders.some((p) => p.id === agentPair.provider && (p.models ?? []).includes(agentModel))
    : nameListed
  const unlistedAgentModel = listsLoaded && availableModels.length > 0 && agentPair.model && !agentModelListed
    ? agentPair.model
    : null
  const offeredGroups = unlistedAgentModel
    ? [{ providerName: '', providerId: agentPair.provider ?? undefined, models: [unlistedAgentModel] }, ...providerGroups]
    : providerGroups

  function onSelectorChange(model: string) {
    // An empty pick hands the chat back to the agent's model (no switch to map).
    if (model === '') {
      clearModelField()
      return
    }
    // The unlisted agent model cannot be stored as a pick of this chat: its
    // provider does not offer it. Choosing its row hands the chat back to the
    // agent. When another provider lists the same name, only the row's
    // provider tells the two apart, so the pair decides below.
    if (model === unlistedAgentModel) {
      if (!nameListed && (nextModel || nextEffort)) clearModelField()
      return
    }
    effort.switcher.selectorHandlers.onChange(model)
  }
  function onSelectorPairChange(pair: { model: string; provider: string }) {
    if (pair.model === unlistedAgentModel) {
      if (!nameListed) return
      if (pair.provider === agentPair.provider) {
        if (nextModel || nextEffort) clearModelField()
        return
      }
    }
    effort.switcher.selectorHandlers.onPairChange(pair)
  }

  return (
    <>
    <div
      className={cn(
        // No pointer-coarse min-height: the 44px floor on this WRAPPER (while
        // the trigger inside stayed h-7, top-aligned) pushed the model
        // selector out of line with its h-7 siblings on touch devices.
        'min-w-0 w-[160px] shrink-0 flex items-center',
        className,
      )}
    >
      <ModelSelector
        variant="ghost"
        models={availableModels}
        value={nextModel ?? ''}
        valueProvider={displayProvider}
        onChange={onSelectorChange}
        onPairChange={onSelectorPairChange}
        // #1436: mark the agent's default row so the user can see which model
        // is the default and switch back to it deliberately. The mark follows
        // the (provider, model) pair, not the bare slug.
        defaultModel={agentPair.model}
        defaultProvider={agentPair.provider}
        placeholder={placeholder}
        providerGroups={offeredGroups}
        triggerTestId="composer-model-selector"
        // #2062 (visual audit F14): a 28rem list so long vendor/model ids
        // read in full instead of being cut at their start.
        popoverWidth="wide"
        constrainToCatalog
        emptyCatalogHint="Connect a provider to pick a model"
        // The hint replaces the box only when no provider is connected; in every
        // other case, also with an empty list, the box shows the model that answers.
        keepTrigger={listFailed || providersQuery.isPending || usableProviders.length > 0}
        catalogStatus={listFailed ? 'error' : providersQuery.isPending ? 'loading' : 'ready'}
        catalogErrorMessage={mayBeOutdated
          ? 'Could not refresh the model list. The model shown may be out of date.'
          : 'Could not load the model list.'}
        onRetryCatalog={listFailed ? retryLists : undefined}
        // A typed name switches this chat's model, so it is taken only when confirmed.
        typedModelFor={chatKey}
        open={modelSelectorOpen}
        onOpenChange={setModelSelectorOpen}
        disabled={disabled}
        tabIndex={tabIndex}
      />
    </div>
    {/* Effort chip: same tab slot as the model button, next in DOM order. */}
    <ComposerEffortChip
      effort={effort}
      model={answeringModel}
      provider={displayProvider}
      disabled={disabled}
      tabIndex={tabIndex}
      onSaved={() => saveChatChoice(activeSessionId)}
    />
    </>
  )
}
