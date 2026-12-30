const { appendFileSync } = require('node:fs');
const { join } = require('node:path');
const Base = require(join(process.env.LIMIT_PRIOR_KIT, 'reporter.cjs'));
const { read, snapshot } = require('./telemetry.cjs');

class LimitReporter extends Base {
  state = new Map();
  onTestBegin(test) { this.state.set(test.id, {begin:Date.now(), fragment:''}); }
  onStdOut(chunk, test) {
    const s = test && this.state.get(test.id);
    if (!s) return;
    const lines = (s.fragment + chunk.toString()).split('\n');
    s.fragment = lines.pop();
    for (const line of lines) {
      if (line.startsWith('RETURN_DIAG ')) {
        try {
          const { epoch_ms, ...payload } = JSON.parse(line.slice(12));
          if (Number.isSafeInteger(epoch_ms) && epoch_ms >= s.begin && epoch_ms <= Date.now()) {
            s.epoch = epoch_ms;
            s.checkpoint = 'trusted_return_click';
          }
          super.onStdOut('RETURN_DIAG '+JSON.stringify(payload)+'\n', test);
        } catch { super.onStdOut('RETURN_DIAG {}\n', test); }
      } else if (line.startsWith('LIMIT_BEFORE_CLICK ')) {
        const epoch = Number(line.slice('LIMIT_BEFORE_CLICK '.length));
        if (Number.isSafeInteger(epoch) && epoch >= s.begin && epoch <= Date.now()) {
          s.epoch = epoch;
          s.checkpoint = 'before_return_click_request';
        }
      } else if (line.startsWith('LIMIT_EARLY ')) {
        try {
          const {epoch_ms, windows, observed_ms, peak_rms} = JSON.parse(line.slice('LIMIT_EARLY '.length));
          if (Number.isSafeInteger(epoch_ms) && epoch_ms >= s.begin && epoch_ms <= Date.now() &&
              Number.isSafeInteger(windows) && windows >= 30 && Number.isFinite(observed_ms) && observed_ms >= 1000 &&
              Number.isFinite(peak_rms) && peak_rms >= 0 && peak_rms < 0.00001) {
            s.epoch = epoch_ms;
            s.checkpoint = 'measured_initial_A_silence';
            this.row(test, {class:'silent_before_return', switched:null, windows, observed_ms, early_peak_rms:peak_rms,
              wanted_hz:440, other_hz:880, reason:'decoded A with live receiver audio track and digitally quiet PCM'});
          }
        } catch { console.log('RETURN_METER_EVENT_INVALID early'); }
      } else if (line.startsWith('LIMIT_CLEANUP ')) {
        try {
          const {owned, expected, closed, failed} = JSON.parse(line.slice('LIMIT_CLEANUP '.length));
          if (process.env.RETURN_VERSION === 'C' && [owned,expected,closed,failed].every(n => Number.isInteger(n) && n>=0 && n<=2)) {
            s.cleanup = {owned, expected, closed, failed, proven:owned===expected && closed===expected && !failed};
          }
        } catch { console.log('RETURN_METER_EVENT_INVALID cleanup'); }
      }
    }
  }
  row(test,payload) {
    if (this.seen.has(test.id)) return;
    this.seen.add(test.id);
    const s = this.state.get(test.id) ?? {begin:Date.now()};
    const end = Date.now();
    const data = read(process.env.LIMIT_CHROME_LOG, end);
    const telem = snapshot(data, s.epoch, s.begin, end);
    const row = { version:process.env.RETURN_VERSION, steps:'S9', return:test.repeatEachIndex+1,
      seconds:Math.max(0, Math.round((end - Number(process.env.RETURN_START_MS))/1000)),
      switched:null, frequency_hz:null, rms:null, wanted_dbfs:null, other_dbfs:null, ...payload,
      checkpoint:s.checkpoint ?? null, checkpoint_epoch_ms:s.epoch ?? null, ...telem };
    const body = JSON.stringify(row);
    appendFileSync(process.env.RETURN_ROWS, body+'\n');
    console.log('RETURN_ROW '+body);
  }
  onTestEnd(test,result) {
    super.onTestEnd(test,result);
    const s = this.state.get(test.id);
    if (s) {
      const end = Date.now();
      const data = read(process.env.LIMIT_CHROME_LOG, end);
      const finish = {version:process.env.RETURN_VERSION, return:test.repeatEachIndex+1,
        assertion:result.status, cleanup:s.cleanup ?? null, ...snapshot(data,s.epoch,s.begin,end)};
      const text = JSON.stringify(finish);
      appendFileSync(process.env.LIMIT_FINISHES, text+'\n');
      console.log('RETURN_LIMIT_REPEAT_END '+text);
      this.state.delete(test.id);
    }
  }
}
module.exports = LimitReporter;
