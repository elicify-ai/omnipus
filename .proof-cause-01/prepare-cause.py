"""Install the exact-version test fixture and isolated Chrome diagnostic overlay."""
from pathlib import Path
import subprocess
import sys

kit, tree, arm = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]
if arm not in ('base', 'retry500', 'commit'):
    raise SystemExit('unknown comparison arm')


def change(text, old, new):
    if text.count(old) != 1:
        raise SystemExit('anchor count != 1: ' + old[:100])
    return text.replace(old, new)


subprocess.run([sys.executable, '-I', str(kit / 'prepare.py'), str(kit), str(tree), 'A'], check=True)
path = tree / 'pkg/tools/browser/captureext/embedded/encoder.js'
s = path.read_text()
s = change(s, '\nfunction setStatus(s) {', '\n' + (kit / 'probe.js.in').read_text() + '\nfunction setStatus(s) {')
s = change(s, '  const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tabId });',
           '''  const ticket = causeProbeBegin(tabId);
  let streamId;
  try { streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tabId }); }
  catch (error) { causeProbeError(ticket, 'getMediaStreamId', error); throw error; }
  causeProbe(ticket, 'stream_id_received');''')
s = change(s, '  const stream = await navigator.mediaDevices.getUserMedia({',
           '''  causeProbe(ticket, 'get_user_media_start');
  const stream = await navigator.mediaDevices.getUserMedia({''')
s = change(s, '  });\n\n  if (!current()) {\n    stream.getTracks()',
           '''  }).catch((error) => { causeProbeError(ticket, 'getUserMedia', error); throw error; });
  causeProbe(ticket, 'media_stream_received');

  if (!current()) {
    stream.getTracks()''')
s = change(s, '    if (!forWs) throw error;\n    window.__omnipusState.lastError',
           '''    if (!forWs) throw error;
    if (!causeProbeErrors.has(error)) causeProbeError(null, 'capture_or_offer', error);
    window.__omnipusState.lastError''')
if arm == 'retry500':
    s = change(s, 'const CAPTURE_RETRY_DELAY_MS = 100;', 'const CAPTURE_RETRY_DELAY_MS = 500;')
# Every measured arm gets the same observational API permission. The commit
# arm alone consumes the observed event on the critical path.
manifest = path.with_name('manifest.json')
import json
config = json.loads(manifest.read_text())
config['permissions'].append('webNavigation')
manifest.write_text(json.dumps(config, indent=2) + '\n')
if arm == 'commit':
    s = change(s, '\nfunction setStatus(s) {', '\n' + (kit / 'wait-commit.js.in').read_text() + '\nfunction setStatus(s) {')
    s = change(s, '  const ticket = causeProbeBegin(tabId);',
               '  await waitForFirstCaptureNavigation(tabId);\n  if (!current()) return null;\n  const ticket = causeProbeBegin(tabId);')
path.write_text(s)
campaign = tree / 'pkg/tools/browser/stall_campaign_linux_test.go'
body = campaign.read_text()
body = body[:body.index('func stallOpenCase(')] + (kit / 'cause-trial.go.in').read_text()
body = change(body, 'func TestLiveViewChromeNewTabStallDiagnostic(', 'func TestLiveViewChromeNewTabStallCause(')
campaign.write_text(body)
fixture = tree / 'pkg/tools/browser/stall_tone_fixture_linux_test.go'
s = fixture.read_text()
s = change(s, '\t\tcase "/viewer":', '\t\tcase "/unanswered":\n\t\t\t<-r.Context().Done()\n\t\t\treturn\n\t\tcase "/viewer":')
s = change(s, 'answer: answer, capture: cs}', 'answer: answer, capture: cs, handle: handle}')
s = change(s, 'capture *CaptureSession\n}', 'capture *CaptureSession\n\thandle *ViewerAttachHandle\n}')
fixture.write_text(s)
