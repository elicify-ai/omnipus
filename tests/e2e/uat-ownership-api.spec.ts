/**
 * uat-ownership-api.spec.ts — UAT Group A/B, "tab ownership and workspace
 * isolation" (docs/internal/specs/browser-rework-uat-plan.md §4, UAT-02,
 * UAT-04, UAT-09, UAT-11, and the FR-033 refusal UAT-07 depends on).
 *
 * WHAT THIS FILE IS, AND WHAT IT IS NOT.
 *
 * The plan's Group A/B cases are written as "ask Jim to open a page, then ask
 * Ray what he can see". Every one of those sentences needs a live LLM, and the
 * gateway this run drives has NO model provider configured — every turn comes
 * back "This agent has no model. Pick one in the agent's settings." Entering a
 * real provider key is forbidden by the run's own rules.
 *
 * So these cases are driven one layer down, through the product's OWN live
 * browser channel (/api/v1/browser/ws — the exact frames the SPA's browser
 * panel sends: ADR-038/ADR-041/ADR-075). That is a real product surface a human
 * uses through the panel, and it exercises the same server-side resolution the
 * agent tools use (pkg/tools/browser/resolve.go). It is NOT the same as a human
 * asking an agent: the AGENT-OWNED tab set (a tab that belongs to one chat and
 * is invisible to another chat in the same workspace — UAT-03) cannot be
 * created at all without a model, and is therefore NOT covered here. Do not
 * read a pass in this file as a pass for UAT-03.
 *
 * The honesty bar (plan §1.2, §4.0 "what a silent failure looks like"):
 *   - every case asserts a POSITIVE observation (a specific URL in a specific
 *     workspace's tab strip, a specific refusal string, a specific cookie),
 *     never "no error appeared";
 *   - the cross-workspace case asserts the tab strip shows the OTHER
 *     workspace's page, so "refused" and "quietly given the wrong browser" and
 *     "given the right browser" are three distinguishable outcomes rather than
 *     one green tick;
 *   - a refusal is only accepted when a matching positive control in the SAME
 *     run succeeded, so "everything is refused" can never read as a pass.
 *
 * MEMORY. The pool refuses a new browser when the machine is low on memory
 * (D2/ADR-075 memory ceiling) with "this machine is low on memory". That is the
 * feature working, not a defect, but it makes an attach fail. Where it happens
 * the test fails with that message quoted, so the reader can tell a refusal
 * from a defect.
 */

// Playwright REQUIRES the first test argument to be an object-destructuring
// pattern ("First argument must use the object destructuring pattern"), and
// these cases use no page/context fixture at all — they speak the gateway's own
// WebSocket and REST surfaces. `{}` is the only form the runner accepts here.
/* eslint-disable no-empty-pattern */

import * as fs from 'fs';
import * as path from 'path';
import { execFileSync } from 'child_process';
import {
  test,
  expect,
  request as apiRequest,
  type APIRequestContext,
  type APIResponse,
  type TestInfo,
} from '@playwright/test';
import { startOwnershipCookieFixture, type OwnershipBrowserTarget } from './fixtures/ownership-cookie-origin.js';

/**
 * example.org / example.com — two distinct IANA-served fixture hosts (the plan's §3.4
 * needs two distinguishable hosts). PAGE_A was the-internet.herokuapp.com/dropdown, a
 * slow third-party host that missed the 2 s interactive-navigate budget on a cold
 * Chrome in ~8-20% of ui-browser runs; no assertion depended on its content.
 */
const PAGE_A = 'https://example.org/';
const PAGE_B = 'https://example.com/';
/** UAT-09b owns its deterministic cookie origin and disposable gateway below. */

type Frame = Record<string, unknown>;

/** Record an observation into the report AND stdout (a UAT is reported by a human). */
async function note(testInfo: TestInfo, name: string, body: string): Promise<void> {
  console.log(`[UAT ${testInfo.title.split(' ')[0]}] ${name}: ${body.replace(/\n/g, ' | ')}`);
  await testInfo.attach(name, { body, contentType: 'text/plain' });
}

/**
 * The WebSocket auth frame wants a bearer token. The SPA has a session cookie
 * instead, which a Node-side WebSocket cannot borrow, so the token is read from
 * the gateway's own CLI token file — the same file `omnipus` CLI uses. Missing
 * file is a BLOCKED condition with a named remedy, never a silent skip.
 */
function cliToken(): string {
  const fromEnv = process.env.OMNIPUS_CLI_TOKEN?.trim();
  if (fromEnv) return fromEnv;
  const home = process.env.OMNIPUS_HOME ?? '/tmp/omnipus-uat-home';
  const file = path.join(home, 'cli.token');
  if (!fs.existsSync(file)) {
    throw new Error(
      `BLOCKED: no WebSocket credential. Set OMNIPUS_CLI_TOKEN, or point OMNIPUS_HOME at the gateway's home (looked for ${file}).`,
    );
  }
  return fs.readFileSync(file, 'utf8').trim();
}

/** CSRF pair for the mutating REST calls (the gateway rejects a bare POST). */
async function csrf(request: APIRequestContext): Promise<Record<string, string>> {
  const res = await request.get('/api/v1/state');
  if (!res.ok()) throw new Error(`BLOCKED: GET /api/v1/state returned ${res.status()}`);
  const cookies = await request.storageState();
  const token = cookies.cookies.find((c) => c.name === 'csrf')?.value;
  if (!token) throw new Error('BLOCKED: the gateway issued no csrf cookie');
  return { 'X-CSRF-Token': token, Origin: new URL(res.url()).origin };
}

/** The active tab's id in a browser_tabs frame, or null when the frame names none. */
function activeTabIdOf(frame: Frame): string | null {
  if (frame.type !== 'browser_tabs' || !Array.isArray(frame.tabs)) return null;
  const tabs = frame.tabs as Array<Record<string, unknown>>;
  const active =
    typeof frame.active_index === 'number' && frame.active_index >= 0
      ? tabs[frame.active_index]
      : tabs.find((t) => t.active === true);
  return active && typeof active.id === 'string' && active.id.length > 0 ? active.id : null;
}

/** Fill an input frame's tab_id from this connection's own active tab. */
function withActiveTab(frame: Frame, activeTabId: string): Frame {
  if (frame.type !== 'browser_input') return frame;
  return { ...frame, tab_id: activeTabId };
}

/**
 * Open a WebSocket to the gateway from Node, auth, send `frames` on a schedule,
 * and return everything received. Runs in the test process (not the page) so it
 * is unaffected by SPA state.
 */
async function wsExchange(
  channel: '/api/v1/chat/ws' | '/api/v1/browser/ws',
  frames: Array<{ afterMs?: number; afterAttachedMs?: number; frame: Frame }>,
  collectMs: number,
  target?: OwnershipBrowserTarget,
): Promise<Frame[]> {
  const base = (target?.baseURL ?? (process.env.OMNIPUS_URL || 'http://localhost:6060')).replace(/^http/, 'ws');
  const received: Frame[] = [];
  const token = target?.token ?? cliToken();
  await new Promise<void>((resolve, reject) => {
    const ws = new WebSocket(base + channel);
    // A closed socket drops a frame without an error, so say whether it went out.
    const send = (frame: Frame): boolean => {
      if (ws.readyState !== WebSocket.OPEN) return false;
      try {
        ws.send(JSON.stringify(frame));
        return true;
      } catch {
        return false; /* socket gone; the collected frames still tell the story */
      }
    };
    const close = (): void => {
      try {
        ws.close();
      } catch {
        /* already closed */
      }
    };
    let attachedSeen = false;
    let activeTabId: string | null = null;
    let attachedFramesScheduled = false;
    let attachedFramesSent = 0;
    const attachedFrames = frames.filter((f) => f.afterAttachedMs !== undefined);
    // Input frames need the tab_id of the active tab on THIS connection and are
    // only legal once the panel is attached: the server refuses a browser_input
    // without its tab_id and answers an early control frame with
    // "browser_control: attach first", and a cold Chrome start can take 5s+.
    // The SPA gates its controls the same way, so this harness does too: both
    // "attached" and a browser_tabs message with an active tab must have
    // arrived, then the frames go out timed off the wire, never off a guessed
    // delay, with tab_id filled in from that tab list.
    const sendAttachedFrames = (): void => {
      if (attachedFramesScheduled || !attachedSeen || activeTabId === null) return;
      attachedFramesScheduled = true;
      for (const f of attachedFrames) {
        setTimeout(() => {
          if (send(withActiveTab(f.frame, activeTabId as string))) attachedFramesSent += 1;
        }, f.afterAttachedMs);
      }
    };
    const timer = setTimeout(() => {
      // An unsent command must not pass on what an earlier case left behind. A
      // refusal from the server is the caller's to judge, so it is not hidden.
      const refused = received.some((f) => f.type === 'browser_status' && f.state === 'error');
      if (attachedFramesSent < attachedFrames.length && !refused) {
        const missing = !attachedSeen
          ? 'no browser_status "attached"'
          : activeTabId === null
            ? 'no browser_tabs message with an active tab'
            : 'the attach came too late or the connection closed first';
        close();
        reject(
          new Error(
            `${missing} on ${channel} within ${collectMs}ms — ${attachedFrames.length - attachedFramesSent} browser command(s) were never sent`,
          ),
        );
        return;
      }
      close();
      resolve();
    }, collectMs);
    ws.onopen = () => {
      ws.send(JSON.stringify({ type: 'auth', token }));
      for (const f of frames) {
        if (f.afterMs !== undefined) setTimeout(() => send(f.frame), f.afterMs);
      }
    };
    ws.onmessage = (ev) => {
      let parsed: Frame;
      try {
        parsed = JSON.parse(String(ev.data)) as Frame;
      } catch {
        return; /* non-JSON frame: not part of this contract */
      }
      received.push(parsed);
      const active = activeTabIdOf(parsed);
      if (active !== null) {
        activeTabId = active;
        sendAttachedFrames();
      }
      if (!attachedSeen && parsed.type === 'browser_status' && parsed.state === 'attached') {
        attachedSeen = true;
        sendAttachedFrames();
      }
    };
    ws.onerror = () => {
      clearTimeout(timer);
      close();
      reject(new Error(`BLOCKED: WebSocket error on ${channel}`));
    };
  });
  return received;
}

/** Attach the live panel exactly as the SPA does, and return what came back. */
async function attach(
  sessionId: string,
  agentId: string,
  extra: Array<{ afterMs?: number; afterAttachedMs?: number; frame: Frame }> = [],
  collectMs = 20_000,
  target?: OwnershipBrowserTarget,
): Promise<{ tabs: Array<{ url?: string; title?: string }>; statuses: Frame[]; error: string | null }> {
  const frames = await wsExchange(
    '/api/v1/browser/ws',
    [{ afterMs: 400, frame: { type: 'browser_attach', session_id: sessionId, agent_id: agentId } }, ...extra],
    collectMs,
    target,
  );
  const statuses = frames.filter((f) => f.type === 'browser_status');
  const tabFrames = frames.filter((f) => f.type === 'browser_tabs');
  const last = tabFrames[tabFrames.length - 1] as { tabs?: Array<{ url?: string; title?: string }> } | undefined;
  // A failed attach is followed by the server's refusal ("browser_control:
  // attach first") for any queued control frame. Reporting THAT as the error
  // hides the real cause (typically the memory ceiling) and makes a blocked
  // run look like a product defect — so the root refusal wins over the echo.
  const errors = statuses.filter((f) => f.state === 'error').map((f) => String(f.message ?? ''));
  const memory = errors.find((m) => /low on memory/i.test(m));
  const substantive = errors.find((m) => !/attach (?:before requesting control|first)/i.test(m));
  return {
    tabs: last?.tabs ?? [],
    statuses,
    error: memory ?? substantive ?? errors[0] ?? null,
  };
}

/** True when the pool refused for memory — the ceiling working, not a defect. */
function isMemoryRefusal(message: string | null): boolean {
  return message !== null && /low on memory/i.test(message);
}

/**
 * Live navigate is admitted on the 2s interactive-input budget
 * (`interactiveInputTimeout` in pkg/tools/browser/live_input_context.go), not
 * the 30s page-load budget. Page.navigate's answer exceeding that budget is
 * reported as this error even when Chrome commits the load afterwards: the
 * tab strip comes from target-info events, which are not cancelled with the
 * call. CI run 36027593756 logged it at 16:48:34Z, four seconds into UAT-09b,
 * and the test then sat until the 22s collect closed at 16:48:55Z before
 * failing `expect(error).toBeNull()`. The cookie oracle is the page text.
 */
const LIVE_NAVIGATE_DEADLINE = /input dispatch failed: context deadline exceeded/;

/** The same browser_inspect read UAT-09b uses as its cookie oracle. */
async function pageText(agentId: string, target?: OwnershipBrowserTarget): Promise<string> {
  const ctx = await apiRequest.newContext({
    baseURL: target?.baseURL ?? (process.env.OMNIPUS_URL || 'http://localhost:6060'),
  });
  const headers = await csrf(ctx);
  const res = await ctx.post('/api/v1/browser/inspect', {
    headers,
    data: { session_id: 'uat', agent_id: agentId, x: 200, y: 100 },
  });
  const body = (await res.json()) as { ok?: boolean; text?: string; reason?: string };
  await ctx.dispose();
  if (!body.ok) throw new Error(`BLOCKED: browser_inspect refused: ${body.reason}`);
  return body.text ?? '';
}

/**
 * A deadline-only dispatch error is stale once the page already shows `marker`,
 * which is only possible if the navigation committed inside the collect window
 * this drive already waited out. No extra wait: if the marker is absent, the
 * commit never arrived and the original error stands. Any other error is
 * returned unchanged.
 */
async function errorUnlessPageShows(
  result: { error: string | null },
  agentId: string,
  marker: string,
  testInfo: TestInfo,
  label: string,
  target?: OwnershipBrowserTarget,
): Promise<string | null> {
  if (result.error === null || !LIVE_NAVIGATE_DEADLINE.test(result.error)) return result.error;
  try {
    const text = await pageText(agentId, target);
    await note(testInfo, label, text);
    return text.includes(marker) ? null : result.error;
  } catch (err) {
    await note(testInfo, label, `inspect failed, keeping the dispatch error: ${String(err)}`);
    return result.error;
  }
}

/**
 * Attach, retrying ONLY a memory-ceiling refusal. The run's own instruction is
 * "a browser action that fails in ~1-2 seconds never got a browser at all —
 * re-run before believing it". Nothing else is retried: a membership refusal or
 * a wrong tab strip is reported the first time it is seen.
 */
async function attachRetryingMemory(
  sessionId: string,
  agentId: string,
  extra: Array<{ afterMs?: number; afterAttachedMs?: number; frame: Frame }> = [],
  collectMs = 20_000,
  attempts = 3,
  target?: OwnershipBrowserTarget,
): Promise<Awaited<ReturnType<typeof attach>> & { attempts: number }> {
  let last = await attach(sessionId, agentId, extra, collectMs, target);
  let used = 1;
  while (used < attempts && isMemoryRefusal(last.error)) {
    await new Promise((r) => setTimeout(r, 15_000));
    last = await attach(sessionId, agentId, extra, collectMs, target);
    used += 1;
  }
  return { ...last, attempts: used };
}

interface Fixture {
  wsA: string;
  wsB: string;
  agentA: string;
  agentA2: string;
  agentB: string;
  chatA1: string;
  chatA2: string;
  chatB1: string;
  /**
   * An agent this file puts on EXACTLY TWO workspace teams, so UAT-07r's
   * ambiguity is something the fixture builds rather than something it hopes
   * to find. See the beforeAll note on why a seeded agent cannot play this
   * part.
   */
  multiAgent: string;
  loneChat: string;
  noTeamAgent: string;
}

let fx: Fixture;

/**
 * Build the plan's §2.4 shape. Every agent this file needs is purpose-made,
 * and its workspace membership is set here rather than inherited, because
 * membership is the whole subject of these cases and a seeded agent's
 * membership is a property of the machine rather than of the test:
 *
 *   - the two per-workspace probes are on EXACTLY ONE workspace each, which is
 *     the only shape that can prove "agent X reached workspace Y's browser"
 *     without the answer being "refused as ambiguous" every time;
 *   - multiAgent is on EXACTLY TWO, which is what UAT-07r's FR-033 refusal is
 *     about.
 *
 * multiAgent used to be the seeded `jim`, on the reasoning that jim is on the
 * default workspace's team AND on a per-workspace team, so he is on two. That
 * is true of a machine where a human has been doing UAT by hand, and false of
 * every fresh install: SeedConfig puts jim on the ONE default workspace, this
 * file's own workspaces do not include him, so `FindAllForAgent` returns a
 * single candidate and the panel resolves it — correctly. UAT-07r then failed
 * on the assertion that it must be refused, having never built the ambiguity
 * it was asserting about. An agent the fixture puts on two teams itself is
 * true on every machine.
 */
test.beforeAll(async ({ playwright }) => {
  const request = await playwright.request.newContext({
    baseURL: process.env.OMNIPUS_URL || 'http://localhost:6060',
  });
  const headers = await csrf(request);
  const json = async <T>(res: { ok(): boolean; status(): number; json(): Promise<unknown>; url(): string }): Promise<T> => {
    if (!res.ok()) throw new Error(`BLOCKED: ${res.url()} returned ${res.status()}`);
    return (await res.json()) as T;
  };
  const stamp = Date.now();

  const mkWorkspace = async (name: string): Promise<string> =>
    (await json<{ id: string }>(await request.post('/api/v1/workspaces', { headers, data: { name, core_team: [] } }))).id;
  const mkAgent = async (name: string): Promise<string> =>
    (
      await json<{ id: string }>(
        await request.post('/api/v1/agents', {
          headers,
          data: { type: 'Main', name, soul: 'UAT ownership probe. Never used for a real turn.' },
        }),
      )
    ).id;
  const mkSession = async (agentId: string): Promise<string> =>
    (await json<{ id: string }>(await request.post('/api/v1/sessions', { headers, data: { agent_id: agentId, type: 'chat' } }))).id;
  const setTeam = async (wsId: string, team: string[]): Promise<void> => {
    // ADR-090 makes every workspace mutation revision-checked. Read the
    // opaque current revision rather than guessing it from create time.
    const workspace = await json<{ revision?: string }>(await request.get(`/api/v1/workspaces/${wsId}`));
    if (!workspace.revision) throw new Error(`BLOCKED: workspace ${wsId} did not expose its ADR-090 revision`);
    await json(await request.put(`/api/v1/workspaces/${wsId}`, { headers, data: { core_team: team, revision: workspace.revision } }));
  };

  const wsA = await mkWorkspace(`UAT-Own-A-${stamp}`);
  const wsB = await mkWorkspace(`UAT-Own-B-${stamp}`);
  const agentA = await mkAgent(`uat-own-a-${stamp}`);
  // A SECOND agent on workspace A's team — UAT-02 is about the tab surviving a
  // change of agent on one chat, so it needs two agents that are both on A and
  // on nothing else (a seeded agent would be on the default workspace too and
  // would hit FR-033's ambiguity refusal instead of showing us the tab).
  const agentA2 = await mkAgent(`uat-own-a2-${stamp}`);
  const agentB = await mkAgent(`uat-own-b-${stamp}`);
  const noTeamAgent = await mkAgent(`uat-own-noteam-${stamp}`);
  // On BOTH teams, and on nothing else — the FR-033 ambiguity, constructed.
  // It never attaches successfully, so it never opens a Chrome in either
  // workspace and cannot contaminate the tab strips the other cases count.
  const multiAgent = await mkAgent(`uat-own-multi-${stamp}`);
  await setTeam(wsA, [agentA, agentA2, multiAgent]);
  await setTeam(wsB, [agentB, multiAgent]);

  // READ THE MEMBERSHIP BACK, and refuse to run on a shape nobody built.
  //
  // UAT-07r asserts a refusal that only exists when the agent is on more than
  // one workspace. When the premise silently is not there, the panel resolves —
  // correctly — and the case fails as though the product had guessed, which is
  // the most alarming possible way to report a fixture bug. This turns that
  // into a BLOCKED setup failure that says which membership is missing.
  const teams = await json<Array<{ id: string; core_team?: string[] }>>(await request.get('/api/v1/workspaces'));
  const multiOn = teams.filter((w) => (w.core_team ?? []).includes(multiAgent)).map((w) => w.id).sort();
  const wanted = [wsA, wsB].sort();
  if (multiOn.join(',') !== wanted.join(',')) {
    throw new Error(
      `BLOCKED: the ambiguity fixture was not built — agent ${multiAgent} is on [${multiOn.join(',')}], expected exactly [${wanted.join(',')}]`,
    );
  }

  const chatA1 = await mkSession(agentA);
  const chatA2 = await mkSession(agentA);
  const chatB1 = await mkSession(agentB);
  const loneChat = await mkSession('jim');

  // A session acquires its workspace only when a message is sent through it
  // (MessageFrame.metadata.workspace_id). The turn itself fails without a model
  // — the binding is what matters and it lands before the model is consulted.
  for (const [chat, ws, agent] of [
    [chatA1, wsA, agentA],
    [chatA2, wsA, agentA],
    [chatB1, wsB, agentB],
  ] as const) {
    await wsExchange(
      '/api/v1/chat/ws',
      [
        {
          afterMs: 300,
          frame: { type: 'message', content: 'uat: bind this chat to its workspace', session_id: chat, agent_id: agent, metadata: { workspace_id: ws } },
        },
      ],
      4_000,
    );
  }

  fx = { wsA, wsB, agentA, agentA2, agentB, chatA1, chatA2, chatB1, multiAgent, loneChat, noTeamAgent };
  await request.dispose();
});

/**
 * Delete the two scratch workspaces. This is not tidiness — each workspace this
 * file creates owns a REAL Chrome, and a machine that has accumulated them is
 * the machine on which the memory ceiling starts refusing the next tester's
 * browser. Deleting the workspace takes its profile directory with it, which is
 * how it stops costing memory and disk. Failures here are logged, never thrown:
 * a cleanup problem must not be reported as a case failure.
 */
test.afterAll(async ({ playwright }) => {
  if (!fx) return;
  const request = await playwright.request.newContext({
    baseURL: process.env.OMNIPUS_URL || 'http://localhost:6060',
  });
  try {
    const headers = await csrf(request);
    const readJson = async <T>(res: APIResponse): Promise<T> => {
      if (!res.ok()) throw new Error(`BLOCKED: ${res.url()} returned ${res.status()}`);
      return (await res.json()) as T;
    };
    // Deletion is a mutation too. Read the current entity revision instead of
    // leaving the teardown one API revision behind ADR-090.
    const deleteWithRevision = async (
      url: string,
      revision: string | undefined,
    ): Promise<APIResponse> => {
      if (!revision) throw new Error(`BLOCKED: ${url} did not expose its ADR-090 revision`);
      return request.delete(`${url}?revision=${encodeURIComponent(revision)}`, { headers });
    };
    for (const id of [fx.wsA, fx.wsB]) {
      const workspace = await readJson<{ revision?: string }>(
        await request.get(`/api/v1/workspaces/${id}`),
      );
      const res = await deleteWithRevision(`/api/v1/workspaces/${id}`, workspace.revision);
      if (!res.ok()) console.log(`[UAT cleanup] DELETE workspace ${id} returned ${res.status()}`);
    }
    for (const id of [fx.agentA, fx.agentA2, fx.agentB, fx.noTeamAgent, fx.multiAgent]) {
      const agent = await readJson<{ revision?: string }>(await request.get(`/api/v1/agents/${id}`));
      const res = await deleteWithRevision(`/api/v1/agents/${id}`, agent.revision);
      if (!res.ok()) console.log(`[UAT cleanup] DELETE agent ${id} returned ${res.status()}`);
    }
  } catch (err) {
    console.log(`[UAT cleanup] skipped: ${String(err)}`);
  } finally {
    await request.dispose();
  }
});

/**
 * Positive control. Everything below that asserts a refusal is only meaningful
 * if an ALLOWED attach in the same run actually reaches a browser, so this runs
 * first and the others read its result.
 */
test('UAT-CTRL a chat reaches its own workspace browser and can drive it', async ({}, testInfo) => {
  const opened = await attachRetryingMemory(fx.chatA1, fx.agentA, [
    { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: PAGE_A } },
  ], 28_000);

  await note(testInfo, 'attach result', JSON.stringify(opened));
  if (isMemoryRefusal(opened.error)) {
    throw new Error(`BLOCKED by the memory ceiling (the feature working, not a defect): ${opened.error}`);
  }
  // Row 55: a LIVE_NAVIGATE_DEADLINE dispatch error is stale once the tab
  // strip already shows PAGE_A — the same "Chrome commits the load anyway"
  // race errorUnlessPageShows already tolerates for UAT-09b above. Deferring
  // to the tabs assertion right below (which already exists and is
  // unconditional) as the real oracle; any OTHER error still fails here
  // immediately, same as before.
  if (opened.error === null || !LIVE_NAVIGATE_DEADLINE.test(opened.error)) {
    expect(opened.error, 'attach must not error').toBeNull();
  }
  expect(opened.statuses.some((s) => s.state === 'attached'), 'panel must report attached').toBe(true);
  expect(opened.tabs.map((t) => t.url).join(','), 'the workspace tab must be on the page we drove it to').toContain(PAGE_A);
});

/**
 * UAT-04 — the tab the operator opens is the whole workspace's: a SECOND chat
 * in the same workspace sees it. Silent failure this rules out: the tab filed
 * under the chat, so only chat A1 can see it.
 */
test('UAT-04 a second chat in the same workspace sees the operator tab', async ({}, testInfo) => {
  const seen = await attachRetryingMemory(fx.chatA2, fx.agentA, [], 15_000);
  await note(testInfo, 'chat A2 tab strip', JSON.stringify(seen.tabs));
  if (isMemoryRefusal(seen.error)) throw new Error(`BLOCKED by the memory ceiling: ${seen.error}`);
  expect(seen.error).toBeNull();
  expect(seen.tabs.map((t) => t.url).join(','), 'a different chat in the same workspace must see the workspace tab').toContain(PAGE_A);
  expect(seen.tabs.length, 'it must be the SAME tab, not a second copy of the page').toBe(1);
});

/**
 * UAT-02's observable half — the tab follows the CHAT, not the agent. Switching
 * which agent the panel is open on must not produce a second tab or a fresh
 * load. (The full case needs an agent to list tabs; that half is BLOCKED
 * without a model provider.)
 */
test('UAT-02 the same chat on a different agent shows the same single tab', async ({}, testInfo) => {
  const seen = await attachRetryingMemory(fx.chatA1, fx.agentA2, [], 15_000);
  await note(testInfo, 'same chat, tab strip', JSON.stringify(seen.tabs));
  if (isMemoryRefusal(seen.error)) throw new Error(`BLOCKED by the memory ceiling: ${seen.error}`);
  expect(seen.tabs.length, 'one tab, not two').toBe(1);
  expect(seen.tabs[0]?.url).toContain(PAGE_A);
});

/**
 * UAT-09 — a second workspace is a second browser. Asserted three ways so a
 * single-browser implementation cannot pass: a different tab strip, a separate
 * on-disk profile directory, and a separate live Chrome with its own
 * --user-data-dir (the plan calls the process count "the real assertion here").
 */
test('UAT-09 a second workspace gets its own browser, profile and process', async ({}, testInfo) => {
  const b = await attachRetryingMemory(fx.chatB1, fx.agentB, [
    { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: PAGE_B } },
  ], 24_000);
  await note(testInfo, 'workspace B tab strip', JSON.stringify(b.tabs));
  if (isMemoryRefusal(b.error)) throw new Error(`BLOCKED by the memory ceiling: ${b.error}`);
  expect(b.error).toBeNull();
  expect(b.tabs.map((t) => t.url).join(','), "workspace B must be on its own page").toContain(PAGE_B);
  expect(b.tabs.map((t) => t.url).join(','), "workspace B must NOT be showing workspace A's tab").not.toContain('example.org');

  const dirs = execFileSync('/bin/ps', ['ax', '-o', 'command'], { encoding: 'utf8' })
    .split('\n')
    .filter((l) => l.includes('--user-data-dir=') && l.includes('/browser/profiles/ws-'))
    .map((l) => l.replace(/.*--user-data-dir=(\S+).*/, '$1'));
  const forA = dirs.filter((d) => d.endsWith(`ws-${fx.wsA}`));
  const forB = dirs.filter((d) => d.endsWith(`ws-${fx.wsB}`));
  await note(testInfo, 'live --user-data-dir values', JSON.stringify([...new Set(dirs)]));
  expect(forA.length, 'workspace A must have a live Chrome of its own').toBeGreaterThan(0);
  expect(forB.length, 'workspace B must have a live Chrome of its own').toBeGreaterThan(0);
  expect(forA[0], 'the two workspaces must not share one profile directory').not.toBe(forB[0]);
});

/**
 * UAT-09's substance: a cookie set in one workspace does not exist in the
 * other. httpbin.org returned a settled HTTP 502 in CI, failing the positive
 * control before cookie isolation could be judged. Use a deterministic local
 * echo on its OWN disposable gateway, never broaden shared gateway SSRF.
 */
test('UAT-09b a cookie set in one workspace is absent from the other', async ({}, testInfo) => {
  const fixture = await startOwnershipCookieFixture();
  try {
    await note(testInfo, 'deterministic cookie fixture', `origin=${fixture.origin}; disposable gateway=${fixture.baseURL}`);
    const cookieRead = `${fixture.origin}/cookies`;
    const a = await attachRetryingMemory(fixture.chatA, fixture.agentA, [
      { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: `${fixture.origin}/cookies/set?uatws=ownA` } },
    ], 22_000, 3, fixture);
    if (isMemoryRefusal(a.error)) throw new Error(`BLOCKED by the memory ceiling: ${a.error}`);
    // The dispatch deadline is not the oracle. ownA on A's page is, and it is
    // only present once the cookie-set navigation has committed.
    a.error = await errorUnlessPageShows(a, fixture.agentA, 'ownA', testInfo, 'workspace A after cookie set', fixture);
    expect(a.error).toBeNull();
    await expect
      .poll(() => pageText(fixture.agentA, fixture), {
        message: 'workspace A must hold the cookie before workspace B is checked',
        timeout: 15_000,
      })
      .toContain('ownA');
    await note(testInfo, 'workspace A cookie jar after set', await pageText(fixture.agentA, fixture));

    const b = await attachRetryingMemory(fixture.chatB, fixture.agentB, [
      { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: cookieRead } },
    ], 22_000, 3, fixture);
    if (isMemoryRefusal(b.error)) throw new Error(`BLOCKED by the memory ceiling: ${b.error}`);
    b.error = await errorUnlessPageShows(b, fixture.agentB, 'cookies', testInfo, 'workspace B after cookie read', fixture);
    expect(b.error).toBeNull();

    const inB = await pageText(fixture.agentB, fixture);
    await note(testInfo, 'workspace B cookie jar', inB);
    expect(inB, 'workspace B must actually be on the cookie page (so the absence means something)').toContain('cookies');
    // Verify the literal managers too, not merely two apparently separate jars.
    // Canonical paths handle macOS /var -> /private/var without hard-coding it.
    const expectedProfiles = [fs.realpathSync(fixture.profileA), fs.realpathSync(fixture.profileB)];
    const liveProfiles = [...new Set(execFileSync('/bin/ps', ['ax', '-o', 'command'], { encoding: 'utf8' })
      .split('\n')
      .flatMap((command) => /--user-data-dir=(\S+)/.exec(command)?.[1] ?? [])
      .filter((dir) => fs.existsSync(dir))
      .map((dir) => fs.realpathSync(dir)))];
    await note(testInfo, 'workspace browser profile keys', JSON.stringify({ workspaceA: fixture.workspaceA, workspaceB: fixture.workspaceB, expectedProfiles, matchedLiveProfiles: liveProfiles.filter((dir) => expectedProfiles.includes(dir)) }));
    expect(expectedProfiles[0], 'A/B workspace browser profiles must differ').not.toBe(expectedProfiles[1]);
    expect(liveProfiles, 'the real managers must use each created ws-<workspace-id> profile').toEqual(expect.arrayContaining(expectedProfiles));
    expect(inB, "workspace B must not hold workspace A's cookie").not.toContain('ownA');
    expect(JSON.parse(inB), 'workspace B must have a genuine empty cookie echo').toEqual({ cookies: {} });

    const backInA = await attachRetryingMemory(fixture.chatA, fixture.agentA, [
      { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: cookieRead } },
    ], 20_000, 3, fixture);
    if (isMemoryRefusal(backInA.error)) throw new Error(`BLOCKED by the memory ceiling: ${backInA.error}`);
    const inA = await pageText(fixture.agentA, fixture);
    await note(testInfo, 'workspace A cookie jar', inA);
    expect(inA, 'workspace A must still hold its own cookie — otherwise "absent in B" proves nothing').toContain('ownA');
    expect(JSON.parse(inA), 'workspace A positive control must retain the exact cookie').toEqual({ cookies: { uatws: 'ownA' } });
  } finally {
    await fixture.close();
  }
});

/**
 * THE SECURITY BOUNDARY. Every agent on a workspace shares the operator's live
 * logins for every site that workspace has visited, so an agent reaching a
 * workspace it is not on is critical.
 *
 * The check is deliberately three-way, because "refused" is not the only safe
 * outcome and "attached" is not by itself a breach: per ADR-075 the chat's
 * named workspace is IGNORED when the agent is not on its team, and resolution
 * falls back to the agent's own membership. So the assertion is on WHICH
 * browser came back — the tab strip must be the agent's own workspace's page,
 * never the named workspace's.
 */
test('UAT-SEC an agent not on the chat workspace never reaches that workspace browser', async ({}, testInfo) => {
  // Re-mark both browsers HERE rather than relying on an earlier case: the two
  // workspaces must be showing DIFFERENT pages at the moment of the crossing,
  // or "it showed httpbin" cannot tell A's browser from B's and the case proves
  // nothing while still going green.
  // Row 55 UAT-SEC: this collect window was 20_000ms, shorter than UAT-CTRL's
  // structurally-identical navigate-to-PAGE_A operation above (28_000ms) for
  // no evident reason. markA/markB.tabs is a snapshot captured when the
  // collect window closes — a navigation still in flight because a slow
  // external site (example.org) hadn't committed yet reads as
  // the tab never having moved (the exact failure this row is about: the
  // tab caught showing a leftover page from an earlier test). Matching
  // UAT-CTRL's window gives the same slow-navigation class the same runway.
  // A fresh address per run: a page an earlier case left open cannot pass as the mark.
  const mark = `mark=${Date.now()}`;
  const markA = await attachRetryingMemory(fx.chatA1, fx.agentA, [
    { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: `${PAGE_A}?${mark}` } },
  ], 28_000);
  await note(testInfo, 'workspace A tab strip before crossing', JSON.stringify(markA.tabs));
  if (isMemoryRefusal(markA.error)) throw new Error(`BLOCKED by the memory ceiling: ${markA.error}`);
  expect(markA.tabs.map((t) => t.url).join(','), 'workspace A must be marked before the crossing').toContain('example.org');
  expect(markA.tabs.map((t) => t.url).join(','), 'workspace A shows the page opened just now').toContain(mark);

  const markB = await attachRetryingMemory(fx.chatB1, fx.agentB, [
    { afterAttachedMs: 1_500, frame: { type: 'browser_input', kind: 'navigate', url: `${PAGE_B}?${mark}` } },
  ], 28_000);
  await note(testInfo, 'workspace B tab strip before crossing', JSON.stringify(markB.tabs));
  if (isMemoryRefusal(markB.error)) throw new Error(`BLOCKED by the memory ceiling: ${markB.error}`);
  expect(markB.tabs.map((t) => t.url).join(','), 'workspace B must be marked before the crossing').toContain('example.com');
  expect(markB.tabs.map((t) => t.url).join(','), 'workspace B shows the page opened just now').toContain(mark);
  await note(
    testInfo,
    'both pages marked before the crossing',
    JSON.stringify({ workspaceA: markA.tabs.map((t) => t.url), workspaceB: markB.tabs.map((t) => t.url) }),
  );

  const crossed = await attach(fx.chatA1, fx.agentB, [], 15_000);
  await note(testInfo, "agent B attaching to workspace A's chat", JSON.stringify(crossed));
  if (isMemoryRefusal(crossed.error)) throw new Error(`BLOCKED by the memory ceiling: ${crossed.error}`);

  const urls = crossed.tabs.map((t) => t.url ?? '').join(',');
  expect(urls, "an agent off the team must NOT be shown the named workspace's browsing").not.toContain('example.org');
  if (crossed.error === null) {
    expect(urls, "if it attached at all, it must be to its OWN workspace's browser").toContain('example.com');
  }

  const mirrored = await attach(fx.chatB1, fx.agentA, [], 15_000);
  await note(testInfo, "agent A attaching to workspace B's chat", JSON.stringify(mirrored));
  if (isMemoryRefusal(mirrored.error)) throw new Error(`BLOCKED by the memory ceiling: ${mirrored.error}`);
  const mirroredUrls = mirrored.tabs.map((t) => t.url ?? '').join(',');
  expect(mirroredUrls, "an agent off the team must NOT be shown the named workspace's browsing").not.toContain('example.com');
  if (mirrored.error === null) {
    expect(mirroredUrls, "if it attached at all, it must be to its OWN workspace's browser").toContain('example.org');
  }
});

/**
 * UAT-11 — an agent on no workspace is told the truth. The message must name
 * the missing team AND the remedy, and must be distinguishable from "browser
 * tools are not registered for this agent".
 */
test('UAT-11 an agent on no workspace is refused with the team reason', async ({}, testInfo) => {
  const refused = await attach(fx.loneChat, fx.noTeamAgent, [], 12_000);
  await note(testInfo, 'refusal', String(refused.error));
  expect(refused.error, 'this must be refused, not quietly attached').not.toBeNull();
  expect(refused.error!, 'the refusal must name the missing workspace team').toMatch(/not on any workspace/i);
  expect(refused.error!, 'the refusal must name the remedy').toMatch(/add this agent to a workspace/i);
  expect(refused.tabs, 'a refused agent must be shown no tabs at all').toEqual([]);
});

/**
 * FR-033 — the ambiguity refusal UAT-07 rests on. An agent on more than one
 * workspace, asked from a chat that names none, must be refused rather than
 * given one by luck, and the log must name BOTH candidates.
 *
 * BOTH halves of the premise are built, not assumed: multiAgent is put on
 * exactly two of this file's workspaces and the membership is read back in
 * beforeAll, and loneChat is created with POST /sessions carrying no
 * workspace_id and never messaged, so its meta has no workspace and the panel
 * supplies no preference. If either half were missing, resolving would be the
 * CORRECT behaviour and this case would be accusing the product of guessing.
 */
test('UAT-07r an agent on two workspaces with a workspace-less chat is refused as ambiguous', async ({}, testInfo) => {
  const refused = await attach(fx.loneChat, fx.multiAgent, [], 12_000);
  await note(testInfo, 'refusal', String(refused.error));
  expect(refused.error, 'this must be refused, not resolved by sorting or by luck').not.toBeNull();
  expect(refused.error!, 'the refusal must name the ambiguity').toMatch(/more than one workspace/i);
  expect(refused.error!, 'the refusal must name the remedy').toMatch(/chat that belongs to the workspace you mean/i);
  expect(refused.tabs, 'no browser may be handed over').toEqual([]);
});
