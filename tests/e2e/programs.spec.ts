/**
 * S1 rev 8, order 36: S01/S12/S33/S53/S81 browser surfaces.
 * Each test/retry imports an owned gateway, fake gh, account and clean home.
 * S12's selected private GH_TOKEN is seeded through Dev's real request_secret card.
 * This file complements (does not replace) the complete D8/body/store Go rows.
 */
import type { Locator, Page, Route, TestInfo } from '@playwright/test';
import type { ProgramConnection } from '../../src/lib/api/generated/openapi-types';
import { Agent, ProgramList, ProgramSettingsUpdate } from '../../src/lib/api/generated/schemas';
import { test, expect } from './fixtures/programs-s1';

async function openProgramsSection(page: Page, origin: string): Promise<void> {
  // Settings FR-001/C-6: S1's section now lives after Keys & secrets in the
  // section list; its controls and immediate actions keep the S1 contract.
  await page.goto(`${origin}/#/settings`);
  const link = page.getByRole('navigation', { name: 'Settings sections' })
    .getByRole('link', { name: 'Programs', exact: true });
  await expect(link).toBeVisible(); await link.click();
  await expect(link).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
  await expect(page.getByTestId('programs-section')).toBeVisible();
}

async function openProfile(page: Page, origin: string, workspaceId: string, devId: string) {
  await page.goto(`${origin}/#/workspaces/${workspaceId}/chat?panel=team`);
  const team = page.getByTestId('workspace-team-tab');
  await expect(team).toBeVisible();
  await team.getByTestId(`team-card-actions-${devId}`).click();
  await page.getByRole('button', { name: 'Edit Dev', exact: true }).click();
  const profile = page.getByTestId('agent-profile-sheet');
  await expect(profile).toBeVisible();
  return profile;
}

async function githubConnection(gateway: import('./fixtures/gateway-process').GatewayProcess) {
  const result = await gateway.apiFetch('GET', '/api/v1/programs');
  expect(result.status, result.raw).toBe(200);
  const entries = (result.body as Record<string, unknown>).entries as Array<Record<string, unknown>>;
  const github = entries.find((entry) => entry.id === 'github');
  expect(github, 'real catalog contains GitHub').toBeDefined();
  return github!.connection as Record<string, unknown>;
}

test.describe('Programs — private real gateway', () => {
  test('S01: held check shows checking generation 1 then connected as octocat', async ({ page, programsS1: f }) => {
    f.holdCheck();
    await openProgramsSection(page, f.gateway.baseURL);
    const row = page.getByRole('row', { name: /github/i }).or(page.getByTestId('program-github'));
    await expect(row.getByText('Not connected', { exact: true })).toBeVisible();
    await row.getByRole('button', { name: /paste a token/i }).click();
    // The paste dialog's own title ("Paste a token for GitHub") also labels
    // its dialog element, so the label lookup is narrowed to the input itself.
    const field = page.locator('input').and(page.getByLabel(/token/i)).filter({ visible: true }).first();
    await field.fill('tok_valid_12345');
    const saved = page.waitForResponse((r) => r.url().endsWith('/api/v1/programs/github/credential') && r.request().method() === 'PUT');
    await field.press('Enter');
    const response = await saved;
    expect(response.status()).toBe(200);
    expect(await response.text()).not.toContain('tok_valid_12345');
    await expect.poll(f.starts).toBe(1);
    expect(await githubConnection(f.gateway)).toMatchObject({ state: 'checking', generation: 1 });
    await expect(row.getByText('Checking the account…', { exact: true })).toBeVisible();
    f.releaseCheck();
    await expect.poll(async () => (await githubConnection(f.gateway)).state).toBe('connected');
    expect(await githubConnection(f.gateway)).toMatchObject({ generation: 1, account_label: 'octocat' });
    await expect(row.getByText('Connected as octocat', { exact: true })).toBeVisible();
    expect(await page.locator('body').innerText()).not.toContain('tok_valid_12345');
  });

  test('S12: real selected private GH_TOKEN refuses switch-on in Dev profile', async ({ page, programsS1: f }) => {
    await f.seedPrivateGH_TOKEN(); // Given: Dev's own card stores and selects GH_TOKEN in W
    const profile = await openProfile(page, f.gateway.baseURL, f.workspaceId, f.devId);
    const toggle = profile.getByRole('switch', { name: /github/i });
    await expect(toggle).not.toBeChecked();
    const refusal = page.waitForResponse((r) => r.url().endsWith(`/agents/${f.devId}`) && r.request().method() === 'PUT');
    await toggle.click();
    expect((await refusal).status()).toBe(409);
    await expect(profile.getByText('GitHub cannot be switched on for Dev: Dev already has a private variable GH_TOKEN. Remove that variable, or leave GitHub off.', { exact: true })).toBeVisible();
    await expect(toggle).not.toBeChecked();
    const dev = await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`);
    expect(dev.status).toBe(200);
    expect((dev.body as Record<string, unknown>).programs).toEqual([]);
  });

  test('S33: clean catalog creates Acme once and reloads it not_connected', async ({ page, programsS1: f }) => {
    await openProgramsSection(page, f.gateway.baseURL);
    // Spec UI-state table, Settings → Programs row: "Add a custom program".
    await page.getByRole('button', { name: 'Add a custom program', exact: true }).click();
    await page.getByLabel(/display name/i).fill('Acme');
    await page.getByLabel(/program words?/i).fill('acme');
    await page.getByLabel(/token variables?/i).fill('ACME_TOKEN');
    await page.getByLabel(/network sites?/i).fill('api.acme.example');
    const created = page.waitForResponse((r) => r.url().endsWith('/api/v1/programs') && r.request().method() === 'POST');
    await page.getByRole('button', { name: /^create$|^save$/i }).click();
    expect((await created).status()).toBe(201);
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Programs', exact: true })).toHaveAttribute('aria-current', 'page');
    const acme = page.getByRole('row', { name: /acme/i }).or(page.getByTestId('program-acme'));
    await expect(acme.getByText('Not connected', { exact: true })).toBeVisible();
    expect(f.starts()).toBe(0);
  });

  test('S53: independently connect and enable Dev, disconnect leaves profile switch on', async ({ page, programsS1: f }) => {
    const saved = await f.gateway.apiFetch('PUT', '/api/v1/programs/github/credential', { value: 'tok_valid_12345' });
    expect(saved.status, saved.raw).toBe(200);
    await expect.poll(async () => (await githubConnection(f.gateway)).state).toBe('connected');
    const before = await githubConnection(f.gateway);
    const dev = await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`);
    expect(dev.status).toBe(200);
    const revision = Agent.parse(dev.body).revision;
    const enabled = await f.gateway.apiFetch('PUT', `/api/v1/agents/${f.devId}`, { revision, programs: ['github'] });
    expect(enabled.status, enabled.raw).toBe(200);
    const readback = await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`);
    expect((readback.body as Record<string, unknown>).programs).toEqual(['github']);
    await openProgramsSection(page, f.gateway.baseURL);
    const row = page.getByRole('row', { name: /github/i }).or(page.getByTestId('program-github'));
    await expect(row.getByText('Connected as octocat', { exact: true })).toBeVisible();
    await row.getByRole('button', { name: /^disconnect$/i }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(/stays valid at GitHub.*revok/i)).toBeVisible();
    await dialog.getByRole('button', { name: /^disconnect$/i }).click();
    await expect(row.getByText('Not connected', { exact: true })).toBeVisible();
    expect(await githubConnection(f.gateway)).toMatchObject({ state: 'not_connected', generation: Number(before.generation) + 1 });
    const profile = await openProfile(page, f.gateway.baseURL, f.workspaceId, f.devId);
    await expect(profile.getByRole('switch', { name: /github/i })).toBeChecked();
    // Next-command no-token is a separate named runtime BLOCKED row (R19).
  });

  test('S81: configured own bearer, no cookie, exact person refusal and unchanged state', async ({ programsS1: f }) => {
    const before = await f.gateway.apiFetch('GET', '/api/v1/programs');
    const agentBefore = await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`);
    const starts = f.starts();
    // Node fetch has no browser cookie jar and keeps the ephemeral bearer out
    // of Playwright traces (GatewayProcess.reloadBearer's documented contract).
    const headers = { Authorization: `Bearer ${f.gateway.reloadBearer()}` };
    const ordinary = new Request(`${f.gateway.baseURL}/api/v1/agents/${f.devId}`, { headers });
    expect(ordinary.headers.has('Cookie')).toBe(false);
    expect((await fetch(ordinary)).status, 'known existing route accepts this exact configured bearer').toBe(200);
    const attack = new Request(`${f.gateway.baseURL}/api/v1/programs/github/credential`, { method: 'PUT', headers: { ...headers, 'Content-Type': 'application/json' }, body: JSON.stringify({ value: 'tok_valid_12345' }) });
    expect(attack.headers.has('Cookie')).toBe(false);
    const denied = await fetch(attack);
    expect(denied.status).toBe(403);
    expect(await denied.text()).toContain('this action requires a signed-in person');
    expect((await f.gateway.apiFetch('GET', '/api/v1/programs')).body).toEqual(before.body);
    expect((await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`)).body).toEqual(agentBefore.body);
    expect(f.starts()).toBe(starts);
    // This UI-edge test does not inspect encrypted-store metadata/body reads;
    // D8 row 3 has those same-request Go oracles. H20 records that boundary.
  });
});

// Settings merge #1519, C-6/FR-001 and the Programs UI-states row. Expectations
// below were recorded in r61/plan.md from the merged spec before reading this
// section's implementation. These are browser integration rows, not CHECK.
const WEB_CHAT = 'Agents may use connected programs for work that comes from the web chat';
const SECTION_NAMES = [
  'Providers', 'Memory & recaps', 'System agents', 'Third-party agents', 'Limits',
  'Protection', 'Sandbox & network', 'Keys & secrets', 'Programs',
  'Gateway', 'Data & retention', 'About',
];
const SECURITY_NAMES = ['Protection', 'Sandbox & network', 'Keys & secrets', 'Programs'];
const PROGRAMS_READ = '**/api/v1/programs';
// M61-5(c) retains the merged C-6 endpoint oracle. The S1 contract separately
// defines /programs/settings: a browser request to that path is a mismatch to
// report, never permission to rewrite C-6's expectation silently.
const PROGRAMS_WRITE = '**/api/v1/programs/settings';

async function programsEvidence(page: Page, info: TestInfo, label: string) {
  await page.screenshot({ path: info.outputPath(`${label}.png`), fullPage: true });
  await info.attach(`${label}-page`, { body: await page.locator('body').ariaSnapshot(), contentType: 'text/plain' });
}

async function readPrograms(gateway: import('./fixtures/gateway-process').GatewayProcess) {
  const result = await gateway.apiFetch('GET', '/api/v1/programs');
  expect(result.status, 'the real Programs read establishes the loaded revision').toBe(200);
  return ProgramList.parse(result.body);
}

async function webChatInitiallyOn(gateway: import('./fixtures/gateway-process').GatewayProcess) {
  const loaded = await readPrograms(gateway);
  // S1 FR-009/S-41: fresh web-chat permission is on. No setup write to a
  // disputed endpoint may hide the actual request made by the real switch.
  expect(loaded.web_chat_allowed, 'S1 FR-009: web-chat use starts on').toBe(true);
  return loaded;
}

async function expectPresetRows(section: Locator) {
  // S1 preset table: GitHub words gh/git, Fly words fly/flyctl; a fresh
  // catalog has exactly these two presets and no invented custom entry.
  const table = section.getByTestId('programs-table');
  await expect(table.getByRole('row')).toHaveCount(3); // header + two presets
  for (const [id, name, words] of [['github', 'GitHub', 'gh, git'], ['fly', 'Fly', 'fly, flyctl']]) {
    const row = table.getByTestId(`program-${id}`);
    await expect(row.getByRole('cell').nth(0)).toHaveText(name);
    await expect(row.getByRole('cell').nth(1)).toHaveText(words);
    await expect(row.getByText('Not connected', { exact: true })).toBeVisible();
    await expect(row.getByRole('button', { name: 'Paste a token', exact: true })).toBeVisible();
  }
  await expect(section.getByText('No custom programs', { exact: true })).toBeVisible();
  await expect(section.getByRole('button', { name: 'Add a custom program', exact: true })).toBeVisible();
  await expect(section.getByRole('switch', { name: WEB_CHAT, exact: true })).toBeVisible();
}

for (const layout of [
  { name: 'wide', width: 1280, height: 900, phone: false },
  { name: 'phone', width: 390, height: 844, phone: true },
]) {
  test.describe(`Settings Programs placement — ${layout.name}`, () => {
    test.use({ viewport: { width: layout.width, height: layout.height }, isMobile: layout.phone, hasTouch: layout.phone });
    test('FR-001: exactly twelve sections, Programs last in Security after Keys & secrets', async ({ page, programsS1: f }, info) => {
      await page.goto(`${f.gateway.baseURL}/#/settings`);
      const nav = page.getByRole('navigation', { name: 'Settings sections' });
      await expect(nav.getByRole('group')).toHaveCount(3);
      await expect(nav.getByRole('link')).toHaveCount(12);
      await expect(nav.getByRole('link')).toHaveText(SECTION_NAMES);
      for (const [name, labels] of [
        ['AI & agents', SECTION_NAMES.slice(0, 5)], ['Security', SECURITY_NAMES], ['System', SECTION_NAMES.slice(9)],
      ] as const) {
        await expect(nav.getByRole('group', { name, exact: true }).getByRole('link')).toHaveText(labels);
      }
      const security = nav.getByRole('group', { name: 'Security', exact: true });
      await expect(security.getByRole('link')).toHaveCount(4);
      await expect(security.getByRole('link', { name: 'Programs', exact: true })).toBeVisible();
      await programsEvidence(page, info, `${layout.name}-security-list`);
      await security.getByRole('link', { name: 'Programs', exact: true }).click();
      await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
      await expect(page.getByTestId('programs-section')).toBeVisible();
      await expect(page).toHaveURL(/[?&]tab=programs(?:&|$)/);
      await programsEvidence(page, info, `${layout.name}-programs-open`);
      if (layout.phone) {
        await expect(nav).not.toBeVisible();
        await page.getByRole('button', { name: 'Settings', exact: true }).click();
        await expect(nav).toBeVisible();
        await expect(nav.getByRole('link')).toHaveText(SECTION_NAMES);
      } else {
        await expect(security.getByRole('link', { name: 'Programs', exact: true })).toHaveAttribute('aria-current', 'page');
      }
    });
  });
}

test.describe('Settings Programs — address, search and immediate saving', () => {
  test('FR-001: ?tab=programs opens it, reload keeps it, and exact Programs search reaches it from Gateway', async ({ page, programsS1: f }, info) => {
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Programs', exact: true })).toHaveAttribute('aria-current', 'page');
    await expectPresetRows(page.getByTestId('programs-section'));
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
    await page.getByRole('link', { name: 'Gateway', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Gateway', exact: true, level: 2 })).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search settings', exact: true }).fill('Programs');
    // The result has a setting label and a section label: match the title,
    // not every result whose destination breadcrumb also reads Programs.
    const exactTitle = page.getByTestId('settings-search-results').getByRole('link')
      .filter({ has: page.locator('span:first-child').filter({ hasText: /^Programs$/ }) });
    await expect(exactTitle).toHaveCount(1);
    await programsEvidence(page, info, 'programs-search');
    await exactTitle.click();
    await expect(page).toHaveURL(/[?&]tab=programs(?:&|$)/);
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
    await expect(page.getByTestId('programs-section')).toBeVisible();
  });

  test('C-6: switch sends its revisioned PUT immediately; leaving before its response asks nothing and creates no Save bar or restart', async ({ page, programsS1: f }, info) => {
    const loaded = await webChatInitiallyOn(f.gateway);
    const pending = await f.gateway.apiFetch('GET', '/api/v1/config/pending-restart');
    expect(pending.status).toBe(200);
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    const toggle = page.getByRole('switch', { name: WEB_CHAT, exact: true });
    await expect(toggle).toBeChecked();
    await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
    const dialogs: string[] = [];
    page.on('dialog', async (dialog) => { dialogs.push(dialog.type()); await dialog.dismiss(); });
    // Track even a short-lived Save bar or leave question, not just the final DOM.
    await page.evaluate(() => {
      const seen: string[] = [];
      Object.assign(window, { programsUnexpectedUi: seen });
      const observer = new MutationObserver(() => {
        if (document.querySelector('[data-testid="settings-save-bar"]')) seen.push('Save bar');
        if (document.querySelector('[role="alertdialog"]')) seen.push('leave question');
      });
      observer.observe(document.body, { childList: true, subtree: true });
    });
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    let handled: Promise<void> | undefined;
    const holdReply = (route: Route) => {
      handled = (async () => {
        const reply = await route.fetch(); // real write/storage; hold only its answer
        await held;
        await route.fulfill({ response: reply });
      })();
      return handled;
    };
    await page.route(PROGRAMS_WRITE, holdReply);
    try {
      const sent = page.waitForRequest((r) => r.method() === 'PUT' && new URL(r.url()).pathname.includes('programs'));
      const answered = page.waitForResponse((r) => r.request().method() === 'PUT' && new URL(r.url()).pathname.includes('programs'));
      await toggle.click();
      const request = await sent;
      expect(ProgramSettingsUpdate.parse(request.postDataJSON())).toEqual({ web_chat_allowed: false, revision: loaded.revision });
      await expect(toggle).not.toBeChecked();
      await expect(toggle.locator('xpath=ancestor::*[@aria-busy][1]')).toHaveAttribute('aria-busy', 'true');
      await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
      await expect(page.getByTestId('programs-section').getByText('Needs restart', { exact: true })).toHaveCount(0);
      await programsEvidence(page, info, 'web-chat-busy-no-save-bar');
      await info.attach('web-chat-request', { body: JSON.stringify({
        path: new URL(request.url()).pathname, body: request.postDataJSON(),
      }), contentType: 'application/json' });
      // Actual app link out of Settings, while the PUT answer is still held.
      await page.getByRole('button', { name: 'Show sidebar', exact: true }).click();
      await page.getByRole('link', { name: 'Connectors', exact: true }).click();
      await expect(page).toHaveURL(/#\/connectors(?:\?|$)/);
      await expect(page.getByRole('heading', { name: 'Connectors', exact: true, level: 1 })).toBeVisible();
      await expect(page.getByRole('alertdialog')).toHaveCount(0);
      expect(dialogs, 'no native leave question while the reply is pending').toEqual([]);
      expect(await page.evaluate(() => Reflect.get(window, 'programsUnexpectedUi'))).toEqual([]);
      release();
      expect((await answered).status()).toBe(200);
      expect((await readPrograms(f.gateway)).web_chat_allowed).toBe(false);
      expect((await f.gateway.apiFetch('GET', '/api/v1/config/pending-restart')).body).toEqual(pending.body);
      await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
      await expect(page.getByRole('switch', { name: WEB_CHAT, exact: true })).not.toBeChecked();
      await page.reload(); // native page departure after save must ask nothing too
      await expect(page.getByRole('switch', { name: WEB_CHAT, exact: true })).not.toBeChecked();
      expect(dialogs).toEqual([]);
      await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
      expect(new URL(request.url()).pathname,
        'BLOCKED M61-5(c): merged Settings C-6 requires PUT /settings/programs; do not silently substitute S1 /programs/settings')
        .toBe('/api/v1/settings/programs');
    } finally {
      release();
      // A failure must still drain the owned route before page teardown.
      if (handled) await handled;
      await page.unroute(PROGRAMS_WRITE, holdReply);
    }
  });
});

test.describe('Settings Programs — retained S1 section states', () => {
  test('C-6/FR-065: pending read shows visible Skeleton rows, then exact presets and empty custom state', async ({ page, programsS1: f }, info) => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    let reads = 0;
    const hold = async (route: Route) => { reads++; await held; await route.continue(); };
    await page.route(PROGRAMS_READ, hold);
    try {
      await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
      await expect.poll(() => reads, { message: 'loading premise: a real Programs read is unanswered' }).toBe(1);
      const skeletons = page.getByTestId('programs-loading').locator('.skeleton-shimmer');
      // The spec says visible Skeleton rows, not a fixed number of placeholders.
      await expect(skeletons.first()).toBeVisible();
      for (const skeleton of await skeletons.all()) await expect(skeleton).toBeVisible();
      await expect(page.getByText('No custom programs', { exact: true })).toHaveCount(0);
      await programsEvidence(page, info, 'programs-loading-rows');
      release();
      await expectPresetRows(page.getByTestId('programs-section'));
      await expect(page.getByTestId('programs-loading')).toHaveCount(0);
      await programsEvidence(page, info, 'programs-presets-empty-custom');
    } finally { release(); await page.unroute(PROGRAMS_READ, hold); }
  });

  test('Programs states: whole read error has the exact message and Retry restores the presets', async ({ page, programsS1: f }, info) => {
    let failing = true;
    let failures = 0;
    await page.route(PROGRAMS_READ, async (route) => {
      if (!failing) return route.continue();
      failures++;
      await route.fulfill({ status: 503, json: { error: 'Test Programs read unavailable.' } });
    });
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    const section = page.getByTestId('programs-section');
    await expect(section.getByText('Programs could not be loaded.', { exact: true })).toBeVisible();
    expect(failures, 'instrument: the failed GET seam was exercised').toBeGreaterThan(0);
    await expect(section.getByTestId('programs-table')).toHaveCount(0);
    await expect(section.getByRole('button', { name: 'Retry', exact: true })).toBeEnabled();
    await programsEvidence(page, info, 'programs-whole-read-error');
    failing = false;
    await section.getByRole('button', { name: 'Retry', exact: true }).click();
    await expectPresetRows(section);
    await expect(section.getByText('Programs could not be loaded.', { exact: true })).toHaveCount(0);
  });

  test('Programs states: failed refresh preserves real rows with the exact stale hint and Retry recovers', async ({ page, programsS1: f }, info) => {
    f.holdCheck();
    expect((await f.gateway.apiFetch('PUT', '/api/v1/programs/github/credential', { value: 'tok_valid_12345' })).status).toBe(200);
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    const section = page.getByTestId('programs-section');
    const github = section.getByTestId('program-github');
    await expect(github.getByText('Checking the account…', { exact: true })).toBeVisible();
    // A row's cells inject layout tabs/newlines into innerText. Preserve the
    // exact DOM-text invariant on both sides, rather than compare innerText
    // with toHaveText's textContent representation.
    const originalNames = await section.getByTestId('programs-table').getByRole('row').allTextContents();
    let failing = true;
    let failures = 0;
    await page.route(PROGRAMS_READ, async (route) => {
      if (!failing) return route.continue();
      failures++;
      await route.fulfill({ status: 503, json: { error: 'Test Programs refresh unavailable.' } });
    });
    const stale = section.getByTestId('programs-refresh-error');
    await expect(stale.getByText('Could not refresh — this list may be out of date.', { exact: true })).toBeVisible();
    expect(failures, 'instrument: a later Programs GET really failed').toBeGreaterThan(0);
    expect(await section.getByTestId('programs-table').getByRole('row').allTextContents(),
      'the failed refresh retains every original row, cell and action').toEqual(originalNames);
    await expect(stale.getByRole('button', { name: 'Retry', exact: true })).toBeEnabled();
    await programsEvidence(page, info, 'programs-stale-rows');
    failing = false;
    f.releaseCheck();
    await stale.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(github.getByText('Connected as octocat', { exact: true })).toBeVisible();
    await expect(stale).toHaveCount(0);
  });

  test('C-6: a failed immediate switch returns on with Not confirmed and Retry, then saves without a Save bar', async ({ page, programsS1: f }, info) => {
    const loaded = await webChatInitiallyOn(f.gateway);
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    const toggle = page.getByRole('switch', { name: WEB_CHAT, exact: true });
    await expect(toggle).toBeChecked();
    const writes: unknown[] = [];
    await page.route(PROGRAMS_WRITE, async (route) => {
      writes.push(ProgramSettingsUpdate.parse(route.request().postDataJSON()));
      if (writes.length === 1) return route.fulfill({ status: 503, json: { error: 'Test Programs setting unavailable.' } });
      return route.continue();
    });
    await toggle.click();
    const section = page.getByTestId('programs-section');
    await expect(section.getByText('Not confirmed', { exact: true })).toBeVisible();
    await expect(toggle).toBeChecked();
    expect(writes).toEqual([{ web_chat_allowed: false, revision: loaded.revision }]);
    expect((await readPrograms(f.gateway)).web_chat_allowed).toBe(true);
    await expect(section.getByRole('button', { name: 'Retry', exact: true })).toBeEnabled();
    await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
    await programsEvidence(page, info, 'programs-switch-not-confirmed');
    const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && new URL(r.url()).pathname === '/api/v1/programs/settings');
    await section.getByRole('button', { name: 'Retry', exact: true }).click();
    expect((await saved).status()).toBe(200);
    await expect(toggle).not.toBeChecked();
    await expect(section.getByText('Not confirmed', { exact: true })).toHaveCount(0);
    expect(writes).toEqual(Array(2).fill({ web_chat_allowed: false, revision: loaded.revision }));
    expect((await readPrograms(f.gateway)).web_chat_allowed).toBe(false);
    await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
    await page.getByRole('link', { name: 'Providers', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Providers', exact: true, level: 2 })).toBeVisible();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
  });
});

test.describe('Settings Programs — S1 row-state classes', () => {
  // The HTTP edge supplies each generated connection class. The real section,
  // badges, messages and actions render it; real check/connected/disconnect
  // transitions remain covered independently by S01/S53 above.
  for (const [connection, label, reason] of [
    [{ state: 'not_connected', generation: 0 }, 'Not connected', undefined],
    [{ state: 'checking', generation: 1 }, 'Checking the account…', undefined],
    [{ state: 'connected', generation: 1, account_label: 'octocat' }, 'Connected as octocat', undefined],
    [{ state: 'check_failed', generation: 1, message: 'Test account check refused.' }, 'Check failed', 'Test account check refused.'],
    [{ state: 'saved_not_checked', generation: 1, message: 'Test account check unavailable.' }, 'Saved, not checked', 'Test account check unavailable.'],
  ] satisfies Array<[ProgramConnection, string, string | undefined]>) {
    test(`Programs states: ${connection.state} keeps its name, words, badge${reason ? ' and reason' : ''}`, async ({ page, programsS1: f }, info) => {
      const catalog = await readPrograms(f.gateway);
      await page.route(PROGRAMS_READ, (route) => route.fulfill({ json: {
        ...catalog, entries: catalog.entries.map((entry) => entry.id === 'github' ? { ...entry, connection } : entry),
      } }));
      await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
      const row = page.getByTestId('program-github');
      await expect(row.getByRole('cell').nth(0)).toHaveText('GitHub');
      await expect(row.getByRole('cell').nth(1)).toHaveText('gh, git');
      await expect(row.getByText(label, { exact: true })).toBeVisible();
      if (reason) await expect(row.getByText(reason, { exact: true })).toBeVisible();
      await expect(row.getByRole('button', { name: connection.state === 'not_connected' ? 'Paste a token' : 'Replace token', exact: true })).toBeVisible();
      await programsEvidence(page, info, `program-row-${connection.state}`);
    });
  }
});
