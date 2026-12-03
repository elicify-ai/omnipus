// The restart offer after a Settings Save (Settings redesign #1519, FR-033;
// fix round U, U-01 to U-03): which saved settings the "Restart now?" window
// names. One rule for every restart-gated key, decided from the server.

/**
 * One restart-gated setting a Save stored: its visible label and, when
 * known, its config key as GET /config/pending-restart names it.
 */
export interface RestartOfferItem { // not-wire-format: restart offer contract inside the SPA
  label: string
  key?: string
}

/**
 * The labels the "Restart now?" window names after a Save, from the server's
 * pending-restart list read after that Save (`pendingAfterSave`):
 *   - an empty list: nothing waits for a restart, so no window. This covers a
 *     value saved back to the one the gateway runs, whatever running value
 *     the list showed before (null, an unset value, included);
 *   - otherwise only the saved settings the list still names. A value the
 *     server does not list (for example Sandbox mode under a startup
 *     --sandbox override, which a plain restart cannot apply) is left out;
 *   - a setting without a known key, or a list that could not be read
 *     (null), keeps its place: a needed restart is never hidden.
 */
export function restartOfferLabels(
  items: readonly RestartOfferItem[],
  pendingAfterSave: readonly { key: string }[] | null,
): string[] {
  if (pendingAfterSave === null) return items.map((i) => i.label)
  if (pendingAfterSave.length === 0) return []
  return items.filter((i) => i.key === undefined || pendingAfterSave.some((e) => e.key === i.key)).map((i) => i.label)
}
