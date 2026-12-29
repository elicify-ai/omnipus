"""Add recovery-only observations to an isolated exact-source build."""
from pathlib import Path
import subprocess
import sys

kit, tree = map(Path, sys.argv[1:])
subprocess.run([sys.executable, '-I', str(kit / 'prepare-cause.py'), str(kit), str(tree), 'base'], check=True)


def replace(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f'not one anchor: {old}')
    return text.replace(old, new)


folder = tree / 'pkg/tools/browser'
path = folder / 'captureext/embedded/encoder.js'
s = path.read_text()
s = replace(s, "  causeProbe(ticket, 'get_user_media_start');", "  causeProbe(ticket, 'get_user_media_start');\n  if (typeof globalThis.waysAcquire === 'function') globalThis.waysAcquire(command.target_id);")
path.write_text(s)

path = folder / 'stall_campaign_linux_test.go'
s = path.read_text()
s = s[:s.index('func TestLiveViewChromeNewTabStallCause(')]
s = replace(s, ' "os"\n "strconv"\n', '')
old = (kit / 'cause-trial.go.in').read_text()
s += old[:old.index('func causeMode(')]
path.write_text(s)

path = folder / 'stall_tone_fixture_linux_test.go'
s = path.read_text()
s = replace(s, '"net/http/httptest"', '"net/http/httptest"\n "net/url"')
s = replace(s, 'fixtureSite string\n}', 'fixtureSite string\n ways *waysGate\n}')
s = replace(s, 'cfg := BrowserConfig{Enabled: true, Headless: true, PageTimeout: 30 * time.Second,', 'cfg := BrowserConfig{Enabled: true, Headless: true, LiveViewEnabled: true, TakeControlEnabled: true, PageTimeout: 30 * time.Second,')
s = replace(s, 'NewBrowserManager(cfg, security.NewSSRFChecker(nil))', 'NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1"}))')
s = replace(s, 'site := httptest.NewServer(', 'gate := new(waysGate)\n\tsite := httptest.NewServer(')
s = replace(s, 'var body string\n\t\tswitch', 'var body string\n        w.Header().Set("Cache-Control", "no-store")\n        if r.URL.Path=="/ways-hold" || r.URL.Path=="/ways-other" {\n            gate.serve(w,r); return\n        }\n\t\tswitch')
s = replace(s, 't.Cleanup(site.Close)', 't.Cleanup(func(){ gate.finish(); site.CloseClientConnections(); site.Close() })')
s = replace(s, 'fixtureSite: site.URL}', 'fixtureSite: site.URL, ways: gate}')
s = replace(s, '"net/url"\n', '')
s = replace(s, 'const peer = new RTCPeerConnection(), remote = new MediaStream();\nconst video', 'let peer, remote;\nconst video')
s = replace(s, "peer.addTransceiver('video'", "window.waysResetVideo = () => {\n if(peer) peer.close();\n video.srcObject=null; peer=new RTCPeerConnection(); remote=new MediaStream();\npeer.addTransceiver('video'")
s = replace(s, 'window.acceptViewerAnswer = async sdp', '};\nwindow.waysResetVideo();\nwindow.acceptViewerAnswer = async sdp')
path.write_text(s)
(folder / 'stall_ways_linux_test.go').write_text((kit / 'ways-trial.go.in').read_text())
