"""Instrument only newly extracted synthetic runner trees, with fail-closed anchors."""
from pathlib import Path
import sys

job, tree = map(Path, sys.argv[1:3])
version = sys.argv[3] if len(sys.argv) > 3 else None


def replace(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f"not one anchor: {old}")
    return text.replace(old, new)


browser = tree / "pkg/tools/browser"
session = browser / "capture_session.go"
encoder = browser / "captureext/embedded/encoder.js"
ingest = browser / "webrtc/ingest.go"
observations = browser / "webrtc/lv_pitch_observe.go"
s = session.read_text()
s = replace(s, '"github.com/chromedp/cdproto/page"', '"github.com/chromedp/cdproto/page"\n "github.com/chromedp/cdproto/runtime"')
s = replace(s, '\t\treturn tab, nil\n\t}, func(runCtx context.Context) error {', '''
        if webrtc.LVPitchEnabled() {
            listenTab(tab.ctx, func(event any) {
                if call, ok := event.(*runtime.EventBindingCalled); ok && call.Name == "__lvPitchEmit" {
                    webrtc.LVPitchCapture(call.Payload)
                }
            })
        }
        return tab, nil
    }, func(runCtx context.Context) error {''')
s = replace(s, '\t\terr := runTab(runCtx,\n\t\t\tnewTabCommand(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: injectScript}),', '''
        if webrtc.LVPitchEnabled() {
            if err := runTab(runCtx, newTabCommand(runtime.AddBinding, runtime.AddBindingParams{Name: "__lvPitchEmit"})); err != nil {
                logger.WarnCF("browser", "pitch experiment capture binding unavailable", nil)
            }
        }
        err := runTab(runCtx,
            newTabCommand(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: injectScript}),''')
s = replace(s, 'return runEncoderStartup(ctx, rootCtx, func(lifetime context.Context)', 'startPitchTrace(rootCtx)\n\treturn runEncoderStartup(ctx, rootCtx, func(lifetime context.Context)')
e = encoder.read_text()
e = replace(e, 'async function captureActiveTabStream(command) {', (job / 'encoder-meter.js').read_text() + '\nasync function captureActiveTabStream(command) {')
e = replace(e, '  const stream = await navigator.mediaDevices.getUserMedia({\n    audio: { mandatory:', '  lvPitchCaptureEvent("capture-request", command, tabId);\n  const stream = await navigator.mediaDevices.getUserMedia({\n    audio: { mandatory:')
if '    await chrome.tabs.update(tabId, { muted: false });' in e:
    e = replace(e, '    await chrome.tabs.update(tabId, { muted: false });','    await chrome.tabs.update(tabId, { muted: false });\n    lvPitchCaptureEvent("release-unmuted", command, tabId);')
e = replace(e, '  window.__omnipusState.audioTracks = stream.getAudioTracks()', '  lvPitchCaptureEvent("track-open", command, tabId);\n  try { lvPitchObserveCapture(stream, command, tabId); } catch {\n    if (typeof window.__lvPitchEmit === "function") window.__lvPitchEmit(JSON.stringify({event: "probe-error"}));\n  }\n  window.__omnipusState.audioTracks = stream.getAudioTracks()')
i = ingest.read_text()
# Both versions call forward.write once, but R supplies local.WriteRTP directly.
old_r = '\t\taccepted, err := forward.write(feedID, &pkt, time.Now(), local.WriteRTP)'
old_n = '\t\taccepted, err := forward.write(feedID, &pkt, time.Now(), send)'
old, fn = (old_r, 'local.WriteRTP') if old_r in i else (old_n, 'send')
i = replace(i, old, '''
        deliver := FN
        if kind == webrtc.RTPCodecTypeAudio && LVPitchEnabled() {
            atIn := time.Now()
            original := pitchPacketOf(&pkt)
            var out *pitchPacket
            var atOut time.Time
            deliver = func(p *rtp.Packet) error {
                snapshot := pitchPacketOf(p)
                atOut = time.Now()
                err := FN(p)
                snapshot.Success = err == nil
                out = &snapshot
                return err
            }
            accepted, err := forward.write(feedID, &pkt, atIn, deliver)
            pitchRecordRTP(feedID, generation, targetID, codec.ClockRate, atIn, atOut, original, out, accepted, err)
            if !accepted {
                return
            }
            // Do not write a second time; rejoin the ordinary post-write path.
            pitchAccepted, pitchWriteErr = accepted, err
        } else {
            pitchAccepted, pitchWriteErr = forward.write(feedID, &pkt, time.Now(), deliver)
        }
        accepted, err := pitchAccepted, pitchWriteErr'''.replace('FN', fn).replace('        deliver :=', '        var pitchAccepted bool\n        var pitchWriteErr error\n        deliver :='))
for file, text in ((session, s), (encoder, e), (ingest, i)):
    file.write_text(text)
with observations.open('x') as out:
    out.write((job / 'relay-meter.go.txt').read_text())
with (browser/'lv_pitch_trace_linux.go').open('x') as out:
    out.write((job/'trace-probe.go.txt').read_text())
print(f'PITCH_OVERLAY variant={version} files=5 common_capture_and_relay=true')
