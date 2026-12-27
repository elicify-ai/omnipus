#!/usr/bin/env bash
# check-browser-tests-gated.test.sh
#
# Self-test for check-browser-tests-gated.sh (F15 regression guard).
#
# Creates temporary fixture Go files under a scratch dir laid out as
# <tmp>/pkg/tools/browser/*.go and runs the lint script against them via the
# REPO_ROOT env override (same pattern as check-no-handwritten-wire-types.
# test.sh). Covers:
#
#   1. A test containing a string literal with an unbalanced '{' (one MORE
#      open than close, e.g. `opener := "{"`) immediately followed by a
#      SECOND, genuinely ungated real-Chrome test — CAUGHT, with the finding
#      attributed to the RIGHT function. Before the F15 fix, the raw brace
#      count from the string desynced the depth counter so it never returned
#      to zero at the first function's real closing brace; the scanner kept
#      absorbing lines (including the second function's own `func Test...`
#      line and its later, unrelated skipIfNoBrowser(t) call) into the FIRST
#      function's body. That merged the second function's gate call into the
#      first function's recorded body, so `has_gate` came back true for a
#      function that never actually called it — the exact "guard silently
#      always passes" failure class this project treats as a defect in its
#      own right. This fixture reproduces that shape.
#   2. A properly gated real-Chrome test with a string literal containing a
#      brace — NOT caught (the brace-in-string must not desync a WELL-formed,
#      correctly gated function into a false positive either).
#   3. A real-Chrome test with no gate at all, no strings involved — CAUGHT
#      (baseline non-regression: the original #615 case still works).
#   4. A file with an unterminated string literal (malformed source) — the
#      script fails LOUDLY (exit 2), not silently (exit 0).
#   5. A helper that opens a browser without a gate — CAUGHT for the test two
#      calls away, also through a method; the same helper with
#      skipBrowserInCI(t) is NOT caught, but it is when the gate comes after
#      the browser or stands only in a comment.
#   6. Real-Chrome tests in the other packages: each must be in the list, the
#      list must name no others, and nothing may go round the shared helpers.
#   7. chrome-tests-outside-browser.py: in must-pass mode a failure, a skip, a
#      skipped part or a missing result is red; in may-skip mode a skip counts
#      and is named, and only a missing Chrome on linux/arm64 excuses it.
#
# Exit code: 0 if all assertions pass, 1 if any assertion fails.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LINT_SCRIPT="${SCRIPT_DIR}/check-browser-tests-gated.sh"

PASS=0
FAIL=0
ERRORS=()

TMP_DIR=$(mktemp -d /tmp/browser-tests-gated-lint-test.XXXXXX)
trap 'rm -rf "$TMP_DIR"' EXIT

setup_fixture() {
  local content="$1"
  rm -rf "${TMP_DIR:?}/pkg"
  mkdir -p "${TMP_DIR}/pkg/tools/browser"
  printf '%s\n' "$content" > "${TMP_DIR}/pkg/tools/browser/fixture_test.go"
  outside_fixture
}

# The other two packages in good order: one listed test each, through a fixture.
# $1: more code in pkg/agent, $2: more lines in the list, $3: more code in pkg/other
outside_fixture() {
  rm -rf "${TMP_DIR:?}/pkg/agent" "${TMP_DIR}/pkg/other" "${TMP_DIR}/tests" "${TMP_DIR}/scripts"
  mkdir -p "${TMP_DIR}/pkg/agent" "${TMP_DIR}/pkg/other" "${TMP_DIR}/tests/browserpages" "${TMP_DIR}/scripts"
  cat > "${TMP_DIR}/tests/browserpages/chrome.go" <<'GO'
package browserpages

func SkipIfLinuxArm64HasNoChrome(t *testing.T) { t.Helper() }

func RequireChrome(t *testing.T) string {
	SkipIfLinuxArm64HasNoChrome(t)
	return ""
}
GO
  cat > "${TMP_DIR}/tests/browserpages/pages_test.go" <<'GO'
package browserpages

func TestPages_Browser(t *testing.T) { RequireChrome(t) }
GO
  cat > "${TMP_DIR}/pkg/agent/agent_test.go" <<GO
package agent

func parityS022ChromePath(t *testing.T) string {
	bin, err := browser.EnsureChromium(ctx, dir)
	if err != nil {
		browserpages.SkipIfLinuxArm64HasNoChrome(t)
	}
	return bin
}

func (w *world) mount(t *testing.T) { _ = parityS022ChromePath(t) }

func TestAgent_Browser(t *testing.T) { newWorld(t).mount(t) }

func TestAgent_Plain(t *testing.T) {}

${1:-}
GO
  printf 'package other\n\n%s\n' "${3:-}" > "${TMP_DIR}/pkg/other/other_test.go"
  printf '# names\npkg/agent TestAgent_Browser\ntests/browserpages TestPages_Browser\n%s\n' "${2:-}" \
    > "${TMP_DIR}/scripts/chrome-tests-outside-browser.txt"
}

assert_exit_code() {
  local label="$1" expected="$2" actual="$3"
  if [[ "$actual" -eq "$expected" ]]; then
    echo "  PASS [$label]: exit $actual (expected $expected)"
    PASS=$((PASS + 1))
  else
    echo "  FAIL [$label]: exit $actual (expected $expected)"
    FAIL=$((FAIL + 1))
    ERRORS+=("[$label] expected exit $expected, got $actual")
  fi
}

assert_output_contains() {
  local label="$1" needle="$2" haystack="$3"
  if echo "$haystack" | grep -qF "$needle"; then
    echo "  PASS [$label]: output contains '$needle'"
    PASS=$((PASS + 1))
  else
    echo "  FAIL [$label]: output does NOT contain '$needle'"
    FAIL=$((FAIL + 1))
    ERRORS+=("[$label] expected output to contain '$needle'")
  fi
}

assert_output_not_contains() {
  local label="$1" needle="$2" haystack="$3"
  if echo "$haystack" | grep -qF "$needle"; then
    echo "  FAIL [$label]: output unexpectedly contains '$needle'"
    FAIL=$((FAIL + 1))
    ERRORS+=("[$label] expected output to NOT contain '$needle'")
  else
    echo "  PASS [$label]: output does not contain '$needle'"
    PASS=$((PASS + 1))
  fi
}

echo "=== check-browser-tests-gated self-test (F15) ==="
echo ""

# ─── Test 1: brace-in-string desync hides a later ungated real-Chrome test ─

echo "Test 1: an unbalanced brace inside a string literal must not hide a later ungated test"
setup_fixture '
package browser

import "testing"

func TestBraceInString(t *testing.T) {
	opener := "{"
	cfg := newCoordinatorTestConfig(t)
	_ = cfg
	_ = opener
}

func TestActuallyGated(t *testing.T) {
	skipIfNoBrowser(t)
	_ = 1
}
'
OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
EXIT_CODE=$?
assert_exit_code "brace-in-string-exit" 1 "$EXIT_CODE"
assert_output_contains "brace-in-string-finding" "TestBraceInString" "$OUTPUT"
assert_output_contains "brace-in-string-marker" "newCoordinatorTestConfig" "$OUTPUT"
# The finding must be attributed to the function that ACTUALLY lacks the
# gate, not silently merged away and not misattributed to the second,
# correctly gated function.
assert_output_not_contains "brace-in-string-not-misattributed" "TestActuallyGated calls" "$OUTPUT"

# ─── Test 2: gated test with a brace-bearing string is not a false positive ─

echo ""
echo "Test 2: a correctly gated test whose string happens to contain a brace is NOT flagged"
setup_fixture '
package browser

import "testing"

func TestGatedWithBraceString(t *testing.T) {
	skipIfNoBrowser(t)
	marker := "}"
	cfg := newCoordinatorTestConfig(t)
	_ = cfg
	_ = marker
}
'
OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
EXIT_CODE=$?
assert_exit_code "gated-brace-string-exit" 0 "$EXIT_CODE"
assert_output_not_contains "gated-brace-string-not-flagged" "TestGatedWithBraceString" "$OUTPUT"

# ─── Test 3: baseline — plain ungated real-Chrome test is still caught ─────

echo ""
echo "Test 3: a plain ungated real-Chrome test (no strings involved) is still caught"
setup_fixture '
package browser

import "testing"

func TestPlainUngated(t *testing.T) {
	cfg := resolveTestBinary(t)
	_ = cfg
}
'
OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
EXIT_CODE=$?
assert_exit_code "plain-ungated-exit" 1 "$EXIT_CODE"
assert_output_contains "plain-ungated-finding" "TestPlainUngated" "$OUTPUT"

# ─── Test 4: unterminated string — fail loudly (exit 2), never silently ────

echo ""
echo "Test 4: a file with an unterminated string literal fails loudly (exit 2), not silently (exit 0)"
setup_fixture '
package browser

import "testing"

func TestUnterminatedString(t *testing.T) {
	broken := "never closed
	cfg := newCoordinatorTestConfig(t)
	_ = cfg
	_ = broken
}
'
OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
EXIT_CODE=$?
assert_exit_code "unterminated-string-exit" 2 "$EXIT_CODE"
assert_output_not_contains "unterminated-string-not-silent-ok" "check-browser-tests-gated: OK" "$OUTPUT"

# ─── Test 5: helpers are followed, and need the gate before the browser ────

echo ""
echo "Test 5: a helper that opens a browser needs a gate before it"
# $1: lines before the browser, $2: lines after it, $3: how the test calls the helper
helper_fixture() {
  setup_fixture "
package browser

import \"testing\"

func newKindOfConfig(t *testing.T) BrowserConfig {
	t.Helper()
	$1
	cfg := BrowserConfig{
		TrustPathChrome: true,
	}
	$2
	return cfg
}

func newKindOfRegistry(
	t *testing.T,
	opts map[string]interface{},
) BrowserConfig {
	return newKindOfConfig(t)
}

func (p *pages) open(t *testing.T) { _ = newKindOfRegistry(t, nil) }

func TestBehindHelpers(t *testing.T) {
	$3
}

func TestWithoutBrowser(t *testing.T) {
	_ = 1
}
"
  OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
  EXIT_CODE=$?
}

helper_fixture "" "" "_ = newKindOfRegistry(t, nil)"
assert_exit_code "ungated-helper-exit" 1 "$EXIT_CODE"
assert_output_contains "ungated-helper-finding" "TestBehindHelpers" "$OUTPUT"
assert_output_contains "ungated-helper-named" "newKindOfRegistry > newKindOfConfig > TrustPathChrome" "$OUTPUT"
assert_output_not_contains "ungated-helper-others-free" "TestWithoutBrowser" "$OUTPUT"

helper_fixture "" "" "(&pages{}).open(t)"
assert_exit_code "ungated-helper-method-exit" 1 "$EXIT_CODE"

helper_fixture "skipBrowserInCI(t)" "" "_ = newKindOfRegistry(t, nil)"
assert_exit_code "gated-helper-exit" 0 "$EXIT_CODE"

helper_fixture "" "skipBrowserInCI(t)" "_ = newKindOfRegistry(t, nil)"
assert_exit_code "gate-after-browser-exit" 1 "$EXIT_CODE"

helper_fixture "// skipBrowserInCI(t) is missing" "" "_ = newKindOfRegistry(t, nil)"
assert_exit_code "gate-in-comment-exit" 1 "$EXIT_CODE"

# ─── Test 6: the tests outside pkg/tools/browser ───────────────────────────

echo ""
echo "Test 6: real-Chrome tests in other packages are listed and use the shared helpers"
run_outside() {
  outside_fixture "$@"
  OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
  EXIT_CODE=$?
}

setup_fixture 'package browser'
run_outside
assert_exit_code "outside-in-order-exit" 0 "$EXIT_CODE"

run_outside 'func TestAgent_New(t *testing.T) { (&world{}).mount(t) }'
assert_exit_code "outside-not-listed-exit" 1 "$EXIT_CODE"
assert_output_contains "outside-not-listed-finding" 'TestAgent_New needs a real Chrome: add the line "pkg/agent TestAgent_New"' "$OUTPUT"
assert_output_not_contains "outside-not-listed-others-free" "TestAgent_Plain" "$OUTPUT"

run_outside 'func TestAgent_Direct(t *testing.T) { browser.EnsureChromium(ctx, dir) }'
assert_exit_code "outside-direct-start-exit" 1 "$EXIT_CODE"
assert_output_contains "outside-direct-start-finding" "TestAgent_Direct needs a real Chrome" "$OUTPUT"

run_outside "" "pkg/agent TestAgent_Plain"
assert_exit_code "outside-stale-line-exit" 1 "$EXIT_CODE"
assert_output_contains "outside-stale-line-finding" '"pkg/agent TestAgent_Plain" names no test that needs a real Chrome' "$OUTPUT"

run_outside 'func TestAgent_Skips(t *testing.T) { browserpages.SkipIfLinuxArm64HasNoChrome(t) }'
assert_exit_code "outside-own-skip-exit" 1 "$EXIT_CODE"
assert_output_contains "outside-own-skip-finding" "TestAgent_Skips uses the linux/arm64 skip itself" "$OUTPUT"

run_outside "" "" 'func TestOther(t *testing.T) { browserpages.WithChrome(t, nil) }'
assert_exit_code "outside-other-package-exit" 1 "$EXIT_CODE"
assert_output_contains "outside-other-package-finding" "pkg/other/other_test.go: browserpages.WithChrome" "$OUTPUT"

# A test that starts the browser through its manager, without naming a helper.
USES='import "github.com/elicify-ai/omnipus/pkg/tools/browser"
'
SWITCHED_OFF="$USES"'func TestAgent_SwitchedOff(t *testing.T) {
	cfg.CDPURL = ""
CHROME
	mgr, _ := al.BrowserManagerForAgent(ctx, id, "")
	_, err := mgr.Session(mgr.OperatorSessionID())
}'
LINE="pkg/agent TestAgent_SwitchedOff"
run_outside "${SWITCHED_OFF/CHROME/}"
assert_exit_code "manager-start-exit" 1 "$EXIT_CODE"
assert_output_contains "manager-start-finding" "TestAgent_SwitchedOff starts a browser itself (Session): call parityS022ChromePath(t) before" "$OUTPUT"
run_outside "${SWITCHED_OFF/CHROME/}" "$LINE"
assert_exit_code "manager-start-line-alone-exit" 1 "$EXIT_CODE"
WITH_HELPER="${SWITCHED_OFF/CHROME/	cfg.ExecPath = parityS022ChromePath(t)}"
run_outside "$WITH_HELPER"
assert_exit_code "manager-start-no-line-exit" 1 "$EXIT_CODE"
assert_output_contains "manager-start-no-line-finding" "TestAgent_SwitchedOff needs a real Chrome: add the line \"$LINE\"" "$OUTPUT"
run_outside "$WITH_HELPER" "$LINE"
assert_exit_code "manager-start-in-order-exit" 0 "$EXIT_CODE"

run_outside "${USES}func remote(cfg *config) { cfg.CDPURL = \"ws://127.0.0.1:1/none\" }
func TestAgent_Remote(t *testing.T) { remote(cfg); mgr.Session(id) }"
assert_exit_code "manager-start-remote-exit" 0 "$EXIT_CODE"
run_outside "${USES}func start(m *manager) { m.Session(id) }
func TestAgent_ThroughHelper(t *testing.T) { start(m); cfg.CDPURL = \"ws://127.0.0.1:1/late\" }"
assert_output_contains "manager-start-in-helper-finding" "TestAgent_ThroughHelper starts a browser itself (start)" "$OUTPUT"

run_outside "" "" "${USES}func TestOther(t *testing.T) { mgr.Live().Attach(id) }"
assert_exit_code "manager-start-other-package-exit" 1 "$EXIT_CODE"
assert_output_contains "manager-start-other-package-finding" "pkg/other/other_test.go:4: TestOther starts a browser itself (Attach): call browserWSSkipIfNoBrowser(t) before" "$OUTPUT"
run_outside "" "" "${USES}func TestOther(t *testing.T) { browserWSSkipIfNoBrowser(t); mgr.Live().Attach(id) }"
assert_exit_code "manager-start-other-package-gated-exit" 0 "$EXIT_CODE"
run_outside "" "" "${USES}func TestOther(t *testing.T) { mgr.Session(id); a := \"never closed
}"
assert_exit_code "manager-start-unreadable-exit" 2 "$EXIT_CODE"

outside_fixture
rm "${TMP_DIR}/scripts/chrome-tests-outside-browser.txt"
OUTPUT=$(REPO_ROOT="$TMP_DIR" bash "$LINT_SCRIPT" 2>&1)
EXIT_CODE=$?
assert_exit_code "outside-no-list-exit" 2 "$EXIT_CODE"

# ─── Test 7: the verdict over a test log ───────────────────────────────────

echo ""
echo "Test 7: chrome-tests-outside-browser.py judges every listed test by name"
outside_fixture
cp "${SCRIPT_DIR}/chrome-tests-outside-browser.py" "${TMP_DIR}/scripts/"
AGENT_PASS='=== RUN   TestAgent_Browser
--- PASS: TestAgent_Browser (1.00s)'
PAGES_PASS='=== RUN   TestPages_Browser
--- PASS: TestPages_Browser (1.00s)'
NO_CHROME="$(grep -oE 'no Chrome on linux/arm64: [^"]*' "${SCRIPT_DIR}/../tests/browserpages/chrome.go")"
# $1: label, $2: mode, $3: expected exit, $4: text expected in the output, $5: log
verdict() {
  printf '%s\n' "$5" > "${TMP_DIR}/verdict.log"
  OUTPUT=$(python3 "${TMP_DIR}/scripts/chrome-tests-outside-browser.py" "$2" --log "${TMP_DIR}/verdict.log" 2>&1)
  EXIT_CODE=$?
  assert_exit_code "$1-exit" "$3" "$EXIT_CODE"
  assert_output_contains "$1-says" "$4" "$OUTPUT"
}
skipped_with() {
  printf '=== RUN   TestAgent_Browser\n    chrome.go:1: %s\n--- SKIP: TestAgent_Browser (0.00s)\n%s\n' "$1" "$PAGES_PASS"
}
PART_SKIPPED="=== RUN   TestAgent_Browser
=== RUN   TestAgent_Browser/one
    chrome.go:1: ${NO_CHROME}
--- PASS: TestAgent_Browser (0.00s)
    --- SKIP: TestAgent_Browser/one (0.00s)
${PAGES_PASS}"

verdict "all-pass" must-pass 0 "2 listed, 2 passed, 0 skipped, 0 not in order" "${AGENT_PASS}
${PAGES_PASS}"
verdict "one-missing" must-pass 1 "TestPages_Browser: no result" "$AGENT_PASS"
verdict "one-failed" may-skip 1 "TestAgent_Browser: failed" "--- FAIL: TestAgent_Browser (1.00s)
${PAGES_PASS}"
verdict "skip-on-amd64" must-pass 1 "TestAgent_Browser: skipped, and this job must run it" "$(skipped_with "$NO_CHROME")"
verdict "part-skipped-on-amd64" must-pass 1 "TestAgent_Browser: skipped, and this job must run it" "$PART_SKIPPED"
verdict "skip-on-arm64" may-skip 0 "2 listed, 1 passed, 1 skipped, 0 not in order" "$(skipped_with "$NO_CHROME")"
assert_output_contains "skip-on-arm64-named" "skipped: pkg/agent TestAgent_Browser" "$OUTPUT"
verdict "part-skipped-on-arm64" may-skip 0 "skipped: pkg/agent TestAgent_Browser" "$PART_SKIPPED"
verdict "other-skip-on-arm64" may-skip 1 "skipped for another reason than a missing Chrome" "$(skipped_with "not today")"

# ─── Summary ────────────────────────────────────────────────────────────────

echo ""
echo "─────────────────────────────────────────"
echo "Results: ${PASS} passed, ${FAIL} failed"

if [[ "$FAIL" -gt 0 ]]; then
  echo ""
  echo "Failures:"
  for e in "${ERRORS[@]}"; do
    echo "  - $e"
  done
  exit 1
fi

echo "All assertions passed."
exit 0
