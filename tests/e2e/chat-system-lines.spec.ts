// Chat system lines, end to end (notifications spec §11, scenarios S-50 to
// S-53, S-55, S-58, S-107, S-124 and S-130; test plan T-34). Each test starts
// its own gateway against a process-edge scripted model; every key is made up.
//
// Quoted provider words may be drawn by the browser (a `<q>` element), which
// DOM text does not contain, so the quote marks are optional in the patterns.

import { expect, type Page, type WebSocketRoute } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import { Agent, NotificationList, Session, Workspace } from '../../src/lib/api/generated/schemas';
import type {
  AgentCreateRequestMain, SessionCreateRequest, WorkspaceCreateRequest,
} from '../../src/lib/api/generated/openapi-types';
import { test } from './fixtures/console-errors';
import { chooseLevel } from './fixtures/detail-level';
import { chatInput, waitForConnected } from './fixtures/selectors';
import { freshChat, openSessionByDeepLink } from './fixtures/session-setup';
import { GatewayProcess } from './fixtures/gateway-process';
import { openSignedIn, startScriptedModel, type ScriptedModel, type ScriptedReply } from './fixtures/scripted-model';

test.setTimeout(300_000);

const MODEL = 'mock-model-a';
const BACKUP = 'mock-model-b';
const KEY = 'sk-or-v1-0123456789abcdef';
const ANSWER = 'The scripted model answered.';
const OFFLINE = /Can.t reach the server right now\. This page reconnects on its own when it.s back\./;
const AGENTS_AT_WORK = /agents? (are|is|keep)s? (still )?working/i;
// §13.2: the final line names the host only, never the port or a login.
const FINAL_REFUSED = /I couldn.t reach OpenRouter \(127\.0\.0\.1\): connection refused\. Fix: check your network or proxy\./;
// Made up, like every credential these specs use.
const LOGIN_USER = 'probe-user';
const LOGIN_PASSWORD = 'made-up-password';

async function isolated(
  models: string[],
  script: Parameters<typeof startScriptedModel>[1],
  run: (gateway: GatewayProcess, model: ScriptedModel) => Promise<void>,
): Promise<void> {
  const model = await startScriptedModel(models, script);
  let gateway: GatewayProcess | undefined;
  try {
    gateway = await GatewayProcess.start({ apiBase: model.url, model: MODEL, adminPassword: 'admin1234' });
    await run(gateway, model);
  } finally {
    if (gateway) await gateway.stop();
    await model.close();
  }
}

async function openChat(page: Page): Promise<void> {
  await expect(chatInput(page)).toBeVisible({ timeout: 15_000 });
  await waitForConnected(page);
  await freshChat(page);
}

async function send(page: Page, text: string): Promise<void> {
  await chatInput(page).fill(text);
  await chatInput(page).press('Enter');
}

test('S-50 and S-55: a rejected key shows one line with the provider\'s words, live and after reload', async ({ page }) => {
  const line = /OpenRouter rejected the API key: [“"]?Incorrect API key provided: \[redacted\][”"]?\. Update the key in Settings → Providers\./;
  await isolated([MODEL], () => (
    { status: 401, body: { error: { message: `Incorrect API key provided: ${KEY}` } } }
  ), async (gateway) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    await send(page, 'Say hello.');
    // §11.2: a rejected key's action is "Open provider settings".
    const openProviderSettings = page.getByRole('button', { name: 'Open provider settings' })
      .or(page.getByRole('link', { name: 'Open provider settings' }));
    await expect(page.getByText(line)).toHaveCount(1, { timeout: 60_000 });
    await expect(openProviderSettings).toBeVisible();
    await expect(page.locator('body')).not.toContainText(KEY);

    const centre = await page.request.get(`${gateway.baseURL}/api/v1/notifications`);
    const { items } = NotificationList.parse(await centre.json());
    expect(items.filter((item) => item.type === 'provider_error'), 'one account-level entry').toHaveLength(1);

    await page.reload();
    await expect(page.getByText(line)).toHaveCount(1, { timeout: 30_000 });
    await expect(openProviderSettings).toBeVisible();
  });
});

test('S-51 and S-52: a refused connection shows the retry line, and after recovery only Verbose and Debug keep a resolved line', async ({ page }) => {
  await isolated([MODEL], () => ({ answer: ANSWER }), async (gateway, model) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    await model.refuse();
    await send(page, 'Say hello.');
    // §7.4: the retry clause shows the countdown as m:ss, for example 0:08;
    // the "8 s" examples elsewhere in the spec only illustrate the slot.
    const retrying = /I can.t reach OpenRouter: connection refused\. Retrying in \d+:[0-5]\d \(attempt 2 of \d+\)…/;
    await expect(page.getByText(retrying).first()).toBeVisible({ timeout: 60_000 });
    // S-52: the provider answers on attempt 3, so two retries came before it.
    await expect(page.getByText(/\(attempt 3 of \d+\)/).first()).toBeVisible({ timeout: 30_000 });
    await model.listen();
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 120_000 });
    // Normal is the default level: no connection line remains.
    await expect(page.getByText(/can.t reach OpenRouter/)).toHaveCount(0);

    // Verbose shows one resolved line, also after a reload (S-55); Normal hides it.
    const restored = page.getByText(/Connection to OpenRouter restored after 2 retries \(\d+(\.\d+)? s\)\./);
    await expect(restored).toHaveCount(0);
    await chooseLevel(page, gateway, 'Verbose');
    await expect(restored).toHaveCount(1, { timeout: 30_000 });
    await page.reload();
    await expect(restored).toHaveCount(1, { timeout: 30_000 });
    await chooseLevel(page, gateway, 'Debug');
    await expect(restored.first()).toBeVisible({ timeout: 30_000 });
    await chooseLevel(page, gateway, 'Normal');
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 30_000 });
    await expect(restored).toHaveCount(0);
  });
});

test('S-58: when the retries run out the line names the host and one fix, never the internet', async ({ page }) => {
  await isolated([MODEL], () => ({ answer: ANSWER }), async (gateway, model) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    await model.refuse();
    await send(page, 'Say hello.');
    await expect(page.getByText(FINAL_REFUSED)).toBeVisible({ timeout: 240_000 });
    await expect(page.locator('body')).not.toContainText(/internet/i);
  });
});

test('S-58: an address with a port and a login shows the host alone', async ({ page }) => {
  await isolated([MODEL], () => ({ answer: ANSWER }), async (gateway, model) => {
    const { host, port } = new URL(model.url);
    // Setup refuses a login in the address, so it is added to the stored one
    // while the gateway is down.
    await gateway.kill9();
    gateway.assertStoppedForFixture();
    const configPath = path.join(gateway.homeDir, 'config.json');
    let rewritten = 0;
    const config: unknown = JSON.parse(fs.readFileSync(configPath, 'utf8'), (key, value: unknown) => {
      if (key !== 'api_base' || typeof value !== 'string' || !value.includes(`//${host}`)) return value;
      rewritten += 1;
      return value.replace(`//${host}`, `//${LOGIN_USER}:${LOGIN_PASSWORD}@${host}`);
    });
    expect(rewritten, 'a stored provider address now carries the login').toBeGreaterThan(0);
    fs.writeFileSync(configPath, JSON.stringify(config, null, 2), { mode: 0o600 });
    await gateway.restart();

    await openSignedIn(page, gateway);
    await openChat(page);
    // The address with the login still reaches the scripted model.
    await send(page, 'Say hello.');
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 60_000 });
    await model.refuse();
    await send(page, 'Say hello again.');
    await expect(page.getByText(FINAL_REFUSED)).toBeVisible({ timeout: 240_000 });
    const body = page.locator('body');
    await expect(body).not.toContainText(`:${port}`);
    await expect(body).not.toContainText(LOGIN_USER);
    await expect(body).not.toContainText(LOGIN_PASSWORD);
  });
});

test('S-107 and S-66: each backup-model note keeps the cause of its own switch, at Verbose, and hides at Normal', async ({ page }) => {
  const script = (call: { model: string; prompt: string }): ScriptedReply => {
    if (call.model === BACKUP) return { answer: `Backup answer to: ${call.prompt}` };
    return call.prompt.includes('First')
      ? { status: 503, body: { error: { message: 'overloaded' } } }
      : { status: 429, body: { error: { message: 'rate limit exceeded' } } };
  };
  // Only the backup-model notes on screen; a retry record may quote the same words.
  const notes = page.getByTestId('provider-fallback-note').filter({ visible: true });
  const expectNotes = async () => {
    await expect(notes).toHaveCount(2, { timeout: 30_000 });
    for (const [index, quote] of [/overloaded/, /rate limit exceeded/].entries()) {
      await expect(notes.nth(index)).toContainText(quote);
      await expect(notes.nth(index), 'the note names both models').toContainText(MODEL);
      await expect(notes.nth(index), 'the note names both models').toContainText(BACKUP);
    }
  };
  await isolated([MODEL, BACKUP], script, async (gateway, model) => {
    const made = await gateway.apiFetch('POST', '/api/v1/agents', {
      type: 'Main', name: 'Backup model user', soul: 'Answer briefly.',
      provider: 'openrouter', model: MODEL, fallback_models: [{ provider: 'openrouter', model: BACKUP }],
    } satisfies AgentCreateRequestMain);
    expect(made.status, made.raw).toBe(201);
    const agent = Agent.parse(made.body);
    const workspace = await gateway.apiFetch('POST', '/api/v1/workspaces', {
      name: 'Backup model test', core_team: [agent.id],
    } satisfies WorkspaceCreateRequest);
    expect(workspace.status, workspace.raw).toBe(201);
    const session = await gateway.apiFetch('POST', '/api/v1/sessions', {
      type: 'chat', agent_id: agent.id, workspace_id: Workspace.parse(workspace.body).id,
    } satisfies SessionCreateRequest);
    expect(session.status, session.raw).toBe(201);
    await openSignedIn(page, gateway);
    await openSessionByDeepLink(page, Session.parse(session.body).id, gateway.baseURL);
    await waitForConnected(page);
    // §12.2 row L8 (D75): after the reply ends the note is a Verbose line.
    await chooseLevel(page, gateway, 'Verbose');
    await waitForConnected(page);
    await send(page, 'First question.');
    await expect(page.getByText('Backup answer to: First question.')).toBeVisible({ timeout: 120_000 });
    await expect(notes).toHaveCount(1);
    await expect(notes.first()).toContainText(/overloaded/);
    // The first failure put the first model into its cooldown (60 s after one
    // failure); wait it out, or the second reply skips it and never gets the 429.
    await page.waitForTimeout(65_000);
    await send(page, 'Second question.');
    await expect(page.getByText('Backup answer to: Second question.')).toBeVisible({ timeout: 120_000 });
    expect(
      model.calls.filter((call) => call.model === MODEL && call.prompt.includes('Second')).length,
      'the second reply must try the first model again',
    ).toBeGreaterThan(0);
    await expectNotes();
    await page.reload();
    await expect(page.getByText('Backup answer to: Second question.')).toBeVisible({ timeout: 30_000 });
    await expectNotes();

    // S-66: at Normal both notes are gone once their replies ended, also after a reload.
    await chooseLevel(page, gateway, 'Normal');
    await expect(page.getByText('Backup answer to: Second question.')).toBeVisible({ timeout: 30_000 });
    await expect(notes).toHaveCount(0);
    await page.reload();
    await expect(page.getByText('Backup answer to: Second question.')).toBeVisible({ timeout: 30_000 });
    await expect(notes).toHaveCount(0);

    // The notes stay saved: Verbose shows both again.
    await chooseLevel(page, gateway, 'Verbose');
    await expectNotes();
  });
});

test('S-53: losing only the page\'s connection shows the app-wide and chat lines, which leave no history', async ({ page }) => {
  let cut = false;
  const sockets: WebSocketRoute[] = [];
  await page.routeWebSocket(/\/api\/v1\/chat\/ws/, (socket) => {
    if (cut) {
      void socket.close();
      return;
    }
    socket.connectToServer();
    sockets.push(socket);
  });
  await isolated([MODEL], () => ({ answer: ANSWER, delayMs: 8_000 }), async (gateway, model) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    await send(page, 'Say hello.');
    await expect.poll(() => model.calls.length, { timeout: 30_000 }).toBeGreaterThan(0);
    cut = true;
    await Promise.all(sockets.map((socket) => socket.close()));
    // §11.3: one app-wide indicator and one chat line, with the same sentence.
    await expect(page.getByTestId('connection-loss-banner')).toContainText(OFFLINE, { timeout: 20_000 });
    await expect(page.getByTestId('connection-status-line')).toContainText(OFFLINE);
    await expect(page.locator('body')).not.toContainText(AGENTS_AT_WORK);
    await page.waitForTimeout(20_000);
    cut = false;
    await expect(page.getByText(OFFLINE)).toHaveCount(0, { timeout: 60_000 });
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 30_000 });
    await page.reload();
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 30_000 });
    await expect(page.getByText(OFFLINE)).toHaveCount(0);
  });
});

test('S-124: a gateway stop during a reply shows the same lines, then the Interrupted notice', async ({ page }) => {
  await isolated([MODEL], () => ({ answer: ANSWER, delayMs: 90_000 }), async (gateway, model) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    await send(page, 'Say hello.');
    await expect.poll(() => model.calls.length, { timeout: 30_000 }).toBeGreaterThan(0);
    await gateway.kill9();
    await expect(page.getByTestId('connection-loss-banner')).toContainText(OFFLINE, { timeout: 20_000 });
    await expect(page.getByTestId('connection-status-line')).toContainText(OFFLINE);
    await expect(page.locator('body')).not.toContainText(AGENTS_AT_WORK);
    await page.waitForTimeout(20_000);
    await gateway.restart({ relogin: false });
    await expect(page.getByText(OFFLINE)).toHaveCount(0, { timeout: 60_000 });
    await expect(page.getByText(/Interrupted/).first()).toBeVisible({ timeout: 30_000 });
    await page.reload();
    await expect(page.getByText(/Interrupted/).first()).toBeVisible({ timeout: 30_000 });
    await expect(page.getByText(OFFLINE)).toHaveCount(0);
  });
});

test('S-130: another chat\'s recovery does not resolve this chat\'s warning', async ({ page, context }) => {
  let recovering = 0;
  const script = (call: { prompt: string }): ScriptedReply => {
    const limited = { status: 429, body: { error: { message: 'slow down' } }, headers: { 'retry-after': '3' } };
    if (call.prompt.includes('chat A')) return limited;
    recovering += 1;
    return recovering === 1 ? limited : { answer: ANSWER };
  };
  await isolated([MODEL], script, async (gateway) => {
    await openSignedIn(page, gateway);
    await openChat(page);
    // Record lines show at Verbose only; at Normal "none in chat A" could not fail.
    await chooseLevel(page, gateway, 'Verbose');
    const other = await context.newPage();
    await openSignedIn(other, gateway);
    await openChat(other);
    await send(page, 'Question in chat A.');
    await send(other, 'Question in chat B.');
    const warning = /Retrying in \d+/;
    const record = /restored after \d+ retr/i;
    await expect(page.getByText(warning).first()).toBeVisible({ timeout: 30_000 });
    await expect(other.getByText(ANSWER)).toBeVisible({ timeout: 60_000 });
    // B's line follows S-52: it goes and leaves B's own record line.
    await expect(other.getByText(warning)).toHaveCount(0);
    await expect(other.getByText(record)).toHaveCount(1, { timeout: 30_000 });
    await expect(page.getByText(warning).first()).toBeVisible();
    // A runs out: its final line stays and no record line says it recovered. The
    // sentence is the error catalogue's for rate_limited (contracts LLMError),
    // with the provider named or not; the retry line never carries its advice.
    const final = /OpenRouter is busy right now\. You can retry the turn\.|The model provider is temporarily overloaded\. Wait a moment, then retry\./;
    await expect(page.getByText(final)).toBeVisible({ timeout: 120_000 });
    await expect(page.getByText(record)).toHaveCount(0);
  });
});
