"""Require both the unchanged browser assertion and the independent packet proof."""
from collections import Counter
from pathlib import Path
import math
import re
import statistics
import sys

TEST = "TestLiveViewChromeSoundChangesWithPicture"
CASES = ("switch", "new_tab")
FIELDS = "OldLastWindowEndMs OldUntilMs NewFirstWindowStartMs NewFromMs NewLeadOverOldPictureMs".split()
COUNTS = "OldControl NewAfterPicture NewOnOld NewOnUnknown NewOnBlank NewOnPainted".split()
FLAGS = "OldPicture NewPicture BlankPicture NewBeforeMarker".split()
LEADS = {"NewFirstWindowStartMs", "NewFromMs", "NewLeadOverOldPictureMs"}
OLD_ALLOWANCE, NEW_RED, FRAME_US = 70, 80, 20_000
RUN = re.compile(r"^=== RUN\s+" + TEST + r"(?:/(switch|new_tab))?\s*$")
NAME = re.compile(r"^=== NAME\s+" + TEST + r"(?:/(switch|new_tab))?\s*$")
STATUS = re.compile(r"^\s*--- (PASS|FAIL|SKIP): " + TEST + r"(?:/(switch|new_tab))? \(([\d.]+)s\)$")
TIMINGS = {
    "old": re.compile(r"T9: old tab tone lasted (\d+\.\d{6}) ms after the tab picture changed, limit 70 ms$"),
    "early_switch": re.compile(r"T9: new tab tone started (\d+\.\d{6}) ms before its picture, fails at 80 ms$"),
    "early_new_tab": re.compile(r"S9c: new tab tone started (\d+\.\d{6}) ms before the old picture left, fails at 80 ms$"),
}
UNRELATED = re.compile(r"Error Trace:|(?:^|\s)Error:|(?:^|\s)panic:|^fatal error:|T9 instrument control:|S9c instrument:|already audible at or before the action mark")
OFFER = re.compile(r"\[ingest-(\d+)\] offer received \(\d+ bytes SDP\)")
STALL_MESSAGE = "T9 open: new tab's tone settles on its painted page: real decoded picture identifies the expected tab"
TRACE_MARK = "T9 audio / picture trace: "
PACKET = re.compile(r"SOUND_PROOF packet id=(\d+) us=(\d+) seq=(\d+) rtp=(\d+) bytes=(\d+)")
PICTURE = re.compile(r"SOUND_PROOF picture id=(\d+) mode=(old|early) ms=(100|150|200) us=(\d+)")


def trace_line(line):
    kv = dict(re.findall(r"(\w+):([^\s}]+)", line.split(TRACE_MARK, 1)[1]))
    row = {f: float(kv[f]) for f in FIELDS}
    row.update({f: int(kv[f]) for f in COUNTS})
    for flag in FLAGS:
        row[flag] = {"true": True, "false": False}[kv[flag]]
    for name, value in row.items():
        if row["NewBeforeMarker"] and name in LEADS:
            if value != -1:
                raise ValueError("pre-action tone cannot have a measured lead")
        elif not math.isfinite(value) or value < 0:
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
    if len(pictures) != 1:
        raise ValueError(f"missing packet/picture evidence: {len(packets)} writes, {len(pictures)} pictures")
    ident, direction, duration, picture = pictures[0]
    if (ident, direction, duration) != (case_id, mode, ms) or any(row[0] != ident for row in packets):
        raise ValueError("packet, picture, direction, duration or transition ID mismatch")
    if len(packets) < (ms + 19) // 20:
        raise ValueError(f"missing packet/picture evidence: {len(packets)} writes for {ms} ms")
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
    groups, leaf, context, bad = [], None, None, []
    for raw in log.splitlines():
        line = raw.rstrip()
        if m := RUN.fullmatch(line):
            leaf = context = m[1]
            if leaf is None:
                groups.append({"cases": {}, "lines": []})
            elif not groups or leaf in groups[-1]["cases"]:
                bad.append("orphan or duplicate case start")
            else:
                groups[-1]["cases"][leaf] = {"traces": [], "receipts": [], "assertions": [], "unrelated": [], "lines": []}
            continue
        if m := NAME.fullmatch(line):
            context = m[1]
            continue
        group = groups[-1] if groups else None
        if m := STATUS.fullmatch(line):
            entry = None if group is None else group if m[2] is None else group["cases"].get(m[2])
            if entry is None or "status" in entry:
                bad.append("orphan or duplicate result")
            else:
                entry["status"], entry["seconds"] = m[1], float(m[3])
            continue
        if group is not None:
            group["lines"].append(line)
        if line.startswith("SOUND_PROOF "):
            entry = None if group is None else group["cases"].get(leaf)
            if entry is None or "status" in group:
                bad.append("orphan plant receipt")
            else:
                entry["receipts"].append(line)
            continue
        current = None if group is None else group["cases"].get(context)
        if current is None:
            if UNRELATED.search(line) or TRACE_MARK in line or any(p.search(line) for p in TIMINGS.values()):
                bad.append(f"parent error: {line.strip()}")
            continue
        current["lines"].append(line)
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


def controls(row, name):
    if row["NewBeforeMarker"]:
        return "unexpected pre-action tone; not a measured lead violation"
    if not row["OldPicture"] or not row["NewPicture"] or row["OldControl"] < 3:
        return "missing picture or old-tone control"
    if name == "new_tab":
        if not row["BlankPicture"] or row["NewOnBlank"] < 1 or row["NewOnPainted"] < 1 or row["NewOnUnknown"] != 0:
            return "missing new-tab controls or unknown picture"
        if row["NewOnOld"] > 0 and row["NewLeadOverOldPictureMs"] == 0:
            return "sound on old picture without a usable departure frame"
    elif row["NewAfterPicture"] < 1:
        return "missing settled new-tone control"
    return None


def stall_signature(groups, bad, status):
    if bad or status != 1 or len(groups) != 1:
        return False
    group, = groups
    if group.get("status") != "FAIL" or set(group["cases"]) != set(CASES):
        return False
    switch, opened = (group["cases"][case] for case in CASES)
    if switch.get("status") != "PASS" or len(switch["traces"]) != 1 or switch["unrelated"]:
        return False
    row, = switch["traces"]
    if controls(row, "switch") or row["OldUntilMs"] > OLD_ALLOWANCE or row["NewFromMs"] >= NEW_RED:
        return False
    if opened.get("status") != "FAIL" or not 32 <= opened.get("seconds", 0) <= 35 or opened["traces"]:
        return False
    if any(case["receipts"] or case["assertions"] for case in (switch, opened)):
        return False
    errors = opened["unrelated"]
    exact_error = (len(errors) == 2 and errors[0].startswith("Error Trace:")
                   and re.fullmatch(r"Error:\s+Not equal:", errors[1]))
    details = [re.sub(r"\s+", " ", line.strip()) for line in opened["lines"]]
    required = ("expected: 880", "actual : 440", f"Test: {TEST}/new_tab", f"Messages: {STALL_MESSAGE}")
    signatures = all(details.count(d) == 1 for d in required)
    offers = [int(m[1]) for line in group["lines"] if (m := OFFER.search(line))]
    old_stopped = any("[ingest-4] ingest connection closed — cleared; a fresh capture is required" in ln for ln in group["lines"])
    restored = any("T9 open: old A restored pooled spectrum peak" in ln for ln in opened["lines"])
    return bool(exact_error and signatures and old_stopped and restored and offers.count(4) == 1 and max(offers) == 4)


def assess(log, mode, ms, status, repeats):
    groups, bad = parse(log)
    if mode == "clean" and repeats == 1 and stall_signature(groups, bad, status):
        print("STALL: new_tab still showed 440 instead of 880 after 32–35 s; ingest-4 closed with no ingest-5-or-later offer; switch qualified")
        return 2
    expected = "PASS" if mode == "clean" else "FAIL"
    expected_status = 0 if mode == "clean" else 1
    verdicts = Counter(g.get("status", "MISSING") for g in groups)
    print(f"mode={mode} target={ms}ms parent={dict(verdicts)} raw_exit={status} expected={repeats}x{expected}")
    if verdicts != Counter({expected: repeats}) or status != expected_status:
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
            if issue := controls(row, name):
                bad.append(f"{label}: {issue}")
            lead_field = "NewFromMs" if name == "switch" else "NewLeadOverOldPictureMs"
            old_red, early_red = row["OldUntilMs"] > OLD_ALLOWANCE, row[lead_field] >= NEW_RED
            if old_red != (mode == "old") or early_red != (mode == "early"):
                bad.append(f"{label}: timing does not isolate {mode}: OldUntilMs={row['OldUntilMs']} {lead_field}={row[lead_field]}")
            if mode == "clean":
                if case["assertions"] or case["receipts"]:
                    bad.append(f"{label}: assertion or injected packet in a clean run")
            else:
                # Browser timing and the relay dose are measured on different boundaries.
                # Require the matching browser assertion and validate the relay train independently.
                field = "OldUntilMs" if mode == "old" else lead_field
                kind = "old" if mode == "old" else f"early_{name}"
                if len(case["assertions"]) != 1 or case["assertions"][0][0] != kind or abs(case["assertions"][0][1] - row[field]) > 0.000001:
                    bad.append(f"{label}: missing exact {kind} failure matching {field}")
                try:
                    receipt = packet_proof(case["receipts"], j, mode, ms)
                except ValueError as err:
                    bad.append(f"{label}: {err}")
                else:
                    print(f"{label} dose_ms={ms} relay {receipt} browser_{field}_ms={row[field]:g}")
            proofs += len(bad) == count_before
    for name in CASES:
        for field in FIELDS:
            v = [x[field] for x in readings[name]]
            if v:
                print(f"spread case={name} metric={field} n={len(v)} min_ms={min(v):g} median_ms={statistics.median(v):g} max_ms={max(v):g}")
    print(f"qualified={proofs}/{repeats * len(CASES)}")
    for why in bad:
        print(f"OPEN {why}")
    return int(bool(bad) or proofs != repeats * len(CASES))


if __name__ == "__main__":
    log, mode, ms, status, repeats = sys.argv[1:]
    ms, status, repeats = int(ms), int(status), int(repeats)
    if (mode, ms, repeats) not in {("clean", 0, 1), ("old", 100, 3), ("old", 150, 3), ("early", 150, 3), ("early", 200, 3)}:
        raise SystemExit("STOP: invalid proof mode, duration or repetition count")
    sys.exit(assess(Path(log).read_text(), mode, ms, status, repeats))
