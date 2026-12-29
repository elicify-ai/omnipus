"""Install the same diagnostic fixture as test files only in exact source snapshots."""
from pathlib import Path
import sys

kit, root, version = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]
if version not in ('R', 'A'):
    raise SystemExit('version must be R or A')


def replace(text, old, new):
    if text.count(old) != 1:
        raise SystemExit('fixture anchor mismatch: ' + old[:75])
    return text.replace(old, new)


def write(name, text):
    with (root / 'pkg/tools/browser' / name).open('x') as out:
        out.write(text)


tone = (kit / 'tone-fixture.go.in').read_text()
# Keep the fixture, excluding unrelated tests. Give it independent names on both commits.
tone = tone[:tone.index('// The two source tabs')] + tone[tone.index('type liveViewToneFixture struct'):]
cut = tone.index('func (v liveViewToneViewer) requireTone')
tone = tone[:cut] + tone[tone.index('const liveViewToneSource', cut):]
tone = replace(tone, '\n\t"math"', '')
tone = replace(tone, 'viewerID string) liveViewToneViewer {', 'viewerID string, trace *stallSignals) liveViewToneViewer {')
tone = replace(tone, 'func(string, []byte) {}, t.Logf)', 'func(string, []byte) {}, trace.logCapture)')
tone = replace(tone, 'historyIngestHandler(cs, t.Logf, func(CaptureFrameState) {})', 'stallIngestHandler(cs, trace)')
if version == 'R':
    tone = replace(tone, 'f.manager.SwitchTabContext(context.Background(), panel, tabs[index].ID)', 'f.manager.SwitchTabContext(context.Background(), panel, index)')
    tone = replace(tone, 'err = f.manager.live.AttachContext(start, panel, viewerID, nil, nil)', '_, err = f.manager.live.AttachContext(start, panel, viewerID, nil, nil, nil)')
for old, new in (('newLiveViewToneFixture', 'newStallToneFixture'), ('liveViewToneFixture', 'stallToneFixture'),
                 ('startLiveViewTone', 'startStallTone'), ('runLiveViewToneCDP', 'runStallToneCDP'),
                 ('liveViewToneViewer', 'stallToneViewer'), ('liveViewToneSource', 'stallToneSource'),
                 ('liveViewToneReceiver', 'stallToneReceiver')):
    tone = tone.replace(old, new)
write('stall_tone_fixture_linux_test.go', tone)

src = (kit / 'ingest-fixture.go.in').read_text()
# Keep the real test transport, adding read-only offer timing at the receive boundary.
src = src[:src.index('type historyIngestWriter')] + src[src.index('func serveHistoryOffers'):]
src = replace(src, '\n\t"sync"', '')
src = replace(src, 'func historyIngestHandler(cs *CaptureSession, logf func(string, ...any), onRecapture func(CaptureFrameState)) http.HandlerFunc {',
              'func stallIngestHandler(cs *CaptureSession, trace *stallSignals) http.HandlerFunc {\n\tlogf := trace.logCapture')
src = replace(src, 'onRecapture: onRecapture', 'onRecapture: trace.recapture')
src = replace(src, 'serveHistoryOffers(r.Context(), cs, epoch, writer, logf)', 'stallServeOffers(r.Context(), cs, epoch, writer, trace)')
src = replace(src, 'func serveHistoryOffers(ctx context.Context, cs *CaptureSession, epoch uint64, w *historyIngestWriter, logf func(string, ...any)) {',
              'func stallServeOffers(ctx context.Context, cs *CaptureSession, epoch uint64, w *historyIngestWriter, trace *stallSignals) {\n\tlogf := trace.logCapture')
src = replace(src, 'sdp, err := cs.HandleIngestOfferForBinding', 'trace.offer(*offer.TargetId, *offer.CaptureGeneration, *offer.OfferId)\n\t\t\tsdp, err := cs.HandleIngestOfferForBinding')
write('stall_ingest_fixture_linux_test.go', src)
write('stall_campaign_linux_test.go', (kit / 'campaign.go.in').read_text())
