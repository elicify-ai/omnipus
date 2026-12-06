import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { spawn } from 'node:child_process';

if (process.env.HEAVY_SLOT !== 'remote') throw new Error('refusing: pod-slot fallback');
const out = process.env.UAT1142_OUT;
const scratch = process.env.UAT1142_SCRATCH;
const src = process.env.UAT1142_SRC;
const job = process.env.UAT1142_JOB;
const gatewayLogs = path.join(scratch, 'gateway-logs');
const env = {
  ...process.env,
  UAT1142_REAL_BINARY: path.join(scratch, 'bin', 'omnipus-ci'),
  OMNIPUS_BINARY: path.join(scratch, 'bin', 'omnipus-debug.mjs'),
  OMNIPUS_HOME: path.join(scratch, 'bootstrap-home'),
  OMNIPUS_AUTH_FILE: path.join(scratch, 'auth', 'admin.json'),
  PLAYWRIGHT_BROWSERS_PATH: path.join(scratch, 'viewer-browsers'),
  UAT1142_GATEWAY_LOGS: gatewayLogs,
  OMNIPUS_LOG_LEVEL: 'debug',
  OMNIPUS_LOG_FILE: '',
};
let child;
let interrupted;
for (const signal of ['SIGTERM', 'SIGINT']) {
  process.on(signal, () => {
    interrupted = signal;
    if (child && child.exitCode === null && child.signalCode === null) process.kill(-child.pid, signal);
  });
}
let exit = 1;
try {
  child = spawn('bash', [path.join(job, 'build-test.sh')], {
    cwd: src, env, stdio: 'inherit', detached: true,
  });
  let spawnError;
  child.on('error', (error) => { spawnError = error; console.error(`build/test spawn failure: ${error.message}`); });
  const [code, signal] = await new Promise((resolve) => child.once('close', (...result) => resolve(result)));
  exit = spawnError ? 1 : (code ?? (128 + (os.constants.signals[signal] ?? 0)));
  if (interrupted) exit = 128 + (os.constants.signals[interrupted] ?? 0);
} finally {
  // Copy every per-gateway text log even when lint, the positive phase or a
  // control fails. Never copy a home, binary, browser, screenshot or raw report.
  const pressure = [];
  const inventory = [];
  let instrumentComplete = true;
  const destination = path.join(out, 'gateway-logs');
  fs.mkdirSync(destination, { recursive: true });
  for (const name of fs.readdirSync(gatewayLogs).sort()) {
    if (!/^gateway-[0-9]+\.log$/.test(name)) throw new Error(`unexpected gateway-log artifact: ${name}`);
    const from = path.join(gatewayLogs, name);
    if (!fs.lstatSync(from).isFile()) throw new Error(`not a gateway text log: ${from}`);
    const text = fs.readFileSync(from, 'utf8');
    fs.copyFileSync(from, path.join(destination, name));
    const closed = /wrapper child close: code=.*instrumentFailure=false spawnFailure=false/.test(text);
    instrumentComplete &&= closed;
    const lines = text.split('\n').filter((line) => line.includes('input pressure signal sent'));
    for (const line of lines) pressure.push(`${name}: ${line}`);
    inventory.push(`${name}: bytes=${fs.statSync(from).size}; drained=${closed}; input-pressure-lines=${lines.length}; first=${text.split('\n')[0]}`);
  }
  fs.writeFileSync(path.join(out, 'input-pressure.log'), `${pressure.join('\n')}\n`);
  fs.writeFileSync(path.join(out, 'gateway-log-inventory.log'), `${inventory.join('\n')}\n`);
  fs.appendFileSync(path.join(out, 'summary.log'),
    `remote scratch preserved=${scratch}\nper-gateway Debug logs=${inventory.length}; pressure lines=${pressure.length}; drained=${instrumentComplete}\n` +
    'Original raw reports/attachments, browsers, binary and bootstrap/auth homes stay on runner; copied-back reports are labelled derived text.\n' +
    'Pressure diagnosis=OPEN pending log/fps correlation; an empty pressure extract is not proof of no pressure.\n' +
    'Independent final-head R5 audit, named weakened-line exception, and actual model cost remain OPEN.\n');
  if (exit === 0 && (!instrumentComplete || inventory.length === 0)) {
    fs.writeFileSync(path.join(out, 'stopped-step.txt'), 'gateway-log-instrument\n');
    console.error('OPEN: gateway Debug log capture incomplete');
    exit = 1;
  }
  // Only immutable incoming hashes are checked here; the scratch candidate is
  // intentionally different at the four quarantines and remains unpublished.
  const input = JSON.parse(fs.readFileSync(path.join(job, 'source-input.json'), 'utf8'));
  const { createHash } = await import('node:crypto');
  for (const [file, expected] of Object.entries(input.files)) {
    const actual = createHash('sha256').update(fs.readFileSync(path.join(process.env.UAT1142_SOURCE, file))).digest('hex');
    if (actual !== expected) {
      fs.writeFileSync(path.join(out, 'stopped-step.txt'), 'incoming-source-mutated\n');
      console.error(`OPEN: transported source changed unexpectedly: ${file}`);
      if (exit === 0) exit = 1;
    }
  }
}
fs.writeFileSync(path.join(out, 'build-and-proof.exit'), `${exit}\n`);
process.exitCode = exit;
