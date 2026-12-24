import { expect, type Locator, type Page } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { newAdminApiContext } from './fixtures/admin-api';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { graphSettled, readZoomPercent } from './support/graph-settled';

/**
 * #2063/#2061 lane T — the targeted browser spec (spec test-plan items 7, 11
 * and 12; docs/internal/specs/team-list-2063-spec.md).
 *
 * Every oracle below comes from the spec — US-5 AS-1..4 (Dataset C row 3),
 * US-7 AS-2/3/12, US-9 AS-1..9 (Dataset E rows 1, 2, 3, 5, 6, 7) and the
 * machine-verifiable constraints (fade 0.30–0.50, opening zoom 0.80–1.10,
 * picture width ≤ panel width, conversation rows above worker rows) — never
 * from current component output.
 *
 * These journeys CANNOT be proven red in this lane: they need the shared
 * gateway and a real browser (layout, computed styles, zoom values do not
 * exist in jsdom). They are judged by the full CI e2e gate at the cut. The
 * statically checked red reasons (base commit 28dbd02cce) are stated per test
 * in comments and in the RED report.
 *
 * Seeding is API-only with mock-model agents (e2eAgentModelFields('mock') —
 * no paid call); every test cleans up the workspace and agents it created.
 */

// ── seed helpers ─────────────────────────────────────────────────────────────

interface SeedAgentSpec {
  key: string
  type: 'Main' | 'Subagent'
  role: string
  name?: string
  model?: string
}

interface SeededAgent {
  key: string
  id: string
  name: string
  type: string
}

async function seedAgents(
  specs: SeedAgentSpec[],
  suffix: string,
): Promise<SeededAgent[]> {
  const ctx = await newAdminApiContext();
  try {
    const seeded: SeededAgent[] = [];
    for (const spec of specs) {
      const name = spec.name ?? `${spec.key[0]!.toUpperCase()}${spec.key.slice(1)} ${suffix}`;
      const res = await ctx.post('/api/v1/agents', {
        data: {
          type: spec.type,
          name,
          soul: 'E2E #2063 layout/filter fixture agent.',
          description: `Seeded for the #2063 browser checks (${spec.key}).`,
          role: spec.role,
          ...e2eAgentModelFields('mock'),
          ...(spec.model ? { model: spec.model } : {}),
        },
      });
      expect(res.ok(), `PREREQUISITE: create agent ${spec.key}: HTTP ${res.status()}: ${await res.text()}`).toBe(true);
      const created = (await res.json()) as { id: string; name: string; type: string };
      seeded.push({ key: spec.key, id: created.id, name: created.name, type: created.type });
    }
    return seeded;
  } finally {
    await ctx.dispose();
  }
}

async function seedWorkspace(name: string, coreTeam: string[]): Promise<string> {
  const ctx = await newAdminApiContext();
  try {
    const res = await ctx.post('/api/v1/workspaces', {
      data: { name, core_team: coreTeam },
    });
    expect(res.ok(), `PREREQUISITE: create workspace: HTTP ${res.status()}: ${await res.text()}`).toBe(true);
    return ((await res.json()) as { id: string }).id;
  } finally {
    await ctx.dispose();
  }
}

/** Full-replace delegation write — the same endpoint the Team tab saves with. */
async function seedDelegation(
  workspaceId: string,
  edges: { from_agent: string; to_agent: string }[],
): Promise<void> {
  const ctx = await newAdminApiContext();
  try {
    const current = await (await ctx.get(`/api/v1/workspaces/${workspaceId}/delegation`)).json();
    const res = await ctx.put(`/api/v1/workspaces/${workspaceId}/delegation`, {
      data: {
        revision: (current as { revision: string }).revision,
        edges: edges.map((e) => ({ ...e, modes: ['direct', 'task'], depth: 2 })),
        default_depth: 10,
      },
    });
    expect(res.ok(), `PREREQUISITE: put delegation: HTTP ${res.status()}: ${await res.text()}`).toBe(true);
  } finally {
    await ctx.dispose();
  }
}

async function cleanup(workspaceId?: string, agents?: SeededAgent[]): Promise<void> {
  const ctx = await newAdminApiContext();
  try {
    if (workspaceId) await ctx.delete(`/api/v1/workspaces/${workspaceId}`).catch(() => {});
    for (const agent of agents ?? []) {
      await ctx.delete(`/api/v1/agents/${agent.id}`).catch(() => {});
    }
  } finally {
    await ctx.dispose();
  }
}

// ── panel geometry helpers ───────────────────────────────────────────────────

/**
 * Pins the docked panel width for every subsequent navigation: the panel
 * memory (`panel-width:<user>:<panel>:<ws>`, keyed per user, so the key name
 * is not stable across seeds) reads through localStorage — this supplies the
 * Given width ("the Team panel docked at 400 px") no matter which user the
 * shared session is. setup only — no assertion lives here.
 */
async function dockPanelAt(page: Page, width: number): Promise<void> {
  await page.addInitScript((w) => {
    const original = Storage.prototype.getItem;
    Storage.prototype.getItem = function (this: Storage, key: string) {
      if (typeof key === 'string' && key.startsWith('panel-width:')) return String(w);
      return original.call(this, key);
    };
  }, width);
}

async function openTeamPanel(page: Page, workspaceId: string): Promise<void> {
  await page.goto(`/#/workspaces/${workspaceId}/chat?panel=team`);
  await expect(page.getByTestId('workspace-team-tab')).toBeVisible();
}

async function openGraphView(page: Page): Promise<void> {
  await page.getByRole('radio', { name: /^Graph$/i }).click();
  await expect(page.getByTestId('team-graph-canvas')).toBeVisible();
  await expect(page.getByTestId('zoomable-view-percent')).toHaveText(/%\u2009?$/);
}

/** Bounding client rect of the team graph canvas, in page coordinates. */
async function canvasRect(page: Page) {
  const box = await page.getByTestId('team-graph-canvas').boundingBox();
  expect(box, 'PREREQUISITE: the team graph canvas is rendered').not.toBeNull();
  return box!;
}

function inside(outer: { x: number; y: number; width: number; height: number }, inner: { x: number; y: number; width: number; height: number }, tolerance = 1.5): boolean {
  return (
    inner.x >= outer.x - tolerance &&
    inner.y >= outer.y - tolerance &&
    inner.x + inner.width <= outer.x + outer.width + tolerance &&
    inner.y + inner.height <= outer.y + outer.height + tolerance
  );
}

// Dataset E row 1 / row 7 members: 6 you chat with + 4 workers, 6 lines.
const ROW1_AGENTS: SeedAgentSpec[] = [
  { key: 'mia', type: 'Main', role: 'general' },
  { key: 'jim', type: 'Main', role: 'writer' },
  { key: 'ada', type: 'Main', role: 'analyst' },
  // Round 11 (S1): planner/reviewer/scribe/runner/watcher are not curated
  // role slugs — POST /api/v1/agents answers HTTP 400 "role must be one of
  // the curated role slugs" (developer e2e log, green r7 line 119) and the
  // whole serial US-9 block never ran. Slugs now come from
  // contracts/components/schemas/AgentRole.yaml; names and kinds unchanged:
  //   planner → project, reviewer → quality, scribe → writer,
  //   runner → developer, watcher → analyst.
  { key: 'noah', type: 'Main', role: 'project' },
  { key: 'liv', type: 'Main', role: 'quality' },
  { key: 'sam', type: 'Main', role: 'writer' },
  { key: 'ops', type: 'Subagent', role: 'itops' },
  { key: 'scout', type: 'Subagent', role: 'researcher' },
  { key: 'rex', type: 'Subagent', role: 'developer' },
  { key: 'zed', type: 'Subagent', role: 'analyst' },
];
const ROW1_LINES: [string, string][] = [
  ['mia', 'jim'],
  ['mia', 'ops'],
  ['jim', 'scout'],
  ['ada', 'rex'],
  ['noah', 'zed'],
  ['liv', 'sam'],
];

// ══ US-5 — the List layout at real panel widths (test-plan item 7) ═══════════

test.describe('#2063 US-5 — the List layout at real panel widths', () => {
  test('a docked 400 px panel on a 1440 window shows one column (US-5 AS-1)', async ({ page }) => {
    // RED on the base (static): cards render in a window-breakpoint
    // multi-column grid (TeamListView TeamSection), so a 1440 window gives
    // several columns even inside a 400 px docked panel.
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
        { key: 'ada', type: 'Main', role: 'analyst' },
      ],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-list-1col-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 400);
      await openTeamPanel(page, wsId);
      await page.getByRole('button', { name: /^Agents you chat with/ }).click();
      const boxes = await Promise.all(
        agents.map((a) => page.getByTestId(`team-card-${a.id}`).boundingBox()),
      );
      expect(boxes.every((b) => b !== null), 'PREREQUISITE: every card is rendered').toBe(true);
      const lefts = boxes.map((b) => b!.x);
      expect(
        new Set(lefts.map((x) => Math.round(x))).size,
        'US-5 AS-1: all cards share one left edge (one column) in a 400 px docked panel',
      ).toBe(1);
    } finally {
      await cleanup(wsId, agents);
    }
  });

  test('a long name and model wrap inside a 320 px panel, nothing is cut (US-5 AS-2, Dataset C row 3)', async ({ page }) => {
    // Dataset C row 3: the unbreakable long name, VERBATIM from the spec's
    // table — 61 characters (the spec text's original "60 chars" count was
    // corrected to 61, a310fb5ff0; deliberately not pinned here) — and a
    // 120-character model id, the long-UNBROKEN-text case the dataset
    // exists for. Both full strings must be visible, with no "…" and no
    // sideways overflow.
    // RED on the base (static): the card grid cells and the name/model line
    // do not wrap to the container — the long text overflows or ellipsises.
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const row3Name = 'Averyveryveryverylongagentnamewithoutanyspacesatall1234567890'; // Dataset C row 3, verbatim
    const model120 = `mock/${'segment-'.repeat(14)}abc`; // Dataset C row 3: a 120-char model id
    expect(model120.length, 'PREREQUISITE: the Dataset C row 3 model id is 120 characters').toBe(120);
    const agents = await seedAgents(
      // Round 11 (S2): historian is not a curated slug (same HTTP 400 as S1);
      // knowledge is the contract slug (AgentRole.yaml) — name and kind
      // unchanged (Dataset C row 3's long name/model are what this row tests).
      [{ key: 'long', type: 'Main', role: 'knowledge', name: row3Name, model: model120 }],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-list-wrap-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 320);
      await openTeamPanel(page, wsId);
      await page.getByRole('button', { name: /^Agents you chat with/ }).click();
      const card = page.getByTestId(`team-card-${agents[0]!.id}`);
      await expect(card).toBeVisible();
      // The WHOLE unbreakable name AND the WHOLE 120-char model are present
      // as rendered text — neither is ellipsised.
      const cardText = await card.innerText();
      expect(cardText, 'US-5 AS-2 / Dataset C row 3: the whole unbreakable name, verbatim from the spec, is visible').toContain(row3Name);
      expect(cardText, 'US-5 AS-2 / Dataset C row 3: the whole 120-char model id is visible').toContain(model120);
      expect(cardText, 'US-5 AS-2: no ellipsis is added to the card text').not.toContain('…');
      const overflow = await card.evaluate((el) => ({
        scrollW: el.scrollWidth,
        clientW: el.clientWidth,
      }));
      expect(overflow.scrollW, 'US-5 AS-2: the card never scrolls sideways (scrollWidth equals clientWidth)').toBeLessThanOrEqual(overflow.clientW);
    } finally {
      await cleanup(wsId, agents);
    }
  });

  test('an open ⋯ menu is never wider than its card at 320 px (US-5 AS-3)', async ({ page }) => {
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [{ key: 'mia', type: 'Main', role: 'general', name: `Mia Finehands-Witherstone ${suffix}` }],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-menu-width-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 320);
      await openTeamPanel(page, wsId);
      await page.getByRole('button', { name: /^Agents you chat with/ }).click();
      const cardBox = await page.getByTestId(`team-card-${agents[0]!.id}`).boundingBox();
      expect(cardBox, 'PREREQUISITE: the card is rendered').not.toBeNull();
      await page.getByTestId(`team-card-actions-${agents[0]!.id}`).click();
      // The spec describes the ⋯ menu by its CONTENT — the actions layer that
      // holds "Edit <name>" (US-1: "the actions menu is open"). Select that
      // layer around the button, whatever widget renders it (kit popover
      // wrapper, role=menu, or role=dialog) — never a bare role guess.
      const menu = page
        .getByRole('button', { name: `Edit ${agents[0]!.name}`, exact: true })
        .locator('xpath=ancestor::*[@data-radix-popper-content-wrapper or @role="menu" or @role="dialog"][1]');
      await expect(menu).toBeVisible();
      const menuBox = await menu.boundingBox();
      expect(menuBox, 'PREREQUISITE: the menu is rendered').not.toBeNull();
      expect(
        menuBox!.width,
        'US-5 AS-3: the open menu is at most as wide as its card',
      ).toBeLessThanOrEqual(cardBox!.width);
    } finally {
      await cleanup(wsId, agents);
    }
  });

  test.describe('phone 390 px with touch (US-5 AS-4)', () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

    test('no sideways page scroll and every control is at least 44 × 44 px', async ({ page }) => {
      // RED on the base (static): the kit's coarse-pointer growth and the
      // card-button targets are part of this change; today's controls in the
      // narrow panel sit under 44 px and the wide grid forces page scroll.
      test.setTimeout(120_000);
      const suffix = Date.now().toString(36);
      const agents = await seedAgents(
        [
          { key: 'mia', type: 'Main', role: 'general' },
          { key: 'jim', type: 'Main', role: 'writer' },
        ],
        suffix,
      );
      let wsId: string | undefined;
      try {
        wsId = await seedWorkspace(`2063-phone-${suffix}`, agents.map((a) => a.id));
        await dockPanelAt(page, 390);
        await openTeamPanel(page, wsId);
        await page.getByRole('button', { name: /^Agents you chat with/ }).click();
        const pageScroll = await page.evaluate(() => ({
          scrollW: document.documentElement.scrollWidth,
          clientW: document.documentElement.clientWidth,
        }));
        expect(pageScroll.scrollW, 'US-5 AS-4: the document has no horizontal scroll on a phone').toBeLessThanOrEqual(pageScroll.clientW);
        const tooSmall = await page.getByTestId('workspace-team-tab').evaluate((panel) => {
          const small: string[] = [];
          for (const el of Array.from(panel.querySelectorAll('button, a, input, [role="button"]'))) {
            const box = el.getBoundingClientRect();
            if (box.width > 0 && box.height > 0 && (box.width < 44 || box.height < 44)) {
              small.push(`${el.tagName}:${el.textContent?.trim().slice(0, 20) ?? ''}:${Math.round(box.width)}x${Math.round(box.height)}`);
            }
          }
          return small;
        });
        expect(tooSmall, `US-5 AS-4: every control is at least 44×44 px on a coarse pointer; under: ${tooSmall.join(', ')}`).toEqual([]);
      } finally {
        await cleanup(wsId, agents);
      }
    });
  });
});

// R17 function-budget split (check-function-budget.sh measured the US-5
// describe callback at 283 > 240 lines): the second half of the SAME
// describe — the describe title, and therefore every Playwright test title,
// stays byte-identical; only the grouping changed. Its helpers and tests are
// moved here untouched.
test.describe('#2063 US-5 — the List layout at real panel widths', () => {
  // Dataset C rows 2 and 4 (FR-013, Machine-Verifiable Constraints): the
  // card columns follow the LIST'S OWN width — < 560 px → 1 column;
  // 560–899 px → 2; ≥ 900 px → 3 — never the window width. Each setup
  // measures the actual card grid and asserts the band the measured width
  // falls in, so the rule is locked at real boundary-straddling widths.
  function expectedColumns(containerWidth: number): 1 | 2 | 3 {
    return containerWidth < 560 ? 1 : containerWidth < 900 ? 2 : 3;
  }
  async function measureColumns(page: Page): Promise<{ containerW: number; distinctLefts: number }> {
    return page.getByTestId('workspace-team-tab').evaluate((tab) => {
      // Round 11 (T1): the bare [data-testid^="team-card-"] prefix also
      // matched the cards' INNER ids (team-card-kind-, -model-, -workspaces-,
      // -actions-) and inflated the distinct-left count (saw 3 / saw 6 in
      // the developer's e2e logs). The card element is the direct child of
      // the list item (TeamListView.tsx: li > Card), the inner ids live
      // deeper, so selecting at the list-item level returns cards only.
      const cards = Array.from(tab.querySelectorAll('li > [data-testid^="team-card-"]'));
      const grid = cards[0]?.closest('ul') ?? tab;
      const lefts = new Set(cards.map((c) => Math.round(c.getBoundingClientRect().left)));
      return { containerW: (grid as HTMLElement).clientWidth, distinctLefts: lefts.size };
    });
  }

  // Round 12: the requested panel width does NOT translate 1:1 into the
  // list container's width — padding and the scrollbar take their share
  // (the gate run measured a 546 px list for a 559 px panel). Round 14
  // (gate r12, lead 23:05Z item 1): the offset is not even fixed — the same
  // gate measured a 591 px list for a 560 px dock — so the single-probe
  // solve is replaced by a BISECTION on the dock width, one measured step
  // each, until the list really measures the target. A wider dock cannot
  // shrink the list, so the relation is monotone and bisection applies.
  // Round 14 (harness ta-r14): the match is EXACT (no ± 1) — with ± 1 the
  // target 560 was satisfied by a 559 px list, the wrong side of the
  // 559/560 boundary this row exists to straddle.
  async function openAtListWidth(page: Page, workspaceId: string, rowName: string, target: number): Promise<number> {
    await openTeamPanel(page, workspaceId);
    const trace: string[] = [];
    const measureAt = async (dock: number): Promise<number> => {
      // A dock step = set the override (the last init script wins), reload
      // so it applies, open the group, and wait for CARDS before reading
      // anything. The poll clicks only when the group is really closed
      // (round 15, R14-F2: the aria-expanded attribute when present,
      // otherwise the card-presence rule) — never a double-toggle. The
      // width read is guarded: the list cannot be wider than its own dock
      // (the r12 gate's 591 px reading); a violating read is re-measured
      // once before it is used.
      for (let attempt = 1; attempt <= 2; attempt += 1) {
        await dockPanelAt(page, dock);
        await page.reload();
        const group = page.getByRole('button', { name: /^Agents you chat with/ });
        await expect
          .poll(
            async () => {
              // Round 15 (CHECK r14 Sonnet R14-F2): never toggle an open
              // group closed. Click only when the group is really closed —
              // the component's aria-expanded when it exposes one (the fix
              // branch's ListGroup does), otherwise a tree without the
              // attribute gets the card-presence rule: click only while no
              // team-card- element exists.
              const expanded = await group.getAttribute('aria-expanded');
              const cards = await page.locator('li > [data-testid^="team-card-"]').count();
              if (expanded === null ? cards === 0 : expanded !== 'true') await group.click();
              return (await measureColumns(page)).distinctLefts;
            },
            {
              timeout: 15000,
              message: `PREREQUISITE (${rowName}): the group is expanded and its cards are laid out at dock ${dock} (url ${page.url()})`,
            },
          )
          .toBeGreaterThan(0);
        const width = (await measureColumns(page)).containerW;
        if (width <= dock) return width;
        trace.push(`dock ${dock} attempt ${attempt}: list ${width} px is wider than its dock, re-measuring`);
      }
      return (await measureColumns(page)).containerW;
    };
    let low = 320; // Dataset C row 1: the panel minimum
    let high = 1200;
    let found: number | null = null;
    for (let step = 0; step < 12 && found === null; step += 1) {
      const mid = Math.floor((low + high) / 2);
      const width = await measureAt(mid);
      trace.push(`dock ${mid} → list ${width}`);
      if (width === target) {
        found = width;
      } else if (width < target) {
        low = mid;
      } else {
        high = mid;
      }
    }
    expect(
      found,
      `W1-list (${rowName}): bisection reached a dock whose list measures exactly ${target} px — trace: ${trace.join('; ')}`,
    ).not.toBeNull();
    return found!;
  }

  test('columns: 559 px container = 1 column, from 560 px = 2 (Dataset C row 2, FR-013)', async ({ page }) => {
    // RED on the base (static): today's grid keys on WINDOW breakpoints
    // (sm:/xl: on the viewport) — on a 1440 window even a 559 px panel
    // renders 3 columns.
    test.setTimeout(180_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
        { key: 'ada', type: 'Main', role: 'analyst' },
        { key: 'ops', type: 'Subagent', role: 'itops' },
      ],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-cols-559-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      // Round 12: the two sides of the boundary are reached by SOLVED panel
      // widths (openAtListWidth asserts the list measures 559 / 560 ± 1);
      // the oracle — expectedColumns(measured width) — is unchanged.
      const narrow = await openAtListWidth(page, wsId, 'row 2 @ 559', 559);
      expect(narrow, `PREREQUISITE: the measured list width is below 560 (saw ${narrow})`).toBeLessThan(560);
      expect(
        (await measureColumns(page)).distinctLefts,
        `Dataset C row 2: a ${narrow} px container renders 1 column`,
      ).toBe(expectedColumns(narrow));
      const wide = await openAtListWidth(page, wsId, 'row 2 @ 560', 560);
      expect(wide, `PREREQUISITE: the measured list width is 560 or above (saw ${wide})`).toBeGreaterThanOrEqual(560);
      expect(wide, `PREREQUISITE: the measured list width is below 900 — inside the 2-column band (saw ${wide})`).toBeLessThan(900);
      expect(
        (await measureColumns(page)).distinctLefts,
        `Dataset C row 2: a ${wide} px container renders 2 columns`,
      ).toBe(expectedColumns(wide));
    } finally {
      await cleanup(wsId, agents);
    }
  });

  test('columns: 899/900 boundary — 2 columns below 900, 3 at 900 and above (Dataset C row 4, FR-013)', async ({ page }) => {
    // RED on the base (static): same window-breakpoint defect — the full
    // screen 1240 viewport must show 3 columns and a 700 px docked panel 2,
    // regardless of the 1440 window.
    test.setTimeout(180_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
        { key: 'ada', type: 'Main', role: 'analyst' },
        { key: 'ops', type: 'Subagent', role: 'itops' },
      ],
      suffix,
    );
    let wsId: string | undefined;
    // Round 12 (lead 21:53Z): on the old build this test measured a list
    // width of 0 three of three times while the list code is identical on
    // both builds — a timing race right after the panel/group open, not a
    // width defect. Round 14 (gate r12 snapshot): the r12 failure state had
    // the group COLLAPSED — the click was lost at the full-screen face and
    // the width-only poll passed on the empty container. Wait for CARDS:
    // the poll clicks only when the group is really closed (round 15,
    // R14-F2: the aria-expanded attribute when present, otherwise the
    // card-presence rule) — never a double-toggle — and counts only
    // laid-out cards.
    // The measurement that passes the poll is RETURNED and used for the width
    // and the column count alike (#1125: a second, later measurement saw 0
    // cards twice in CI after the first one had passed).
    let settled: { containerW: number; distinctLefts: number } = { containerW: 0, distinctLefts: 0 };
    const expandGroupAndWaitForCards = async () => {
      await expect
        .poll(
          async () => {
            // Round 15 (CHECK r14 Sonnet R14-F2): never toggle an open group
            // closed — the aria-expanded attribute when the component
            // exposes it, otherwise the card-presence rule (click only
            // while no team-card- element exists).
            const group = page.getByRole('button', { name: /^Agents you chat with/ });
            const expanded = await group.getAttribute('aria-expanded');
            const cards = await page.locator('li > [data-testid^="team-card-"]').count();
            if (expanded === null ? cards === 0 : expanded !== 'true') await group.click();
            settled = await measureColumns(page);
            return settled.distinctLefts;
          },
          { timeout: 15000, message: 'PREREQUISITE: the group is expanded and its cards are laid out' },
        )
        .toBeGreaterThan(0);
      return settled;
    };
    try {
      wsId = await seedWorkspace(`2063-cols-900-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 700);
      await openTeamPanel(page, wsId);
      await page.getByRole('button', { name: /^Agents you chat with/ }).click();
      const two = await expandGroupAndWaitForCards();
      expect(two.containerW, `PREREQUISITE: the measured list width is 560 or above (saw ${two.containerW})`).toBeGreaterThanOrEqual(560);
      expect(two.containerW, `PREREQUISITE: the measured list width is below 900 — inside the 2-column band (saw ${two.containerW})`).toBeLessThan(900);
      expect(
        two.distinctLefts,
        `Dataset C row 4: a ${two.containerW} px container renders 2 columns (saw ${two.distinctLefts})`,
      ).toBe(expectedColumns(two.containerW));
      // Full-screen face (standalone panel route) on a 1240 viewport: the
      // container reaches the ≥ 900 band → 3 columns.
      await page.setViewportSize({ width: 1240, height: 900 });
      await page.goto(`/#/panel/team?workspace=${wsId}`);
      await expect(page.getByTestId('workspace-team-tab')).toBeVisible();
      await page.getByRole('button', { name: /^Agents you chat with/ }).click();
      const three = await expandGroupAndWaitForCards();
      expect(three.containerW, `PREREQUISITE: the measured list width is 900 or above (saw ${three.containerW})`).toBeGreaterThanOrEqual(900);
      expect(
        three.distinctLefts,
        `Dataset C row 4: a ${three.containerW} px container renders 3 columns (saw ${three.distinctLefts})`,
      ).toBe(expectedColumns(three.containerW));
    } finally {
      await cleanup(wsId, agents);
    }
  });
});

// ══ US-7 — fade opacity and reduced motion in a real browser (item 12) ═══════

test.describe('#2063 US-7 — fade opacity and reduced motion (browser)', () => {
  test('with search "mi" the non-matching nodes sit in the 0.30–0.50 fade band (US-7 AS-2/3)', async ({ page }) => {
    // RED on the base (static): the shared search row does not exist yet
    // (US-3/4 deliver it), so there is no way to filter at all — and even
    // with a filter, no faded style exists on AgentNode today.
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
        { key: 'ops', type: 'Subagent', role: 'itops' },
      ],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-fade-${suffix}`, agents.map((a) => a.id));
      await seedDelegation(wsId, [{ from_agent: agents[0]!.id, to_agent: agents[2]!.id }]);
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 400);
      await openTeamPanel(page, wsId);
      await openGraphView(page);
      await page.getByRole('searchbox', { name: 'Search agents' }).fill('mi');
      // Round 11 (T3): a single immediate read caught the 150 ms fade
      // mid-transition (0.70 in the developer's run) and flaked. Settle
      // first — poll until the faded node's opacity reaches the band — then
      // assert the band from settled reads. The oracle (matching node 1,
      // faded band 0.30–0.50) is unchanged.
      const jimNode = page.getByTestId(`team-node-${agents[1]!.id}`);
      await expect
        .poll(async () => Number(await jimNode.evaluate((el) => getComputedStyle(el).opacity)), {
          timeout: 4000,
          message: 'US-7 AS-2/3: the non-matching node settles into the fade band within the fade duration',
        })
        .toBeLessThanOrEqual(0.5);
      const miaOpacity = await page.getByTestId(`team-node-${agents[0]!.id}`).evaluate((el) => getComputedStyle(el).opacity);
      const jimOpacity = await jimNode.evaluate((el) => getComputedStyle(el).opacity);
      expect(Number(miaOpacity), 'US-7 AS-3: the matching node keeps opacity 1').toBe(1);
      const jim = Number(jimOpacity);
      expect(jim, 'US-7: the faded node is at most 0.50 (wireframe 0.35)').toBeLessThanOrEqual(0.5);
      expect(jim, 'US-7: the faded node stays legible, at least 0.30').toBeGreaterThanOrEqual(0.3);
    } finally {
      await cleanup(wsId, agents);
    }
  });

  // The fade duration as CSS Transitions actually resolves it: the LAST
  // entry in the computed transition-property list whose name is `opacity`
  // or the catch-all `all` wins. Round 4 (lead 13:52Z): `transition: all
  // <d>` and shorthand lists animate the fade without ever naming opacity,
  // so a lookup that only matches "opacity" misses them.
  function fadeTransitionOf(node: Locator): Promise<{ property: string; matched: string | null; hasFade: boolean; duration: string }> {
    return node.evaluate((el) => {
      const style = getComputedStyle(el);
      const props = style.transitionProperty.split(',').map((p) => p.trim());
      const durations = style.transitionDuration.split(',').map((d) => d.trim());
      let index = -1;
      for (let i = 0; i < props.length; i += 1) {
        const name = props[i]!.toLowerCase();
        if (name === 'opacity' || name === 'all') index = i;
      }
      return {
        property: props.join(','),
        matched: index >= 0 ? props[index]!.toLowerCase() : null,
        hasFade: index >= 0,
        // Round 11 (T2): CSS repeats a SHORTER transition-duration list when
        // the property list is longer, so duration i is durations[i mod n] —
        // a direct durations[index] read returns '' (or the wrong entry)
        // whenever the list is shorter than the property list.
        duration: index >= 0 ? durations[index % durations.length] ?? '' : '',
      };
    });
  }

  test.describe('reduced motion (US-7 AS-12)', () => {
    test('under prefers-reduced-motion the fade change is instant (FR-025)', async ({ page }) => {
      // The repo's fixtures declare no `reducedMotion` context option, so the
      // setting is emulated at runtime (lead 12:55Z item 6).
      await page.emulateMedia({ reducedMotion: 'reduce' });
      test.setTimeout(120_000);
      const suffix = Date.now().toString(36);
      const agents = await seedAgents(
        [
          { key: 'mia', type: 'Main', role: 'general' },
          { key: 'jim', type: 'Main', role: 'writer' },
        ],
        suffix,
      );
      let wsId: string | undefined;
      try {
        wsId = await seedWorkspace(`2063-motion-${suffix}`, agents.map((a) => a.id));
        await page.setViewportSize({ width: 1440, height: 900 });
        await dockPanelAt(page, 400);
        await openTeamPanel(page, wsId);
        await openGraphView(page);
        await page.getByRole('searchbox', { name: 'Search agents' }).fill('mi');
        const node = page.getByTestId(`team-node-${agents[1]!.id}`);
        await expect(node).toBeVisible();
        const { property, matched, hasFade, duration } = await fadeTransitionOf(node);
        // FR-025 (round 4, lead 13:52Z): an instant change is a pass whether
        // or not opacity is named — no fade entry at all, `transition: none`
        // and 0s all pass; only a NON-ZERO fade fails.
        if (hasFade) {
          const seconds = Number.parseFloat(duration);
          expect(Number.isNaN(seconds), `PREREQUISITE: a readable fade duration (matched ${matched}; computed transition-property: ${property})`).toBe(false);
          expect(seconds, `US-7 AS-12: under prefers-reduced-motion the fade is instant (matched ${matched}, computed ${duration})`).toBe(0);
        }
      } finally {
        await cleanup(wsId, agents);
      }
    });
  });

  test('with motion allowed the fade animation lasts at most 150 ms (FR-025)', async ({ page }) => {
    // FR-025: "otherwise any animation MUST last at most 150 ms". No fade
    // entry at all is instant and also satisfies the cap; a fade entry —
    // named `opacity` or the catch-all `all` — longer than 0.15 s does not
    // (round 4, lead 13:52Z: `all <d>` and shorthand lists are caught too).
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
      ],
      suffix,
    );
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-motion-cap-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 400);
      await openTeamPanel(page, wsId);
      await openGraphView(page);
      await page.getByRole('searchbox', { name: 'Search agents' }).fill('mi');
      const node = page.getByTestId(`team-node-${agents[1]!.id}`);
      await expect(node).toBeVisible();
      const { property, matched, hasFade, duration } = await fadeTransitionOf(node);
      if (hasFade) {
        const seconds = Number.parseFloat(duration);
        expect(Number.isNaN(seconds), `PREREQUISITE: a readable fade duration (matched ${matched}; computed transition-property: ${property})`).toBe(false);
        expect(seconds, `FR-025: the fade animation lasts at most 150 ms (matched ${matched}, computed ${duration})`).toBeLessThanOrEqual(0.15);
      }
    } finally {
      await cleanup(wsId, agents);
    }
  });
});

// ══ US-9 — the real opening zoom, view and layout (items 11 and 12) ══════════

// Round 12 (lead 21:53Z): the rows are independent — each opens its own
// page and only reads the beforeAll-seeded workspace — so a failing row
// must not stop the rows after it from reporting (the gate run lost every
// row after the 320 px H10 row on the old build). The config keeps
// workers at 1 and fullyParallel false, so in-file order is unchanged.
// ── R17 function-budget split (check-function-budget.sh measured this
// describe's callback at 465 > 240 lines): the shared setup moved out of the
// describe callback into these named module helpers. The sibling describes
// below keep the ORIGINAL describe title byte-identical (every Playwright
// test title is unchanged) and seed once, in the original in-file order: the
// first part to run seeds, the last one cleans up.
const suffix = `r1-${Date.now().toString(36)}`;
let agents: SeededAgent[] = [];
let wsId: string | undefined;
const byKey = (key: string): string => {
  const found = agents.find((a) => a.key === key);
  expect(found, `PREREQUISITE: seeded agent ${key} exists`).toBeDefined();
  return found!.id;
};

let us9Seeded = false;
async function ensureUs9Seeded(): Promise<void> {
  if (us9Seeded) return;
  agents = await seedAgents(ROW1_AGENTS, suffix);
  wsId = await seedWorkspace(`2063-zoom-${suffix}`, agents.map((a) => a.id));
  await seedDelegation(
    wsId,
    ROW1_LINES.map(([from, to]) => ({ from_agent: byKey(from), to_agent: byKey(to) })),
  );
  us9Seeded = true;
}

async function cleanupUs9(): Promise<void> {
  await cleanup(wsId, agents);
}

// ── the data oracle: expected slots from the API reading order ───────────────

/**
 * THE DATA ORACLE — each member's expected slot, from data only (CA 21 Dec
 * 19:02Z; order rule: CA ruling 22 Dec 2026 00:13Z; layer rule: FR-035,
 * docs/internal/specs/team-list-2063-spec.md:964, and the Machine-Verifiable
 * "Layout wrap" at :364 — "every conversation-agent node's top edge is above
 * every worker node's top edge"). Restated in the test's own lines, for the
 * cases this fixture actually has:
 *   - the reading order starts from the team array of the GET /delegation
 *     response — the same response the screen renders — used as is: never
 *     re-sorted here, never taken from drawn positions, never a fixed name;
 *   - within each layer, depth first: delegators come before the agents they
 *     delegate to (CA ruling 22 Dec 2026 00:13Z). Depth is the hop count over
 *     the seeded lines, valid HERE because this fixture's line graph is a
 *     forest — every member has exactly one delegator (checked below) — so a
 *     hop count has exactly one answer;
 *   - within a depth, the team array order;
 *   - columns i % 2 inside each layer, the workers' rows continuing after
 *     the chats' rows (FR-035's layer order at the widened two-column panel).
 * The layers come from the seed's own types (ROW1_AGENTS: Main = members you
 * chat with, Subagent = workers).
 */
async function expectedTwoColumnSlots(): Promise<Map<string, { row: number; col: number }>> {
  const ctx = await newAdminApiContext();
  try {
    const res = await ctx.get(`/api/v1/workspaces/${wsId!}/delegation`);
    expect(res.ok(), `PREREQUISITE: get delegation: HTTP ${res.status()}: ${await res.text()}`).toBe(true);
    const wire = (await res.json()) as {
      team?: string[];
      edges?: { from_agent: string; to_agent: string }[];
    };
    const team = wire.team ?? []; // the starting order, used as is
    expect(
      team.length,
      `PREREQUISITE: the delegation response carries the team order (${team.length} ids for ${agents.length} seeded agents)`,
    ).toBe(agents.length);
    const delegatorOf = new Map<string, string>();
    for (const e of wire.edges ?? []) {
      if (e.from_agent === e.to_agent) continue;
      expect(
        delegatorOf.has(e.to_agent),
        `PREREQUISITE: this fixture's lines form a forest — ${e.to_agent} is under two delegators`,
      ).toBe(false);
      delegatorOf.set(e.to_agent, e.from_agent);
    }
    // hop-count depth, bounded by the team size; the walk must end at a root
    // (one delegator per member plus this root check exclude a cycle)
    const depthOf = new Map<string, number>();
    for (const id of team) {
      let depth = 0;
      let cur: string = id;
      while (depth < team.length && delegatorOf.has(cur)) {
        cur = delegatorOf.get(cur)!;
        depth += 1;
      }
      expect(
        delegatorOf.has(cur),
        `PREREQUISITE: this fixture's lines form a forest — ${id} sits on a delegation cycle`,
      ).toBe(false);
      depthOf.set(id, depth);
    }
    // CA ruling 22 Dec 2026 00:13Z: depth first, then the team array order
    const ordered = team
      .map((id, index) => ({ id, index, depth: depthOf.get(id)! }))
      .sort((a, b) => a.depth - b.depth || a.index - b.index)
      .map(({ id }) => id);
    // FR-035 (team-list-2063-spec.md:964): conversation agents in rows above workers
    const isWorkerType = (t: string): boolean => t === 'Subagent' || t === 'subagent_3p';
    const typeOfId = new Map(agents.map((a) => [a.id, a.type]));
    const chats = ordered.filter((id) => !isWorkerType(typeOfId.get(id)!));
    const workers = ordered.filter((id) => isWorkerType(typeOfId.get(id)!));
    const slotOfId = new Map<string, { row: number; col: number }>();
    chats.forEach((id, i) => slotOfId.set(id, { row: Math.floor(i / 2), col: i % 2 }));
    workers.forEach((id, i) =>
      slotOfId.set(id, { row: Math.ceil(chats.length / 2) + Math.floor(i / 2), col: i % 2 }),
    );
    const keyOfId = new Map(agents.map((a) => [a.id, a.key]));
    return new Map([...slotOfId].map(([id, slot]) => [keyOfId.get(id)!, slot]));
  } finally {
    await ctx.dispose();
  }
}

// CA 21 Dec 19:02Z: the two-column oracle reads the ACTUAL reading order the
// graph used, and every node — ada like every other — is checked at its own
// slot; no agent name may sit in a positional assertion, because the gateway
// sorts the team by agent id (fresh random UUIDs) and the layout sends index
// i to column i % 2, so which agent lands in the second column varies run to
// run. Everything is derived from the arranged picture itself, zoom-free:
// rows are the y clusters of the NON-dragged nodes (row r holds layout slots
// 2r and 2r+1); with N even exactly one slot is free — the dragged node's;
// the column boundary is the midpoint of the largest x gap inside the full
// rows (column 1 sits at 272 model px — 217.6 on screen at the 80 percent
// zoom floor, ~299 at 110 percent — so a FIXED boundary cannot work). Each
// full-row node is
// checked inside its row against the two bands (one node per column), and
// the dragged row's remaining node at whichever side of the boundary its
// measured x puts it. Those remain SHAPE checks; WHICH agent belongs in
// which column is the identity oracle at the end of this helper — its
// expectation comes from expectedTwoColumnSlots() (the API reading order),
// never from this geometry.
function expectReadingOrderTwoColumns(
  after: Map<string, { dx: number; dy: number }>,
  draggedKey: string,
  expected: ReadonlyMap<string, { row: number; col: number }>,
): void {
  const nodes = [...after.entries()]
    .filter(([key]) => key !== draggedKey)
    .map(([key, box]) => ({ key, dx: box.dx, dy: box.dy }));
  const total = after.size;
  const rows: { dy: number; nodes: { key: string; dx: number; dy: number }[] }[] = [];
  for (const node of [...nodes].sort((a, b) => a.dy - b.dy)) {
    const row = rows.find((r) => Math.abs(r.dy - node.dy) <= 3);
    if (row) row.nodes.push(node);
    else rows.push({ dy: node.dy, nodes: [node] });
  }
  for (const row of rows) row.nodes.sort((a, b) => a.dx - b.dx);
  const sizes = rows.map((r) => r.nodes.length).join(',');
  expect(
    rows.every((r) => r.nodes.length <= 2),
    `US-9 resize: a row holds more nodes than the two columns (row sizes ${sizes})`,
  ).toBe(true);
  expect(
    rows.length,
    `US-9 resize: the rows were not arranged for two columns (row sizes ${sizes}; ${total} nodes must fit in at most ${Math.ceil(total / 2)} rows)`,
  ).toBeLessThanOrEqual(Math.ceil(total / 2));
  const singles = rows.filter((r) => r.nodes.length === 1);
  expect(
    singles.length,
    `US-9 resize: exactly one layout slot must be free — the dragged node's (saw ${singles.length} single-node row(s) of sizes ${sizes})`,
  ).toBe(1);
  // column boundary from the full rows' own x values (zoom-free)
  const fullXs = rows.flatMap((r) => (r.nodes.length === 2 ? r.nodes.map((n) => n.dx) : [])).sort((a, b) => a - b);
  let splitAt = 1;
  let widestGap = -1;
  for (let j = 1; j < fullXs.length; j++) {
    const gap = fullXs[j]! - fullXs[j - 1]!;
    if (gap > widestGap) {
      widestGap = gap;
      splitAt = j;
    }
  }
  expect(
    widestGap,
    `US-9 resize: the two column bands must be far apart (largest in-row x gap ${widestGap.toFixed(1)} px)`,
  ).toBeGreaterThan(60);
  const boundary = (fullXs[splitAt - 1]! + fullXs[splitAt]!) / 2;
  for (let r = 0; r < rows.length; r++) {
    const row = rows[r]!;
    if (row.nodes.length === 2) {
      expect(
        row.nodes[0]!.dx < boundary && row.nodes[1]!.dx > boundary,
        `US-9 resize: row ${r} spans the boundary ${boundary.toFixed(1)} as ${row.nodes[0]!.key}@${row.nodes[0]!.dx.toFixed(1)}, ${row.nodes[1]!.key}@${row.nodes[1]!.dx.toFixed(1)} — not one node per column`,
      ).toBe(true);
      expect(
        row.nodes[0]!.dx,
        `US-9 resize: ${row.nodes[0]!.key} sits at row ${r} slot ${2 * r} (column 0) but only ${boundary - row.nodes[0]!.dx > 0 ? boundary - row.nodes[0]!.dx : row.nodes[0]!.dx - boundary} px from the boundary`,
      ).toBeLessThan(boundary - 20);
      expect(
        row.nodes[1]!.dx,
        `US-9 resize: ${row.nodes[1]!.key} sits at row ${r} slot ${2 * r + 1} (column 1) but only ${row.nodes[1]!.dx - boundary} px from the boundary`,
      ).toBeGreaterThan(boundary + 20);
    } else {
      const node = row.nodes[0]!;
      expect(
        Math.abs(node.dx - boundary),
        `US-9 resize: ${node.key} sits at row ${r} (the dragged node's row) between the two column bands (dx ${node.dx.toFixed(1)}, boundary ${boundary.toFixed(1)})`,
      ).toBeGreaterThan(20);
    }
  }
  // THE IDENTITY ORACLE (checker BLOCK on c6f4848d06; CA 21 Dec 19:02Z):
  // the shape checks above cannot see two agents trading columns — a swap
  // leaves every row cluster, band and boundary exactly where it was. Each
  // non-dragged agent BY KEY must therefore sit at the slot the DATA gives
  // it. `expected` is derived only from the delegation response the screen
  // itself renders (team order → depth order → chat/worker layers → index
  // i % 2); the observed row/column here are the mapping of the geometry
  // above (dy cluster index, boundary band) — the observation side only.
  for (const [key, box] of after.entries()) {
    if (key === draggedKey) continue; // the dragged node keeps the dropped position — asserted by the caller
    const want = expected.get(key);
    expect(
      want,
      `US-9 resize: ${key} rendered but the API reading order has no slot for it`,
    ).toBeDefined();
    const obsRow = rows.findIndex((r) => r.nodes.some((n) => n.key === key));
    const obsCol = box.dx < boundary ? 0 : 1;
    expect(
      [obsRow, obsCol],
      `US-9 resize: ${key} sits at observed row ${obsRow} column ${obsCol} but the API reading order (GET /delegation, i % 2) puts it at row ${want!.row} column ${want!.col}`,
    ).toEqual([want!.row, want!.col]);
  }
}

test.describe('#2063 US-9 — opening zoom, view and layout (#2061)', () => {
  test.beforeAll(async () => {
    await ensureUs9Seeded();
  });

  test('a wide team opens at 80 % or more in a 400 px docked panel (US-9 AS-1)', async ({ page }) => {
    // RED on the base (static): teamFitViewOptions = { padding: 0.25,
    // maxZoom: 1.1 } with NO minZoom, so the ten-node picture fits at about
    // 30 % — the #2061 bug this floor fixes.
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    const percent = await readZoomPercent(page);
    expect(percent, 'US-9 AS-1: the Graph opens at 80 % or more in a docked panel (SC-006: 0.80–1.10)').toBeGreaterThanOrEqual(80);
    expect(percent, 'SC-006: the opening zoom stays at most 110 %').toBeLessThanOrEqual(110);
  });

  // Round 6 (CA 17:08Z pin, lead 17:17Z item 1): the FIRST node is the
  // top-most node of the layout (ties broken left) — not the old
  // smallest-x+y pick. V-H10-ten-geometry.json measured today's build with
  // four conversation nodes wholly ABOVE the canvas frame (frame y 257.8,
  // first node top −214.8, first_node_whole false), so an x+y pick could
  // select a lower node that happens to fit and false-pass; a top-most pick
  // cannot — if the top of the graph is cut, the top-most node is outside.
  async function expectOpeningAtTopLeft(page: Page): Promise<void> {
    const frame = await canvasRect(page);
    const boxes = await Promise.all(
      agents.map((a) => page.getByTestId(`team-node-${a.id}`).boundingBox()),
    );
    expect(boxes.every((b) => b !== null), 'PREREQUISITE: every member node is rendered').toBe(true);
    const picked = boxes.map((b, i) => ({ b: b!, i }));
    // Round 7 (CHECK-gpt F3): the round-4 smallest-(x+y) pick is KEPT — the
    // top-most pick alone misses a left-shifted node whose y fits the frame.
    // Both picks must be whole inside the frame.
    const topLeftXY = [...picked].sort((p, q) => p.b.x + p.b.y - (q.b.x + q.b.y))[0]!;
    expect(
      inside(frame, topLeftXY.b),
      `US-9 AS-3: the smallest-(x+y) node (${agents[topLeftXY.i]!.key}) is whole inside the canvas frame`,
    ).toBe(true);
    const first = [...picked].sort((p, q) => p.b.y - q.b.y || p.b.x - q.b.x)[0]!;
    expect(
      inside(frame, first.b),
      `US-9 AS-3: the first node (${agents[first.i]!.key}) is whole inside the canvas frame (node y ${first.b.y.toFixed(1)}..${(first.b.y + first.b.height).toFixed(1)} vs frame y ${frame.y.toFixed(1)}..${(frame.y + frame.height).toFixed(1)})`,
    ).toBe(true);
    // The same evidence counted four nodes sitting wholly above the frame;
    // an opening that truly starts at the top-left leaves none.
    const whollyAbove = boxes.filter((b) => b !== null && b.y + b.height <= frame.y).length;
    expect(whollyAbove, `US-9 AS-3: no node may sit wholly above the canvas frame (saw ${whollyAbove})`).toBe(0);
  }

  test('the opening view starts at the top-left, first node whole (US-9 AS-3)', async ({ page }) => {
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    await expectOpeningAtTopLeft(page);
  });

  test('the opening view starts at the top-left in a 320 px docked panel too (US-9 AS-3)', async ({ page }) => {
    // Round 6 (lead 17:17Z item 1): the same first-node-whole rule at the
    // panel minimum (Dataset C row 1: PANEL_MIN_PX = 320).
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 320);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    await expectOpeningAtTopLeft(page);
  });

  test('dragging the canvas reaches the nodes below the view; the mini-map shows (US-9 AS-4)', async ({ page }) => {
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    // The delegation lines land asynchronously and re-arrange the rows when
    // they do (spec line 334 runs on the loaded model); measure only once
    // the seeded six are drawn and the zoom control reads steady.
    await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
    const frame = await canvasRect(page);
    const before = await page.getByTestId(`team-node-${byKey('zed')}`).boundingBox();
    expect(before, 'PREREQUISITE: the last node is rendered').not.toBeNull();
    // Dataset E row 1's premise: the wrapped 400 px picture is TALLER than
    // the panel, so the last worker starts BELOW the view; the drag distance
    // is computed from that gap (+ margin), not a fixed guess (lead 12:55Z
    // item 8b).
    const belowBy = before!.y + before!.height - (frame.y + frame.height);
    expect(
      belowBy,
      `PREREQUISITE: ${byKey('zed')} starts below the view by ${Math.round(belowBy)} px`,
    ).toBeGreaterThan(0);
    const dragUp = Math.ceil(belowBy) + 40;
    // The drag must grab the canvas, not a node: hit-test the start point.
    // Under the Mac layout the one-column picture leaves the pane clear to
    // the right of the nodes (220 px wide at the 80 percent floor ≈ 176 px
    // on screen), so the frame centre falls back to that strip when a node
    // sits under it.
    const startCandidates = [
      { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 },
      { x: frame.x + frame.width - 30, y: frame.y + frame.height / 2 },
    ];
    let start: { x: number; y: number } | null = null;
    for (const point of startCandidates) {
      const onPane = await page.evaluate(
        ({ x, y }) => {
          const el = document.elementFromPoint(x, y);
          return el !== null && el.closest('.react-flow__pane') !== null && el.closest('.react-flow__node') === null;
        },
        point,
      );
      if (onPane) {
        start = point;
        break;
      }
    }
    expect(start, 'PREREQUISITE: an empty-canvas drag start point exists').not.toBeNull();
    const startX = start!.x;
    const startY = start!.y;
    await page.mouse.move(startX, startY);
    await page.mouse.down();
    await page.mouse.move(startX, startY - dragUp, { steps: 12 });
    await page.mouse.up();
    const after = await page.getByTestId(`team-node-${byKey('zed')}`).boundingBox();
    expect(after, 'PREREQUISITE: the node is still rendered after the drag').not.toBeNull();
    expect(
      inside(frame, after!),
      'US-9 AS-4: a node that was below the view is inside it after dragging up',
    ).toBe(true);
    await expect(
      page.locator('.react-flow__minimap'),
      'US-9 AS-4: the mini-map is shown while part of the picture is off-view',
    ).toBeVisible();
  });

  test('Fit shows the whole graph, below 80 % when it must (US-9 AS-5)', async ({ page }) => {
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    await page.getByTestId('zoomable-view-percent').click();
    await page.getByTestId('zoomable-view-menu-fit').click();
    const frame = await canvasRect(page);
    for (const agent of agents) {
      const box = await page.getByTestId(`team-node-${agent.id}`).boundingBox();
      expect(box, `PREREQUISITE: node ${agent.key} is rendered`).not.toBeNull();
      expect(inside(frame, box!), `US-9 AS-5: ${agent.key} is inside the view after Fit`).toBe(true);
    }
    const percent = await readZoomPercent(page);
    expect(percent, 'US-9 AS-5: Fit may read below 80 % and never sits above the ceiling').toBeLessThanOrEqual(110);
  });

  test('a 390 px phone opens the wide team at 80 % or more (US-9 AS-6, Dataset E row 3)', async ({ page }) => {
    // RED on the base (static): today's opening zoom on a phone is about 21 %
    // (#2061's own number).
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 390, height: 844 });
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    const percent = await readZoomPercent(page);
    expect(percent, 'US-9 AS-6: on a phone the Graph opens at 80 % or more').toBeGreaterThanOrEqual(80);
  });

  test('the hint line wraps at the 320 px panel, nothing cut off (US-9 AS-7, Dataset E row 5)', async ({ page }) => {
    // RED on the base (static): the hint line renders with `truncate`
    // (TeamGraphView toolbar), so at 320 px it ellipsises — scrollWidth grows
    // beyond clientWidth instead of wrapping.
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 320);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    const hint = page.getByText('Drag the gold dot to delegate', { exact: false });
    await expect(hint).toBeVisible();
    const measured = await hint.evaluate((el) => ({
      scrollW: el.scrollWidth,
      clientW: el.clientWidth,
      text: el.textContent ?? '',
    }));
    expect(measured.scrollW, 'US-9 AS-7: the hint line wraps — its scroll width equals its client width').toBeLessThanOrEqual(measured.clientW);
    expect(measured.text.length, 'PREREQUISITE: the hint line carries its full text').toBeGreaterThan(0);
  });

  test('a wide team is arranged in rows that fit the panel; chats above workers (US-9 AS-9, Dataset E row 7)', async ({ page }) => {
    // RED on the base (static): layoutTeamGraph has no notion of the panel
    // width (dagre TB, 220 px nodes, nodesep 64), so the ten-node picture is
    // wider than the 400 px panel at 80 % and needs sideways dragging.
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400);
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    const frame = await canvasRect(page);
    const boxes = new Map<string, { x: number; y: number; width: number; height: number }>();
    for (const agent of agents) {
      const box = await page.getByTestId(`team-node-${agent.id}`).boundingBox();
      expect(box, `PREREQUISITE: node ${agent.key} is rendered`).not.toBeNull();
      boxes.set(agent.key, box!);
    }
    // The union of the node boxes fits the canvas width — no sideways drag.
    const left = Math.min(...Array.from(boxes.values(), (b) => b.x));
    const right = Math.max(...Array.from(boxes.values(), (b) => b.x + b.width));
    expect(
      right - left,
      `US-9 AS-9: the picture (${Math.round(right - left)} px) is at most the canvas width (${Math.round(frame.width)} px)`,
    ).toBeLessThanOrEqual(frame.width + 1.5);
    // US-9 AS-9 / FR-035: EVERY conversation top STRICTLY above every worker
    // top — a worker sharing the last conversation row is a wrap failure
    // (CHECK round 2: `<=` let a same-row mix survive); the Verifier
    // (implicit node) rides with the conversation rows and is not compared.
    const chatTop = Math.max(...['mia', 'jim', 'ada', 'noah', 'liv', 'sam'].map((k) => boxes.get(k)!.y));
    const workerTop = Math.min(...['ops', 'scout', 'rex', 'zed'].map((k) => boxes.get(k)!.y));
    expect(
      chatTop,
      `US-9 AS-9: every conversation top (${chatTop}) stays strictly above every worker top (${workerTop})`,
    ).toBeLessThan(workerTop);
    // US-9 AS-9: "every delegation line still joins the same two agents".
    // This is a NON-default workspace, so Omnipus's self-edge is not here
    // (it is a default-workspace-only node) — the DOM must carry exactly the
    // SIX seeded lines. React Flow stamps each edge element with `data-id`
    // and the model names edges `<from>-><to>` (teamEdgeId), so the PAIRS
    // themselves are compared, not just a count (CHECK round 2).
    const edgeIds = await page.locator('.react-flow__edge').evaluateAll((edges) =>
      edges.map((edge) => edge.getAttribute('data-id') ?? ''),
    );
    const expectedPairs = ROW1_LINES.map(([from, to]) => `${byKey(from)}->${byKey(to)}`).sort();
    expect(
      [...edgeIds].sort(),
      `US-9 AS-9: the canvas carries exactly the six seeded delegation lines (saw: ${edgeIds.join(', ')})`,
    ).toEqual(expectedPairs);
  });
});

// R17 function-budget split: the AS-2 row continues under the SAME describe
// title (byte-identical Playwright titles); seeding is shared via
// ensureUs9Seeded.
test.describe('#2063 US-9 — opening zoom, view and layout (#2061)', () => {
  test.beforeAll(async () => {
    await ensureUs9Seeded();
  });

  test('a small team in a 1200 px full-screen panel opens fitted, at most 110 % (US-9 AS-2, Dataset E row 2)', async ({ page }) => {
    // The standalone panel route (/#/panel/team?workspace=…) renders the
    // panel over the whole window — the full-screen face of the same panel.
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1200, height: 800 });
    const smallSuffix = `r2-${Date.now().toString(36)}`;
    const smallAgents = await seedAgents(
      [
        { key: 'mia', type: 'Main', role: 'general' },
        { key: 'jim', type: 'Main', role: 'writer' },
      ],
      smallSuffix,
    );
    let smallWs: string | undefined;
    try {
      smallWs = await seedWorkspace(`2063-small-${smallSuffix}`, smallAgents.map((a) => a.id));
      await page.goto(`/#/panel/team?workspace=${smallWs}`);
      await expect(page.getByTestId('workspace-team-tab')).toBeVisible();
      await openGraphView(page);
      const frame = await canvasRect(page);
      for (const agent of smallAgents) {
        const box = await page.getByTestId(`team-node-${agent.id}`).boundingBox();
        expect(box, `PREREQUISITE: node ${agent.key} is rendered`).not.toBeNull();
        expect(inside(frame, box!), `US-9 AS-2: ${agent.key} is inside the view`).toBe(true);
      }
      const percent = await readZoomPercent(page);
      expect(percent, 'US-9 AS-2: a small team opens fitted, at most 110 %').toBeLessThanOrEqual(110);
    } finally {
      await cleanup(smallWs, smallAgents);
    }
  });
});

// ── Round 8 — mini-map vs zoom control, the SPEC-VALUE oracle ───────────
// The CA supplied the numbers the round-7 rows had to learn from their own
// rendering (CHECK-gpt F2a/F2b): commit 019da0a5b4 adds FR-032a and
// Dataset E rows 6-8. They come from the spec, so copying them is correct
// and nothing comes from product code:
//   width = min(200 px, room); room = canvas width − the zoom control's
//   right edge − 8 px gap − the zoom control's own left inset (the same
//   margin on the right); drawn only when that width is ≥ 132 px.
// The learned cap/gap/minimum logic of round 7 is REMOVED — a spec number
// is a strictly stronger oracle than anything sampled from the drawing.
//   F1 stays closed: presence is read with count() and asserted with
//   toHaveCount(0)/toBeVisible; no catch anywhere.
//   W1: one init script per page; after every resize the measured canvas
//   width is asserted — equal to the width computed for the row (± 1)
//   where a width was computed, within the probe's bound otherwise.
const PANEL_MIN = 320; // Dataset C row 1: the panel minimum (spec, not code)
interface Box { x: number; y: number; width: number; height: number }
interface MiniMapSample { where: string; canvas: Box; pill: Box; minimap: Box }

async function installDockOverride(page: Page): Promise<void> {
  // W1: ONE init script per page — later probes only write the width into
  // sessionStorage, they never install another script (whose evaluation
  // order Playwright does not define across scripts).
  await page.addInitScript(() => {
    const original = Storage.prototype.getItem;
    Storage.prototype.getItem = function (this: Storage, key: string) {
      if (typeof key === 'string' && key.startsWith('panel-width:')) {
        const w = sessionStorage.getItem('dock-width');
        if (w !== null) return w;
      }
      return original.call(this, key);
    };
  });
  await openTeamPanel(page, wsId!); // first boot gives sessionStorage an origin
}

async function openAtDock(page: Page, dock: number): Promise<void> {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate((w) => sessionStorage.setItem('dock-width', String(w)), dock);
  await page.reload();
  await openTeamPanel(page, wsId!);
  await openGraphView(page);
}

async function openPhoneLayout(page: Page): Promise<void> {
  // Dataset C row 5: at a 390x844 phone the panel takes the full row.
  // Callers must have booted the app origin first so this sessionStorage
  // access cannot hit an opaque-origin SecurityError (CHECK r7 warning).
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => sessionStorage.removeItem('dock-width'));
  await page.reload();
  await openTeamPanel(page, wsId!);
  await openGraphView(page);
}

// FR-032a: room = canvas width − the zoom control's right edge − 8 px gap
// − the zoom control's own left inset; all lengths CSS px on the page,
// the pill measured relative to the canvas it lives in.
function roomOf(canvas: Box, pill: Box): number {
  return canvas.width - (pill.x + pill.width - canvas.x) - 8 - (pill.x - canvas.x);
}

async function measureRoom(page: Page, where: string, probeWidth: number): Promise<{ canvas: Box; pill: Box; room: number }> {
  const canvas = await canvasRect(page);
  expect(
    canvas.width,
    `PREREQUISITE (${where}): the measured canvas (${Math.round(canvas.width)} px) fits the probe width (${probeWidth} px)`,
  ).toBeLessThanOrEqual(probeWidth);
  const pill = await page.getByTestId('zoomable-view-percent').boundingBox();
  expect(pill, `PREREQUISITE (${where}): the zoom control box is measured`).not.toBeNull();
  return { canvas, pill: pill!, room: roomOf(canvas, pill!) };
}

// Solve the panel width for a target room from a measured probe, then
// re-measure and assert the canvas equals the computed width (W1). If the
// solved width falls below the panel minimum, clamp to the minimum: the
// row is observable only if the narrower layout's own zoom-control
// geometry still lands the room on target — otherwise it is declared
// OPEN for the CA with the measured numbers, never invented.
async function openAtRoom(page: Page, rowName: string, target: number): Promise<{ canvas: Box; pill: Box; room: number; where: string; dock: number }> {
  await openAtDock(page, 520);
  const probe = await measureRoom(page, `${rowName} probe (docked 520)`, 520);
  const dock = Math.round(520 + (target - probe.room));
  const computedCanvas = probe.canvas.width + (target - probe.room);
  if (dock < PANEL_MIN) {
    await openAtDock(page, PANEL_MIN);
    const row = await measureRoom(page, `${rowName} (clamped to the ${PANEL_MIN} px panel minimum)`, PANEL_MIN);
    if (Math.abs(row.room - target) > 1) {
      expect(
        false,
        `OPEN for the CA (${rowName}): no supported layout reaches room = ${target} px — the solved panel width (${dock} px) is below the ${PANEL_MIN} px panel minimum, and the clamped minimum measures room ${row.room.toFixed(1)} px`,
      ).toBe(true);
    }
    return { canvas: row.canvas, pill: row.pill, room: row.room, where: `docked ${PANEL_MIN} (panel minimum, clamped)`, dock: PANEL_MIN };
  }
  await openAtDock(page, dock);
  const row = await measureRoom(page, `${rowName} (docked ${dock})`, dock);
  expect(
    Math.abs(row.canvas.width - computedCanvas),
    `W1 (${rowName}): the measured canvas equals the computed width ± 1 px (measured ${row.canvas.width.toFixed(1)}, computed ${computedCanvas.toFixed(1)})`,
  ).toBeLessThanOrEqual(1);
  return { canvas: row.canvas, pill: row.pill, room: row.room, where: `docked ${dock}`, dock };
}

// One probe: assert the measured canvas width (W1), then read presence
// without swallowing anything (F1) and measure the three boxes when shown.
async function probeAt(page: Page, where: string, probeWidth: number): Promise<{ hidden: boolean; sample: MiniMapSample | null }> {
  const canvas = await canvasRect(page);
  expect(
    canvas.width,
    `PREREQUISITE (${where}): the measured canvas (${Math.round(canvas.width)} px) fits the probe width (${probeWidth} px)`,
  ).toBeLessThanOrEqual(probeWidth);
  const minimap = page.locator('.react-flow__minimap');
  const count = await minimap.count();
  if (count === 0) {
    await expect(minimap, `PREREQUISITE (${where}): the mini-map is absent`).toHaveCount(0);
    return { hidden: true, sample: null };
  }
  await expect(minimap, `PREREQUISITE (${where}): the mini-map is visible`).toBeVisible();
  const mm = await minimap.boundingBox();
  const pill = await page.getByTestId('zoomable-view-percent').boundingBox();
  expect(mm, `PREREQUISITE (${where}): the mini-map box is measured`).not.toBeNull();
  expect(pill, `PREREQUISITE (${where}): the zoom control box is measured`).not.toBeNull();
  const sample: MiniMapSample = { where, canvas, pill: pill!, minimap: mm! };
  // Shown ⇒ clear of the zoom control, its centre is reachable, and the
  // mini-map sits inside the canvas — live checks at the probe's layout.
  const overlap =
    sample.minimap.x < sample.pill.x + sample.pill.width &&
    sample.pill.x < sample.minimap.x + sample.minimap.width &&
    sample.minimap.y < sample.pill.y + sample.pill.height &&
    sample.pill.y < sample.minimap.y + sample.minimap.height;
  expect(overlap, `FR-032a (${where}): the mini-map and the zoom control must not overlap`).toBe(false);
  const centreHit = await page.evaluate(
    ({ x, y }) => {
      const el = document.elementFromPoint(x, y);
      const pillEl = document.querySelector('[data-testid="zoomable-view-percent"]');
      return el !== null && pillEl !== null && (el === pillEl || pillEl.contains(el));
    },
    { x: sample.pill.x + sample.pill.width / 2, y: sample.pill.y + sample.pill.height / 2 },
  );
  expect(
    centreHit,
    `FR-032a (${where}): elementFromPoint at the zoom control's centre must hit it (on today's build it hits the mini-map svg — V-H10-ten-geometry.json zoom_center_hit)`,
  ).toBe(true);
  expect(inside(sample.canvas, sample.minimap), `FR-032a (${where}): the drawn mini-map sits inside the canvas`).toBe(true);
  // Round 10 (CHECK r8 F4): FR-032a — "its height keeps today's 3:4
  // shape". The width rows alone would accept a 1 px strip of the right
  // width, so the height is asserted against the drawn width itself,
  // live from the page (tolerance 1 CSS px, lead round-10 brief). Every
  // drawn row goes through this shown branch, so the shape holds at the
  // cap row, row 6 and row 8 alike.
  expect(
    Math.abs(sample.minimap.height - sample.minimap.width * 0.75),
    `FR-032a (${where}): the drawn mini-map keeps its 3:4 shape — height ${sample.minimap.height.toFixed(1)} vs width × 3/4 = ${(sample.minimap.width * 0.75).toFixed(1)} (within 1 px)`,
  ).toBeLessThanOrEqual(1);
  return { hidden: false, sample };
}

// R17 function-budget split: the FR-032a / Dataset E rows 6-8 block continues
// under the SAME describe title (byte-identical Playwright titles); the
// spec-value helpers above moved to module scope unchanged, and this last
// part cleans the shared seed up.
test.describe('#2063 US-9 — opening zoom, view and layout (#2061)', () => {
  test.beforeAll(async () => {
    await ensureUs9Seeded();
  });

  test('FR-032a cap: when the room exceeds 200 px the mini-map is drawn exactly 200 px wide', async ({ page }) => {
    test.setTimeout(180_000);
    await installDockOverride(page);
    // Re-aim for the Mac layout (founder Q6 A): the room must exceed the cap
    // AND the picture must exceed the frame (D18 gate), or the mini-map is
    // correctly not drawn. At 520 px the Mac rows fit in two columns inside
    // the panel, so the row docks at 460 px instead: still ONE column (the
    // two-column step is 472 px), an eleven-row picture taller than the
    // panel, and a room of roughly 300 px — above the 200 px cap.
    await openAtDock(page, 460);
    await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
    const wide = await measureRoom(page, 'wide row (docked 460)', 460);
    expect(wide.room, `PREREQUISITE: the room exceeds the 200 px cap (measured ${wide.room.toFixed(1)} px)`).toBeGreaterThan(200);
    const { hidden, sample } = await probeAt(page, 'wide row (docked 460)', 460);
    expect(hidden, 'FR-032a: the mini-map is drawn when the room exceeds the cap').toBe(false);
    expect(
      Math.abs(sample!.minimap.width - 200),
      `FR-032a: the drawn width is the 200 px cap ± 1 px (measured ${sample!.minimap.width.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
  });

  test('Dataset E row 6: at room 160 px the mini-map is drawn 160 px wide, clear of the zoom control (FR-032a)', async ({ page }) => {
    test.setTimeout(180_000);
    await installDockOverride(page);
    const row = await openAtRoom(page, 'row 6', 160);
    expect(
      Math.abs(row.room - 160),
      `Dataset E row 6 (${row.where}): room is 160 ± 1 px (measured ${row.room.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
    const { hidden, sample } = await probeAt(page, `row 6, ${row.where}`, row.dock);
    expect(hidden, `Dataset E row 6 (${row.where}): the mini-map is drawn at the 160 px room`).toBe(false);
    expect(
      Math.abs(sample!.minimap.width - 160),
      `Dataset E row 6 (${row.where}): the drawn width is 160 ± 1 px — this is what catches a fixed-size mini-map (measured ${sample!.minimap.width.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
  });

  test('Dataset E row 8 (re-aimed, CA answer A): at the narrowest supported layout the mini-map is drawn at the measured room width (FR-032a)', async ({ page }) => {
    test.setTimeout(180_000);
    await installDockOverride(page);
    // CA answer A (#cross-team 1583238058726269132): no supported layout
    // reaches the old 132.5 px room window (the 320 px panel minimum
    // measures room 135), so this row is re-aimed to the narrowest layout
    // itself — the room is measured from the page (FR-032a formula) and the
    // drawn width must equal it. The 132 px floor itself is covered by the
    // teamMinimapWidth unit rows added this round.
    await openAtDock(page, PANEL_MIN);
    const row = await measureRoom(page, `row 8 (docked ${PANEL_MIN}, the panel minimum)`, PANEL_MIN);
    const { hidden, sample } = await probeAt(page, `row 8, docked ${PANEL_MIN} (panel minimum)`, PANEL_MIN);
    expect(hidden, `Dataset E row 8 (docked ${PANEL_MIN}): the mini-map is drawn at the narrowest layout (room ${row.room.toFixed(1)} px)`).toBe(false);
    expect(
      Math.abs(sample!.minimap.width - row.room),
      `Dataset E row 8 (docked ${PANEL_MIN}): the drawn width equals the room ± 1 px (drawn ${sample!.minimap.width.toFixed(1)}, room ${row.room.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
  });

  test('Dataset E row 7: the narrowest supported layouts keep room >= 132, so the mini-map is drawn (FR-032a)', async ({ page }) => {
    test.setTimeout(180_000);
    await installDockOverride(page); // boots the app origin before any storage access
    // CA answer A (#cross-team 1583251909349867531): no supported layout
    // reaches the below-floor side — the 320 px panel measures room 135 and
    // the phone layout 212 — so this row is a REACHABILITY check: both
    // narrowest layouts keep room >= 132 and draw the mini-map at
    // min(200, room) ± 1 px, 3:4 tall and clear of the zoom control
    // (probeAt). The below-floor side is covered by the teamMinimapWidth
    // unit rows only.
    // Round 15 (CA 23:33Z, #cross-team 1583266008414683242; lead 23:28Z
    // item 1): the drag journey is restored — only its "while the mini-map
    // is hidden" premise is dropped (no supported layout hides the map) —
    // at the 320 px panel with the map drawn, same drag oracle as the old
    // row; Fit is restored at BOTH narrow layouts.
    const dragJourney = async (where: string) => {
      // The delegation lines land asynchronously and re-arrange the rows
      // when they do; the outside-node detection and the drag displacement
      // must read the settled picture (spec line 334 runs on the loaded
      // model).
      await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
      const dragFrame = await canvasRect(page);
      const dragBoxes = await Promise.all(
        agents.map((a) => page.getByTestId(`team-node-${a.id}`).boundingBox()),
      );
      expect(dragBoxes.every((b) => b !== null), 'PREREQUISITE (row 7 drag): every member node is rendered').toBe(true);
      // Round 11 addendum (CHECK r10 Sonnet F3): whole-box-outside on ANY
      // axis — the start check and the end check use the same whole-box
      // semantics on the same frame.
      const outside = dragBoxes
        .map((b, i) => ({ b: b!, i }))
        .filter(
          ({ b }) =>
            b.x + b.width <= dragFrame.x ||
            b.x >= dragFrame.x + dragFrame.width ||
            b.y + b.height <= dragFrame.y ||
            b.y >= dragFrame.y + dragFrame.height,
        );
      expect(
        outside.length,
        `PREREQUISITE (row 7 drag): at least one node sits wholly outside the view (saw ${outside.length})`,
      ).toBeGreaterThanOrEqual(1);
      const target = outside[0]!;
      // Empty-canvas drag start: sample known-clear spots and require the
      // hit to be the bare pane — a drag begun on a node (or on the drawn
      // mini-map) would not pan the viewport. Re-aim for the Mac layout
      // (founder Q6 A): the one-column picture fills the LEFT edge (nodes
      // at 220 px wide from the 24 px margin), so the old left-hugging
      // candidates all hit nodes at the narrowest layout; the strip right
      // of the nodes is clear below the top-right mini-map.
      const candidates = [
        { x: dragFrame.x + dragFrame.width - 30, y: dragFrame.y + dragFrame.height / 2 },
        { x: dragFrame.x + dragFrame.width - 30, y: dragFrame.y + dragFrame.height - 30 },
        { x: dragFrame.x + 30, y: dragFrame.y + dragFrame.height - 30 },
        { x: dragFrame.x + 30, y: dragFrame.y + dragFrame.height / 2 },
        { x: dragFrame.x + dragFrame.width / 2, y: dragFrame.y + dragFrame.height - 30 },
      ];
      let start: { x: number; y: number } | null = null;
      for (const point of candidates) {
        const onPane = await page.evaluate(
          ({ x, y }) => {
            const el = document.elementFromPoint(x, y);
            return el !== null && el.closest('.react-flow__pane') !== null && el.closest('.react-flow__node') === null;
          },
          point,
        );
        if (onPane) {
          start = point;
          break;
        }
      }
      expect(start, 'PREREQUISITE (row 7 drag): an empty-canvas drag start point exists (hit tests in the report)').not.toBeNull();
      // The pan displacement, computed on the same axes the checks use:
      // drag the canvas toward the missing side so the node's WHOLE box
      // lands 40 px inside the frame. Round 15 (harness ta-r15): the old
      // above/right branches anchored the FAR edge (bottom past the frame
      // top / left past the frame right), which left a 60-90 px tall card
      // hanging outside by its own height — the journey never ran before
      // this round, so the defect sat latent since round 10.
      let dx = 0;
      let dy = 0;
      if (target.b.x + target.b.width <= dragFrame.x) {
        dx = Math.ceil(dragFrame.x - (target.b.x + target.b.width)) + 40 + Math.ceil(target.b.width);
      } else if (target.b.x >= dragFrame.x + dragFrame.width) {
        dx = -(Math.ceil(target.b.x - (dragFrame.x + dragFrame.width)) + 40 + Math.ceil(target.b.width));
      }
      if (target.b.y + target.b.height <= dragFrame.y) {
        dy = Math.ceil(dragFrame.y - (target.b.y + target.b.height)) + 40 + Math.ceil(target.b.height);
      } else if (target.b.y >= dragFrame.y + dragFrame.height) {
        dy = -(Math.ceil(target.b.y - (dragFrame.y + dragFrame.height)) + 40 + Math.ceil(target.b.height));
      }
      expect(
        dx !== 0 || dy !== 0,
        'PREREQUISITE (row 7 drag): the outside node needs a pan displacement on some axis',
      ).toBe(true);
      await page.mouse.move(start!.x, start!.y);
      await page.mouse.down();
      await page.mouse.move(start!.x + dx, start!.y + dy, { steps: 12 });
      await page.mouse.up();
      const dragged = await page.getByTestId(`team-node-${agents[target.i]!.id}`).boundingBox();
      expect(dragged, 'PREREQUISITE (row 7 drag): the node is still rendered after the drag').not.toBeNull();
      expect(
        inside(dragFrame, dragged!),
        `FR-032a (row 7, ${where}): dragging the canvas reaches a node that sat wholly outside the view — ${agents[target.i]!.key} is whole inside it after the drag`,
      ).toBe(true);
    };
    const fitWholeGraph = async (where: string) => {
      // Fit still works (FR-032): the whole graph fits, below 80 % when needed.
      await page.getByTestId('zoomable-view-percent').click();
      await page.getByTestId('zoomable-view-menu-fit').click();
      const frame = await canvasRect(page);
      for (const a of agents) {
        const box = await page.getByTestId(`team-node-${a.id}`).boundingBox();
        expect(box, `PREREQUISITE: node ${a.key} is rendered`).not.toBeNull();
        expect(inside(frame, box!), `Dataset E row 7 (${where}): Fit places ${a.key} inside the view`).toBe(true);
      }
      const percent = await readZoomPercent(page);
      expect(percent, `Dataset E row 7 (${where}): Fit still shows the whole graph (zoom ≤ 110 %)`).toBeLessThanOrEqual(110);
    };
    await openAtDock(page, PANEL_MIN);
    const docked = await measureRoom(page, `row 7 (docked ${PANEL_MIN}, the panel minimum)`, PANEL_MIN);
    expect(
      docked.room,
      `Dataset E row 7 (docked ${PANEL_MIN}): room stays at or above the 132 px floor (measured ${docked.room.toFixed(1)} px)`,
    ).toBeGreaterThanOrEqual(132);
    const dockedProbe = await probeAt(page, `row 7, docked ${PANEL_MIN} (panel minimum)`, PANEL_MIN);
    expect(dockedProbe.hidden, `Dataset E row 7 (docked ${PANEL_MIN}): the mini-map is drawn (room ${docked.room.toFixed(1)} px)`).toBe(false);
    const dockedExpected = Math.min(200, docked.room);
    expect(
      Math.abs(dockedProbe.sample!.minimap.width - dockedExpected),
      `Dataset E row 7 (docked ${PANEL_MIN}): the drawn width is min(200, room) ± 1 px (drawn ${dockedProbe.sample!.minimap.width.toFixed(1)}, expected ${dockedExpected.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
    await dragJourney(`docked ${PANEL_MIN} (panel minimum)`);
    await fitWholeGraph(`docked ${PANEL_MIN} (panel minimum)`);
    // The phone layout (Dataset C row 5) is the other narrowest supported
    // layout; the docked boot above established the origin, so the
    // sessionStorage access below is safe (CHECK r7 phone-path warning).
    await openPhoneLayout(page);
    const phone = await measureRoom(page, 'row 7 (phone 390x844, panel full-width)', 390);
    expect(
      phone.room,
      `Dataset E row 7 (phone): room stays at or above the 132 px floor (measured ${phone.room.toFixed(1)} px)`,
    ).toBeGreaterThanOrEqual(132);
    const phoneProbe = await probeAt(page, 'row 7, phone 390x844, panel full-width', 390);
    expect(phoneProbe.hidden, `Dataset E row 7 (phone): the mini-map is drawn (room ${phone.room.toFixed(1)} px)`).toBe(false);
    const phoneExpected = Math.min(200, phone.room);
    expect(
      Math.abs(phoneProbe.sample!.minimap.width - phoneExpected),
      `Dataset E row 7 (phone): the drawn width is min(200, room) ± 1 px (drawn ${phoneProbe.sample!.minimap.width.toFixed(1)}, expected ${phoneExpected.toFixed(1)})`,
    ).toBeLessThanOrEqual(1);
    await fitWholeGraph('phone 390x844, panel full-width');
  });

  test.afterAll(async () => {
    await cleanupUs9();
  });
});


// ── R20 — the resize contract, re-aimed to the Mac layout (founder Q6 A, 21
// Dec 2026; CA 21 Dec 14:21Z authorised the re-aim under R2). The tree-era
// claims ("resizing never re-arranges", "a fitting picture keeps today's
// arrangement") were replaced by the spec's resize contract, and these rows
// assert it as it now stands — never a looser version: the rows are arranged
// for the panel width when the Graph opens and when the team changes; a
// resize that changes how many columns fit arranges them again into that
// many columns; a resize that keeps the count moves nothing; positions the
// person dragged are kept; the opening view (zoom and top-left start) is set
// once and a later resize does not reset the zoom (spec line 334 edge case;
// Machine-Verifiable "Layout" line 364; FR-035 line 963; Ambiguity 15
// resolved). The live resize goes through the dock's own separator
// (panel-resize-separator, panelSide right: dragging LEFT widens) — never a
// reload, which would re-mount the graph and re-fire the opening view.
test.describe('#2063 US-9 — opening zoom, view and layout (#2061)', () => {
  test.beforeAll(async () => {
    await ensureUs9Seeded();
  });

  // Boxes relative to the canvas origin, so a live panel resize (which moves
  // the canvas origin inside the page) cannot fake "nothing moved".
  async function relativeBoxes(page: Page): Promise<Map<string, { dx: number; dy: number }>> {
    const frame = await canvasRect(page);
    const boxes = new Map<string, { dx: number; dy: number }>();
    for (const a of agents) {
      const box = await page.getByTestId(`team-node-${a.id}`).boundingBox();
      expect(box, `PREREQUISITE: node ${a.key} is rendered`).not.toBeNull();
      boxes.set(a.key, { dx: box!.x - frame.x, dy: box!.y - frame.y });
    }
    return boxes;
  }

  async function widenPanelBy(page: Page, px: number): Promise<void> {
    const handle = await page.getByTestId('panel-resize-separator').boundingBox();
    expect(handle, 'PREREQUISITE: the dock separator is rendered').not.toBeNull();
    const cx = handle!.x + handle!.width / 2;
    const cy = handle!.y + handle!.height / 2;
    await page.mouse.move(cx, cy);
    await page.mouse.down();
    await page.mouse.move(cx - px, cy, { steps: 10 });
    await page.mouse.up();
  }

  test('a resize that keeps the column count moves nothing and the opening zoom is not reset (spec line 334 edge case, Ambiguity 15 resolved)', async ({ page }) => {
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400); // 400 px and 440 px both hold ONE column (the two-column step is 472)
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    // The delegation lines land asynchronously and re-arrange the rows when
    // they do (spec line 334 runs on the loaded model); measure only the
    // settled picture on both sides of the resize.
    await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
    const widthBefore = (await canvasRect(page)).width;
    const before = await relativeBoxes(page);
    const zoomBefore = await readZoomPercent(page);
    await widenPanelBy(page, 40); // 400 -> 440: still one column, so nothing may move
    // PREREQUISITE: the separator drag really landed — the canvas is wider
    // by the dragged amount (± 3 px for the live-drag rounding) before the
    // boxes are compared.
    await expect
      .poll(async () => (await canvasRect(page)).width, { timeout: 15_000 })
      .toBeGreaterThan(widthBefore + 37);
    const after = await relativeBoxes(page);
    for (const [key, was] of before) {
      const now = after.get(key)!;
      expect(
        Math.abs(now.dx - was.dx),
        `US-9 resize: ${key} moved horizontally although the column count did not change (was ${was.dx.toFixed(1)}, now ${now.dx.toFixed(1)})`,
      ).toBeLessThanOrEqual(1.5);
      expect(
        Math.abs(now.dy - was.dy),
        `US-9 resize: ${key} moved vertically although the column count did not change (was ${was.dy.toFixed(1)}, now ${now.dy.toFixed(1)})`,
      ).toBeLessThanOrEqual(1.5);
    }
    const zoomAfter = await readZoomPercent(page);
    expect(zoomAfter, 'US-9 resize: a later resize does not reset the opening zoom').toBe(zoomBefore);
  });

  test('a resize that changes the column count arranges the rows again and keeps the node the person dragged (spec line 334 edge case, line 364 "Layout", FR-035 line 963)', async ({ page }) => {
    test.setTimeout(180_000);
    await page.setViewportSize({ width: 1440, height: 900 });
    await dockPanelAt(page, 400); // one column at 400 px, two from 472 px
    await openTeamPanel(page, wsId!);
    await openGraphView(page);
    // The delegation lines land asynchronously and re-arrange the rows when
    // they do; the drag and the dropped position must read the settled
    // picture (spec line 334 runs on the loaded model).
    await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
    // Drag mia's node body to reposition it (a body drag is not the click
    // that opens the editor: the pointer moves, so React Flow suppresses it).
    const frameBefore = await canvasRect(page);
    const miaBefore = await page.getByTestId(`team-node-${byKey('mia')}`).boundingBox();
    expect(miaBefore, 'PREREQUISITE: mia is rendered').not.toBeNull();
    const startX = miaBefore!.x + miaBefore!.width / 2;
    const startY = miaBefore!.y + miaBefore!.height / 2;
    await page.mouse.move(startX, startY);
    await page.mouse.down();
    await page.mouse.move(startX + 60, startY + 60, { steps: 10 });
    await page.mouse.up();
    const draggedFrame = await canvasRect(page);
    const miaDragged = await page.getByTestId(`team-node-${byKey('mia')}`).boundingBox();
    expect(miaDragged, 'PREREQUISITE: mia is still rendered after the drag').not.toBeNull();
    // PREREQUISITE: the gesture moved mia substantially (r20 evidence: a
    // 60 px mouse move yields ~54 px of node movement — React Flow's
    // node-drag activation consumes a few pixels as a threshold before the
    // drag engages; that threshold is a property of the drag gesture, not
    // the spec). The spec oracle below is relative — the DROPPED position
    // is kept across the re-arrange — so the premise only needs a real move.
    expect(
      (miaDragged!.x - draggedFrame.x) - (miaBefore!.x - frameBefore.x),
      `PREREQUISITE: the drag moved mia right by a substantial distance (moved ${((miaDragged!.x - draggedFrame.x) - (miaBefore!.x - frameBefore.x)).toFixed(1)} px)`,
    ).toBeGreaterThanOrEqual(40);
    const miaDropped = {
      dx: miaDragged!.x - draggedFrame.x,
      dy: miaDragged!.y - draggedFrame.y,
    };
    // Widen 400 -> 520: the column count changes 1 -> 2, so the rows must be
    // arranged again — a second column forms afterwards (WHICH agent sits in
    // it varies run to run with the random id order) — while mia
    // keeps the position the person dropped it at, and the zoom stays.
    const zoomBefore = await readZoomPercent(page);
    const widthBeforeWiden = (await canvasRect(page)).width;
    await widenPanelBy(page, 120);
    // PREREQUISITE: the separator drag really delivered the widen — the
    // canvas must cross the two-column step (472 px) and HOLD past it on
    // two consecutive samples before the arrange is expected (r20 evidence:
    // an under-delivered drag leaves one column and the arrange never
    // happens; 21 Dec evidence: a single-sample poll can pass on one
    // transient overshoot of the drag's width animation while the width
    // settles back below the step, so the second sample is taken after the
    // same 200 ms cadence the graphSettled helper uses between its
    // consecutive samples). Strictly stronger than the one-sample poll it
    // replaces; every assertion below it is unchanged.
    const widthGate = Math.max(widthBeforeWiden + 100, 480);
    await expect
      .poll(
        async () => {
          const first = (await canvasRect(page)).width;
          await page.waitForTimeout(200);
          const second = (await canvasRect(page)).width;
          return first > widthGate && second > widthGate;
        },
        { timeout: 15_000 },
      )
      .toBe(true);
    // PREREQUISITE (was: ada's poll): the rows arranged into two columns.
    // CA 21 Dec 19:02Z: the oracle must not assume WHICH agent lands at an
    // odd index — the gateway sorts the team by agent id
    // (pkg/gateway/rest_workspace_delegation.go sort.Strings), the ids are
    // fresh UUIDs (pkg/gateway/agent_create_core.go uuid.New), and the
    // layout sends index i to column i % 2, so the agent in the second
    // column varies run to run. Wait only for the arrangement itself.
    await expect
      .poll(
        async () => {
          const arranged = await relativeBoxes(page);
          return Math.max(...[...arranged.values()].map((box) => box.dx));
        },
        { timeout: 30_000 },
      )
      .toBeGreaterThan(200); // a second column exists: some node sits at an odd index
    // The re-arrange ANIMATES nodes between the columns; the per-node oracle
    // below reads geometry, so it must read the settled picture — a sample
    // taken mid-transition would measure intermediate node positions.
    // graphSettled re-uses the same
    // two-consecutive-samples rule as the opening settle: the seeded lines
    // drawn, the zoom percent and every node box stable.
    await graphSettled(page, { lines: ROW1_LINES.length, nodeIds: agents.map((a) => a.id) });
    // THE ORACLE: every node is checked against the column of the actual
    // reading order the graph used — ada like every other node, each at its
    // own derived index i % 2 (CA 21 Dec 19:02Z).
    const after = await relativeBoxes(page);
    // The identity expectation reads the same delegation response the screen
    // renders — fetched fresh here (CA 23:22Z: "read that order from the
    // same API response the page gets, or from the request the test makes to
    // that endpoint"), never derived from drawn positions.
    const expectedSlots = await expectedTwoColumnSlots();
    expectReadingOrderTwoColumns(after, 'mia', expectedSlots);
    const miaNow = after.get('mia')!;
    expect(
      Math.abs(miaNow.dx - miaDropped.dx),
      `US-9 resize: mia lost the position the person dragged it to (dropped ${miaDropped.dx.toFixed(1)}, now ${miaNow.dx.toFixed(1)})`,
    ).toBeLessThanOrEqual(2.5);
    expect(
      Math.abs(miaNow.dy - miaDropped.dy),
      `US-9 resize: mia lost the vertical position the person dragged it to (dropped ${miaDropped.dy.toFixed(1)}, now ${miaNow.dy.toFixed(1)})`,
    ).toBeLessThanOrEqual(2.5);
    const zoomAfter = await readZoomPercent(page);
    expect(zoomAfter, 'US-9 resize: a later resize does not reset the opening zoom').toBe(zoomBefore);
  });

  test.afterAll(async () => {
    await cleanupUs9();
  });
});

// ══ US-9 AS-8 — the Tasks graph opens as before (Dataset E row 6) ════════════

test.describe('#2063 — the task graph regression (US-9 AS-8, Dataset E row 6)', () => {
  test('the Tasks graph keeps its 80 % floor, top-left start and stable card positions', async ({ page }) => {
    // Regression guard: the shared zoom canvas and the task layout are NOT
    // changed by this epic ("stay green, no edit" — the spec's regression
    // table). "Card positions equal those before this change" is checked
    // here as determinism across loads of the same untouched graph (the
    // before-state itself is pinned by GraphView's own tests, unchanged).
    test.setTimeout(180_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents([{ key: 'mia', type: 'Main', role: 'general' }], suffix);
    let wsId: string | undefined;
    const ctx = await newAdminApiContext();
    try {
      wsId = await seedWorkspace(`2063-tasks-${suffix}`, agents.map((a) => a.id));
      const createdIds: string[] = [];
      for (let i = 1; i <= 50; i += 1) {
        const res = await ctx.post('/api/v1/tasks', {
          data: {
            title: `Task ${i} (${suffix})`,
            // Round 11 (S3): TaskCreateRequest (contracts/components/schemas/
            // TaskCreateRequest.yaml) requires title, action (enum: llm) and
            // workspace_id — without `action` the POST answers HTTP 400 and
            // the whole Tasks-graph regression never seeded.
            action: 'llm',
            workspace_id: wsId,
            surface: 'user',
            // Round 11 addendum (CHECK r10 Sonnet F2): the body must match
            // TaskCreateRequest (additionalProperties: false) — the fields
            // are `criteria` and `dod`, arrays of AcceptanceCriterionInput
            // ({ text, author: { kind, id }, status }), not the retired
            // acceptance_criteria/definition_of_done names.
            criteria: [{ text: 'The step is done.', author: { kind: 'user', id: 'admin' }, status: 'pending' }],
            dod: [{ text: 'The step is verified.', author: { kind: 'user', id: 'admin' }, status: 'pending' }],
          },
        });
        // Round 11 (S3): the response body goes into the failure message so
        // the server's reason is on the page, not guessed.
        const body = await res.text();
        expect(res.ok(), `PREREQUISITE: create task ${i}: HTTP ${res.status()}: ${body}`).toBe(true);
        createdIds.push((JSON.parse(body) as { id: string }).id);
      }
      // Round 14 (gate r12 snapshot): the Graph view renders only
      // DAG-relevant tasks — a task is graphable when it is in a plan or
      // linked by a dependency (GraphView empty state: "not in a plan and
      // not linked by a dependency"). The r12 run created 50 unlinked
      // tasks, so the panel showed its empty state with Graph CHECKED and
      // no canvas at all. Chain the first 40 tasks with
      // PUT /tasks/{id}/dependencies (contract: array of blocker task ids,
      // DAG max depth 50) so real nodes and edges render; the remaining 10
      // stay unlinked, exactly the notice case the canvas surfaces.
      for (let i = 1; i < 40; i += 1) {
        const res = await ctx.put(`/api/v1/tasks/${createdIds[i]}/dependencies`, {
          data: [createdIds[i - 1]],
        });
        const body = await res.text();
        expect(res.ok(), `PREREQUISITE: link task ${i + 1} to task ${i}: HTTP ${res.status()}: ${body}`).toBe(true);
      }
      await page.setViewportSize({ width: 1440, height: 900 });
      const readPositions = async () =>
        page.locator('.react-flow__node').evaluateAll((nodes) =>
          nodes.map((n) => {
            const box = n.getBoundingClientRect();
            return `${Math.round(box.x)},${Math.round(box.y)}`;
          }),
        );
      // Round 12: /graph and /board are redirect stubs; the panel opens on
      // its Board view. Round 14 (lead 23:05Z item 3): open the panel the
      // way a PERSON does — the workspace rail's Tasks button — and choose
      // Graph in the "Task view" radio group by role; then wait on the node
      // count with the page state in the failure message. Round 14 (harness
      // ta-r14): the rail button is reached by its own testid — a name-only
      // 'Tasks' search is ambiguous in the banner (the workspace-settings
      // button's accessible name contains the workspace name).
      await page.goto(`/#/workspaces/${wsId}/chat`);
      await page.getByRole('banner').getByTestId('workspace-tab-board').click();
      await expect(
        page.getByRole('radiogroup', { name: 'Task view' }),
        `PREREQUISITE (US-9 AS-8): the Tasks panel is open (url ${page.url()})`,
      ).toBeVisible();
      await page.getByRole('radiogroup', { name: 'Task view' }).getByRole('radio', { name: 'Graph' }).click();
      await expect(
        page.getByTestId('task-graph-viewport'),
        `PREREQUISITE (US-9 AS-8): the Tasks graph view is open (url ${page.url()})`,
      ).toBeVisible();
      await expect
        .poll(async () => page.locator('.react-flow__node').count(), {
          timeout: 15000,
          message: `US-9 AS-8: task nodes render on the Tasks graph (url ${page.url()})`,
        })
        .toBeGreaterThan(0);
      await expect(page.locator('.react-flow__node').first()).toBeVisible();
      await expect(page.getByTestId('zoomable-view-percent')).toHaveText(/%\u2009?$/);
      const percent = await readZoomPercent(page);
      expect(percent, 'US-9 AS-8: the task graph still opens at 80 % or more').toBeGreaterThanOrEqual(80);
      const frame = await page.locator('.react-flow').boundingBox();
      expect(frame, 'PREREQUISITE: the task graph canvas is rendered').not.toBeNull();
      const first = await page.locator('.react-flow__node').first().boundingBox();
      expect(first, 'PREREQUISITE: the first task card is rendered').not.toBeNull();
      expect(
        inside(frame!, first!),
        'US-9 AS-8: the top-left task card is whole inside the frame',
      ).toBe(true);
      const positions = await readPositions();
      await page.reload();
      // The view choice is component state — a reload lands back on the
      // board view, so choose Graph again before comparing.
      await page.getByRole('radiogroup', { name: 'Task view' }).getByRole('radio', { name: 'Graph' }).click();
      await expect(page.locator('.react-flow__node').first()).toBeVisible();
      await expect(page.getByTestId('zoomable-view-percent')).toHaveText(/%\u2009?$/);
      expect(
        await readPositions(),
        'US-9 AS-8: the card positions are unchanged across loads (the layout is untouched by this change)',
      ).toEqual(positions);
    } finally {
      await ctx.dispose();
      await cleanup(wsId, agents);
    }
  });
});

// ══ US-7 AS-7 — a faded node returns to its faded look after the Delegate picker ═══
//
// Regression for UAT finding F-1 (tester REPORT-1.md, section H9): on build
// b6431d36b9, after a Delegate target was chosen WITH THE MOUSE in a node's
// picker, the node stayed at computed opacity 1 while a faded peer beside it
// sat at 0.35 — data-faded="true", inline style empty, :hover false,
// :focus-within false. Spec oracle (US-7 AS-7, line 190): a faded node is
// shown at full strength ONLY "until focus or the pointer leaves" — once both
// are gone it must look faded again, i.e. its computed opacity must equal its
// faded peers'. The peer's opacity is read live as the reference: no constant.
//
// RED proof status: this lane cannot execute the browser file (no gateway or
// browser here — see the header note at the top of this spec). The observed
// failure of this exact flow is the tester's H9 record on b6431d36b9 (stuck
// node 1 vs peer 0.35, reproduced twice: Wren with the search already active,
// Jim with the filter typed afterwards); the static red reason per step is in
// the comments. Judged red→green by the full CI e2e gate at the cut.

test.describe('#2063 US-7 AS-7 — faded node returns to faded after the Delegate picker (browser regression, UAT F-1)', () => {
  // The search string "mia" is deterministic by construction: the three seeded
  // names ("Mia Alpha", "Jim Bravo", "Ops Charlie"), roles and seed
  // descriptions contain "mia" only inside Mia's own fields, so exactly one
  // node matches whichever field the filter reads. (A generated suffix could
  // itself contain the search substring — fixed names remove that risk.)
  const AGENTS: SeedAgentSpec[] = [
    { key: 'mia', type: 'Main', role: 'general', name: 'Mia Alpha' },
    { key: 'jim', type: 'Main', role: 'writer', name: 'Jim Bravo' },
    { key: 'ops', type: 'Subagent', role: 'itops', name: 'Ops Charlie' },
    // Round 11 addendum (CHECK r10 Sonnet F1): a SECOND faded candidate —
    // the keyboard variant targets the LAST menu item, which may be Ops, and
    // the peer reference must be neither the source nor the chosen target.
    // With two faded candidates one always remains.
    { key: 'ada', type: 'Main', role: 'analyst', name: 'Ada Delta' },
  ];

  /**
   * The whole F-1 scenario, shared by the mouse and keyboard variants; only
   * how the picker's target is chosen differs (click vs arrow keys + Enter).
   * Oracle: after Escape closed the editor, the pointer sits on empty canvas
   * and focus sits in the search field, the delegated-from node's computed
   * opacity must equal the other faded node's (read both; no constant).
   */
  async function runDelegateFadeScenario(page: Page, mode: 'mouse' | 'keyboard'): Promise<void> {
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(AGENTS, suffix);
    const [mia, jim] = agents;
    // Round 11 addendum (CHECK r10 Sonnet F1): the faded peer reference is
    // resolved per run, not hard-coded — it must be a node that is neither
    // the source nor the chosen target. Both faded candidates are validated
    // up front; the final oracle uses the one the picker did not choose.
    const peers = agents.filter((a) => a.id !== mia!.id && a.id !== jim!.id);
    expect(peers.length, `PREREQUISITE (${mode}): two faded candidate peers are seeded (saw ${peers.length})`).toBe(2);
    const opacityOf = (id: string) =>
      page.getByTestId(`team-node-${id}`).evaluate((el) => Number(getComputedStyle(el).opacity));
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-fade-picker-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 400);
      await openTeamPanel(page, wsId);
      await openGraphView(page);

      // A search the node does not match (the tester's H9 precondition).
      await page.getByRole('searchbox', { name: 'Search agents' }).fill('mia');
      const miaStart = await opacityOf(mia!.id);
      expect(miaStart, 'PREREQUISITE: the matching node is at full strength — the search filters').toBe(1);
      // Settle the 150 ms fade, then pin the starting state: every
      // non-matching node sits at the SAME faded opacity (US-7 AS-2/3).
      await expect
        .poll(async () => Math.abs((await opacityOf(jim!.id)) - (await opacityOf(peers[0]!.id))), { timeout: 4000 })
        .toBe(0);
      await expect(page.getByTestId(`team-node-${jim!.id}`)).toHaveAttribute('data-faded', 'true');
      for (const p of peers) {
        await expect(page.getByTestId(`team-node-${p.id}`)).toHaveAttribute('data-faded', 'true');
      }
      // The data-faded flag flips when the fade STARTS, and the source and
      // its peers fade together — so the equality poll above is already
      // satisfied before the fade begins and cannot settle the reads below
      // (US-7 AS-2/3: the faded baseline is the settled 0.30–0.50 band
      // opacity, team-list-2063-spec.md:362). Before reading the baseline,
      // wait until no animation is running on the source or either peer
      // (Element.getAnimations() empty); only then read.
      const fadedIds = [jim!.id, ...peers.map((p) => p.id)];
      await expect
        .poll(
          async () =>
            (
              await Promise.all(
                fadedIds.map((id) =>
                  page.getByTestId(`team-node-${id}`).evaluate((el) => el.getAnimations().length),
                ),
              )
            ).reduce((running, count) => running + count, 0),
          { timeout: 4000 },
        )
        .toBe(0);
      const jimStart = await opacityOf(jim!.id);
      const peerStarts = await Promise.all(peers.map((p) => opacityOf(p.id)));
      // Round 10 (CHECK r9 F1): the peer is the live reference for the final
      // equality, so its validity is ESTABLISHED from the page instead of
      // assumed from the flag — the reference must be really faded (below
      // the matching node's opacity; the fade band is 0.30–0.50), otherwise
      // an "everything at full strength" failure would compare 1 to 1 and
      // pass. Checked for BOTH candidates here at the start; after the
      // interaction the chosen peer is re-validated (round 11 addendum F1).
      for (let i = 0; i < peers.length; i += 1) {
        expect(
          peerStarts[i]!,
          `PREREQUISITE (${mode}): the faded peer ${peers[i]!.key} is really faded — below the matching node's opacity (read ${peerStarts[i]} vs matching ${miaStart})`,
        ).toBeLessThan(miaStart);
        expect(
          Math.abs(jimStart - peerStarts[i]!),
          `PREREQUISITE (${mode}): the source starts equal to peer ${peers[i]!.key} within 0.01 (read ${jimStart} vs ${peerStarts[i]})`,
        ).toBeLessThanOrEqual(0.01);
      }

      // Open the node's Delegate… picker ("Delegate to…").
      const trigger = page.getByTestId(`team-node-delegate-${jim!.id}`);
      if (mode === 'mouse') {
        await page.getByTestId(`team-node-${jim!.id}`).hover();
        await trigger.click();
      } else {
        await trigger.focus();
        await page.keyboard.press('Enter');
      }

      // Choose the target — the only step that differs between the variants.
      // The chosen agent's id is resolved from measured ids (the mouse
      // target is Mia by construction; the keyboard target is read from the
      // focused item's test id), and the peer is whichever faded candidate
      // was NOT chosen (round 11 addendum, CHECK r10 Sonnet F1).
      let targetAgentId = mode === 'mouse' ? mia!.id : '';
      const targetId = `team-node-delegate-target-${jim!.id}-${targetAgentId}`;
      const targetItem = page.getByTestId(targetId);
      if (mode === 'mouse') {
        await targetItem.click();
      } else {
        const menuItems = page.getByRole('menuitem');
        await expect(menuItems.first()).toBeFocused();
        // Round 10 (CHECK r9 W1): the target must not be the first item and
        // the highlight must demonstrably MOVE with the arrow keys before
        // Enter — with a first-item target the loop would press zero arrows
        // and the test would be a plain-Enter journey. Choose the LAST
        // item: its index is at least 1 whenever the menu lists two or
        // more candidates (the prerequisite below pins that).
        const ids = await menuItems.evaluateAll((els) =>
          els.map((el) => el.getAttribute('data-testid')),
        );
        expect(
          ids.length,
          `PREREQUISITE (${mode}): the picker lists at least two candidates so the keyboard path can move (saw ${ids.length})`,
        ).toBeGreaterThanOrEqual(2);
        const lastId = ids[ids.length - 1]!;
        expect(lastId, `PREREQUISITE (${mode}): every menu item carries its test id`).not.toBeNull();
        // Round 14 (harness ta-r14): a fixed-count ArrowDown loop failed on
        // the r14 tree — one press swallowed by a re-render left the LAST
        // item unfocused while the first-item focus held. Press-and-verify
        // instead: read the actually focused item's test id after each
        // ArrowDown and stop on the target (budget N + 2 presses), so a
        // swallowed press is retried inside the loop while a dead keyboard
        // still fails the assert below with the measured active item named.
        const focusedId = async (): Promise<string | null> =>
          page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? null);
        let current = await focusedId();
        for (let step = 0; step < ids.length + 2 && current !== lastId; step += 1) {
          await page.keyboard.press('ArrowDown');
          current = await focusedId();
        }
        await expect(
          page.getByTestId(lastId),
          `US-7 AS-6 (${mode}): the arrow keys moved the highlight to the last item (active after the loop: ${current ?? 'nothing'})`,
        ).toBeFocused();
        await expect(menuItems.first(), `US-7 AS-6 (${mode}): the highlighted item changed with the arrow keys before Enter`).not.toBeFocused();
        await page.keyboard.press('Enter');
        // The chosen target, measured from the focused item's test id
        // (team-node-delegate-target-<source>-<target>).
        targetAgentId = lastId.slice(`team-node-delegate-target-${jim!.id}-`.length);
        expect(
          agents.some((a) => a.id === targetAgentId),
          `PREREQUISITE (${mode}): the keyboard target resolves to a seeded agent (read ${targetAgentId})`,
        ).toBe(true);
      }
      // Round 11 addendum (CHECK r10 Sonnet F1): the peer is the faded
      // candidate that is neither the source nor the chosen target —
      // asserted, never assumed.
      const peer = peers.find((p) => p.id !== targetAgentId)!;
      expect(
        peer.id,
        `US-7 AS-7 (${mode}): the peer reference differs from the source and the chosen target (target ${targetAgentId || 'unresolved'}, peer ${peer.id})`,
      ).not.toBe(targetAgentId);

      // Choosing a target used to open that node's editor (tester H9, O-4);
      // with the O-4 fix it no longer does (lead 21:03Z — the developer's
      // green r9b run failed this row waiting for a sheet that never opens).
      // The editor is not part of the F-1 oracle. Round 12 (CHECK r11 Sonnet
      // F2): wait BRIEFLY for one to mount before the close-if-present
      // branch — on the old build the editor really opens and is closed
      // here, so the F-1 path is exercised on both builds; on the fixed
      // build the wait ends empty and the oracle below is untouched.
      // Round 13 (CHECK r12 Sonnet R12-F1): the rejection handler of the
      // waitFor form swallowed the wait's error, so the plain 1000 ms wait
      // plus the immediate isVisible read replaces it (lead 22:50Z).
      const sheet = page.getByTestId('agent-profile-sheet');
      await page.waitForTimeout(1000);
      if (await sheet.isVisible()) {
        await page.keyboard.press('Escape');
        await expect(sheet, `US-7 AS-7 (${mode}): the incidental editor is closed before the oracle`).toBeHidden();
      }

      // Move the pointer to empty canvas and move focus to the search field —
      // both markers the spec names are now gone.
      const canvas = await canvasRect(page);
      await page.mouse.move(canvas.x + 40, canvas.y + canvas.height - 40);
      await page.getByRole('searchbox', { name: 'Search agents' }).focus();

      // THE ORACLE: the node must look faded again — its computed opacity
      // equals the other faded node's. Settle the fade first (a single
      // immediate read can catch the transition mid-flight on a fixed build).
      await expect
        .poll(async () => Math.abs((await opacityOf(jim!.id)) - (await opacityOf(peer.id))), { timeout: 4000 })
        .toBe(0);
      await expect(page.getByTestId(`team-node-${jim!.id}`)).toHaveAttribute('data-faded', 'true');
      await expect(page.getByTestId(`team-node-${peer.id}`)).toHaveAttribute('data-faded', 'true');
      // Same settle as the starting baseline: the equality poll above is
      // satisfied while both nodes still fade together, so the oracle reads
      // below must also wait until no animation is running on the source or
      // the peer (Element.getAnimations() empty) before reading — the
      // settled 0.30–0.50 band is the oracle (team-list-2063-spec.md:362).
      await expect
        .poll(
          async () =>
            (
              await Promise.all(
                [jim!.id, peer.id].map((id) =>
                  page.getByTestId(`team-node-${id}`).evaluate((el) => el.getAnimations().length),
                ),
              )
            ).reduce((running, count) => running + count, 0),
          { timeout: 4000 },
        )
        .toBe(0);
      const jimAfter = await opacityOf(jim!.id);
      const peerAfter = await opacityOf(peer.id);
      const miaAfter = await opacityOf(mia!.id);
      // Round 10 (CHECK r9 F1): re-validate the reference AFTER the
      // interaction too — a common-mode failure that lifts BOTH faded nodes
      // to full strength makes |source − peer| = 0 while neither node looks
      // faded, and the validator's instrument control shows the untouched
      // peer stays at 0.35 while the source sticks at 1 on the buggy build.
      expect(
        miaAfter,
        `US-7 AS-7 (${mode}): the matching node is still at full strength at the end (read ${miaAfter})`,
      ).toBe(1);
      expect(
        peerAfter,
        `US-7 AS-7 (${mode}): the peer ${peer.key} is still really faded — below the matching node's opacity (read ${peerAfter} vs matching ${miaAfter})`,
      ).toBeLessThan(miaAfter);
      expect(
        Math.abs(jimAfter - peerAfter),
        `US-7 AS-7 (${mode}): after the picker closed and pointer and focus have left, the faded node's opacity equals its validated faded peer ${peer.key}'s within 0.01 (read ${jimAfter} vs ${peerAfter}; peer differs from source and chosen target, below matching, both page reads, no constant)`,
      ).toBeLessThanOrEqual(0.01);
    } finally {
      await cleanup(wsId, agents);
    }
  }

  test('a target chosen with the MOUSE does not leave the faded node at full strength', async ({ page }) => {
    // RED on b6431d36b9 (tester H9, Wren): this exact flow left the node at
    // computed opacity 1 while Nora and Ada beside it sat at 0.35 — the final
    // equality assert reads 1 vs 0.35 and fails.
    test.setTimeout(120_000);
    await runDelegateFadeScenario(page, 'mouse');
  });

  test('a target chosen with ARROW KEYS + ENTER does not leave the faded node at full strength', async ({ page }) => {
    // Round 10: the validator's STEP 2 addendum (REPORT-1.md, "Fresh
    // keyboard path — selected target, not open/cancel") reproduced F-1 on
    // b6431d36b9 with a KEYBOARD-selected target too — Tab to Delegate,
    // Enter, End/Enter selected Researcher, the editor was closed with
    // Escape, and the source stayed at opacity 1 at 19:00:44.886Z while the
    // untouched peer sat at 0.35, with no post-close revisit of the source.
    // So this variant must fail on that build as well; the same peer-vs-
    // matching oracle applies after pointer and focus have left (AS-7).
    test.setTimeout(120_000);
    await runDelegateFadeScenario(page, 'keyboard');
  });

  test('choosing a Delegate target creates the line and opens no editor (tester O-4)', async ({ page }) => {
    // Round 11 (lead 20:16Z, CA ruling): the tester's O-4 and the validator's
    // fresh STEP 2 reproduction both observed the source node's editor
    // ("Edit Jim") opening as a SIDE EFFECT of choosing a Delegate target in
    // the picker. RED on release b6431d36b9 — the editor opens there; on the
    // fixed product the line is created and no editor exists. Oracles: the
    // rendered edge testid for the new line becomes visible (onDelegate ran
    // and the line renders), while no editor sheet — and no "Edit <name>"
    // dialog — exists anywhere.
    test.setTimeout(120_000);
    const suffix = Date.now().toString(36);
    const agents = await seedAgents(AGENTS, suffix);
    const [mia, jim] = agents;
    let wsId: string | undefined;
    try {
      wsId = await seedWorkspace(`2063-o4-no-editor-${suffix}`, agents.map((a) => a.id));
      await page.setViewportSize({ width: 1440, height: 900 });
      await dockPanelAt(page, 400);
      await openTeamPanel(page, wsId);
      await openGraphView(page);
      await page.getByTestId(`team-node-${jim!.id}`).hover();
      await page.getByTestId(`team-node-delegate-${jim!.id}`).click();
      await page.getByTestId(`team-node-delegate-target-${jim!.id}-${mia!.id}`).click();
      await expect(
        page.getByTestId(`team-edge-${jim!.id}-${mia!.id}`),
        'O-4: the delegation line is created from the picker choice',
      ).toBeVisible();
      // Round 12 (CHECK r11 Sonnet F1): the editor reads used to run the
      // instant the edge appeared — a late-mounting editor could slip past
      // them. Settle the page first (two animation frames), then hold the
      // zero-editor oracle over a 500 ms window (waitForTimeout, precedent
      // in five e2e specs) so an editor that mounts late still fails this
      // test. expect.poll cannot express this hold: it returns on the first
      // passing read.
      await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
      await page.waitForTimeout(500);
      await expect(
        page.getByTestId('agent-profile-sheet'),
        'O-4: no editor sheet may open when a Delegate target is chosen (release b6431d36b9 opens one — tester O-4, validator STEP 2)',
      ).toHaveCount(0);
      await expect(
        page.getByRole('heading', { name: `Edit ${jim!.name}` }),
        `O-4: no "Edit ${jim!.name}" dialog may open when a Delegate target is chosen`,
      ).toHaveCount(0);
    } finally {
      await cleanup(wsId, agents);
    }
  });
});
