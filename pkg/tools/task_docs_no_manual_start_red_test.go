package tools

// task_docs_no_manual_start_red_test.go — RED test for the P3 "Goal not met"
// alert finding (#2084 hands-on re-run on 15402c5d4;
// omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md, tester
// small finding 1).
//
// SEEN IN HANDS-ON: the P3 hand-back alert still said "No schedule is set
// (manual trigger) — it runs only when someone starts it from the board",
// seconds after the task had auto-started — contradicting what just happened
// and the agent's own corrected answer. The Chief Architect ruling
// (decisions/2026-12-05-ca-2084-task-autopickup.md, 16:20Z) settles the truth:
// auto-pickup is the intended design — an unscheduled task for the agent's own
// workspace lands in Next and the task executor starts it automatically; the
// sentence "the task runs only when someone starts it" is wrong and must be
// corrected everywhere it teaches that model.
//
// WHERE THE ALERT TEXT COMES FROM (checked, not assumed): the alert renders
// "Goal not met — <goal text>" (src/lib/goalOutcome.ts) and the task goal's
// text is the task's prompt (rest_tasks.go::syncTaskGoalRecord falls back to
// Title; the create path mirrors it) — text the creating agent authors. No
// Go/TS template at this head carries the false sentence (searched). The
// product-owned text that still teaches it, and that the agent reads, is the
// user-facing task documentation: docs/tasks.md's trigger table still says
// "No schedule. The task runs when someone starts it" — exactly the model the
// ruling rejects, on a docs page (outside docs/internal/) the create_task
// description fix of 15402c5d4 did not touch. This test pins that page; the
// alert cannot contradict the ruling while its teacher stands.
//
// ORACLES (never the implementation):
//  - The CA ruling: an unscheduled own-workspace task "lands in Next and the
//    task executor starts it automatically"; the manual-trigger documentation
//    must not state that a person must start it, and must state the
//    auto-start truth. "Automatically" is the ruling's own word for what the
//    correction must say; requiring it in the manual-trigger row is the
//    minimal pin of that requirement (the surrounding wording is the fix's).
//  - The hands-on row P3: the alert text must not contain "runs only when
//    someone starts it" — the row's forbidden sentence, whose manual-start
//    claim this doc line is the standing source of.
//
// Unit under test: docs/tasks.md as a repo file, located through
// runtime.Caller so the test is independent of the package's working
// directory. The locator takes the trigger TABLE row (a line starting with
// "|") that carries the manual trigger — not the prose bullet that mentions
// clearing a schedule.
//
// RED on 15402c5d4: the row says "No schedule. The task runs when someone
// starts it" — it matches the forbidden pattern and does not state the
// auto-start truth.
//
// Mutations this suite must die under (deferred to CHECK): rewording the
// sentence to keep the manual-start claim ("starts only when a person starts
// it" — still caught by the pattern family); deleting the row.
//
// KNOWN GAP (stated, not hidden): the alert sentence itself is runtime
// model-authored text; no deterministic test can pin what a model writes. The
// product-owned surfaces that decide what it writes are pinned instead: the
// create_task trigger description (fixed at 15402c5d4, pinned green by
// task_create_no_run_red_test.go) and this doc line (red here). A frontend
// fixture test over the alert would pass trivially — it renders data this
// test cannot predict — so it is deliberately not written.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func repoDoc(t *testing.T, parts ...string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller could not locate this test file")
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.Join(parts...)))
	require.NoError(t, err, "read the repo doc")
	return string(data)
}

func TestTaskDocs_ManualTriggerRow_StatesAutoStart_NotManualStart(t *testing.T) {
	doc := repoDoc(t, "docs", "tasks.md")

	var row string
	for _, line := range strings.Split(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "|") && strings.Contains(trimmed, `"type": "manual"`) {
			row = trimmed
			break
		}
	}
	require.NotEmpty(t, row,
		"docs/tasks.md's agent-scheduling table must carry the manual-trigger row (the doc is the oracle's home, not the implementation)")

	// The forbidden model: that a person must start the task. The pattern
	// family covers the row's exact sentence ("runs when someone starts it"),
	// the hands-on alert's wording ("runs only when someone starts it"), and
	// rewordings ("waits until someone starts it", "starts only when someone
	// starts it").
	assert.NotRegexp(t, `(?i)someone\s+starts?\s+it`, row,
		"the manual-trigger documentation must not say the task waits for a person to start it — "+
			"the CA ruling (2026-12-05-ca-2084-task-autopickup.md): the task executor starts an unscheduled "+
			"own-workspace task automatically; this line is what taught the P3 alert its false sentence: %q", row)

	// The required truth, in the ruling's own word: the task starts by itself.
	assert.Contains(t, row, "automatically",
		"the manual-trigger row must state the auto-start truth (the ruling: the task executor starts it "+
			"automatically) — the row currently teaches the opposite: %q", row)
}
