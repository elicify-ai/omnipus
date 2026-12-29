import { request } from '@playwright/test';
import { spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const env = process.env;
const baseURL = new URL(env.OMNIPUS_URL);
const { fallback } = JSON.parse(fs.readFileSync(path.join(env.LV_SOURCE, 'tests/e2e/e2e-model.json'), 'utf8'));
const key = 'sk-test-placeholder';
const text = (content) => typeof content === 'string' ? content : Array.isArray(content)
  ? content.map(part => part?.text ?? '').join('') : '';

// Only the upstream model is simulated; the real engine runs every real tool.
// A chat directive is the spec's existing exact tool request, not network data.
function answer(body) {
  const messages = body.messages ?? [];
  const index = messages.findLastIndex(m => m.role === 'user' && /Call serve_web with path "e2e-live-probe-\d+"/.test(text(m.content)));
  if (index < 0) throw new Error('unexpected streaming prompt (no live probe directive)');
  const directive = text(messages[index].content);
  const fixture = directive.match(/Call serve_web with path "(e2e-live-probe-\d+)"/)[1];
  const needsClick = directive.includes('Call browser_click');
  const actions = needsClick ? ['serve_web', 'browser_navigate', 'browser_click'] : ['serve_web', 'browser_navigate'];
  const offered = new Set((body.tools ?? []).map(t => t.function?.name));
  const since = messages.slice(index + 1);
  const issued = since.flatMap(m => m.tool_calls ?? []);
  const loaded = issued.some(c => c.function?.name === 'ToolSearch');
  const done = new Map(issued.filter(c => actions.includes(c.function?.name)).map(c => [c.function.name, c.id]));
  const todo = actions.find(action => !done.has(action));
  const call = (name, args) => ({ index: 0, id: `live-probe-${name}`, type: 'function', function: { name, arguments: JSON.stringify(args) } });
  const toolResult = (name) => {
    const result = since.find(m => m.role === 'tool' && m.tool_call_id === done.get(name));
    const content = text(result?.content);
    if (!content || /^(error|failed|tool .*not found)\b/i.test(content)) {
      throw new Error(`${name} did not yield a successful tool result: ${content.slice(0, 100).replace(/https?:\/\/\S+/g, '[URL]')}`);
    }
    return content;
  };
  if (todo !== undefined && !offered.has(todo)) {
    if (loaded) throw new Error(`${todo} was not offered after ToolSearch`);
    if (!offered.has('ToolSearch')) throw new Error('gateway did not offer ToolSearch');
    return call('ToolSearch', { names: actions });
  }
  if (todo === 'serve_web') return call(todo, { path: fixture });
  if (todo === 'browser_navigate') {
    const result = JSON.parse(toolResult('serve_web'));
    const url = new URL(result.url);
    if (url.origin !== baseURL.origin || !url.pathname.startsWith('/preview/')) {
      throw new Error('serve_web did not return this gateway’s own preview URL');
    }
    return call(todo, { url: url.href });
  }
  if (todo === 'browser_click') {
    toolResult('browser_navigate');
    return call(todo, { selector: 'body' });
  }
  for (const action of actions) toolResult(action);
  return null;
}

async function provider() {
  const errors = [];
  let complete = 0;
  const server = http.createServer(async (req, res) => {
    const json = (status, data) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(data));
    };
    try {
      if (req.headers.authorization && req.headers.authorization !== `Bearer ${key}`) throw new Error('unexpected provider authorization');
      if (req.method === 'GET' && /^\/(v1\/)?models$/.test(req.url)) {
        return json(200, { object: 'list', data: [{ id: fallback.model, object: 'model' }] });
      }
      if (req.method !== 'POST' || !/^\/(v1\/)?chat\/completions$/.test(req.url)) throw new Error('unexpected provider route');
      const buffers = [];
      for await (const chunk of req) buffers.push(chunk);
      const body = JSON.parse(Buffer.concat(buffers).toString('utf8'));
      if (body.stream !== true) {
        // Onboarding tries a catalog candidate before configuring the chat model.
        const [message] = body.messages ?? [];
        if (typeof body.model !== 'string' || body.messages?.length !== 1 ||
            message?.role !== 'user' || message.content !== 'hi' || body.max_tokens !== 1) {
          throw new Error('unexpected non-streaming validation request');
        }
        console.log('SCRIPTED_PROVIDER onboarding validation');
        return json(200, { id: 'loopback-probe', object: 'chat.completion', model: body.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'ready' }, finish_reason: 'stop' }],
          usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } });
      }
      if (body.model !== fallback.model) throw new Error('unexpected streaming fixture model');
      const call = answer(body);
      if (call) console.log(`SCRIPTED_PROVIDER tool=${call.function.name}`);
      else { complete++; console.log(`SCRIPTED_PROVIDER completed_chats=${complete}`); }
      const sse = (delta, finish_reason) => 'data: ' + JSON.stringify({ id: 'loopback-live-probe',
        object: 'chat.completion.chunk', model: fallback.model, choices: [{ index: 0, delta, finish_reason }] }) + '\n\n';
      res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' });
      res.end(sse(call ? { role: 'assistant', tool_calls: [call] } : { role: 'assistant', content: 'LIVE_PROBE_READY' }, null)
        + sse({}, call ? 'tool_calls' : 'stop') + 'data: [DONE]\n\n');
    } catch (error) {
      errors.push(String(error));
      console.error(`SCRIPTED_PROVIDER ${String(error)}`);
      json(422, { error: { message: 'unexpected scripted provider request; see local fixture receipt' } });
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return { url: `http://127.0.0.1:${server.address().port}`, outcome: () => ({ complete, errors }), close: () => {
    const closed = once(server, 'close');
    server.close();
    server.closeAllConnections();
    return closed;
  } };
}

async function stopChild(child) {
  if (child.exitCode !== null || child.signalCode !== null || !child.pid) return;
  const exited = once(child, 'exit');
  child.kill('SIGTERM');
  if (!await Promise.race([exited.then(() => true), delay(10_000, false, { ref: false })])) {
    child.kill('SIGKILL');
    await exited;
  }
}

export default async function setup() {
  const model = await provider();
  const config = {
    version: 1,
    gateway: { host: '127.0.0.1', port: Number(baseURL.port), public_url: baseURL.origin, preview_enabled: true },
    sandbox: { ssrf: { allow_internal: ['127.0.0.1', '::1', 'localhost'] } },
    tools: { browser: { enabled: true, headless: true, exec_path: env.LV_CHROME, live_view_enabled: true } },
  };
  fs.writeFileSync(path.join(env.OMNIPUS_HOME, 'config.json'), JSON.stringify(config), { flag: 'wx', mode: 0o600 });
  const log = fs.openSync(path.join(env.LV_RUN, 'gateway.log'), 'wx', 0o600);
  const child = spawn(path.join(env.LV_RUN, 'omnipus'), ['gateway', '--allow-empty', '--sandbox=off'], {
    env: { PATH: env.PATH, HOME: env.HOME, TMPDIR: env.TMPDIR, OMNIPUS_HOME: env.OMNIPUS_HOME, OMNIPUS_LOG_LEVEL: 'debug', OMNIPUS_BEARER_TOKEN: '' },
    stdio: ['ignore', log, log],
  });
  fs.closeSync(log);
  let spawnError;
  child.on('error', error => { spawnError = error; });
  const cleanup = async () => { try { await stopChild(child); } finally { await model.close(); } };
  try {
    const ctx = await request.newContext({ baseURL: baseURL.origin });
    try {
      const deadline = Date.now() + 60_000;
      for (;;) {
        if (spawnError) throw spawnError;
        if (child.exitCode !== null) throw new Error(`gateway exited before health: ${child.exitCode}; see ${env.LV_RUN}/gateway.log`);
        try { if ((await ctx.get('/health', { timeout: 1_000 })).ok()) break; }
        catch (error) { if (Date.now() >= deadline) throw error; }
        if (Date.now() >= deadline) throw new Error(`gateway health deadline; see ${env.LV_RUN}/gateway.log`);
        await delay(250);
      }
      const admin = { username: 'admin', password: randomBytes(16).toString('hex') };
      const onboard = await ctx.post('/api/v1/onboarding/complete', { data: { admin, provider: {
        id: fallback.provider, model: fallback.model, auth_method: 'api_key', api_key: key, endpoint: model.url,
      } } });
      if (!onboard.ok()) throw new Error(`loopback onboarding returned HTTP ${onboard.status()}`);
      const login = await ctx.post('/api/v1/auth/login', { data: admin });
      if (!login.ok()) throw new Error(`local person login returned HTTP ${login.status()}`);
      await ctx.storageState({ path: path.join(env.LV_RUN, 'person-auth.json') });
      console.log('E2E_SETUP authenticated real gateway; provider is loopback-only');
    } finally { await ctx.dispose(); }
  } catch (error) {
    await cleanup();
    throw error;
  }
  return async () => {
    await cleanup();
    const { complete, errors } = model.outcome();
    console.log(`E2E_PROVIDER_RECEIPT completed=${complete} errors=${errors.length} real_model_calls=0`);
    if (errors.length || complete !== 4) throw new Error(`scripted setup completed ${complete}/4 chats with ${errors.length} provider errors`);
  };
}
