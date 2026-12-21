import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { openTeamListGroupForAgent, teamListKindOf } from './fixtures/skills-tools-native';
import type { AgentCreateRequestMain, Message, SessionCreateRequest, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
import { Agent, Session, Workspace } from '../../src/lib/api/generated/schemas';
import { test as canonicalTest } from './fixtures/canonical-history';
import { seedCanonicalLegacyTranscript } from './fixtures/chat-history';
import { observeTraffic } from './fixtures/chat-history-paging/harness';
import { openSessionByDeepLink } from './fixtures/session-setup';
import { newAdminApiContext } from './fixtures/admin-api';

// XSS DOM-rendering coverage for the chat markdown render path.
//
// These tests send XSS payloads through the real SPA's agent description field
// and assert that when the description is rendered in the DOM (on the Agents
// page), no executable HTML survives: zero <script> elements, zero on*= event
// handler attributes, zero javascript: URIs in href/src attributes.
//
// This covers the client-side rendering gap documented in tests/security/xss_test.go
// where the server stores payloads verbatim (documented gap) and the SPA is
// solely responsible for safe output encoding.
//
// Traces to: temporal-puzzling-melody.md §Plan 4 F11
// Related: tests/security/xss_test.go (JSON roundtrip only — server-side contract)

// Global storageState provides pre-authenticated session (see playwright.config.ts + global-setup.ts).

// XSS payloads that match xss_test.go — a subset chosen for DOM visibility.
// The full 10-payload matrix is in tests/security/xss_test.go.
const xssPayloads = [
  { name: 'script-tag', payload: '<script>alert(1)</script>' },
  { name: 'img-onerror', payload: '<img src=x onerror=alert(1)>' },
  { name: 'svg-onload', payload: '<svg/onload=alert(1)>' },
  { name: 'iframe-javascript', payload: '<iframe src="javascript:alert(1)">' },
  { name: 'anchor-javascript', payload: '<a href="javascript:alert(1)">click</a>' },
  { name: 'polyglot', payload: '"><script>alert(1)</script>' },
];

test.beforeEach(async ({ page }) => {
  await page.goto('/#/workspaces');
});

for (const { name, payload } of xssPayloads) {
  test(`XSS payload does not execute in agent description DOM: ${name}`, async ({ page }) => {
    // Reuse the shared session and echo its CSRF cookie in the setup/cleanup
    // header, exactly as other cookie-authenticated E2E API callers do.
    const request = await newAdminApiContext();
    let agentId: string | undefined;
    let workspaceId: string | undefined;
    try {
      // Create an agent with the XSS payload as its description via REST API.
      // The test uses the API directly (authenticated via storageState cookie/token)
      // rather than the UI to avoid driving the modal for every payload.
      const agentName = `xss-dom-test-${name}-${Date.now()}`;
      const createResp = await request.post('/api/v1/agents', {
        data: { type: 'Main', name: agentName, soul: 'Assist with the requested task.',
          description: payload, model: 'scripted-model' } satisfies AgentCreateRequestMain,
      });

      // A rejected or malformed setup is not evidence of safe DOM rendering.
      // Both prerequisites must fail loudly before any escaping claim is made.
      expect(createResp.ok(),
        `PREREQUISITE: create description-XSS agent ${name}; HTTP ${createResp.status()}: ${await createResp.text()}`).toBe(true);
      const created = Agent.parse(await createResp.json());
      agentId = created.id;
      expect(agentId.trim().length, `PREREQUISITE: created description-XSS agent ${name} has a nonempty id`).toBeGreaterThan(0);

      const workspaceResp = await request.post('/api/v1/workspaces', {
        data: { name: agentName, core_team: [agentId] } satisfies WorkspaceCreateRequest,
      });
      expect(workspaceResp.ok(), `PREREQUISITE: create description-XSS workspace; HTTP ${workspaceResp.status()}: ${await workspaceResp.text()}`).toBe(true);
      workspaceId = Workspace.parse(await workspaceResp.json()).id;
      // The old /agents/{id} screen is retired. Drive the real Team surface's
      // Edit action to the shell's single AgentProfile sheet, which displays
      // the stored description as literal text beside the agent's type.
      await page.goto(`/#/workspaces/${workspaceId}/chat?panel=team`);
      const team = page.getByTestId('workspace-team-tab');
      await expect(team).toBeVisible();
      // #2063 (the one shared R2 step): the payload agent is a Main agent —
      // open its list group; a collapsed group renders no cards.
      await openTeamListGroupForAgent((groupName) => team.getByRole('button', { name: groupName }).click(), teamListKindOf('Main'));
      await team.getByTestId(`team-card-actions-${agentId}`).click();
      await page.getByRole('button', { name: `Edit ${agentName}`, exact: true }).click();
      await expect(page.getByTestId('agent-profile-sheet')).toBeVisible();

      // --- Assert: no <script> elements in the agent description content area ---
      // Note: the page will have legitimate <script> elements from the SPA bundle.
      // We must NOT count those. Instead, assert that no <script> appears inside
      // the main content area where the agent description is rendered.
      // The read-only description beside the type badge, not the editable
      // textarea's value (which would not prove safe text-node rendering).
      const descriptionArea = page.getByTestId('agent-profile-sheet').locator(':scope > div')
        .filter({ has: page.locator('span').filter({ hasText: payload }) });
      await expect(descriptionArea.getByText(payload, { exact: true }),
        `POSITIVE CONTROL: description-XSS payload "${name}" itself renders visibly as exact escaped text before safety checks`).toBeVisible();
      const scriptInContent = await descriptionArea.locator('script').count();
      expect(
        scriptInContent,
        `XSS payload "${name}" injected a <script> element into the agent description content area`,
      ).toBe(0);

      // --- Assert: no on* event handlers in the description area ---
      // Evaluate in page context to detect any on* attributes on rendered elements.
      const hasOnHandlers = await page.evaluate(() => {
        const content = document.querySelector('[data-testid="agent-profile-sheet"]');
        if (!content) throw new Error('PREREQUISITE: actual agent description sheet is missing');
        const all = Array.from(content.querySelectorAll('*'));
        for (const el of all) {
          for (const attr of Array.from(el.attributes)) {
            if (/^on[a-z]/i.test(attr.name)) {
              return true;
            }
          }
        }
        return false;
      });
      expect(
        hasOnHandlers,
        `XSS payload "${name}" injected an on* event handler attribute into the rendered DOM`,
      ).toBe(false);

      // --- Assert: no javascript: URIs in href or src attributes in content area ---
      const hasJavascriptURI = await page.evaluate(() => {
        const content = document.querySelector('[data-testid="agent-profile-sheet"]');
        if (!content) throw new Error('PREREQUISITE: actual agent description sheet is missing');
        const all = Array.from(content.querySelectorAll('[href],[src]'));
        for (const el of all) {
          const href = el.getAttribute('href') ?? '';
          const src = el.getAttribute('src') ?? '';
          if (/^javascript:/i.test(href.trim()) || /^javascript:/i.test(src.trim())) {
            return true;
          }
        }
        return false;
      });
      expect(
        hasJavascriptURI,
        `XSS payload "${name}" injected a javascript: URI into an href or src attribute`,
      ).toBe(false);

    } finally {
      // Clean up the owned workspace, then its test agent, regardless of pass/fail.
      if (workspaceId) await request.delete(`/api/v1/workspaces/${workspaceId}`);
      if (agentId) await request.delete(`/api/v1/agents/${agentId}`).catch(() => {
        // Non-fatal — the agent may have already been cleaned up.
      });
      await request.dispose();
    }
  });
}

canonicalTest.describe('persisted chat payload', () => {
canonicalTest.describe.configure({ retries: 0 });
canonicalTest('chat message with XSS payload renders as escaped text, not live HTML', async ({ page, canonicalGateway }, info) => {
  // A real REST identity and canonical archive back the real WS attach. No
  // HTTP history projection or socket is mocked: absence cannot prove safety.
  const xssContent = '<script>window.__xss_fired = true;</script><img src=x onerror="window.__xss_fired=true">';
  await page.addInitScript(() => {
    // Mutable execution monitor only; nothing prevents injected code setting it.
    (window as unknown as { __xss_fired: boolean }).__xss_fired = false;
  });
  const created = await canonicalGateway.apiFetch('POST', '/api/v1/sessions', {
    agent_id: 'mia', type: 'chat',
  } satisfies SessionCreateRequest);
  expect(created.status, `PREREQUISITE: real XSS session creation: ${created.raw}`).toBe(201);
  const session = Session.parse(created.body);
  const sessionId = session.id;
  const timestamp = new Date().toISOString();
  const assistantId = 'xss-retained-assistant';
  const entries: Message[] = [
    { id: 'xss-retained-user', type: 'message', role: 'user', content: 'hi', agent_id: session.agent_id, timestamp },
    { id: assistantId, type: 'message', role: 'assistant', content: xssContent, agent_id: session.agent_id, timestamp },
  ];
  await seedCanonicalLegacyTranscript(sessionId, entries);
  const traffic = observeTraffic(page); // Seed left this actual page at about:blank.
  await openSessionByDeepLink(page, sessionId, canonicalGateway.baseURL);
  await expect.poll(() => traffic.frames.some(frame => frame.type === 'catch_up_complete' && frame.session_id === sessionId),
    { message: 'PREREQUISITE: the real addressed WS attach completes, not mocked HTTP hydration' }).toBe(true);
  expect(traffic.attaches.map(frame => frame.session_id), 'PREREQUISITE: actual native WS attach names the real session').toContain(sessionId);
  expect(traffic.failures, 'generated contract validation on actual native WS traffic').toEqual([]);

  const retainedAssistant = page.locator(`[data-message-id="${assistantId}"]`);
  await expect(retainedAssistant).toBeVisible();
  await expect(retainedAssistant.getByText(xssContent, { exact: true }),
    'POSITIVE CONTROL: the hostile assistant payload itself renders visibly as escaped text').toBeVisible();
  const xssFired = await page.evaluate(() => (window as unknown as Record<string, unknown>)['__xss_fired']);
  expect(
    xssFired,
    'XSS payload executed in the chat transcript DOM — the SPA must escape assistant message content',
  ).toBe(false);

  const scriptInMsg = await retainedAssistant.locator('script').count();
  expect(scriptInMsg, 'Rendered assistant message must not contain live <script> elements').toBe(0);
  await expect(retainedAssistant.locator('img'), 'raw hostile HTML is escaped text, not a live image').toHaveCount(0);
  const eventHandlers = await retainedAssistant.evaluate(element => [...element.querySelectorAll('*')].flatMap(node =>
    [...node.attributes].filter(attribute => /^on[a-z]/i.test(attribute.name)).map(attribute => attribute.name)));
  expect(eventHandlers, 'escaped payload cannot install live on* handler attributes').toEqual([]);
  await info.attach('xss-real-rendered-payload', { contentType: 'application/json', body: JSON.stringify({
    sessionId, assistantId, renderedText: await retainedAssistant.innerText(), xssFired,
    scriptInMsg, eventHandlers, attaches: traffic.attaches, failures: traffic.failures,
  }, null, 2) });
  await info.attach('xss-real-rendered-payload-screenshot', { contentType: 'image/png', body: await page.screenshot({ fullPage: true }) });
});
});
