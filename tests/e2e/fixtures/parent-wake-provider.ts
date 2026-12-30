import http from 'node:http';
import { E2E_FALLBACK } from './e2e-model';

export const PARENT_WAKE_TASK = 'Reply with the single word HELLO_HELPER and then stop.';
export const PARENT_WAKE_HELPER = 'HELLO_HELPER';
export const PARENT_WAKE_PARTIAL = 'WOKEN_PARTIAL';

// not-wire-format: fixture controls for the scripted model, not an Omnipus wire type.
export interface ParentWakeProvider {
  url: string;
  setAgentId: (id: string) => void;
  releaseHelper: () => void;
  releaseWake: () => void;
  failures: () => string[];
  close: () => Promise<void>;
}

/**
 * Scripted OpenAI-compatible provider for Test 26.
 * A genuine matching user sentence is acknowledged without delegation.
 * The next request that offers `delegate` launches one helper. Its completion
 * is held until releaseHelper(), so the parent can finish its launch reply.
 * Only a parent request with a delegate tool-call history AND the actual
 * hand-back sentence starts the held partial wake response.
 */
export async function startParentWakeProvider(): Promise<ParentWakeProvider> {
  return startProvider();
}

type Script = (body: Record<string, unknown>, res: http.ServerResponse, agentId: string, failures: string[]) => void;

async function startProvider(script?: Script): Promise<ParentWakeProvider> {
  let agentId = '';
  let delegated = false;
  let helperDone = false;
  let matchingRecorded = false;
  let release!: () => void;
  let releaseHelper!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  const helperHeld = new Promise<void>((resolve) => { releaseHelper = resolve; });
  const wakeText = `A delegated session handed back (final): ${PARENT_WAKE_HELPER}`;
  const failures: string[] = [];

  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      if (req.method === 'GET' && req.url?.includes('/models')) {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] }));
        return;
      }
      if (req.method !== 'POST' || !req.url?.includes('/chat/completions')) {
        failures.push(`unexpected provider route: ${req.method} ${req.url}`);
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { message: failures.at(-1) } }));
        return;
      }
      let body: Record<string, unknown>;
      try {
        body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as Record<string, unknown>;
      } catch (err) {
        failures.push(`invalid provider request JSON: ${String(err)}`);
        res.writeHead(400, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { message: failures.at(-1) } }));
        return;
      }
      if (body.stream !== true) {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          id: 'parent-wake-validation', object: 'chat.completion', model: E2E_FALLBACK.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }],
          usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
        }));
        return;
      }
      if (script) {
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        script(body, res, agentId, failures);
        return;
      }
      const names = toolNames(body.tools);
      const blob = JSON.stringify(body.messages ?? []);
      const parentCallAt = blob.indexOf('"id":"parent-wake-delegate"');
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      if (!matchingRecorded && !delegated && blob.includes(wakeText)) {
        matchingRecorded = true;
        res.end(chunk({ role: 'assistant', content: 'Recorded your matching sentence.' }, 'stop') + 'data: [DONE]\n\n');
        return;
      }
      if (!delegated && names.includes('delegate')) {
        if (agentId === '') {
          failures.push('delegate was offered before the test set the agent id');
        }
        delegated = true;
        res.end(
          chunk({ tool_calls: [{ index: 0, id: 'parent-wake-delegate', type: 'function', function: {
            name: 'delegate',
            arguments: JSON.stringify({
              action: 'run',
              agent_id: agentId,
              label: 'hello helper',
              task: PARENT_WAKE_TASK,
            }),
          } }] }, null) +
          chunk({}, 'tool_calls') + 'data: [DONE]\n\n',
        );
        return;
      }
      if (!delegated) {
        failures.push('delegate tool was not offered');
        res.end(chunk({ role: 'assistant', content: 'FIXTURE_ERROR: delegate tool was not offered' }, 'stop') + 'data: [DONE]\n\n');
        return;
      }
      // The matching person's sentence precedes the delegate call. A real
      // wake input follows it, so old positive-control text cannot wake us.
      if (parentCallAt >= 0 && blob.lastIndexOf(wakeText) > parentCallAt) {
        res.write(chunk({ role: 'assistant', content: PARENT_WAKE_PARTIAL }, null));
        void held.then(() => {
          res.end(chunk({ content: ' and the rest' }, 'stop') + 'data: [DONE]\n\n');
        });
        return;
      }
      if (parentCallAt >= 0) {
        res.end(chunk({ role: 'assistant', content: 'Launched' }, 'stop') + 'data: [DONE]\n\n');
        return;
      }
      if (!helperDone) {
        helperDone = true;
        void helperHeld.then(() => {
          res.end(chunk({ role: 'assistant', content: PARENT_WAKE_HELPER }, 'stop') + 'data: [DONE]\n\n');
        });
        return;
      }
      res.end(chunk({ role: 'assistant', content: 'ok' }, 'stop') + 'data: [DONE]\n\n');
    });
  });

  const url = await new Promise<string>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') {
        reject(new Error('parent-wake provider: no ephemeral port'));
        return;
      }
      resolve(`http://127.0.0.1:${address.port}`);
    });
  });

  return {
    url,
    setAgentId: (id: string) => { agentId = id; },
    releaseHelper,
    releaseWake: release,
    failures: () => [...failures],
    close: async () => {
      releaseHelper();
      release();
      await new Promise<void>((resolve, reject) => {
        server.close((err) => (err ? reject(err) : resolve()));
        server.closeAllConnections();
      });
    },
  };
}

// Two distinct user turns, call ids, helper tasks and result gates. The default
// Test 26 provider still uses its original single helper and held parent wake.
export const ACTIVITY_HELPERS = [1, 2].map((n) => ({
  prompt: `Launch Activity helper ${n}.`,
  label: `Activity helper ${n}`,
  task: `Return just ACTIVITY_HELPER_${n}_DONE.`,
  result: `ACTIVITY_HELPER_${n}_DONE`,
  callId: `activity-focus-delegate-${n}`,
}));

export function activityFocusMatch(text: string) {
  const child = ACTIVITY_HELPERS.findIndex((helper) => text.includes(helper.task));
  if (child !== -1) return { kind: 'child', helperIndex: child } as const;
  const wake = ACTIVITY_HELPERS.findIndex((helper) => text.includes(`A delegated session handed back (final): ${helper.result}`));
  if (wake !== -1) return { kind: 'wake', helperIndex: wake } as const;
  const launch = ACTIVITY_HELPERS.findIndex((helper) => text.includes(helper.prompt));
  if (launch !== -1) return { kind: 'launch', helperIndex: launch } as const;
  return undefined;
}

function activityFocusText(content: unknown): string {
  if (typeof content === 'string') return content;
  if (!Array.isArray(content)) return '';
  return (content as unknown[]).flatMap((part) => part && typeof part === 'object' && 'type' in part && part.type === 'text'
    && 'text' in part && typeof part.text === 'string' ? [part.text] : []).join('');
}

function activityFocusContentType(content: unknown): string {
  return Array.isArray(content) ? 'array' : content === null ? 'null' : typeof content;
}

export function activityFocusUserIndex(messages: readonly unknown[]): number {
  // Gateway tool notes may also arrive as user messages after the fixture turn.
  for (let index = messages.length - 1; index >= 0; index--) {
    const message = messages[index];
    if (!message || typeof message !== 'object' || !('role' in message) || message.role !== 'user' ||
      !('content' in message)) continue;
    if (activityFocusMatch(activityFocusText(message.content))) return index;
  }
  return -1;
}

export const ACTIVITY_PARENT_PARTIAL = 'Activity parent reply in progress';
export const ACTIVITY_PARENT_SUFFIX = ' and finished.';

export async function startActivityFocusProvider() {
  let parentHold: Promise<void> | undefined;
  let releaseParent: (() => void) | undefined;
  const launches = ACTIVITY_HELPERS.map((helper) => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    return { ...helper, held, release, launched: false, requested: false };
  });
  const provider = await startProvider((body, res, agentId, failures) => {
    const messages = (Array.isArray(body.messages) ? body.messages : []) as Array<{
      role?: string; content?: unknown; tool_call_id?: string;
    }>;
    const userIndex = activityFocusUserIndex(messages);
    const user = messages[userIndex];
    const reply = (content: string) => res.end(chunk({ role: 'assistant', content }, 'stop') + 'data: [DONE]\n\n');
    const match = activityFocusMatch(activityFocusText(user?.content));
    const launch = match?.kind === 'launch' ? launches[match.helperIndex] : undefined;
    const child = match?.kind === 'child' ? launches[match.helperIndex] : undefined;
    if (launch) {
      if (messages.slice(userIndex + 1).some((message) =>
        message.role === 'tool' && message.tool_call_id === launch.callId)) {
        if (parentHold) {
          res.write(chunk({ role: 'assistant', content: ACTIVITY_PARENT_PARTIAL }, null));
          void parentHold.then(() => {
            res.end(chunk({ content: ACTIVITY_PARENT_SUFFIX }, 'stop') + 'data: [DONE]\n\n');
          });
        } else {
          reply(`Launched ${launch.label}.`);
        }
        return;
      }
      if (agentId && toolNames(body.tools).includes('delegate') && !launch.launched) {
        launch.launched = true;
        res.end(chunk({ tool_calls: [{ index: 0, id: launch.callId, type: 'function', function: {
          name: 'delegate',
          arguments: JSON.stringify({ action: 'run', agent_id: agentId, label: launch.label, task: launch.task }),
        } }] }, null) + chunk({}, 'tool_calls') + 'data: [DONE]\n\n');
        return;
      }
    } else if (child?.launched && !child.requested) {
      child.requested = true;
      void child.held.then(() => reply(child.result));
      return;
    } else if (match?.kind === 'wake') {
      reply(`Acknowledged ${launches[match.helperIndex].label}.`);
      return;
    }
    const detail = describeActivityFocusRequest(body, Boolean(agentId), launch?.launched ?? false);
    // This private fixture sees synthetic user turns. Do not dump system prompts,
    // tool results, non-text parts, or the request body into CI logs.
    console.error('[activity-focus fixture mismatch]', detail, JSON.stringify(messages.map((message) => ({
      role: message?.role,
      contentType: activityFocusContentType(message?.content),
      fixtureUserPrefix: message?.role === 'user' ? activityFocusText(message.content).slice(0, 200) : undefined,
    }))));
    failures.push(detail);
    reply(`FIXTURE_ERROR: ${detail}`);
  });
  return {
    url: provider.url,
    setAgentId: provider.setAgentId,
    failures: provider.failures,
    requestedHelpers: () => launches.filter((helper) => helper.requested).map((helper) => helper.label),
    releaseHelper: (index: 0 | 1) => launches[index].release(),
    holdParentReply: () => {
      if (parentHold) throw new Error('Activity parent reply hold already armed');
      parentHold = new Promise<void>((resolve) => { releaseParent = resolve; });
      return () => {
        parentHold = undefined;
        releaseParent?.();
        releaseParent = undefined;
      };
    },
    close: async () => {
      releaseParent?.();
      for (const helper of launches) helper.release();
      await provider.close();
    },
  };
}

export function describeActivityFocusRequest(body: Record<string, unknown>, agentIdSet: boolean, alreadyLaunched = false): string {
  const messages: unknown[] = Array.isArray(body.messages) ? body.messages : [];
  const user = messages.slice().reverse().find((message): message is { role: 'user'; content?: unknown } =>
    !!message && typeof message === 'object' && 'role' in message && message.role === 'user');
  const content = user?.content;
  const type = activityFocusContentType(content);
  const text = activityFocusText(content);
  const yesNo = (value: boolean) => value ? 'yes' : 'no';
  const selected = messages[activityFocusUserIndex(messages)] as { content?: unknown } | undefined;
  return `unexpected Activity focus provider request: delegate_offered=${yesNo(toolNames(body.tools).includes('delegate'))} ` +
    `agent_id_set=${yesNo(agentIdSet)} launch_match=${yesNo(activityFocusMatch(activityFocusText(selected?.content))?.kind === 'launch')} ` +
    `already_launched=${yesNo(alreadyLaunched)} user_type=${type} user_prefix=${JSON.stringify(text.slice(0, 80))}`;
}

function toolNames(tools: unknown): string[] {
  if (!Array.isArray(tools)) return [];
  return tools.flatMap((tool) => {
    const name = (tool as { function?: { name?: string } }).function?.name;
    return name ? [name] : [];
  });
}

function chunk(delta: Record<string, unknown>, finishReason: string | null): string {
  return 'data: ' + JSON.stringify({
    id: 'parent-wake-stream', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
    created: Math.floor(Date.now() / 1000),
    choices: [{ index: 0, delta, finish_reason: finishReason }],
  }) + '\n\n';
}
