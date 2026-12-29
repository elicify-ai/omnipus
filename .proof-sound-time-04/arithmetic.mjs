import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

// Run the checked-out probe, substituting only its browser inputs. Each audio
// row supplies a quiet or positive window; this is arithmetic, not acoustics.
const source = readFileSync(process.argv[2], 'utf8');
async function measure(events) {
  const sampleRate = 51_200; // 2,048 samples make an exact 40 ms mock window.
  const rgb = { old: [255, 0, 0], white: [255, 255, 255], blue: [0, 0, 255], unknown: [80, 80, 80] };
  let color = 'old', hz = 0, present, sample;
  const canvas = { drawImage() {}, getImageData: () => ({ data: rgb[color] }) };
  const analyser = {
    connect: n => n,
    getFloatTimeDomainData: b => {
      for (let i = 0; i < b.length; i++) b[i] = hz ? 0.25 * Math.sin(2 * Math.PI * hz * i / sampleRate) : 0;
    },
    disconnect() {},
  };
  const clock = {
    currentTime: 0.65, sampleRate, resume: async () => {},
    createAnalyser: () => analyser, createGain: () => ({ gain: {}, connect() {}, disconnect() {} }),
  };
  const video = {
    readyState: 2, videoWidth: 100, videoHeight: 100,
    requestVideoFrameCallback: cb => { present = cb; }, cancelVideoFrameCallback() {},
  };
  const create = runInNewContext(source, {
    document: { createElement: () => ({ getContext: () => canvas }) },
    setInterval: cb => { sample = cb; }, clearInterval() {},
  });
  const trace = await create(video, 'solid', 440, 880, clock);
  for (const [ms, kind, value] of events) {
    clock.currentTime = ms / 1_000;
    if (kind === 'mark') trace.mark();
    else if (kind === 'picture') { color = value; present(); }
    else if (kind === 'signal') hz = value;
    else { hz = value; sample(); }
  }
  return trace.finish();
}

const mark = [750, 'mark'];
const tone = ms => [ms, 'audio', 880];
const quiet = ms => [ms, 'audio', 0];
const picture = (ms, color) => [ms, 'picture', color];
let count = 0;
async function check(name, rows, expectedLead, expectedCount, expectedBlue, expectedUnknown) {
  const trace = await measure(rows);
  assert.equal(trace.newLeadOverOldPictureMs, expectedLead, `${name}: new lead over old picture`);
  assert.equal(trace.newOnOld, expectedCount, `${name}: existing complete wrong-tab window count`);
  if (expectedBlue !== undefined) assert.equal(trace.newFromMs, expectedBlue, `${name}: existing lead over blue anchor`);
  if (expectedUnknown !== undefined) assert.equal(trace.newOnUnknown, expectedUnknown, `${name}: unknown-tone window count`);
  console.log(`PASS ${name}: newLeadOverOldPictureMs=${trace.newLeadOverOldPictureMs} newOnOld=${trace.newOnOld} newFromMs=${trace.newFromMs}`);
  count++;
}

const boundary = 1000;
for (const whiteSeen of [true, false]) {
  const phase = whiteSeen ? 'white then blue' : 'direct blue';
  const departure = whiteSeen ? [picture(boundary, 'white'), picture(1120, 'blue')] : [picture(boundary, 'blue')];
  for (const ms of [0, 20, 60, 70, 71, 79, 80, 81]) {
    const audio = ms === 0 ? [quiet(970)] : [quiet(boundary - ms + 5), tone(Math.min(boundary, boundary - ms + 21))];
    await check(`${phase}, ${ms} ms`, [mark, ...audio, ...departure], ms, ms > 0 ? 1 : 0, ms === 0 ? 0 : ms + (whiteSeen ? 120 : 0));
  }
  const audioAfter = [quiet(1010), tone(1060)];
  const after = whiteSeen ? [departure[0], ...audioAfter, departure[1]] : [...departure, ...audioAfter];
  await check(`${phase}, sound after departure`, [mark, quiet(970), ...after], 0, 0, whiteSeen ? 115 : 0);
}

await check('loud window straddles the change', [mark, quiet(980), picture(1000, 'white'), tone(1010), picture(1120, 'blue')], 0, 0, 145);
await check('no preceding clean sample; use the first full positive window start', [mark, tone(970), picture(1000, 'blue')], 70, 1, 70);
await check('repeated old presentations do not split a window', [mark, quiet(935), picture(960, 'old'), tone(970), picture(1000, 'blue')], 70, 1, 70);
await check('first onset, not a sum of time above threshold', [mark, quiet(905), tone(921), quiet(955), tone(977), picture(1000, 'blue')], 100, 2, 100);
await check('no confirmed departure yet', [mark, quiet(935), tone(970)], 0, 1, 0);
await check('unknown frame before white does not prove continuous old picture', [mark, quiet(935), tone(970), picture(980, 'unknown'), picture(1000, 'white'), picture(1120, 'blue')], 0, 1, 190, 0);
await check('no old picture at the mark', [picture(700, 'unknown'), mark, quiet(935), tone(970), picture(1000, 'blue')], 0, 0, 70);
await check('mark not set', [quiet(935), tone(970), picture(1000, 'blue')], 0, 0, 0);
const oldTone = ms => [ms, 'audio', 440];
let edgeFailures = 0;
async function edge(name, rows, expected) {
  const trace = await measure(rows);
  for (const [key, want] of Object.entries(expected)) {
    if (trace[key] !== want) {
      console.error(`FAIL ${name}: ${key} expected ${want}, got ${trace[key]}`);
      edgeFailures++;
    } else {
      console.log(`PASS ${name}: ${key}=${want}`);
    }
  }
  count++;
}
await edge('early tone with only 50 ms from mark to picture', [tone(730), mark, tone(795), picture(800, 'blue')],
  { newBeforeMarker: true, newFromMs: -1, newLeadOverOldPictureMs: -1 });
await edge('new tone sampled exactly at mark', [quiet(740), [750, 'signal', 880], mark, picture(800, 'blue')], { newBeforeMarker: true });
await edge('earlier full window catches a tone that stopped before the mark', [tone(710), quiet(740), mark, picture(800, 'blue')],
  { newBeforeMarker: true, newFromMs: -1 });
await edge('first positive window wholly after mark is not pre-action', [quiet(740), mark, tone(795), picture(800, 'blue')],
  { newBeforeMarker: false, newFromMs: 45, newLeadOverOldPictureMs: 45 });
await edge('old sound across 150 ms of unknown picture', [mark, picture(850, 'unknown'), oldTone(900), oldTone(945), oldTone(1000), picture(1000, 'blue')],
  { oldLastWindowEndMs: 150, oldUntilMs: 150 });
await edge('unknown picture for 150 ms while replacement is still absent', [mark, picture(850, 'unknown'), oldTone(900), oldTone(1000)],
  { oldUntilMs: 150, newPicture: false });
await edge('single unknown frame without old sound afterward', [oldTone(740), mark, picture(850, 'unknown'), quiet(900), picture(910, 'blue')],
  { oldLastWindowEndMs: 0, oldUntilMs: 0 });
if (edgeFailures) process.exitCode = 1;
console.log(`ARITHMETIC cases=${count} edge_failures=${edgeFailures}`);
