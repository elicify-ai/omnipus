// Exercise the shared instrument with synthetic clock, presentation and audio samples.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

const source = readFileSync(new URL('../tests/e2e/fixtures/live-sound-trace.js', import.meta.url), 'utf8');
const expectedFields = ['oldLastWindowEndMs', 'oldUntilMs', 'newFirstWindowStartMs', 'newFromMs'];

async function measure(events) {
  let rgb = [230, 0, 0, 255], frequency = 0, present, sample;
  const drawing = { drawImage() {}, getImageData: () => ({ data: rgb }) };
  const analyser = {
    connect: n => n,
    getFloatTimeDomainData: b => {
      for (let i = 0; i < b.length; i++) b[i] = frequency ? 0.25 * Math.sin(2 * Math.PI * frequency * i / 51200) : 0;
    },
    disconnect() {},
  };
  const ac = {
    currentTime: 0.5, sampleRate: 51200, resume: async () => {},
    createAnalyser: () => analyser, createGain: () => ({ gain: {}, connect() {} }),
  };
  const video = {
    videoWidth: 1, videoHeight: 1, readyState: 2,
    requestVideoFrameCallback: cb => { present = cb; },
  };
  const create = runInNewContext(`(${source})`, {
    document: { createElement: () => ({ getContext: () => drawing }) },
    setInterval: cb => { sample = cb; },
  });
  const probe = await create(video, 'solid', 440, 880, ac);
  probe.mark();
  for (const [at, stimulus] of events) {
    ac.currentTime = at / 1000;
    if (typeof stimulus === 'number') { frequency = stimulus; sample(); }
    else { rgb = stimulus === 'blue' ? [0, 0, 230, 255] : [255, 255, 255, 255]; present(); }
  }
  return probe.summary();
}

const cases = [
  ['straddling windows excluded in both directions', [[1000, 'blue'], [1010, 440], [1020, 880]], [0, 0, 0, 0], [0, 0]],
  ['missing anchors do not establish timings', [[800, 880], [900, 440]], [0, 0, 0, 0], [0, 1]],
  ['last old appearance after a clean window counts', [[1000, 'blue'], [1041, 440], [1056, 0], [1115, 440], [1131, 0]], [115, 96, 0, 0], [2, 0]],
  ['last old window end when no clean sample follows', [[1000, 'blue'], [1100, 440]], [100, 100, 0, 0], [1, 0]],
  ['first new window start when no earlier clean sample exists', [[950, 880], [970, 0], [1000, 'blue']], [0, 0, 90, 90], [0, 1]],
  ['separate departure and replacement anchors', [[1000, 'blank'], [1042, 440], [1060, 0], [1080, 880], [1120, 'blue']], [42, 25, 80, 65], [1, 1]],
];
for (const limit of [69, 70, 71]) {
  cases.push([`old estimate ${limit} ms`, [[1000, 'blue'], [1042, 440], [1035 + limit, 0]], [42, limit, 0, 0], [1, 0]]);
  cases.push([`new estimate ${limit} ms`, [[1005 - limit, 0], [970, 880], [1000, 'blue']], [0, 0, 70, limit], [0, 1]]);
}

for (const [name, stimulus, expected, oldCounts] of cases) {
  const actual = await measure(stimulus);
  for (const [i, field] of expectedFields.entries()) {
    assert.equal(actual[field], expected[i], `${name}: ${field}: expected ${expected[i]} ms, got ${actual[field]}`);
  }
  assert.deepEqual([actual.oldAfterNew, actual.newBeforePicture], oldCounts, `${name}: existing complete-window counts changed`);
  console.log(`PASS ${name}`);
}
