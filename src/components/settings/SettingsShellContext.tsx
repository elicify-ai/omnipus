// SettingsShellContext — what the Settings shell offers every section's Save
// bar (Settings redesign #1519): the page-level live region (FR-018/FR-071),
// the unsaved-draft count that drives the in-app leave guard (FR-014), the
// "Restart now?" window after a Save that stored a restart-gated value
// (FR-033/FR-034), a refresh of the restart banner's list (FR-035) and the
// one password prompt per Save (FR-026). Outside the shell (a component test
// rendering one Save bar alone) every member is a harmless default, so a Save
// bar works without the shell — it then just does not announce or prompt.

import { createContext, useContext } from 'react'
import type { RestartOfferItem } from './restartOffer'

export interface SettingsShellApi { // not-wire-format: React context contract inside the SPA
  /**
   * Polite page-level announcement (one live region for the whole page).
   * `saved` marks a text that says the changes are saved: it is spoken only
   * when no unsaved change is left on the page at that moment.
   */
  announce: (text: string, opts?: { saved?: boolean }) => void
  /** Reports how many unsaved drafts one Save bar (owner) holds; the page sums them. */
  setDraftCount: (owner: string, count: number) => void
  /**
   * Offers the "Restart now?" window for the restart-gated settings a Save
   * just stored. Round U (U-01 to U-03): the server's pending-restart list,
   * read after the Save, decides for every key the same way (see
   * restartOfferLabels). `notApplied` (the write's own answer says a saved
   * value is not in use yet) opens the window at once. `saved` says the whole
   * Save succeeded, so opening the window also announces "Changes saved. Some
   * need a gateway restart."
   */
  offerRestart: (items: RestartOfferItem[], opts?: { saved?: boolean; notApplied?: boolean }) => void
  /** Re-reads GET /config/pending-restart for the banner. */
  refreshPendingRestart: () => void
  /**
   * Asks once for the password (or, in platform mode, a confirmation) for
   * the listed settings. Resolves with the single-use consent token, or
   * null when the person cancels. Undefined outside the shell.
   */
  requestPassword?: (labels: string[]) => Promise<string | null>
  /** True while the Save bar shows (FR-017: Save changes is the only gold button). */
  saveBarVisible: boolean
  setSaveBarVisible: (owner: string, visible: boolean) => void
  /** True only for the default value: no Settings shell around this Save bar. */
  standalone?: boolean
  /**
   * The setting row a search result or a `?row=` link jumps to (FR-075). A
   * section that keeps the row inside a closed group opens that group.
   */
  targetRow?: string
  /** Counts jumps, so a repeat jump to the same row can act again. */
  targetRowJump?: number
  /**
   * Moves focus to the open section's heading: FR-069's fallback when the
   * control that opened a closing dialog is gone and no dialog is left open.
   */
  focusHeading?: () => void
}

const noop = () => {}

export const SettingsShellContext = createContext<SettingsShellApi>({
  announce: noop,
  setDraftCount: noop,
  offerRestart: noop,
  refreshPendingRestart: noop,
  requestPassword: undefined,
  saveBarVisible: false,
  setSaveBarVisible: noop,
  standalone: true,
})

export function useSettingsShell(): SettingsShellApi {
  return useContext(SettingsShellContext)
}
