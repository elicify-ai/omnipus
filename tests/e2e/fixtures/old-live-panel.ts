import { request, type Page, type TestInfo } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { getFreePort } from '../setup';
import { E2E_FALLBACK } from './e2e-model';
import { completeLoginForm } from './login';

const MARKERS = {
  scroll: '#185c87', targets: '#bb372a', dropdown: '#3562a6', login: '#6b3599',
  'shared-a': '#8c4b26', 'shared-b': '#238545', wrong: '#272727',
};
export type FixturePage = keyof typeof MARKERS;
export const fixtureMarker = (route: FixturePage) => MARKERS[route];

function scrollPage(): string {
  const colors = ['#d7e7b5', '#253e73', '#cd8359', '#fbf3d9', '#4b7559'];
  const bands = Array.from({ length: 42 }, (_, i) =>
    `<section style="height:${187 + (i % 7) * 31}px;background:${colors[(i + Math.floor(i / 3)) % colors.length]}">Strip ${i + 1}</section>`).join('');
  // Wheel events set the destination. Smooth in-page motion continues between wheel ticks.
  return `${bands}<script>
    let target = 0;
    addEventListener('wheel', event => {
      event.preventDefault();
      target = Math.max(0, Math.min(document.body.scrollHeight - innerHeight, target + event.deltaY));
    }, { passive: false });
    function draw() {
      const diff = target - scrollY;
      if (diff) scrollBy(0, Math.sign(diff) * Math.max(1, Math.round(Math.abs(diff) * 0.045)));
      requestAnimationFrame(draw);
    }
    requestAnimationFrame(draw);
  </script>`;
}

function fixtureDocument(route: FixturePage): string {
  const login = '<label>Username <input id="username" autocomplete="off"></label>';
  const title = route === 'shared-a' ? 'Shared page A' : route === 'shared-b' ? 'Shared page B' : `Panel ${route}`;
  const content = {
    scroll: scrollPage(),
    targets: '<a id="target" href="/dropdown">Go</a><a id="decoy" href="/wrong">No</a>',
    dropdown: '<h1>Right destination</h1>',
    wrong: '<h1>Wrong destination</h1>',
    login,
    'shared-a': `<h1>${title}</h1>${login}<button data-agent-action id="agent-a">Agent on A</button>`,
    'shared-b': `<h1>${title}</h1>${login}<button data-agent-action id="agent-b">Agent on B</button>`,
  }[route];
  return `<!doctype html><meta charset="utf-8"><title>${title}</title>
    <style>
      * { box-sizing: border-box } body { margin: 0; background: #f7f3df; color: #242424; font: 20px sans-serif }
      section { padding: 45px 0 0 110px }
      #marker { pointer-events: none; position: fixed; top: 16px; left: 16px; width: 52px; height: 52px; background: ${MARKERS[route]} }
      h1 { margin: 0 0 0 92px; padding-top: 21px }
      a { position: absolute; top: 118px; display: grid; place-items: center; width: 32px; height: 32px; background: #273345; color: white; font: 15px sans-serif }
      #target { left: 112px } #decoy { left: 152px }
      label { position: absolute; left: 108px; top: 105px }
      input { display: block; width: 178px; height: 36px; font: bold 22px monospace; background: white; color: black; border: 2px solid #333 }
      input:focus { outline: none }
      button { position: absolute; left: 110px; top: 220px }
      #result { position: absolute; top: 285px; left: 110px; width: 90px; height: 58px; background: #575757 }
      #result[data-state="human-click"] { background: #e48e24 }
      #result[data-state="human-typed"] { background: #438d29 }
      #result[data-state="agent-click"] { background: #8744a1 }
    </style>
    <div id="marker"></div>${content}<output id="result"></output>
    <script>
      const result = document.getElementById('result');
      function report(kind, value, position) {
        result.dataset.state = kind;
        result.dataset.value = value;
        return fetch('/event', { method: 'POST', body: JSON.stringify({ route: location.pathname.slice(1), kind, value, ...position }) });
      }
      const targetLink = document.getElementById('target');
      targetLink?.addEventListener('click', async event => {
        // Wait for the server to record the click before unloading this page.
        event.preventDefault();
        const { clientX, clientY } = event;
        const receipt = await report('human-click', 'target', { clientX, clientY });
        if (!receipt.ok) throw new Error('Target click receipt failed: ' + receipt.status);
        location.assign(targetLink.href);
      });
      document.getElementById('username')?.addEventListener('click', event => {
        const { clientX, clientY } = event;
        report('human-click', 'username', location.pathname === '/login' ? { clientX, clientY } : undefined);
      });
      document.getElementById('username')?.addEventListener('input', event => report('human-typed', event.target.value));
      document.querySelector('button')?.addEventListener('click', event => report('agent-click', event.target.id));
    </script>`;
}

export type FixtureEvent = { route: FixturePage; kind: string; value: string; clientX?: number; clientY?: number };
export type ModelStep = { name: string; args: Record<string, unknown> };
export type ModelTurn = (results: readonly string[], signal: AbortSignal) => Promise<ModelStep | string>;
type ProviderMessage = {
  role?: string;
  content?: string | { text?: string }[];
  tool_call_id?: string;
  tool_calls?: { id: string; function: { name: string } }[];
};
const text = (value: ProviderMessage['content']) => typeof value === 'string'
  ? value : (value ?? []).map(part => part.text ?? '').join('');
const readyPrompt = 'Prepare this workspace live panel.';
export const PANEL_CHAT_BOUND = 'Workspace live panel ready.';

async function startFixtureServer(turn?: ModelTurn) {
  const events: FixtureEvent[] = [];
  const modelErrors: string[] = [];
  const requests: string[] = [];
  const abort = new AbortController();
  const server = http.createServer(async (req, res) => {
    const pathname = new URL(req.url ?? '/', 'http://127.0.0.1').pathname;
    if (req.method === 'GET' && Object.hasOwn(MARKERS, pathname.slice(1))) {
      requests.push(pathname);
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' });
      res.end(fixtureDocument(pathname.slice(1) as FixturePage));
      return;
    }
    try {
      if (req.method === 'POST' && pathname === '/event') {
        events.push(JSON.parse(await readBody(req)) as FixtureEvent);
        res.writeHead(204).end();
      } else if (req.method === 'GET' && /^(\/v1)?\/models$/.test(pathname)) {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] }));
      } else if (req.method === 'POST' && /^(\/v1)?\/chat\/completions$/.test(pathname)) {
        await modelResponse(res, JSON.parse(await readBody(req)), turn, abort.signal);
      } else {
        res.writeHead(404).end();
      }
    } catch (error) {
      if (!abort.signal.aborted) modelErrors.push(String(error));
      res.writeHead(500).end('The local fixture could not satisfy the request.');
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('BLOCKED: loopback fixture has no TCP port');
  return {
    origin: `http://127.0.0.1:${address.port}`, events, requests, modelErrors,
    close: async () => {
      abort.abort();
      const closed = once(server, 'close');
      server.close();
      server.closeAllConnections();
      await closed;
    },
  };
}

async function readBody(req: http.IncomingMessage): Promise<string> {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(Buffer.from(chunk));
  return Buffer.concat(chunks).toString('utf8');
}

async function modelResponse(
  res: http.ServerResponse,
  body: { stream?: boolean; model: string; messages?: ProviderMessage[]; tools?: { function?: { name: string } }[] },
  turn: ModelTurn | undefined,
  signal: AbortSignal,
): Promise<void> {
  if (!body.stream) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'old-panel-probe', object: 'chat.completion', model: body.model,
      choices: [{ index: 0, message: { role: 'assistant', content: 'ready' }, finish_reason: 'stop' }] }));
    return;
  }
  const history = body.messages ?? [];
  const index = history.map(message => message.role === 'user' && text(message.content).startsWith('Live panel exercise:')).lastIndexOf(true);
  let result: ModelStep | string = PANEL_CHAT_BOUND;
  let callCount = 0;
  if (index >= 0) {
    if (!turn) throw new Error('no tool script for this exercise');
    const issued = history.slice(index + 1);
    const calls = issued.flatMap(message => message.tool_calls ?? []);
    callCount = calls.length;
    const results = calls.filter(call => call.function.name !== 'ToolSearch').map(call => {
      const response = issued.find(message => message.tool_call_id === call.id);
      if (!response) throw new Error(`no real tool result for ${call.function.name}`);
      return text(response.content);
    });
    result = await turn(results, signal);
    if (typeof result !== 'string') {
      const name = result.name;
      if (!body.tools?.some(tool => tool.function?.name === name)) {
        if (calls.some(call => call.function.name === 'ToolSearch')) throw new Error(`tool not available after discovery: ${name}`);
        result = { name: 'ToolSearch', args: { names: ['browser_snapshot', 'browser_click', 'browser_wait'] } };
      }
    }
  }
  const data = (delta: Record<string, unknown>, finish_reason: string | null) => `data: ${JSON.stringify({
    id: 'old-panel-stream', object: 'chat.completion.chunk', model: body.model,
    choices: [{ index: 0, delta, finish_reason }],
  })}\n\n`;
  const delta = typeof result === 'string' ? { content: result } : {
    tool_calls: [{ index: 0, id: `old-panel-call-${callCount}`, type: 'function',
      function: { name: result.name, arguments: JSON.stringify(result.args) } }],
  };
  res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  res.end(data({ role: 'assistant', ...delta }, null) + data({}, typeof result === 'string' ? 'stop' : 'tool_calls') + 'data: [DONE]\n\n');
}

function captureChrome(): string {
  const explicit = process.env.OLD_PANEL_CAPTURE_CHROME;
  if (explicit) return explicit;
  const root = path.join(process.env.OMNIPUS_HOME ?? '/tmp/omnipus-e2e', 'browser/chromium');
  const builds = fs.existsSync(root) ? fs.readdirSync(root)
    .map(version => path.join(root, version, 'chrome-linux64/chrome')).filter(binary => fs.existsSync(binary)) : [];
  if (builds.length !== 1) throw new Error(`BLOCKED: expected one managed full Chrome in ${root}; set OLD_PANEL_CAPTURE_CHROME to the provisioned path`);
  return builds[0];
}

async function stopChild(child: ChildProcess): Promise<void> {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) return;
  const closed = once(child, 'exit');
  child.kill('SIGTERM');
  if (!await Promise.race([closed.then(() => true), delay(10_000, false, { ref: false })])) {
    child.kill('SIGKILL');
    await closed;
  }
}

export async function withOldLivePanel<T>(
  page: Page, testInfo: TestInfo, exercise: (fixture: OldLivePanel) => Promise<T>, turn?: ModelTurn,
): Promise<T> {
  const port = await getFreePort();
  const origin = `http://127.0.0.1:${port}`;
  // Keep credentials and session state outside the report and screenshot tree.
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'isolated-panel-gateway-'));
  const logPath = testInfo.outputPath('gateway.log');
  fs.mkdirSync(path.dirname(logPath), { recursive: true, mode: 0o700 });
  const site = await startFixtureServer(turn);
  let child: ChildProcess | undefined;
  try {
    const chrome = captureChrome();
    if (!fs.existsSync(chrome)) throw new Error(`BLOCKED: real capture Chrome is missing at ${chrome}`);
    fs.writeFileSync(path.join(home, 'config.json'), JSON.stringify({
      version: 1,
      gateway: { host: '127.0.0.1', port },
      sandbox: { ssrf: { allow_internal: ['127.0.0.1'] } },
      tools: { browser: { enabled: true, headless: true, exec_path: chrome, live_view_enabled: true } },
    }), { flag: 'wx', mode: 0o600 });
    const log = fs.openSync(logPath, 'wx', 0o600);
    try {
      child = spawn(process.env.OMNIPUS_BINARY ?? '/tmp/omnipus-ci', ['gateway', '--allow-empty', '--sandbox=off'], {
        env: { PATH: process.env.PATH, HOME: process.env.HOME, TMPDIR: process.env.TMPDIR, OMNIPUS_HOME: home, OMNIPUS_BEARER_TOKEN: '' },
        stdio: ['ignore', log, log],
      });
    } finally { fs.closeSync(log); }
    let spawnError: Error | undefined;
    child.on('error', error => { spawnError = error; });
    const ctx = await request.newContext({ baseURL: origin });
    try {
      const deadline = Date.now() + 45_000;
      for (;;) {
        if (spawnError) throw spawnError;
        if (child.exitCode !== null) throw new Error(`BLOCKED: isolated gateway exited ${child.exitCode}`);
        const health = await ctx.get('/health', { timeout: 1_000 }).catch(() => undefined);
        if (health?.ok()) break;
        if (Date.now() >= deadline) throw new Error('BLOCKED: isolated gateway did not become healthy');
        await delay(250);
      }
      const admin = { username: 'admin', password: randomBytes(16).toString('hex') };
      const onboard = await ctx.post('/api/v1/onboarding/complete', { data: { admin, provider: {
        id: E2E_FALLBACK.provider, model: E2E_FALLBACK.model, auth_method: 'api_key',
        api_key: 'sk-test-placeholder', endpoint: site.origin,
      } } });
      if (!onboard.ok()) throw new Error(`BLOCKED: scripted onboarding returned HTTP ${onboard.status()}`);
      // Drive the real sign-in form on this private gateway only.
      await page.goto(`${origin}/#/login`);
      await completeLoginForm(page, admin);
    } finally { await ctx.dispose(); }
    const result = await exercise({
      gateway: origin, site: site.origin, events: site.events, requests: site.requests, bindPrompt: readyPrompt,
    });
    if (site.modelErrors.length) throw new Error(`Local provider errors: ${site.modelErrors.join('; ')}`);
    return result;
  } finally {
    await site.close();
    if (child) await stopChild(child);
    if (fs.existsSync(logPath)) await testInfo.attach('isolated-gateway', { path: logPath, contentType: 'text/plain' });
    await testInfo.attach('local-fixture-receipt', { contentType: 'application/json', body: JSON.stringify({
      events: site.events, requests: site.requests, providerErrors: site.modelErrors, paidCalls: 0,
    }) });
  }
}

export type OldLivePanel = {
  gateway: string;
  site: string;
  events: readonly FixtureEvent[];
  requests: readonly string[];
  bindPrompt: string;
};
