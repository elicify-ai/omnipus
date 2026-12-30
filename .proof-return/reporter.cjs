const { appendFileSync } = require('node:fs');

const checkpoints = [
  ['delayed 440 Hz video sound arrives', 'initial 440 Hz audio not established before leaving A'],
  ['old A tone control', 'initial A audio control failed before opening B'],
  ["B's start page actually presented", 'B start page was not decoded before navigation'],
  ["B's own start page is presented", 'B start page was not decoded before navigation'],
  ['silent B is decoded', 'outgoing B picture not established before return'],
  ['observer has real PCM and the outgoing tab picture', 'receiver could not arm on outgoing picture and live PCM'],
  ['the intended fixture is decoded', 'setup did not decode intended fixture'],
  ['first picture: silent fixture', 'initial fixture picture not decoded'],
  ['received 3 seconds of PCM', 'receiver did not complete the target picture/PCM interval'],
  ['LIVE_PROBE_READY', 'scripted agent did not complete fixture setup'],
  ['one click', 'test stopped before return during unmute step'],
  ['background tab must be at least 20 dB weaker', 'original separation assertion failed before return'],
];
const kind = text => checkpoints.find(([key]) => text.includes(key))?.[1] ?? 'original test stopped before a usable return measurement';
const classes = new Set(['right_pitch','wrong_pitch','no_sound','faint_rest','not_switched','unjudged']);
const permitted = ['switched','wanted_hz','other_hz','anchor','click_to_picture_ms','observed_ms','frequency_hz',
  'unfiltered_crossing_hz','rms','wanted_dbfs','other_dbfs','separation_db','audible_windows','windows','missing_pcm_samples','reason','class'];
const reasons = new Set([null, 'no marked click or audio clock', 'three seconds of consecutive receiver PCM unavailable',
  'old tab still presented after click; full PCM unavailable', 'old tab still presented at least 2.9 seconds after click',
  'new tab picture or measurable pitch not established', 'receiver snapshot unavailable after the original timeout']);

class ReturnReporter {
  seen = new Set();
  fragments = new Map();
  totals = {};
  printsToStdio() { return true; }
  row(test, payload) {
    if (this.seen.has(test.id)) return;
    this.seen.add(test.id);
    // No browser content, raw PCM, addresses, error stacks or credentials leave this reporter.
    const fields = Object.fromEntries(permitted.map(key => [key, payload[key] ?? null]));
    const row = { version:process.env.RETURN_VERSION, steps:process.env.RETURN_STEP,
      return:Number(process.env.RETURN_BASE) + test.repeatEachIndex + 1,
      seconds:Math.max(0, Math.round((Date.now() - Number(process.env.RETURN_START_MS))/1000)), ...fields };
    const body = JSON.stringify(row);
    appendFileSync(process.env.RETURN_ROWS, body+'\n');
    console.log('RETURN_ROW '+body);
  }
  onStdOut(chunk,test) {
    if (!test) return;
    const lines = ((this.fragments.get(test.id) ?? '') + chunk.toString()).split('\n');
    this.fragments.set(test.id, lines.pop());
    for (const line of lines) {
      if (!line.startsWith('RETURN_DIAG ')) continue;
      try {
        const record = JSON.parse(line.slice('RETURN_DIAG '.length));
        if (!classes.has(record.class) || !reasons.has(record.reason)) throw Error('unexpected observation');
        if (record.switched !== null && typeof record.switched !== 'boolean') throw Error('unexpected picture proof');
        for (const [k,v] of Object.entries(record)) {
          if (!permitted.includes(k) || (k === 'anchor' && !['click','decoded_target_picture'].includes(v)) ||
            (!['class','reason','anchor','switched'].includes(k) && v !== null && !Number.isFinite(v))) throw Error('unsafe metric');
        }
        this.row(test,record);
      } catch {
        this.row(test,{class:'unjudged', reason:'malformed or unexpected receiver measurement'});
      }
    }
  }
  onTestEnd(test,result) {
    this.fragments.delete(test.id);
    this.totals[result.status] = (this.totals[result.status] ?? 0) + 1;
    if (this.seen.has(test.id)) return;
    const text = (result.errors ?? []).map(e => e.message ?? '').join('\n');
    this.row(test,{class:'unjudged', reason:result.status === 'passed' ? 'test passed without a matching return measurement' : kind(text)});
  }
  onError() { console.log('RETURN_PLAYWRIGHT_ERROR fixture, setup or teardown failed; raw error retained in scratch'); }
  onEnd(result) {
    console.log('RETURN_ASSERTIONS '+JSON.stringify({ version:process.env.RETURN_VERSION, steps:process.env.RETURN_STEP, status:result.status, counts:this.totals }));
  }
}
module.exports = ReturnReporter;
