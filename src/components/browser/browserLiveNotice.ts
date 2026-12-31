// The live view's one connection message (#2334). Picture and input recover
// on their own, so the panel says nothing while they do; it shows at most one
// of four texts, never two at once. Reasons and attempt numbers go to the log.

export type BrowserLiveNotice = 'reload' | 'not-connected' | 'inputs-dropped' | 'opening'

export const BROWSER_LIVE_NOTICE_TEXT: Record<BrowserLiveNotice, string> = {
  opening: 'Connecting to the live browser…',
  'inputs-dropped': "The browser didn't respond. Your last clicks and keys were not carried out.",
  'not-connected': "The live view isn't connected.",
  reload: 'The live browser was updated. Reload the page to use it again.',
}

export const NEW_TAB_INPUT_DROPPED_TEXT = "The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again."

/** The input-state reason an updated server sends to a page that is older
 * than the server. The text is the reload message itself. */
export const RELOAD_REASON = BROWSER_LIVE_NOTICE_TEXT.reload

/** Picture or input not working this long after the clock started: say so,
 * with Retry. The clock starts with the opening, with Retry, and otherwise at
 * the first sign of trouble; a new automatic try does not restart it, and time
 * in a hidden tab does not count. */
export const NOT_CONNECTED_AFTER_MS = 15_000

/** Dim the last picture only after this long without picture or input,
 * counted on the same clock: a page change with 1 s without a picture shows
 * nothing. */
export const PICTURE_DIM_AFTER_MS = 2_000

/** The drop message goes after this long, on the next sent click, or on F6. */
export const INPUTS_DROPPED_NOTICE_MS = 10_000

export interface BrowserLiveNoticeInput { // not-wire-format: local view state, never serialized
  reloadNeeded: boolean
  notConnected: boolean
  inputsDropped: boolean
  /** A picture was shown on this panel since it opened (or since Retry). */
  pictureShown: boolean
  /** Picture and input both work. */
  connected: boolean
}

/** Picks the one message to show, or null. */
export function pickBrowserLiveNotice(input: BrowserLiveNoticeInput): BrowserLiveNotice | null {
  if (input.reloadNeeded) return 'reload'
  if (input.notConnected && !input.connected) return 'not-connected'
  if (input.inputsDropped) return 'inputs-dropped'
  if (!input.pictureShown && !input.connected) return 'opening'
  return null
}
