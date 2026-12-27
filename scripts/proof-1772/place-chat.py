"""place-chat.py SOURCE TARGET SESSION AGENT [FROM]: a saved chat under another session id; byte offsets follow.

FROM=n leaves out the first n entries, FROM=nc also those that only the model reads.
"""
import re
import sys

source, target, session, agent = sys.argv[1:5]
first = sys.argv[5] if len(sys.argv) > 5 else "0"
raw = open(source, encoding="utf-8").read()
old_session = re.search(r'"session_id":\s*"(main-session-[^"]+?)"', raw).group(1)
old_agent = re.search(r'"agent_id":\s*"([0-9a-f-]{36})"', raw).group(1)
moved, out, old_at, new_at, missing, dropped = {}, [], 0, 0, 0, 0


def follow(match):
    global missing
    if int(match.group(2)) not in moved:
        missing += 1
        return match.group(0)
    return match.group(1) + str(moved[int(match.group(2))])


for index, line in enumerate(raw.splitlines(keepends=True)):
    settles = re.search(r'"tool_call_effect": \{.*?"byte_offset":\s*(\d+)', line)
    if index < int(first.rstrip("c")) or (first.endswith("c") and '"view_membership": "model"' in line) or (settles and int(settles.group(1)) not in moved):
        dropped += 1
        old_at += len(line.encode())
        continue
    new = re.sub(r'("byte_offset":\s*)(\d+)', follow, line.replace(old_session, session).replace(old_agent, agent))
    if '"partition_key": "2026-12-26"' in line or '"partition_key":"2026-12-26"' in line:
        dropped += 1  # settles a call of the day before, which is not in this file
        old_at += len(line.encode())
        continue
    moved[old_at] = new_at
    old_at += len(line.encode())
    new_at += len(new.encode())
    out.append(new)
open(target, "w", encoding="utf-8").write("".join(out))
print(f"{len(out)} entries, {sum('byte_offset' in line for line in out)} with a target, targets not found: {missing}, left out: {dropped}")
