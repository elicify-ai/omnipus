/**
 * ToolPolicyEditor.test.tsx — US-1 / AC1 / AC4 / AC5 / AC6 / FR-103 / Issue #357.
 *
 * Tests use the REAL ToolRegistryEntry payload shape (category / source / scope
 * fields all present) — not a mock that omits category (spec §0 F-01 note).
 *
 * Key invariants verified here:
 *   - Each tool appears EXACTLY ONCE across the whole editor (no duplicates).
 *   - General builtins (exec, web_search) carrying category='core' are present.
 *   - No raw category key 'system' or 'core' is shown as a user-facing heading.
 *   - Allow/ask/deny control is present for sampled tools.
 *   - MCP tools are in their own per-server section, not the builtin grid.
 *   - Per-call-site coverage: global (GlobalToolPoliciesSection) and per-agent
 *     (ToolsAndPermissions) both render the flat list (AC6 — tested in
 *     AgentTools.test.tsx and ToolsAndPermissions.test.tsx).
 *
 * There is no `default_policy` field on the wire anymore — every static
 * builtin tool must have an explicit, literal policy entry in a COMPLETE
 * per-tool map. Tests that used to rely on "empty policies + default_policy
 * falls back to allow" have been rewritten to supply an explicit, complete
 * map instead (SAFE_VALUE below), and a handful of new tests cover the
 * "genuinely missing entry → unconfigured / needs attention" anomaly path
 * that replaces the old silent-default behavior.
 */

import { describe, it, expect, vi } from 'vitest'
import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RegistryTool } from '@/lib/api'
import type { ToolPolicy } from '@/components/shared/PolicyBadge'
import { ToolPolicyEditor, type ToolPolicyValue } from './ToolPolicyEditor'

// ── Fixture helpers ────────────────────────────────────────────────────────────

function makeTool(overrides: Partial<RegistryTool> & { name: string }): RegistryTool {
  return {
    description: `${overrides.name} description`,
    scope: 'core',
    category: 'file',
    source: 'builtin',
    ...overrides,
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  }
}

/**
 * General builtins — these carry category='core' in the real backend payload
 * (un-recategorized). The editor must render them under "General" (not drop them
 * and not show the raw key 'core' as a heading).
 *
 * Spec note (F-21): mock uses the REAL category values the backend emits
 * ('core' for un-recategorized) — not 'file'.
 */
const GENERAL_TOOLS: RegistryTool[] = [
  makeTool({ name: 'exec', category: 'core', scope: 'core' }),
  makeTool({ name: 'web_search', category: 'core', scope: 'core' }),
  makeTool({ name: 'web_fetch', category: 'core', scope: 'core' }),
]

/**
 * system.* tools — category='system'; they MUST appear in the main category
 * grid under the "System" label, NOT in a separate disclosure section.
 */
const SYSTEM_TOOLS: RegistryTool[] = [
  makeTool({ name: 'system.config_read', category: 'system', scope: 'core' }),
  makeTool({ name: 'system.config_write', category: 'system', scope: 'core' }),
  makeTool({ name: 'system.policy_list', category: 'system', scope: 'core' }),
]

const FILE_TOOLS: RegistryTool[] = [
  makeTool({ name: 'read_file', category: 'file', scope: 'core' }),
  makeTool({ name: 'write_file', category: 'file', scope: 'core' }),
  makeTool({ name: 'list_dir', category: 'file', scope: 'core' }),
]

// Real registry names are underscored (confirmed live via GET /api/v1/tools).
// Dotted forms like `browser.navigate` are LEGACY aliases kept only for
// humanizing old session transcripts (humanizeToolName.ts) — they were never
// the real registry naming, and using them here previously masked a key
// mismatch in the since-retired role-preset table (the fixture and that
// table used the same wrong convention, so the tests passed for the wrong
// reason). Do not revert to dotted names.
const BROWSER_TOOLS: RegistryTool[] = [
  makeTool({ name: 'browser_navigate', category: 'browser', scope: 'core' }),
  makeTool({ name: 'browser_click', category: 'browser', scope: 'core' }),
  makeTool({ name: 'browser_type', category: 'browser', scope: 'core' }),
  makeTool({ name: 'browser_evaluate', category: 'browser', scope: 'core' }),
]

/**
 * MCP tools use the format mcp_<server>_<tool> (pkg/tools/mcp_tool.go MCPTool.Name()).
 * Two tools from the same server ('myserver') carry DIFFERENT categories to verify
 * that grouping is by server name derived from the tool name, NOT by category.
 */
const MCP_TOOLS: RegistryTool[] = [
  // Both from server 'myserver' — different categories to exercise Blocker 1 fix
  makeTool({ name: 'mcp_myserver_search', category: 'search', source: 'mcp', scope: 'general' }),
  makeTool({ name: 'mcp_myserver_fetch', category: 'web', source: 'mcp', scope: 'general' }),
]

const MCP_TOOL_NO_CATEGORY: RegistryTool = makeTool({
  // Tool from 'otherserver' — category is 'other' (unset fallback)
  name: 'mcp_otherserver_uncategorized',
  category: 'other',
  source: 'mcp',
  scope: 'general',
})

// Mixed payload: system.*, general (core), file, browser, MCP tools.
const ALL_TOOLS = [...SYSTEM_TOOLS, ...GENERAL_TOOLS, ...FILE_TOOLS, ...BROWSER_TOOLS, ...MCP_TOOLS]

/**
 * A COMPLETE per-tool policy map (every ALL_TOOLS name explicitly 'allow') —
 * the realistic "no restriction configured" state under the new contract.
 * There is no default_policy shortcut anymore: "safe/unrestricted" must be
 * spelled out per tool.
 */
const SAFE_VALUE: ToolPolicyValue = {
  policies: Object.fromEntries(ALL_TOOLS.map((t) => [t.name, 'allow' as ToolPolicy])),
}

function renderEditor(
  tools: RegistryTool[] = ALL_TOOLS,
  value: ToolPolicyValue = SAFE_VALUE,
  onChange = vi.fn(),
) {
  return render(<ToolPolicyEditor tools={tools} value={value} onChange={onChange} />)
}

// The "Global: <value>" indicator on a locked row is a link to where that
// global value is changed. It used to point at Settings → Security (`/#/settings`);
// the global tool grid moved to Skills & Tools (`/skills`), so the link opens that
// page: skills-tools-redesign-spec.md S-127 ("each row's … link opens Skills &
// Tools with that row in view and focused"), C-22 (Skills & Tools is `/skills`)
// and FR-049 ("no link MUST point to Settings for tool permissions"). The spec
// does not say how the row is brought into view, so only the route is pinned.
function expectOpensSkillsAndTools(link: HTMLElement) {
  const href = link.getAttribute('href') ?? ''
  expect(href, 'the global-override link opens Skills & Tools at its real address (S-127; FR-023 addendum 2026-12-04, CA "Hash-route deep link")').toMatch(/^\/#\/skills\?tool=[^#\s]+$/)
  expect(href, 'no link points to Settings for tool permissions (FR-049)').not.toMatch(/settings/i)
}

// CA V-4 (decisions/2026-12-04-ca-2051-v4-locked-badge.md) on spec line 1031
// (cited as 1029 in the R8 list — same sentence): a locked badge is
// `aria-disabled`, stays focusable, and activation (click, Enter, Space)
// changes nothing. At unit scope the observable of "no policy change, no
// request" is `onChange` never being called; requests do not exist in the
// editor's unit harness (fetch is mocked at the network edge). Clicking the
// badge opens its reason tooltip — that is not a policy change and is judged
// separately by the tooltip assertions.
async function expectLockedFocusable(
  user: ReturnType<typeof userEvent.setup>,
  control: HTMLElement,
  onChange: ReturnType<typeof vi.fn>,
  when: string,
) {
  expect(control, `${when}: the locked control carries aria-disabled="true" (spec line 1031, CA V-4)`)
    .toHaveAttribute('aria-disabled', 'true')
  expect(control).not.toBeDisabled()
  control.focus()
  expect(document.activeElement, `${when}: the locked control can take focus (spec line 1031, CA V-4)`)
    .toBe(control)
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.click(control)
  expect(onChange, `${when}: a click on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control, 'a locked permission still receives real focus').toHaveFocus()
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, `${when}: Enter on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, `${when}: Space on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control).toHaveAttribute('aria-pressed', 'false')
}

// ── US-1 / AC1: each tool appears exactly once — no duplicates ─────────────────

describe('ToolPolicyEditor — no duplicate tool ids (US-1 / AC1)', () => {
  it('each tool appears exactly once across the whole editor (ALL_TOOLS payload)', () => {
    renderEditor(ALL_TOOLS)
    // Collect all tool-row data-testid values in the DOM.
    // Each tool-row has data-testid="tool-row-<name>".
    const toolRows = document.querySelectorAll('[data-testid^="tool-row-"]')
    const ids = Array.from(toolRows).map((el) => el.getAttribute('data-testid'))
    // The category grid is collapsed by default; only the outer editor is checked.
    // But we need to assert uniqueness: if a tool appeared twice it would have
    // two elements with the same data-testid. Check for duplicates.
    const seen = new Set<string>()
    for (const id of ids) {
      expect(seen.has(id!), `tool ${id} appeared more than once`).toBe(false)
      seen.add(id!)
    }
  })

  it('no duplicate tool-row ids after expanding ALL category sections', async () => {
    const user = userEvent.setup()
    renderEditor(ALL_TOOLS)
    // Expand every CategorySection trigger so all builtin tool rows are visible.
    const categoryButtons = document.querySelectorAll('[data-testid="category-grid"] button[aria-expanded]')
    for (const btn of categoryButtons) {
      await user.click(btn as HTMLElement)
    }
    // Now collect all visible tool rows.
    const toolRows = document.querySelectorAll('[data-testid^="tool-row-"]')
    const ids = Array.from(toolRows).map((el) => el.getAttribute('data-testid'))
    const seen = new Set<string>()
    for (const id of ids) {
      expect(seen.has(id!), `tool ${id} appeared more than once`).toBe(false)
      seen.add(id!)
    }
  })
})

// ── US-1 / AC1: general builtins (core category) are present ──────────────────

describe('ToolPolicyEditor — general builtins present (US-1 / AC1 / AC4)', () => {
  it('exec is present in the category grid', async () => {
    const user = userEvent.setup()
    renderEditor(GENERAL_TOOLS)
    // Expand the "General" (core) category section.
    const categoryGrid = screen.getByTestId('category-grid')
    const coreBtn = within(categoryGrid).getByRole('button', { name: /general/i })
    await user.click(coreBtn)
    expect(screen.getByTestId('tool-row-exec')).toBeInTheDocument()
  })

  it('web_search is present in the category grid', async () => {
    const user = userEvent.setup()
    renderEditor(GENERAL_TOOLS)
    const categoryGrid = screen.getByTestId('category-grid')
    const coreBtn = within(categoryGrid).getByRole('button', { name: /general/i })
    await user.click(coreBtn)
    expect(screen.getByTestId('tool-row-web_search')).toBeInTheDocument()
  })

  it('the category pill for core tools uses the key "core" (maps to "General" label)', () => {
    renderEditor(GENERAL_TOOLS)
    // The category pill data-testid is "category-pill-core"
    expect(screen.getByTestId('category-pill-core')).toBeInTheDocument()
  })
})

// ── US-1 / AC4 / FR-103: no raw 'system' or 'core' shown as a heading ─────────

describe('ToolPolicyEditor — no raw category key as user-facing heading (AC4 / FR-103)', () => {
  it('no heading element has text content equal to the raw key "system"', () => {
    renderEditor(ALL_TOOLS)
    // Check all button text in the category grid — none should equal raw "system" exactly.
    const categoryGrid = screen.getByTestId('category-grid')
    const buttons = within(categoryGrid).getAllByRole('button')
    for (const btn of buttons) {
      // The text may contain the word "system" as part of a label like "System Tools"
      // but must NOT be the bare raw key "system" as the entire button label.
      const text = btn.textContent?.trim() ?? ''
      expect(text).not.toBe('system')
    }
  })

  it('no heading element has text content equal to the raw key "core"', () => {
    renderEditor([...GENERAL_TOOLS, ...FILE_TOOLS])
    const categoryGrid = screen.getByTestId('category-grid')
    const buttons = within(categoryGrid).getAllByRole('button')
    for (const btn of buttons) {
      const text = btn.textContent?.trim() ?? ''
      expect(text).not.toBe('core')
    }
  })

  it('system.* tools appear in the category grid (not in a separate system disclosure)', () => {
    renderEditor(SYSTEM_TOOLS)
    // There must be a category-grid (not absent because system tools exist).
    expect(screen.getByTestId('category-grid')).toBeInTheDocument()
    // There must NOT be a system-disclosure-wrapper (the old §3 section is removed).
    expect(screen.queryByTestId('system-disclosure-wrapper')).not.toBeInTheDocument()
    // The "system" category pill must be present in the category grid.
    expect(screen.getByTestId('category-pill-system')).toBeInTheDocument()
  })

  it('system.* tools can be expanded from the category grid', async () => {
    const user = userEvent.setup()
    renderEditor(SYSTEM_TOOLS)
    const categoryGrid = screen.getByTestId('category-grid')
    const systemBtn = within(categoryGrid).getByRole('button', { name: /system/i })
    await user.click(systemBtn)
    // After expanding, system tool rows must be visible.
    for (const tool of SYSTEM_TOOLS) {
      expect(screen.getByTestId(`tool-row-${tool.name}`)).toBeInTheDocument()
    }
  })
})

// ── US-1 / AC5: allow/ask/deny control present per tool ───────────────────────

describe('ToolPolicyEditor — allow/ask/deny controls present (AC5)', () => {
  it('allow/ask/deny badges are present for a file tool after expanding', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    renderEditor(FILE_TOOLS, SAFE_VALUE, onChange)
    const categoryGrid = screen.getByTestId('category-grid')
    const fileBtn = within(categoryGrid).getByRole('button', { name: /file/i })
    await user.click(fileBtn)
    const readFileRow = screen.getByTestId('tool-row-read_file')
    expect(within(readFileRow).getByRole('button', { name: /allow/i })).toBeInTheDocument()
    expect(within(readFileRow).getByRole('button', { name: /ask/i })).toBeInTheDocument()
    expect(within(readFileRow).getByRole('button', { name: /deny/i })).toBeInTheDocument()
  })

  it('clicking deny on a file tool calls onChange with the tool rewritten in place (rest of the complete map untouched)', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    renderEditor(FILE_TOOLS, SAFE_VALUE, onChange)
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))
    const readFileRow = screen.getByTestId('tool-row-read_file')
    await user.click(within(readFileRow).getByRole('button', { name: /deny/i }))
    // The write is unconditional and preserves every other entry in the
    // complete map — there is no "sparse override" shortcut anymore.
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, read_file: 'deny' },
    })
  })
})

// ── Role presets: retired ──────────────────────────────────────────────────────
//
// The four "preset application" cases that stood here (three preset buttons;
// Cautious, Balanced and Full access each writing a complete map) are deleted
// with the feature, not weakened: skills-tools-redesign-spec.md, "Regression
// Test Requirements", row "Presets" — "Deleted with the feature (T-Q6 A)",
// "the deletion is the expected change, not a weakened test". US-3 AS1 and
// FR-022 order the same: no screen shows Cautious / Balanced / Full access and
// the presets module is removed. Their absence is guarded by
// ToolPolicyEditor.noPresets.test.tsx (S-18, FR-022); the bulk-write
// replacement is the Set all control (SkillsToolsPage.setAll.test.tsx, S-02).

// ── Category rollup pills ──────────────────────────────────────────────────────

describe('ToolPolicyEditor — category rollup pills (M-9)', () => {
  it('shows a single pill when all tools in a category have the same policy', () => {
    const value: ToolPolicyValue = {
      policies: { read_file: 'allow', write_file: 'allow', list_dir: 'allow' },
    }
    renderEditor(FILE_TOOLS, value)
    // All file tools resolve to 'allow' — pill should say Allow
    const pill = screen.getByTestId('category-pill-file')
    expect(pill).toHaveTextContent('Allow')
  })

  it('shows a Mixed pill when tools in a category have different resolved policies', () => {
    // browser_navigate=ask, browser_evaluate=deny, click/type=allow → Mixed
    const value: ToolPolicyValue = {
      policies: {
        browser_navigate: 'ask',
        browser_evaluate: 'deny',
        browser_click: 'allow',
        browser_type: 'allow',
      },
    }
    renderEditor(BROWSER_TOOLS, value)
    const pill = screen.getByTestId('category-pill-browser')
    expect(pill).toHaveTextContent('Mixed')
  })

  it('shows a uniform pill when all tools resolve to the same non-allow policy', () => {
    const value: ToolPolicyValue = {
      policies: {
        read_file: 'ask',
        write_file: 'ask',
        list_dir: 'ask',
      },
    }
    renderEditor(FILE_TOOLS, value)
    const pill = screen.getByTestId('category-pill-file')
    expect(pill).toHaveTextContent('Ask')
  })

  it('shows an "Unset" pill when a tool in the category has no explicit entry (anomalous gap)', () => {
    const value: ToolPolicyValue = {
      policies: { read_file: 'allow', write_file: 'allow' }, // list_dir intentionally absent
    }
    renderEditor(FILE_TOOLS, value)
    const pill = screen.getByTestId('category-pill-file')
    expect(pill).toHaveTextContent(/unset/i)
  })
})

// ── No default-policy concept — the "Customize defaults" section is gone ──────

describe('ToolPolicyEditor — no default-policy concept remains', () => {
  it('there is no "Customize defaults (advanced)" disclosure', () => {
    renderEditor(ALL_TOOLS)
    expect(screen.queryByRole('button', { name: /customize defaults/i })).not.toBeInTheDocument()
  })

  it('there is NO raw-tool-grid that re-lists all tools, even after expanding every category', async () => {
    const user = userEvent.setup()
    renderEditor(ALL_TOOLS)
    expect(screen.queryByTestId('raw-tool-grid')).not.toBeInTheDocument()
    const categoryButtons = document.querySelectorAll('[data-testid="category-grid"] button[aria-expanded]')
    for (const btn of categoryButtons) {
      await user.click(btn as HTMLElement)
    }
    expect(screen.queryByTestId('raw-tool-grid')).not.toBeInTheDocument()
  })
})

// ── Policy round-trip ──────────────────────────────────────────────────────────

describe('ToolPolicyEditor — policy round-trip', () => {
  it('loading an existing per-tool override and not touching the UI emits no spurious calls', () => {
    const onChange = vi.fn()
    const existingValue: ToolPolicyValue = {
      policies: {
        browser_navigate: 'ask',
        browser_evaluate: 'deny',
        write_file: 'ask',
      },
    }
    renderEditor(FILE_TOOLS, existingValue, onChange)
    // onChange must not be called just from rendering.
    expect(onChange).not.toHaveBeenCalled()
  })

  it('clicking a policy badge always writes an explicit entry — no more delete-on-match-default optimization', async () => {
    const user = userEvent.setup()
    const existingValue: ToolPolicyValue = {
      policies: { read_file: 'ask', write_file: 'allow', list_dir: 'allow' },
    }
    const onChange = vi.fn()
    renderEditor(FILE_TOOLS, existingValue, onChange)
    // Expand the 'file' category
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))
    const readFileRow = screen.getByTestId('tool-row-read_file')
    // Click Allow on read_file — there is no "default" for it to match, so the
    // entry is REWRITTEN to 'allow' explicitly, never deleted.
    await user.click(within(readFileRow).getByRole('button', { name: /allow/i }))
    expect(onChange).toHaveBeenCalledWith({
      policies: { read_file: 'allow', write_file: 'allow', list_dir: 'allow' },
    })
  })
})

// ── MCP tools (F-G06 guard) ────────────────────────────────────────────────────

describe('ToolPolicyEditor — MCP tools (F-G06 guard)', () => {
  it('MCP tools appear in the MCP section, not the primary category grid', () => {
    renderEditor([...FILE_TOOLS, ...MCP_TOOLS])
    const mcpSection = screen.getByTestId('mcp-tools-section')
    expect(mcpSection).toBeInTheDocument()
    // The primary category grid must not contain MCP tool rows
    const grid = screen.getByTestId('category-grid')
    MCP_TOOLS.forEach((tool) => {
      expect(within(grid).queryByTestId(`tool-row-${tool.name}`)).not.toBeInTheDocument()
    })
  })

  it('MCP tools are NOT swept into the category grid alongside system tools', () => {
    renderEditor([...SYSTEM_TOOLS, ...MCP_TOOLS])
    // Category grid should exist (for system tools)
    expect(screen.getByTestId('category-grid')).toBeInTheDocument()
    // MCP section should also exist and be separate
    expect(screen.getByTestId('mcp-tools-section')).toBeInTheDocument()
    // MCP tools must NOT be in the category grid
    const grid = screen.getByTestId('category-grid')
    MCP_TOOLS.forEach((tool) => {
      expect(within(grid).queryByTestId(`tool-row-${tool.name}`)).not.toBeInTheDocument()
    })
  })

  it('MCP tools render with a source badge per server', async () => {
    const user = userEvent.setup()
    renderEditor([...FILE_TOOLS, ...MCP_TOOLS])
    const mcpSection = screen.getByTestId('mcp-tools-section')
    // Expand one of the MCP server disclosures to see the badge
    const mcpTrigger = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')[0]
    await user.click(mcpTrigger)
    // Should see at least one MCP source badge
    expect(screen.getAllByText('MCP').length).toBeGreaterThan(0)
  })

  it('an MCP tool with category unset (fallback: other) is not swallowed by the category filter', () => {
    renderEditor([MCP_TOOL_NO_CATEGORY])
    // Must appear in MCP section
    expect(screen.getByTestId('mcp-tools-section')).toBeInTheDocument()
    // Must NOT appear in the builtin category grid
    expect(screen.queryByTestId('category-grid')).not.toBeInTheDocument()
  })

  /**
   * Blocker 1 — MCP grouping must key on server name derived from the tool
   * NAME (format: mcp_<server>_<tool>), NOT on category.
   *
   * (a) Same server, different categories → ONE disclosure.
   * (b) Different servers, same category → TWO disclosures.
   */
  it('(Blocker 1a) same-server tools with different categories → ONE server disclosure', async () => {
    const user = userEvent.setup()
    // mcp_myserver_search has category:'search'; mcp_myserver_fetch has category:'web'
    // Both share server 'myserver' → must produce exactly ONE disclosure in the MCP section.
    renderEditor(MCP_TOOLS)
    const mcpSection = screen.getByTestId('mcp-tools-section')
    const triggers = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')
    expect(triggers.length).toBe(1)
    // Expand and verify both tools are inside
    await user.click(triggers[0])
    expect(screen.getByTestId('tool-row-mcp_myserver_search')).toBeInTheDocument()
    expect(screen.getByTestId('tool-row-mcp_myserver_fetch')).toBeInTheDocument()
  })

  it('(Blocker 1b) different-server tools with the same category → TWO server disclosures', async () => {
    // Two tools, same category 'web', but different servers (server1, server2)
    const differentServerSameCategory: RegistryTool[] = [
      makeTool({ name: 'mcp_server1_tool', category: 'web', source: 'mcp', scope: 'general' }),
      makeTool({ name: 'mcp_server2_tool', category: 'web', source: 'mcp', scope: 'general' }),
    ]
    renderEditor(differentServerSameCategory)
    const mcpSection = screen.getByTestId('mcp-tools-section')
    // Must produce TWO disclosures (one per server), NOT one
    const triggers = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')
    expect(triggers.length).toBe(2)
  })

  it('MCP tools grouped per server — mcp_<server>_<tool> naming convention', async () => {
    const user = userEvent.setup()
    // Explicitly named per the real MCPTool.Name() format
    const sameServerTools: RegistryTool[] = [
      makeTool({ name: 'mcp_mysvr_tool_a', category: 'web', source: 'mcp', scope: 'general' }),
      makeTool({ name: 'mcp_mysvr_tool_b', category: 'search', source: 'mcp', scope: 'general' }),
    ]
    renderEditor(sameServerTools)
    const mcpSection = screen.getByTestId('mcp-tools-section')
    const triggers = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')
    expect(triggers.length).toBe(1)
    await user.click(triggers[0])
    expect(screen.getByTestId('tool-row-mcp_mysvr_tool_a')).toBeInTheDocument()
    expect(screen.getByTestId('tool-row-mcp_mysvr_tool_b')).toBeInTheDocument()
  })
})

// ── Glob-keyed policies (Blocker 4) ───────────────────────────────────────────

describe('ToolPolicyEditor — glob-keyed policies (Blocker 4)', () => {
  it('system.* glob key resolves correctly for system tools in the category grid', async () => {
    const user = userEvent.setup()
    // Seeded privilege rail: system.*='deny' covers all 3 SYSTEM_TOOLS exactly.
    const valueWithGlob: ToolPolicyValue = {
      policies: { 'system.*': 'deny' },
    }
    renderEditor(SYSTEM_TOOLS, valueWithGlob)
    // The category grid shows the 'system' category pill
    expect(screen.getByTestId('category-pill-system')).toBeInTheDocument()
    // Expand the system category
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /system/i }))
    // All three system tools should now be visible and resolved to 'deny'
    for (const tool of SYSTEM_TOOLS) {
      const row = screen.getByTestId(`tool-row-${tool.name}`)
      // The 'Deny' badge must be active (aria-pressed="true")
      const denyBadge = within(row).getByRole('button', { name: /deny/i })
      expect(denyBadge).toHaveAttribute('aria-pressed', 'true')
    }
  })

  it('system.* glob does not affect non-system tools with their own explicit entries', () => {
    // A complete map for FILE_TOOLS plus an unrelated system.* glob — the glob
    // must not leak into tools it doesn't match.
    const valueWithGlob: ToolPolicyValue = {
      policies: { 'system.*': 'deny', read_file: 'allow', write_file: 'allow', list_dir: 'allow' },
    }
    renderEditor(FILE_TOOLS, valueWithGlob)
    // The category pill for 'file' should show 'Allow', not 'Deny'
    const pill = screen.getByTestId('category-pill-file')
    expect(pill).toHaveTextContent('Allow')
  })

  it('exact key takes precedence over a glob key for the same tool', async () => {
    const user = userEvent.setup()
    const valueWithBoth: ToolPolicyValue = {
      // Glob denies all system.*, but system.config_read is explicitly allowed
      policies: { 'system.*': 'deny', 'system.config_read': 'allow' },
    }
    renderEditor(SYSTEM_TOOLS, valueWithBoth)
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /system/i }))
    // system.config_read → allow (exact match wins)
    const readRow = screen.getByTestId('tool-row-system.config_read')
    expect(within(readRow).getByRole('button', { name: /allow/i })).toHaveAttribute('aria-pressed', 'true')
    // system.config_write → deny (glob applies)
    const writeRow = screen.getByTestId('tool-row-system.config_write')
    expect(within(writeRow).getByRole('button', { name: /deny/i })).toHaveAttribute('aria-pressed', 'true')
  })
})

// ── Global override locking (no contradicting configs) ──────────────────────────

describe('ToolPolicyEditor — global override locking', () => {
  it('locks less-restrictive per-agent controls when a global glob denies the tool', async () => {
    // Uses SYSTEM_TOOLS / 'system.*' rather than BROWSER_TOOLS / 'browser.*':
    // the glob mechanism (resolvePolicy in toolCategories.ts) matches on a
    // literal dot-namespace prefix, and only system.* tools genuinely use
    // dot namespacing in the real registry — browser tool names are flat
    // underscored (browser_navigate etc., confirmed live via GET
    // /api/v1/tools). A 'browser.*' glob cannot match any real browser
    // tool, so this test exercises the glob mechanism on a namespace where
    // it actually applies.
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <ToolPolicyEditor
        tools={SYSTEM_TOOLS}
        value={SAFE_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { 'system.*': 'deny' } }}
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /system/i }))

    const row = screen.getByTestId('tool-row-system.config_read')
    // A "Global: Deny" indicator links to the page where the global value is set.
    const link = within(row).getByTestId('global-override-system.config_read')
    expect(link).toHaveTextContent(/global:\s*deny/i)
    expectOpensSkillsAndTools(link)
    // allow + ask are locked (less restrictive than deny); deny stays enabled.
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, 'global glob deny: the allow control is locked')
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /ask/i }), onChange, 'global glob deny: the ask control is locked')
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  describe('e5 pointer-first case 1', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('locks less-restrictive per-agent controls when a global glob denies the tool', async () => {
    const onChange = vi.fn()
    // Uses SYSTEM_TOOLS / 'system.*' rather than BROWSER_TOOLS / 'browser.*':
    // the glob mechanism (resolvePolicy in toolCategories.ts) matches on a
    // literal dot-namespace prefix, and only system.* tools genuinely use
    // dot namespacing in the real registry — browser tool names are flat
    // underscored (browser_navigate etc., confirmed live via GET
    // /api/v1/tools). A 'browser.*' glob cannot match any real browser
    // tool, so this test exercises the glob mechanism on a namespace where
    // it actually applies.
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={SYSTEM_TOOLS}
        value={SAFE_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { 'system.*': 'deny' } }}
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /system/i }))

    const row = screen.getByTestId('tool-row-system.config_read')
    // A "Global: Deny" indicator links to the page where the global value is set.
    const link = within(row).getByTestId('global-override-system.config_read')
    expect(link).toHaveTextContent(/global:\s*deny/i)
    expectOpensSkillsAndTools(link)
    // allow + ask are locked (less restrictive than deny); deny stays enabled.
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /ask/i }), onChange)
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
  })

  it('a global "ask" floor locks only the allow control (ask/deny stay settable)', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <ToolPolicyEditor
        tools={FILE_TOOLS}
        value={SAFE_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { read_file: 'ask' } }}
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))

    const row = screen.getByTestId('tool-row-read_file')
    expect(within(row).getByTestId('global-override-read_file')).toHaveTextContent(/global:\s*ask/i)
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, 'global ask floor: the allow control is locked')
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  describe('e5 pointer-first case 2', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('a global "ask" floor locks only the allow control (ask/deny stay settable)', async () => {
    const onChange = vi.fn()
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={FILE_TOOLS}
        value={SAFE_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { read_file: 'ask' } }}
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))

    const row = screen.getByTestId('tool-row-read_file')
    expect(within(row).getByTestId('global-override-read_file')).toHaveTextContent(/global:\s*ask/i)
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
  })

  it('an explicit global allow for every tool leaves every control enabled and shows no lock', async () => {
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={FILE_TOOLS}
        value={SAFE_VALUE}
        onChange={vi.fn()}
        globalPolicies={{ policies: { read_file: 'allow', write_file: 'allow', list_dir: 'allow' } }}
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))

    const row = screen.getByTestId('tool-row-write_file')
    expect(within(row).queryByTestId('global-override-write_file')).toBeNull()
    expect(within(row).getByRole('button', { name: /allow/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  it('a genuinely missing global entry (stale/incomplete local state) shows a "needs attention" indicator without locking any control', async () => {
    // Realistically this never happens — the server validates full coverage —
    // but the frontend must surface the gap rather than silently treating it
    // as an unrestricted "allow".
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={FILE_TOOLS}
        value={SAFE_VALUE}
        onChange={vi.fn()}
        globalPolicies={{ policies: {} }} // no entry for any FILE_TOOLS tool
      />,
    )
    const categoryGrid = screen.getByTestId('category-grid')
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))

    const row = screen.getByTestId('tool-row-read_file')
    const badge = within(row).getByTestId('global-override-read_file')
    expect(badge).toHaveTextContent(/global:\s*unset/i)
    // Not silently coerced to a restriction either — nothing is locked.
    expect(within(row).getByRole('button', { name: /allow/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
})

// ── MCP tool policy controls (interaction + global-lock) ──────────────────────

describe('ToolPolicyEditor — MCP tool policy controls', () => {
  /**
   * Helper: render with MCP_TOOLS only and expand the 'myserver' server disclosure.
   * Returns the expanded tool container so callers can query within it.
   */
  async function renderAndExpandMcpServer(
    value: ToolPolicyValue = SAFE_VALUE,
    onChange = vi.fn(),
    globalPolicies?: import('./ToolPolicyEditor').ToolPolicyEditorProps['globalPolicies'],
  ) {
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={MCP_TOOLS}
        value={value}
        onChange={onChange}
        globalPolicies={globalPolicies}
      />,
    )
    const mcpSection = screen.getByTestId('mcp-tools-section')
    // There is exactly one server disclosure for MCP_TOOLS (both are from 'myserver').
    const trigger = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')[0]
    await user.click(trigger)
    // After expansion the mcp-server-myserver container holds the tool rows.
    const serverContainer = screen.getByTestId('mcp-server-myserver')
    return { user, serverContainer, mcpSection }
  }

  // ── 1. allow/ask/deny clicks on MCP tool row call onChange with correct payload ──

  it('clicking deny on an MCP tool row calls onChange with the tool rewritten, rest of the map preserved', async () => {
    const onChange = vi.fn()
    const { user, serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')
    await user.click(within(row).getByRole('button', { name: /deny/i }))

    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, mcp_myserver_search: 'deny' },
    })
  })

  it('clicking ask on an MCP tool row calls onChange with the tool rewritten, rest of the map preserved', async () => {
    const onChange = vi.fn()
    const { user, serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_fetch')
    await user.click(within(row).getByRole('button', { name: /ask/i }))

    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, mcp_myserver_fetch: 'ask' },
    })
  })

  it('clicking allow on an already-overridden MCP tool writes an explicit allow entry (no longer removes it)', async () => {
    // Start with mcp_myserver_search overridden to 'deny'
    const startValue: ToolPolicyValue = {
      policies: { ...SAFE_VALUE.policies, mcp_myserver_search: 'deny' },
    }
    const onChange = vi.fn()
    const { user, serverContainer } = await renderAndExpandMcpServer(startValue, onChange)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')
    // Click Allow — there is no default to match, so the entry is REWRITTEN to
    // 'allow' explicitly, never deleted (round-trip stays a complete map).
    await user.click(within(row).getByRole('button', { name: /allow/i }))

    expect(onChange).toHaveBeenCalledWith({
      policies: { ...startValue.policies, mcp_myserver_search: 'allow' },
    })
  })

  // ── 2. Global exact-key deny locks less-restrictive controls on the MCP row ──

  it('a global exact-key deny locks allow+ask and keeps deny enabled on the MCP row', async () => {
    // globalPolicies uses an exact key matching the MCP tool name. resolvePolicy
    // also resolves '_*' wildcards now (e.g. mcp_myserver_*), so a bulk-deny key
    // would work too — the exact key is used here as a deliberate, more targeted
    // test of the exact-match path specifically, not because the wildcard form
    // is unsupported.
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'deny' },
    }
    const onChange = vi.fn()
    const user = userEvent.setup()
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')

    // Global lock indicator must be present
    const lockBadge = within(row).getByTestId('global-override-mcp_myserver_search')
    expect(lockBadge).toHaveTextContent(/global:\s*deny/i)
    expectOpensSkillsAndTools(lockBadge)

    // allow and ask are locked (less restrictive than deny); deny is still clickable
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, 'MCP exact-key deny: the allow control is locked')
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /ask/i }), onChange, 'MCP exact-key deny: the ask control is locked')
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  describe('e5 pointer-first case 3', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('a global exact-key deny locks allow+ask and keeps deny enabled on the MCP row', async () => {
    const onChange = vi.fn()
    // globalPolicies uses an exact key matching the MCP tool name. resolvePolicy
    // also resolves '_*' wildcards now (e.g. mcp_myserver_*), so a bulk-deny key
    // would work too — the exact key is used here as a deliberate, more targeted
    // test of the exact-match path specifically, not because the wildcard form
    // is unsupported.
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'deny' },
    }
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')

    // Global lock indicator must be present
    const lockBadge = within(row).getByTestId('global-override-mcp_myserver_search')
    expect(lockBadge).toHaveTextContent(/global:\s*deny/i)
    expectOpensSkillsAndTools(lockBadge)

    // allow and ask are locked (less restrictive than deny); deny is still clickable
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /ask/i }), onChange)
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
  })

  it('a global deny lock does not bleed into a sibling MCP tool from the same server', async () => {
    // A COMPLETE global map covering both MCP tools: only mcp_myserver_search
    // is denied; mcp_myserver_fetch is explicitly allowed (not merely absent).
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'deny', mcp_myserver_fetch: 'allow' },
    }
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, vi.fn(), globalPolicies)

    // mcp_myserver_fetch — explicit global allow → all controls enabled, no lock badge
    const fetchRow = within(serverContainer).getByTestId('tool-row-mcp_myserver_fetch')
    expect(within(fetchRow).queryByTestId('global-override-mcp_myserver_fetch')).toBeNull()
    expect(within(fetchRow).getByRole('button', { name: /allow/i })).not.toBeDisabled()
    expect(within(fetchRow).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(fetchRow).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  // ── 3. Global exact-key ask locks only the allow control ──────────────────────

  it('a global exact-key ask locks only allow (ask + deny remain enabled)', async () => {
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'ask' },
    }
    const onChange = vi.fn()
    const user = userEvent.setup()
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')

    const lockBadge = within(row).getByTestId('global-override-mcp_myserver_search')
    expect(lockBadge).toHaveTextContent(/global:\s*ask/i)

    // allow is locked (less restrictive than ask); ask and deny are NOT locked
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, 'MCP exact-key ask: the allow control is locked')
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })

  describe('e5 pointer-first case 4', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('a global exact-key ask locks only allow (ask + deny remain enabled)', async () => {
    const onChange = vi.fn()
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'ask' },
    }
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')

    const lockBadge = within(row).getByTestId('global-override-mcp_myserver_search')
    expect(lockBadge).toHaveTextContent(/global:\s*ask/i)

    // allow is locked (less restrictive than ask); ask and deny are NOT locked
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
  })

  // ── 4. An explicit deny per MCP tool (no reliance on any default) locks both rows ──

  it('an explicit global deny entry per MCP tool locks allow+ask on both rows', async () => {
    // There is no more "global default deny locks everything with no override"
    // shortcut — the floor now comes exclusively from an explicit entry (exact
    // or glob) per tool.
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'deny', mcp_myserver_fetch: 'deny' },
    }
    const onChange = vi.fn()
    const user = userEvent.setup()
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    // Both MCP tools from 'myserver' should be locked at deny
    for (const toolName of ['mcp_myserver_search', 'mcp_myserver_fetch']) {
      const row = within(serverContainer).getByTestId(`tool-row-${toolName}`)
      await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, `explicit global deny per MCP tool: ${toolName} allow is locked`)
      await expectLockedFocusable(user, within(row).getByRole('button', { name: /ask/i }), onChange, `explicit global deny per MCP tool: ${toolName} ask is locked`)
      expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
    }
  })

  describe('e5 pointer-first case 5', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('an explicit global deny entry per MCP tool locks allow+ask on both rows', async () => {
    const onChange = vi.fn()
    // There is no more "global default deny locks everything with no override"
    // shortcut — the floor now comes exclusively from an explicit entry (exact
    // or glob) per tool.
    const globalPolicies: ToolPolicyValue = {
      policies: { mcp_myserver_search: 'deny', mcp_myserver_fetch: 'deny' },
    }
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, onChange, globalPolicies)

    // Both MCP tools from 'myserver' should be locked at deny
    for (const toolName of ['mcp_myserver_search', 'mcp_myserver_fetch']) {
      const row = within(serverContainer).getByTestId(`tool-row-${toolName}`)
      await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
      await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /ask/i }), onChange)
      expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
    }
  })
  })

  // ── 5. No global policies prop → no locks on MCP rows ──────────────────────

  it('no globalPolicies prop leaves all MCP row controls enabled and shows no lock badge', async () => {
    const { serverContainer } = await renderAndExpandMcpServer(SAFE_VALUE, vi.fn(), undefined)

    const row = within(serverContainer).getByTestId('tool-row-mcp_myserver_search')
    expect(within(row).queryByTestId('global-override-mcp_myserver_search')).toBeNull()
    expect(within(row).getByRole('button', { name: /allow/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /ask/i })).not.toBeDisabled()
    expect(within(row).getByRole('button', { name: /deny/i })).not.toBeDisabled()
  })
})

// ── G11: MCP grouping by server_id (not name-parse) ───────────────────────────

describe('ToolPolicyEditor — G11: MCP grouping by server_id', () => {
  /**
   * (a) server_id "github_mcp" + tool name "mcp_github_mcp_search".
   *
   * The name-parse fallback would extract "github" (first segment after mcp_),
   * producing group "github". With server_id present, grouping must use the
   * server_id value "github_mcp" and produce ONE group, not "github".
   */
  it('(a) groups by server_id even when server name contains an underscore', async () => {
    const user = userEvent.setup()
    const tools: RegistryTool[] = [
      makeTool({
        name: 'mcp_github_mcp_search',
        source: 'mcp',
        scope: 'general',
        category: 'search',
        server_id: 'github_mcp',
      }),
      makeTool({
        name: 'mcp_github_mcp_list',
        source: 'mcp',
        scope: 'general',
        category: 'search',
        server_id: 'github_mcp',
      }),
    ]
    renderEditor(tools)
    const mcpSection = screen.getByTestId('mcp-tools-section')
    // Must produce exactly ONE disclosure for server "github_mcp", not "github".
    const triggers = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')
    expect(triggers.length).toBe(1)
    // The trigger text must include the full server name "github_mcp".
    expect(triggers[0]).toHaveTextContent('github_mcp')
    // Expand and verify both tools are inside.
    await user.click(triggers[0])
    expect(screen.getByTestId('tool-row-mcp_github_mcp_search')).toBeInTheDocument()
    expect(screen.getByTestId('tool-row-mcp_github_mcp_list')).toBeInTheDocument()
  })

  /**
   * (b) Fallback: no server_id → name-parse still works for older payloads.
   *
   * Two tools from "mysvr" without a server_id field → name-parse extracts
   * "mysvr" → ONE group.
   */
  it('(b) fallback name-parse grouping works when server_id is absent', async () => {
    const user = userEvent.setup()
    const tools: RegistryTool[] = [
      makeTool({ name: 'mcp_mysvr_tool_a', source: 'mcp', scope: 'general', category: 'web' }),
      makeTool({ name: 'mcp_mysvr_tool_b', source: 'mcp', scope: 'general', category: 'web' }),
    ]
    renderEditor(tools)
    const mcpSection = screen.getByTestId('mcp-tools-section')
    const triggers = within(mcpSection).getAllByTestId('advanced-disclosure-trigger')
    expect(triggers.length).toBe(1)
    await user.click(triggers[0])
    expect(screen.getByTestId('tool-row-mcp_mysvr_tool_a')).toBeInTheDocument()
    expect(screen.getByTestId('tool-row-mcp_mysvr_tool_b')).toBeInTheDocument()
  })
})

// ── G10: per-server bulk allow/ask/deny control ────────────────────────────────

describe('ToolPolicyEditor — G10: per-server bulk policy control', () => {
  /**
   * The wildcard key for the "myserver" group is "mcp_myserver_*".
   * MCP_TOOLS = [mcp_myserver_search, mcp_myserver_fetch] → common prefix = "mcp_myserver_".
   *
   * Every bulk click (including Allow) now writes the wildcard key explicitly
   * — there is no more "Allow = remove the key" shortcut, since without a
   * default policy that would leave every tool under the server unconfigured
   * rather than allowed.
   */

  it('per-server bulk control is present in the MCP server group header', () => {
    renderEditor(MCP_TOOLS)
    const bulkControls = screen.getByTestId('mcp-server-bulk-myserver')
    expect(bulkControls).toBeInTheDocument()
  })

  it('clicking Deny all writes the mcp_<server>_* wildcard key via onChange, preserving the rest of the map', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    renderEditor(MCP_TOOLS, SAFE_VALUE, onChange)
    const denyBtn = screen.getByTestId('mcp-server-bulk-myserver-deny')
    await user.click(denyBtn)
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, 'mcp_myserver_*': 'deny' },
    })
  })

  it('clicking Ask all writes the mcp_<server>_* wildcard key with ask, preserving the rest of the map', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    renderEditor(MCP_TOOLS, SAFE_VALUE, onChange)
    const askBtn = screen.getByTestId('mcp-server-bulk-myserver-ask')
    await user.click(askBtn)
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, 'mcp_myserver_*': 'ask' },
    })
  })

  it('clicking Allow all writes the wildcard key explicitly as "allow" (no longer removes it)', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    const startValue: ToolPolicyValue = {
      policies: { ...SAFE_VALUE.policies, 'mcp_myserver_*': 'deny' },
    }
    renderEditor(MCP_TOOLS, startValue, onChange)
    const allowBtn = screen.getByTestId('mcp-server-bulk-myserver-allow')
    await user.click(allowBtn)
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...startValue.policies, 'mcp_myserver_*': 'allow' },
    })
  })

  it('Deny bulk button is aria-pressed when the wildcard key is already set to deny', () => {
    const valueWithWildcard: ToolPolicyValue = {
      policies: { 'mcp_myserver_*': 'deny' },
    }
    renderEditor(MCP_TOOLS, valueWithWildcard)
    const denyBtn = screen.getByTestId('mcp-server-bulk-myserver-deny')
    expect(denyBtn).toHaveAttribute('aria-pressed', 'true')
    // Allow should NOT be active
    expect(screen.getByTestId('mcp-server-bulk-myserver-allow')).toHaveAttribute('aria-pressed', 'false')
  })

  it('no bulk button is aria-pressed when no wildcard key exists (unconfigured bulk state)', () => {
    // SAFE_VALUE sets each individual MCP tool to 'allow' but never writes the
    // `mcp_myserver_*` wildcard key itself — the bulk control has no explicit
    // setting yet, so none of the three buttons show as active.
    renderEditor(MCP_TOOLS, SAFE_VALUE)
    expect(screen.getByTestId('mcp-server-bulk-myserver-allow')).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByTestId('mcp-server-bulk-myserver-ask')).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByTestId('mcp-server-bulk-myserver-deny')).toHaveAttribute('aria-pressed', 'false')
  })

  it('bulk Deny for server with underscore in server_id writes correct wildcard key', async () => {
    // server_id = "github_mcp", tools: mcp_github_mcp_search, mcp_github_mcp_list
    // common prefix = "mcp_github_mcp_" → wildcard key = "mcp_github_mcp_*"
    const user = userEvent.setup()
    const onChange = vi.fn()
    const tools: RegistryTool[] = [
      makeTool({
        name: 'mcp_github_mcp_search',
        source: 'mcp',
        scope: 'general',
        category: 'search',
        server_id: 'github_mcp',
      }),
      makeTool({
        name: 'mcp_github_mcp_list',
        source: 'mcp',
        scope: 'general',
        category: 'search',
        server_id: 'github_mcp',
      }),
    ]
    renderEditor(tools, SAFE_VALUE, onChange)
    const denyBtn = screen.getByTestId('mcp-server-bulk-github_mcp-deny')
    await user.click(denyBtn)
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...SAFE_VALUE.policies, 'mcp_github_mcp_*': 'deny' },
    })
  })
})

// ── execute_plan grant security affordance (ADR-052 FR-021/F6) ────────────────
//
// "Holding execute_plan IS the approval" for autonomous multi-task plan
// execution — any edit that would make execute_plan RESOLVE to "allow" (a
// per-agent grant, or raising the global ceiling entry itself) must be
// gated behind an explicit confirmation modal, not a plain checkbox click.
// FR-021 requires this to be testable via modal presence.

const EXECUTE_PLAN_TOOL: RegistryTool = makeTool({
  name: 'execute_plan',
  category: 'planning',
  scope: 'core',
})

const PLAN_TOOLS: RegistryTool[] = [EXECUTE_PLAN_TOOL, ...FILE_TOOLS]

const PLAN_TOOLS_ASK_VALUE: ToolPolicyValue = {
  policies: Object.fromEntries(PLAN_TOOLS.map((t) => [t.name, 'ask' as ToolPolicy])),
}

async function expandExecutePlanRow() {
  const user = userEvent.setup()
  const categoryGrid = screen.getByTestId('category-grid')
  await user.click(within(categoryGrid).getByRole('button', { name: /planning/i }))
  return { user, row: screen.getByTestId('tool-row-execute_plan') }
}

describe('ToolPolicyEditor — execute_plan grant security affordance (ADR-052 FR-021/F6)', () => {
  it('no modal renders until an execute_plan-allow-resolving edit is made', () => {
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={PLAN_TOOLS_ASK_VALUE} onChange={vi.fn()} />)
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('clicking Allow on execute_plan (global ceiling editor — no globalPolicies prop) opens a confirm modal instead of writing immediately', async () => {
    const onChange = vi.fn()
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={PLAN_TOOLS_ASK_VALUE} onChange={onChange} />)
    const { user, row } = await expandExecutePlanRow()

    await user.click(within(row).getByRole('button', { name: /allow/i }))

    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent(/autonomous multi-task execution without an approval prompt/i)
    // The edit must not land until the operator explicitly confirms.
    expect(onChange).not.toHaveBeenCalled()
  })

  it('Cancel dismisses the modal and discards the pending edit', async () => {
    const onChange = vi.fn()
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={PLAN_TOOLS_ASK_VALUE} onChange={onChange} />)
    const { user, row } = await expandExecutePlanRow()

    await user.click(within(row).getByRole('button', { name: /allow/i }))
    await screen.findByRole('alertdialog')
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(onChange).not.toHaveBeenCalled()
  })

  it('Confirm applies the pending execute_plan allow write', async () => {
    const onChange = vi.fn()
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={PLAN_TOOLS_ASK_VALUE} onChange={onChange} />)
    const { user, row } = await expandExecutePlanRow()

    await user.click(within(row).getByRole('button', { name: /allow/i }))
    await screen.findByRole('alertdialog')
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Allow autonomous execution' }))

    expect(onChange).toHaveBeenCalledWith({
      policies: { ...PLAN_TOOLS_ASK_VALUE.policies, execute_plan: 'allow' },
    })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  })

  it('a non-sensitive tool (read_file) allow write applies immediately with no modal', async () => {
    const onChange = vi.fn()
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={PLAN_TOOLS_ASK_VALUE} onChange={onChange} />)
    const categoryGrid = screen.getByTestId('category-grid')
    const user = userEvent.setup()
    await user.click(within(categoryGrid).getByRole('button', { name: /file/i }))
    const row = screen.getByTestId('tool-row-read_file')

    await user.click(within(row).getByRole('button', { name: /allow/i }))

    expect(onChange).toHaveBeenCalledWith({
      policies: { ...PLAN_TOOLS_ASK_VALUE.policies, read_file: 'allow' },
    })
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('setting execute_plan to Ask or Deny never opens the modal', async () => {
    const onChange = vi.fn()
    const allowValue: ToolPolicyValue = { policies: { ...PLAN_TOOLS_ASK_VALUE.policies, execute_plan: 'allow' } }
    render(<ToolPolicyEditor tools={PLAN_TOOLS} value={allowValue} onChange={onChange} />)
    const { user, row } = await expandExecutePlanRow()

    await user.click(within(row).getByRole('button', { name: /deny/i }))

    expect(onChange).toHaveBeenCalledWith({ policies: { ...allowValue.policies, execute_plan: 'deny' } })
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('per-agent editor: execute_plan Allow is disabled (locked) under a stricter global "ask" ceiling — no modal reachable', async () => {
    const onChange = vi.fn()
    render(
      <ToolPolicyEditor
        tools={PLAN_TOOLS}
        value={PLAN_TOOLS_ASK_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { execute_plan: 'ask' } }}
      />,
    )
    const { user, row } = await expandExecutePlanRow()
    await expectLockedFocusable(user, within(row).getByRole('button', { name: /allow/i }), onChange, 'execute_plan under the ask ceiling: the allow control is locked')
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  describe('e5 pointer-first case 6', () => {
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

  it('per-agent editor: execute_plan Allow is disabled (locked) under a stricter global "ask" ceiling — no modal reachable', async () => {
    const onChange = vi.fn()
    render(
      <ToolPolicyEditor
        tools={PLAN_TOOLS}
        value={PLAN_TOOLS_ASK_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { execute_plan: 'ask' } }}
      />,
    )
    const { row } = await expandExecutePlanRow()
    await expectLockedFocusableAndInert(within(row).getByRole('button', { name: /allow/i }), onChange)
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })
  })

  it('per-agent editor: execute_plan Allow still requires confirmation when the global ceiling already resolves allow (not locked)', async () => {
    const onChange = vi.fn()
    render(
      <ToolPolicyEditor
        tools={PLAN_TOOLS}
        value={PLAN_TOOLS_ASK_VALUE}
        onChange={onChange}
        globalPolicies={{ policies: { execute_plan: 'allow' } }}
      />,
    )
    const { user, row } = await expandExecutePlanRow()
    expect(within(row).getByRole('button', { name: /allow/i })).not.toBeDisabled()

    await user.click(within(row).getByRole('button', { name: /allow/i }))

    await screen.findByRole('alertdialog')
    expect(onChange).not.toHaveBeenCalled()

    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Allow autonomous execution' }))
    expect(onChange).toHaveBeenCalledWith({
      policies: { ...PLAN_TOOLS_ASK_VALUE.policies, execute_plan: 'allow' },
    })
  })

  // The three role-preset cases that stood here — "a role-preset click that
  // would set execute_plan to Allow (Full access) opens the modal naming the
  // preset", "… that leaves execute_plan at Ask (Cautious) never opens the
  // modal" and "… is applied immediately (no modal) when execute_plan is not
  // in the tool registry" — are deleted with the presets (spec "Regression
  // Test Requirements": row "Presets" — "Deleted with the feature (T-Q6 A)" —
  // and row "execute_plan confirm in the editor" — "Yes — through Set all
  // (S-05)"). Their bulk-path safety invariants (a bulk Allow that would make
  // execute_plan Allow asks first and Cancel changes nothing; Confirm applies
  // it; a bulk change that cannot make it Allow never asks) now live with the
  // Set all control in SkillsToolsPage.setAll.test.tsx (S-05 and its
  // companions). The single-click cases above are unchanged.
})

// ── ADR-092 J14 — per-tool "Under Auto" marker ──────────────────────────────
//
// A tool's `auto_approve` field (ToolRegistryEntry, contract-first via L5)
// reports what Auto-approve does for a tool once it resolves to "ask". The
// marker is read-only, purely informational, and must appear ONLY on a row
// whose EFFECTIVE policy is "ask" — a tool set to Allow or Deny is not
// affected by Auto either way, so showing it there would be noise/wrong.
// `bash` never carries this field (its own per-command D3/D7/D8 mechanism)
// and must render no marker even when set to "ask".

describe('ToolPolicyEditor — ADR-092 J14 "Under Auto" marker', () => {
  it('shows "Auto: runs" only on a row set to Ask, for a tool classified runs', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_message', category: 'communication', auto_approve: 'runs' })
    renderEditor([tool], { policies: { send_message: 'ask' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_message')
    expect(within(row).getByTestId('auto-approve-marker-send_message')).toHaveTextContent('Auto: runs')
  })

  it('shows "Auto: runs" for a tool classified runs', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'write_file', category: 'file', auto_approve: 'runs' })
    renderEditor([tool], { policies: { write_file: 'ask' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /file/i }))
    const row = screen.getByTestId('tool-row-write_file')
    expect(within(row).getByTestId('auto-approve-marker-write_file')).toHaveTextContent(/^Auto: runs$/)
  })

  it('shows "Auto: asks" for a tool classified asks', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'delete_task', category: 'tasks', auto_approve: 'asks' })
    renderEditor([tool], { policies: { delete_task: 'ask' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /tasks/i }))
    const row = screen.getByTestId('tool-row-delete_task')
    expect(within(row).getByTestId('auto-approve-marker-delete_task')).toHaveTextContent('Auto: asks')
  })

  it('shows "Auto: asks in chats" for a tool classified asks_in_chats', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_email', category: 'communication', auto_approve: 'asks_in_chats' })
    renderEditor([tool], { policies: { send_email: 'ask' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_email')
    expect(within(row).getByTestId('auto-approve-marker-send_email')).toHaveTextContent('Auto: asks in chats')
  })

  it('renders no marker when the tool is resolved to Allow, even though it carries auto_approve', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_message', category: 'communication', auto_approve: 'runs' })
    renderEditor([tool], { policies: { send_message: 'allow' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_message')
    expect(within(row).queryByTestId('auto-approve-marker-send_message')).not.toBeInTheDocument()
  })

  it('renders no marker when the tool is resolved to Deny, even though it carries auto_approve', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_message', category: 'communication', auto_approve: 'runs' })
    renderEditor([tool], { policies: { send_message: 'deny' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_message')
    expect(within(row).queryByTestId('auto-approve-marker-send_message')).not.toBeInTheDocument()
  })

  it('renders no marker for a tool on Ask with no auto_approve classification (e.g. bash, which is always excluded)', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'bash', category: 'shell' })
    renderEditor([tool], { policies: { bash: 'ask' } })
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /shell/i }))
    const row = screen.getByTestId('tool-row-bash')
    expect(within(row).queryByTestId('auto-approve-marker-bash')).not.toBeInTheDocument()
  })

  it('shows the marker on an MCP tool row too, sourced from the server annotation', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'mcp_myserver_search', category: 'search', source: 'mcp', scope: 'general', auto_approve: 'runs' })
    renderEditor([tool], { policies: { mcp_myserver_search: 'ask' } })
    await user.click(screen.getByRole('button', { name: /myserver/i }))
    const row = screen.getByTestId('tool-row-mcp_myserver_search')
    expect(within(row).getByTestId('auto-approve-marker-mcp_myserver_search')).toHaveTextContent('Auto: runs')
  })

  // Code-review finding 4: the marker used to key off the raw per-agent
  // value alone (`effective === 'ask'`), ignoring a stricter GLOBAL floor
  // entirely. A tool with a per-agent value of "ask" but a global "Deny"
  // floor never actually resolves to "ask" at runtime (the floor wins,
  // deny > ask > allow — the same merge `lockTitle` already documents) — so
  // the row showed BOTH "Global: Deny" and "Auto: runs" at once, which is a
  // direct contradiction: the tool can't be both always-denied and
  // auto-approved. The marker must use the TRUE effective policy (strictest
  // of the floor and the per-agent value), not the per-agent value alone.
  it('shows no Auto marker when a global "Deny" floor overrides a per-agent "Ask" — the row must not contradict its own "Global: Deny" badge', async () => {
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_message', category: 'communication', auto_approve: 'runs' })
    render(
      <ToolPolicyEditor
        tools={[tool]}
        value={{ policies: { send_message: 'ask' } }}
        onChange={vi.fn()}
        globalPolicies={{ policies: { send_message: 'deny' } }}
      />,
    )
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_message')
    // The floor badge is still shown — this is not about hiding the floor,
    // only about not ALSO showing a marker that contradicts it.
    expect(within(row).getByTestId('global-override-send_message')).toHaveTextContent(/global:\s*deny/i)
    expect(within(row).queryByTestId('auto-approve-marker-send_message')).not.toBeInTheDocument()
  })

  it('shows no Auto marker when a global "Ask" floor and a per-agent "Ask" agree (still resolves to Ask, so this is the positive control for the fix — marker DOES still show)', async () => {
    // Positive control: a global "ask" floor with a per-agent "ask" still
    // truly resolves to "ask" at runtime (floor and agent agree) — the fix
    // must not over-correct into hiding the marker whenever ANY floor exists.
    const user = userEvent.setup()
    const tool = makeTool({ name: 'send_message', category: 'communication', auto_approve: 'runs' })
    render(
      <ToolPolicyEditor
        tools={[tool]}
        value={{ policies: { send_message: 'ask' } }}
        onChange={vi.fn()}
        globalPolicies={{ policies: { send_message: 'ask' } }}
      />,
    )
    await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /communication/i }))
    const row = screen.getByTestId('tool-row-send_message')
    expect(within(row).getByTestId('auto-approve-marker-send_message')).toHaveTextContent('Auto: runs')
  })
})

// #920 read-boundary (docs/internal/specs/read-boundary-consistency-spec.md,
// test 26, S-6.3, FR-027): once the backend classifies read_file and
// list_directory as "runs" (served by GET /api/v1/tools — asserted in Go by
// pkg/gateway TestGetTools_ReadToolsServeAutoRuns), the Tools & Permissions
// marker for either tool on Ask reads exactly "Auto: runs" — never the
// RUNS-IF text "Auto: runs inside workspace". Exact text, not a substring:
// "Auto: runs inside workspace" contains "Auto: runs".
describe('ToolPolicyEditor — #920 read tools marker (S-6.3)', () => {
  for (const name of ['read_file', 'list_directory']) {
    it(`shows exactly "Auto: runs" for ${name} on Ask when classified runs`, async () => {
      const user = userEvent.setup()
      const tool = makeTool({ name, category: 'file', auto_approve: 'runs' })
      renderEditor([tool], { policies: { [name]: 'ask' } })
      await user.click(within(screen.getByTestId('category-grid')).getByRole('button', { name: /file/i }))
      const row = screen.getByTestId(`tool-row-${name}`)
      const marker = within(row).getByTestId(`auto-approve-marker-${name}`)
      expect(marker.textContent?.trim()).toBe('Auto: runs')
    })
  }
})
