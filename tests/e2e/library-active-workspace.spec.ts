/**
 * RED e2e for the Library active-workspace rule (epic #2082, T-E-01..04).
 * Stubbed model output goes through tests/e2e/fixtures/terminal-outcome-provider.ts;
 * the narration is the only override, the provider's tool round is unchanged.
 *
 * NOT RUN by the test author (RED phase): a run needs a built omnipus binary
 * and, per the 5 Dec rule, the live-model hands-on lane runs on the Fly UAT
 * gateway on the exact cut commit. Following the chat-links.spec.ts precedent,
 * every assertion here is UNVERIFIED until CI (or the UAT lane) runs this spec.
 *
 * Oracles (docs/internal/specs/2082-library-active-workspace-only.md):
 *   T-E-01 / BS-13 — a link to a file of workspace Y from a chat of X ends in
 *     Y: the route is Y's chat route and the file is open in the Library.
 *   T-E-02 / BS-1+BS-8 — the sidebar Library button opens the active
 *     workspace's library: no workspace list renders, and no all-workspaces
 *     control exists above the workspace root.
 *   T-E-03 / BS-19+BS-21 — typed-but-unsent text survives the link switch
 *     under chat X and is back in X's composer when X is opened again.
 *   T-E-04 / BS-28 — a link to a workspace that does not exist changes
 *     nothing and shows the plain unknown-workspace state naming the id.
 *   T-E-05 / BS-37+BS-38 (#1157 US-11, spec §19) — an invalid Library path
 *     shows the existing not-found banner on `#/library` (workspace named
 *     and not) and `#/panel/library`; the root is never shown silently.
 *
 * Test notes: workspaces in this spec are created with a team so the setup
 * offer (FR-047) does not run.
 */
import fs from 'node:fs';
import path from 'node:path';
import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { GatewayProcess } from './fixtures/gateway-process';
import { E2E_MODEL } from './fixtures/e2e-model';
import { chatInput, openSidebar } from './fixtures/selectors';
import { startTerminalOutcomeProvider } from './fixtures/terminal-outcome-provider';
import { createTerminalSession, openTerminalSession } from './fixtures/terminal-outcome-acceptance';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { AgentCreateRequestMain, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
// Repair (this run, reported): the import was '../src/…', which resolves to
// tests/src/… and made the WHOLE spec fail module resolution (playwright
// --list error, red-logs-1157/e2e-parse-preflight.run1.log) — no test in
// this file could ever be collected, CI included. Every sibling spec uses
// the two-level path.
import { Agent, Workspace } from '../../src/lib/api/generated/schemas';

const PLAN_BODY = 'library-active-workspace e2e plan body';

test.use({ storageState: { cookies: [], origins: [] } });
test.setTimeout(240_000);

/** A second workspace (Y) created over the fixture's own API context —
 * always BEFORE the UI login, which replaces the admin's single session
 * token and would strand this fixture's cookie jar. */
async function createWorkspaceY(gw: GatewayProcess, name: string) {
  // FR-047: a workspace created without a team runs a setup-offer turn that
  // would take the stub's single allowed streaming call, so Y gets a team
  // member first — createTerminalSession's own order (acceptance fixture
  // lines 15-27); member creation makes no provider call.
  const memberResult = await gw.apiFetch('POST', '/api/v1/agents', {
    type: 'Main', name: `${name} team`, soul: 'Team member of this workspace.',
    ...e2eAgentModelFields('mock'),
  } satisfies AgentCreateRequestMain);
  expect(memberResult.ok, memberResult.raw).toBe(true);
  const member = Agent.parse(memberResult.body);
  const result = await gw.apiFetch('POST', '/api/v1/workspaces', { name, core_team: [member.id] } satisfies WorkspaceCreateRequest);
  expect(result.ok, result.raw).toBe(true);
  return Workspace.parse(result.body);
}

test('library-active-workspace: a link to a file of workspace Y from a chat of X ends in Y with a Y chat and the file open (BS-13)', async ({ page }) => {
  const mock = await startTerminalOutcomeProvider();
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ apiBase: mock.url, model: E2E_MODEL, adminUsername: 'library-links' });
    const { session } = await createTerminalSession(gw);
    const wsX = session.workspace_id;
    if (!wsX) throw new Error('the chat session has no workspace, so the Library link has nowhere to switch from');
    const wsY = await createWorkspaceY(gw, 'Website API');
    const filePath = path.join(gw.homeDir, 'workspaces', wsY.id, 'work', 'notes', 'plan.md');
    fs.mkdirSync(path.dirname(filePath), { recursive: true });
    fs.writeFileSync(filePath, PLAN_BODY);
    const href = `/#/library?${new URLSearchParams({ workspace: wsY.id, path: 'notes/plan.md' }).toString()}`;
    mock.setNarration(`Here is [the plan](omnipus://file/${wsY.id}/notes/plan.md).`);

    await page.goto(gw.baseURL);
    await expect(page.locator('#login-username')).toBeVisible();
    await page.locator('#login-username').pressSequentially(gw.adminUsername);
    await page.locator('#login-password').pressSequentially(gw.adminPassword);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('#login-username')).toBeHidden();
    await openTerminalSession(page, gw.baseURL, session.id);

    await chatInput(page).fill('Show me the plan.');
    await chatInput(page).press('Enter');
    const link = page.locator('a[data-testid="markdown-link"]');
    await expect(link).toHaveAttribute('href', href);

    // BS-13: the click ends in Y — route AND Library. RED today: the click
    // opens the Library panel for Y but the active workspace and route stay
    // on X, so this URL assertion fails first.
    await link.click();
    await expect(page).toHaveURL(new RegExp(`/#/workspaces/${wsY.id}/chat`));
    // The Library panel context is Y's file, open.
    await expect(page.getByTestId('library-preview-title')).toHaveText('plan.md', { timeout: 20_000 });
    await expect(page.getByTestId('library-preview-pane')).toContainText(PLAN_BODY);
  } finally {
    await mock.close();
    await gw?.stop();
  }
});

test('library-active-workspace: sidebar Library shows no workspace list and no way above the root (BS-1, BS-8)', async ({ page }) => {
  const mock = await startTerminalOutcomeProvider();
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ apiBase: mock.url, model: E2E_MODEL, adminUsername: 'library-links' });
    const { session } = await createTerminalSession(gw);
    const wsX = session.workspace_id;
    if (!wsX) throw new Error('the chat session has no workspace, so the sidebar Library has nothing to scope to');

    await page.goto(gw.baseURL);
    await expect(page.locator('#login-username')).toBeVisible();
    await page.locator('#login-username').pressSequentially(gw.adminUsername);
    await page.locator('#login-password').pressSequentially(gw.adminPassword);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('#login-username')).toBeHidden();
    await openTerminalSession(page, gw.baseURL, session.id);

    // BS-1: the sidebar Library button opens the Library of the ACTIVE
    // workspace.
    await openSidebar(page);
    await page.getByTestId('sidebar-library-button').click();

    // BS-8: no all-workspaces control above the workspace root. RED today:
    // the panel opens at the virtual root, so workspace nodes and the root
    // crumb both render and these count assertions fail first.
    await expect(page.locator('[data-testid^="library-workspace-node-"]')).toHaveCount(0);
    await expect(page.locator('[data-testid="library-crumb-root"]')).toHaveCount(0);
    // The first crumb is the workspace crumb naming the active workspace.
    await expect(page.getByTestId('library-crumb-workspace')).toHaveText('Terminal acceptance');
  } finally {
    await mock.close();
    await gw?.stop();
  }
});

test('library-active-workspace: typed text survives the link switch and comes back (BS-19, BS-21)', async ({ page }) => {
  const mock = await startTerminalOutcomeProvider();
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ apiBase: mock.url, model: E2E_MODEL, adminUsername: 'library-links' });
    const { session } = await createTerminalSession(gw);
    const wsX = session.workspace_id;
    if (!wsX) throw new Error('the chat session has no workspace, so there is no draft to keep');
    const wsY = await createWorkspaceY(gw, 'Website API');
    const filePath = path.join(gw.homeDir, 'workspaces', wsY.id, 'work', 'notes', 'plan.md');
    fs.mkdirSync(path.dirname(filePath), { recursive: true });
    fs.writeFileSync(filePath, PLAN_BODY);
    mock.setNarration(`Here is [the plan](omnipus://file/${wsY.id}/notes/plan.md).`);

    await page.goto(gw.baseURL);
    await expect(page.locator('#login-username')).toBeVisible();
    await page.locator('#login-username').pressSequentially(gw.adminUsername);
    await page.locator('#login-password').pressSequentially(gw.adminPassword);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('#login-username')).toBeHidden();
    await openTerminalSession(page, gw.baseURL, session.id);

    // Precondition (R5 audit F3, r5-audit-chatgpt-2082-2026-12-17.md;
    // reproduced dynamically in reviews-teamc-2082/test-e2e-fix-logs/
    // f3-playwright-red-*.log.txt): the scripted narration only streams when
    // a chat turn is requested — the provider renders `narration` inside its
    // streaming /chat/completions handler (terminal-outcome-provider.ts) and
    // `setNarration` only sets the closure variable — so a fresh session
    // never shows the link. Send a harmless request the same way T-E-01
    // does, then wait for the link it carries. The request text is not an
    // oracle.
    await chatInput(page).fill('Show me the plan.');
    await chatInput(page).press('Enter');
    const link = page.locator('a[data-testid="markdown-link"]');
    await expect(link).toHaveAttribute('href', `/#/library?${new URLSearchParams({ workspace: wsY.id, path: 'notes/plan.md' }).toString()}`);

    // Typed but NOT sent: the draft that must survive under chat X. Typed
    // AFTER the reply link exists, so the draft is the separate unsent text
    // (BS-19). No Enter is pressed — the provider scripts exactly one
    // streaming round (a second call is rejected), and the composer stays
    // editable mid-turn: inputEnabled gates on the WS connection, never on
    // isStreaming (OmnipusComposer.tsx).
    await chatInput(page).fill('draft');
    await link.click();

    // BS-19: the switch happens (RED anchor today — the route never changes).
    await expect(page).toHaveURL(new RegExp(`/#/workspaces/${wsY.id}/chat`));
    // BS-20: exactly one notice names where the draft is kept. The chat
    // title of a fresh session is not pinned by the spec, so the regex
    // anchors on the two spec-fixed parts around it.
    await expect(page.getByText(/Switched to Website API\..*kept there\./)).toHaveCount(1);

    // BS-21: back in X, the composer text is there.
    await page.goto(`${gw.baseURL}/#/workspaces/${wsX}/chat`);
    await expect(chatInput(page)).toBeVisible();
    await expect(chatInput(page)).toHaveValue('draft');
  } finally {
    await mock.close();
    await gw?.stop();
  }
});

test('library-active-workspace: an unknown workspace link shows the plain state (BS-28)', async ({ page }) => {
  const mock = await startTerminalOutcomeProvider();
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ apiBase: mock.url, model: E2E_MODEL, adminUsername: 'library-links' });
    const { session } = await createTerminalSession(gw);
    const wsX = session.workspace_id;
    if (!wsX) throw new Error('the chat session has no workspace, so the unknown-link state has no active workspace to stay on');
    mock.setNarration('Here is [the ghost note](omnipus://file/ws-ghost/notes/x.md).');

    await page.goto(gw.baseURL);
    await expect(page.locator('#login-username')).toBeVisible();
    await page.locator('#login-username').pressSequentially(gw.adminUsername);
    await page.locator('#login-password').pressSequentially(gw.adminPassword);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('#login-username')).toBeHidden();
    await openTerminalSession(page, gw.baseURL, session.id);

    // Precondition (R5 audit F3, r5-audit-chatgpt-2082-2026-12-17.md;
    // reproduced dynamically in reviews-teamc-2082/test-e2e-fix-logs/
    // f3-playwright-red-*.log.txt): the scripted narration only streams when
    // a chat turn is requested (terminal-outcome-provider.ts renders
    // `narration` inside its streaming handler), so this scenario first sends
    // a harmless request the same way T-E-01 does and waits for the ghost
    // link it carries. The request text is not an oracle.
    await chatInput(page).fill('Show me the ghost note.');
    await chatInput(page).press('Enter');
    const link = page.locator('a[data-testid="markdown-link"]');
    await expect(link).toHaveAttribute('href', `/#/library?${new URLSearchParams({ workspace: 'ws-ghost', path: 'notes/x.md' }).toString()}`);
    await link.click();

    // BS-28: no switch (the route never names ws-ghost) and the plain state
    // names the id. RED today: the panel just lists ws-ghost's (empty) root
    // — no sentence anywhere, so this fails first.
    await expect(page.locator('body')).toContainText('This link points to workspace ws-ghost, which does not exist.');
    await expect(page).not.toHaveURL(/ws-ghost/);
    await expect(page.getByRole('button', { name: 'Open the Library of Terminal acceptance' })).toBeVisible();
  } finally {
    await mock.close();
    await gw?.stop();
  }
});

test('library-active-workspace: invalid path on #/library and #/panel/library shows the not-found banner; root is never shown silently (BS-37, BS-38, T-E-05)', async ({ page }) => {
  // #1157 US-11 (spec §19). Oracle: the EXISTING not-found sentence
  // (`"<path>" was not found. Showing the folder that would contain it.`) in
  // the `library-deeplink-unresolved` banner — never the all-workspaces root
  // without a message (FR-021), on both Library addresses that carry a path.
  // SC-008's "the screenshot carries the address bar" is the UAT validator's
  // evidence condition; this spec only drives the two addresses.
  // RED today on the no-workspace arms (spec OPEN-4: US-2 not built) — the
  // all-workspaces root shows instead of the banner.
  const mock = await startTerminalOutcomeProvider();
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ apiBase: mock.url, model: E2E_MODEL, adminUsername: 'library-links' });
    const { session } = await createTerminalSession(gw);
    const wsX = session.workspace_id;
    if (!wsX) throw new Error('the chat session has no workspace, so the invalid-path address has nothing to resolve against');

    await page.goto(gw.baseURL);
    await expect(page.locator('#login-username')).toBeVisible();
    await page.locator('#login-username').pressSequentially(gw.adminUsername);
    await page.locator('#login-password').pressSequentially(gw.adminPassword);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('#login-username')).toBeHidden();
    await openTerminalSession(page, gw.baseURL, session.id);

    // BS-37 (pin): the standalone page with the workspace NAMED.
    await page.goto(`${gw.baseURL}/#/library?${new URLSearchParams({ workspace: wsX, path: 'nope' }).toString()}`);
    await expect(page.getByTestId('library-deeplink-unresolved')).toContainText(
      '"nope" was not found. Showing the folder that would contain it.',
      { timeout: 20_000 },
    );
    await expect(page.locator('[data-testid^="library-workspace-node-"]')).toHaveCount(0);

    // BS-38 (RED today): the full-screen panel with NO workspace in the
    // address — the active workspace must be resolved (US-2) and the banner
    // still shown; the root must not answer silently.
    await page.goto(`${gw.baseURL}/#/panel/library?${new URLSearchParams({ path: 'nope' }).toString()}`);
    await expect(page.getByTestId('library-deeplink-unresolved')).toContainText(
      '"nope" was not found. Showing the folder that would contain it.',
      { timeout: 20_000 },
    );
    await expect(page.locator('[data-testid^="library-workspace-node-"]')).toHaveCount(0);
  } finally {
    await mock.close();
    await gw?.stop();
  }
});
