// #1714 — two pieces of information are reachable only through a tooltip,
// which touch screens do not open by design (founder Q2 = A; the repo's own
// muted-chip suite: "Touch does not open a Radix tooltip"). The details:
//   1. why the composer's Effort chip is muted (MUTED_EFFORT_TEXT,
//      model-effort-picker.tsx, chat scope);
//   2. the per-turn statistics in ModelFooter ("Effort: …" and
//      "Thinking: N tokens (reported by the provider)").
//
// The touch-reachable design was confirmed by team-lead (option A, the
// effort lane's fix round): hover and keyboard focus keep the Radix tooltip;
// a TAP or CLICK opens a POPOVER carrying the same text. This test pins the
// issue's oracle — both details are reachable WITHOUT hover — in the shape
// the design fixes: a plain click (fireEvent.click: no hover, no focus —
// the closest jsdom model of a touch tap) opens the dialog/popover with the
// text. The tooltip's focus/hover paths are already covered by the existing
// suite and are not re-asserted here.
//
// Expected values: MUTED_EFFORT_TEXT is the founder-approved copy pinned by
// effort-levels-spec-r10.md (FD-16 P-Q3 A); the statistics lines are pinned
// by spec r10 L1 row "Per-turn effort note": "Effort: High" and
// "Thinking: 120 tokens (reported by the provider)". Mounting helpers mirror
// model-effort-picker.test.tsx (same catalog fixture shape).
import { describe, expect, it, vi, beforeAll, beforeEach } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { EffortControl } from './model-effort-picker'
import { ModelFooter } from '@/components/chat/ModelFooter'
import { fetchProvidersCatalog, type ProvidersCatalog } from '@/lib/api'
import type { EffortRecord } from '@/lib/api/generated/asyncapi-types'

beforeAll(() => {
  if (typeof globalThis.ResizeObserver === 'undefined') {
    vi.stubGlobal('ResizeObserver', class ResizeObserverStub {
      observe() {}
      unobserve() {}
      disconnect() {}
    })
  }
  if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = function () {}
  }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, fetchProvidersCatalog: vi.fn() }
})

function makeCatalog(models: Record<string, { levels?: string[] | null; switch?: boolean } | undefined>): ProvidersCatalog {
  return {
    schema_version: '2.0.0', version: 'v2026.12.03', updated_at: '2026-12-03T00:00:00Z', source: 'test',
    default_resize_limits: { long_edge_px: 2048, max_bytes: 10485760 },
    served_from: 'embedded', stale: false,
    providers: [{
      id: 'openrouter', name: 'openrouter', company: 'OpenRouter', api: 'https://openrouter.ai/api/v1',
      protocol: 'openai-compatible', protocols: [{ protocol: 'openai-compatible', api: 'https://openrouter.ai/api/v1' }],
      tier: 'popular', auth_methods: ['api_key'], aliases: [], locality: 'cloud',
      models: Object.entries(models).map(([id, reasoning]) => ({
        id, name: id, context_window: 128000, max_output_tokens: 8192,
        input_modalities: ['text'], tool_call: true, status: 'active', reasoning,
      })),
    }],
  } as unknown as ProvidersCatalog
}

// A model whose reasoning object offers nothing sendable: the muted chip
// (S-07's own trigger for the muted presentation, chat scope).
const CATALOG = makeCatalog({ 'budget-only-model-1714': { levels: [], switch: false } })

function renderWithCatalog(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

const MUTED_TEXT = "Omnipus can't change effort for this model."

beforeEach(() => {
  vi.mocked(fetchProvidersCatalog).mockResolvedValue(CATALOG)
})

describe('#1714: the two tooltip-only details are reachable without hover', () => {
  it('a tap/click on the muted Effort chip opens the reason in a popover', async () => {
    renderWithCatalog(<EffortControl value={{ provider: 'openrouter', model: 'budget-only-model-1714', effort: 'high' }} scope="chat" />)
    const chip = await screen.findByRole('button', { name: 'Effort' })

    // A touch tap lands as a click; it must open the popover (design option A).
    fireEvent.click(chip)
    const popover = await screen.findByRole('dialog', undefined, { timeout: 2000 })
    expect(within(popover).getByText(MUTED_TEXT), '#1714: the muted-chip reason must be visible without hover').toBeTruthy()
  })

  it('a tap/click on the turn-statistics trigger shows effort and thinking tokens', async () => {
    const record = { sent: 'high', chosen: 'high' } as unknown as EffortRecord
    renderWithCatalog(<ModelFooter model="glm-5.3-flash" effort={record} turnReasoningTokens={120} />)
    const trigger = screen.getByLabelText('glm-5.3-flash, turn statistics')

    fireEvent.click(trigger)
    const popover = await screen.findByRole('dialog', undefined, { timeout: 2000 })
    expect(within(popover).getByText('Effort: High'), '#1714: the per-turn effort level must be reachable without hover').toBeTruthy()
    expect(
      within(popover).getByText('Thinking: 120 tokens (reported by the provider)'),
      '#1714: the thinking-token count must be reachable without hover',
    ).toBeTruthy()
  })
})
