import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import ts from 'typescript';
import { expect } from '@playwright/test';

// Run the actual assertions without registering a Playwright suite or opening a browser.
function load(path, names, entry) {
  const file = ts.createSourceFile(path, readFileSync(path, 'utf8'), ts.ScriptTarget.Latest, true);
  const found = new Map();
  for (const statement of file.statements) {
    const name = ts.isFunctionDeclaration(statement) ? statement.name?.text :
      ts.isVariableStatement(statement) ? statement.declarationList.declarations[0]?.name.getText(file) : undefined;
    if (names.includes(name)) {
      assert(!found.has(name), `ambiguous declaration ${name}`);
      found.set(name, statement.getText(file).replace(/^export /, ''));
    }
  }
  assert.deepEqual([...found.keys()].sort(), [...names].sort());
  const result = ts.transpileModule([...found.values()].join('\n'), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 }, reportDiagnostics: true,
  });
  assert.deepEqual(result.diagnostics, []);
  return runInNewContext(`${result.outputText}\n${entry}`, { expect, console });
}

const main = load('tests/e2e/browser-live-video.spec.ts', [
  'oldSoundTailAllowanceMs', 'newSoundLeadFailureMs', 'expectSoundBoundaryTiming',
], 'expectSoundBoundaryTiming');
const base = { newPicture: true, oldUntilMs: 0, newOnOld: 0, newOnUnknown: 0, newLeadOverOldPictureMs: 0, newFromMs: 0, newBeforeMarker: false };
let cases = 0;
function check(label, run, error) {
  if (error) assert.throws(run, error, label);
  else assert.doesNotThrow(run, label);
  cases++;
  console.log(`VERIFIED ${label}`);
}
for (const phase of ['switch', 'open']) {
  for (const lead of [79, 80, 81]) {
    const row = phase === 'open' ? { newOnOld: 1, newFromMs: lead + 120, newLeadOverOldPictureMs: lead } : { newFromMs: lead };
    check(`S9 ${phase} ${lead} ms`, () => main({ ...base, ...row }, phase),
      lead >= 80 ? new RegExp(`new-tab tone started ${lead} ms before`) : undefined);
  }
}
for (const phase of ['switch', 'open']) {
  check(`S9 ${phase}: pre-action is red regardless of short nominal lead`,
    () => main({ ...base, newBeforeMarker: true, newFromMs: 45, newLeadOverOldPictureMs: 45 }, phase),
    /already audible at or before the action mark; lead not measurable/);
}
check('S9 reports 150 ms of old sound through unknown frames',
  () => main({ ...base, oldUntilMs: 150 }, 'open'), /old-tab tone lasted 150 ms/);
check('S9 open: new tone on its own blank picture', () => main({ ...base, newFromMs: 140 }, 'open'));
check('S9 open: detected overlap without departure even with zero unknown-tone windows',
  () => main({ ...base, newOnOld: 1 }, 'open'), /without a usable departure frame/);
check('S9 open: independent unknown-picture control',
  () => main({ ...base, newOnUnknown: 1 }, 'open'), /over an unidentified picture/);
for (const tail of [69, 70, 71]) {
  check(`S9 old tail ${tail} ms`, () => main({ ...base, oldUntilMs: tail }, 'switch'),
    tail > 70 ? /old-tab tone lasted 71 ms/ : undefined);
}

const auxiliary = load('tests/e2e/fixtures/live-sound-transition.ts', [
  'observationSeconds', 'TAB_AUDIO_PICTURE_SKEW_MS', 'measureToneWindow', 'expectSoundWithinPictureSkew',
], 'expectSoundWithinPictureSkew');
function course(sampleRate, oldHz, newHz, leadMs) {
  const pictureAt = 1, width = sampleRate / 50, start = Math.round((1 - leadMs / 1000) * sampleRate);
  const samples = Array.from({ length: 4 * sampleRate }, (_, i) =>
    i < start ? 0 : 0.25 * Math.sin(2 * Math.PI * newHz * (i - start) / sampleRate));
  return { data: { sampleRate, clickAt: 0.7, pictureAt, windows: [{ start: 0, samples }] }, windows: [{ length: width }], oldHz, newHz };
}
for (const [label, oldHz, newHz] of [['S8 return', 880, 440], ['S9 switch', 880, 440], ['new row return', 440, 880]]) {
  for (const sampleRate of [44_100, 48_000]) {
    const scan = [];
    for (const lead of [69, 70, 71, 75, 80, 85, 90, 95, 99, 100, 101]) {
      try {
        auxiliary(course(sampleRate, oldHz, newHz, lead), label);
        scan.push(`${lead}:accept`);
      } catch (e) {
        assert.match(e.message, /new tone leads the new picture by more than 70 ms/);
        scan.push(`${lead}:reject`);
      }
    }
    assert(scan.includes('69:accept') && scan.includes('70:accept') && scan.includes('85:reject') && scan.includes('99:reject'));
    console.log(`AUXILIARY ${label} ${sampleRate}Hz ${oldHz}->${newHz} ${scan.join(' ')}`);
  }
}
console.log(`PLAYWRIGHT_ASSERTION_ROWS=${cases} AUXILIARY_PCM_ROWS=66`);
