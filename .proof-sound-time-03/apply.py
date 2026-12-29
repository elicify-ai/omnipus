"""Install the plant only into a disposable build copy under /cache."""
from pathlib import Path
import sys

proof = Path(__file__).resolve().parent
root = Path(sys.argv[1]).resolve()
variant = sys.argv[2] if len(sys.argv) > 2 else "live"
if not root.is_relative_to("/cache") or root == Path("/cache") or (root / ".git").exists():
    raise SystemExit("STOP: proof patch requires a disposable copy under /cache")
if variant not in {"live", "silent-control"}:
    raise SystemExit("STOP: unknown proof variant")


def patch(path, pairs):
    file = root / path
    text = file.read_text()
    for old, new in pairs:
        if text.count(old) != 1:
            raise SystemExit(f"STOP: missing or repeated anchor in {path}: {old!r}")
        text = text.replace(old, new)
    file.write_text(text)
    print(f"proof copy patched {path}")


relay = "pkg/tools/browser/webrtc/"
patch(relay + "session.go", [
    ("\tsound           soundGate\n", "\tsound           soundGate\n\tproof           soundProof\n"),
    ("func (s *Session) Close() error {\n", "func (s *Session) Close() error {\n\ts.proof.stop()\n"),
])
patch(relay + "ingest.go", [
    ("return s.sound.open(targetID) }", "return s.sound.open(targetID) && s.proof.allowRealAudio(s.proofSelected()) }"),
    ("\t\taccepted, err := forward.write(feedID, &pkt, time.Now(), local.WriteRTP)\n",
     "\t\tif kind == webrtc.RTPCodecTypeVideo { s.proof.beforeVideo(s, targetID) }\n"
     "\t\taccepted, err := forward.write(feedID, &pkt, time.Now(), local.WriteRTP)\n"
     "\t\tif accepted && err == nil && kind == webrtc.RTPCodecTypeVideo && pkt.Marker && s.proofSelected() == targetID {\n"
     "\t\t\ts.proof.pictureSent(targetID, time.Now())\n"
     "\t\t}\n"),
])
# Arm from the common test fixture, outside the three files being proved.
patch("pkg/tools/browser/live_view_tab_audio_linux_test.go", [
    ('\t"net/http/httptest"\n', '\t"net/http/httptest"\n\t"os"\n'),
    ('\treturn liveViewToneViewer{tab: tab, answer: answer, capture: cs}\n',
     '\tif viewerID == "sound-boundary-viewer" && os.Getenv("SOUND_PROOF_MODE") != "" {\n'
     '\t\tsource, err := f.manager.Session(panel)\n'
     '\t\trequire.NoError(t, err, "read the old fixture target")\n'
     '\t\trelay, ok := cs.relay.(*webrtc.Session)\n'
     '\t\trequire.True(t, ok, "use the actual proof relay")\n'
     '\t\trequire.NoError(t, relay.ArmSoundProof(string(chromedp.FromContext(source).Target.TargetID), viewerID))\n'
     '\t}\n\treturn liveViewToneViewer{tab: tab, answer: answer, capture: cs}\n'),
])
for src, dst in (("relay.go.in", "sound_proof_scratch.go"),
                 ("relay_test.go.in", "sound_proof_scratch_test.go"),
                 ("opus-frames.json", "sound_proof_opus.json")):
    text = (proof / src).read_text()
    if variant == "silent-control" and src == "relay.go.in":
        anchor = "\tif target == \"\" || s.proofSelected() != target { return }"
        if text.count(anchor) != 1:
            raise SystemExit("STOP: no negative-control anchor")
        text = text.replace(anchor, '\tif p.mode != "" || target == "" || s.proofSelected() != target { return }')
    with (root / relay / dst).open("x") as output:
        output.write(text)
