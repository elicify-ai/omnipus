"""Require both the unchanged browser assertion and the independent packet proof."""
from collections import Counter
from pathlib import Path
import math
import re
import statistics
import sys

TEST = "TestLiveViewChromeSoundChangesWithPicture"
CASES = ("switch", "new_tab")
FIELDS = "OldLastWindowEndMs OldUntilMs NewFirstWindowStartMs NewFromMs".split()
COUNTS = "OldControl NewAfterPicture NewOnOld NewOnUnknown NewOnBlank NewOnPainted".split()
FLAGS = "OldPicture NewPicture BlankPicture".split()
LIMIT, REPEATS, FRAME_US = 70, 3, 20_000
RUN = re.compile(r"^=== RUN\s+" + TEST + r"(?:/(switch|new_tab))?\s*$")
STATUS = re.compile(r"^\s*--- (PASS|FAIL|SKIP): " + TEST + r"(?:/(switch|new_tab))? \(")
TIMINGS = {
    "old": re.compile(r"T9: old tab tone lasted (\d+(?:\.\d+)?) ms after the tab picture changed, limit 70 ms$"),
    "early": re.compile(r"T9: new tab tone started (\d+(?:\.\d+)?) ms before its picture, limit 70 ms$"),
    "early_wrong_tab": re.compile(r"S9c: received B sound while A was still shown in (\d+) complete windows, want 0$"),
}
UNRELATED = re.compile(r"Error Trace:|(?:^|\s)Error:|S9c instrument:|(?:^|\s)panic:|^fatal error:|T9 instrument control:")
TRACE_MARK = "T9 audio / picture trace: "
PACKET = re.compile(r"SOUND_PROOF packet id=(\d+) us=(\d+) seq=(\d+) rtp=(\d+) bytes=(\d+)")
PICTURE = re.compile(r"SOUND_PROOF picture id=(\d+) mode=(old|early) ms=(100|150) us=(\d+)")


def trace_line(line):
    kv = dict(re.findall(r"(\w+):([^\s}]+)", line.split(TRACE_MARK, 1)[1]))
    row = {f: float(kv[f]) for f in FIELDS}
    row.update({f: int(kv[f]) for f in COUNTS})
    for flag in FLAGS:
        row[flag] = {"true": True, "false": False}[kv[flag]]
    if not all(math.isfinite(x) and x >= 0 for x in row.values()):
        raise ValueError("negative or non-finite timing/count")
    return row


def packet_proof(lines, case_id, mode, ms):
    packets, pictures = [], []
    for line in lines:
        if m := PACKET.fullmatch(line):
            packets.append(tuple(map(int, m.groups())))
        elif m := PICTURE.fullmatch(line):
            pictures.append((int(m[1]), m[2], int(m[3]), int(m[4])))
        else:
            raise ValueError(f"invalid plant receipt: {line}")
    if len(pictures) != 1 or len(packets) < (ms + 19) // 20:
        raise ValueError(f"missing packet/picture evidence: {len(packets)} writes, {len(pictures)} pictures")
    ident, direction, duration, picture = pictures[0]
    if (ident, direction, duration) != (case_id, mode, ms) or any(row[0] != ident for row in packets):
        raise ValueError("packet, picture, direction, duration or transition ID mismatch")
    if any(not (0 <= seq < 65536 and 0 <= rtp < 2**32 and 0 < size <= 1275) for _, _, seq, rtp, size in packets):
        raise ValueError("invalid sequence, timestamp or Opus payload length")
    for (_, a, s, r, _), (_, b, ns, nr, _) in zip(packets, packets[1:]):
        if (ns - s) % 65536 != 1 or (nr - r) % 2**32 != 960 or not 19_500 <= b - a <= 39_999:
            raise ValueError("non-consecutive RTP or writes not paced near 20 ms")
    first, last = packets[0][1], packets[-1][1]
    wall_span = last - first + FRAME_US
    media_span = len(packets) * FRAME_US  # Verified by the 960-tick stride above.
    if mode == "old":
        after_count = sum(us >= picture for _, us, *_ in packets)
        wall_edge, media_edge = last + FRAME_US - picture, first + media_span - picture
        if not first <= picture <= last or min(wall_edge, media_edge) < ms * 1000:
            raise ValueError(f"short old tail: wall={wall_edge}us RTP={media_edge}us after_picture={after_count}")
        if wall_edge >= (ms + 40) * 1000:
            raise ValueError(f"old plant ran beyond the requested duration plus packet alignment: {wall_edge}us")
    else:
        after_count, wall_edge, media_edge = 0, picture - first, media_span
        if not last <= picture or len(packets) != (ms + 19) // 20 or min(wall_edge, media_span, wall_span) < ms * 1000:
            raise ValueError(f"short or overfilled early plant: lead={wall_edge}us RTP={media_span}us writes={len(packets)}")
        if wall_edge >= (ms + 40) * 1000:
            raise ValueError(f"relay lead exceeded the requested dose by two packet periods: {wall_edge}us")
    return (f"writes={len(packets)} after_picture={after_count} first_us={first} last_us={last} picture_us={picture} "
            f"wall_train_ms={wall_span / 1000:g} rtp_train_ms={media_span / 1000:g} "
            f"wall_edge_ms={wall_edge / 1000:g} rtp_edge_ms={media_edge / 1000:g}")


def parse(log):
    groups, current, bad = [], None, []
    for raw in log.splitlines():
        line = raw.rstrip()
        if m := RUN.fullmatch(line):
            if m[1] is None:
                current = None
                groups.append({"cases": {}})
            elif not groups or m[1] in groups[-1]["cases"]:
                bad.append("orphan or duplicate case start")
            else:
                current = {"traces": [], "receipts": [], "assertions": [], "unrelated": []}
                groups[-1]["cases"][m[1]] = current
        if m := STATUS.match(line):
            entry = None if not groups else groups[-1] if m[2] is None else groups[-1]["cases"].get(m[2])
            if entry is None or "status" in entry:
                bad.append("orphan or duplicate result")
            else:
                entry["status"] = m[1]
            continue
        if line.startswith("SOUND_PROOF "):
            if current is None:
                bad.append("orphan plant receipt")
            else:
                current["receipts"].append(line)
        if current is None:
            if UNRELATED.search(line):
                bad.append(f"parent error: {line.strip()}")
            continue
        if TRACE_MARK in line:
            try:
                current["traces"].append(trace_line(line))
            except (ValueError, KeyError) as err:
                bad.append(f"invalid trace: {err}")
        for kind, pattern in TIMINGS.items():
            if m := pattern.search(line):
                current["assertions"].append((kind, float(m[1])))
        if UNRELATED.search(line):
            current["unrelated"].append(line.strip())
    return groups, bad


def assess(log, mode, ms, status):
    groups, bad = parse(log)
    expected = "PASS" if mode == "clean" else "FAIL"
    expected_status = 0 if mode == "clean" else 1
    verdicts = Counter(g.get("status", "MISSING") for g in groups)
    print(f"mode={mode} target={ms}ms parent={dict(verdicts)} raw_exit={status} expected={REPEATS}x{expected}")
    if verdicts != Counter({expected: REPEATS}) or status != expected_status:
        bad.append("wrong process status or parent outcomes")
    readings, proofs = {k: [] for k in CASES}, 0
    for i, group in enumerate(groups, 1):
        for j, name in enumerate(CASES, 1):
            label = f"run={i} case={name}"
            case = group["cases"].get(name)
            if not case or len(case["traces"]) != 1:
                bad.append(f"{label}: missing case or unique trace")
                continue
            row, = case["traces"]
            readings[name].append(row)
            verdict = case.get("status", "MISSING")
            print(f"{label} verdict={verdict} " + " ".join(f"{key}={row[key]}" for key in FIELDS + COUNTS + FLAGS))
            count_before = len(bad)
            if verdict != expected or case["unrelated"]:
                bad.append(f"{label}: unexpected verdict or errors {case['unrelated']}")
            if not row["OldPicture"] or not row["NewPicture"] or row["OldControl"] < 3:
                bad.append(f"{label}: missing picture or old-tone control")
            if name == "new_tab":
                if not row["BlankPicture"] or row["NewOnBlank"] < 1 or row["NewOnPainted"] < 1 or row["NewOnUnknown"] != 0:
                    bad.append(f"{label}: missing new-tab controls or unknown picture")
                if mode != "early" and row["NewOnOld"] != 0:
                    bad.append(f"{label}: B was heard on A unexpectedly")
            elif row["NewAfterPicture"] < 1:
                bad.append(f"{label}: missing settled new-tone control")
            if mode != "old" and row["OldUntilMs"] > LIMIT or name == "switch" and mode != "early" and row["NewFromMs"] > LIMIT:
                bad.append(f"{label}: unexpected timing violation")
            if mode == "clean":
                if case["assertions"] or case["receipts"]:
                    bad.append(f"{label}: assertion or injected packet in a clean run")
            else:
                metric = "OldUntilMs" if mode == "old" else "NewFromMs"
                kind = "early_wrong_tab" if mode == "early" and name == "new_tab" else mode
                hit = row["NewOnOld"] if kind == "early_wrong_tab" else row[metric]
                if row[metric] <= LIMIT or hit <= 0 or len(case["assertions"]) != 1 or case["assertions"][0][0] != kind or abs(case["assertions"][0][1] - hit) > 0.000001:
                    bad.append(f"{label}: missing exact {kind} failure and {metric} above {LIMIT} ms")
                try:
                    receipt = packet_proof(case["receipts"], j, mode, ms)
                except ValueError as err:
                    bad.append(f"{label}: {err}")
                else:
                    print(f"{label} plant {receipt}")
            proofs += len(bad) == count_before
    for name in CASES:
        for field in FIELDS:
            v = [x[field] for x in readings[name]]
            if v:
                print(f"spread case={name} metric={field} n={len(v)} min_ms={min(v):g} median_ms={statistics.median(v):g} max_ms={max(v):g}")
    print(f"qualified={proofs}/{REPEATS * len(CASES)}")
    for why in bad:
        print(f"OPEN {why}")
    return int(bool(bad) or proofs != REPEATS * len(CASES))


if __name__ == "__main__":
    log, mode, ms, status = sys.argv[1:]
    ms, status = int(ms), int(status)
    if (mode, ms) not in {("clean", 0), ("old", 100), ("old", 150), ("early", 100), ("early", 150)}:
        raise SystemExit("STOP: invalid proof mode or duration")
    sys.exit(assess(Path(log).read_text(), mode, ms, status))
