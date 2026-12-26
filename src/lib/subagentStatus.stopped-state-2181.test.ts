// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// #2181 S-6 (CA #cross-team 21 Dec 2026 21:05Z): the side-panel row for a
// person-stopped task run must not render as failed. The parent's side panel
// labels each subagent_state from the six-state lifecycle domain in
// subagentStatus.tsx, where the founder ruling already folded the cancelled
// family into 'stopped' ("'stopped' replaces 'cancelled' and 'paused'" —
// that file's own 'stopped' case comment). This row pins that existing
// mapping end of the contract: the stopped-family state renders its existing
// plain label, never the failed label — so the engine-side fix needs no new
// string and no SPA change.
import { describe, expect, it } from 'vitest'
import { getLifecycleStatusDot } from '@/lib/subagentStatus'

describe('subagent lifecycle state mapping (#2181 S-6, CA 21 Dec 21:05Z)', () => {
  it("renders the existing stopped-family label for 'stopped', never 'failed'", () => {
    const stopped = getLifecycleStatusDot('stopped')
    expect(stopped.label).not.toBe('failed')
    expect(stopped.label).toBe('stopped')
  })

  it("keeps 'failed' for the failed state (the mapping stays discriminating)", () => {
    expect(getLifecycleStatusDot('failed').label).toBe('failed')
  })
})
