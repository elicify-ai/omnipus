// A process-edge model for the notification specs: an OpenAI-compatible server
// whose streaming chat calls answer as the spec scripts them. The gateway, the
// agent loop, the wire and the page are all real. Every key and secret used
// against it is made up.

import http from 'node:http';
import { expect, type Page } from '@playwright/test';
import type { GatewayProcess } from './gateway-process';

export type ScriptedReply =
  | { answer: string; delayMs?: number }
  | { status: number; body: unknown; headers?: Record<string, string> };

export interface ScriptedCall {
  model: string;
  /** The text of the latest user message. */
  prompt: string;
  /**
   * The text of every user message, joined. A spec that picks a reply by the
   * question uses this: the request ends with a short note the product adds,
   * so the latest user message is not the question.
   */
  asked: string;
}

export interface ScriptedModel {
  url: string;
  calls: ScriptedCall[];
  /** Close the port: every connection is refused until `listen` again. */
  refuse(): Promise<void>;
  listen(): Promise<void>;
  close(): Promise<void>;
}

export const SCRIPTED_ANSWER_ID = 'chatcmpl-scripted-answer';

function lastUserText(messages: unknown): string {
  if (!Array.isArray(messages)) return '';
  const user = [...messages].reverse().find((m) => (m as { role?: string }).role === 'user') as
    | { content?: unknown }
    | undefined;
  if (!user) return '';
  if (typeof user.content === 'string') return user.content;
  return JSON.stringify(user.content);
}

function allUserText(messages: unknown): string {
  if (!Array.isArray(messages)) return '';
  return messages
    .filter((m) => (m as { role?: string }).role === 'user')
    .map((m) => {
      const content = (m as { content?: unknown }).content;
      return typeof content === 'string' ? content : JSON.stringify(content);
    })
    .join('\n');
}

function sse(model: string, delta: Record<string, unknown>, finish: string | null): string {
  return `data: ${JSON.stringify({
    id: SCRIPTED_ANSWER_ID, object: 'chat.completion.chunk', created: 1, model,
    choices: [{ index: 0, delta, finish_reason: finish }],
  })}\n\n`;
}

export async function startScriptedModel(
  models: string[],
  script: (call: ScriptedCall, index: number) => ScriptedReply,
): Promise<ScriptedModel> {
  const calls: ScriptedCall[] = [];
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      if (req.method === 'GET' && req.url?.includes('/models')) {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ object: 'list', data: models.map((id) => ({ id, object: 'model' })) }));
        return;
      }
      if (req.method !== 'POST' || !req.url?.includes('/chat/completions')) {
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { message: 'scripted model: no such route' } }));
        return;
      }
      const body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as {
        model?: string; stream?: boolean; messages?: unknown;
      };
      const model = body.model ?? models[0];
      if (body.stream !== true) {
        // Onboarding and provider checks are not streamed: answer honestly.
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          id: 'chatcmpl-probe', object: 'chat.completion', created: 1, model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
          usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
        }));
        return;
      }
      const call = { model, prompt: lastUserText(body.messages), asked: allUserText(body.messages) };
      calls.push(call);
      const reply = script(call, calls.length - 1);
      if ('status' in reply) {
        res.writeHead(reply.status, { 'Content-Type': 'application/json', ...reply.headers });
        res.end(JSON.stringify(reply.body));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write(sse(model, { role: 'assistant', content: '' }, null));
      setTimeout(() => {
        res.end(sse(model, { content: reply.answer }, null) + sse(model, {}, 'stop') + 'data: [DONE]\n\n');
      }, reply.delayMs ?? 0);
    });
  });

  const port = await new Promise<number>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') reject(new Error('scripted model: no port'));
      else resolve(address.port);
    });
  });
  const closeServer = () => new Promise<void>((resolve) => {
    if (!server.listening) return resolve();
    server.closeAllConnections();
    server.close(() => resolve());
  });

  return {
    url: `http://127.0.0.1:${port}`,
    calls,
    refuse: closeServer,
    listen: () => new Promise<void>((resolve, reject) => {
      server.once('error', reject);
      server.listen(port, '127.0.0.1', () => resolve());
    }),
    close: closeServer,
  };
}

/**
 * Open an isolated gateway signed in with the fixture's own session, so the
 * page and `gateway.apiFetch` share one login (a second sign-in would end the
 * first).
 */
export async function openSignedIn(page: Page, gateway: GatewayProcess): Promise<void> {
  const session = await gateway.browserStorageState();
  await page.context().addCookies(session.cookies);
  await page.goto(gateway.baseURL);
  await expect(page).not.toHaveURL(/\/#\/login/, { timeout: 15_000 });
}
