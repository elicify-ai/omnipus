// GodModeControl.f56.r8.test.tsx — R8 RED (F56, Mac audit audit2.txt F56).
//
// Oracle: F56 (Medium) — beside the red God Mode button the text keeps a
// readable width: at 375 (and 768) the buttons go BELOW the text, no column
// narrower than about 200px. Today the card header is one non-wrapping
// `flex items-start justify-between` at every width, so the text is squeezed
// into a narrow column beside the button.
//
// jsdom cannot measure layout, so this pins the class rule the fix must
// apply to the squeezing container: stack at the base breakpoint, row only
// from a breakpoint prefix (sm/md). The measured widths at 375/768/1280
// stay with the frontend visual pass — listed "needs visual check" in the
// round-8 report.
//
// RED today: the container is `flex items-start justify-between` at every
// width with no stack rule.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const addToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast })),
}))

const mockRefetchPending = vi.fn().mockResolvedValue(undefined)
vi.mock('@/hooks/restart', () => ({
  usePendingRestart: () => ({ refetch: mockRefetchPending }),
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchGodMode: vi.fn(),
    setGodMode: vi.fn(),
    fetchAppState: vi.fn(),
    isApiError: actual.isApiError,
  }
})

import * as api from '@/lib/api'
import { GodModeControl } from './GodModeControl'

const STATE_OFF = { enabled: false, available: true, supported: true, persisted: false }
const PLATFORM_APP_STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

async function mountControl() {
  vi.mocked(api.fetchAppState).mockResolvedValue(PLATFORM_APP_STATE as never)
  vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF as never)
  render(
    <QueryClientProvider client={makeClient()}>
      <GodModeControl />
    </QueryClientProvider>,
  )
  return await screen.findByRole('button', { name: /god mode/i }, { timeout: 5000 })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('F56 — the God Mode text keeps a readable width beside its button', () => {
  it('the card stacks the button below the text below the small breakpoint', async () => {
    const button = await mountControl()
    // The squeezing container is the ancestor that carries both the text
    // block and the button (the card's header row).
    const header = button.closest('.flex.items-start.justify-between') as HTMLElement | null
    expect(header, 'instrument: the header row that squeezes the text beside the button renders').not.toBeNull()
    const classes = header!.className

    const stacksBelowBreakpoint = /(?:^|\s)flex-col(?:\s|$)/.test(classes)
    const rowOnlyFromBreakpoint = /(?:^|\s)(?:sm|md):flex-row(?:\s|$)/.test(classes)
    expect(
      stacksBelowBreakpoint,
      `F56: the text and the red button must stack below the small breakpoint so the text keeps a readable column (~200px+) at 375/768, got classes: ${classes}`,
    ).toBe(true)
    expect(
      rowOnlyFromBreakpoint,
      `F56: the side-by-side row returns only from a breakpoint (sm/md:flex-row), got classes: ${classes}`,
    ).toBe(true)
  })
})
