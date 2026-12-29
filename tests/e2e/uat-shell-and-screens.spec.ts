/**
 * uat-shell-and-screens.spec.ts — UAT group "shell and screens".
 *
 * Two things from `docs/internal/specs/browser-rework-uat-plan.md` that a human
 * tester checked by hand and that must not silently regress:
 *
 *   1. UAT-47 (P1, D1 US-21/AC1–AC3) — adding an agent to a workspace team must
 *      disclose, AT THE POINT OF THE DECISION, that the agent gains the
 *      workspace's live logins. The plan names three silent failures for this
 *      case and each one is asserted against separately below:
 *        - the disclosure appears only AFTER confirming;
 *        - it is a tooltip you have to hover for;
 *        - it describes the MECHANISM ("agents share a browser profile")
 *          instead of the CONSEQUENCE, which is what a non-engineer reads.
 *      A release note is explicitly NOT sufficient, so nothing here reads the
 *      changelog — the oracle is what is on screen before the click lands.
 *
 *   2. "Zero console errors" is a pass criterion for every screen the plan
 *      touches, so the screen walk below asserts it directly.
 *
 *      It deliberately does NOT use `fixtures/console-errors`. That fixture is
 *      a plain (non-`auto`) Playwright fixture, so its listener is attached and
 *      its teardown assertion runs ONLY for a test that names `consoleErrors`
 *      in its arguments. 34 spec files import its `test` export and 2 name the
 *      fixture — for every other one the console gate is dead code that reports
 *      green having watched nothing. Verified on this gateway: the Settings
 *      screen emits 5 `console.error` entries that a test written against that
 *      fixture, but not destructuring it, passes straight through. Rather than
 *      quietly inherit that, this spec collects the messages itself.
 *
 * Oracle note: the disclosure assertions are written from the plan's wording
 * ("act as whoever this workspace is signed in as … including on turns nobody
 * is watching"), NOT from the string in AddAgentPicker.tsx. They are four
 * independent semantic requirements, so a rewrite that keeps the meaning still
 * passes and a rewrite that drops the unattended-turns half still fails.
 */

import { expect, test, type Locator } from '@playwright/test';

import { restoreAdminSession } from './fixtures/admin-api';

const BASE_URL = process.env.OMNIPUS_URL || 'http://localhost:6060';


/**
 * The route this spec asks "is my session usable?".
 *
 * NOT `/api/v1/auth/validate`, which is the obvious choice and cannot see the
 * session at all on an e2e gateway. Those run with `gateway.dev_mode_bypass:
 * true`, and `checkBearerAuth` (pkg/gateway/auth.go) short-circuits to the
 * synthetic `_dev_bypass` identity BEFORE its cookie branch for any request
 * with no `Authorization: Bearer` header — which is every SPA request since
 * ADR-044. Measured against a throwaway gateway seeded from a real e2e home
 * (2026-09-03, bypass on, the CI config):
 *
 *     no cookie at all        → 200  {"username":"_dev_bypass"}
 *     garbage/rotated cookie  → 200
 *     30th call within 1 min  → 429, Retry-After: 60
 *
 * The cookie is never read, so a non-200 there could NEVER have meant "the
 * session is dead" — the only reachable non-200 is `validateLimiter`'s 429
 * (30/min per IP, pkg/gateway/rest_auth.go). That is what actually failed this
 * spec in CI run 33696333101: nine tests in this file passed, two failed
 * claiming a rotated token, and the third attempt passed 2s later with no
 * login in between — which a rotated single-slot hash cannot do, and a
 * draining sliding window does. Reproduced deterministically by exhausting the
 * bucket with 32 curls while the storageState cookie was proven alive.
 *
 * `/api/v1/providers` is `withOptionalAuth` + `requireAuthOutsideOnboarding`,
 * which deliberately does not honour bypass, and it carries no rate limiter
 * (40 consecutive calls, no 429). Measured on the same gateway with bypass
 * ON: no cookie → 401, garbage cookie → 401, real session cookie → 200. It is
 * therefore a real oracle for the session in both bypass modes. It is also the
 * exact route the 2026-08-28 create-agent incident surfaced on, for the same
 * reason.
 */
const SESSION_PROBE_PATH = '/api/v1/providers';

/**
 * Status of `SESSION_PROBE_PATH` for the session this page context carries.
 *
 * Deliberately an IN-PAGE `fetch`, not `page.request.get`. The out-of-band
 * `page.request` version is tidier on paper — its responses never reach the
 * `page.on('response')` listener the console-error tests install — but it made
 * three tests fail: it answers without ever touching the page, so
 * `ensureSession` returned before the SPA on `/#/` had booted, and the caller's
 * next `page.goto` (same document, hash-only change) then raced the router's
 * mount and lost. The app landed on its default workspace Chat route and every
 * screen assertion timed out looking for a screen it never navigated to.
 * An in-page `fetch` has to wait for the page's JS execution context, which is
 * the readiness barrier this function has always implicitly provided.
 */
async function probeSession(page: import('@playwright/test').Page): Promise<number> {
  return page.evaluate(async (path) => {
    const res = await fetch(path, { credentials: 'include' });
    return res.status;
  }, SESSION_PROBE_PATH);
}

/**
 * Guard the session every assertion in this file depends on — and when it is
 * not usable, report WHAT WAS OBSERVED, never a mechanism this spec did not
 * measure.
 *
 * `landingUrl` exists so a caller can BOOT THE APP AT THE SCREEN IT WANTS
 * instead of booting at `/#/` and then changing the hash. That second step is
 * the one that made UAT-47 (a) and (b) intermittently red, and it is worth
 * stating precisely because it presents as an ordinary "the element was slow"
 * timeout and is not one.
 *
 * From the trace of CI run 33702392958 (both tests, 20.6s, `element(s) not
 * found` for team-add-agent):
 *
 *   t+206ms  the "/" route's lazy chunk (DefaultWorkspaceRedirect) arrives
 *   t+237ms  this spec's GET /api/v1/workspaces
 *   t≈240ms  the hash is set to …/team
 *   t+315ms  the app shell mounts and issues GET /workspaces?status=active
 *   t+461ms  the workspace LAYOUT chunk loads
 *   t+525ms  the workspace CHAT chunk loads
 *
 * `workspaces._workspaceId.team-*.js` is never requested at all, and the
 * recorded page URL goes `#/` → `#/workspaces/<id>/chat` with no Team in
 * between. So the router never started the Team navigation: the fragment
 * change was lost while the router was still completing its first load, and
 * the front door at "/" (DefaultWorkspaceRedirect resolves the default
 * workspace and then `navigate(..., { replace: true })`s to its Chat tab) then
 * rewrote the URL. The tests were not slow — they were on a different screen,
 * and no assertion in them could say so.
 *
 * Passing the target here makes that screen the router's INITIAL location, so
 * there is no in-flight boot navigation to lose and nothing for the front door
 * to supersede. It also costs nothing: it is the same single document load the
 * test already paid for, at a different URL. Loading `/#/` first and reloading
 * or bouncing through `about:blank` would work too, but it doubles the SPA
 * boots and each boot spends one request against `/api/v1/auth/validate`,
 * whose per-IP limiter (30/min) this suite already runs close to — measured:
 * adding one extra boot per test produced `429 /api/v1/auth/validate` on the
 * screen-walk tests within two passes of this file.
 *
 * This is a workaround in the test for a defect in the app, and it is
 * deliberately not disguised as anything else: a client-side navigation that
 * lands while the router is still booting is dropped, and the user is silently
 * moved to the default workspace's Chat tab instead of where they asked to go. The previous version of this function named one specific cause (a
 * concurrent login rotating the single-slot `session_token_hash`) that it had
 * no way to detect and that was not, in fact, what was happening; a confident
 * wrong diagnosis sends the next reader down the wrong path.
 */
async function ensureSession(
  page: import('@playwright/test').Page,
  landingUrl: string = `${BASE_URL}/#/`,
): Promise<void> {
  await page.goto(landingUrl);
  const before = await probeSession(page);
  if (before === 200) return;

  // Re-arm from the SHARED storageState rather than logging in. A login here
  // would re-mint the single slot and kill the next spec's cookie in turn —
  // the crosstalk scripts/check-e2e-login-crosstalk.sh exists to stop, and the
  // cause of the 2026-08-28 create-agent incident. Copying the file forward
  // recovers the recoverable case (this context is stale, the file on disk was
  // rewritten by auth.spec.ts's afterAll) and mints nothing.
  await restoreAdminSession(page);
  await page.reload();
  const after = await probeSession(page);
  if (after === 200) return;

  // Everything below is an observation or a named possibility — no cause is
  // asserted, because this spec cannot distinguish between them.
  const reading =
    `GET ${SESSION_PROBE_PATH} answered ${before}, and ${after} after re-applying the ` +
    'cookies from the shared storageState file (which mints nothing).';
  const meaning =
    after === 401
      ? 'A 401 means the gateway did not accept this cookie. This spec cannot tell you why. ' +
        'Candidates, in the order worth checking: the cookie expired (24 h max-age, ' +
        'middleware.SessionCookieMaxAge); another login as the same admin re-minted the ' +
        'single-slot session_token_hash (HandleLogin, pkg/gateway/rest_auth.go) — real, but ' +
        'only if something actually logged in, so check the gateway log before assuming it; ' +
        'or the gateway is running against a different OMNIPUS_HOME than global-setup ' +
        'onboarded.'
      : after === 429
        ? 'A 429 is the per-IP rate limiter refusing the probe, NOT a verdict on the session. ' +
          'Re-run; if it persists, the suite is outrunning that route\'s budget.'
        : 'That status is neither 200 nor an authentication answer — treat it as the gateway ' +
          'being unhealthy and check its log before touching this spec.';

  throw new Error(
    `BLOCKED: this spec's admin session is not usable. ${reading} ${meaning} ` +
      'Whatever the cause: do NOT log in from a spec — that re-mints the single slot and ' +
      'breaks the next spec in turn (scripts/check-e2e-login-crosstalk.sh enforces this).',
  );
}

/**
 * Resolve a workspace id to drive against — the default one always exists.
 *
 * Out of band via `page.request` (which shares the context's cookie jar), NOT
 * an in-page `fetch`, because the caller needs the id BEFORE it has a page to
 * evaluate in: the id is what builds the URL the app boots at. See
 * ensureSession's `landingUrl` note for why that ordering matters.
 *
 * The in-page/out-of-band distinction that bit `probeSession` does not apply
 * here. There, `page.request` removed a readiness barrier the caller depended
 * on; here nothing is waiting on the page, and the very next step is a full
 * document load.
 */
async function defaultWorkspaceId(page: import('@playwright/test').Page): Promise<string> {
  const res = await page.request.get(`${BASE_URL}/api/v1/workspaces`);
  if (!res.ok()) {
    // This now runs BEFORE ensureSession (the id is what builds the URL the
    // app boots at), so it is the first thing a dead session hits — say so,
    // rather than leaving a bare status code where ensureSession's BLOCKED
    // message used to be the reader's first signal.
    throw new Error(
      `GET /api/v1/workspaces → ${res.status()}. This runs before ensureSession, so a 401 here ` +
        "means the same thing its BLOCKED message describes: the gateway did not accept this " +
        "run's session cookie. Read that message's candidate list rather than assuming a cause; " +
        'a 429 is the per-IP rate limiter and not an auth verdict.',
    );
  }
  const rows = (await res.json()) as Array<{ id: string; is_default?: boolean }>;
  const row = rows.find((w) => w.is_default) ?? rows[0];
  if (!row) throw new Error('no workspace exists to drive the Team tab against');
  return row.id;
}

/**
 * Assert the app is on the screen the test asked for, before waiting on
 * anything inside it — so a repeat of the dropped-navigation failure reads as
 * "the app navigated somewhere else" rather than "an element did not appear".
 */
async function expectOnPath(
  page: import('@playwright/test').Page,
  hashPath: string,
): Promise<void> {
  await expect(
    page,
    `the app is not on ${hashPath} — see ensureSession's landingUrl note: a client-side ` +
      'navigation that lands while the router is still booting is dropped, and the front-door ' +
      'redirect sends the page to the default workspace Chat tab',
  ).toHaveURL(new RegExp(`#${hashPath.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(?:[?/]|$)`), {
    timeout: 20_000,
  });
}

/**
 * Wave 3 (side-panel-shell-spec.md §10, FR-007/SP-40, §8.2): Chat is
 * the base route; Team/Tasks/Calendar are panels, not separate pages.
 * Assert the complete address, including the expected workspace and search,
 * so a wrong workspace, wrong panel or extra search value cannot pass.
 */
async function expectWorkspacePanel(
  page: import('@playwright/test').Page,
  wsId: string,
  panelId: 'team' | 'tasks' | 'calendar',
) {
  await expect(
    page,
    `expected workspace ${wsId} Chat with exactly panel=${panelId}`,
  ).toHaveURL(`${BASE_URL}/#/workspaces/${wsId}/chat?panel=${panelId}`, {
    timeout: 20_000,
  });

  const title = { team: 'Team', tasks: 'Tasks', calendar: 'Calendar' }[panelId];
  const panel = page.getByRole('complementary', { name: title, exact: true });
  await expect(panel, `${title} panel must render, not just its URL parameter`).toBeVisible({
    timeout: 20_000,
  });
  return panel;
}

/** Open the real Team toggle, with Chat underneath (FR-007/SP-40). */
async function openTeamPanel(page: import('@playwright/test').Page, wsId: string) {
  await ensureSession(page, `${BASE_URL}/#/workspaces/${wsId}/chat`);
  await expect(page).toHaveURL(`${BASE_URL}/#/workspaces/${wsId}/chat`, {
    timeout: 20_000,
  });
  await expect(page.getByTestId('workspace-tab-strip')).toBeAttached({ timeout: 20_000 });

  // Close the nav drawer BEFORE opening Team. Escape inside the Team panel
  // now closes the panel itself (US-1.3), unlike the retired Team page.
  await page.keyboard.press('Escape');
  const teamToggle = page.getByTestId('workspace-tab-team');
  if (await teamToggle.isVisible()) {
    await teamToggle.click();
  } else {
    // R44: the workspace name itself opens the compact panels menu.
    const nameMenu = page.getByTestId('workspace-name-button');
    await expect(nameMenu).toHaveAttribute('aria-label', 'Open panels menu');
    await nameMenu.click();
    await page.getByTestId('workspace-view-switcher-team').click();
  }
  await expect(teamToggle).toHaveAttribute('aria-pressed', 'true');
  const team = await expectWorkspacePanel(page, wsId, 'team');
  await expect(team.getByTestId('team-add-agent-menu')).toBeVisible({ timeout: 20_000 });
}

/** Open Add agent → Add an existing agent; return the actual picker popover. */
async function openAddAgentPicker(page: import('@playwright/test').Page, wsId: string) {
  const team = await expectWorkspacePanel(page, wsId, 'team');
  const addAgent = team.getByTestId('team-add-agent-menu');
  await expect(addAgent).toBeVisible({ timeout: 20_000 });
  await addAgent.click();
  await page.getByRole('menuitem', { name: 'Add an existing agent', exact: true }).click();

  const popover = page.locator('[data-radix-popper-content-wrapper]').last();
  await expect(popover).toBeVisible({ timeout: 10_000 });
  return popover;
}

// ── UAT-47 ────────────────────────────────────────────────────────────────────

test('UAT-47 (a) the add-agent control discloses the live-login grant before anything is confirmed', async ({
  page,
}) => {
  const wsId = await defaultWorkspaceId(page);

  // Silent failure #1, first half: the Team tab must not be relying on a
  // disclosure that is only reachable after the roster has already changed.
  // Before the picker is even opened there is nothing to read — which is fine,
  // and is exactly why the text has to be IN the picker.
  await openTeamPanel(page, wsId);
  await expectWorkspacePanel(page, wsId, 'team');
  await expect(page.getByTestId('team-add-agent-menu')).toBeVisible({ timeout: 20_000 });

  const popover = await openAddAgentPicker(page, wsId);
  const disclosure = popover.getByTestId('team-add-agent-disclosure').getByText(/this workspace/i).first();
  await expect(
    disclosure,
    'no disclosure at all in the add-agent picker (UAT-47 silent failure #3)',
  ).toBeVisible({ timeout: 10_000 });

  const text = ((await disclosure.textContent()) ?? '').toLowerCase();

  // Four independent semantic requirements from the plan's expected result.
  expect(text, 'disclosure does not mention the workspace browser').toMatch(/browser/);
  expect(text, 'disclosure does not say the browser stays signed in').toMatch(
    /signed in|logged in|logins/,
  );
  expect(
    text,
    'disclosure describes the mechanism but not the consequence — it must say the agent can ACT AS ' +
      'whoever the workspace is signed in as (UAT-47 silent failure #2)',
  ).toMatch(/act as|acts as|acting as/);
  expect(
    text,
    'disclosure omits the unattended half — scheduled/background turns are the part an operator ' +
      'cannot otherwise see (UAT-47 silent failure #2)',
  ).toMatch(/nobody is watching|unattended|background|scheduled/);
});

test('UAT-47 (b) the disclosure is plain text in the picker, not a tooltip and not gated on a hover', async ({
  page,
}) => {
  const wsId = await defaultWorkspaceId(page);
  await openTeamPanel(page, wsId);
  const popover = await openAddAgentPicker(page, wsId);

  const disclosure = popover.getByTestId('team-add-agent-disclosure').getByText(/act as whoever|acts as whoever/i).first();
  await expect(disclosure).toBeVisible({ timeout: 10_000 });

  // Silent failure #1, second half + the tooltip failure. A tooltip is rendered
  // on demand and carries tooltip semantics; a disclosure the operator is meant
  // to read before deciding must be laid out, non-empty and on screen with no
  // pointer anywhere near it. Playwright has not hovered anything at this point.
  const role = await disclosure.evaluate((el) => el.closest('[role]')?.getAttribute('role') ?? '');
  expect(role, 'the disclosure is inside a tooltip — it must be plain text in the picker').not.toBe(
    'tooltip',
  );

  const box = await disclosure.boundingBox();
  expect(box, 'the disclosure has no layout box').not.toBeNull();
  expect(box!.width, 'the disclosure is collapsed to zero width').toBeGreaterThan(0);
  expect(box!.height, 'the disclosure is collapsed to zero height').toBeGreaterThan(0);

  // …and it is above the agent list, i.e. read before a name is picked, not
  // tucked underneath it where the choice has already been made.
  const firstOption = popover.getByRole('option').or(popover.locator('[data-agent-id]')).first();
  if (await firstOption.count()) {
    const optionBox = await firstOption.boundingBox();
    if (optionBox) {
      expect(
        box!.y,
        'the disclosure sits below the agent list — the operator picks first and reads after',
      ).toBeLessThanOrEqual(optionBox.y);
    }
  }
});

// ── Screen walk: every screen the plan touches, zero console errors ───────────

const SCREENS: ReadonlyArray<{ name: string; path: string; expect: RegExp; expectAlso?: RegExp }> = [
  // WU-11 (FR-108): the Agents screen is retired — the walk covers the
  // surviving screens.
  // Skills & Tools #1963 re-aim: the old subtitle "Manage agent capabilities"
  // is gone. The screen identity marker is the spec-pinned tab label of the
  // redesigned page (S-45, spec lines 1697-1704: "Skills 53", "External tools
  // (MCP) 86", "Omnipus tools 114" — the count span is conditional, so only
  // the fixed words are matched).
  { name: 'Skills & Tools', path: '/#/skills', expect: /External tools \(MCP\)/i },
  { name: 'Connectors', path: '/#/connectors', expect: /Connect Telegram, Discord, Slack/i },
  // FR-003 (#2082): the Library opens directly on the active workspace, so
  // the old `/items/i` marker — a workspace-LIST row ("N items") — is never
  // shown. CA 19:48Z 17 Dec: require the active workspace's name
  // ("My Workspace" — the seeded default, tests/e2e/fixtures/selectors.ts,
  // rendered as the Library's workspace crumb,
  // src/components/library/LibraryExplorer.tsx) AND this fixture's
  // empty-state text ("No files in this workspace yet.", LibraryExplorer.tsx
  // root-listing branch) — not the search box, which would pass even if the
  // wrong workspace opened. expectAlso is the loop's second text assertion.
  { name: 'Library', path: '/#/library', expect: /My Workspace/i, expectAlso: /No files in this workspace yet\./i },
  { name: 'Profile', path: '/#/profile', expect: /Your personal preferences/i },
  { name: 'Settings', path: '/#/settings', expect: /^Settings$/ },
];

/**
 * Routes `RequireNotBypass` answers 503 on while `gateway.dev_mode_bypass` is
 * on — which it is on every throwaway test home and on no production install.
 * They surface as "Failed to load resource" console errors whose text names no
 * URL, so they are correlated by response rather than matched by text: a 503,
 * 401 or 500 from anywhere else still fails the screen.
 */
const BYPASS_GUARDED = [
  '/api/v1/performance',
  '/api/v1/gateway/god-mode',
  // The skill-trust read left this list with its endpoint (Skills & Tools C-22
  // row 6, S-101). Its replacement, GET /api/v1/security/permissions, is served
  // under authentication only, so a 503 from it is a failure, not an allowance.
  '/api/v1/providers/default-model',
  '/api/v1/providers/image-model',
  '/api/v1/providers/image-models',
  '/api/v1/config/pending-restart',
];

for (const screen of SCREENS) {
  test(`shell: ${screen.name} renders and logs no console errors`, async ({ page }) => {
    const consoleErrors: string[] = [];
    const failedURLs: string[] = [];
    page.on('console', (msg) => {
      if (msg.type() !== 'error') return;
      if (/WebSocket|reconnect/i.test(msg.text())) return; // allowed by the plan
      consoleErrors.push(msg.text());
    });
    page.on('response', (res) => {
      if (res.status() >= 400) failedURLs.push(`${res.status()} ${new URL(res.url()).pathname}`);
    });

    // Boot AT the screen rather than at "/#/" and then changing the hash — the
    // dropped-navigation defect in ensureSession's landingUrl note would show
    // up here as the screen's heading never appearing while the app sits on
    // the default workspace's Chat tab.
    await ensureSession(page, `${BASE_URL}${screen.path}`);
    await expectOnPath(page, screen.path.replace(/^\/#/, ''));
    if (screen.name === 'Settings') {
      // FR-001: the old subtitle is gone. Require the real page title AND
      // selected section content, not a coincidental Settings menu label.
      await expect(page.getByRole('heading', { name: 'Settings', exact: true, level: 2 })).toBeVisible({ timeout: 20_000 });
      await expect(page.getByRole('navigation', { name: 'Settings sections' })).toBeVisible();
      await expect(page.locator('#settings-content').getByRole('heading', { name: 'Providers', exact: true, level: 2 })).toBeVisible();
    } else {
      await expect(page.getByText(screen.expect).first()).toBeVisible({ timeout: 20_000 });
      if (screen.expectAlso) {
        await expect(page.getByText(screen.expectAlso).first()).toBeVisible({ timeout: 20_000 });
      }
    }
    // Settle: these screens fire their data fetches after first paint, so an
    // assertion that returns the moment the heading appears tears the page down
    // before a failing request can reach the console.
    await page.waitForLoadState('networkidle').catch(() => undefined);
    await page.waitForTimeout(3_000);

    // Anything the browser logged that is not a failed network resource is an
    // outright defect — an exception, a React error, a dropped zod payload.
    const scriptErrors = consoleErrors.filter((t) => !/Failed to load resource/i.test(t));
    expect(scriptErrors, `${screen.name}: console errors`).toEqual([]);

    // Every failed resource must be one of the bypass-guarded admin routes.
    const unexpected = failedURLs.filter(
      (entry) => !BYPASS_GUARDED.some((route) => entry.endsWith(route)),
    );
    expect(
      unexpected,
      `${screen.name}: failing requests that the dev_mode_bypass guard does not explain. ` +
        `Read the status: a 401 means the gateway refused this run's session cookie on that ` +
        `route (ensureSession's BLOCKED message lists the candidate causes — do not assume ` +
        `one); a 429 is a per-IP rate limiter, not an auth verdict; a 5xx is the screen's own ` +
        `defect.`,
    ).toEqual([]);
  });
}

test('shell: the workspace tabs the plan drives all render', async ({ page }) => {
  const wsId = await defaultWorkspaceId(page);
  // Boot at the first tab. The remaining hops are hash changes on a fully
  // booted router, which is the case that has never been in doubt — only a
  // navigation that lands DURING the initial load is dropped.
  await ensureSession(page, `${BASE_URL}/#/workspaces/${wsId}/chat`);

  // Per-tab locator factories rather than bare text regexes: the chat tab's
  // marker is a ROLE, not a string. FR-008 (founder amendment 2026-10-11)
  // renamed the chat header to "<Agent> - Main Session"
  // (src/lib/nav/sessionDisplayTitle.ts::sessionDisplayTitle) and the welcome
  // heading splits "Welcome to" across the wordmark element, so the old
  // /Main chat|Message|Welcome to omnipus/ text probe matched nothing and the
  // tab read as "not rendered" while it was up. The composer — explicit
  // role="combobox", aria-label="Message input" (ChatScreen.tsx
  // OmnipusComposer; the same accessible name fixtures/selectors.ts's
  // chatInput contract relies on) — renders ONLY inside a mounted ChatScreen:
  // the tab's loading state replaces the screen outright, and a history-fetch
  // failure renders "Could not load messages." instead of the whole thread +
  // composer subtree. So visibility still proves exactly the old intent: the
  // chat tab rendered real chat UI. It cannot match an error page.
  const tabMarkers: Array<[string, () => Locator]> = [
    ['chat', () => page.getByRole('combobox', { name: 'Message input' })],
    ['board', () => page.getByText(/Team Task Backlog|No tasks yet/i)],
    ['calendar', () => page.getByText(/No scheduled items|Today/i)],
    ['team', () => page.getByText(/Team & delegation/i)],
    ['settings', () => page.getByText(/Workspace settings/i)],
  ];
  for (const [tab, marker] of tabMarkers) {
    await page.goto(`${BASE_URL}/#/workspaces/${wsId}/${tab}`);
    await expect(marker().first(), `workspace ${tab} tab did not render`).toBeVisible({
      timeout: 20_000,
    });
  }
});

test('shell: the retired Command Center surfaces stay retired (plan N-14)', async ({ page }) => {
  const wsId = await defaultWorkspaceId(page);
  // N-14 + wave 3: the retired routes redirect through Board/Calendar to the
  // SAME default workspace's Chat with its Tasks/Calendar panel open.
  // Boot at /#/tasks so the redirect is exercised from the initial location.
  await ensureSession(page, `${BASE_URL}/#/tasks`);
  const tasks = await expectWorkspacePanel(page, wsId, 'tasks');
  await expect(tasks.getByRole('heading', { name: 'Team Task Backlog', exact: true })).toBeVisible({
    timeout: 20_000,
  });
  await expect(page.getByText('Command Center', { exact: true })).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Schedules', exact: true })).toHaveCount(0);

  await page.goto(`${BASE_URL}/#/automations`);
  const calendar = await expectWorkspacePanel(page, wsId, 'calendar');
  const today = calendar.getByTestId('calendar-today');
  await expect(today).toBeVisible({ timeout: 20_000 });
  await expect(today).toHaveText('Today');
  await expect(page.getByText('Command Center', { exact: true })).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Schedules', exact: true })).toHaveCount(0);
});
