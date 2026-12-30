const { readFileSync } = require('node:fs');

// Only the private managed-Chrome stderr file. Match native audio OUTPUT
// refusals, not input streams or page console text. No raw lines leave scratch.
const refusal = /^\[\d+:\d+:(\d{2})(\d{2})\/(\d{2})(\d{2})(\d{2})\.(\d{3,6}):ERROR:[^\]\n]*\baudio_manager_base\.cc(?::\d+|\(\d+\))\]\s+Number of opened output audio streams (\d+) exceed the max allowed number (\d+)\b/;

function clock(reference, match) {
  const [, month, day, hh, mm, ss, fraction] = match;
  const year = new Date(reference).getUTCFullYear();
  const ms = Number(fraction.slice(0, 3));
  const candidates = [year - 1, year, year + 1].map(y => Date.UTC(y, month-1, +day, +hh, +mm, +ss, ms));
  return candidates.reduce((a,b) => Math.abs(a-reference) < Math.abs(b-reference) ? a : b);
}

function parse(text, reference) {
  const result = { ready: false, census: [], refusals: [] };
  for (const raw of text.split('\n').slice(0, -1)) {
    const sample = /^LIMIT_TABS (\d{13}) (\d{1,5}) (\d{1,5})(?:\s|"|$)/.exec(raw);
    if (sample) {
      const [epoch, open, audible] = sample.slice(1).map(Number);
      if (audible <= open) result.census.push({epoch, open, audible});
    }
    if (/^LIMIT_CHROME_PIPE_READY \d{13}(?:\s|"|$)/.test(raw)) result.ready = true;
    const hit = refusal.exec(raw);
    if (hit) result.refusals.push({epoch_ms:clock(reference, hit), opened:Number(hit[7]), limit:Number(hit[8])});
  }
  result.refusals.sort((a,b) => a.epoch_ms-b.epoch_ms);
  return result;
}

function read(path, reference) {
  try { return parse(readFileSync(path, 'utf8'), reference); }
  catch (error) {
    if (error.code !== 'ENOENT') throw error;
    return {ready:false, census:[], refusals:[]};
  }
}

function snapshot(data, epoch, from, until) {
  const sample = Number.isFinite(epoch) && data.census.filter(s => s.epoch <= epoch && epoch-s.epoch <= 2000)
    .sort((a,b) => b.epoch-a.epoch)[0];
  const refusals = data.refusals.filter(e => e.epoch_ms >= from && e.epoch_ms <= until);
  return {
    managed_open:sample ? sample.open : null,
    managed_audible:sample ? sample.audible : null,
    census_age_ms:sample ? epoch-sample.epoch : null,
    native_stderr_seen:data.ready,
    native_limit_count:data.ready || refusals.length ? refusals.length : null,
    native_limit_first_utc:refusals.length ? new Date(refusals[0].epoch_ms).toISOString() : null,
    native_limit_last_utc:refusals.length ? new Date(refusals.at(-1).epoch_ms).toISOString() : null,
    native_outputs_at_first_refusal:refusals.length ? refusals[0].opened : null,
    native_cap:refusals.length ? refusals[0].limit : null,
  };
}
module.exports = {parse, read, snapshot};
