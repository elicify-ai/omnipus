#!/usr/bin/env bash
# check-browser-tests-gated.sh
#
# Regression guard for #615: every test in pkg/tools/browser that can trigger
# a real Chrome launch (or the ~100MB Chrome-for-Testing download that
# precedes it) MUST call the package's own skipIfNoBrowser(t) convention
# (pkg/tools/browser/browser_e2e_test.go) somewhere in its body — CI
# environments set CI=1, so skipIfNoBrowser skips before any download/launch
# happens there, and a local dev machine with no working Chromium in PATH
# skips too.
#
# #615 found THREE test functions violating this: 15 that used the weaker/
# wrong `testing.Short()` gate (never set true by either CI surface, so it
# never actually skipped anything, and it doesn't prevent the network
# download either), and TWO with NO gate at all — including one whose own
# doc comment incorrectly claimed it was "fully hermetic" while it actually
# called coord.Register, which unconditionally launches Chrome
# (coordinator.go's ensureLaunched). All were fixed by converting them to
# skipIfNoBrowser(t); this script makes sure a future test doesn't
# reintroduce the same gap.
#
# What it checks, in pkg/tools/browser/*_test.go (top-level package only —
# these helpers are unexported and package-scoped, never used by the
# subpackages): no test may reach a real Chrome before a gate.
#   - Reaching Chrome: calling newCoordinatorTestConfig, resolveTestBinary,
#     resolveTestBinaryHeadlessShell or requireBrowserOrFail, or building a
#     config with `TrustPathChrome: true`.
#   - Gate: skipIfNoBrowser(t), skipBrowserInCI(t), or a test's own switch
#     (OWN_SWITCH below).
# Helpers are followed by name, however deep: a helper that reaches Chrome
# without a gate of its own passes the duty on to its callers. A new helper
# therefore needs no entry here, and one that loses its gate turns the guard
# red for every test behind it. Calls through a method, or of a function kept
# in a variable or struct, are followed by name too.
#
# Real-Chrome tests in other packages use one of three shared helpers (OUTSIDE
# below). Without a Chrome they fail, except on linux/arm64, where none exists
# and they skip. For these the guard checks:
#   - scripts/chrome-tests-outside-browser.txt names exactly the tests that
#     reach such a helper. chrome-tests-outside-browser.py takes the names from
#     there: they must pass in the amd64 job, and the arm64 job names each skip.
#   - only those three helpers use the arm64 skip.
#   - no other test starts a Chrome past them. A test that opens a session on a
#     browser manager itself (OPENS_SESSION below) starts one too, unless one of
#     these comes first (NO_OWN_CHROME below): a shared helper, the gateway's own
#     skip, a CDPURL, which names a browser that is already there, or a program
#     path that doesn't exist. A helper that does one of them counts for the
#     tests that call it.
# Not seen from the text: a browser that starts behind a tool call, a WebSocket
# message or the Office renderer. The arm64 job finds those: it runs every
# package without a Chrome, so a test that needs one fails there by name.
#
# This is deliberately a narrow, grep/python-based structural check (matches
# this repo's established pattern — see check-no-handwritten-wire-types.sh),
# not a full Go parse: it tracks brace depth per top-level function, which is
# sufficient for this package's actual code shape.
#
# F15 fix: brace-depth tracking is done on a STRING/COMMENT-STRIPPED copy of
# each file's source, not the raw text. The original version counted `{`/`}`
# characters anywhere on a line, including inside string literals, rune
# literals, and comments — so a line like `closing := "}"` (one unmatched
# `}` inside a Go string) desynced the running depth counter. Depending on
# which way it desynced, that either truncated the current function's body
# early (silently dropping a later still-in-body marker/gate check) or, more
# dangerously, swallowed one or more SUBSEQUENT test functions' entire bodies
# into the current one — merging a later function's own skipIfNoBrowser(t)
# call into an earlier, ungated function's recorded body and making the
# whole file appear correctly gated (exit 0) when it was not. A minimal
# character-level lexer (stripToCode() below) blanks out the contents of
# `"..."`, `` `...` ``, `'...'`, `//...` and `/*...*/` spans — including
# escape sequences inside interpreted strings/runes and multi-line raw
# strings/block comments — before any brace counting happens, so a brace
# inside any of those spans can never move the depth counter. If a file
# can't be fully tokenized (an unterminated string/comment at EOF) or a
# function's braces never balance back to zero before EOF, the script now
# fails LOUDLY (exit 2, distinct from a real finding) instead of silently
# treating a partial/incorrect scan as "OK".
#
# Exit code: 0 if everything above holds, 1 if anything does not, 2 if the
# checker itself could not parse the source (never a silent pass).
#
# Usage:
#   bash scripts/check-browser-tests-gated.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="${REPO_ROOT:-$(cd "${SCRIPT_DIR}/.." && pwd)}"

BROWSER_DIR="${REPO_ROOT}/pkg/tools/browser"

for needed in "$BROWSER_DIR" "${REPO_ROOT}/pkg/agent" "${REPO_ROOT}/tests/browserpages" \
  "${REPO_ROOT}/scripts/chrome-tests-outside-browser.txt"; do
  if [[ ! -e "$needed" ]]; then
    echo "check-browser-tests-gated: ERROR — not found: $needed" >&2
    exit 2
  fi
done

set +e   # $(...) under `set -e` aborts before $? is readable — a crashed
         # sub-pass would exit non-zero with ZERO output, indistinguishable
         # from a real finding.
FINDINGS=$(python3 - "$REPO_ROOT" <<'PYEOF'
import glob
import os
import re
import sys

repo_root = sys.argv[1]
browser_dir = os.path.join(repo_root, 'pkg/tools/browser')

FUNC_START = re.compile(r'^func (?:\([^)]*\) )?(\w+)[\[(]')
REAL_CHROME_MARKERS = (
    'newCoordinatorTestConfig(',
    'resolveTestBinary(',
    'resolveTestBinaryHeadlessShell(',
    'requireBrowserOrFail(',
)
CHROME = re.compile(
    r'\b(' + '|'.join(m.rstrip('(') for m in REAL_CHROME_MARKERS) + r')\('
    r'|(TrustPathChrome):\s*true\b'
)
GATE = re.compile(r'\b(?:skipIfNoBrowser|skipBrowserInCI)\(')
OWN_SWITCH = re.compile(
    r'os\.Getenv\("OMNIPUS_(?:BROWSER_E2E|BROWSER_TEST_MEASURE|WEBRTC_REPRO|AUDIO_CAPTURE_EXPERIMENT)"\)'
)
NAME = re.compile(r'\b[A-Za-z_]\w*\b')
# Tests that match the rule and still start no Chrome.
EXEMPT = {
    'TestRequireBrowserOrFail_DeclaredChrome': 'tests requireBrowserOrFail itself, against stand-in programs',
    'TestExecute_OpenTab_SSRFBlockedURL_NoTabConsumed': 'the address is refused before a browser starts',
}

# The other packages with real-Chrome tests: files to read, shared helper.
OUTSIDE = {
    'pkg/agent': ('*_test.go', 'parityS022ChromePath'),
    'pkg/gateway': ('*_test.go', 'heldWireChrome'),
    'tests/browserpages': ('*.go', 'RequireChrome'),
}
OUTSIDE_LIST = 'scripts/chrome-tests-outside-browser.txt'
ARM64_SKIP = re.compile(r'\bSkipIfLinuxArm64HasNoChrome\(')
STARTS_CHROME = re.compile(r'\b(EnsureChromium|NewExecAllocator|browserpages\.(?:RequireChrome|WithChrome))\(')

OPENS_SESSION = re.compile(r'\.(Session|SessionContext|AttachContext|OpenTab|OpenTabContext|OpenTurnTab|WarmUp)\(|\.Live\(\)\.(Attach)\(')
NO_OWN_CHROME = re.compile(
    r'\b(?:' + '|'.join([*(helper for _, helper in OUTSIDE.values()), 'browserWSSkipIfNoBrowser', 'offSwitchTestExecPath']) + r')\('
    r'|\bCDPURL(?:(?:\s*=(?!=)|:)\s*(?!"")\S|\s*!=\s*"")'
)

class ParseError(Exception):
    """Raised when a .go file cannot be tokenized cleanly, or a function's
    braces never balance — the two "silently miscount" failure modes F15
    closes. Callers must treat this as a checker failure (exit 2), never as
    an implicit pass."""


PLAIN = {state: re.compile(f'[^{ends}]+') for state, ends in {
    'code': '/"`\'', 'line_comment': '\n', 'block_comment': '*',
    'string': '\\\\"', 'raw_string': '`', 'rune': "\\\\'"}.items()}
NOT_NEWLINE = re.compile(r'[^\n]')


def strip_to_code(text):
    """Return a copy of `text`, same length and same newline positions, with
    the contents of string literals ("...", `...`, '...'), line comments
    (//...), and block comments (/*...*/) replaced by spaces. Braces inside
    any of those spans are therefore invisible to the brace-depth counter
    that runs on the returned text, which is the whole point: a Go source
    string containing a literal '{' or '}' (e.g. `closing := "}"`) must never
    perturb function-body boundary detection.

    Raises ParseError if the file ends while still inside a string/comment
    span (a malformed or truncated file) — the caller must not silently
    brace-count a file this function could not fully tokenize.
    """
    out = []
    i = 0
    n = len(text)
    state = 'code'  # code | line_comment | block_comment | string | raw_string | rune

    while i < n:
        # Whole stretches without a character that could change the state.
        plain = PLAIN[state].match(text, i)
        if plain:
            out.append(plain[0] if state == 'code' else NOT_NEWLINE.sub(' ', plain[0]))
            i = plain.end()
            continue
        c = text[i]

        if state == 'code':
            if c == '/' and i + 1 < n and text[i + 1] == '/':
                state = 'line_comment'
                out.append('  ')
                i += 2
                continue
            if c == '/' and i + 1 < n and text[i + 1] == '*':
                state = 'block_comment'
                out.append('  ')
                i += 2
                continue
            if c == '"':
                state = 'string'
                out.append(' ')
                i += 1
                continue
            if c == '`':
                state = 'raw_string'
                out.append(' ')
                i += 1
                continue
            if c == "'":
                state = 'rune'
                out.append(' ')
                i += 1
                continue
            out.append(c)
            i += 1
            continue

        if state == 'line_comment':
            if c == '\n':
                state = 'code'
                out.append('\n')
            else:
                out.append(' ')
            i += 1
            continue

        if state == 'block_comment':
            if c == '*' and i + 1 < n and text[i + 1] == '/':
                state = 'code'
                out.append('  ')
                i += 2
                continue
            out.append('\n' if c == '\n' else ' ')
            i += 1
            continue

        if state == 'string':
            if c == '\\' and i + 1 < n:
                # Escape sequence (incl. \" and \\) — consume both chars as
                # non-code so an escaped quote can never end the string early.
                out.append('  ')
                i += 2
                continue
            if c == '"':
                state = 'code'
                out.append(' ')
                i += 1
                continue
            out.append('\n' if c == '\n' else ' ')
            i += 1
            continue

        if state == 'raw_string':
            # Raw strings have no escapes; only a backtick closes them, and
            # they may legitimately span multiple lines.
            if c == '`':
                state = 'code'
                out.append(' ')
                i += 1
                continue
            out.append('\n' if c == '\n' else ' ')
            i += 1
            continue

        if state == 'rune':
            if c == '\\' and i + 1 < n:
                out.append('  ')
                i += 2
                continue
            if c == "'":
                state = 'code'
                out.append(' ')
                i += 1
                continue
            out.append('\n' if c == '\n' else ' ')
            i += 1
            continue

    if state != 'code':
        raise ParseError(
            f"file ends while still inside a {state.replace('_', ' ')} "
            "(unterminated string/comment) — cannot reliably brace-count"
        )

    return ''.join(out)


findings = []
parse_errors = []


def scan(directory, pattern, chrome):
    """The top-level functions of one package (not of its subpackages) with
    their gates, the places where they reach a Chrome, and the names they use."""
    functions = []
    for fpath in sorted(glob.glob(os.path.join(directory, pattern))):
        fname = os.path.basename(fpath)
        with open(fpath, 'r', encoding='utf-8', errors='replace') as f:
            raw_text = f.read()

        try:
            code_only_text = strip_to_code(raw_text)
        except ParseError as e:
            parse_errors.append(f"{fname}: {e}")
            continue

        lines = raw_text.splitlines(keepends=True)
        code_lines = code_only_text.splitlines(keepends=True)
        if len(lines) != len(code_lines):
            # Defensive: strip_to_code is contracted to preserve every newline
            # position exactly. A mismatch here means that contract broke —
            # treat it as a checker bug, not a silent pass.
            parse_errors.append(
                f"{fname}: internal error — stripped text has {len(code_lines)} lines, "
                f"source has {len(lines)} lines"
            )
            continue

        i = 0
        while i < len(lines):
            m = FUNC_START.match(lines[i])
            if not m:
                i += 1
                continue

            name = m.group(1)
            start_line = i + 1
            depth = parens = 0
            opened = False
            j = i
            while j < len(lines):
                code = code_lines[j]
                depth += code.count('{') - code.count('}')
                parens += code.count('(') - code.count(')')
                opened = opened or '{' in code
                j += 1
                if opened and depth == 0 and parens == 0:
                    break
            else:
                # Ran off the end of the file with the function body still
                # "open". Either the source is malformed, or (more likely for
                # this narrow a scanner) a brace-counting edge case wasn't
                # accounted for. Either way, silently accepting a truncated body
                # is exactly the failure mode F15 closes — fail loudly instead.
                parse_errors.append(
                    f"{fname}:{start_line}: {name}'s braces never balanced "
                    f"before EOF (ended at depth {depth}) — cannot reliably "
                    "determine this function's body"
                )
                break

            # Gates and calls are read from the stripped text, so a comment that
            # mentions one does not count. strip_to_code keeps every position, so
            # a switch name (a string) is read from the source at the same place.
            raw, code = ''.join(lines[i:j]), ''.join(code_lines[i:j])
            gates = [g.start() for g in GATE.finditer(code)]
            gates += [g.start() for g in OWN_SWITCH.finditer(raw) if code.startswith('os.Getenv(', g.start())]
            head = m.end()
            functions.append({
                'name': name, 'where': f"{fname}:{start_line}",
                'gate': min(gates, default=len(code)),
                'chrome': [(c.start(), next(filter(None, c.groups()), c.group())) for c in chrome.finditer(code) if c.start() >= head],
                'names': [(c.start(), c.group()) for c in NAME.finditer(code) if c.start() >= head],
                'calls': [(c.start(), c.group()) for c in NAME.finditer(code) if c.start() >= head and code.startswith('(', c.end())],
                'opens': [(c.start(), c[1] or c[2]) for c in OPENS_SESSION.finditer(code)],
                # A CDPURL is read from the source: whether it is empty is in the string.
                'no_own_chrome': [c.start() for c in NO_OWN_CHROME.finditer(raw) if c.start() >= head and not code.startswith(' ', c.start())],
            })
            i = j
    return functions


def reach_chrome(functions):
    """name -> what it reaches a Chrome through. A function is open when it
    reaches one, itself or through another open function, before its own gate.
    Repeat until nothing changes."""
    opened_by = {}
    changed = True
    while changed:
        changed = False
        for f in functions:
            if f['name'] in opened_by:
                continue
            via = [c for c in f['chrome'] if c[0] < f['gate']]
            via += [c for c in f['names'] if c[0] < f['gate'] and c[1] != f['name']
                    and c[1] in opened_by and not c[1].startswith('Test')]
            if via:
                opened_by[f['name']] = min(via)[1]
                changed = True
    return opened_by


def starts_own_browser(functions):
    """name -> the call that opens a browser session with nothing from
    NO_OWN_CHROME before it, in the function itself or in one that it calls."""
    local = {f['name'] for f in functions}
    calls = [[c for c in f['calls'] if c[1] in local and c[1] != f['name']] for f in functions]
    provides = set()
    first = {}
    changed = True
    while changed:
        changed = False
        for i, f in enumerate(functions):
            at = min(f['no_own_chrome'] + [c[0] for c in calls[i] if c[1] in provides], default=None)
            if at is not None and first.get(i) != at:
                first[i] = at
                changed = True
                if not f['name'].startswith('Test'):
                    provides.add(f['name'])
    opened_by = {}
    changed = True
    while changed:
        changed = False
        for i, f in enumerate(functions):
            if f['name'] in opened_by:
                continue
            via = [c for c in f['opens'] + [c for c in calls[i] if c[1] in opened_by]
                   if i not in first or c[0] < first[i]]
            if via:
                opened_by[f['name']] = min(via)[1]
                changed = True
    return opened_by


functions = scan(browser_dir, '*_test.go', CHROME)
outside = {package: scan(os.path.join(repo_root, package), pattern, re.compile(r'\b' + helper + r'\(|' + STARTS_CHROME.pattern))
           for package, (pattern, helper) in OUTSIDE.items()}

def stop_on_parse_errors():
    if parse_errors:
        print("PARSE_ERROR", file=sys.stderr)
        for e in parse_errors:
            print(e, file=sys.stderr)
        sys.exit(3)


stop_on_parse_errors()
opened_by = reach_chrome(functions)
for f in functions:
    name = f['name']
    if not name.startswith('Test') or name not in opened_by or name in EXEMPT:
        continue
    chain = [opened_by[name]]
    while chain[-1] in opened_by and opened_by[chain[-1]] not in chain:
        chain.append(opened_by[chain[-1]])
    findings.append(
        f"{f['where']}: {name} calls a real-Chrome-triggering helper "
        f"({' > '.join(chain)}) but no skipIfNoBrowser(t) or skipBrowserInCI(t) comes before it"
    )

in_code = {}
for package, found in outside.items():
    reaching = reach_chrome(found)
    in_code |= {f"{package} {f['name']}": f['where'] for f in found if f['name'].startswith('Test') and f['name'] in reaching}
with open(os.path.join(repo_root, OUTSIDE_LIST), encoding='utf-8') as f:
    in_list = {line.strip() for line in f if line.strip() and not line.startswith('#')}
for test in sorted(in_code.keys() - in_list):
    findings.append(f"{in_code[test]}: {test.split()[1]} needs a real Chrome: add the line \"{test}\" to {OUTSIDE_LIST}")
for test in sorted(in_list - in_code.keys()):
    findings.append(f'{OUTSIDE_LIST}: "{test}" names no test that needs a real Chrome: remove the line')

def uses_the_browser(directory, files):
    imports = opens = False
    for name in files:
        if name.endswith('_test.go'):
            with open(os.path.join(directory, name), encoding='utf-8', errors='replace') as f:
                text = f.read()
            imports = imports or '/pkg/tools/browser"' in text
            opens = opens or bool(OPENS_SESSION.search(text))
    return imports and opens


helpers = {helper for _, helper in OUTSIDE.values()}
for package, found in outside.items():
    for f in found:
        if f['name'] not in helpers | {'SkipIfLinuxArm64HasNoChrome'} and any(n == 'SkipIfLinuxArm64HasNoChrome' for _, n in f['names']):
            findings.append(f"{f['where']}: {f['name']} uses the linux/arm64 skip itself; only {' and '.join(sorted(helpers))} may, after their search")
for top in ('pkg', 'cmd', 'tests'):
    for directory, _, files in os.walk(os.path.join(repo_root, top)):
        package = os.path.relpath(directory, repo_root)
        if package != 'pkg/tools/browser' and uses_the_browser(directory, files):
            found = outside.get(package) or scan(directory, '*_test.go', STARTS_CHROME)
            stop_on_parse_errors()
            helper = OUTSIDE[package][1] if package in OUTSIDE else 'browserWSSkipIfNoBrowser'
            own = starts_own_browser(found)
            findings += [f"{package}/{f['where']}: {f['name']} starts a browser itself ({own[f['name']]}): call {helper}(t) before, or give it a CDPURL"
                         for f in found if f['name'].startswith('Test') and f['name'] in own]
        for name in sorted(files):
            if package == 'pkg/tools/browser' or package in OUTSIDE or not name.endswith('_test.go'):
                continue
            with open(os.path.join(directory, name), encoding='utf-8', errors='replace') as f:
                text = f.read()
            for bad in sorted({m.group().rstrip('(') for m in (*STARTS_CHROME.finditer(text), *ARM64_SKIP.finditer(text))}):
                findings.append(f"{package}/{name}: {bad}: a package with real-Chrome tests needs an entry in OUTSIDE of this guard")

for f in findings:
    print(f)
PYEOF
)
PY_EXIT=$?
set -e
if [[ $PY_EXIT -eq 3 ]]; then
  echo "check-browser-tests-gated: ERROR — could not reliably parse one or more test files (this is NOT a lint finding; fix the source or the scanner):" >&2
  echo "" >&2
  exit 2
fi
if [[ $PY_EXIT -ne 0 ]]; then
  echo "check-browser-tests-gated: ERROR — Python sub-pass exited ${PY_EXIT} (the checker itself failed; this is NOT a lint finding)" >&2
  exit 2
fi

if [[ -z "$FINDINGS" ]]; then
  echo "check-browser-tests-gated: OK (every real-Chrome test is gated, or named in scripts/chrome-tests-outside-browser.txt)"
  exit 0
fi

echo "check-browser-tests-gated: FAIL — real-Chrome test(s) not in order:"
echo ""
echo "$FINDINGS" | sed 's/^/  /'
echo ""
echo "Fix in pkg/tools/browser: add skipIfNoBrowser(t) as the first line of the test, or skipBrowserInCI(t) as the"
echo "first line of the helper that opens the browser. Both are in pkg/tools/browser/browser_e2e_test.go."
exit 1
