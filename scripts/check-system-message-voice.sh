#!/usr/bin/env bash
# scripts/check-system-message-voice.sh — the system-message voice guard
# (notifications spec §13.4, round-1 MAJ-018; picked up by scripts/guards.sh).
#
# Checks every system-message sentence against the voice rules the code must
# enforce (spec §13.1 table; the omnipus-voice skill is the authority):
#
#   | Check                         | Applies to         | Fails on                              |
#   | Product as actor              | in-chat + outside  | \bOmnipus\b outside the D48 sentence  |
#   | First person plural           | in-chat            | (?i)\b(we|our|us)\b                   |
#   | First person outside a chat   | outside            | \bI\b, (?i)\b(my|me|we|our|us)\b       |
#   | Tone                          | all                | "!", an emoji, \bsorry\b, \boops\b    |
#   | "please"                      | all                | (?i)\bplease\b outside the D48 sentence|
#
# Exceptions (exact text only): the D48 bug-report sentence "please report it
# to the Omnipus.ai team", and the founder-approved W21 sentences of
# tool_assembly_duplicate (spec §13.4, "Approved-wording precedence").
#
# Usage:
#   check-system-message-voice.sh               scan the repository's sources
#   check-system-message-voice.sh <fixture-dir> scan fixture files instead
#   check-system-message-voice.sh --self-test   prove the guard can fail
#
# A fixture file holds one entry per line: system_message<TAB><surface><TAB><text>,
# where surface is "chat" (in-chat) or any other word (outside a chat).
#
# Repository sources (until the §13.5 wording manifest names the full list,
# including the frontend string modules): the LLMError catalogue
# (contracts/components/schemas/LLMError.yaml), the server-side system-line
# texts (pkg/gateway/stop_line.go::stopLineTexts and the retry-outcome record
# line in pkg/agent/provider_status.go) and the centre labels
# (pkg/notifications/catalogue.go::catalogue). A source that yields no entry
# fails the guard: an extractor that finds nothing has broken, not passed.
#
# Exit codes: 0 clean, 1 a voice violation, 2 a source could not be read.

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
REPO_ROOT="${REPO_ROOT:-$(cd "$SCRIPT_DIR/.." && pwd)}"

if [ "${1:-}" = "--self-test" ]; then
  work="$(mktemp -d /tmp/voice-guard-selftest.XXXXXX)"
  trap 'rm -rf "$work"' EXIT
  failed=0
  plant() { # name surface text
    mkdir -p "$work/$1"
    printf 'system_message\t%s\t%s\n' "$2" "$3" > "$work/$1/fixture.txt"
    if bash "$0" "$work/$1" > "$work/$1.out" 2>&1; then
      echo ">> self-test: planted $1 fixture PASSED the guard (it must fail)"
      failed=1
    elif [ ! -s "$work/$1.out" ]; then
      echo ">> self-test: planted $1 fixture failed without naming the entry"
      failed=1
    fi
  }
  plant in_chat_we chat "We couldn't reach the model provider."
  plant outside_first_person centre "I could not start the task."
  plant exclamation chat "I can't reach OpenRouter!"
  plant emoji chat "I can't reach OpenRouter $(printf '\360\237\230\225')"
  plant sorry chat "Sorry, I can't reach OpenRouter."
  plant please_outside_d48 chat "Please restate the goal."
  plant product_as_actor chat "Omnipus ended the call."
  mkdir -p "$work/clean"
  printf 'system_message\tchat\t%s\nsystem_message\tcentre\t%s\nsystem_message\tchat\t%s\n' \
    "I can't reach OpenRouter: connection refused." \
    "OpenRouter can't be reached: connection refused" \
    "Retry; if it repeats, please report it to the Omnipus.ai team." > "$work/clean/fixture.txt"
  if ! bash "$0" "$work/clean" > "$work/clean.out" 2>&1; then
    echo ">> self-test: the clean fixture FAILED the guard:"
    cat "$work/clean.out"
    failed=1
  fi
  if [ "$failed" -ne 0 ]; then
    echo "check-system-message-voice --self-test: FAIL"
    exit 1
  fi
  echo "check-system-message-voice --self-test: ok (7 planted fixtures fail, clean passes)"
  exit 0
fi

python3 -I - "$REPO_ROOT" "${1:-}" <<'PY'
import json, os, re, sys

root, fixture_dir = sys.argv[1], sys.argv[2]

D48 = "please report it to the Omnipus.ai team"
W21 = {
    "I couldn't get my tools ready because two of them have the same name, so this turn didn't run. We don't know why this happened; if it keeps happening, please report it to the Omnipus.ai team.",
    "The agent's tools could not be made ready because two of them have the same name, so the turn didn't run. Why this happened is not known; if it keeps happening, please report it to the Omnipus.ai team.",
}

EMOJI = re.compile("[\U0001F000-\U0001FAFF\u2600-\u27BF\u2B00-\u2BFF\uFE0F]")
CHECKS_ALL = [
    ("product as actor", re.compile(r"\bOmnipus\b")),
    ("tone: exclamation mark", re.compile(r"!")),
    ("tone: emoji", EMOJI),
    ("tone: sorry", re.compile(r"(?i)\bsorry\b")),
    ("tone: oops", re.compile(r"(?i)\boops\b")),
    ("please outside the D48 sentence", re.compile(r"(?i)\bplease\b")),
]
CHECKS_CHAT = [("first person plural in a chat", re.compile(r"(?i)\b(we|our|us)\b"))]
CHECKS_OUTSIDE = [("first person outside a chat", re.compile(r"\bI\b|(?i:\b(my|me|we|our|us)\b)"))]


def violations(surface, text):
    if text in W21:
        return []
    probe = text.replace(D48, "")
    checks = CHECKS_ALL + (CHECKS_CHAT if surface == "chat" else CHECKS_OUTSIDE)
    return [name for name, rx in checks if rx.search(probe)]


def read(path):
    try:
        with open(path, encoding="utf-8") as fh:
            return fh.read()
    except OSError as exc:
        print("voice guard: cannot read %s: %s" % (path, exc))
        sys.exit(2)


def fixture_entries(directory):
    entries = []
    for name in sorted(os.listdir(directory)):
        path = os.path.join(directory, name)
        if not os.path.isfile(path):
            continue
        for n, line in enumerate(read(path).splitlines(), 1):
            parts = line.split("\t")
            if len(parts) == 3 and parts[0] == "system_message":
                entries.append(("%s:%d" % (name, n), parts[1], parts[2]))
    return entries


def catalogue_entries(path):
    """x-user-messages sentences and x-user-message-fixes of LLMError.yaml.
    message / provider_message / provider_message_quoted / variants / fixes
    are in-chat; neutral / neutral_variants are outside a chat."""
    entries = []
    block, code, parent, parent_indent = None, None, None, -1
    kv = re.compile(r'^(\s*)([a-z_]+):\s*(".*")\s*$')
    key_only = re.compile(r"^(\s*)([a-z_-]+):\s*$")
    for n, line in enumerate(read(path).splitlines(), 1):
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        indent = len(line) - len(line.lstrip())
        if indent == 0:
            block = line.split(":")[0].strip()
            code, parent = None, None
            continue
        if block not in ("x-user-messages", "x-user-message-fixes"):
            continue
        m = kv.match(line)
        if block == "x-user-message-fixes" and m:
            entries.append(("%s:%d fix %s" % (os.path.basename(path), n, m.group(2)), "chat", json.loads(m.group(3))))
            continue
        k = key_only.match(line)
        if k and indent == 2:
            code, parent = k.group(2), None
            continue
        if k and indent == 4:
            parent, parent_indent = k.group(2), indent
            continue
        if not m or code is None:
            continue
        key = m.group(2)
        if indent == 4:
            parent = None
            if key in ("attribution",):
                continue
            surface = "outside" if key == "neutral" else "chat"
        elif parent in ("variants", "neutral_variants") and indent > parent_indent:
            surface = "outside" if parent == "neutral_variants" else "chat"
            key = "%s.%s" % (parent, key)
        else:
            continue
        entries.append(("%s:%d %s.%s" % (os.path.basename(path), n, code, key), surface, json.loads(m.group(3))))
    return entries


def go_literals(path, pattern, surface, label):
    entries = []
    rx = re.compile(pattern)
    for n, line in enumerate(read(path).splitlines(), 1):
        m = rx.search(line)
        if m:
            entries.append(("%s:%d %s" % (os.path.relpath(path, root), n, label), surface, json.loads('"' + m.group(1) + '"')))
    return entries


if fixture_dir:
    entries = fixture_entries(fixture_dir)
    if not entries:
        print("voice guard: no system_message entries in %s" % fixture_dir)
        sys.exit(2)
else:
    sources = [
        ("LLMError catalogue", catalogue_entries(os.path.join(root, "contracts/components/schemas/LLMError.yaml"))),
        ("Stop-line texts", go_literals(os.path.join(root, "pkg/gateway/stop_line.go"),
                                        r'^\s*stopClass\w+:\s*"((?:[^"\\]|\\.)*)",', "chat", "stopLineTexts")),
        ("retry-outcome record line", go_literals(os.path.join(root, "pkg/agent/provider_status.go"),
                                                  r'text := fmt\.Sprintf\("((?:[^"\\]|\\.)*)"', "chat", "record line")),
        ("centre labels", go_literals(os.path.join(root, "pkg/notifications/catalogue.go"),
                                      r'^\s*\{Type\w+, Category\w+, Severity\w+, "((?:[^"\\]|\\.)*)"', "outside", "catalogue label")),
    ]
    entries = []
    for name, found in sources:
        if not found:
            print("voice guard: source %r yielded no entries — the extractor is broken" % name)
            sys.exit(2)
        entries.extend(found)

bad = 0
for where, surface, text in entries:
    for check in violations(surface, text):
        bad += 1
        print("FAIL %s [%s] %s: %s" % (where, surface, check, text))
if bad:
    print("check-system-message-voice: %d violation(s) in %d entries" % (bad, len(entries)))
    sys.exit(1)
print("check-system-message-voice: ok (%d entries)" % len(entries))
PY
