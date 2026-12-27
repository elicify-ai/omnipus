"""Counts the tries in a Playwright list log and names the invalid ones.

A try is invalid, not red, when it never reached its starting point: the test
says so itself (SETUP, OPEN, BLOCKED, INVALID), the message list never appeared,
or it failed in a helper that only prepares (server, sign-in, opening the chat,
first scroll). Quoted source lines are not looked at. The first error line of
every other red try is printed, so that a crash can be told from a timeout. The exit code of the run is not changed by this.
"""
import re
import sys

text = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", open(sys.argv[1], encoding="utf-8", errors="replace").read())
text = re.sub(r"^( *>? *\d* +\|.*|saved round-trip diagnostic: .*)$", "", text, flags=re.M)
counts = {}
for word in ("passed", "failed", "flaky", "skipped", "did not run"):
    found = re.search(rf"^ +(\d+) {word}\b", text, re.M)
    counts[word] = int(found.group(1)) if found else 0
blocks = re.split(r"^ +\d+\) ", text, flags=re.M)[1:]
no_start = re.compile(
    r"\b(SETUP|OPEN|BLOCKED|INVALID|setup):"
    r"|(waitForSelector|waitFor|waitForFunction): (Timeout|Test timeout)[\s\S]{0,400}virtualized-message-list"
    r"|\bat (async )?(signInThroughTheForm|openSavedChatAtTheEnd|seedSavedMessages|scrollUpByWheel|(Function\.|new )?GatewayProcess)\b"
    r"|GatewayProcess \w+ failed|[Ff]ixture \"panel\""
)
invalid, red = [], []
for block in blocks:
    title = block.splitlines()[0].strip(" ─")
    if no_start.search(block):
        invalid.append(title)
    else:
        error = re.search(r"^ +((\w*Error|Test timeout).*)$", block, re.M)
        red.append(f"{title}: {error.group(1)[:300] if error else 'no error line'}")
if not any(counts.values()):
    print("INVALID, no test ran")
else:
    print(
        f"passed={counts['passed']} red={counts['failed'] - len(invalid)} invalid={len(invalid)}"
        f" skipped={counts['skipped']} not-run={counts['did not run']} flaky={counts['flaky']}"
    )
for title in invalid:
    print(f"  invalid: {title}")
for line in red:
    print(f"  red: {line}")
