/**
 * verbose-chat.ts — seed the chat's Detail level "Verbose" before the app loads.
 *
 * The default level is Normal, where a tool call is a name-only line
 * (notifications spec §12.2 row L6). A spec that checks a call's content (its
 * input, output, status or full badge) opts into Verbose first.
 *
 * STORAGE KEY / SHAPE — src/store/chatPreferences.ts (the zustand `persist`
 * middleware's `name` and `partialize`):
 *
 *   localStorage key:   "omnipus-chat-preferences"
 *   localStorage value: {"state":{"detailLevel":"verbose"},"version":0}
 *
 * MECHANISM: `page.addInitScript()` runs before the page's own scripts on
 * every later navigation (including reload) for the rest of that page's
 * lifetime. Call this before the navigation that must render at Verbose — an
 * init script only applies to navigations that happen after it is registered.
 */

import type { Page } from '@playwright/test'

/** The zustand `persist` middleware's storage key for chat display preferences. */
export const CHAT_PREFERENCES_STORAGE_KEY = 'omnipus-chat-preferences'

/**
 * Seed localStorage so `useChatPreferencesStore`'s persist middleware
 * rehydrates with `detailLevel: 'verbose'` on every navigation from this point
 * on (including reload / re-open-session round trips).
 *
 * Idempotent and safe to call more than once on the same page — each call
 * registers another init script, and all of them write the identical value.
 */
export async function enableVerboseChat(page: Page): Promise<void> {
  await page.addInitScript(() => {
    localStorage.setItem(
      'omnipus-chat-preferences',
      JSON.stringify({ state: { detailLevel: 'verbose' }, version: 0 }),
    )
  })
}
