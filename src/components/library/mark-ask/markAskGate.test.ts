// markAskGate.test.ts — stage-4 mark-and-ask commercial-only gate (epic #2054,
// part-stage4.md M-1 / AS-M4, test-plan row M-T01's unit core).
//
// Oracle: part-stage4.md M-1 — "rendered when edition is desktop or hosted;
// not rendered on core and not rendered until an edition is known" (the
// fail-closed posture of Sidebar.tsx::ASSET_ITEMS `localOnly`, inverted) —
// plus the Chief Architect's ruling that the gate is ONE constant ("gate on
// not-the-open-source-edition as ONE constant"), so the two commercial stamps
// are listed exactly once and every control derives from that list.
// Edition values: AppStateIdentity.edition = "core" | "desktop" | "hosted"
// (generated schemas.ts), "core" being the open-source build stamp.
//
// Assumed module: ./markAskGate.ts (RED — the file does not exist yet; the
// path/name is the test author's assumption, listed in the lane C report).

import { describe, it, expect } from 'vitest'
import { MARK_ASK_EDITIONS, isMarkAskEditionEnabled } from './markAskGate'

describe('markAskGate — M-1 commercial-only gate, fail closed', () => {
  it('exposes ONE constant listing exactly the two commercial edition stamps', () => {
    // M-1 names the rendered set; the ruling demands it lives in one constant.
    // Deep-equal pins both membership AND order-free exactness of the list.
    expect(MARK_ASK_EDITIONS).toEqual(['desktop', 'hosted'])
  })

  it.each([
    // [edition, expected] — every row's oracle is M-1's sentence above.
    ['core', false], // the open-source edition shows no trace (AS-M4)
    [undefined, false], // edition not yet known → fail closed, never shown (M-1)
    ['desktop', true], // commercial stamp
    ['hosted', true], // commercial stamp
    ['core-plus', false], // kills a fail-open `edition !== 'core'` implementation
    ['', false], // no edition value is ever truthy into the gate
  ])('isMarkAskEditionEnabled(%j) → %j', (edition, expected) => {
    expect(isMarkAskEditionEnabled(edition as never)).toBe(expected)
  })
})
