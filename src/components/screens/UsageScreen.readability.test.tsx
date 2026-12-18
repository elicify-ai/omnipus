/**
 * #2067 (visual audit F78): Usage numbers and labels a first-time reader can
 * read.
 *
 * Backend ruling (BE-F78, no server defect): GET /stats/tokens lists EVERY
 * agent with a session touched in the period, 0-token agents included; the
 * "By agent" tab drops 0-token rows; "By session" comes from the all-time
 * session list. The screen must say the same thing everywhere:
 *   - "Active agents" counts with the "By agent" tab's rule (tokens > 0);
 *   - "By session" says its totals are whole-life, not the selected period;
 *   - the cache card is spelled out in words;
 *   - stat values and labels use the type tokens, one family;
 *   - at phone width the tabs and the period switch lay out in deliberate
 *     rows, and the stat-card rows share one gap.
 *
 * jsdom has no layout: the phone-width items are pinned as the responsive
 * classes that produce them; the measured look at 375 / 768 / 1280 is a
 * hands-on UAT row.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { UsageScreen } from './UsageScreen'
import type { TokenUsageSummary } from '@/lib/api/generated/openapi-types'
import type { Session } from '@/lib/api'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => vi.fn(),
    useLocation: () => ({ pathname: '/usage' }),
    Link: ({ children, to, ...rest }: { children?: React.ReactNode; to?: string } & Record<string, unknown>) => (
      <a href={typeof to === 'string' ? to : '#'} {...(rest as Record<string, unknown>)}>
        {children}
      </a>
    ),
  }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTokenStats: vi.fn(),
    fetchSessions: vi.fn(),
    fetchAgents: vi.fn(),
  }
})

import { fetchAgents, fetchSessions, fetchTokenStats } from '@/lib/api'

// The audit's shape: three agents touched in the period, one of them with no
// token use at all (an agent whose chat exists but never ran a turn).
const summary: TokenUsageSummary = {
  agents: [
    { agent_id: 'mia', agent_name: 'Mia', tokens_in: 1_000_000, tokens_out: 400_000, tokens_total: 1_400_000 },
    { agent_id: 'omnipus', agent_name: 'Omnipus', tokens_in: 900_000, tokens_out: 53_300, tokens_total: 953_300 },
    { agent_id: 'jim', agent_name: 'Jim', tokens_in: 0, tokens_out: 0, tokens_total: 0 },
  ],
  tokens_cache_read: 1_400_000,
  tokens_cache_write: 0,
  period_start: '2026-11-01T00:00:00Z',
  period_end: '2026-12-01T00:00:00Z',
}

const sessions: Session[] = [
  {
    id: 's-mia',
    agent_id: 'mia',
    title: 'Mia chat',
    type: 'chat',
    created_at: '2026-11-02T00:00:00Z',
    updated_at: '2026-11-03T00:00:00Z',
    message_count: 4,
    total_tokens: 1_400_000,
  },
]

function renderUsage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <UsageScreen />
    </QueryClientProvider>,
  )
}

/** A stat card is the label's parent: [value, label]. Found by visible text only. */
async function statCard(label: string): Promise<{ card: HTMLElement; value: HTMLElement }> {
  await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
  const labelEl = screen.getByText(label, { exact: true })
  const card = labelEl.parentElement as HTMLElement
  return { card, value: card.firstElementChild as HTMLElement }
}

/** Every stat card: the hero row's cards, then the row right after it. */
function allStatCards(): HTMLElement[] {
  const hero = screen.getByTestId('usage-hero-row')
  const secondary = hero.nextElementSibling as HTMLElement
  return [...Array.from(hero.children), ...Array.from(secondary.children)] as HTMLElement[]
}

describe('UsageScreen readability (#2067 / F78)', () => {
  beforeEach(() => {
    vi.mocked(fetchTokenStats).mockResolvedValue(summary)
    vi.mocked(fetchSessions).mockResolvedValue(sessions)
    vi.mocked(fetchAgents).mockResolvedValue([])
  })

  it('"Active agents" counts with the same rule as the "By agent" tab, so the two agree', async () => {
    renderUsage()
    const { value } = await statCard('Active agents')
    expect(value).toHaveTextContent(/^2$/)
    const agentRows = within(screen.getByTestId('tab-content-agent')).getAllByRole('listitem')
    expect(agentRows).toHaveLength(2)
    // The 0-token agent is in neither.
    expect(within(screen.getByTestId('tab-content-agent')).queryByText('Jim')).toBeNull()
  })

  it('spells the cache card out in words instead of "r / w"', async () => {
    renderUsage()
    const { value } = await statCard('Cache reads and writes')
    expect(value).toHaveTextContent(/^1\.4M read, 0 written$/)
    expect(screen.queryByText(/ r \/ /)).toBeNull()
    expect(screen.queryByText('Cache breakdown')).toBeNull()
  })

  it('says that "By session" totals are whole-life totals, not the selected period', async () => {
    const user = userEvent.setup()
    renderUsage()
    await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
    await user.click(screen.getByTestId('tab-session'))
    await waitFor(() => expect(screen.getByTestId('sessions-table')).toBeInTheDocument())
    expect(
      screen.getByText('Each total covers the whole life of the session, not only the selected period.'),
    ).toBeInTheDocument()
  })

  it('sets every stat value and label from the type tokens, in the body family (no bold monospace)', async () => {
    renderUsage()
    await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
    const cards = allStatCards()
    expect(cards).toHaveLength(6)
    for (const card of cards) {
      const [value, label] = Array.from(card.children) as HTMLElement[]
      const valueClass = value.getAttribute('class') ?? ''
      const labelClass = label.getAttribute('class') ?? ''
      expect(valueClass).not.toMatch(/(^|\s)font-mono(\s|$)/)
      expect(valueClass).not.toMatch(/(^|\s)font-bold(\s|$)/)
      expect(valueClass).not.toMatch(/(^|\s)text-(xs|sm|base|lg|xl|2xl|3xl)(\s|$)/)
      expect(valueClass).toMatch(/text-\[length:var\(--type-(page-title|body)-size\)\]/)
      expect(valueClass).toContain('font-[var(--font-weight-semibold)]')
      expect(labelClass).toContain('text-[length:var(--type-caption-size)]')
      expect(labelClass).toContain('leading-[var(--type-caption-line-height)]')
    }
  })

  it('lays the four breakdown tabs out as an even 2 x 2 grid below the sm breakpoint', async () => {
    renderUsage()
    await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
    const tabList = screen.getByRole('tablist')
    const cls = (tabList.getAttribute('class') ?? '').split(/\s+/)
    expect(cls).toEqual(expect.arrayContaining(['grid', 'grid-cols-2', 'sm:inline-flex']))
    expect(cls).not.toContain('flex-wrap')
  })

  it('gives the period switch its own full-width row below the sm breakpoint, items sharing it evenly', async () => {
    renderUsage()
    await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
    const control = screen.getByRole('group', { name: 'Select time period' })
    const header = control.parentElement as HTMLElement
    const headerCls = (header.getAttribute('class') ?? '').split(/\s+/)
    expect(headerCls).toEqual(expect.arrayContaining(['flex-col', 'sm:flex-row']))
    const controlCls = (control.getAttribute('class') ?? '').split(/\s+/)
    expect(controlCls).toEqual(expect.arrayContaining(['w-full', 'sm:w-auto']))
    for (const value of ['day', 'week', 'month', 'all']) {
      const itemCls = (screen.getByTestId(`period-${value}`).getAttribute('class') ?? '').split(/\s+/)
      expect(itemCls).toEqual(expect.arrayContaining(['flex-1', 'sm:flex-none']))
    }
  })

  it('puts every stat-card row under one gap token (no larger jump between the two card grids)', async () => {
    renderUsage()
    await waitFor(() => expect(screen.getByTestId('usage-hero-row')).toBeInTheDocument())
    const hero = screen.getByTestId('usage-hero-row')
    const secondary = hero.nextElementSibling as HTMLElement
    const group = hero.parentElement as HTMLElement
    // The two card grids are the group's only children, so nothing else's
    // spacing rule can open a bigger gap between them.
    expect(Array.from(group.children)).toEqual([hero, secondary])
    const gap = 'gap-[var(--space-3)]'
    expect((group.getAttribute('class') ?? '').split(/\s+/)).toEqual(expect.arrayContaining(['flex', 'flex-col', gap]))
    expect((hero.getAttribute('class') ?? '').split(/\s+/)).toContain(gap)
    expect((secondary.getAttribute('class') ?? '').split(/\s+/)).toContain(gap)
  })
})
