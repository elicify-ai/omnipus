import { test, expect, type Page } from '@playwright/test';

/**
 * UAT group: the audit trail and the operator controls.
 *
 * Covers browser-rework-uat-plan.md UAT-46 (every action on a signed-in site is
 * recorded) and UAT-37 (there is no browser limit setting), plus the two things
 * the group brief calls out by name:
 *
 *   1. The Audit Log screen must RENDER records whose event names contain dots
 *      (`skill.call`, `browser.live.control_taken`). The shipped defect was one
 *      badly-named record blanking the entire viewer with "Failed to load audit
 *      log" — `src/lib/api.ts::request` throws ApiSchemaError on the whole
 *      response, it does not drop a single row. Regression surface is the zod
 *      `event: z.string().regex(...)` generated from
 *      contracts/components/schemas/AuditEntry.yaml.
 *
 *   2. The viewer's event-type filter is a hardcoded list. If a dotted event
 *      renders but is not selectable, an operator cannot isolate the browser
 *      records that this rework makes visible. That is asserted, not assumed.
 *
 * These drive the REAL running gateway's SPA bundle. The audit *content* is
 * supplied by intercepting GET /api/v1/audit-log, because on a gateway booted
 * without `sandbox.audit_log:true` the product never writes an audit file at
 * all — see the "audit is off" test, which asserts that observable state rather
 * than papering over it.
 *
 * No global-setup: this file is run against a shared UAT gateway with
 * dev_mode_bypass on. It never writes to the gateway's config.
 */

const AUDIT_URL = '**/api/v1/audit-log';

/** A record shaped exactly like pkg/audit writes one for a browser tool call. */
function browserToolCall(overrides: Record<string, unknown> = {}) {
  return {
    timestamp: '2026-09-02T10:00:00Z',
    event: 'tool_call',
    decision: 'allow',
    agent_id: 'jim',
    session_id: 'sess_uat',
    tool: 'browser_click',
    parameters: { url: 'https://the-internet.herokuapp.com/secure', role: 'button', name: 'Logout' },
    ...overrides,
  };
}

async function openAuditLog(page: Page) {
  await page.goto('/#/settings?tab=security');
  const securityTab = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Protection', exact: true });
  await expect(securityTab).toBeVisible({ timeout: 20_000 });
  await securityTab.click();
  await expect(securityTab).toHaveAttribute('aria-current', 'page');

  // FR-001/US-10: Audit log is directly in Protection now, not hidden
  // under the removed whole-section Advanced disclosure. Drive its real opener.
  const panel = page.locator('#settings-content');
  await expect(panel).toBeVisible({ timeout: 20_000 });
  await expect(panel.getByRole('heading', { name: 'Protection', exact: true, level: 2 })).toBeVisible();

  const opener = panel.getByRole('button', { name: /^View Log$/ }).first();
  await expect(opener).toBeVisible({ timeout: 20_000 });
  await opener.click();

  const dialog = page.getByRole('dialog').filter({ hasText: 'Audit Log' }).first();
  await expect(dialog).toBeVisible({ timeout: 20_000 });
  return dialog;
}

test.describe('audit log viewer', () => {
  test('(a) renders dotted event names instead of blanking the whole screen', async ({ page }) => {
    // Both names the brief calls out, plus the flat family, in one response.
    await page.route(AUDIT_URL, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          chain_status: 'valid',
          entries: [
            { timestamp: '2026-09-02T10:00:03Z', event: 'browser.live.control_taken', decision: 'allow', agent_id: 'ray', details: { workspace: 'alpha' } },
            { timestamp: '2026-09-02T10:00:02Z', event: 'skill.call', decision: 'allow', agent_id: 'mia', tool: 'skill' },
            browserToolCall(),
          ],
        }),
      }),
    );

    const dialog = await openAuditLog(page);

    // The failure mode under test: one bad name => this message, zero rows.
    await expect(dialog).not.toContainText('Failed to load audit log');
    await expect(dialog).toContainText('browser.live.control_taken');
    await expect(dialog).toContainText('skill.call');
    // The footer proves the viewer accepted every row, not just the ones it styles.
    await expect(dialog).toContainText('Showing 3 of 3 entries');
  });

  test('(b) a browser tool call names the agent, the action and the site', async ({ page }) => {
    await page.route(AUDIT_URL, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ chain_status: 'valid', entries: [browserToolCall()] }),
      }),
    );

    const dialog = await openAuditLog(page);
    const row = dialog.locator('tbody tr').first();

    // "which agent did that, on which site" must be answerable from the row.
    await expect(row).toContainText('jim');
    await expect(row).toContainText('browser_click');
    // The site lives in the collapsed detail; the caret is the only expander.
    await row.getByRole('button', { name: /Show details for this .* entry/i }).click();
    await expect(dialog).toContainText('the-internet.herokuapp.com');
  });

  test('(f) one unrecognised event name does not take the whole viewer down with it', async ({ page }) => {
    // The shipped defect was response-level, not row-level: src/lib/api.ts::request
    // validates the WHOLE AuditLogResponse, so a single entry the zod pattern
    // rejects throws ApiSchemaError and the operator sees "Failed to load audit
    // log" instead of the records that ARE fine. Widening the pattern to allow
    // dots fixed today's bad names; this asks whether the fragile shape is gone.
    // An audit file is append-only history nobody can rewrite, so the next name
    // that does not fit the pattern has the same blast radius.
    await page.route(AUDIT_URL, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          chain_status: 'valid',
          entries: [
            { timestamp: '2026-09-02T10:00:04Z', event: 'Browser.Live', decision: 'allow', agent_id: 'ray' },
            browserToolCall(),
          ],
        }),
      }),
    );

    const dialog = await openAuditLog(page);
    const body = (await dialog.innerText()).trim();
    expect(
      body,
      `one unrecognised event name blanked the viewer — dialog read: "${body}"`,
    ).not.toMatch(/Failed to load audit log/i);
    // The good record must survive whatever happens to the bad one.
    await expect(dialog).toContainText('browser_click');
  });

  test('(c) the event-type filter can isolate the newly-visible browser records', async ({ page }) => {
    await page.route(AUDIT_URL, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          chain_status: 'valid',
          entries: [
            // The exact names pkg/audit emits for this rework:
            // EventBrowserAction, EventBrowserInstanceCreated,
            // EventBrowserLiveControlTaken (pkg/audit/events.go).
            { timestamp: '2026-09-02T10:00:05Z', event: 'browser_action', decision: 'allow', agent_id: 'jim', tool: 'browser_click', details: { host: 'the-internet.herokuapp.com' } },
            { timestamp: '2026-09-02T10:00:04Z', event: 'browser_instance_created', decision: 'allow', agent_id: 'jim' },
            { timestamp: '2026-09-02T10:00:03Z', event: 'browser.live.control_taken', decision: 'allow', agent_id: 'ray' },
          ],
        }),
      }),
    );

    const dialog = await openAuditLog(page);
    await dialog.getByLabel('Event type filter').click();

    const options = await page.getByRole('option').allInnerTexts();
    // The operator question: having made browser activity visible, can an
    // operator isolate it? EVENT_TYPE_OPTIONS in AuditLogViewer.tsx is a
    // hardcoded ten-name list that predates every browser event.
    expect(
      options.some((o) => o.includes('browser')),
      `event filter offers no browser option — options were: ${options.join(', ')}`,
    ).toBe(true);
  });

  test('(g) the viewer opens against the live gateway, on whatever it really holds', async ({ page }) => {
    // No interception: the plain "does the screen load" check UAT-46 step 2
    // asks for. Note that an EMPTY list here is not proof auditing works — the
    // logger is only constructed when sandbox.audit_log is true AT BOOT
    // (pkg/agent/loop.go, `if cfg.Sandbox.AuditLog`), so a gateway started
    // without it writes no system/audit.jsonl at all and this screen is
    // legitimately, permanently empty.
    const dialog = await openAuditLog(page);
    // Wait for a SETTLED state — the loading skeleton has no text at all, so an
    // immediate snapshot would report an empty dialog either way.
    await expect(dialog).toContainText(/No audit entries found|Showing \d+ of \d+ entr|Failed to load audit log/);
    const body = (await dialog.innerText()).trim();
    expect(body, `audit viewer read: "${body}"`).not.toMatch(/Failed to load audit log/i);
    console.log(`[UAT-46] live audit viewer rendered:\n${body}`);
  });
});

test.describe('operator controls', () => {
  test('(d) Settings offers no browser or tab limit control', async ({ page }) => {
    await page.goto('/#/settings');
    const sections = page.getByRole('navigation', { name: 'Settings sections' });
    const links = sections.getByRole('link');
    // Settings FR-001/C-6, amended by #1096 FR-103: Sign-in is thirteenth
    // overall, right after Programs (settingsSections.ts, group 1 Security).
    await expect(links).toHaveCount(13, { timeout: 20_000 });
    await expect(links).toHaveText([
      'Providers', 'Memory & recaps', 'System agents', 'Third-party agents', 'Limits',
      'Protection', 'Sandbox & network', 'Keys & secrets', 'Programs', 'Sign-in',
      'Gateway', 'Data & retention', 'About',
    ]);

    const names = await links.allInnerTexts();
    // UAT-37 step 1: there must be no such setting, and no help text claiming one.
    expect(names.map((name) => name.toLowerCase()).some((name) => name.includes('browser'))).toBe(false);

    for (const link of await links.all()) {
      const name = (await link.innerText()).trim();
      await link.click();
      await expect(link).toHaveAttribute('aria-current', 'page');
      const panel = page.locator('#settings-content');
      await expect(panel).toBeVisible({ timeout: 20_000 });
      await expect(panel.getByRole('heading', { name, exact: true, level: 2 })).toBeVisible();
      await expect(panel).not.toContainText(/max browsers|maximum browsers|tab budget|max tabs/i);
    }
  });

  /**
   * The environment fact this test is built on, established rather than assumed:
   *
   *   GET /api/v1/performance is registered with adminWrap — withAuth THEN
   *   RequireNotBypass (pkg/gateway/rest.go, `a.adminWrap(a.HandlePerformance)`)
   *   — and RequireNotBypass answers 503 on every high-blast-radius admin route
   *   while `gateway.dev_mode_bypass` is true. The E2E gateway is seeded with
   *   `"dev_mode_bypass": true` (.github/workflows/pr.yml, "Seed gateway config";
   *   the same value tests/e2e/global-setup.ts writes when no config exists),
   *   because that is what lets the suite drive onboarding before an admin
   *   account exists.
   *
   * These two rows intentionally keep that real refusal as their error-path
   * premise; the persistence journeys use the existing non-bypass fixture.
   *
   * (e1) follows Settings FR-066: name the failed Agents and goals group,
   * quote the cause and offer Retry; never invent loaded capacity.
   * (e2) keeps the existing GET-only HTTP seam to supply an unset limit.
   * The independent oracle is the approved Settings wireframe app.js::limits
   * (spec UI Screens and States): the editable value is empty with No limit,
   * while a separate Currently in use card may show the running backstop.
   * Calling that backstop a recommendation, or filling it into the editable
   * field as if the operator configured it, is the regression under test.
   * The old global ban on the digits 2000 contradicted that running-value
   * card. No new state, production mock, or persistence seam is introduced.
   */
  async function openPerformanceTab(page: Page) {
    await page.goto('/#/settings?tab=performance');
    const perfTab = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Limits', exact: true });
    await expect(perfTab).toBeVisible({ timeout: 20_000 });
    await perfTab.click();
    await expect(perfTab).toHaveAttribute('aria-current', 'page');
    const panel = page.locator('#settings-content');
    await expect(panel).toBeVisible({ timeout: 20_000 });
    await expect(panel.getByRole('heading', { name: 'Limits', exact: true, level: 2 })).toBeVisible();
    const agents = panel.getByRole('button', { name: 'Agents and goals', exact: true });
    // FR-066 opens a failed-read group automatically; never close it here.
    await expect(agents).toBeVisible();
    if (await agents.getAttribute('aria-expanded') === 'false') await agents.click();
    await expect(agents).toHaveAttribute('aria-expanded', 'true');
    return panel;
  }

  test('(e1) a Performance read the gateway refuses is explained, never blank', async ({ page }) => {
    const panel = await openPerformanceTab(page);

    // The panel must SAY something went wrong and offer the way out. A blank
    // tab is the failure mode 3f3068104 fixed, and it is indistinguishable
    // from "this install has no performance settings" to the operator reading
    // it. Asserting the Retry control (not just the sentence) also proves the
    // error branch rendered in full rather than a stray toast.
    // FR-066: name the failed group and quote the real server cause. The
    // former flat Performance tab's title is no longer the group name.
    const failed = panel.getByTestId('performance-load-error');
    await expect(failed).toContainText('Agents and goals');
    await expect(failed).toContainText('this action is disabled while dev_mode_bypass is active');
    await expect(panel.locator('[data-testid="performance-retry-btn"]')).toBeVisible();

    // And even while failing it must not invent capacity.
    await expect(panel).not.toContainText(/Live system recommendation/i);
    await expect(panel).not.toContainText(/2000 parallel agents/);
  });

  test('(e2) an unconfigured limit stays empty, with the running backstop separate and never a recommendation', async ({
    page,
  }) => {
    // Exactly what getPerformance (pkg/gateway/rest_performance.go) returns on
    // an install where nothing is configured: max_parallel_agents echoes the
    // resolved effective value because 0 on disk is a sentinel that is never
    // schema-valid to send, effective_max_parallel_agents carries the PHYSICAL
    // OS-thread backstop, and max_parallel_agents_configured:false is the only
    // thing distinguishing this from an operator who deliberately typed 2000.
    //
    // Both integers deliberately carry the old backstop, while configured is
    // false. The editable value MUST stay empty; the separate running card
    // must truthfully show the effective number (approved wireframe::limits).
    await page.route('**/api/v1/performance', async (route) => {
      if (route.request().method() !== 'GET') {
        await route.continue();
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          max_parallel_agents: 2000,
          effective_max_parallel_agents: 2000,
          max_parallel_agents_configured: false,
          tools_on_demand: true,
        }),
      });
    });

    const panel = await openPerformanceTab(page);

    // The read is proved to have happened before anything is concluded from an
    // absence: a panel still showing the load error tells us nothing about
    // whether 2000 would have been rendered.
    await expect(panel.locator('[data-testid="performance-retry-btn"]')).toHaveCount(0);
    await expect(panel).toContainText(/Max parallel agents/i);

    // Spec UI Screens and States delegates wording to app.js::limits:
    // unset is not a configured 2000, but the running backstop is not hidden.
    // Empty is a real state, not the number zero. Locate the specified label
    // without assuming that an empty-capable numeric editor is a spinbutton.
    const parallel = panel.getByLabel('Max parallel agents', { exact: true });
    await expect(parallel).toBeEditable();
    await expect(parallel).toHaveValue('');
    await expect(parallel).toHaveAttribute('placeholder', 'No limit');
    await expect(panel.getByText('Empty means no fixed limit. 1 or more. Above 2,000 the server may run out of threads.', { exact: true })).toBeVisible();
    await expect(panel.getByText('Currently in use: 2000 parallel agents · without a limit, the number is bounded by available memory.', { exact: true })).toBeVisible();
    await expect(panel).not.toContainText(/Live system recommendation/i);
    await expect(parallel, 'UAT-37: the physical backstop must never become the editable configured limit').not.toHaveValue('2000');
  });
});
