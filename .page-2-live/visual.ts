import { test, expect } from '@playwright/test';
import { mkdir } from 'node:fs/promises';
import { GatewayProcess } from '../tests/e2e/fixtures/gateway-process';
import { e2eAgentModelFields } from '../tests/e2e/fixtures/e2e-agent-model';
import { openTeamListGroupForAgent, teamListKindOf } from '../tests/e2e/fixtures/skills-tools-native';
import { Agent, AppState, Session, ToolApprovalRequiredFrame, Workspace } from '../src/lib/api/generated/schemas';

test('inspect the changed surfaces through their signed-in app routes', async ({ browser }) => {
  const dir = `${process.cwd()}/.page-2-live/pictures`;
  await mkdir(dir);
  // Inert loopback model endpoint, no model call is made by this probe.
  const gw = await GatewayProcess.start({ apiBase: 'http://127.0.0.1:1', adminUsername: 'permission-visual-person' });
  try {
    const state = await gw.apiFetch('GET', '/api/v1/state');
    const signedIn = AppState.parse(state.body).identity.signed_in;
    expect(signedIn).toBe(true);
    expect((await fetch(`${gw.baseURL}/health`)).status).toBe(200);
    const made = await gw.apiFetch('POST', '/api/v1/agents', {
      type: 'Main', name: 'Permission example', soul: 'This agent is for visual verification.', ...e2eAgentModelFields('mock'),
    });
    expect(made.status).toBe(201);
    const agent = Agent.parse(made.body);
    const madeWorkspace = await gw.apiFetch('POST', '/api/v1/workspaces', { name: 'Permission example workspace', core_team: [agent.id] });
    expect(madeWorkspace.status).toBe(201);
    const workspace = Workspace.parse(madeWorkspace.body);
    const madeSession = await gw.apiFetch('POST', '/api/v1/sessions', { type: 'chat', agent_id: agent.id, workspace_id: workspace.id });
    expect(madeSession.status).toBe(201);
    const session = Session.parse(madeSession.body);
    const auth = await gw.browserStorageState();
    console.log('SIGNED_IN', signedIn, 'HEALTH', 200, 'ORIGIN', gw.baseURL, 'TEAM', `/#/workspaces/${workspace.id}/chat?panel=team`, 'CHAT', `/#/sessions/${session.id}`);
    const frame = ToolApprovalRequiredFrame.parse({
      type: 'tool_approval_required', approval_id: 'visual-approval', tool_call_id: 'visual-call', turn_id: 'visual-turn',
      agent_id: agent.id, acting_agent_name: agent.name, session_id: session.id, root_session_id: session.id, workspace_id: workspace.id,
      tool_name: 'browser_type', args: { fields: [{ selector: '#password', saved_login: 'password' }, { selector: '#stay-signed-in', checked: false }] },
      offered_actions: ['allow_once', 'deny', 'cancel'], allow_durations: [],
    });
    for (const [width, height] of [[375, 812], [768, 1024], [1280, 720]]) {
      const context = await browser.newContext({ viewport: { width, height }, hasTouch: width < 1000, storageState: { cookies: auth.cookies, origins: [] } });
      try {
        const page = await context.newPage();
        const exceptions: string[] = [];
        page.on('pageerror', err => exceptions.push(err.message));
        let reads = 0;
        let allowRead = false;
        await page.route('**/api/v1/gateway/god-mode', route => {
          reads += 1;
          return allowRead ? route.continue() : route.fulfill({ status: 500, json: { error: 'God Mode status could not be read' } });
        });
        await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/chat?panel=team`);
        await openTeamListGroupForAgent(name => page.getByRole('button', { name }), teamListKindOf('Main'));
        const menu = page.getByTestId(`team-card-actions-${agent.id}`);
        await menu.click();
        await page.getByRole('button', { name: `Edit ${agent.name}` }).click();
        const profile = page.getByTestId('agent-profile-sheet');
        await expect(profile).toBeVisible();
        await profile.getByTestId(width === 375 ? 'accordion-tools' : 'tab-tools').click();
        console.log('AGENT_TOOLS_OPEN', width);
        const warning = profile.getByTestId('agent-god-mode-read-error');
        await expect(warning).toContainText('It’s unclear whether these rules apply right now.', { timeout: 25_000 });
        await expect(profile.getByTestId('tool-policy-editor')).toBeVisible();
        const browserCategory = profile.getByRole('button', { name: /^Browser\b/i }).first();
        if (await browserCategory.getAttribute('aria-expanded') === 'false') await browserCategory.click();
        const row = profile.getByTestId('tool-row-browser_type');
        await expect(row).toBeVisible();
        await warning.scrollIntoViewIfNeeded();
        const retry = warning.getByRole('button', { name: 'Retry' });
        const tapHeight = await retry.evaluate(el => el.getBoundingClientRect().height);
        await page.screenshot({ path: `${dir}/agent-error-${width}.png` });
        await row.scrollIntoViewIfNeeded();
        await page.screenshot({ path: `${dir}/agent-rows-${width}.png` });
        allowRead = true;
        const beforeRetry = reads;
        await retry.click();
        await expect(warning).toHaveCount(0);
        expect(reads).toBe(beforeRetry + 1);
        await page.screenshot({ path: `${dir}/agent-rest-${width}.png` });
        console.log('AGENT_ROUTE', JSON.stringify({ width, touch: await page.evaluate(() => navigator.maxTouchPoints), tapHeight, reads }));

        let injected = false;
        await page.routeWebSocket('**/api/v1/chat/ws*', client => {
          const server = client.connectToServer();
          server.onMessage(raw => {
            client.send(raw);
            const message = JSON.parse(String(raw));
            if (!injected && message.type === 'catch_up_complete' && message.session_id === session.id) {
              injected = true;
              client.send(JSON.stringify(frame));
            }
          });
        });
        await page.goto(`${gw.baseURL}/?visual=chat#/sessions/${session.id}`);
        const reach = page.getByTestId('tool-approval-reach');
        await expect(reach).toHaveText('If you approve, this task may use this website login now and in later runs of this task.');
        const card = page.getByRole('region', { name: 'Tool Approval Required', exact: true });
        const choices = card.getByRole('button', { name: /^(Approve Once|Deny|Cancel)$/ });
        await expect(choices).toHaveCount(3);
        const heights = await choices.evaluateAll(buttons => buttons.map(button => button.getBoundingClientRect().height));
        if (width < 1000) expect(heights.every(h => h >= 44)).toBe(true);
        await page.screenshot({ path: `${dir}/approval-${width}.png` });
        expect(exceptions).toEqual([]);
        console.log('CHAT_ROUTE', JSON.stringify({ width, touch: await page.evaluate(() => navigator.maxTouchPoints), heights, injected, notice: await reach.innerText() }));
      } finally {
        await context.close();
      }
    }
  } finally {
    await gw.stop();
  }
});
