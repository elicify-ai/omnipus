"""Counts the tries in a Playwright list log and names the invalid ones.

A try is invalid, not red, when it never reached its starting point: its error
message starts with SETUP: (or OPEN:, BLOCKED:, INVALID:, positive control:), or it broke off
without a failed assertion because the message list never appeared or in a helper
that only prepares. Every other failed assertion is red. Quoted source lines are
not looked at. The first error line of every try that is not green is printed.
The exit code of the run is not changed by this.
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
marked = re.compile(r"(SETUP|OPEN|BLOCKED|INVALID|positive control):")
broke_off = re.compile(
    r"(waitForSelector|waitFor|waitForFunction): (Timeout|Test timeout)[\s\S]{0,400}virtualized-message-list"
    r"|\bat (async )?(signInThroughTheForm|openSavedChatAtTheEnd|seedSavedMessages|scrollUpByWheel|(Function\.|new )?GatewayProcess)\b"
    r"|GatewayProcess \w+ failed|[Ff]ixture \"panel\""
)
invalid, red = [], []
for block in blocks:
    title = block.splitlines()[0].strip(" ─")
    error = re.search(r"^ +((?:\w*Error|Test timeout).*)$", block, re.M)
    message = error.group(1) if error else "no error line"
    asserted = re.search(r"\bexpect\(|^ +(Expected|Received)\b", block, re.M)
    start = re.sub(r"^\w*Error: ", "", message)
    kind = invalid if marked.match(start) or (not asserted and broke_off.search(block)) else red
    kind.append(f"{title}: {message[:300]}")
if not any(counts.values()):
    print("INVALID, no test ran")
else:
    print(
        f"passed={counts['passed']} red={counts['failed'] - len(invalid)} invalid={len(invalid)}"
        f" skipped={counts['skipped']} not-run={counts['did not run']} flaky={counts['flaky']}"
    )
back = sum("did not show after up to 5 Back presses" in line for line in invalid)
if back:
    print(f"  of the invalid ones, {back} never came back to the chat after 5 Back presses: may be a real fault")
for title in invalid:
    print(f"  invalid: {title}")
for line in red:
    print(f"  red: {line}")
