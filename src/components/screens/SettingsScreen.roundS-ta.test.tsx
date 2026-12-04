/**
 * RS-S02 — the restarted=1 landing focus (Settings #1519 lane B test author;
 * S-02 / FR-035: a page opened by "Open the new address" (?restarted=1) is
 * the end of a finished restart, so its FIRST PAINT focuses the open
 * section's heading). CHECK round S left the F9 gate case asserting the
 * confirmation text only — focus was never asserted. The manual
 * "Restart gateway…" opener case is already covered by
 * roundT.manualRestart.test.tsx (T-03) and is deliberately not duplicated.
 *
 * The negative clause proves the focus comes from the restarted flag, not
 * from an ordinary mount: a plain landing must NOT grab focus.
 *
 * Real shell, router and sections over the real route tree; only the network
 * edge is controlled (settings-gate-g1 transport). Gap closure over release
 * code — a red run against the release is NOT the expected result here.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createHashHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import { useUiStore } from '@/store/ui'
import { clientG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

const originalLocation = window.location.href
afterEach(() => {
  cleanup()
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  vi.unstubAllGlobals(); vi.restoreAllMocks()
  window.history.replaceState({}, '', originalLocation)
})

// Lands through the real hash history over the production route tree — the
// same landing the new-address link opens; the URL is set BEFORE the router
// reads it (replaceState alone never tells an existing router). The app
// routes inside the #fragment, so the path goes into the hash exactly as the
// new-address link's href does (`/#/settings?tab=gateway&restarted=1`).
async function land(path: string) {
  transportG1()
  window.history.replaceState({}, '', `/#${path}`)
  const router = createRouter({ routeTree, history: createHashHistory() })
  await act(async () => { await router.load() })
  return render(<QueryClientProvider client={clientG1()}><RouterProvider router={router} /></QueryClientProvider>)
}

describe('RS-S02 — first-paint focus of a restarted landing', () => {
  it('an ordinary landing does not grab focus on first paint (discrimination clause)', async () => {
    land('/settings?tab=gateway')
    await screen.findByRole('heading', { name: 'Gateway', level: 2 })
    expect(document.activeElement, 'S-02 discrimination: without ?restarted=1 the first paint leaves focus alone (BODY)')
      .toBe(document.body)
  })

  it('a ?restarted=1 landing focuses the Gateway heading on first paint, with the completion notice', async () => {
    land('/settings?tab=gateway&restarted=1')
    await screen.findByRole('heading', { name: 'Gateway', level: 2 })
    expect(await screen.findByText(/The gateway restarted/),
      'instrument: the restarted=1 handoff reached the real confirmation path').toBeVisible()
    expect(screen.getByRole('heading', { name: 'Gateway', level: 2 }),
      'S-02: the landing page of a finished restart opens with focus on the section heading, never BODY').toHaveFocus()
  })
})
