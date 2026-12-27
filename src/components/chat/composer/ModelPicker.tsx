import { useCallback, useEffect, useMemo, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ModelSelector } from '@/components/ui/model-selector'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { fetchAgents, fetchProviders } from '@/lib/api'
import { isProviderUsable } from '@/lib/providerStatus'
import { resolveUniqueModelProvider } from '@/lib/agents/modelToProvider'
import { readSessionModelChoice, writeSessionModelChoice, warnModelChoiceStorageFailure } from '@/store/chat/model-choice'
import { cn } from '@/lib/utils'
import { ComposerEffortChip, useComposerEffort } from './ComposerEffortChip'
import { saveChatChoice } from '@/lib/effort/chatEffortChoice'

// In-page selection bookkeeping only; never persisted or sent to the gateway.
interface ModelOpening {
  key: string
  source: 'auto' | 'user' | 'sent'
  followAgentDefault: boolean
  pendingMessageId: string | null
  historyComplete: boolean
  modelFilled: boolean
  lastUserMessageAt: number | null
}

/**
 * ModelPicker — the per-message model selector + its data wiring.
 *
 * Extracted with logic unchanged from ChatControls. Carries the model-only state: the
 * connected-providers query (`availableModels` / `providerGroups`), the
 * `nextModel` / `setNextModel` chat-store slice, the `transcriptLastModel`
 * + `activeAgentModel` memos, and the navigation-aware re-seed effect that
 * makes a model pick sticky within a conversation. Same testid
 * (`composer-model-selector`).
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
  const messages = useChatStore((s) => s.messages)
  // Read the named bucket: navigation publishes its key before projecting the
  // foreground chat, and a live-send baseline must never belong to the old one.
  const historyLoaded = useChatStore((s) => activeSessionId
    ? s.sessionsById[activeSessionId]?.history.historyLoaded ?? false : false)
  const lastUserMessageAt = useChatStore((s) => activeSessionId
    ? s.sessionsById[activeSessionId]?.lastUserMessageAt ?? null : null)
  const nextModel = useChatStore((s) => s.nextModel)
  // H6 (provider hotfix 2026-10-13): the provider row an explicit pick was
  // made under — the (provider, model) selection identity. null = seeded.
  const nextModelProvider = useChatStore((s) => s.nextModelProvider)
  const setNextModel = useChatStore((s) => s.setNextModel)
  const setNextEffort = useChatStore((s) => s.setNextEffort)
  const addToast = useUiStore((s) => s.addToast)
  const modelSelectorOpen = useUiStore((s) => s.modelSelectorOpen)
  const setModelSelectorOpen = useUiStore((s) => s.setModelSelectorOpen)

  const { data: agents = [] } = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })

  const { data: providers = [] } = useQuery({ queryKey: ['providers'], queryFn: fetchProviders })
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
  // Display-provider resolution for SEEDED
  // values resolves a provider only when EXACTLY ONE usable provider serves
  // the slug. First-wins (the old lookup) presented list order as if it were
  // a recorded choice — the wrong row showed the check whenever two
  // providers advertise the same model. Ambiguous → no row chosen (unknown).
  // The AGENT-default seed no longer goes through this at all: the agent
  // response carries an explicit provider, passed through in the seed below.

  const transcriptLastModel = useMemo<string | null>(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i]
      if (m.role !== 'assistant') continue
      const model = m.model
      if (typeof model === 'string' && model.trim().length > 0) {
        return model.trim()
      }
    }
    return null
  }, [messages])

  const activeAgentModel = useMemo<string | null>(() => {
    const agent = agents.find((a) => a.id === activeAgentId)
    if (!agent || typeof agent.model !== 'string') return null
    const trimmed = agent.model.trim()
    return trimmed.length > 0 ? trimmed : null
  }, [agents, activeAgentId])

  // The agent's own provider routing key. The
  // Agent response carries an explicit `provider` field; an agent-default
  // seed must carry it through instead of dropping it and letting the
  // display guess.
  const activeAgentProvider = useMemo<string | null>(() => {
    const agent = agents.find((a) => a.id === activeAgentId)
    if (!agent || typeof agent.provider !== 'string') return null
    const trimmed = agent.provider.trim()
    return trimmed.length > 0 ? trimmed : null
  }, [agents, activeAgentId])

  // Open immediately: restore this chat's choice, or its transcript/default.
  // Agents may fill a missing default later. The first successful history load
  // may replace an automatic default once; an empty page also completes it.
  // Picks and live sends win; later messages, pages and reconnects never re-seed.
  const modelOpening = useRef<ModelOpening>({
    key: '', source: 'auto', followAgentDefault: false, pendingMessageId: null,
    historyComplete: false, modelFilled: false, lastUserMessageAt: null,
  })
  useEffect(() => {
    const opening = modelOpening.current
    const sentSinceOpening = lastUserMessageAt !== null && lastUserMessageAt !== opening.lastUserMessageAt
    if (sentSinceOpening) opening.followAgentDefault = false
    const seedKey = `${activeSessionId ?? ''}::${activeAgentId ?? ''}`
    if (seedKey !== opening.key) {
      const prevSession = opening.key.split('::')[0]
      opening.key = seedKey
      if (activeSessionId !== prevSession) opening.followAgentDefault = false
      if (activeSessionId === '__pending') {
        opening.pendingMessageId = useChatStore.getState().pendingFirstSend?.clientMessageId ?? null
        return
      }
      const wasOrdinaryFirstSend = opening.pendingMessageId !== null
      opening.pendingMessageId = null
      // Only a correlated ordinary-first-send receipt saves the draft choice.
      // Non-ordinary kickoff materialization keeps its existing in-page pair.
      if (prevSession === '__pending' && activeSessionId && !wasOrdinaryFirstSend
        && useSessionStore.getState().attachedSessionType === null) {
        opening.historyComplete = true
        opening.modelFilled = true
        opening.lastUserMessageAt = lastUserMessageAt
        return
      }
      if (activeSessionId !== prevSession) opening.source = 'auto'
      else if (opening.source !== 'auto') return

      opening.historyComplete = historyLoaded || opening.followAgentDefault
      opening.lastUserMessageAt = lastUserMessageAt
      opening.modelFilled = false
      if (opening.followAgentDefault) {
        // An explicit clear follows the new agent, not the transcript.
        // A missing default may still arrive with the agents list later.
        opening.modelFilled = activeAgentModel !== null
        setNextEffort('', false)
        setNextModel(activeAgentModel, activeAgentProvider)
        return
      }
      const { choice: storedChoice, failure } = readSessionModelChoice(activeSessionId)
      warnModelChoiceStorageFailure(failure)
      if (storedChoice) {
        opening.source = 'user'
        opening.modelFilled = true
        setNextModel(storedChoice.model, storedChoice.provider)
        setNextEffort(storedChoice.effort ?? '', storedChoice.effortByCommand === true)
        return
      }
      // A new conversation never inherits another chat's effort (S-41).
      setNextEffort('', false)
      const model = transcriptLastModel ?? activeAgentModel
      opening.modelFilled = model !== null
      // Agent defaults carry their provider; transcripts have no recorded one.
      setNextModel(model, transcriptLastModel ? null : activeAgentProvider)
      return
    }
    if (activeSessionId === '__pending' || opening.source !== 'auto') return

    if (sentSinceOpening && nextModel) {
      opening.source = 'sent'
      return
    }
    if (opening.historyComplete && opening.modelFilled) return
    const { choice: storedChoice, failure } = readSessionModelChoice(activeSessionId)
    warnModelChoiceStorageFailure(failure)
    if (storedChoice || useChatStore.getState().explicitNextModelChoice) {
      opening.source = 'user'
      return
    }
    // A send without a loaded agents list still uses the agent's default;
    // fill that default when known, but never substitute an older history model.
    if (sentSinceOpening) opening.historyComplete = true
    if (!opening.historyComplete && historyLoaded) {
      opening.historyComplete = true
      if (transcriptLastModel) {
        opening.modelFilled = true
        setNextModel(transcriptLastModel, null)
        return
      }
    }
    if (!opening.modelFilled && !nextModel && activeAgentModel) {
      opening.modelFilled = true
      setNextModel(activeAgentModel, activeAgentProvider)
    }
  }, [activeSessionId, activeAgentId, transcriptLastModel, historyLoaded, lastUserMessageAt,
    nextModel, activeAgentModel, activeAgentProvider, setNextModel, setNextEffort, modelOpening])

  function clearModelField() {
    setNextModel(null, null, 'user')
    // Clearing is the user's own action, not a derived seed. Return to
    // auto-follow so a later agent-only change may apply its default.
    modelOpening.current.source = 'auto'
    modelOpening.current.followAgentDefault = true
    modelOpening.current.lastUserMessageAt = lastUserMessageAt
    // Clear the session's explicit choice at once; no send or response required.
    // Keep the field empty, using the agent default on send.
    // History and late agents must not refill it during this opening.
    warnModelChoiceStorageFailure(writeSessionModelChoice(activeSessionId, null))
    modelOpening.current.historyComplete = true
    modelOpening.current.modelFilled = true
    setNextEffort('', false)
    addToast({ message: 'Reverted to agent default for next message', variant: 'default' })
  }

  // H6 (provider hotfix 2026-10-13): the pick is the (provider, model) PAIR —
  // record which provider row it was made under so only that row shows the
  // check when two providers serve the same slug. NOT called for free-text
  // picks (none exist here — the picker is constrained to the catalog).
  // The wire carries model only today (`metadata.model_name`); see the
  // nextModelProvider store comment for the field this becomes if the
  // contract gains `metadata.provider`.
  // Effort levels FR-047/FR-055: every pick goes through the shared
  // model-and-effort switch (map, note or the blocked step); this commits the
  // chosen pair once the switch completes. The effort is set right after and
  // saved with the pair by saveChatChoice.
  const commitPair = useCallback((pair: { model: string; provider: string }) => {
    if (!pair.model) return
    modelOpening.current.source = 'user'
    modelOpening.current.followAgentDefault = false
    setNextModel(pair.model, pair.provider || null, 'user')
  }, [setNextModel, modelOpening])

  const activeAgent = agents.find((a) => a.id === activeAgentId)
  const displayProvider = nextModelProvider ?? resolveUniqueModelProvider(usableProviders, nextModel ?? '')
  const effort = useComposerEffort({
    agent: activeAgent,
    model: nextModel ?? '',
    provider: displayProvider ?? '',
    commitPair: (pair) => {
      commitPair(pair)
      // #1436: the grouped pick's (provider, model) pair is the recorded
      // identity — restoring it lands the check on exactly the row it was
      // chosen under, even when the slug is served by more than one provider.
      queueMicrotask(() => saveChatChoice(activeSessionId))
    },
  })

  function onSelectorChange(model: string) {
    // An empty pick hands the chat back to auto-follow (no switch to map).
    if (model === '') {
      clearModelField()
      return
    }
    effort.switcher.selectorHandlers.onChange(model)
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
        // H6: the picked provider when there is one (explicit pick, or the
        // agent-default seed's carried provider); a provider-less seed
        // resolves a row only when exactly one provider serves the slug —
        // ambiguous seeds show NO chosen row instead of a first-listed guess.
        valueProvider={displayProvider}
        onChange={onSelectorChange}
        onPairChange={effort.switcher.selectorHandlers.onPairChange}
        // #1436: mark the agent's default row so the user can see which model
        // is the default and switch back to it deliberately. The mark follows
        // the (provider, model) pair, not the bare slug.
        defaultModel={activeAgentModel}
        defaultProvider={activeAgentProvider}
        placeholder={activeAgentModel ?? 'Select a model…'}
        providerGroups={providerGroups}
        triggerTestId="composer-model-selector"
        // #2062 (visual audit F14): a 28rem list so long vendor/model ids
        // read in full instead of being cut at their start.
        popoverWidth="wide"
        constrainToCatalog
        emptyCatalogHint="Connect a provider to pick a model"
        open={modelSelectorOpen}
        onOpenChange={setModelSelectorOpen}
        disabled={disabled}
        tabIndex={tabIndex}
      />
    </div>
    {/* Effort chip: same tab slot as the model button, next in DOM order. */}
    <ComposerEffortChip
      effort={effort}
      model={nextModel ?? ''}
      provider={displayProvider ?? ''}
      disabled={disabled}
      tabIndex={tabIndex}
      onSaved={() => saveChatChoice(activeSessionId)}
    />
    </>
  )
}
