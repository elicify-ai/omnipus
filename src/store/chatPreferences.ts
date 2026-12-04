import { create, type StateCreator, type StoreApi, type StoreMutatorIdentifier } from 'zustand'
import { persist } from 'zustand/middleware'
import { logError } from '@/lib/telemetry'
import { DEFAULT_DETAIL_LEVEL, isDetailLevel, verboseChatEnabledFor, type DetailLevel } from '@/lib/detail-level'

interface ChatPreferencesStore {
  // Chat detail level (notifications spec §12.1): Normal · Verbose · Debug.
  // Local, per-device display preference only — does not cross the
  // gateway/API boundary and does not affect what is stored in the session
  // transcript. The only stored chat preference.
  detailLevel: DetailLevel
  setDetailLevel: (level: DetailLevel) => void
  // Derived from detailLevel on every write (src/lib/detail-level.ts
  // verboseChatEnabledFor) and never stored: it has no setter, and a write
  // that names it is overridden by the derivation. Kept so its existing
  // readers stay unchanged in landing 2.
  verboseChatEnabled: boolean
}

type ChatPreferencesSetState = StoreApi<ChatPreferencesStore>['setState']

// What is written to storage: the detail level and nothing else.
type PersistedChatPreferences = Pick<ChatPreferencesStore, 'detailLevel'>

// Wraps every write to the store — the creator's own `set`, persist's
// hydration and `useChatPreferencesStore.setState` — so `verboseChatEnabled`
// always equals the value derived from the resulting `detailLevel`. It is the
// outermost layer, so persist captures the wrapped setState as its own base.
function deriveVerboseChat<Mcs extends [StoreMutatorIdentifier, unknown][]>(
  config: StateCreator<ChatPreferencesStore, [], Mcs>
): StateCreator<ChatPreferencesStore, [], Mcs> {
  return (set, get, api) => {
    const derived = (setState: ChatPreferencesSetState): ChatPreferencesSetState =>
      ((partial: unknown, replace?: boolean) => {
        const resolved = (typeof partial === 'function' ? partial(get()) : partial) as Partial<ChatPreferencesStore>
        const level = resolved.detailLevel ?? get().detailLevel
        const next = { ...resolved, verboseChatEnabled: verboseChatEnabledFor(level) }
        if (replace === true) setState(next as ChatPreferencesStore, true)
        else setState(next)
      }) as ChatPreferencesSetState
    api.setState = derived(api.setState)
    return config(derived(set), get, api)
  }
}

export const useChatPreferencesStore = create<ChatPreferencesStore>()(
  deriveVerboseChat(
    persist<ChatPreferencesStore, [], [], PersistedChatPreferences>(
      (set) => ({
        detailLevel: DEFAULT_DETAIL_LEVEL,
        verboseChatEnabled: verboseChatEnabledFor(DEFAULT_DETAIL_LEVEL),
        setDetailLevel: (level) => set({ detailLevel: level }),
      }),
      {
        name: 'omnipus-chat-preferences',
        // Handle localStorage unavailability gracefully (private browsing).
        storage: {
          getItem: (name) => {
            try {
              const value = localStorage.getItem(name)
              return value ? JSON.parse(value) : null
            } catch (err) {
              logError({
                event: 'chatPreferencesStorageReadFailed',
                name,
                message: err instanceof Error ? err.message : String(err),
              })
              return null
            }
          },
          setItem: (name, value) => {
            try {
              localStorage.setItem(name, JSON.stringify(value))
            } catch (err) {
              logError({
                event: 'chatPreferencesStorageWriteFailed',
                name,
                message: err instanceof Error ? err.message : String(err),
              })
            }
          },
          removeItem: (name) => {
            try {
              localStorage.removeItem(name)
            } catch (err) {
              logError({
                event: 'chatPreferencesStorageRemoveFailed',
                name,
                message: err instanceof Error ? err.message : String(err),
              })
            }
          },
        },
        // Only the detail level is stored.
        partialize: (state) => ({ detailLevel: state.detailLevel }),
        // Read only `detailLevel` from storage; any other saved field is never
        // read into the state. Greenfield (§12.1, G2): no migration — a saved
        // object without a valid level, such as the pre-landing-2
        // `{ verboseChatEnabled: true }`, keeps the level the store already
        // has, which at start-up is the default.
        merge: (persisted, current) => {
          const saved = (persisted ?? {}) as { detailLevel?: unknown }
          return { ...current, detailLevel: isDetailLevel(saved.detailLevel) ? saved.detailLevel : current.detailLevel }
        },
      }
    )
  )
)
