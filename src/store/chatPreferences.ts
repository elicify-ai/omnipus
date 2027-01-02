import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import { logError } from '@/lib/telemetry'
import { DEFAULT_DETAIL_LEVEL, isDetailLevel, type DetailLevel } from '@/lib/detail-level'

interface ChatPreferencesStore {
  // Chat detail level (notifications spec §12.1): Normal · Verbose · Debug.
  // Local, per-device display preference only — does not cross the
  // gateway/API boundary and does not affect what is stored in the session
  // transcript. The only stored chat preference. Readers decide what shows
  // through src/lib/detail-level.ts::showsDetailRow (§12.1), never from a
  // second derived flag.
  detailLevel: DetailLevel
  setDetailLevel: (level: DetailLevel) => void
}

// What is written to storage: the detail level and nothing else.
type PersistedChatPreferences = Pick<ChatPreferencesStore, 'detailLevel'>

export const useChatPreferencesStore = create<ChatPreferencesStore>()(
  persist<ChatPreferencesStore, [], [], PersistedChatPreferences>(
    (set) => ({
      detailLevel: DEFAULT_DETAIL_LEVEL,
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
      // read into the state. Greenfield (§12.1, FR-L2-6): no migration — a saved
      // object without a valid level, such as the older
      // `{ verboseChatEnabled: true }`, keeps the level the store already
      // has, which at start-up is the default.
      merge: (persisted, current) => {
        const saved = (persisted ?? {}) as { detailLevel?: unknown }
        return { ...current, detailLevel: isDetailLevel(saved.detailLevel) ? saved.detailLevel : current.detailLevel }
      },
    }
  )
)
