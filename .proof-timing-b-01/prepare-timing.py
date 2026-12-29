"""Build the three diagnostics without changing the product checkout."""
import json
from pathlib import Path
import subprocess
import sys

kit, tree = map(Path, sys.argv[1:3])
arm = sys.argv[3]
if arm not in ('base', 'grace300', 'pending'):
    raise SystemExit('wrong arm')
subprocess.run([sys.executable, '-I', str(kit/'prepare-cause.py'), str(kit), str(tree), 'commit' if arm=='grace300' else 'base'], check=True)


def change(text, old, new):
    if text.count(old)!=1:
        raise ValueError(f'not one anchor: {old}')
    return text.replace(old,new)


folder = tree/'pkg/tools/browser'
path = folder/'captureext/embedded/encoder.js'
s = path.read_text()
s = change(s, "[[chrome.webNavigation.onBeforeNavigate, 'main_navigation_start'], [chrome.webNavigation.onCommitted, 'main_navigation_commit']]", "(chrome.webNavigation ? [[chrome.webNavigation.onBeforeNavigate, 'main_navigation_start'], [chrome.webNavigation.onCommitted, 'main_navigation_commit']] : [])")
s = change(s, '\nfunction setStatus(s) {', '\n'+(kit/'timing-probe.js.in').read_text()+'\nfunction setStatus(s) {')
where = "  record('captureActiveTabStream: targetTabId=' + tabId);\n"
s = change(s, where, where+'''  const boundary = timingBoundary(tabId, command.target_id);
  if (boundary) await boundary;
  if (!current()) return null;
''')
s = change(s, "  causeProbe(ticket, 'get_user_media_start');", "  causeProbe(ticket, 'get_user_media_start');\n  timingAcquire(tabId, command.target_id);")
if arm=='grace300':
    s = change(s, '  await waitForFirstCaptureNavigation(tabId);', '''  causeProbe({tabId}, 'grace_enter');
  await waitForFirstCaptureNavigation(tabId);
  causeProbe({tabId}, 'grace_exit');''')
else:
    manifest=path.with_name('manifest.json')
    doc=json.loads(manifest.read_text()); doc['permissions'].remove('webNavigation'); manifest.write_text(json.dumps(doc,indent=2)+'\n')
if arm=='pending':
    s = change(s,'\nfunction setStatus(s) {','\n'+(kit/'pending-gate.js.in').read_text()+'\nfunction setStatus(s) {')
    s = change(s,'  const ticket = causeProbeBegin(tabId);','  if (!await waitForPendingFirstCapture(tabId, current)) return null;\n  const ticket = causeProbeBegin(tabId);')
path.write_text(s)

path=folder/'stall_campaign_linux_test.go'
s=path.read_text(); s=s[:s.index('func TestLiveViewChromeNewTabStallCause(')]
s=change(s,' "os"\n "strconv"\n','')
old=(kit/'cause-trial.go.in').read_text(); s+=old[:old.index('func causeMode(')]
path.write_text(s)

path=folder/'stall_tone_fixture_linux_test.go'
s=path.read_text()
s=change(s,'fixtureSite string\n}', 'fixtureSite string\n timing *timingSite\n}')
s=change(s,'site := httptest.NewServer(', 'timing := new(timingSite)\n\tsite := httptest.NewServer(')
s=change(s,'var body string\n\t\tswitch', '''var body string
        w.Header().Set("Cache-Control", "no-store")
        if r.URL.Path=="/timing-b" {timing.serve(w,r); return}
        switch''')
s=change(s,'t.Cleanup(site.Close)','t.Cleanup(func(){timing.finish(); site.CloseClientConnections(); site.Close()})')
s=change(s,'fixtureSite: site.URL}', 'fixtureSite: site.URL, timing: timing}')
path.write_text(s)
(folder/'stall_timing_linux_test.go').write_text((kit/'timing-trial.go.in').read_text())
