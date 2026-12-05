// markAskGate — the one commercial-only gate for mark-and-ask (#2054 stage 4,
// part-stage4.md M-1).
//
// The SPA learns the edition from GET /api/v1/state (AppStateIdentity.edition,
// "the ONLY field the UI reads to branch on edition"). Mark-and-ask is shown
// only for the editions listed in MARK_ASK_EDITIONS and is hidden — not
// broken — on the open-source edition ('core') and while the edition is not
// known yet (fail closed, the Sidebar's `localOnly` posture inverted).
//
// Chief Architect ruling: the gate is ONE constant, "not the open-source
// edition". Which commercial versions finally get the feature is the founder's
// call at the stage gate; that call changes this list and nothing else.
//
// Presentation-level only (Q2 accepted): the ask itself is an ordinary chat
// message, which every edition can send.

import { useQuery } from '@tanstack/react-query'
import { fetchAppState } from '@/lib/api'
import type { AppState } from '@/lib/api'

type Edition = AppState['identity']['edition']

/** The editions that show mark-and-ask: the two commercial stamps. */
export const MARK_ASK_EDITIONS: readonly Edition[] = ['desktop', 'hosted']

/** True only for an edition listed in MARK_ASK_EDITIONS; unknown, empty or
 *  any other value is false (fail closed). */
export function isMarkAskEditionEnabled(edition: Edition | null | undefined): boolean {
  return typeof edition === 'string' && (MARK_ASK_EDITIONS as readonly string[]).includes(edition)
}

/** The gate every mark-and-ask control checks. False until /state answers. */
export function useMarkAskEnabled(): boolean {
  const { data } = useQuery({ queryKey: ['app-state'], queryFn: fetchAppState })
  return isMarkAskEditionEnabled(data?.identity?.edition)
}
