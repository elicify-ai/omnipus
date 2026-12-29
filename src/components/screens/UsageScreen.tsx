import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ChartBar, ChatCircle, CaretUp, CaretDown, Scales } from '@phosphor-icons/react'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { Progress } from '@/components/ui/progress'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control'
import { ErrorState } from '@/components/ui/error-state'
import { fetchTokenStats, fetchSessions, fetchAgents, tokenStatsQueryKeys, type TokenStatsPeriod, type Session } from '@/lib/api'
import type { ModelTokens } from '@/lib/api/generated/openapi-types'
import { formatTokens } from '@/lib/formatTokens'
import { TOKENS_NOT_REPORTED, formatPictures } from '@/lib/formatPictures'
import { cn } from '@/lib/utils'
import { sessionDisplayTitle } from '@/lib/nav/sessionDisplayTitle'
import { ScreenHeader } from '@/components/layout/ScreenHeader'

export { formatTokens }

// ── StatCard ──────────────────────────────────────────────────────────────────

interface StatCardProps {
  label: string
  /** undefined = not reported: shown as a dash, read out as "not reported". */
  value: string | undefined
  hero?: boolean
  unit?: string
}

// Values and labels share the body family and take size, line height and
// weight from the type tokens (#2067 / visual audit F78: values were bold
// monospace beside plain sans labels). Digits stay tabular so numbers line up.
function StatCard({ label, value, hero = false, unit }: StatCardProps) {
  return (
    <Card className="p-[var(--space-3)] flex flex-col gap-[var(--space-1)]">
      <div
        className={cn(
          'font-body tabular-nums font-[var(--font-weight-semibold)]',
          hero
            ? 'text-[length:var(--type-page-title-size)] leading-[var(--type-page-title-line-height)] text-[var(--color-accent)]'
            : 'text-[length:var(--type-body-size)] leading-[var(--type-body-line-height)] text-[var(--color-secondary)]',
        )}
      >
        {value ?? (
          <>
            <span aria-hidden="true">—</span>
            <span className="sr-only">not reported</span>
          </>
        )}
        {unit && value !== undefined && (
          <span
            className={cn(
              'ml-[var(--space-1)] font-body font-[var(--font-weight-regular)] text-[var(--color-muted)]',
              hero ? 'text-[length:var(--type-body-compact-size)]' : 'text-[length:var(--type-caption-size)]',
            )}
          >
            {unit}
          </span>
        )}
      </div>
      <div className="text-[length:var(--type-caption-size)] leading-[var(--type-caption-line-height)] text-[var(--color-muted)]">{label}</div>
    </Card>
  )
}

// ── Loading skeleton ──────────────────────────────────────────────────────────

function UsageSkeleton() {
  return (
    <div className="space-y-[var(--space-4)]" data-testid="usage-skeleton" aria-busy="true" aria-label="Loading usage data">
      {/* Hero row skeleton */}
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-[var(--space-3)]">
        {[1, 2, 3, 4].map((i) => (
          <Card key={i} className="h-20 animate-pulse" />
        ))}
      </div>
      {/* Bar list skeleton */}
      <div className="space-y-[var(--space-2-5)]">
        {[1, 2, 3].map((i) => (
          <div key={i} className="flex items-center gap-[var(--space-2-5)]">
            <div className="w-24 h-3 rounded bg-[var(--color-surface-2)] animate-pulse" />
            <div className="flex-1 h-2 rounded-full bg-[var(--color-surface-2)] animate-pulse" />
            <div className="w-12 h-3 rounded bg-[var(--color-surface-2)] animate-pulse" />
          </div>
        ))}
      </div>
    </div>
  )
}

// ── Bar list ──────────────────────────────────────────────────────────────────

interface BarItem {
  name: string
  tokens: number
  href?: string
  cacheHitRatio?: ModelTokens['cache_hit_ratio']
  /**
   * Effort levels US-7 / FR-024 (by-model view only): output tokens and the
   * provider-reported thinking tokens (a subset of output, never added to the
   * total). `thinking` undefined = no call reported a count.
   */
  outputAndThinking?: { output: number; thinking?: number }
  /**
   * Pictures created or changed. A row with pictures and no tokens says
   * "tokens not reported" (FR-41): not every image provider reports tokens.
   */
  pictures?: number
}

/** "Output 1.2K · Thinking 300 (reported by the provider)" or "Output 1.2K · Thinking tokens: not reported". */
function thinkingSummary({ output, thinking }: { output: number; thinking?: number }): string {
  const thinkingText = thinking === undefined ? 'Thinking tokens: not reported' : `Thinking ${formatTokens(thinking)} (reported by the provider)`
  return `Output ${formatTokens(output)} · ${thinkingText}`
}

function BarList({ items, maxTokens }: { items: BarItem[]; maxTokens: number }) {
  if (items.length === 0) {
    return (
      <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] py-[var(--space-3)] text-center">No data for this period.</p>
    )
  }
  return (
    <div className="space-y-[var(--space-2)]" role="list">
      {items.map((item) => {
        const pct = maxTokens > 0 ? Math.round((item.tokens / maxTokens) * 100) : 0
        const pictures = item.pictures ?? 0
        const tokensUnknown = pictures > 0 && item.tokens === 0
        const tokensLabel = tokensUnknown ? TOKENS_NOT_REPORTED : `${item.tokens} tokens`
        // A pure image model reports no thinking; the line would only say so.
        const thinkingLine =
          item.outputAndThinking && (pictures === 0 || item.outputAndThinking.output > 0 || item.outputAndThinking.thinking !== undefined)
            ? thinkingSummary(item.outputAndThinking)
            : undefined
        return (
          <div key={item.name} className="flex flex-wrap items-center gap-x-[var(--space-2-5)] gap-y-[var(--space-0-5)]" role="listitem">
            {/* Name */}
            <div className="w-28 sm:w-36 shrink-0 truncate text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)]" title={item.name}>
              {item.href ? (
                <Link to={item.href} tabIndex={0} className="hover:text-[var(--color-accent)] transition-colors">
                  {item.name}
                </Link>
              ) : (
                item.name
              )}
            </div>
            {/* Bar */}
            <div className="flex-1 min-w-0">
              <Progress
                value={pct}
                aria-label={`${item.name}: ${tokensLabel}`}
                className="h-1.5"
              />
            </div>
            {/* Count */}
            <div
              className={cn(
                'text-right text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] shrink-0',
                tokensUnknown ? 'whitespace-nowrap' : 'w-14 font-mono tabular-nums',
              )}
              aria-label={tokensLabel}
            >
              {tokensUnknown ? TOKENS_NOT_REPORTED : formatTokens(item.tokens)}
            </div>
            {pictures > 0 && (
              <div className="w-full sm:w-auto shrink-0 whitespace-nowrap text-right text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)]">
                {formatPictures(pictures)}
              </div>
            )}
            {thinkingLine && (
              <div className="w-full sm:w-auto shrink-0 whitespace-nowrap text-right text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                {thinkingLine}
              </div>
            )}
            {item.cacheHitRatio != null && (
              <div className="w-full sm:w-auto shrink-0 whitespace-nowrap text-right text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                <span>Cache hit</span>{' '}
                <span className="font-mono tabular-nums text-[var(--color-secondary)]">
                  {Math.round(item.cacheHitRatio * 100)}%
                </span>
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}

// ── Sessions table ────────────────────────────────────────────────────────────

interface SessionRow {
  id: string
  title: string
  tokens: number
  // Session classification (ADR-052 FR-036) — used only to flag verifier
  // (Judge) rows with a "Verifier" tag; sort/filter logic ignores it.
  type: Session['type']
}

type SortKey = 'tokens' | 'title'

type SortDir = 'asc' | 'desc'

function SessionsTable({ rows }: { rows: SessionRow[] }) {
  const [sortKey, setSortKey] = useState<SortKey>('tokens')
  // Defaults match the pre-existing (non-toggleable) behaviour: tokens
  // descending (biggest first), title ascending (A→Z).
  const [sortDir, setSortDir] = useState<SortDir>('desc')

  function handleSort(key: SortKey) {
    if (key === sortKey) {
      setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'))
      return
    }
    setSortKey(key)
    setSortDir(key === 'tokens' ? 'desc' : 'asc')
  }

  const sorted = [...rows].sort((a, b) => {
    const ascending = sortKey === 'tokens' ? a.tokens - b.tokens : a.title.localeCompare(b.title)
    return sortDir === 'asc' ? ascending : -ascending
  })

  if (sorted.length === 0) {
    return <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] py-[var(--space-3)] text-center">No session data.</p>
  }

  const titleSortIcon = sortKey === 'title' ? (sortDir === 'asc' ? <CaretUp size={10} weight="bold" aria-hidden="true" /> : <CaretDown size={10} weight="bold" aria-hidden="true" />) : null
  const tokensSortIcon = sortKey === 'tokens' ? (sortDir === 'asc' ? <CaretUp size={10} weight="bold" aria-hidden="true" /> : <CaretDown size={10} weight="bold" aria-hidden="true" />) : null

  return (
    <div className="overflow-x-auto">
      <table className="w-full text-[length:var(--type-utility-xs-size)]" data-testid="sessions-table">
        <thead>
          <tr className="border-b border-[var(--color-border)] text-[var(--color-muted)]">
            <th
              scope="col"
              className="text-left py-[var(--space-2)] pr-[var(--space-3)] font-medium"
              aria-sort={sortKey === 'title' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}
            >
              <Button
                type="button"
                variant="ghost"
                onClick={() => handleSort('title')}
                className={`h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] font-medium hover:bg-transparent hover:text-[var(--color-secondary)]${sortKey === 'title' ? ' text-[var(--color-accent)]' : ''}`}
              >
                Session
                {titleSortIcon}
              </Button>
            </th>
            <th
              scope="col"
              className="text-right py-[var(--space-2)] pl-[var(--space-3)] font-medium"
              aria-sort={sortKey === 'tokens' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}
            >
              <Button
                type="button"
                variant="ghost"
                onClick={() => handleSort('tokens')}
                className={`h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] font-medium hover:bg-transparent hover:text-[var(--color-secondary)]${sortKey === 'tokens' ? ' text-[var(--color-accent)]' : ''}`}
              >
                {tokensSortIcon}
                Tokens
              </Button>
            </th>
          </tr>
        </thead>
        <tbody>
          {sorted.map((row) => (
            <tr key={row.id} className="border-b border-[var(--color-border)]/50 hover:bg-[var(--color-surface-1)] transition-colors">
              <td className="py-[var(--space-2)] pr-[var(--space-3)] max-w-[200px] text-[var(--color-secondary)]">
                <div className="flex items-center gap-[var(--space-1)] min-w-0" title={row.title}>
                  <Link
                    to="/sessions/$sessionId"
                    params={{ sessionId: row.id }}
                    tabIndex={0}
                    className="truncate min-w-0 hover:text-[var(--color-accent)] transition-colors"
                  >
                    {row.title}
                  </Link>
                  {row.type === 'verifier' && (
                    <Badge
                      variant="muted"
                      data-testid="session-verifier-tag"
                      className="shrink-0 gap-[var(--space-0-5)] px-[var(--space-1)] py-0 text-[length:var(--type-caption-size)] font-medium uppercase tracking-wider"
                    >
                      <Scales size={9} weight="bold" aria-hidden="true" />
                      Verifier
                    </Badge>
                  )}
                </div>
              </td>
              <td className="py-[var(--space-2)] pl-[var(--space-3)] text-right font-mono tabular-nums text-[var(--color-muted)]">
                {formatTokens(row.tokens)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

// ── Period selector ───────────────────────────────────────────────────────────

const PERIODS: { value: TokenStatsPeriod; label: string }[] = [
  { value: 'day', label: 'Day' },
  { value: 'week', label: 'Week' },
  { value: 'month', label: 'Month' },
  { value: 'all', label: 'All' },
]

// ── Main screen ───────────────────────────────────────────────────────────────

export function UsageScreen() {
  const [period, setPeriod] = useState<TokenStatsPeriod>('month')
  const [breakdownTab, setBreakdownTab] = useState<'agent' | 'model' | 'provider' | 'session'>('agent')

  // ADR-052 FR-036 / SC-014: UsageScreen is the ONE surface that must show
  // verifier-role (the Judge) LLM spend, unlike Sidebar/SearchModal which
  // exclude it. Verified against the live backend (pkg/gateway/rest_stats.go
  // HandleTokenStats, 2026-07): it aggregates ALL sessions returned by
  // ListAllSessions with NO session-type filter (it only excludes
  // subagent_3p agents) — so the hero stats, "By agent", and "By model"
  // breakdowns below already include the Judge's token/cost totals with
  // ZERO changes needed here. `include_verifier` only affects the separate
  // GET /sessions list endpoint.
  const {
    data: summary,
    isLoading: statsLoading,
    isError: statsError,
  } = useQuery({
    queryKey: tokenStatsQueryKeys.byPeriod(period),
    queryFn: () => fetchTokenStats(period),
  })

  // "By session" tab ONLY: built from GET /sessions, which excludes
  // verifier-type sessions by default (FR-036) unless include_verifier=true
  // is passed. This is the one caller in the app that opts in — Sidebar and
  // SearchModal must keep excluding them — so individual verifier session
  // rows appear here (tagged "Verifier", see SessionsTable), closing the
  // SC-014 gap: their aggregate spend was already counted in the hero/
  // by-agent/by-model views above via the unfiltered token-stats endpoint,
  // and now the per-session row list is complete too.
  //
  // ADR-057 FR-104 (W16h): also passes flat:true. GET /sessions defaults to
  // ROOTS ONLY under US-19's nested-listing design, which would silently
  // drop every delegated child's spend from this per-session accounting —
  // a real audit regression, not a display nuance (a chat that delegated
  // most of its work would show only its own small share). flat:true
  // returns every session — roots and subordinates — as one flat page, so
  // the sum of per-session totals stays equal to the true total (BDD-111).
  const {
    data: sessions = [],
    isLoading: sessionsLoading,
    isError: sessionsError,
    refetch: refetchSessions,
  } = useQuery({
    queryKey: ['sessions', 'includeVerifier', 'flat'],
    queryFn: () => fetchSessions(undefined, undefined, { includeVerifier: true, flat: true }),
    staleTime: 30_000,
  })

  // The agents roster — SAME ['agents'] query key the Sessions and Search
  // modal uses — backs the main-session display title (founder feedback
  // 2026-10-11, point 4): a main ALWAYS reads "<Agent> - Main Session",
  // derived from the agent's CURRENT name (stored title ignored — steer
  // 2026-10-12), so a rename flows through this shared cache without a
  // reload. While the roster is loading the screen keeps its skeleton
  // (agentsLoading joins isLoading below — no fabricated title is painted
  // mid-load); a FAILED roster falls back to the AGENT ID — the server's own
  // empty-name fallback (pkg/gateway/session_title.go::withDisplayTitle) —
  // never "Unknown agent", and never "Untitled" on a main
  // (S4-04/S2-05, 2026-10-12). R2-S4-03: that id fallback is not silent —
  // when the roster FAILED outright (no retained data, the same condition
  // the search modal's banner uses) the by-session tab shows the same honest
  // "unavailable" note, so "jim - Main Session" never reads as a real name.
  const {
    data: agentsData,
    isPending: agentsLoading,
    isError: agentsError,
    refetch: refetchAgents,
  } = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })
  const agents = agentsData ?? []
  const agentNamesUnavailable = agentsError && agentsData === undefined

  const isLoading = statsLoading || sessionsLoading || agentsLoading

  // Derive totals.
  // tokens_cache_read and tokens_cache_write are a SUBSET of tokens_total
  // (already counted in it — NOT additive). totalUncached reconciles with
  // totalCached so that Cached + Uncached == Total and neither double-counts.
  const totalTokens = summary?.agents?.reduce((acc, a) => acc + (a.tokens_total ?? 0), 0) ?? 0
  const totalCacheRead = summary?.tokens_cache_read ?? 0
  const totalCacheWrite = summary?.tokens_cache_write ?? 0
  const totalCached = totalCacheRead + totalCacheWrite
  const totalUncached = totalTokens - totalCached

  const topAgent = summary?.agents
    ? [...summary.agents].sort((a, b) => (b.tokens_total ?? 0) - (a.tokens_total ?? 0))[0]
    : null

  // By-agent bar items
  const agentItems: BarItem[] = (summary?.agents ?? [])
    .map((a) => ({
      name: a.agent_name ?? a.agent_id,
      tokens: a.tokens_total ?? 0,
      cacheHitRatio: a.cache_hit_ratio,
      pictures: Object.values(a.by_model ?? {}).reduce((n, entry) => n + (entry.pictures ?? 0), 0),
    }))
    .filter((a) => a.tokens > 0 || a.pictures > 0)
    .sort((a, b) => b.tokens - a.tokens)
  const agentMax = agentItems[0]?.tokens ?? 0
  // "Active agents" counts with the "By agent" tab's own rule (#2067 / visual
  // audit F78). GET /stats/tokens also lists agents that had a session
  // touched in the period but used no tokens; counting those showed
  // "Active agents 3" beside a two-row "By agent" list.
  const agentCount = agentItems.length

  // By-model bar items
  const modelMap = new Map<string, { total: number; output: number; thinking?: number; pictures: number }>()
  for (const a of summary?.agents ?? []) {
    if (!a.by_model) continue
    for (const [model, entry] of Object.entries(a.by_model)) {
      const prior = modelMap.get(model) ?? { total: 0, output: 0, pictures: 0 }
      // Thinking: the sum of reported counts; absent only when no cell reported one.
      const thinking = entry.reasoning === undefined ? prior.thinking : (prior.thinking ?? 0) + entry.reasoning
      modelMap.set(model, {
        total: prior.total + (entry.total ?? 0),
        output: prior.output + (entry.out ?? 0),
        thinking,
        pictures: prior.pictures + (entry.pictures ?? 0),
      })
    }
  }
  const modelItems: BarItem[] = [...modelMap.entries()]
    .map(([name, cell]) => ({ name, tokens: cell.total, outputAndThinking: { output: cell.output, thinking: cell.thinking }, pictures: cell.pictures }))
    .filter((m) => m.tokens > 0 || m.pictures > 0)
    .sort((a, b) => b.tokens - a.tokens)
  const modelMax = modelItems[0]?.tokens ?? 0

  // By-provider bar items — the backend supplies the ratio, not a mean of agent ratios.
  const providerItems: BarItem[] = Object.entries(summary?.by_provider ?? {})
    .map(([name, entry]) => ({
      name,
      tokens: entry.total ?? 0,
      cacheHitRatio: entry.cache_hit_ratio,
    }))
    .filter((p) => p.tokens > 0)
    .sort((a, b) => b.tokens - a.tokens)
  const providerMax = providerItems[0]?.tokens ?? 0

  // By-session items — use sessions list (includes verifier sessions, see
  // the fetchSessions call above) with total_tokens. Title resolves through
  // sessionDisplayTitle (founder feedback 2026-10-11, point 4; steer
  // 2026-10-12): a MAIN always derives "<Agent> - Main Session" from the
  // agent's CURRENT display name — recomputed every render off the live
  // agents query, never cached, its stored title ignored — so a rename
  // updates the row. When the roster cannot name the agent, the AGENT ID
  // stands in (the server's own fallback); null is impossible here (the wire
  // requires agent_id) but the honest 'Untitled' is kept if it ever were.
  // Non-main sessions keep "Untitled".
  const sessionRows: SessionRow[] = sessions
    .filter((s) => s.total_tokens != null && s.total_tokens > 0)
    .map((s) => ({
      id: s.id,
      title: sessionDisplayTitle(s, agents.find((a) => a.id === s.agent_id)?.name, 'Untitled', s.agent_id) ?? 'Untitled',
      tokens: s.total_tokens ?? 0,
      type: s.type,
    }))
    .sort((a, b) => b.tokens - a.tokens)
    .slice(0, 50)

  // Pictures were made and no provider reported tokens: 0 would claim a number
  // nobody reported (US-6.3).
  const tokensUnreported = totalTokens === 0 && modelItems.some((m) => (m.pictures ?? 0) > 0)
  const isEmpty = !isLoading && totalTokens === 0 && modelItems.length === 0

  return (
    <div className="absolute inset-0 flex flex-col">
      <ScreenHeader title="Usage" />
      <div className="flex-1 overflow-y-auto">
      <div className="max-w-4xl mx-auto px-[var(--space-4)] py-[var(--space-5)] space-y-[var(--space-5)]">
        {/* Header + Period selector */}
        {/* Below sm the period switch takes its own full-width row on
            purpose (#2067 / F78): the title and its one-line description
            leave no room beside it at phone width, and a switch that merely
            wrapped looked orphaned. */}
        <div className="flex flex-col gap-[var(--space-3)] sm:flex-row sm:items-start sm:justify-between">
          <div className="flex items-center gap-[var(--space-2-5)]">
            <ChartBar size={22} weight="fill" className="text-[var(--color-accent)] shrink-0" />
            <div>
              {/* ScreenHeader above already renders "Usage" as the page's h2 —
                  this is a decorative restatement, not a second heading. */}
              <div className="font-headline text-xl font-bold text-[var(--color-secondary)]">Usage</div>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">Token usage by agent, model, provider, and session</p>
            </div>
          </div>

          {/* Period segmented control */}
          <SegmentedControl
            aria-label="Select time period"
            value={period}
            onValueChange={(v) => setPeriod(v as TokenStatsPeriod)}
            className="w-full bg-[var(--color-surface-1)] sm:w-auto"
          >
            {PERIODS.map(({ value, label }) => (
              <SegmentedControlItem
                key={value}
                value={value}
                data-testid={`period-${value}`}
                className="flex-1 sm:flex-none"
              >
                {label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>

        {/* Loading state */}
        {isLoading && <UsageSkeleton />}

        {/* Error state */}
        {!isLoading && statsError && (
          <div className="rounded-lg border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 px-[var(--space-3)] py-[var(--space-2-5)] text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">
            Could not load usage data. Check your connection and try again.
          </div>
        )}

        {/* Partial-data warning — some session stores failed to load, so totals may under-count. */}
        {!isLoading && !statsError && summary?.partial && (
          <div
            className="rounded-lg border border-[var(--color-accent)]/40 bg-[var(--color-accent)]/10 px-[var(--space-3)] py-[var(--space-2-5)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]"
            data-testid="usage-partial-warning"
            role="status"
          >
            Some sessions could not be read — these totals may under-count.
          </div>
        )}

        {/* Empty state */}
        {!isLoading && !statsError && isEmpty && (
          <div
            className="flex flex-col items-center justify-center py-[var(--space-9)] gap-[var(--space-3)] text-center"
            data-testid="usage-empty"
          >
            <ChatCircle size={48} className="text-[var(--color-border)]" aria-hidden="true" />
            <div>
              <p className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">No usage yet</p>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-1)]">Start a chat to see token usage here.</p>
            </div>
            <Link
              to="/"
              tabIndex={0}
              className="inline-flex items-center gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] rounded-lg bg-[var(--color-accent)] text-[var(--color-primary)] text-[length:var(--type-body-compact-size)] font-medium hover:opacity-90 transition-opacity"
            >
              Start a chat
            </Link>
          </div>
        )}

        {/* Main content */}
        {!isLoading && !statsError && !isEmpty && (
          <>
            {/* Both card grids sit in one group with one gap, so every card
                row is the same distance apart at any width (#2067 / F78:
                at 375 the rows were 16px apart, then 32px). */}
            <div className="flex flex-col gap-[var(--space-3)]" data-testid="usage-stat-cards">
              {/* Hero stat row — Total / Cached (subset of total) / Uncached / Active agents */}
              {/* Cached + Uncached == Total. Cache tokens are a subset, not additive. */}
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-[var(--space-3)]" data-testid="usage-hero-row">
                <StatCard
                  label="Total tokens"
                  value={tokensUnreported ? undefined : formatTokens(totalTokens)}
                  unit="tokens"
                  hero
                />
                <StatCard
                  label="Cached"
                  value={tokensUnreported ? undefined : formatTokens(totalCached)}
                  unit="of total"
                />
                <StatCard
                  label="Uncached"
                  value={tokensUnreported ? undefined : formatTokens(totalUncached)}
                  unit="of total"
                />
                <StatCard
                  label="Active agents"
                  value={agentCount.toString()}
                />
              </div>

              {/* Secondary stat */}
              <div className="grid grid-cols-2 gap-[var(--space-3)]" data-testid="usage-secondary-row">
                <StatCard
                  label="Top agent"
                  value={topAgent && topAgent.tokens_total > 0 ? (topAgent.agent_name ?? topAgent.agent_id) : '—'}
                />
                {/* Spelled out (#2067 / F78): "1.4M r / 0 w" meant nothing to a
                    first-time reader. Read = tokens served from the provider's
                    cache; written = tokens stored into it. */}
                <StatCard
                  label="Cache reads and writes"
                  value={totalCached > 0 ? `${formatTokens(totalCacheRead)} read, ${formatTokens(totalCacheWrite)} written` : '—'}
                />
              </div>
            </div>

            {/* Breakdown tabs */}
            <Tabs
              value={breakdownTab}
              onValueChange={(v) => setBreakdownTab(v as 'agent' | 'model' | 'provider' | 'session')}
            >
              {/* Below sm the four tabs form an even 2 x 2 grid (#2067 / F78):
                  wrapping left "By session" alone on a second row at 375. */}
              <TabsList className="mb-[var(--space-3)] grid h-auto w-full grid-cols-2 sm:inline-flex sm:w-auto">
                <TabsTrigger value="agent" data-testid="tab-agent">By agent</TabsTrigger>
                <TabsTrigger value="model" data-testid="tab-model">By model</TabsTrigger>
                <TabsTrigger value="provider" data-testid="tab-provider">By provider</TabsTrigger>
                <TabsTrigger value="session" data-testid="tab-session">By session</TabsTrigger>
              </TabsList>

              <TabsContent value="agent" data-testid="tab-content-agent">
                <BarList items={agentItems} maxTokens={agentMax} />
              </TabsContent>

              <TabsContent value="model" data-testid="tab-content-model">
                <BarList items={modelItems} maxTokens={modelMax} />
              </TabsContent>

              <TabsContent value="provider" data-testid="tab-content-provider">
                <BarList items={providerItems} maxTokens={providerMax} />
              </TabsContent>

              <TabsContent value="session" data-testid="tab-content-session">
                {sessionsError ? (
                  // Distinguish "the per-session fetch failed" from a
                  // genuinely empty install — SessionsTable's own empty
                  // state ("No session data.") is indistinguishable from an
                  // HTTP failure unless this branch intercepts it first.
                  <div
                    className="flex items-center justify-between gap-[var(--space-2-5)] rounded-lg border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 px-[var(--space-3)] py-[var(--space-2-5)] text-[length:var(--type-body-compact-size)] text-[var(--color-error)]"
                    data-testid="usage-session-error"
                    role="alert"
                  >
                    <span>Could not load per-session data.</span>
                    <Button
                      type="button"
                      variant="link"
                      onClick={() => void refetchSessions()}
                      className="shrink-0 text-[var(--color-error)] hover:text-[var(--color-error)] underline hover:no-underline"
                    >
                      Retry
                    </Button>
                  </div>
                ) : (
                  <>
                    {/* R2-S4-03: the id fallback in the rows below is never
                        silent — the same honest note the search modal shows
                        when the roster fails (catalogued ErrorState, its
                        Retry re-runs the roster fetch). Not rendered while
                        the roster is merely loading: the skeleton owns that
                        window. */}
                    {agentNamesUnavailable && (
                      <ErrorState
                        message="Agent names could not be loaded — sessions show their agent id."
                        onRetry={() => void refetchAgents()}
                        className="mb-[var(--space-3)]"
                      />
                    )}
                    {/* The rows come from the all-time session list, not the
                        period-filtered stats (#2067 / F78), so say so. */}
                    <p
                      className="mb-[var(--space-2)] text-[length:var(--type-caption-size)] leading-[var(--type-caption-line-height)] text-[var(--color-muted)]"
                      data-testid="usage-session-scope-note"
                    >
                      Each total covers the whole life of the session, not only the selected period.
                    </p>
                    <SessionsTable rows={sessionRows} />
                  </>
                )}
              </TabsContent>
            </Tabs>
          </>
        )}
      </div>
      </div>
    </div>
  )
}
