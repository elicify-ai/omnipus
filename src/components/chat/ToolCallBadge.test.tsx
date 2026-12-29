import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, within } from '@testing-library/react'
import { act } from 'react'
import { ToolCallBadge } from './ToolCallBadge'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { humanizeToolName } from '@/lib/humanizeToolName'
import type { ToolCall } from '@/lib/api'

// test_tool_call_badge_states (test #6)
// test_tool_call_collapse_expand (test #7)
// test_tool_component_registry (test #8)
// Traces to: wave5a-wire-ui-spec.md — Scenario: Running tool call shows spinner
//             wave5a-wire-ui-spec.md — Scenario: Successful tool call collapses by default
//             wave5a-wire-ui-spec.md — Scenario: Failed tool call shows error with retry
//             wave5a-wire-ui-spec.md — Scenario: Expanding a collapsed tool call shows details
//             wave5a-wire-ui-spec.md — Scenario Outline: Built-in tool uses custom component
//             wave5a-wire-ui-spec.md — Scenario: Unknown tool uses generic component

type ToolCallWithId = ToolCall & { call_id: string }

function makeToolCall(overrides: Partial<ToolCallWithId>): ToolCallWithId {
  return {
    id: 'tc_1',
    call_id: 'tc_1',
    tool: 'web_search',
    params: { query: 'AWS pricing' },
    status: 'running',
    ...overrides,
  }
}

// ── stable data-tool contract (gate 6, F1) ───────────────────────────────────
// Pinned at the unit level (mirrors the same assertion in
// GenericToolCall.test.tsx) — several consumers (e2e/visual-QA selectors) key
// off `data-tool` to find a specific tool call's badge, so its presence/value
// is a contract, not an implementation detail.

// Notifications spec §12.2 row L6 (D75 a): at Normal a tool row is a
// name-only line, so the checks of the full row run at Verbose.
beforeEach(() => {
  useChatPreferencesStore.setState({ detailLevel: 'verbose' })
})

describe('ToolCallBadge — stable data-tool contract (F1)', () => {
  it('renders the tool-call-badge root with a data-tool attribute matching the raw tool name', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'read_file', status: 'success', duration_ms: 5 })} />)
    const badge = screen.getByTestId('tool-call-badge')
    expect(badge).toHaveAttribute('data-tool', 'read_file')
  })

  it('data-tool reflects the raw (non-humanized) tool id even for a dotted/aliased name', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'browser.navigate', status: 'success', duration_ms: 5 })} />)
    const badge = screen.getByTestId('tool-call-badge')
    expect(badge).toHaveAttribute('data-tool', 'browser.navigate')
  })
})

// ── delegation-denied branch (gate 3) — ported from GenericToolCall.tsx ──────
// A denied delegate call rendered amber "Delegation denied · <axis>" via
// GenericToolCall's live/replay path but red generic "Failed" via
// ToolCallBadge (MessageItem's historical list) for the exact same
// DelegationFailure sentinel shape. Both callers must now render the same
// chip.
//
// ADR-091 D7/AC-7: a denied delegate 'run' call (the default action/shape
// these fixtures all use) is visible in the thread by DEFAULT now — delegate
// never consults isError at all (see toolVisibility.ts's shouldRenderToolCall
// doc comment). This describe block is testing the CHIP'S OWN render logic
// (does it draw the amber "Delegation denied" branch correctly), which is a
// separate concern from default visibility — verbose chat is still forced on
// here (harmless: verbose short-circuits to visible regardless) so this
// block keeps working unchanged however default visibility evolves.

describe('ToolCallBadge — delegation-denied branch (ported from GenericToolCall)', () => {
  beforeEach(() => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
  })

  afterEach(() => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
  })

  it('renders amber "Delegation denied · <axis>" and a warning-colored dot, not generic "Failed"', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          status: 'error',
          result: {
            error: 'delegation_denied',
            reason: 'Scout is not in your trust set for delegation.',
            policy: 'trust_set',
            tool: 'delegate',
            target_agent_id: 'scout-01',
          },
        })}
      />
    )
    const badge = screen.getByTestId('tool-call-badge')
    expect(badge).toHaveTextContent('Delegation denied · Trust set')
    expect(badge).not.toHaveTextContent(/\bFailed\b/)
    const dot = badge.querySelector('.bg-\\[var\\(--color-warning\\)\\]')
    expect(dot).toBeTruthy()
  })

  it('renders the mode policy axis label for a mode-denied delegation', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          status: 'error',
          result: {
            error: 'delegation_denied',
            reason: 'Delegation is disabled in solo mode.',
            policy: 'mode',
            tool: 'delegate',
          },
        })}
      />
    )
    expect(screen.getByTestId('tool-call-badge')).toHaveTextContent('Delegation denied · Delegation mode')
  })

  it('a denial with a non-error status still renders the amber chip (result shape drives the branch, not status alone)', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          status: 'success',
          result: {
            error: 'delegation_denied',
            reason: 'depth exceeded',
            policy: 'depth',
            tool: 'delegate',
          },
        })}
      />
    )
    const badge = screen.getByTestId('tool-call-badge')
    expect(badge).toHaveTextContent('Delegation denied · Delegation depth')
  })
})

describe('ToolCallBadge — running state (test #6)', () => {
  it('shows tool name and spinning icon while running', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Running tool call shows spinner
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'web_search', status: 'running' })} />)
    // Collapsed chip shows the humanized label, not the raw id.
    expect(screen.getByText('Search the web')).toBeInTheDocument()
    // Spinning icon from animate-spin class
    const spinner = document.querySelector('.animate-spin')
    expect(spinner).toBeTruthy()
  })

  it('shows "Cancelled" label with the cancelled-colored status dot for cancelled tool call', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Cancel during tool execution
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'cancelled' })} />)
    expect(screen.getByText(/Cancelled/i)).toBeInTheDocument()
  })
})

describe('ToolCallBadge — success state (test #6 continued)', () => {
  it('shows the success-colored status dot and duration for successful tool call', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Successful tool call collapses by default
    // Was: queried the CheckCircle icon's `.text-[var(--color-success)]` text-color
    // class. Flat text-line design (ticket "Tool components in chat") replaced the
    // status icon with an 8px filled dot, so success is now a `bg-` class, not `text-`.
    const { container } = render(
      <ToolCallBadge
        toolCall={makeToolCall({ status: 'success', duration_ms: 2300, result: { results: [] } })}
      />
    )
    const dot = container.querySelector('.bg-\\[var\\(--color-success\\)\\]')
    expect(dot).toBeTruthy()
    expect(dot?.className).toContain('rounded-full')
    expect(screen.getByText(/2\.3s/i)).toBeInTheDocument()
  })

  it('collapses by default — result not visible without clicking', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Successful tool call collapses by default
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          status: 'success',
          duration_ms: 1000,
          result: { super_secret_result: 'hidden' },
        })}
      />
    )
    // Result detail should not be visible in collapsed state
    expect(screen.queryByText(/super_secret_result/i)).toBeNull()
  })
})

describe('ToolCallBadge — error state (test #6 continued)', () => {
  it('shows error-colored status dot and error message', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Failed tool call shows error with retry
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ status: 'error', error: 'Timeout after 30s' })}
      />
    )
    // Expand to see error (error shown in expanded view)
    const btn = document.querySelector('button')
    if (btn) fireEvent.click(btn)
    expect(screen.getByText(/Timeout after 30s/i)).toBeInTheDocument()
  })
})

describe('ToolCallBadge — collapse/expand toggle (test #7)', () => {
  it('expands to show parameters and result when clicked', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Expanding a collapsed tool call shows details
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          status: 'success',
          params: { query: 'AWS m5 instance pricing' },
          result: { hits: 5 },
          duration_ms: 1500,
        })}
      />
    )
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    expect(btn).toBeTruthy()
    fireEvent.click(btn)
    // After expand, params should be visible
    expect(screen.getByText(/AWS m5 instance pricing/i)).toBeInTheDocument()
    // Result should be visible
    expect(screen.getByText(/hits/i)).toBeInTheDocument()
  })

  it('clicking again collapses the badge', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          status: 'success',
          params: { query: 'test' },
          result: { items: [] },
        })}
      />
    )
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    // Expand
    fireEvent.click(btn)
    expect(screen.getByText(/test/i)).toBeInTheDocument()
    // Collapse
    fireEvent.click(btn)
    expect(screen.queryByText(/items/i)).toBeNull()
  })
})

describe('ToolCallBadge — tool icon registry (test #8)', () => {
  it.each([
    // [rawTool, humanizedCollapsedLabel]
    ['bash', 'Run command'],
    ['exec', 'Run command'],
    ['web_search', 'Search the web'],
    ['file.read', 'Read'],
    ['browser.navigate', 'Navigate browser'],
  ])('renders humanized label for built-in tool: %s → %s', (toolName, label) => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario Outline: Built-in tool uses custom component
    const { container } = render(
      <ToolCallBadge toolCall={makeToolCall({ tool: toolName, status: 'success', duration_ms: 100 })} />
    )
    expect(container.firstChild).toBeTruthy()
    // Collapsed chip shows the humanized label; raw id is NOT shown collapsed.
    expect(screen.getByText(label)).toBeInTheDocument()
  })

  it('renders generic label for unknown MCP tool and exposes the raw id when expanded', () => {
    // Traces to: wave5a-wire-ui-spec.md — Scenario: Unknown tool uses generic component
    render(
      <ToolCallBadge toolCall={makeToolCall({ tool: 'custom_mcp_tool', status: 'success', duration_ms: 80 })} />
    )
    // Collapsed: humanized label.
    expect(screen.getByText('Custom mcp tool')).toBeInTheDocument()
    expect(screen.queryByText('custom_mcp_tool')).toBeNull()
    // Expand: raw tool id is visible to power users.
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    fireEvent.click(btn)
    expect(screen.getByText('custom_mcp_tool')).toBeInTheDocument()
  })
})

describe('ToolCallBadge — cannot click when running', () => {
  it('clicking the header while running does not expand (running is not expandable)', () => {
    // Traces to: wave5a-wire-ui-spec.md — AC1: spinner shown; detail not accessible while running
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'running' })} />)
    const btn = document.querySelector('button') as HTMLButtonElement
    fireEvent.click(btn)
    // Still no expanded content
    expect(screen.queryByText(/Parameters/i)).toBeNull()
  })

  // Inert-focusable fix: while running there's nothing to expand, so the
  // header button must be genuinely disabled (dropped from the tab order,
  // Enter/Space can't no-op on it) rather than a focusable button that just
  // silently ignores activation — mirrors GenericToolCall.tsx's
  // `disabled={!hasDetail}` gate.
  it('disables the header button and omits aria-expanded while running', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'running' })} />)
    const btn = document.querySelector('button') as HTMLButtonElement
    expect(btn).toBeDisabled()
    expect(btn).not.toHaveAttribute('aria-expanded')
  })

  it('re-enables the header button and restores aria-expanded once the call finishes', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'success', duration_ms: 100 })} />)
    const btn = document.querySelector('button') as HTMLButtonElement
    expect(btn).not.toBeDisabled()
    expect(btn).toHaveAttribute('aria-expanded', 'false')
  })
})

// ── flat text-line status dot (ticket "Tool components in chat", P2) ────────
// The old bordered/backgrounded card was replaced by a flat text line whose
// only status color comes from an 8px dot (running keeps the spinning icon
// in the same slot). These lock the dot-per-status color mapping and the
// absence of any card-frame class on the root, independent of the
// icon/label assertions above.

describe('ToolCallBadge — flat text-line status dot', () => {
  /** First child of the toggle button is always the status indicator (dot or spinner). */
  function getIndicatorEl(container: HTMLElement) {
    return container.querySelector('button')?.children[0] as HTMLElement | undefined
  }

  it('running: indicator is the spinning icon, not a dot', () => {
    const { container } = render(<ToolCallBadge toolCall={makeToolCall({ status: 'running' })} />)
    const indicator = getIndicatorEl(container)
    expect(indicator?.tagName.toLowerCase()).toBe('svg')
    expect(indicator?.getAttribute('class')).toContain('animate-spin')
  })

  it.each([
    ['success', 'bg-[var(--color-success)]'],
    ['error', 'bg-[var(--color-error)]'],
    ['cancelled', 'bg-[var(--color-cancelled)]'],
  ] as const)('%s: indicator is an 8px %s dot', (status, dotColor) => {
    const { container } = render(
      <ToolCallBadge
        toolCall={makeToolCall({
          status,
          duration_ms: 100,
          error: status === 'error' ? 'boom' : undefined,
        })}
      />
    )
    const indicator = getIndicatorEl(container)
    expect(indicator?.tagName.toLowerCase()).toBe('span')
    expect(indicator?.getAttribute('class')).toContain(dotColor)
    expect(indicator?.getAttribute('class')).toContain('rounded-full')
    expect(indicator?.getAttribute('class')).toContain('w-2')
    expect(indicator?.getAttribute('class')).toContain('h-2')
  })

  it('the outer container has no card-frame classes — flat/transparent on the thread', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'success', duration_ms: 100 })} />)
    const root = screen.getByTestId('tool-call-badge')
    expect(root.className).not.toContain('rounded-md')
    expect(root.className).not.toContain('border')
    expect(root.className).not.toContain('overflow-hidden')
    expect(root.className).not.toContain('bg-[var(--color-surface-1)]')
  })

  it('expanded detail uses a left accent line, not a full bordered panel', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ status: 'success', duration_ms: 100, params: { q: 'x' }, result: { ok: true } })}
      />
    )
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    fireEvent.click(btn)
    // "Tool" label only appears in the expanded panel, so its ancestor is the detail block.
    const detail = screen.getByText('Tool').parentElement?.parentElement
    expect(detail?.className).toContain('border-l-2')
    expect(detail?.className).not.toContain('border-t')
  })

  it('no descendant carries a card-frame class (rounded-md/overflow-hidden/bg-surface-1) — border-l-2 accent survives', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ status: 'success', duration_ms: 100, params: { q: 'x' }, result: { ok: true } })}
      />
    )
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    fireEvent.click(btn)
    const root = screen.getByTestId('tool-call-badge')
    expect(
      root.querySelector('[class*="rounded-md"], [class*="overflow-hidden"], [class*="bg-[var(--color-surface-1)]"]')
    ).toBeNull()
  })

  it('the caret lives INSIDE the toggle button — the whole row is one click target (no unjustified split-out caret)', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ status: 'success', duration_ms: 100 })} />)
    const btn = document.querySelector('button[aria-expanded]') as HTMLButtonElement
    // The caret svg is a descendant of the toggle button itself, not a sibling.
    expect(btn.querySelector('svg')).toBeTruthy()
    const root = screen.getByTestId('tool-call-badge')
    expect(root.querySelectorAll('button').length).toBe(1)
  })
})

// ── activity-bar tool visibility: verbose-chat gate ─────────────────────────
// Traces to: src/lib/toolVisibility.ts shouldRenderToolCall — ToolCallBadge is
// rendered from MessageItem's historical/live list, its one production
// caller (ADR-091 D10 deleted SubagentBlock, the other former caller).

describe('ToolCallBadge — verbose chat gate', () => {
  beforeEach(() => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
  })

  it('at Normal a ToolSearch call is a name-only line', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'ToolSearch', status: 'success' })} />)
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'ToolSearch')
    expect(line.textContent).toBe(humanizeToolName('ToolSearch'))
  })

  it('shows a ToolSearch call when verboseChatEnabled is true', () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'ToolSearch', status: 'success' })} />)
    expect(screen.getByTestId('tool-call-badge')).toBeInTheDocument()
  })

  // (item 8a, 2026-07-16 fix wave): component-level pin of the ToolSearch
  // isError override (mirrors the equivalent GenericToolCall.test.tsx pair)
  // — mutation-proofs the `toolCall.status === 'error' || marshalErr ||
  // !!delegationFailure` argument ToolCallBadge threads into
  // shouldRenderToolCall.
  it('a ToolSearch call with status "error" is VISIBLE even when verboseChatEnabled is false', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'ToolSearch', status: 'error' })} />)
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'ToolSearch')
    expect(line.textContent).toBe(humanizeToolName('ToolSearch'))
  })

  it('a ToolSearch call that succeeded but whose result is a _marshal_error sentinel is VISIBLE even when verboseChatEnabled is false', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'ToolSearch',
          status: 'success',
          result: { _marshal_error: 'json: unsupported type: chan int' },
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'ToolSearch')
    expect(line.textContent).toBe(humanizeToolName('ToolSearch'))
  })

  // (item 8c, 2026-07-16 fix wave): a LIVE toggle within a single render —
  // proves the row reacts to the store subscription rather than only being
  // correct at mount time (all the tests around this one render fresh per
  // state instead). Uses a delegate STATUS poll (the one delegate shape
  // still hidden by default, ADR-091 D7/AC-7) rather than a 'run' dispatch,
  // since 'run' is now visible unconditionally and would never toggle.
  it('a background delegate status poll appears when verbose chat is toggled on live, and disappears when toggled back off — same render instance', () => {
    render(
      <ToolCallBadge toolCall={makeToolCall({ tool: 'delegate', params: { action: 'status' }, status: 'success' })} />
    )
    expect(screen.queryByTestId('tool-call-badge')).not.toBeInTheDocument()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'delegate')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('delegate'))

    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    expect(screen.getByTestId('tool-call-badge')).toBeInTheDocument()

    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
    expect(screen.queryByTestId('tool-call-badge')).not.toBeInTheDocument()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'delegate')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('delegate'))
  })

  // ADR-091 D7/AC-7: the parent's chat must show exactly the one line a
  // delegation produces — the span/step surfaces this case used to defer to
  // (SubagentBlock, shouldRenderSubagentSpan) are deleted. The delegation
  // surface in the DEFAULT thread is now the grey event line, not this badge:
  // delegation-chat-surface-spec D2 — "The grey lines are the default view" —
  // and ADR-091 AC-7 — "the parent's chat shows only the `delegate` line".
  // Verbose chat is unchanged and still shows every delegate badge (D2).
  // Both halves are asserted so neither direction can regress silently.
  it('hides a delegate run in the default thread — the grey event line is the surface (spec D2)', () => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ tool: 'delegate', params: {}, status: 'success' })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('shows a delegate run when verbose chat is on (spec D2 — verbose is unchanged)', () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ tool: 'delegate', params: {}, status: 'success' })}
      />
    )
    expect(screen.getByTestId('tool-call-badge')).toBeInTheDocument()
  })

  it('at Normal a delegate status poll is a name-only line (S-65)', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ tool: 'delegate', params: { action: 'status' }, status: 'success' })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'delegate')
    expect(line.textContent).toBe(humanizeToolName('delegate'))
  })

  it('an always-visible tool (remember) still renders regardless of verbose setting', () => {
    render(<ToolCallBadge toolCall={makeToolCall({ tool: 'remember', status: 'success' })} />)
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'remember')
    expect(line.textContent).toBe(humanizeToolName('remember'))
  })

  // delegate never consults isError — the error/marshal-failure override that
  // forces ToolSearch visible does not apply to delegate (ToolCallBadge.tsx's
  // own header comment). That invariant is unchanged by spec D2; what changed
  // is which side of the verbose gate it is observable on. Asserted on BOTH
  // sides, because "isError is not consulted" is only meaningful if an error
  // call behaves exactly like a success call in each mode.
  it('a delegate run with an error status is still hidden by default — no isError exception (spec D2)', () => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          params: {},
          status: 'error',
          error: 'delegation_denied',
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('a delegate run with an error status renders in verbose chat — same as a success call', () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          params: {},
          status: 'error',
          error: 'delegation_denied',
        })}
      />
    )
    expect(screen.getByTestId('tool-call-badge')).toBeInTheDocument()
  })

  it('at Normal a delegate status poll with an error status is a name-only line — no isError exception', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          params: { action: 'status' },
          status: 'error',
          error: 'timeout',
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'delegate')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('delegate'))
  })

  it('...but a hidden status poll becomes visible once verbose chat is enabled', () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          params: { action: 'status' },
          status: 'error',
          error: 'timeout',
        })}
      />
    )
    expect(screen.getByTestId('tool-call-badge')).toBeInTheDocument()
  })

  // Background dispatch, poll and read of `bash` carry no isError exception:
  // at Normal they are name-only lines (§12.2 row L6).
  it('at Normal a background bash dispatch with an error status is a name-only line — no isError exception', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'bash',
          params: { run_in_background: true },
          status: 'error',
          error: 'exit code 127',
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'bash')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('bash'))
  })

  // Notifications spec §12.2 row L6 (S-65): `_marshal_error` does not change
  // the compact line at Normal. A cancelled call adds "Cancelled" on that line.
  it('at Normal a delegate status poll with a _marshal_error result is a name-only line', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'delegate',
          params: { action: 'status' },
          status: 'success',
          result: { _marshal_error: 'json: unsupported type: chan int' },
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'delegate')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('delegate'))
  })

  it('at Normal a background bash dispatch with a _marshal_error result is a name-only line', () => {
    render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'bash',
          params: { run_in_background: true },
          status: 'success',
          result: { _marshal_error: 'json: unsupported type: chan int' },
        })}
      />
    )
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.getByTestId('tool-call-compact-line')).toHaveAttribute('data-tool', 'bash')
    expect(screen.getByTestId('tool-call-compact-line').textContent).toBe(humanizeToolName('bash'))
  })
})

// ── ADR-082 D9 review S11: a delegated worker's set_goal call is visible ─────
// `set_goal` refuses on a sub-turn (ADR-088 FR-005), and the thread policy
// hides the raw `set_goal` chip by default — so a worker's own attempt used
// to vanish entirely from this component's rendering. It now routes to the
// dedicated UI: the quiet "Goal registration failed" trace for the refusal,
// the record card for a success, plus expandable raw details below that
// card when verbose chat is on.

describe('ToolCallBadge — set_goal routes to the dedicated goal UI (S11)', () => {
  beforeEach(() => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
  })

  afterEach(() => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
  })

  it('a refused (error) set_goal step renders the quiet failure trace instead of nothing', () => {
    const { container } = render(
      <ToolCallBadge
        toolCall={makeToolCall({
          tool: 'set_goal',
          params: { mode: 'register', definition: 'x' },
          status: 'error',
          error: 'set_goal is owner-session-only: a delegated sub-turn cannot author or amend the parent session\'s goal record',
        })}
      />,
    )
    const failed = container.querySelector('[data-testid="set-goal-failed"]')
    expect(failed).not.toBeNull()
    expect(failed?.textContent).toContain('Goal registration failed')
    expect(container.querySelector('[data-testid="set-goal-failed-detail"]')?.textContent).toContain('owner-session-only')
    expect(container.querySelector('[data-testid="goal-echo-card"]')).toBeNull()
    expect(container.querySelector('[data-testid="tool-call-badge"]')).toBeNull()
    expect(container.querySelector('[data-testid="tool-call-compact-line"]')).toBeNull()
  })

  it('verbose OFF: a successful set_goal step renders the record card only', () => {
    const payload = JSON.stringify({
      mode: 'register',
      goal_id: 'goal-badge-1',
      definition: 'Ship the thing.',
      criteria: [{ kind: 'prose', judgment: 'boolean', text: 'it ships', author: { kind: 'agent', id: 'ray' }, status: 'pending' }],
      dod: [],
    })
    const { container } = render(
      <ToolCallBadge
        toolCall={makeToolCall({ tool: 'set_goal', params: { mode: 'register' }, status: 'success', result: { text: payload }, duration_ms: 3 })}
      />,
    )
    expect(container.querySelectorAll('[data-testid="goal-echo-card"]')).toHaveLength(1)
    expect(container.querySelector('[data-testid="goal-echo-statement"]')?.textContent).toBe('Ship the thing.')
    expect(container.querySelector('[data-testid="tool-call-badge"]')).toBeNull()
    expect(container.querySelector('[data-testid="tool-call-compact-line"]')).toBeNull()
  })

  it.each(['live JSON', 'replay envelope'] as const)('verbose ON: a successful %s step keeps the card first and adds expandable raw details', (shape) => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    const payload = JSON.stringify({
      mode: 'register',
      goal_id: 'goal-badge-verbose',
      definition: 'Ship the thing.',
      criteria: [{ text: 'it ships', judgment: 'boolean', status: 'pending' }],
      dod: [],
    })
    const params = { mode: 'register', definition: 'Ship the thing.' }
    const result = shape === 'live JSON' ? payload : { text: payload }
    const { container } = render(
      <ToolCallBadge toolCall={makeToolCall({ tool: 'set_goal', params, status: 'success', result, duration_ms: 3 })} />,
    )
    const blocks = Array.from(container.querySelectorAll('[data-testid="goal-echo-card"], [data-testid="tool-call-badge"]'))
    expect(blocks.map((node) => node.getAttribute('data-testid'))).toEqual(['goal-echo-card', 'tool-call-badge'])
    expect(screen.getByTestId('goal-echo-statement').textContent).toBe('Ship the thing.')
    const raw = screen.getByTestId('tool-call-badge')
    expect(raw).toHaveAttribute('data-tool', 'set_goal')
    expect(raw.querySelectorAll('pre')).toHaveLength(0)
    const toggle = within(raw).getByTestId('tool-call-toggle')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    fireEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    // #2059: reloaded matches live; the saved {text} wrapper is not result text.
    expect(Array.from(raw.querySelectorAll('pre'), (node) => node.textContent)).toEqual([
      JSON.stringify(params, null, 2),
      // R8-C2 / #2059: a saved {text} result renders unwrapped (savedResultText), the same text as live.
      payload,
    ])
  })

  it('keeps the same goal card mounted when verbose chat toggles on and off', () => {
    const result = JSON.stringify({
      goal_id: 'goal-badge-toggle',
      definition: 'Keep the goal visible.',
      criteria: [{ text: 'the card stays visible', judgment: 'boolean', status: 'pending' }],
      dod: [],
    })
    const { container } = render(
      <ToolCallBadge toolCall={makeToolCall({ tool: 'set_goal', status: 'success', result })} />,
    )
    const card = screen.getByTestId('goal-echo-card')
    expect(screen.getByTestId('goal-echo-statement').textContent).toBe('Keep the goal visible.')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    expect(screen.getByTestId('goal-echo-card')).toBe(card)
    expect(Array.from(container.querySelectorAll('[data-testid="goal-echo-card"], [data-testid="tool-call-badge"]'), (node) => node.getAttribute('data-testid'))).toEqual(['goal-echo-card', 'tool-call-badge'])
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
    expect(screen.getByTestId('goal-echo-card')).toBe(card)
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('verbose chat ON: a failed set_goal keeps the ordinary raw failure display', () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    render(
      <ToolCallBadge
        toolCall={makeToolCall({ tool: 'set_goal', params: { mode: 'register' }, status: 'error', error: 'refused' })}
      />,
    )
    const raw = screen.getByTestId('tool-call-badge')
    expect(raw).toHaveAttribute('data-tool', 'set_goal')
    expect(within(raw).getByText('Failed')).toBeInTheDocument()
    expect(screen.queryByTestId('goal-echo-card')).toBeNull()
    expect(screen.queryByTestId('set-goal-failed')).toBeNull()
    fireEvent.click(within(raw).getByTestId('tool-call-toggle'))
    expect(within(raw).getByText('refused')).toBeInTheDocument()
  })
})

// Notifications spec §12.2 row L6: the name only at Normal, line + result at
// Verbose, line + result + raw at Debug.
describe('what a tool badge shows at each detail level (notifications spec §12.2 row L6)', () => {
  const badge = () => (
    <ToolCallBadge
      toolCall={makeToolCall({
        tool: 'mcp_github_create_issue',
        status: 'success',
        duration_ms: 5,
        params: { title: 'raw-param-marker' },
        result: { note: 'result-marker' },
      })}
    />
  )

  afterEach(() => act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' })))

  it('at Normal the row names the tool only: no icon, control, result, parameters or raw form', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' }))
    const { container } = render(badge())
    expect(container.textContent?.trim()).toBe(humanizeToolName('mcp_github_create_issue'))
    expect(container.querySelectorAll('button, pre, svg, [role="img"], .animate-spin, [class*="rounded-full"]')).toHaveLength(0)
    expect(screen.queryByTestId('tool-call-raw')).toBeNull()
  })

  it('the raw form is missing at Verbose and present at Debug', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    render(badge())
    expect(screen.queryByTestId('tool-call-raw')).toBeNull()

    act(() => useChatPreferencesStore.setState({ detailLevel: 'debug' }))
    const raw = screen.getByTestId('tool-call-raw')
    const closed = within(raw).queryByRole('button', { expanded: false })
    if (closed) fireEvent.click(closed)
    expect(raw).toHaveTextContent('mcp_github_create_issue')
    expect(raw).toHaveTextContent('raw-param-marker')
  })
})
