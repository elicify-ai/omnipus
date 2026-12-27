"""Prints one line per try and one per step for answer-end.spec.ts."""
import json
import sys


def shot(s):
    moved = "line gone" if s["moved"] is None else f"{s['moved']} px"
    return f"scrollTop {s['st']:.0f}, height {s['sh']}, width {s['w']}, line moved {moved}"


steps = {}
shapes = {}
for line in open(sys.argv[1], encoding="utf-8", errors="replace"):
    if line.startswith("EXPAND {"):
        t = json.loads(line[7:])
        entry = shapes.setdefault((t["messages"], t["lines"]), {"kept": 0, "CRASH": 0, "INVALID": 0, "at": []})
        entry[t["state"]] += 1
        entry["list"] = f"{t['list']}, heights {t['heights'][:2]}"
        if t["state"] != "kept":
            entry["at"].append(f"{t['at']} {t['error'][:160]}".strip())
        continue
    if "TRY {" not in line:
        continue
    t = json.loads(line.split("TRY ", 1)[1])
    if t.get("earlier"):
        print(
            f"  {t['panel']}, try {t['try']}: {'JUMP' if t['jumped'] else 'kept'}, list moved while open: {t['movedOpen']} px, line moved: {t['at5']['moved']} px"
            f" | before: {shot(t['before'])} | open 2.5 s: {shot(t['open'])} | 1 s after: {shot(t['at1'])} | 5 s: {shot(t['at5'])}"
            f" | noted position {t['noted']}, rows never drawn above {t['neverDrawnAbove']}, rows there {t['heights']['rows']} px, height grew by {t['heights']['grown']} px when drawn at the end"
        )
        for a, b in [(a, b) for a, b in zip(t["trace"], t["trace"][1:]) if abs(b[1] - a[1]) > 1 or abs(b[2] - a[2]) > 1][:8]:
            print(f"      at {b[0]} ms: scrollTop {a[1]} -> {b[1]}, height {a[2]} -> {b[2]}, line moved {b[3]}")
        entry = steps.setdefault("earlier panel", [0, 0, 0])
        entry[1 if t["jumped"] else 0] += 1
        continue
    state = f"INVALID ({t['invalid']})" if t.get("invalid") else "JUMP" if t["jumped"] else "kept"
    if t.get("invalid") and t["jumped"]:
        state += ", but the line moved"
    print(
        f"  {t['panel']}, second message {'waiting' if t['second'] else 'none'}, wanted {t['step']} ms, reached {t['reached']} ms, try {t['try']}: {state}"
        f" | before: {shot(t['before'])} | 1 s: {shot(t['at1'])} | 5 s: {shot(t['at5'])}"
        f" | largest move {t['maxMove']} px, first after {'-' if t['firstMove'] is None else round(t['firstMove'])} ms | done at {t['done']} ms"
    )
    opened = [x for x in t.get("trace", []) if t["opened"] <= x[0] <= 0]
    if opened:
        print(f"      while open: scrollTop {min(x[1] for x in opened)} to {max(x[1] for x in opened)}, height {min(x[2] for x in opened)} to {max(x[2] for x in opened)}")
    jumps = [(a, b) for a, b in zip(t.get("trace", []), t.get("trace", [])[1:]) if abs(b[1] - a[1]) > 1 or b[2] < a[2] - 1]
    for a, b in jumps[:8]:
        print(f"      at {b[0]} ms: scrollTop {a[1]} -> {b[1]}, height {a[2]} -> {b[2]}, line moved {b[3]}")
    entry = steps.setdefault(t["step"], [0, 0, 0])
    entry[2 if t.get("invalid") else 1 if t["jumped"] else 0] += 1
for (messages, lines), e in shapes.items():
    print(f"  {messages} messages, {lines} lines: crashed {e['CRASH']}, stayed {e['kept']}, invalid {e['INVALID']} | {e['list']}" + (f" | {e['at'][0]}" if e["at"] else ""))
if shapes:
    print("  all shapes together: " + ", ".join(f"{word} {sum(e[key] for e in shapes.values())}" for word, key in (("crashed", "CRASH"), ("stayed", "kept"), ("invalid", "INVALID"))))
for step, (kept, jumped, invalid) in steps.items():
    print(f"  step {step}: kept {kept}, jumped {jumped}, invalid {invalid}")
if steps:
    print("  together: kept {}, jumped {}, invalid {}".format(*(sum(v[i] for v in steps.values()) for i in range(3))))
