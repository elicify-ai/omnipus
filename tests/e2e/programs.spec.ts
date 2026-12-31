/**
 * S1 rev 8, order 36: S01/S12/S33/S53/S81 browser surfaces.
 * Each test/retry imports an owned gateway, fake gh, account and clean home.
 * S12's selected private GH_TOKEN is seeded through Dev's real request_secret card.
 * This file complements (does not replace) the complete D8/body/store Go rows.
 */
import type { Locator, Page, Route, TestInfo } from '@playwright/test';
import type { ProgramConnection } from '../../src/lib/api/generated/openapi-types';
import { z } from 'zod';
import { Agent, ErrorResponse, ProgramList, ProgramSettingsUpdate, SecretNameEntry } from '../../src/lib/api/generated/schemas';
import { test, expect } from './fixtures/programs-s1';
import { openTeamListGroupForAgent, teamListKindOf } from './fixtures/skills-tools-native';
import { programsR63 } from '../helpers/settings-programs-r63';
import { measureFr070TouchTargets } from './helpers/fr070-touch-targets';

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
  // #2063 (the one shared R2 step): Dev is a conversation agent — open his
  // list group; a collapsed group renders no cards.
  await openTeamListGroupForAgent((groupName) => team.getByRole('button', { name: groupName }), teamListKindOf('Main'));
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

  test('S81: CLI token (no cookie) is refused by the person gate — exact refusal and unchanged state', async ({ programsS1: f }) => {
    const before = await f.gateway.apiFetch('GET', '/api/v1/programs');
    const agentBefore = await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`);
    const starts = f.starts();
    // reloadBearer() is the gateway's CLI token — a machine credential, not a
    // signed-in person. Node fetch has no browser cookie jar and keeps the
    // token out of Playwright traces (GatewayProcess.reloadBearer's documented
    // contract). The person gate must REFUSE this token: no cookie, no
    // session — "a CLI token is not a person" (programs_person_gate_test.go
    // D8_row2) — with the exact refusal text, while the ordinary agent route
    // still accepts it as the machine identity.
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
    {
      const withoutContextWindowMetadata = (body: unknown) => {
        if (body === null || typeof body !== 'object' || Array.isArray(body)) return body;
        return Object.fromEntries(
          Object.entries(body).filter(([key]) =>
            key !== 'context_window_source' &&
            key !== 'context_window_effective' &&
            key !== 'context_window_clamped',
          ),
        );
      };
      expect(
        withoutContextWindowMetadata((await f.gateway.apiFetch('GET', `/api/v1/agents/${f.devId}`)).body),
      ).toEqual(withoutContextWindowMetadata(agentBefore.body));
    }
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
  'Protection', 'Sandbox & network', 'Keys & secrets', 'Programs', 'Sign-in',
  'Gateway', 'Data & retention', 'About',
];
// #1096 FR-103, spec :460: 13 sections; the Security group is Protection,
// Sandbox & network, Keys & secrets, Programs, Sign-in.
const SECURITY_NAMES = ['Protection', 'Sandbox & network', 'Keys & secrets', 'Programs', 'Sign-in'];
const PROGRAMS_READ = '**/api/v1/programs';
// Settings C-6 corrected by 5cfdb112d: the switch saves through S1's
// /programs/settings endpoint. The exact browser request-path assertion
// below remains independent of this response-holding seam.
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
  // S1 FR-009/S-41: fresh web-chat permission is on. No setup write may
  // hide the actual request made by the real switch.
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
    test('FR-001: exactly thirteen sections, Sign-in after Programs at the end of Security', async ({ page, programsS1: f }, info) => {
      await page.goto(`${f.gateway.baseURL}/#/settings`);
      const nav = page.getByRole('navigation', { name: 'Settings sections' });
      await expect(nav.getByRole('group')).toHaveCount(3);
      await expect(nav.getByRole('link')).toHaveCount(13);
      await expect(nav.getByRole('link')).toHaveText(SECTION_NAMES);
      for (const [name, labels] of [
        ['AI & agents', SECTION_NAMES.slice(0, 5)], ['Security', SECURITY_NAMES], ['System', SECTION_NAMES.slice(10)],
      ] as const) {
        await expect(nav.getByRole('group', { name, exact: true }).getByRole('link')).toHaveText(labels);
      }
      const security = nav.getByRole('group', { name: 'Security', exact: true });
      await expect(security.getByRole('link')).toHaveCount(5);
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
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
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
      // M-1: this fresh document needs user activation before a native leave
      // question could appear. The independent beforeunload control below
      // proves this exact activated-reload instrument can see that failure.
      await page.getByRole('heading', { name: 'Programs', exact: true, level: 2 }).click();
      expect(await page.evaluate(() => navigator.userActivation.hasBeenActive)).toBe(true);
      await page.reload(); // activated native departure after save asks nothing too
      await expect(page.getByRole('switch', { name: WEB_CHAT, exact: true })).not.toBeChecked();
      expect(dialogs).toEqual([]);
      await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
      expect(new URL(request.url()).pathname,
        'C-6 (corrected spec 5cfdb112d): the real switch must use exactly PUT /programs/settings')
        .toBe('/api/v1/programs/settings');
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
    expect((await f.gateway.apiFetch('PUT', '/api/v1/programs/github/credential', { value: 'tok_valid_12345' })).status).toBe(200);
    await expect.poll(async () => (await githubConnection(f.gateway)).state).toBe('connected');
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    const section = page.getByTestId('programs-section');
    const github = section.getByTestId('program-github');
    await expect(github.getByText('Connected as octocat', { exact: true })).toBeVisible();
    // Page boot is outside S1's 20 s account-check window. Start a NEW real
    // held check through the already-loaded row's Check again action.
    f.holdCheck();
    const checkStartedAt = performance.now();
    let heldForMs: number | undefined;
    const releaseCheck = () => {
      if (heldForMs !== undefined) return;
      f.releaseCheck();
      heldForMs = performance.now() - checkStartedAt;
      console.log(`R64 check hold: ${heldForMs.toFixed(1)} ms; S1 deadline: 20000 ms`);
      expect(heldForMs, 'premise: hold exceeded the 20 s account-check deadline').toBeLessThan(20_000);
    };
    let failing = true;
    let failures = 0;
    const failRefresh = async (route: Route) => {
      if (!failing) return route.continue();
      failures++;
      await route.fulfill({ status: 503, json: { error: 'Test Programs refresh unavailable.' } });
    };
    try {
      await github.getByRole('button', { name: 'Check again', exact: true }).click();
      await expect(github.getByText('Checking the account…', { exact: true })).toBeVisible();
      // A row's cells inject layout tabs/newlines into innerText. Preserve the
      // exact DOM-text invariant on both sides, rather than compare innerText
      // with toHaveText's textContent representation.
      const originalNames = await section.getByTestId('programs-table').getByRole('row').allTextContents();
      await page.route(PROGRAMS_READ, failRefresh);
      const stale = section.getByTestId('programs-refresh-error');
      await expect(stale.getByText('Could not refresh — this list may be out of date.', { exact: true })).toBeVisible();
      expect(failures, 'instrument: a later Programs GET really failed').toBeGreaterThan(0);
      expect(await section.getByTestId('programs-table').getByRole('row').allTextContents(),
        'the failed refresh retains every original row, cell and action').toEqual(originalNames);
      await expect(stale.getByRole('button', { name: 'Retry', exact: true })).toBeEnabled();
      // The row-retention assertion is complete. Release before slow evidence
      // capture; reads still fail until the same real Retry step below.
      releaseCheck();
      await programsEvidence(page, info, 'programs-stale-rows');
      failing = false;
      await stale.getByRole('button', { name: 'Retry', exact: true }).click();
      await expect(github.getByText('Connected as octocat', { exact: true })).toBeVisible();
      await expect(stale).toHaveCount(0);
    } finally {
      try { releaseCheck(); }
      finally { await page.unroute(PROGRAMS_READ, failRefresh); }
    }
  });

  test('C-6: a failed immediate switch returns on with Not confirmed and Retry, then saves without a Save bar', async ({ page, programsS1: f }, info) => {
    const loaded = await webChatInitiallyOn(f.gateway);
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
    await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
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

// Part 63, FR-075: the literal commissioned labels are the oracle. Never
// generate cases from entries with a row: missing rows are the reported bug.
test('FR-075: all three Programs search results scroll their own setting into view and mark it current in both motion modes', async ({ page, programsS1: f }, info) => {
  await page.setViewportSize({ width: 1280, height: 600 });
  const catalog = await readPrograms(f.gateway);
  // HTTP-edge fixture only: enough real rendered rows to put the last settings
  // below the fold. S1 permits 32 entries; these are synthetic custom inputs.
  await page.route(PROGRAMS_READ, (route) => route.fulfill({ json: {
    ...catalog, entries: [...catalog.entries, ...Array.from({ length: 30 }, (_, i) => ({
      ...catalog.entries[0], id: `scroll-${i}`, kind: 'custom', display_name: `Scroll program ${i}`,
      program_words: [`scroll${i}`], token_variables: [`SCROLL_${i}_TOKEN`], network_sites: ['api.scroll.example'],
    }))],
  } }));
  // Observe real scrollIntoView receivers; do not replace the browser's scroll.
  await page.addInitScript(() => {
    const receivers: Element[] = [];
    Reflect.set(window, 'r63ScrollReceivers', receivers);
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (...args) { receivers.push(this); return original.apply(this, args); };
  });
  await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
  await expect(page.getByRole('searchbox', { name: 'Search settings', exact: true })).toBeVisible();
  for (const reduce of [false, true]) {
    await page.emulateMedia({ reducedMotion: reduce ? 'reduce' : 'no-preference' });
    for (const label of ['Connected programs', 'Custom programs', 'Programs in web chat']) {
      await test.step(`${label}; reduce=${reduce}`, async () => {
        // Real section navigation on one live document, not six fresh app boots.
        await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Gateway', exact: true }).click();
        await expect(page.getByRole('heading', { name: 'Gateway', level: 2, exact: true })).toBeVisible();
        await page.getByRole('searchbox', { name: 'Search settings', exact: true }).fill(label);
        const result = page.getByTestId('settings-search-results').getByRole('link')
          .filter({ has: page.getByText(label, { exact: true }) });
        await expect(result).toHaveCount(1);
        // Sample real browser motion at the clicked row's first current mark,
        // not after several slow protocol/expectation round trips. No clock,
        // animation, DOM attribute or scroll operation is changed by this probe.
        await page.evaluate(() => {
          const samples = new Map<Element, { animations: number; flashOnce: boolean }>();
          Reflect.set(window, 'r64FlashSamples', samples);
          const observer = new MutationObserver(() => {
            for (const row of document.querySelectorAll('[data-settings-row-target]')) {
              if (samples.has(row)) continue;
              const animations = row.getAnimations();
              samples.set(row, {
                animations: animations.length,
                flashOnce: animations.length === 1 && animations[0].effect?.getTiming().iterations === 1
                  && Number(animations[0].effect?.getTiming().duration) > 0
                  && ['running', 'finished'].includes(animations[0].playState),
              });
            }
          });
          Reflect.set(window, 'r64FlashObserver', observer);
          observer.observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['data-settings-row-target'] });
        });
        await result.click();
        await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
        const witness = label === 'Connected programs'
          ? page.getByRole('heading', { name: label, exact: true })
          : label === 'Custom programs'
            ? page.getByRole('button', { name: 'Add a custom program', exact: true })
            : page.getByRole('switch', { name: WEB_CHAT, exact: true });
        await expect(witness).toBeVisible();
        await expect.soft(page.locator('[data-settings-row-target]'), `FR-075 ${label}: one current row, not section-only navigation`)
          .toHaveCount(1, { timeout: 3000 });
        const facts = await witness.evaluate((own) => {
          const row = own.closest('[data-settings-row]');
          const marked = [...document.querySelectorAll('[data-settings-row-target]')];
          // Locate the setting by its own name, independently of any marker.
          // A mark on the whole section must not credit an off-screen switch.
          const rect = own.getBoundingClientRect();
          const receivers = Reflect.get(window, 'r63ScrollReceivers') as Element[];
          const samples = Reflect.get(window, 'r64FlashSamples') as Map<Element, { animations: number; flashOnce: boolean }>;
          const early = row ? samples.get(row) : undefined;
          (Reflect.get(window, 'r64FlashObserver') as MutationObserver).disconnect();
          return {
            ownRowIsMarked: row !== null && marked.length === 1 && marked[0] === row,
            current: row?.getAttribute('aria-current') === 'true',
            scrolled: row !== null && receivers.some((el) => el === row || row.contains(el)),
            inViewport: rect !== undefined && rect.bottom > 0 && rect.top < innerHeight && rect.right > 0 && rect.left < innerWidth,
            focusOutsideRow: row !== null && !row.contains(document.activeElement),
            animations: early?.animations ?? -1, // missing observation must fail, even under reduced motion
            flashOnce: early?.flashOnce ?? false,
          };
        });
        // Smooth scrolling is asynchronous. Wait for the named control itself
        // to enter the viewport without rounding/scrolling it in the test.
        await expect.soft(witness, `FR-075 ${label}: the setting itself, not just its section, enters the viewport`)
          .toBeInViewport({ timeout: 3000 });
        facts.inViewport = await witness.evaluate((own) => {
          const rect = own.getBoundingClientRect();
          return rect.bottom > 0 && rect.top < innerHeight && rect.right > 0 && rect.left < innerWidth;
        });
        await info.attach(`search-${label}-reduce-${reduce}`, { body: JSON.stringify(facts), contentType: 'application/json' });
        // Per-step structured facts + retained browser trace are the evidence.
        // Avoid six full-page image/ARIA captures of a 32-row catalog: they
        // consume the existing test deadline without adding an assertion.
        expect.soft(facts, `RED FR-075: ${label}'s own setting must scroll/mark, not just open Programs`).toEqual({
          ownRowIsMarked: true, current: true, scrolled: true, inViewport: true, focusOutsideRow: true,
          animations: reduce ? 0 : 1, flashOnce: !reduce,
        });
      });
    }
  }
});

// FR-048/S-128 and S1's error catalog supply the exact reason template.
// R is the only name added to the real /credentials list by our exclusive
// GitHub connection. Never infer its spelling or copy it from the error text.
for (const operation of ['delete', 'add'] as const) {
  test(`S1 FR-048: Keys & secrets ${operation} shows GitHub's ownership refusal and no success notice`, async ({ page, programsS1: f }, info) => {
    const keysBefore = await f.gateway.apiFetch('GET', '/api/v1/credentials');
    expect(keysBefore.status).toBe(200);
    const beforeNames = z.array(z.string()).parse(keysBefore.body); // contract: GET /credentials is string[]
    expect((await f.gateway.apiFetch('PUT', '/api/v1/programs/github/credential', { value: 'tok_valid_12345' })).status).toBe(200);
    await expect.poll(async () => (await githubConnection(f.gateway)).state).toBe('connected');
    const keysAfter = await f.gateway.apiFetch('GET', '/api/v1/credentials');
    expect(keysAfter.status).toBe(200);
    const added = z.array(z.string()).parse(keysAfter.body).filter((key) => !beforeNames.includes(key));
    expect(added, 'S-128 Given: exclusive GitHub connection adds exactly one program reference R').toHaveLength(1);
    const reference = added[0];
    const secrets = await f.gateway.apiFetch('GET', '/api/v1/secrets');
    expect(secrets.status).toBe(200);
    expect(z.array(SecretNameEntry).parse(secrets.body).filter((entry) => entry.reference === reference)
      .map((entry) => entry.kind), 'R is a program secret, not an ordinary key').toEqual(['program']);
    const reason = `${reference} belongs to the program GitHub. Change it in Settings → Programs.`;
    const before = await githubConnection(f.gateway);
    await page.goto(`${f.gateway.baseURL}/#/settings?tab=keys`);
    await expect(page.getByRole('heading', { name: 'Keys & secrets', exact: true, level: 2 })).toBeVisible();
    await expect(page.getByRole('button', { name: `Remove credential ${reference}`, exact: true })).toBeVisible();
    await page.evaluate(() => {
      const notices: string[] = [];
      Reflect.set(window, 'r63CredentialSuccess', notices);
      new MutationObserver(() => {
        for (const node of document.querySelectorAll('[role="status"]')) {
          if (/Credential .* (saved|removed)/.test(node.textContent ?? '')) notices.push(node.textContent ?? '');
        }
      }).observe(document.body, { childList: true, subtree: true, characterData: true });
    });
    const refused = page.waitForResponse((response) => {
      const request = response.request();
      return operation === 'delete'
        ? request.method() === 'DELETE' && new URL(response.url()).pathname === `/api/v1/credentials/${encodeURIComponent(reference)}`
        : request.method() === 'POST' && new URL(response.url()).pathname === '/api/v1/credentials';
    });
    if (operation === 'delete') {
      await page.getByRole('button', { name: `Remove credential ${reference}`, exact: true }).click();
      await page.getByRole('alertdialog').getByRole('button', { name: 'Delete key', exact: true }).click();
    } else {
      await page.getByRole('button', { name: 'Add key', exact: true }).click();
      await page.getByRole('textbox', { name: 'Key name', exact: true }).fill(reference);
      await page.getByLabel('Value', { exact: true }).fill('tok_evil_999999'); // S-128 input, never a real secret
      await page.getByTestId('add-cred-save').click();
      const password = page.getByTestId('reauth-password-input');
      await expect(password).toBeVisible();
      await password.fill(f.gateway.adminPassword);
      await password.press('Enter');
    }
    const response = await refused;
    expect(response.status(), 'S-128: generic credential mutation must be refused').toBe(409);
    expect(ErrorResponse.parse(await response.json()).error, 'S1 exact error catalog; do not derive expected reason from output').toBe(reason);
    const errorNotice = page.locator('[role="alert"]').filter({ has: page.locator('button[aria-label="Dismiss"]') });
    await expect(errorNotice, 'the credential error toast, not the unrelated restart warning, must render').toBeVisible();
    await expect(page.locator('[role="alert"]').filter({ hasText: reason }),
      'RED S1 FR-048: the person must see the program name and Settings → Programs, not a generic refresh/retry').toBeVisible();
    expect(await page.evaluate(() => Reflect.get(window, 'r63CredentialSuccess')), 'S-128 refusal is never success').toEqual([]);
    await expect(page.getByRole('status').filter({ hasText: /Credential .* (saved|removed)/ })).toHaveCount(0);
    expect(await githubConnection(f.gateway), 'S-128: generic mutation leaves the connected account and generation unchanged').toEqual(before);
    expect((await f.gateway.apiFetch('GET', '/api/v1/secrets')).body, 'S-128: program secret metadata is unchanged').toEqual(secrets.body);
    await programsEvidence(page, info, `owned-key-${operation}-refusal`);
  });
}

test('M-1 instrument: an activated real Chromium reload exposes beforeunload to the dialog listener', async ({ page }) => {
  // Controlled page, not a production fault/mutation. Same reload + listener
  // used by C-6, with a known leave question to prove a nonvacuous instrument.
  await page.route('https://r63.invalid/beforeunload', (route) => route.fulfill({ contentType: 'text/html', body:
    '<!doctype html><a href="#activated">Activate reload control</a><script>addEventListener("beforeunload",(event)=>{event.preventDefault();event.returnValue="";});</script>' }));
  const dialogs: string[] = [];
  page.on('dialog', async (dialog) => { dialogs.push(dialog.type()); await dialog.accept(); });
  await page.goto('https://r63.invalid/beforeunload');
  await page.getByRole('link', { name: 'Activate reload control', exact: true }).click();
  expect(await page.evaluate(() => navigator.userActivation.hasBeenActive)).toBe(true);
  await page.reload();
  expect(dialogs, 'known beforeunload must be detected by the instrument used in the no-question test').toEqual(['beforeunload']);
});

test('M-4 C-6: pending Programs save can move directly to Providers with no leave question, and keeps the saved value', async ({ page, programsS1: f }) => {
  const loaded = await webChatInitiallyOn(f.gateway);
  await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
  await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
  const toggle = page.getByRole('switch', { name: WEB_CHAT, exact: true });
  await expect(toggle).toBeChecked();
  const dialogs: string[] = [];
  page.on('dialog', async (dialog) => { dialogs.push(dialog.type()); await dialog.dismiss(); });
  await page.evaluate(() => {
    const seen: string[] = [];
    Reflect.set(window, 'r63PendingUi', seen);
    new MutationObserver(() => {
      if (document.querySelector('[data-testid="settings-save-bar"]')) seen.push('Save bar');
      if (document.querySelector('[role="alertdialog"]')) seen.push('leave question');
    }).observe(document.body, { childList: true, subtree: true });
  });
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  let handled: Promise<void> | undefined;
  const hold = (route: Route) => {
    handled = (async () => { const response = await route.fetch(); await held; await route.fulfill({ response }); })();
    return handled;
  };
  await page.route(PROGRAMS_WRITE, hold);
  try {
    const sent = page.waitForRequest((request) => request.method() === 'PUT' && new URL(request.url()).pathname === '/api/v1/programs/settings');
    let answered = false;
    const reply = page.waitForResponse((response) => response.request().method() === 'PUT' && new URL(response.url()).pathname === '/api/v1/programs/settings')
      .then((response) => { answered = true; return response; });
    await toggle.click();
    expect(ProgramSettingsUpdate.parse((await sent).postDataJSON())).toEqual({ web_chat_allowed: false, revision: loaded.revision });
    await expect(toggle.locator('xpath=ancestor::*[@aria-busy][1]')).toHaveAttribute('aria-busy', 'true');
    await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Providers', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Providers', level: 2, exact: true })).toBeVisible();
    expect(answered, 'premise: section navigation must finish BEFORE the Programs reply').toBe(false);
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    expect(dialogs).toEqual([]);
    expect(await page.evaluate(() => Reflect.get(window, 'r63PendingUi'))).toEqual([]);
    release();
    expect((await reply).status()).toBe(200);
    expect((await readPrograms(f.gateway)).web_chat_allowed).toBe(false);
    await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Programs', exact: true }).click();
    await expect(toggle).not.toBeChecked();
    await expect(page.getByTestId('settings-save-bar')).toHaveCount(0);
  } finally { release(); if (handled) await handled; await page.unroute(PROGRAMS_WRITE, hold); }
});

test.describe('Programs phone touch and reduced motion — FR-070/075', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });
  test('390px narrow list has every real 44x44 action without overflow, and Skeletons stop under reduced motion', async ({ page, programsS1: f }, info) => {
    for (const reduce of [false, true]) {
      await page.emulateMedia({ reducedMotion: reduce ? 'reduce' : 'no-preference' });
      let release!: () => void;
      const held = new Promise<void>((resolve) => { release = resolve; });
      let reads = 0;
      let handled: Promise<void> | undefined;
      const hold = (route: Route) => {
        reads++;
        handled = (async () => { await held; await route.fulfill({ json: programsR63 }); })();
        return handled;
      };
      await page.route(PROGRAMS_READ, hold);
      try {
        // A same-hash goto can stay on the existing document/query cache.
        // Each motion mode must have its OWN unanswered read and Skeletons.
        await page.goto('about:blank');
        await page.goto(`${f.gateway.baseURL}/#/settings?tab=programs`);
        expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches), 'real touch input, not viewport-only').toBe(true);
        await expect(page.getByRole('heading', { name: 'Programs', exact: true, level: 2 })).toBeVisible();
        const skeletons = page.getByTestId('programs-loading').locator('.skeleton-shimmer');
        await expect(skeletons.first()).toBeVisible();
        expect(reads, 'loading premise: exactly one real unanswered read owns this visible Skeleton frame').toBe(1);
        const moving = await skeletons.evaluateAll((elements) => elements.map((element) => ({
          name: getComputedStyle(element).animationName,
          animations: element.getAnimations().map((animation) => ({ duration: Number(animation.effect?.getTiming().duration), iterations: animation.effect?.getTiming().iterations })),
        })));
        expect(moving.length, 'actual visible Programs Skeleton rows must be measured').toBeGreaterThan(0);
        for (const motion of moving) {
          if (reduce) expect(motion, 'FR-075: every real Skeleton stops').toEqual({ name: 'none', animations: [] });
          else {
            expect(motion.name, 'instrument: normal-motion Skeleton genuinely moves').not.toBe('none');
            expect(motion.animations.length).toBeGreaterThan(0);
            expect(motion.animations.every(({ duration }) => duration > 0)).toBe(true);
          }
        }
        await programsEvidence(page, info, `phone-loading-reduce-${reduce}`);
        release();
        const section = page.getByTestId('programs-section');
        const list = section.getByTestId('programs-list');
        await expect(list).toBeVisible();
        await expect(list.getByRole('listitem')).toHaveCount(programsR63.entries.length);
        await expect(section.getByTestId('programs-table')).not.toBeVisible();
        for (const name of ['Replace token', 'Check again', 'Disconnect', 'Paste a token', 'Edit', 'Delete', 'Add a custom program']) {
          await expect(section.getByRole('button', { name, exact: true }).first(), `phone action ${name}`).toBeVisible();
        }
        await expect(section.getByRole('switch', { name: WEB_CHAT, exact: true })).toBeVisible();
        const controls = await section.evaluate(measureFr070TouchTargets);
        const geometry = await section.evaluate((root, controls) => {
          return {
            controls,
            pageWidth: document.documentElement.scrollWidth, viewport: innerWidth,
            listWidth: root.querySelector('[data-testid="programs-list"]')!.scrollWidth,
            listClientWidth: root.querySelector('[data-testid="programs-list"]')!.clientWidth,
            reducedAnimations: root.getAnimations({ subtree: true }).length,
          };
        }, controls);
        await info.attach(`phone-geometry-reduce-${reduce}`, { body: JSON.stringify(geometry), contentType: 'application/json' });
        expect(geometry.controls.length, 'nonempty real narrow list, not the hidden table or an error frame').toBeGreaterThan(0);
        expect(geometry.controls.filter(({ width, height }) => width < 44 || height < 44), 'FR-070: every visible target >=44x44; no rounding up').toEqual([]);
        expect(geometry.pageWidth, 'FR-070: no page horizontal overflow at 390px').toBeLessThanOrEqual(geometry.viewport);
        expect(geometry.listWidth, 'FR-070: no inner-list horizontal overflow').toBeLessThanOrEqual(geometry.listClientWidth);
        if (reduce) expect(geometry.reducedAnimations, 'FR-075: loaded Programs also has no animation under reduce').toBe(0);
        await programsEvidence(page, info, `phone-loaded-reduce-${reduce}`);
      } finally { release(); if (handled) await handled; await page.unroute(PROGRAMS_READ, hold); }
    }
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
