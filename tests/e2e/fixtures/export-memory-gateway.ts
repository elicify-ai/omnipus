// #1094 row 11: private gateway lifecycle that retains its fixture home.
// GatewayProcess.stop removes its home, including on failure. Share the
// suite's port/readiness helpers, not its destructive cleanup path.
import { spawn, type ChildProcess } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { closeSync, existsSync, mkdtempSync, openSync, writeFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import type { BrowserContext } from '@playwright/test';
import { BOOT_HEALTH_TIMEOUT_MS, DEFAULT_OMNIPUS_BINARY, getFreePort, pollUntilHealthy, waitForHealth } from '../setup';
import { pickFreshPort } from './gateway-process';
import { E2E_FALLBACK } from './e2e-model';

function waitForExit(child: ChildProcess, timeout: number): Promise<boolean> {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) return Promise.resolve(true);
  return new Promise((resolve) => {
    const onExit = () => { clearTimeout(timer); resolve(true); };
    const timer = setTimeout(() => { child.off('exit', onExit); resolve(false); }, timeout);
    child.once('exit', onExit);
  });
}

async function stopChild(child: ChildProcess) {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) return;
  child.kill('SIGTERM');
  if (await waitForExit(child, 10_000)) return;
  child.kill('SIGKILL');
  if (!(await waitForExit(child, 10_000))) throw new Error('Owned export-memory gateway did not exit');
}

/** Boot and log in using THIS browser context, never a shared CI cookie jar. */
export async function startExportMemoryGateway(
  label: 'source' | 'destination',
  providerURL: string,
  context: BrowserContext,
  avoidPorts: ReadonlySet<number>,
) {
  const binary = process.env.OMNIPUS_BINARY ?? DEFAULT_OMNIPUS_BINARY;
  if (!existsSync(binary)) throw new Error(`BLOCKED: gateway binary not found at ${binary} (#1094 row 11)`);
  const port = await pickFreshPort(avoidPorts, getFreePort);
  const baseURL = `http://127.0.0.1:${port}`;
  // Isolated session/key files belong to the temp home, not uploaded browser artifacts.
  const home = mkdtempSync(path.join(os.tmpdir(), `omnipus-export-memory-${label}-`));
  writeFileSync(path.join(home, 'config.json'), JSON.stringify({
    version: 1,
    gateway: { host: '127.0.0.1', port, dev_mode_bypass: false },
    sandbox: { ssrf: { allow_internal: ['127.0.0.1'] } },
  }), { mode: 0o600 });
  const log = path.join(home, 'fixture-process.log');
  const fd = openSync(log, 'wx', 0o600);
  let child: ChildProcess;
  try {
    child = spawn(binary, ['gateway', '--allow-empty', '--sandbox=off'], {
      env: { ...process.env, OMNIPUS_HOME: home, OMNIPUS_GATEWAY_HOST: '127.0.0.1',
        OMNIPUS_GATEWAY_PORT: String(port), OMNIPUS_BEARER_TOKEN: '' },
      stdio: ['ignore', fd, fd],
    });
  } finally {
    closeSync(fd);
  }
  try {
    // Register the error handler immediately; a spawn error is not a hang or RED.
    await new Promise<void>((resolve, reject) => {
      child.once('spawn', resolve);
      child.once('error', reject);
    });
    // A competing listener may take a just-released port. Do not send
    // onboarding to it even if its /health returns 200: first require the
    // post-bind ready line from the owned child's private log.
    const ownedListener = await pollUntilHealthy({
      intervalMs: 200,
      consecutiveFailThreshold: Math.ceil(BOOT_HEALTH_TIMEOUT_MS / 200),
      hardBackstopMs: 2 * BOOT_HEALTH_TIMEOUT_MS,
      checkFatalError: () => child.exitCode !== null || child.signalCode !== null ? new Error('Owned child exited') : undefined,
      probe: async () => ({ ok: (await readFile(log, 'utf8')).includes(`Health endpoints available at ${baseURL}/health`) }),
    });
    if (ownedListener.kind !== 'ready') throw new Error(`Owned listener never became ready: ${ownedListener.kind}`);
    await waitForHealth(baseURL, BOOT_HEALTH_TIMEOUT_MS, child);
    const username = `backup-${label}`;
    const password = randomUUID(); // synthetic, isolated fixture credential
    const onboard = await context.request.post(`${baseURL}/api/v1/onboarding/complete`, {
      data: {
        provider: { auth_method: 'api_key', id: E2E_FALLBACK.provider, model: E2E_FALLBACK.model,
          api_key: 'sk-test-placeholder', endpoint: providerURL },
        admin: { username, password },
      },
      timeout: 30_000,
    });
    if (onboard.status() !== 200) throw new Error(`New ${label} gateway onboarding returned ${onboard.status()}`);
    const cookies = await context.cookies(baseURL);
    if (!cookies.some(({ name }) => name === 'omnipus-session')) throw new Error(`New ${label} gateway did not set a session cookie`);
    const csrf = cookies.find(({ name }) => name === 'csrf' || name === '__Host-csrf');
    if (!csrf) throw new Error(`New ${label} gateway did not set a CSRF cookie`);
    return { baseURL, port, home, csrf: csrf.value, stop: () => stopChild(child) };
  } catch (error) {
    let stopFailure: { error: unknown } | undefined;
    try { await stopChild(child); }
    catch (stopError) { stopFailure = { error: stopError }; }
    if (stopFailure) {
      throw new AggregateError([error, stopFailure.error], `Could not start or stop ${label} gateway; log: ${log}`, { cause: error });
    }
    throw new Error(`Could not start ${label} gateway; log: ${log}`, { cause: error });
  }
}
