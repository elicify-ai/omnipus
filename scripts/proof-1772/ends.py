"""Prints one line per try and one per step for answer-end.spec.ts."""
import json
import sys


def shot(s):
    moved = "line gone" if s["moved"] is None else f"{s['moved']} px"
    return f"scrollTop {s['st']:.0f}, height {s['sh']}, width {s['w']}, line moved {moved}"


steps = {}
for line in open(sys.argv[1], encoding="utf-8", errors="replace"):
    if "TRY {" not in line:
        continue
    t = json.loads(line.split("TRY ", 1)[1])
    state = f"INVALID ({t['invalid']})" if t.get("invalid") else "JUMP" if t["jumped"] else "kept"
    if t.get("invalid") and t["jumped"]:
        state += ", but the line moved"
    print(
        f"  {t['panel']}, second message {'waiting' if t['second'] else 'none'}, wanted {t['step']} ms, reached {t['reached']} ms, try {t['try']}: {state}"
        f" | before: {shot(t['before'])} | 1 s: {shot(t['at1'])} | 5 s: {shot(t['at5'])}"
        f" | largest move {t['maxMove']} px, first after {'-' if t['firstMove'] is None else round(t['firstMove'])} ms | done at {t['done']} ms"
    )
    entry = steps.setdefault(t["step"], [0, 0, 0])
    entry[2 if t.get("invalid") else 1 if t["jumped"] else 0] += 1
for step, (kept, jumped, invalid) in steps.items():
    print(f"  step {step} ms: kept {kept}, jumped {jumped}, invalid {invalid}")
if steps:
    print("  together: kept {}, jumped {}, invalid {}".format(*(sum(v[i] for v in steps.values()) for i in range(3))))
