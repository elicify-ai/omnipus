const observedSeconds = 3;
const quietFloor = 0.00001;
const audibleFloor = 0.01; // Existing Mac meter's floor.
const dBFS = value => 20 * Math.log10(Math.max(value, 1e-10));
const round = value => Number.isFinite(value) ? Number(value.toFixed(5)) : null;

export function verdict(switched, frequency, rms, wanted, complete) {
  if (switched === false) return 'not_switched';
  if (switched !== true || !complete || rms === null) return 'unjudged';
  if (rms <= quietFloor) return 'no_sound';
  if (rms < audibleFloor) return 'faint_rest';
  if (!Number.isFinite(frequency)) return 'unjudged';
  // Cross-multiply the exact ratios 199/200 and 201/200; 440 * 1.005
  // rounds below 442.2 in binary floating point and would reject the boundary.
  const scaled = frequency * 200;
  return scaled >= wanted * 199 && scaled <= wanted * 201 ? 'right_pitch' : 'wrong_pitch';
}

export function summarizeReturn(data, other, wanted, measure) {
  const { clickAt, pictureAt, sampleRate } = data;
  const postClickOld = clickAt !== undefined && (data.oldFramesAfterClick ?? 0) >= 2 &&
    data.oldAfterClickAt >= clickAt + observedSeconds - 0.1;
  const switched = pictureAt !== undefined ? true : postClickOld ? false : null;
  const anchor = pictureAt ?? clickAt;
  const base = { switched, wanted_hz: wanted, other_hz: other, anchor: pictureAt !== undefined ? 'decoded_target_picture' : 'click',
    click_to_picture_ms: pictureAt !== undefined && clickAt !== undefined ? round((pictureAt-clickAt)*1000) : null };
  if (anchor === undefined || !Number.isInteger(sampleRate) || sampleRate <= 0) {
    return { ...base, class: 'unjudged', reason: 'no marked click or audio clock' };
  }
  const from = Math.ceil(anchor * sampleRate);
  const duration = observedSeconds * sampleRate;
  const pcm = new Float32Array(duration);
  let covered = 0, missingQuanta = 0;
  for (const w of data.windows) {
    const begin = Math.max(from, w.start);
    const end = Math.min(from + duration, w.start + w.samples.length);
    if (begin >= end || end <= from + covered) continue;
    if (begin !== from + covered) break;
    pcm.set(w.samples.slice(begin - w.start, end - w.start), covered);
    covered += end - begin;
    missingQuanta += w.empty || 0;
  }
  const complete = covered === duration;
  if (!complete) {
    return { ...base, class: verdict(switched, null, null, wanted, false), observed_ms: round(1000 * covered / sampleRate),
      reason: switched === false ? 'old tab still presented after click; full PCM unavailable' : 'three seconds of consecutive receiver PCM unavailable' };
  }
  const whole = measure(pcm, sampleRate, other, wanted);
  // Average energy in the Mac meter's 20 ms windows at the two requested frequencies.
  // A strong incorrect broadband estimate with neither component is not an old-tab leak.
  const samples = Math.round(sampleRate * 0.02);
  let wantedEnergy = 0, otherEnergy = 0, bins = 0, audible = 0;
  const audibleHz = [];
  for (let i=0; i+samples<=pcm.length; i+=samples) {
    const window = measure(pcm.subarray(i,i+samples), sampleRate, other, wanted);
    wantedEnergy += window.next**2; otherEnergy += window.old**2; bins++;
    if (window.rms >= audibleFloor) {
      audible++;
      if (Number.isFinite(window.frequency)) audibleHz.push(window.frequency);
    }
  }
  audibleHz.sort((a,b)=>a-b);
  const wantedLevel = Math.sqrt(wantedEnergy / bins), otherLevel = Math.sqrt(otherEnergy / bins);
  // Match the Mac's log reader: median of the audible 20 ms frequency estimates
  // across all three seconds, not a single zero-crossing count across dropout edges.
  const frequency = audibleHz.length ? (audibleHz[Math.floor((audibleHz.length-1)/2)] + audibleHz[Math.floor(audibleHz.length/2)]) / 2 : null;
  const className = verdict(switched, frequency, whole.rms, wanted, true);
  return { ...base, class: className, observed_ms: 3000, frequency_hz: round(frequency),
    unfiltered_crossing_hz: round(whole.frequency), rms: round(whole.rms),
    wanted_dbfs: round(dBFS(wantedLevel)), other_dbfs: round(dBFS(otherLevel)), separation_db: round(dBFS(wantedLevel)-dBFS(otherLevel)),
    audible_windows: audible, windows: bins, missing_pcm_samples: missingQuanta,
    reason: className === 'not_switched' ? 'old tab still presented at least 2.9 seconds after click' :
      className === 'unjudged' ? 'new tab picture or measurable pitch not established' : null };
}
