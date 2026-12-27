"""One line per try of the crash test, from the diagnostic it prints itself."""
import json
import re
import sys

MARK = "saved round-trip diagnostic: "
probes = 0
for line in open(sys.argv[1], encoding="utf-8", errors="replace"):
    probes += line.count('"[probe] average ')
    if MARK not in line:
        continue
    try:
        data, _ = json.JSONDecoder().raw_decode(line.split(MARK, 1)[1])
    except ValueError:
        print(f"  try: diagnostic not readable, average changes seen {probes}")
        probes = 0
        continue
    steps = data["steps"]
    last = f"{steps[-1]['phase']}:{steps[-1]['step']}" if steps else "before the first step"
    view = steps[-1]["view"] if steps else {}
    crash = data["crash185"]
    gone = data["opened"] and steps and not view["listPresent"]
    oldest = any(s["view"]["oldestDrawn"] and s["view"]["top"] == 0 and not s["view"]["hasEarlier"] for s in steps)
    way = {"first-up": "on the way up", "older-up": "on the way up", "newer-down": "on the way down"}.get(last.split(":")[0], "standing still")
    first = re.sub(r"\s+", " ", crash[0])[:120] if crash else ""
    print(
        f"  {data['fixture']['shape']} try {data['repeat'] + 1}: opened {'yes' if data['opened'] else 'NO (invalid)'}"
        f", error 185 {f'yes, {way}, first seen at {last}' if crash else 'no'}, list gone {'yes' if gone else 'no'}"
        f", oldest message reached {'yes' if oldest else 'no'}"
        f" (loaded {data['maximumLoadedSources']}/{data['fixture']['sources']})"
        f", moved down {'yes' if data['downMoved'] else 'no'}, last step {last}, other errors {len(data['errors']) - len(crash)}"
        f", average changes seen {probes}{' | ' + first if first else ''}"
    )
    probes = 0
