// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// zz_canary_laneC_vitest.test.ts — the lane C RED canary for the vitest RED
// jobs (orders 25-30). Armed only with OMNIPUS_LANE_C_CANARY=1; unarmed it
// skips so the committed file stays inert in CI. REMOVE at GREEN together
// with its Go siblings.
import { expect, test } from 'vitest'

test('ZZ canary lane C (armed only with OMNIPUS_LANE_C_CANARY=1)', (ctx) => {
  ctx.skip(
    process.env.OMNIPUS_LANE_C_CANARY !== '1',
    'lane C RED canary: armed only with OMNIPUS_LANE_C_CANARY=1',
  )
  expect('canary').toBe('never equal — the canary must always fail when armed')
})
