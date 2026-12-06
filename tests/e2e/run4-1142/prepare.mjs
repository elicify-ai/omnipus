import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';

if (process.env.HEAVY_SLOT !== 'remote') throw new Error('refusing: pod-slot fallback');
const source = process.env.UAT1142_SOURCE;
const scratch = process.env.UAT1142_SCRATCH;
const src = process.env.UAT1142_SRC;
const out = process.env.UAT1142_OUT;
if (![source, scratch, src, out].every((p) => p && path.isAbsolute(p))) throw new Error('absolute job paths required');
const inside = (parent, child) => child === parent || child.startsWith(`${parent}${path.sep}`);
if (inside(source, scratch) || inside(out, scratch) || inside(scratch, out) || !inside(scratch, src)) {
  throw new Error('runner scratch must be outside incoming/output copy-back roots');
}
if (!process.env.OPENROUTER_API_KEY) {
  throw new Error('BLOCKED: OPENROUTER_API_KEY absent; lead must authorize --secret OPENROUTER_API_KEY or approved runner provisioning before GO; no fake model');
}
const input = JSON.parse(fs.readFileSync(new URL('./source-input.json', import.meta.url), 'utf8'));
const hash = (file) => crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
for (const [file, expected] of Object.entries(input.files)) {
  if (hash(path.join(source, file)) !== expected) throw new Error(`incoming source mismatch: ${file}`);
}
for (const [file, expected] of Object.entries(input.payload_files)) {
  if (hash(new URL(file, import.meta.url)) !== expected) throw new Error(`job payload mismatch: ${file}`);
}
// Never build, provision or remove quarantine in the transported worktree.
// A new remote-only copy retains all failed-run state for the owner's cleanup.
const excluded = new Set(['.git', 'node_modules', 'dist', 'test-results', 'playwright-report']);
fs.cpSync(source, src, {
  recursive: true,
  errorOnExist: true,
  force: false,
  filter: (file) => !path.relative(source, file).split(path.sep).some((part) => excluded.has(part)),
});
for (const [file, expected] of Object.entries(input.files)) {
  if (hash(path.join(src, file)) !== expected) throw new Error(`scratch source mismatch: ${file}`);
}
const spec = 'tests/e2e/uat-browser-panel.spec.ts';
const skips = 'tests/e2e/fixtures/skip-tracking.ts';
const fixture = 'tests/e2e/fixtures/browser-panel-local.ts';
let removed = 0;
let candidateSpec = fs.readFileSync(path.join(src, spec), 'utf8').replace(
  /    \/\/ Temporary quarantine:[^\n]*\n    \/\/ https:\/\/github.com\/elicify-ai\/omnipus\/issues\/1142[^\n]*\n    softSkip\(test,[^\n]*\n/g,
  () => { removed++; return ''; },
);
if (removed !== 4) throw new Error(`expected four provisional skip removals, got ${removed}`);
candidateSpec = candidateSpec.replace("import { softSkip } from './fixtures/skip-tracking';\n", '');
if (candidateSpec.includes('softSkip(')) throw new Error('remaining softSkip in candidate spec');
fs.writeFileSync(path.join(src, spec), candidateSpec);
let entries = 0;
const candidateSkips = fs.readFileSync(path.join(src, skips), 'utf8').replace(
  /  \{\n    test: [^\n]+\n    issue: 'https:\/\/github.com\/elicify-ai\/omnipus\/issues\/1142',\n(?:[^\n]*\n)*?  \},\n/g,
  () => { entries++; return ''; },
);
if (entries !== 4) throw new Error(`expected four provisional allowlist removals, got ${entries}`);
fs.writeFileSync(path.join(src, skips), candidateSkips);
fs.mkdirSync(path.join(scratch, 'raw-reports'), { recursive: true });
fs.mkdirSync(path.join(scratch, 'gateway-logs'), { recursive: true });
fs.mkdirSync(path.join(scratch, 'bin'), { recursive: true });
const wrapper = path.join(scratch, 'bin', 'omnipus-debug.mjs');
fs.copyFileSync(new URL('./gateway-wrapper.mjs', import.meta.url), wrapper);
fs.chmodSync(wrapper, 0o700);
const lines = [
  `commit=${input.baseline_sha}`,
  'execution identity=hash-bound uncommitted proof candidate, not an unchanged final Git HEAD',
  `remote scratch=${scratch}`,
  'incoming source is never edited; no local quarantine publication',
  `provisional removals: softSkip=${removed}; allowlist=${entries}`,
];
for (const [file, expected] of Object.entries(input.files)) lines.push(`incoming sha256=${expected} file=${file}`);
for (const file of [spec, skips, fixture]) lines.push(`candidate sha256=${hash(path.join(src, file))} file=${file}`);
for (const [file, expected] of Object.entries(input.payload_files)) lines.push(`payload sha256=${expected} file=${file}`);
fs.writeFileSync(path.join(out, 'source-hashes.log'), `${lines.join('\n')}\n`, { flag: 'wx' });
console.log(`prepared one remote-only candidate; commit=${input.baseline_sha}; source/hash checks complete; quarantines retained in incoming tree`);
