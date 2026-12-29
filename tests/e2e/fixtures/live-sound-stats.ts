import fs from 'node:fs';
import type { Page } from '@playwright/test';

export const soundDiagnostics = process.env.LV_AUDIO_DIAGNOSTICS === '1';
type DiagnosticWindow = Window & { liveAudioPeers?: RTCPeerConnection[] };

export async function registerAudioStats(page: Page) {
  if (!soundDiagnostics) return;
  await page.addInitScript(() => {
    const native = window.RTCPeerConnection;
    const peers: RTCPeerConnection[] = [];
    (window as DiagnosticWindow).liveAudioPeers = peers;
    window.RTCPeerConnection = class extends native {
      constructor(...args: ConstructorParameters<typeof native>) { super(...args); peers.push(this); }
    };
  });
}

// A tap on the oscillator's actual gain (before tab capture). The existing
// playback destination stays untouched. The loopback collector has no auth.
export function sourceToneTap(html: string) {
  if (!soundDiagnostics) return html;
  const endpoint = process.env.LV_AUDIO_SOURCE_ENDPOINT;
  if (!endpoint || !/^http:\/\/127\.0\.0\.1:[0-9]+\/source-tone$/.test(endpoint)) {
    throw new Error('test fixture: no local source-tone collector');
  }
  return html.replace('osc.start();', `osc.start();
    const tap = audioCtx.createAnalyser();
    tap.fftSize = 1024;
    gain.connect(tap);
    const samples = new Float32Array(tap.fftSize);
    const readings = [];
    setInterval(() => {
      tap.getFloatTimeDomainData(samples);
      let first, last, crossings = 0, energy = 0;
      for (let i = 0; i < samples.length; ++i) {
        const level = samples[i];
        energy += level * level;
        if (i > 0 && level > 0 && samples[i - 1] <= 0) {
          const cross = i - 1 - samples[i - 1] / (level - samples[i - 1]);
          first ??= cross; last = cross; crossings++;
        }
      }
      readings.push({ epochMs: Date.now(), at: audioCtx.currentTime, state: audioCtx.state,
        rms: Math.sqrt(energy / samples.length), hz: crossings > 2 ? (crossings - 1) * audioCtx.sampleRate / (last - first) : null });
      if (readings.length < 5) return;
      const batch = readings.splice(0);
      void fetch(${JSON.stringify(endpoint)}, { method: 'POST', mode: 'no-cors', keepalive: true,
        body: JSON.stringify({ fixture: location.pathname.split('/').filter(Boolean).slice(-2).join('/'),
          nominalHz: osc.frequency.value, readings: batch }) }).catch(err => console.error('source tone telemetry', err));
    }, 100);`);
}

export function sampleMachineLoad() {
  const load: { epochMs: number; load: string; cpu: string; pressure: string }[] = [];
  const sample = () => {
    load.push({ epochMs: Date.now(), load: fs.readFileSync('/proc/loadavg', 'utf8').trim(),
      cpu: fs.readFileSync('/proc/stat', 'utf8').split('\n')[0], pressure: fs.readFileSync('/proc/pressure/cpu', 'utf8').trim() });
  };
  sample();
  const timer = setInterval(sample, 100).unref();
  const cutoff = setTimeout(() => clearInterval(timer), 45_000).unref();
  return () => { clearInterval(timer); clearTimeout(cutoff); return load; };
}
