import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import os from 'node:os';
import { spawn } from 'node:child_process';
import { once } from 'node:events';

const out = process.env.UAT1142_OUT;
const raw = path.join(process.env.UAT1142_SCRATCH, 'raw-reports');
if (!out || process.env.HEAVY_SLOT !== 'remote') throw new Error('remote job output required');
const baseURL = process.env.OMNIPUS_URL;
const gatewayLog = fs.openSync(path.join(out, 'bootstrap-gateway.log'), 'wx');
const gateway = spawn(process.env.OMNIPUS_BINARY, ['gateway', '--allow-empty', '--sandbox=off'], {
  env: { ...process.env, UAT1142_PHASE: 'bootstrap', OMNIPUS_BEARER_TOKEN: '' },
  stdio: ['ignore', gatewayLog, gatewayLog],
});
fs.closeSync(gatewayLog);
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const health = async () => {
  const response = await fetch(`${baseURL}/health`, { signal: AbortSignal.timeout(2000) });
  if (!response.ok) throw new Error(`gateway health=${response.status}`);
  return response.status;
};
const command = async (label, args, extraEnv = {}) => {
  const log = path.join(out, `${label}.log`);
  const fd = fs.openSync(log, 'wx');
  fs.writeSync(fd, `command=npx ${args.join(' ')}\n`);
  const child = spawn('npx', args, {
    env: { ...process.env, ...extraEnv, UAT1142_PHASE: label },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  child.stdout.on('data', (chunk) => fs.writeSync(fd, chunk));
  child.stderr.on('data', (chunk) => fs.writeSync(fd, chunk));
  let spawnError;
  child.on('error', (error) => { spawnError = error; fs.writeSync(fd, `spawn failure: ${error.message}\n`); });
  const [code, signal] = await new Promise((resolve) => child.once('close', (...result) => resolve(result)));
  fs.closeSync(fd);
  const exit = spawnError ? 1 : (code ?? (128 + (os.constants.signals[signal] ?? 0)));
  fs.writeFileSync(path.join(out, `${label}.exit`), `${exit}\n`);
  console.log(`${label}: real exit=${exit}; log=${log}`);
  return exit;
};
const rows = (suite) => [
  ...(suite.specs ?? []).flatMap((spec) => (spec.tests ?? []).map((test) => ({ title: spec.title, test }))),
  ...(suite.suites ?? []).flatMap(rows),
];
const reportRows = (report) => (report.suites ?? []).flatMap(rows);
const titles = new Set([
  'UAT-13 — video is smooth, and it is really video',
  'UAT-14 — a click lands where you clicked, and the page responds',
  'UAT-15 (human half) — taking the wheel and handing it back is visible and matches reality',
  'UAT-15 (agent half) — after you release, the agent acts with no take-over step and no prompt',
]);
function validatePositive(report, exit) {
  const tests = reportRows(report);
  const byTitle = new Map();
  for (const { title, test } of tests) {
    if (!titles.has(title)) return false;
    byTitle.set(title, (byTitle.get(title) ?? 0) + 1);
    if (test.projectName !== 'default' || test.expectedStatus !== 'passed' || test.status !== 'expected' ||
        test.results.length !== 1 || test.results[0].status !== 'passed' || test.results[0].retry !== 0) return false;
  }
  return exit === 0 && tests.length === 20 && byTitle.size === 4 && [...byTitle.values()].every((n) => n === 5) &&
    report.stats.expected === 20 && report.stats.skipped === 0 && report.stats.flaky === 0 &&
    report.stats.unexpected === 0 && (report.errors ?? []).length === 0;
}
function validateNegative(report, exit, log) {
  const tests = reportRows(report);
  if (exit === 0 || tests.length !== 4 || new Set(tests.map(({ title }) => title)).size !== 4 ||
      report.stats.expected !== 0 || report.stats.skipped !== 0 || report.stats.flaky !== 0 ||
      report.stats.unexpected !== 4 || (report.errors ?? []).length !== 0) return false;
  for (const { title, test } of tests) {
    const result = test.results?.[0];
    if (!titles.has(title) || test.expectedStatus !== 'passed' || test.projectName !== 'default' ||
        test.status !== 'unexpected' || test.results.length !== 1 || result.status !== 'failed' || result.retry !== 0) return false;
    const message = (result.errors ?? [result.error]).filter(Boolean).map((error) => error.message ?? '').join('\n');
    const plain = message.replaceAll('\\', '');
    const fixtureFailure = /net::ERR_CONNECTION_REFUSED|scrolling in the panel moved almost nothing/.test(plain) ||
      (/toHaveValue/.test(plain) && /127\.0\.0\.1:[0-9]+/.test(plain));
    // Same failure categories as run three. A new first-frame wait failure is
    // NOT accepted as stopped-fixture proof, nor are auth/video setup failures.
    if (!fixtureFailure || /BLOCKED: no live video|never decoded a single frame|private login issued no session/.test(plain)) {
      console.error(`negative control wrong failure for ${title}: ${plain.slice(0, 500)}`);
      return false;
    }
  }
  return (log.match(/stopped fixture probe=ECONNREFUSED port=/g) ?? []).length >= 4 &&
    (log.match(/negative control: fixture stopped; gateway health=200/g) ?? []).length >= 4 &&
    (log.match(/gateway health before owned shutdown=200/g) ?? []).length >= 4;
}
function readReport(label) {
  const file = path.join(raw, `${label}.json`);
  if (!fs.existsSync(file)) return undefined;
  const bytes = fs.readFileSync(file);
  const report = JSON.parse(bytes.toString('utf8'));
  // These are derived text extracts, NOT original Playwright JSON reports.
  // Keep the originals, including binary attachments, only in runner scratch.
  const extract = {
    kind: 'derived-text-extract', original: file,
    sha256: crypto.createHash('sha256').update(bytes).digest('hex'),
    stats: report.stats, globalErrors: report.errors ?? [],
    tests: reportRows(report).map(({ title, test }) => ({
      title, projectName: test.projectName, expectedStatus: test.expectedStatus, status: test.status,
      results: test.results.map((result) => ({
        status: result.status, retry: result.retry, duration: result.duration,
        startTime: result.startTime, errors: result.errors ?? [result.error].filter(Boolean),
      })),
    })),
  };
  fs.writeFileSync(path.join(out, `${label}-report.log`), `${JSON.stringify(extract, null, 2)}\n`);
  const observations = [];
  for (const { title, test } of reportRows(report)) {
    for (const result of test.results) {
      for (const attachment of result.attachments ?? []) {
        if (attachment.contentType !== 'text/plain' ||
            !['idle-fps', 'scroll-response', 'local-input-response', 'private-gateway'].includes(attachment.name)) continue;
        let text;
        if (attachment.body !== undefined) text = Buffer.from(attachment.body, 'base64').toString('utf8');
        else if (attachment.path) text = fs.readFileSync(attachment.path, 'utf8');
        if (text !== undefined) observations.push({ title, startTime: result.startTime, retry: result.retry, name: attachment.name, text });
      }
    }
  }
  fs.writeFileSync(path.join(out, `${label}-fps-and-fixture.log`), `${observations.map((value) => JSON.stringify(value)).join('\n')}\n`);
  return report;
}

let currentStep = 'bootstrap-health';
let negativeStarted = false;
const result = { positiveOK: false, negativeStarted: false };
try {
  let ready = false;
  for (let i = 0; i < 120; i++) {
    if (gateway.exitCode !== null || gateway.signalCode !== null) throw new Error(`bootstrap gateway exited ${gateway.exitCode} signal=${gateway.signalCode}`);
    try { await health(); ready = true; break; } catch (error) {
      if (i === 119) throw error;
      await delay(1000);
    }
  }
  if (!ready) throw new Error('bootstrap gateway not ready');
  console.log(`bootstrap gateway ready pid=${gateway.pid}; health=200; baseURL=${baseURL}`);
  const scope = ['playwright', 'test', 'tests/e2e/uat-browser-panel.spec.ts', '--project=default', '--grep', 'UAT-(13|14|15)', '--retries=0', '--workers=1'];
  currentStep = 'positive';
  result.positiveExit = await command('positive', [...scope, '--repeat-each=5', '--reporter=list,json', `--output=${path.join(raw, 'positive-artifacts')}`], {
    UAT1142_STOP_FIXTURE: '0', PLAYWRIGHT_JSON_OUTPUT_NAME: path.join(raw, 'positive.json'),
    OMNIPUS_SKIP_MANIFEST_PATH: path.join(raw, 'positive-skip-manifest.json'),
  });
  const positiveReport = readReport('positive');
  result.positiveOK = positiveReport ? validatePositive(positiveReport, result.positiveExit) : false;
  result.positiveLine = `20-attempt proof: ${result.positiveOK ? '20/20 first-attempt; skipped=0 flaky=0 unexpected=0 retries=0' : 'OPEN — strict 20/20 requirement not met; controls NOT RUN'}`;
  console.log(result.positiveLine);
  fs.writeFileSync(path.join(out, 'positive-validation.exit'), result.positiveOK ? '0\n' : '1\n');
  if (!result.positiveOK) {
    currentStep = result.positiveExit === 0 ? 'positive-validation' : 'positive';
    throw new Error('positive step did not pass strictly; stopped before fixture controls');
  }
  currentStep = 'negative';
  await health();
  negativeStarted = true;
  result.negativeExit = await command('negative', [...scope, '--repeat-each=1', '--reporter=list,json', `--output=${path.join(raw, 'negative-artifacts')}`], {
    UAT1142_STOP_FIXTURE: '1', PLAYWRIGHT_JSON_OUTPUT_NAME: path.join(raw, 'negative.json'),
    OMNIPUS_SKIP_MANIFEST_PATH: path.join(raw, 'negative-skip-manifest.json'),
  });
  result.bootstrapHealth = await health();
  const negativeReport = readReport('negative');
  result.negativeOK = negativeReport ? validateNegative(negativeReport, result.negativeExit, fs.readFileSync(path.join(out, 'negative.log'), 'utf8')) : false;
  result.negativeLine = `stopped-fixture control: ${result.negativeOK ? '4/4 fail on the absent fixture; own gateways healthy before shutdown' : 'OPEN — four fixture-specific failures with healthy gateways not established'}; bootstrap health=${result.bootstrapHealth}`;
  console.log(result.negativeLine);
  fs.writeFileSync(path.join(out, 'negative-validation.exit'), result.negativeOK ? '0\n' : '1\n');
  if (!result.negativeOK) {
    currentStep = 'negative-validation';
    throw new Error('stopped-fixture control did not establish all four intended failures');
  }
} catch (error) {
  fs.writeFileSync(path.join(out, 'stopped-step.txt'), `${currentStep}\n`);
  throw error;
} finally {
  result.negativeStarted = negativeStarted;
  fs.writeFileSync(path.join(out, 'proof-result.log'), `${JSON.stringify(result, null, 2)}\n`);
  if (gateway.exitCode === null && gateway.signalCode === null) {
    const closed = once(gateway, 'close');
    gateway.kill('SIGTERM');
    await closed;
  }
  console.log(`bootstrap gateway owned shutdown complete; home preserved=${process.env.OMNIPUS_HOME}`);
}
