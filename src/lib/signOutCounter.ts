// signOutCounter.ts — the seam between the forced sign-out and the chat side
// (signed-in-browsers-spec.md FR-097).
//
// bound-send.ts registers its counter here at load; authLogout.ts::forceLogout
// reads it before the sign-out listeners drop the drafts it counts. A
// separate, import-free module, so neither side imports the other.

/** What the ended browser could not keep (FR-097): counts only, never text. */
export interface UnsentCounts { // not-wire-format: in-browser counts kept across the hash redirect
  /** Typed text, queued and failed messages: dropped with the sign-in. */
  notKept: number
  /** Messages handed to the server whose delivery was not confirmed. */
  mayNotBeSent: number
}

export const NO_UNSENT: UnsentCounts = { notKept: 0, mayNotBeSent: 0 }

let unsentCounter: (() => UnsentCounts) | null = null

export function registerUnsentCounter(counter: (() => UnsentCounts) | null): void {
  unsentCounter = counter
}

/** The registered counter's answer, or no counts when none is registered or it fails. */
export function countUnsent(): UnsentCounts {
  if (!unsentCounter) return NO_UNSENT
  try {
    return unsentCounter()
  } catch {
    // A counting failure must never stop the sign-out itself; the notice
    // then shows no counts.
    return NO_UNSENT
  }
}
