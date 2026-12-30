import { test, expect } from '@playwright/test';
import { mkdir } from 'node:fs/promises';
import { GatewayProcess } from '../tests/e2e/fixtures/gateway-process';
import { e2eAgentModelFields } from '../tests/e2e/fixtures/e2e-agent-model';
import { Agent, AppState, Session, ToolApprovalRequiredFrame, Workspace } from '../src/lib/api/generated/schemas';

test('inspect both approval names through signed-in chat', async ({ browser }) => {
  const dir = `${process.cwd()}/.page-3/pictures`;
  await mkdir(dir);
  const gw = await GatewayProcess.start({ apiBase: 'http://127.0.0.1:1', adminUsername: 'approval-visual-person' });
  try {
    const state = await gw.apiFetch('GET', '/api/v1/state');
    const signedIn = AppState.parse(state.body).identity.signed_in;
    expect(signedIn).toBe(true);
    expect((await fetch(`${gw.baseURL}/health`)).status).toBe(200);
    const made = await gw.apiFetch('POST', '/api/v1/agents', {
      type: 'Main', name: 'Login example', soul: 'This agent is for visual verification.', ...e2eAgentModelFields('mock'),
    });
    expect(made.status).toBe(201);
    const agent = Agent.parse(made.body);
    const madeWorkspace = await gw.apiFetch('POST', '/api/v1/workspaces', { name: 'Approval example', core_team: [agent.id] });
    expect(madeWorkspace.status).toBe(201);
    const workspace = Workspace.parse(madeWorkspace.body);
    const madeSession = await gw.apiFetch('POST', '/api/v1/sessions', { type: 'chat', agent_id: agent.id, workspace_id: workspace.id });
    expect(madeSession.status).toBe(201);
    const session = Session.parse(madeSession.body);
    const auth = await gw.browserStorageState();
    const url = `${gw.baseURL}/#/sessions/${session.id}`;
    console.log('SIGNED_IN', signedIn, 'HEALTH', 200, 'CHAT', url);
    for (const [width, height] of [[375, 812], [768, 1024], [1280, 720]]) {
      for (const scenario of ['login', 'ordinary']) {
        const login = scenario === 'login';
        const context = await browser.newContext({ viewport: { width, height }, hasTouch: width < 1000, storageState: { cookies: auth.cookies, origins: [] } });
        try {
          const page = await context.newPage();
          const exceptions: string[] = [];
          page.on('pageerror', err => exceptions.push(err.message));
          let injected = false;
          const approval = ToolApprovalRequiredFrame.parse({
            type: 'tool_approval_required', approval_id: 'visual-approval', tool_call_id: 'visual-call', turn_id: 'visual-turn',
            agent_id: agent.id, acting_agent_name: agent.name, session_id: session.id, root_session_id: session.id, workspace_id: workspace.id,
            tool_name: 'browser_type', args: login ? { fields: [{ selector: '#password', saved_login: 'password' }, { selector: '#keep-signed-in', checked: false }] } : { fields: [{ selector: '#search', text: 'Example text' }, { selector: '#filter', checked: false }] },
            offered_actions: login ? ['allow_once', 'deny'] : ['allow_once', 'deny', 'cancel'], allow_durations: [],
          });
          await page.routeWebSocket('**/api/v1/chat/ws*', client => {
            const server = client.connectToServer();
            server.onMessage(raw => {
              client.send(raw);
              const message = JSON.parse(String(raw));
              if (!injected && message.type === 'catch_up_complete' && message.session_id === session.id) {
                injected = true;
                client.send(JSON.stringify(approval));
              }
            });
          });
          const answers: unknown[] = [];
          if (login) await page.route('**/api/v1/tool-approvals/visual-approval', route => {
            answers.push(route.request().postDataJSON());
            return route.fulfill({ status: 403, json: { error: 'A signed-in person is required.', code: 'person_session_required' } });
          });
          await page.goto(url);
          const card = page.getByRole('region', { name: 'Tool Approval Required', exact: true });
          const choices = card.getByRole('button', { name: /^(Approve|Approve Once|Deny|Cancel)$/ });
          const names = login ? ['Approve', 'Deny'] : ['Approve Once', 'Deny', 'Cancel'];
          await expect(choices).toHaveText(names);
          const notice = login ? 'If you approve, this task may use this website login now and in later runs of this task.' : 'This approval applies to this one request.';
          await expect(card.getByTestId('tool-approval-reach')).toHaveText(notice);
          const heights = await choices.evaluateAll(buttons => buttons.map(button => button.getBoundingClientRect().height));
          if (width < 1000) expect(heights.every(h => h >= 44)).toBe(true);
          await page.screenshot({ path: `${dir}/chat-${scenario}-${width}.png` });
          if (login) {
            await card.getByRole('button', { name: 'Approve', exact: true }).click();
            await expect(card.getByTestId('tool-approval-refused')).toContainText('Only a signed-in person can answer this. Sign in and answer again.');
            await expect(card).toBeVisible();
            expect(answers).toEqual([{ action: 'allow_once' }]);
            await page.screenshot({ path: `${dir}/chat-person-required-${width}.png` });
            console.log('PERSON_REQUIRED_403', width, 'retained card, same action');
          }
          expect(exceptions).toEqual([]);
          console.log('SIGNED_IN_CARD', JSON.stringify({ width, touch: await page.evaluate(() => navigator.maxTouchPoints), heights, injected, scenario, names, notice }));
        } finally {
          await context.close();
        }
      }
    }
  } finally {
    await gw.stop();
  }
});
