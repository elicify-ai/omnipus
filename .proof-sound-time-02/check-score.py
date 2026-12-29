"""Exercise the parser with prior clean Chrome logs and real no-Chrome RTP receipts."""
from contextlib import redirect_stdout
from importlib.util import module_from_spec, spec_from_file_location
from io import StringIO
from pathlib import Path
import re
import sys

spec = spec_from_file_location("sound_score", Path(__file__).with_name("score.py"))
s = module_from_spec(spec)
spec.loader.exec_module(s)


def check(label, raw, mode, ms, status, expected, why):
    out = StringIO()
    with redirect_stdout(out):
        actual = s.assess(raw, mode, ms, status)
    if actual != expected or why not in out.getvalue():
        raise AssertionError(f"{label}: expected outcome {expected}, evidence {why!r}; got {actual}\n{out.getvalue()}")
    print(f"CHECK {label} verdict={actual} evidence={why}")


def three_prior_clean(raw):
    starts = list(re.finditer(r"^=== RUN\s+" + s.TEST + r"$", raw, re.MULTILINE))
    if len(starts) < 4:
        raise AssertionError("need three complete prior runs")
    return raw[starts[0].start():starts[3].start()]


def wire_blocks(raw):
    blocks = {}
    for match in re.finditer(r"^=== RUN\s+TestSoundProofSendsOpusAfterIngestRetires/(old|early)_(100|150)\n((?:SOUND_PROOF [^\n]+\n)+)", raw, re.MULTILINE):
        mode, ms, receipts = match.groups()
        blocks[mode, int(ms)] = receipts
    if len(blocks) != 4:
        raise AssertionError("expected four real peer packet blocks")
    return blocks


def synthetic_browser(mode, packets):
    cases = []
    for j, case in enumerate(s.CASES, 1):
        is_new = case == "new_tab"
        old = 84 if mode == "old" else 0
        early = 92 if mode == "early" or is_new else 0
        wrong = 2 if mode == "early" and is_new else 0
        if mode == "old":
            error = "T9: old tab tone lasted 84.000000 ms after the tab picture changed, limit 70 ms"
        elif is_new:
            error = "S9c: received B sound while A was still shown in 2 complete windows, want 0"
        else:
            error = "T9: new tab tone started 92.000000 ms before its picture, limit 70 ms"
        traces = (f"OldLastWindowEndMs:{old} OldUntilMs:{old} NewFirstWindowStartMs:{early} NewFromMs:{early} "
                  f"OldControl:5 NewAfterPicture:7 NewOnOld:{wrong} NewOnUnknown:0 NewOnBlank:{int(is_new)} "
                  f"NewOnPainted:7 OldPicture:true NewPicture:true BlankPicture:{str(is_new).lower()}")
        cases.append(f"=== RUN   {s.TEST}/{case}\n" + packets.replace(" id=1 ", f" id={j} ") +
                     f"    file.go:79: T9 audio / picture trace: {{{traces}}}\n    file.go:79: {error}\n")
    return (f"=== RUN   {s.TEST}\n" + "".join(cases) + f"--- FAIL: {s.TEST} (1.0s)\n" +
            "".join(f"    --- FAIL: {s.TEST}/{case} (0.50s)\n" for case in s.CASES)) * 3


clean = three_prior_clean(Path(sys.argv[1]).read_text())
check("three real clean controls", clean, "clean", 0, 0, 0, "qualified=6/6")
check("missing clean case", clean.replace(f"/switch (", "/substitute (", 1), "clean", 0, 0, 1, "unexpected verdict")
blocks = wire_blocks(Path(sys.argv[2]).read_text())
for (mode, ms), packets in blocks.items():
    raw = synthetic_browser(mode, packets)
    check(f"{mode} {ms}: real packets with constructed browser red", raw, mode, ms, 1, 0, "qualified=6/6")
    check("wrong raw exit", raw, mode, ms, 0, 1, "wrong process status")
    check("missing packets", re.sub(r"^SOUND_PROOF packet.*\n", "", raw, flags=re.MULTILINE), mode, ms, 1, 1, "missing packet/picture evidence")
    check("RTP discontinuity", raw.replace("seq=3 ", "seq=30 ", 1), mode, ms, 1, 1, "non-consecutive RTP")
    m = re.search(r"^SOUND_PROOF picture .* us=(\d+)$", raw, re.MULTILINE)
    new = 500 if mode == "early" else 80_000
    check("short relation", raw[:m.start(1)] + str(new) + raw[m.end(1):], mode, ms, 1, 1, "short")
    check("unrelated failure", raw.replace("    file.go:79: T9 audio", "    Error Trace: unrelated\n    file.go:79: T9 audio", 1), mode, ms, 1, 1, "unexpected verdict or errors")
    if mode == "early":
        check("normal B on B white cannot count as early proof", raw.replace("NewOnOld:2", "NewOnOld:0", 1), mode, ms, 1, 1, "missing exact early_wrong_tab")
    if mode == "old":
        check("exactly 70 is not red", raw.replace("OldUntilMs:84", "OldUntilMs:70", 1).replace("lasted 84.000000", "lasted 70.000000", 1), mode, ms, 1, 1, "above 70 ms")
