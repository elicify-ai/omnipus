// Codex driver: argv shape and parsed event streams
// (docs/internal/specs/external-helpers-parity-1969-spec.md, FR-C1, FR-C2).
//
// Resume argv carries exactly one -c sandbox_mode="workspace-write" and never
// a raw --sandbox or -s flag. A first run carries exactly one --sandbox
// workspace-write pair: the long spelling, not -s, and not the resume -c form.
//
// A counted tool item yields one tool call at its started phase and one tool
// result at completion, with the command the capture recorded. The call comes
// before its result. A legacy tool_call id never appears as a tool call or a
// tool result.
//
// When the number of distinct completed counted items reaches the configured
// cap N, the run emits exactly one fatal notice
// "turn cap exceeded: N turns (max N)" immediately after that item's tool
// result. After that notice there is no tool call, no tool result, no answer
// text, and no success end. Below the cap there is no fatal error, the
// tool-call ids and tool-result ids match the transcript exactly, and the run
// ends once, as the last event.
//
// A warning-severity error item produces no public event. The fatal
// model-unsupported error still reaches the chat.
//
// A wrapper tool_call with no command produces no permission request and does
// not count toward the turn limit. A tool_call that carries a command still
// produces one permission request naming that command.
//
// An error event followed by turn.failed reaches the chat as exactly one fatal
// error carrying that message. A run already ended by the turn limit, followed
// by turn.failed, yields only the limit message.
//
// Sandbox spellings these tests cover: "--sandbox <value>", "-s <value>", and
// the resume form (-c, sandbox_mode="<value>").

package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// codexResumeTestThreadID is a synthetic resume token for argv building.
// It is not a recorded thread id.
const codexResumeTestThreadID = "00000000-0000-7000-8000-000000000102"

// codexTestBadmodelWarningFragment / codexTestBadmodelFatalFragment pin the two
// distinct messages in testdata/codex-0.179.0/badmodel.stdout.ndjson: the
// dropped warning-severity error ITEM and the fatal model-unsupported error.
const codexTestBadmodelWarningFragment = "Defaulting to fallback metadata"
const codexTestBadmodelFatalFragment = "not supported when using Codex with a ChatGPT account"

// codexTestTurnCapFragment is the message fragment every cap notice carries,
// of any shape; the TYPED notice additionally matches codexTestTurnCapPattern.
const codexTestTurnCapFragment = "turn cap"

// codexTestTurnCapPattern matches the turn-cap message the CLI failure
// classifier reads: start-anchored "turn cap exceeded: <n> turns (max <N>)".
// Group 1 is the counted number and group 2 is the configured cap. A bare
// "turn cap" fragment is not that message.
var codexTestTurnCapPattern = regexp.MustCompile(`^turn cap exceeded: (\d+) turns \(max (\d+)\)`)

// codexTestCountedItemTypes lists the FR-C1/FR-C2 counted item types in the
// order they are checked in the capture.
var codexTestCountedItemTypes = []string{"command_execution", "file_change", "mcp_tool_call"}

// codexTestIsCountedItemType reports whether an item type is in the FR-C1/FR-C2
// counted basis.
func codexTestIsCountedItemType(t string) bool {
	for _, want := range codexTestCountedItemTypes {
		if t == want {
			return true
		}
	}
	return false
}

// codexTestReadFixture reads a recorded capture from testdata/codex-0.179.0.
func codexTestReadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "codex-0.179.0", name))
	if err != nil {
		t.Fatalf("read capture fixture %s: %v", name, err)
	}
	return data
}

// codexTestArgvHasToken reports whether argv carries the exact token.
func codexTestArgvHasToken(argv []string, tok string) bool {
	for _, a := range argv {
		if a == tok {
			return true
		}
	}
	return false
}

// codexTestRawSandboxFlagCount counts raw sandbox flag spellings in argv — the
// exact tokens "--sandbox" and "-s" (element equality, not substring). A
// dangling flag token (no value after it) still counts.
func codexTestRawSandboxFlagCount(argv []string) int {
	n := 0
	for _, a := range argv {
		if a == "--sandbox" || a == "-s" {
			n++
		}
	}
	return n
}

// codexTestFlagSandboxValues returns the values of raw "--sandbox <value>" /
// "-s <value>" pairs, in argv order. Element-exact: the flag token must equal
// "--sandbox" or "-s" and the next token is its value.
func codexTestFlagSandboxValues(argv []string) []string {
	var vals []string
	for i := 0; i < len(argv); i++ {
		if argv[i] != "--sandbox" && argv[i] != "-s" {
			continue
		}
		if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
			vals = append(vals, argv[i+1])
			i++
		}
	}
	return vals
}

// codexTestIsSandboxConfigToken reports whether tok is the resume config
// form sandbox_mode="<value>" (exact shape: quoted value, no extra text).
func codexTestIsSandboxConfigToken(tok string) bool {
	return strings.HasPrefix(tok, `sandbox_mode="`) && strings.HasSuffix(tok, `"`)
}

// codexTestConfigSandboxValues returns the sandbox values carried as the
// resume config form: an exact ("-c", `sandbox_mode="<value>"`) adjacent pair.
func codexTestConfigSandboxValues(argv []string) []string {
	var vals []string
	for i := 0; i < len(argv); i++ {
		if argv[i] != "-c" {
			continue
		}
		if i+1 < len(argv) && codexTestIsSandboxConfigToken(argv[i+1]) {
			inner := argv[i+1][len(`sandbox_mode="`):]
			vals = append(vals, inner[:len(inner)-1])
			i++
		}
	}
	return vals
}

// codexTestToolResultIDs returns ALL ToolResult CallIDs in stream order,
// without filtering (the exact-transcript comparisons build on this).
func codexTestToolResultIDs(events []RunEvent) []string {
	var ids []string
	for _, ev := range events {
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil {
			ids = append(ids, ev.ToolResult.CallID)
		}
	}
	return ids
}

// codexTestRawToolCallIDs returns every tool-call id in stream order, with
// nothing filtered out, so an exact comparison sees every id.
func codexTestRawToolCallIDs(events []RunEvent) []string {
	var ids []string
	for _, ev := range events {
		if ev.Kind == EventKindToolCall && ev.ToolCall != nil {
			ids = append(ids, ev.ToolCall.CallID)
		}
	}
	return ids
}

// codexTestRequireNoLegacyToolEvents: a recorded tool_call item id must not
// appear as a tool-call or tool-result event. Those items surface as a
// permission request. The id set is a ban, not a filter: every tool-call and
// tool-result id list is compared exactly, and a result without a call is
// not hidden.
func codexTestRequireNoLegacyToolEvents(t *testing.T, events []RunEvent, allowance map[string]bool) {
	t.Helper()
	for i, ev := range events {
		if ev.Kind == EventKindToolCall && ev.ToolCall != nil && allowance[ev.ToolCall.CallID] {
			t.Fatalf(
				"a legacy tool_call id (%q) surfaced as a ToolCall at event %d — FR-C1 does not map legacy tool_call items into tool events, so this must be rejected, not exempted",
				ev.ToolCall.CallID, i)
		}
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil && allowance[ev.ToolResult.CallID] {
			t.Fatalf(
				"a legacy tool_call id (%q) surfaced as a ToolResult at event %d (an orphan result is never silently hidden) — the exact transcript lists must see it and reject it",
				ev.ToolResult.CallID, i)
		}
	}
}

// codexTestFixtureToolCallAllowance derives, from the recorded capture bytes,
// the set of legacy tool_call item ids. Those ids must not appear on a
// tool-call or tool-result event (they surface as a permission request).
// The set is a ban, not a filter. Bytes with no such lines derive an empty
// set, and every tool-call and tool-result id list is compared exactly.
func codexTestFixtureToolCallAllowance(t *testing.T, data []byte) map[string]bool {
	t.Helper()
	allowance := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if ev.Item != nil && ev.Item.Type == "tool_call" && ev.Item.ID != "" {
			allowance[ev.Item.ID] = true
		}
	}
	return allowance
}

// codexTestToolCallCount counts ToolCall events for one item id.
func codexTestToolCallCount(events []RunEvent, id string) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == EventKindToolCall && ev.ToolCall != nil && ev.ToolCall.CallID == id {
			n++
		}
	}
	return n
}

// codexTestToolResultCount counts ToolResult events for one item id.
func codexTestToolResultCount(events []RunEvent, id string) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == id {
			n++
		}
	}
	return n
}

// codexTestHasEnd reports whether the event list carries a successful End.
func codexTestHasEnd(events []RunEvent) bool {
	for _, ev := range events {
		if ev.Kind == EventKindEnd {
			return true
		}
	}
	return false
}

// codexTestFirstIndexOfToolResult returns the index of the first ToolResult
// for id, or -1.
func codexTestFirstIndexOfToolResult(events []RunEvent, id string) int {
	for i, ev := range events {
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == id {
			return i
		}
	}
	return -1
}

// codexTestFirstIndexOfToolCall returns the index of the first ToolCall for
// id, or -1.
func codexTestFirstIndexOfToolCall(events []RunEvent, id string) int {
	for i, ev := range events {
		if ev.Kind == EventKindToolCall && ev.ToolCall != nil && ev.ToolCall.CallID == id {
			return i
		}
	}
	return -1
}

// codexTestCollectedOutputTexts returns all Output event texts in stream order.
func codexTestCollectedOutputTexts(events []RunEvent) []string {
	var texts []string
	for _, ev := range events {
		if ev.Kind == EventKindOutput && ev.Output != nil {
			texts = append(texts, ev.Output.Text)
		}
	}
	return texts
}

// codexTestCountTypedCapNotices counts fatal error events whose message
// matches ^turn cap exceeded: <n> turns (max <N>).
func codexTestCountTypedCapNotices(events []RunEvent) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal &&
			codexTestTurnCapPattern.MatchString(ev.Err.Message) {
			n++
		}
	}
	return n
}

// codexTestExactIDList fails the test unless got equals want element by element
// (length and order). what is the label included in the failure message.
func codexTestExactIDList(t *testing.T, got, want []string, what string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want exactly %v", what, got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("%s = %v, want exactly %v", what, got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// Shared assertions. The tests below call these.
// ---------------------------------------------------------------------------

// codexTestRequireStartedPhaseToolCall: in events parsed from the capture
// prefix that ends at the started phase, the tool call must already exist
// and no result may exist yet.
func codexTestRequireStartedPhaseToolCall(t *testing.T, events []RunEvent, id string) {
	t.Helper()
	if calls := codexTestToolCallCount(events, id); calls != 1 {
		t.Fatalf(
			"the started phase of the capture must already yield exactly one ToolCall for item %q (live tool activity), got %d; prefix events=%+v",
			id, calls, events)
	}
	if results := codexTestToolResultCount(events, id); results != 0 {
		t.Fatalf(
			"no ToolResult may exist before the item completes, got %d for item %q",
			results, id)
	}
}

// codexTestRequireCompletedToolPayload: at completion the item yields exactly
// one correlated tool result after its tool call, and the payload fields the
// capture carries: the display name derived from the captured command and the
// captured command inside ToolInput. An empty payload, or delivery only at
// completion, fails this.
func codexTestRequireCompletedToolPayload(t *testing.T, events []RunEvent, id, wantToolName, wantCommand string) {
	t.Helper()
	calls := codexTestToolCallCount(events, id)
	results := codexTestToolResultCount(events, id)
	if calls != 1 || results != 1 {
		t.Fatalf(
			"item %q must yield exactly one ToolCall and one ToolResult, got %d/%d",
			id, calls, results)
	}
	callIdx, resIdx := -1, -1
	var callEv RunEvent
	for i, ev := range events {
		if ev.Kind == EventKindToolCall && ev.ToolCall != nil && ev.ToolCall.CallID == id && callIdx == -1 {
			callIdx, callEv = i, ev
		}
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == id && resIdx == -1 {
			resIdx = i
		}
	}
	if callIdx > resIdx {
		t.Fatalf("ToolCall (index %d) must precede its ToolResult (index %d)", callIdx, resIdx)
	}
	if callEv.ToolCall.ToolName != wantToolName {
		t.Errorf(
			"the display name must be derived from the captured command (want %q), got %q",
			wantToolName, callEv.ToolCall.ToolName)
	}
	var gotInput struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(callEv.ToolCall.ToolInput, &gotInput); err != nil {
		t.Errorf("ToolInput must be JSON carrying the command, got unmarshal error %v (%q)",
			err, string(callEv.ToolCall.ToolInput))
	} else if gotInput.Command != wantCommand {
		t.Errorf(
			"ToolInput must carry the captured command verbatim, got %q want %q",
			gotInput.Command, wantCommand)
	}
	var resEv *ToolResultEvent
	for _, ev := range events {
		if ev.Kind == EventKindToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == id {
			resEv = ev.ToolResult
			break
		}
	}
	if resEv.IsError {
		t.Errorf("the recorded item completed with exit_code 0; its ToolResult must not report IsError")
	}
}

// codexTestRequireNoPublicEventCarries: no public event of any kind may carry
// the given wording (output, tool call, tool result, permission request, diff,
// or error). A warning item turned into visible tool activity fails this.
func codexTestRequireNoPublicEventCarries(t *testing.T, events []RunEvent, fragment string) {
	t.Helper()
	for i, ev := range events {
		var surfaces []string
		if ev.Output != nil {
			surfaces = append(surfaces, "output text: "+ev.Output.Text)
		}
		if ev.Err != nil {
			surfaces = append(surfaces, "error message: "+ev.Err.Message)
		}
		if ev.ToolCall != nil {
			surfaces = append(surfaces,
				"tool call name: "+ev.ToolCall.ToolName,
				"tool call input: "+string(ev.ToolCall.ToolInput))
		}
		if ev.ToolResult != nil {
			surfaces = append(surfaces,
				"tool result name: "+ev.ToolResult.ToolName,
				"tool result output: "+string(ev.ToolResult.Output))
		}
		if ev.PermissionRequest != nil {
			surfaces = append(surfaces,
				"permission request tool: "+ev.PermissionRequest.ToolName,
				"permission request description: "+ev.PermissionRequest.Description,
				"permission request input: "+string(ev.PermissionRequest.RawInput))
		}
		if ev.Diff != nil {
			surfaces = append(surfaces, "diff path: "+ev.Diff.Path, "diff body: "+ev.Diff.Diff)
		}
		for _, s := range surfaces {
			if strings.Contains(s, fragment) {
				t.Fatalf(
					"public event %d (Kind=%s) carries the dropped warning item's wording via %q — the item must produce no user-visible content of any kind",
					i, ev.Kind, s)
			}
		}
	}
}

// codexTestRequireTypedCapNoticeStrict: exactly one fatal notice whose message
// matches "turn cap exceeded: <n> turns (max <N>)" with both numbers equal to
// the configured cap, fired immediately after the Nth counted item's tool
// result. The tool-call ids and tool-result ids before the notice match the
// expected lists in order, and each call precedes its result. The legacy-id
// set bans tool events; it does not filter the lists. No tool call, tool
// result, or answer text appears after the notice. A further counted item is
// not processed. The run has no success end. A bare "turn cap" fragment does
// not match.
func codexTestRequireTypedCapNoticeStrict(t *testing.T, events []RunEvent, capN int, allowance map[string]bool, wantCallsBefore []string, wantAfterID string, wantResultsBefore, forbidden []string) {
	t.Helper()
	if notices := codexTestCountTypedCapNotices(events); notices != 1 {
		t.Fatalf(
			"cap %d must fire exactly one typed turn-limit notice matching ^turn cap exceeded: <n> turns (max <N>) when the unique completed-item count reaches N (a bare %q fragment is not the protocol), got %d; events=%+v",
			capN, codexTestTurnCapFragment, notices, events)
	}
	idx := -1
	for i, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal &&
			codexTestTurnCapPattern.MatchString(ev.Err.Message) {
			idx = i
			break
		}
	}
	if idx <= 0 {
		t.Fatalf("notice at index %d cannot follow its ToolResult; events=%+v", idx, events)
	}
	prev := events[idx-1]
	if prev.Kind != EventKindToolResult || prev.ToolResult == nil || prev.ToolResult.CallID != wantAfterID {
		t.Fatalf(
			"the notice must fire immediately after the ToolResult of counted item %q, got preceding event Kind=%s ToolResult=%+v; events=%+v",
			wantAfterID, prev.Kind, prev.ToolResult, events)
	}

	// Counted items pass through as call/result pairs before the notice:
	// exact ordered tool-call ids. The legacy-id set bans tool events; it
	// never filters the lists.
	gotCallsBefore := codexTestRawToolCallIDs(events[:idx])
	codexTestExactIDList(t, gotCallsBefore, wantCallsBefore,
		"ToolCall ids before the notice")
	// Each counted id's call precedes its result.
	before := events[:idx]
	for _, id := range wantCallsBefore {
		callIdx := codexTestFirstIndexOfToolCall(before, id)
		resIdx := codexTestFirstIndexOfToolResult(before, id)
		if callIdx == -1 || resIdx == -1 || callIdx > resIdx {
			t.Fatalf(
				"counted item %q must yield its ToolCall before its ToolResult before the notice (call index %d, result index %d)",
				id, callIdx, resIdx)
		}
	}
	// Exact ordered tool-result ids before the notice. An orphan legacy-id
	// result is seen and rejected, never hidden.
	gotBefore := codexTestToolResultIDs(before)
	codexTestExactIDList(t, gotBefore, wantResultsBefore,
		"ToolResults before the notice")
	codexTestRequireNoLegacyToolEvents(t, before, allowance)

	// The turn ends at the notice: no tool call, no tool result, and no
	// answer text after it. Events that are neither tool activity nor answer
	// text are not asserted here.
	for i, ev := range events[idx+1:] {
		if ev.Kind == EventKindToolCall || ev.Kind == EventKindToolResult {
			t.Fatalf(
				"tool activity (Kind=%s) appears AFTER the fatal cap notice — the turn ends at the notice; FR-C2: no further counted item is processed, C=N+1 is unreachable",
				ev.Kind)
		}
		if ev.Kind == EventKindOutput {
			text := ""
			if ev.Output != nil {
				text = ev.Output.Text
			}
			t.Fatalf(
				"user-visible answer text appears AFTER the fatal cap notice (event %d: %q) — after the limit-reached message no further answer text may appear; FR-C2: the run terminates with the notice",
				idx+1+i, text)
		}
	}
	// The Nth counted item triggers the notice and the run never processes
	// a further counted item.
	for _, fid := range forbidden {
		if codexTestFirstIndexOfToolResult(events, fid) != -1 {
			t.Fatalf(
				"counted item %q yielded a ToolResult although the cap (%d) already fired — C=N+1 must be unreachable",
				fid, capN)
		}
	}
	if codexTestHasEnd(events) {
		t.Fatalf("the terminated run must not carry a success End; events=%+v", events)
	}
	m := codexTestTurnCapPattern.FindStringSubmatch(events[idx].Err.Message)
	if m == nil {
		t.Fatalf("notice message does not match the classifier contract: %q", events[idx].Err.Message)
	}
	// The number in the limit message is the number actually counted.
	// The cap fires when the unique completed-item count reaches N, so the
	// observed "<n> turns" equals the configured N.
	if gotObserved, err := strconv.Atoi(m[1]); err != nil || gotObserved != capN {
		t.Fatalf(
			"the notice must report the number actually counted (the cap fires when the count reaches N=%d), got observed=%q (message %q)",
			capN, m[1], events[idx].Err.Message)
	}
	if gotMax, err := strconv.Atoi(m[2]); err != nil || gotMax != capN {
		t.Fatalf(
			"the typed notice must carry the CONFIGURED cap in (max <N>), want %d, got %q (message %q)",
			capN, m[2], events[idx].Err.Message)
	}
}

// codexTestRequireNoNoticeTranscript: a below-cap run keeps its whole
// transcript. There is no fatal error (below the cap there is no cap notice
// of any kind). There are zero notices of the "turn cap exceeded" shape.
// The tool-call ids, tool-result ids, and answer texts match the expected
// lists exactly, in order. The legacy-id set bans tool events; it does not
// filter the lists. The run ends exactly once, with that end as the last
// event, and every completed id's tool call comes before its tool result.
// An event list that only keeps the end, that ends early or twice, that
// delivers a result before its call, that drops items or answers, or that
// carries an unexpected extra counted tool pair, fails this.
func codexTestRequireNoNoticeTranscript(t *testing.T, events []RunEvent, allowance map[string]bool, wantCalls, wantResults, wantOutputs []string) {
	t.Helper()
	// A normal below-cap completion carries no fatal error. Below the cap
	// there is no cap notice of any kind, and every notice of the
	// "turn cap exceeded" shape is fatal.
	for i, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal {
			t.Fatalf(
				"a below-cap success run must not carry a fatal error (got %q at event %d) — below the cap there is no cap notice of any kind",
				ev.Err.Message, i)
		}
	}
	// Belt and braces: zero TYPED notices even outside the fatal ban's scope.
	if notices := codexTestCountTypedCapNotices(events); notices != 0 {
		t.Fatalf(
			"this sequence must NOT trip the cap (counted basis: unique completed tool items), got %d notice(s); events=%+v",
			notices, events)
	}
	// The run ends exactly once, and only after the last tool work: one end
	// event, and it is the last event.
	endCount, endIdx := 0, -1
	for i, ev := range events {
		if ev.Kind == EventKindEnd {
			endCount++
			endIdx = i
		}
	}
	if endCount != 1 || endIdx != len(events)-1 {
		t.Fatalf(
			"a normal completion must end exactly ONCE, with a single terminal End after the last tool work (got %d End events, last at index %d of %d); events=%+v",
			endCount, endIdx, len(events), events)
	}
	// The legacy-id set is a ban, not a filter. No tool call or tool result
	// may carry a legacy tool_call id (those items surface as a permission
	// request). A result without a call is not hidden.
	codexTestRequireNoLegacyToolEvents(t, events, allowance)
	// Exact transcripts, with no id filtered out: every id, expected or not,
	// must match exactly.
	gotCalls := codexTestRawToolCallIDs(events)
	codexTestExactIDList(t, gotCalls, wantCalls,
		"ToolCall ids")
	gotResults := codexTestToolResultIDs(events)
	codexTestExactIDList(t, gotResults, wantResults,
		"ToolResult ids")
	// A tool result comes after its call, with the same id, for every
	// completed id in the expected transcript. An id with no expected result
	// is not constrained here.
	for _, id := range wantResults {
		callIdx := codexTestFirstIndexOfToolCall(events, id)
		resIdx := codexTestFirstIndexOfToolResult(events, id)
		if callIdx == -1 || resIdx == -1 || callIdx > resIdx {
			t.Fatalf(
				"ToolCall for %q must come BEFORE its ToolResult (call index %d, result index %d) — a tool result always comes after its call, with the same id",
				id, callIdx, resIdx)
		}
	}
	gotOutputs := codexTestCollectedOutputTexts(events)
	if len(gotOutputs) != len(wantOutputs) {
		t.Fatalf(
			"answer texts = %v, want exactly %v — the run must keep its answer, not drop it",
			gotOutputs, wantOutputs)
	}
	for i, want := range wantOutputs {
		if gotOutputs[i] != want {
			t.Fatalf("answer texts = %v, want exactly %v", gotOutputs, wantOutputs)
		}
	}
}

// codexTestRequireFirstRunCanonicalSandbox: the first-run argv carries
// exactly one sandbox setting, as the canonical long-flag pair
// (--sandbox <value>): no short spelling, and no resume config form.
// The short spelling, a dangling flag, or the resume config form fails this.
func codexTestRequireFirstRunCanonicalSandbox(t *testing.T, argv []string, wantValue string) {
	t.Helper()
	if codexTestArgvHasToken(argv, "-s") {
		t.Errorf(
			"first-run argv carries the short sandbox spelling -s; the single setting must be the canonical long pair; argv=%v",
			argv)
	}
	if cfg := codexTestConfigSandboxValues(argv); len(cfg) != 0 {
		t.Errorf(
			"first-run argv must not use the resume config form; config=%v; argv=%v",
			cfg, argv)
	}
	longCount := 0
	canonicalPair := false
	for i := 0; i < len(argv); i++ {
		if argv[i] != "--sandbox" {
			continue
		}
		longCount++
		if i+1 < len(argv) && argv[i+1] == wantValue {
			canonicalPair = true
		}
	}
	if longCount != 1 || !canonicalPair {
		t.Fatalf(
			"first-run argv must carry exactly one canonical --sandbox %s pair (long sandbox tokens=%d, canonical pair present=%v; a dangling flag fails this too); argv=%v",
			wantValue, longCount, canonicalPair, argv)
	}
}

// codexTestRequireResumeCanonicalSandbox: the resume argv carries no raw
// sandbox flag, either spelling, a dangling flag included (resume rejects
// the flag), and exactly one -c config setting with the wanted value.
func codexTestRequireResumeCanonicalSandbox(t *testing.T, argv []string, wantValue string) {
	t.Helper()
	if rawCount := codexTestRawSandboxFlagCount(argv); rawCount != 0 {
		t.Errorf(
			"resume argv carries %d raw sandbox flag token(s) with values %v (rejected by `exec resume`; a dangling flag fails this too); argv=%v",
			rawCount, codexTestFlagSandboxValues(argv), argv)
	}
	cfg := codexTestConfigSandboxValues(argv)
	if len(cfg) != 1 || cfg[0] != wantValue {
		t.Fatalf(
			"resume argv must carry exactly one -c sandbox_mode=%q setting, got %d (%v); argv=%v",
			wantValue, len(cfg), cfg, argv)
	}
}

// ---------------------------------------------------------------------------
// Resume argv carries exactly one -c sandbox setting with value
// workspace-write, and never a raw sandbox flag.
// ---------------------------------------------------------------------------

func TestCodex_ResumeArgv_CarriesExactlyOneWorkspaceWriteSandboxConfig_NeverSandboxFlag(t *testing.T) {
	cases := []struct {
		name string
		wish []string
	}{
		{"no wish", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewCodexDriver(nil)
			// The driver's own resume builder; no extra arguments from the
			// test side beyond the person's wish itself.
			argv := d.buildArgs(RunOptions{
				Input:          "task",
				MaxTurns:       5,
				CLIArgs:        tc.wish,
				resumeNativeID: codexResumeTestThreadID,
			})
			codexTestRequireResumeCanonicalSandbox(t, argv, "workspace-write")
		})
	}
}

// ---------------------------------------------------------------------------
// The recorded badmodel stream: the warning-severity error item yields no
// public event, and the run still ends as a fatal error that reaches the chat.
// ---------------------------------------------------------------------------

func TestCodex_BadmodelCapture_WarningItemNoUserVisibleContent_FatalErrorReachesChat(t *testing.T) {
	data := codexTestReadFixture(t, "badmodel.stdout.ndjson")
	lines := strings.Split(string(data), "\n")

	// Isolate the warning item: an item.completed whose item type is error.
	warnIdx := -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var head struct {
			Type string `json:"type"`
			Item *struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &head); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if head.Type == "item.completed" && head.Item != nil && head.Item.Type == "error" {
			warnIdx = i
			break
		}
	}
	if warnIdx < 0 {
		t.Fatalf("the capture lost its warning-severity error item — the test would pass vacuously")
	}

	// Parse the prefix that ends at the warning item. Apart from the
	// synthesized end event, no public event may come from that item.
	prefix := ParseCodexStreamJSON([]byte(strings.Join(lines[:warnIdx+1], "\n")), "run-warning-prefix", 10)
	for i, ev := range prefix {
		if ev.Kind != EventKindEnd {
			t.Fatalf(
				"the warning item's prefix produced a public event (index %d, Kind=%s, %+v) — the item must be dropped",
				i, ev.Kind, ev)
		}
	}

	// Full stream through the real parser.
	events := ParseCodexStreamJSON(data, "run-badmodel", 10)

	// No public event carries the warning wording: not output, a tool call,
	// a tool result, a permission request, a diff, or an error.
	codexTestRequireNoPublicEventCarries(t, events, codexTestBadmodelWarningFragment)

	// And the capture yields no Output at all (it contains no agent_message).
	for i, ev := range events {
		if ev.Kind == EventKindOutput {
			t.Errorf(
				"the badmodel capture must not produce user-visible Output events, got one at %d: %q",
				i, ev.Output.Text)
		}
	}

	// The run still ends as a typed fatal error that reaches the chat: the
	// model-unsupported error is delivered as ErrorEvent{Fatal:true} and is
	// the terminal event of the run.
	if len(events) == 0 {
		t.Fatalf("no events parsed from the badmodel capture")
	}
	last := events[len(events)-1]
	if last.Kind != EventKindError || last.Err == nil || !last.Err.Fatal {
		t.Fatalf(
			"the run must end as a typed fatal error event, got Kind=%s Err=%+v; events=%d",
			last.Kind, last.Err, len(events))
	}
	if !strings.Contains(last.Err.Message, codexTestBadmodelFatalFragment) {
		t.Errorf(
			"the fatal error reaching the chat must carry the model-unsupported wording, got %q",
			last.Err.Message)
	}
}

// ---------------------------------------------------------------------------
// The first run carries exactly one sandbox setting, the long --sandbox
// form, with value workspace-write.
// ---------------------------------------------------------------------------

func TestCodexFirstRunArgvUsesOneWorkspaceWriteSandboxSetting(t *testing.T) {
	cases := []struct {
		name      string
		wish      []string
		wantValue string
	}{
		{"no wish", nil, "workspace-write"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewCodexDriver(nil)
			argv := d.buildArgs(RunOptions{Input: "task", MaxTurns: 5, CLIArgs: tc.wish})
			// Exactly one canonical --sandbox <value> pair; no short spelling;
			// no resume config form; a dangling flag fails too.
			codexTestRequireFirstRunCanonicalSandbox(t, argv, tc.wantValue)
		})
	}
}

// ---------------------------------------------------------------------------
// Over tool.stdout.ndjson: the tool call exists at the started phase, and
// completion yields the correlated result with the payload the capture
// carries. A started and completed pair counts as one item.
// ---------------------------------------------------------------------------

func TestCodex_ToolCapture_ItemsYieldOneToolCallAtStartAndOneToolResultAtCompletion(t *testing.T) {
	data := codexTestReadFixture(t, "tool.stdout.ndjson")
	lines := strings.Split(string(data), "\n")

	// Locate the FIRST counted item's started phase in the recorded order.
	startedIdx, startedID := -1, ""
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var head struct {
			Type string `json:"type"`
			Item *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &head); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if head.Type == "item.started" && head.Item != nil && codexTestIsCountedItemType(head.Item.Type) {
			startedIdx, startedID = i, head.Item.ID
			break
		}
	}
	if startedIdx < 0 {
		t.Fatalf(
			"the capture has no counted item's started phase (%v) — the live-start check would pass vacuously",
			codexTestCountedItemTypes)
	}

	// The parser over the capture prefix ending at the started phase must
	// already show the tool call, before any completion exists.
	prefix := ParseCodexStreamJSON([]byte(strings.Join(lines[:startedIdx+1], "\n")), "run-command-prefix", 10)
	codexTestRequireStartedPhaseToolCall(t, prefix, startedID)

	// Capture facts for that item: command and exit code from its completed
	// line (the completed phase is the record of the outcome).
	command := ""
	exitZero := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Command  string `json:"command"`
				ExitCode *int   `json:"exit_code"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if ev.Type == "item.completed" && ev.Item != nil && ev.Item.ID == startedID && codexTestIsCountedItemType(ev.Item.Type) {
			command = ev.Item.Command
			exitZero = ev.Item.ExitCode != nil && *ev.Item.ExitCode == 0
			break
		}
	}
	if command == "" {
		t.Fatalf("no completed phase recorded for started item %q", startedID)
	}

	// Full stream through the real parser: the correlated result and the
	// payload the capture really carries.
	events := ParseCodexStreamJSON(data, "run-command", 10)
	codexTestRequireCompletedToolPayload(t, events, startedID, codexCommandToolName(command), command)

	// Inventory every counted item in the capture: a started+completed pair
	// never counts as two (exactly one call, exactly one result, call first).
	type capItem struct {
		typ string
		id  string
	}
	var items []capItem
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if ev.Type == "item.completed" && ev.Item != nil && codexTestIsCountedItemType(ev.Item.Type) {
			items = append(items, capItem{typ: ev.Item.Type, id: ev.Item.ID})
		}
	}
	if len(items) == 0 {
		t.Fatalf(
			"the capture carries none of %v — the test would pass vacuously",
			codexTestCountedItemTypes)
	}
	for _, it := range items {
		if calls := codexTestToolCallCount(events, it.id); calls != 1 {
			t.Errorf(
				"%s item %q must yield exactly one ToolCall for its started+completed pair, got %d",
				it.typ, it.id, calls)
		}
		if results := codexTestToolResultCount(events, it.id); results != 1 {
			t.Errorf(
				"%s item %q must yield exactly one ToolResult at completion, got %d",
				it.typ, it.id, results)
		}
		callIdx, resIdx := -1, -1
		for i, ev := range events {
			if ev.Kind == EventKindToolCall && ev.ToolCall != nil && ev.ToolCall.CallID == it.id && callIdx == -1 {
				callIdx = i
			}
			if ev.Kind == EventKindToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == it.id && resIdx == -1 {
				resIdx = i
			}
		}
		if callIdx != -1 && resIdx != -1 && callIdx > resIdx {
			t.Errorf(
				"%s item %q: ToolCall (index %d) must precede its ToolResult (index %d)",
				it.typ, it.id, callIdx, resIdx)
		}
	}
	if !exitZero {
		t.Logf("recorded command did not complete with exit_code 0")
	}
}

// ---------------------------------------------------------------------------
// With configured cap N the run ends with the turn-limit notice when the
// unique completed-item count reaches N. At the cap, the tool calls and
// tool results before the notice are the counted items, and no tool
// activity follows the notice. Below the cap the transcript is kept and
// there is no fatal error.
// ---------------------------------------------------------------------------

func TestCodex_Cap_TurnLimitNoticeFiresWhenUniqueCompletedToolItemsReachN(t *testing.T) {
	// Synthetic line builders mirroring the recorded 0.179.0 event shapes.
	completedTool := func(id string) string {
		return fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"command_execution","command":"echo %s","aggregated_output":"","exit_code":0,"status":"completed"}}`, id, id)
	}
	startedTool := func(id string) string {
		return fmt.Sprintf(`{"type":"item.started","item":{"id":%q,"type":"command_execution","command":"echo %s","status":"in_progress"}}`, id, id)
	}
	completedAgentMsg := `{"type":"item.completed","item":{"id":"cap-msg-1","type":"agent_message","text":"done"}}`
	turnStarted := `{"type":"turn.started"}`
	turnCompleted := `{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}`

	join := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n")) }

	// Each counted item appears as a started+completed pair, mirroring a real
	// stream, so pass-through rows can assert their calls too.
	s1, c1 := startedTool("cap-item-1"), completedTool("cap-item-1")
	s2, c2 := startedTool("cap-item-2"), completedTool("cap-item-2")
	s3, c3 := startedTool("cap-item-3"), completedTool("cap-item-3")
	sx1 := startedTool("cap-start-1")
	sx2 := startedTool("cap-start-2")
	multiturn := codexTestReadFixture(t, "multiturn.stdout.ndjson")

	cases := []struct {
		name                    string
		capN                    int
		data                    []byte
		wantNotice              bool     // typed turn-limit notice expected
		wantCallsBefore         []string // exact ToolCall ids before the notice
		wantNoticeAfterID       string   // ToolResult CallID the notice immediately follows ("" when none)
		wantResultsBeforeNotice []string // exact ordered ToolResult CallIDs before the notice
		wantForbiddenResultIDs  []string // ids that must never yield a ToolResult anywhere (C=N+1 unreachable)
		// Below the cap: tool-call ids, tool-result ids, and answer texts, in order.
		wantCalls   []string
		wantResults []string
		wantOutputs []string
	}{
		{
			name: "zero items never trips the cap (N=1)",
			capN: 1, data: join(turnStarted, completedAgentMsg, turnCompleted),
			wantNotice: false,
			wantCalls:  nil, wantResults: nil, wantOutputs: []string{"done"},
		},
		{
			name: "cap 1: the first completed item triggers the notice",
			capN: 1, data: join(s1, c1, turnCompleted),
			wantNotice:              true,
			wantCallsBefore:         []string{"cap-item-1"},
			wantNoticeAfterID:       "cap-item-1",
			wantResultsBeforeNotice: []string{"cap-item-1"},
		},
		{
			name: "N-1 below the cap keeps its transcript (cap 2, 1 unique item)",
			capN: 2, data: join(s1, c1, turnCompleted),
			wantNotice: false,
			wantCalls:  []string{"cap-item-1"}, wantResults: []string{"cap-item-1"}, wantOutputs: nil,
		},
		{
			name: "N reached: notice fires (cap 2, 2 unique items)",
			capN: 2, data: join(s1, c1, s2, c2, turnCompleted),
			wantNotice:              true,
			wantCallsBefore:         []string{"cap-item-1", "cap-item-2"},
			wantNoticeAfterID:       "cap-item-2",
			wantResultsBeforeNotice: []string{"cap-item-1", "cap-item-2"},
		},
		{
			name: "N+1 unreachable: further counted item never processed (cap 2, 3 unique items)",
			capN: 2, data: join(s1, c1, s2, c2, s3, c3, turnCompleted),
			wantNotice:              true,
			wantCallsBefore:         []string{"cap-item-1", "cap-item-2"},
			wantNoticeAfterID:       "cap-item-2",
			wantResultsBeforeNotice: []string{"cap-item-1", "cap-item-2"},
			wantForbiddenResultIDs:  []string{"cap-item-3"},
		},
		{
			name: "repeated item id counts once (cap 2, same id completed twice)",
			capN: 2, data: join(s1, c1, s1, c1, turnCompleted),
			wantNotice: false,
			wantCalls:  []string{"cap-item-1"}, wantResults: []string{"cap-item-1"}, wantOutputs: nil,
		},
		{
			name: "repeated id then a fresh id reaches N: notice at the fresh id's result (cap 2)",
			capN: 2, data: join(s1, c1, s1, c1, s2, c2, turnCompleted),
			wantNotice:              true,
			wantCallsBefore:         []string{"cap-item-1", "cap-item-2"},
			wantNoticeAfterID:       "cap-item-2",
			wantResultsBeforeNotice: []string{"cap-item-1", "cap-item-2"},
		},
		{
			name: "started-but-never-completed items are not counted (cap 1)",
			capN: 1, data: join(sx1, sx2, completedAgentMsg, turnCompleted),
			wantNotice: false,
			wantCalls:  []string{"cap-start-1", "cap-start-2"}, wantResults: nil, wantOutputs: []string{"done"},
		},
		{
			name: "capture multiturn N=K=3: terminate-at-C=N applies at equality",
			capN: 3, data: multiturn,
			wantNotice:              true,
			wantCallsBefore:         []string{"item_2", "item_3", "item_4"},
			wantNoticeAfterID:       "item_4",
			wantResultsBeforeNotice: []string{"item_2", "item_3", "item_4"},
		},
		{
			name: "capture multiturn N=K-1=2: notice, item_4 never counted",
			capN: 2, data: multiturn,
			wantNotice:              true,
			wantCallsBefore:         []string{"item_2", "item_3"},
			wantNoticeAfterID:       "item_3",
			wantResultsBeforeNotice: []string{"item_2", "item_3"},
			wantForbiddenResultIDs:  []string{"item_4"},
		},
		{
			name: "capture multiturn N=K+1=4: cap never fires, full transcript kept",
			capN: 4, data: multiturn,
			wantNotice:  false,
			wantCalls:   []string{"item_2", "item_3", "item_4"},
			wantResults: []string{"item_2", "item_3", "item_4"},
			wantOutputs: []string{
				"I’ll run one shell command per file.",
				"Created a.txt, b.txt, and c.txt with the requested contents.",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := ParseCodexStreamJSON(tc.data, "run-turn-limit", tc.capN)
			// Recorded tool_call ids are a ban on tool events, not a filter.
			// Bytes with no such lines derive an empty set.
			allowance := codexTestFixtureToolCallAllowance(t, tc.data)
			if !tc.wantNotice {
				codexTestRequireNoNoticeTranscript(t, events, allowance, tc.wantCalls, tc.wantResults, tc.wantOutputs)
				return
			}
			codexTestRequireTypedCapNoticeStrict(t, events, tc.capN, allowance, tc.wantCallsBefore, tc.wantNoticeAfterID, tc.wantResultsBeforeNotice, tc.wantForbiddenResultIDs)
		})
	}
}

// ---------------------------------------------------------------------------
// Recorded 2026-12-23 with Codex 0.179.0. The streams pair every real
// command with a bare wrapper tool_call (tool "exec", no command). The
// parsed run gives exactly one tool call per real command, no permission
// request for the wrapper, no event carrying an empty command line, and
// the wrapper does not count toward the turn limit.
// ---------------------------------------------------------------------------

// codexTestRecordedAgentFacts derives, from the recording bytes, the real
// command ids (completed command_execution items, in appearance order) and
// the recorded answer texts (completed agent_message items) — the expected
// transcript comes from the capture itself, never invented.
func codexTestRecordedAgentFacts(t *testing.T, data []byte) (commandIDs, outputs []string) {
	t.Helper()
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("fixture line is not JSON: %v (%q)", err, line)
		}
		if ev.Type == "item.completed" && ev.Item != nil {
			switch ev.Item.Type {
			case "command_execution":
				commandIDs = append(commandIDs, ev.Item.ID)
			case "agent_message":
				outputs = append(outputs, ev.Item.Text)
			}
		}
	}
	return commandIDs, outputs
}

func TestCodex_Probe_WrapperToolCall_OneToolCallPerRealCommand_NoWrapperPermissionRequest(t *testing.T) {
	cases := []struct {
		name, fixture string
	}{
		{"run1", "codex-probe-run1.stdout.ndjson"},
		{"run2", "codex-probe-run2.stdout.ndjson"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := codexTestReadFixture(t, tc.fixture)
			commandIDs, outputs := codexTestRecordedAgentFacts(t, data)
			if len(commandIDs) == 0 {
				t.Fatalf("the recording %s carries no real command — the row would pass vacuously", tc.fixture)
			}
			// Cap above the real-command count: a normal completion.
			events := ParseCodexStreamJSON(data, "run-wrapper-"+tc.name, 10)
			allowance := codexTestFixtureToolCallAllowance(t, data)
			// Exactly ONE tool call per real command (the bare wrappers never
			// surface as tool events), whole transcript kept.
			codexTestRequireNoNoticeTranscript(t, events, allowance, commandIDs, commandIDs, outputs)
			// NO permission request for the wrapper.
			for i, ev := range events {
				if ev.Kind == EventKindPermissionRequest {
					t.Fatalf(
						"a permission request for the bare wrapper tool_call appears at event %d (RequestID=%q, Description=%q) — the wrapper carries no command and must not surface",
						i, ev.PermissionRequest.RequestID, ev.PermissionRequest.Description)
				}
			}
			// No event anywhere with an empty command line.
			codexTestRequireNoPublicEventCarries(t, events, `command ""`)
		})
	}
}

func TestCodex_Probe_WrapperToolCall_DoesNotCountTowardTurnLimit(t *testing.T) {
	cases := []struct {
		name, fixture string
		capN          int
		wantAfterID   string
	}{
		{"run1 cap 1 = the one real command", "codex-probe-run1.stdout.ndjson", 1, "item_2"},
		{"run2 cap 2 = the two real commands", "codex-probe-run2.stdout.ndjson", 2, "item_4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := codexTestReadFixture(t, tc.fixture)
			commandIDs, _ := codexTestRecordedAgentFacts(t, data)
			events := ParseCodexStreamJSON(data, "run-wrapper-cap-"+tc.name, tc.capN)
			allowance := codexTestFixtureToolCallAllowance(t, data)
			// The notice fires at the LAST REAL command's result: the bare
			// wrappers (completed item_1 / item_3) must not advance the
			// counted basis. On a counting implementation the notice would
			// fire earlier and the preceding-event check below fails.
			codexTestRequireTypedCapNoticeStrict(t, events, tc.capN, allowance, commandIDs, tc.wantAfterID, commandIDs, nil)
		})
	}
}

// A tool_call item that carries a command produces one permission request
// naming that command.
func TestCodexCommandToolCallEmitsOneNamedPermissionRequest(t *testing.T) {
	data := `{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000107"}
{"type":"turn.started"}
{"type":"item.started","item":{"id":"item_1","type":"tool_call","tool":"exec","command":"echo synthesized-shape-pin"}}
{"type":"item.completed","item":{"id":"item_1","type":"tool_call","tool":"exec","command":"echo synthesized-shape-pin"}}
{"type":"turn.completed"}`
	events := ParseCodexStreamJSON([]byte(data), "run-command-permission", 10)
	wantDescFragment := fmt.Sprintf("command %q", "echo synthesized-shape-pin")
	permCount := 0
	for _, ev := range events {
		if ev.Kind == EventKindPermissionRequest && ev.PermissionRequest != nil {
			permCount++
			if !strings.Contains(ev.PermissionRequest.Description, wantDescFragment) {
				t.Fatalf(
					"a command-bearing tool_call must request permission for command %q, got Description=%q",
					"echo synthesized-shape-pin", ev.PermissionRequest.Description)
			}
		}
	}
	if permCount != 1 {
		t.Fatalf(
			"a command-bearing tool_call must emit exactly one permission request naming the command, got %d",
			permCount)
	}
}

// ---------------------------------------------------------------------------
// An error event followed by turn.failed reaches the chat exactly once.
// The fatal errors counted here are the error events with Fatal set in the
// parsed event list.
// ---------------------------------------------------------------------------

func TestCodex_FatalErrorOnce_ErrorThenTurnFailed(t *testing.T) {
	data := `{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000108"}
{"type":"turn.started"}
{"type":"error","message":"upstream refused the request"}
{"type":"turn.failed","error":{"message":"upstream refused the request"}}`
	events := ParseCodexStreamJSON([]byte(data), "run-fatal-once", 10)
	fatalCount := 0
	for _, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal {
			fatalCount++
			if !strings.Contains(ev.Err.Message, "upstream refused the request") {
				t.Errorf(
					"the fatal error reaching the chat must carry the recorded wording, got %q",
					ev.Err.Message)
			}
		}
	}
	if fatalCount != 1 {
		t.Fatalf(
			"an error event followed by turn.failed must reach the chat exactly ONCE (counted as the Fatal ErrorEvents in the driver's public event list), got %d",
			fatalCount)
	}
}

func TestCodex_TurnLimit_TurnFailed_YieldsOnlyTheLimitMessage(t *testing.T) {
	completed := func(id string) string {
		return fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"command_execution","command":"echo %s","aggregated_output":"","exit_code":0,"status":"completed"}}`, id, id)
	}
	started := func(id string) string {
		return fmt.Sprintf(`{"type":"item.started","item":{"id":%q,"type":"command_execution","command":"echo %s","status":"in_progress"}}`, id, id)
	}
	data := strings.Join([]string{
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000109"}`,
		`{"type":"turn.started"}`,
		started("cap-item-1"), completed("cap-item-1"),
		started("cap-item-2"), completed("cap-item-2"),
		`{"type":"turn.failed","error":{"message":"codex turn failed"}}`,
	}, "\n")
	events := ParseCodexStreamJSON([]byte(data), "run-turn-failed-limit", 2)
	// The limit notice fires at the second unique completed item.
	codexTestRequireTypedCapNoticeStrict(t, events, 2, nil, []string{"cap-item-1", "cap-item-2"}, "cap-item-2", []string{"cap-item-1", "cap-item-2"}, nil)
	// And ONLY the limit message: nothing fatal (and no error at all) after it.
	noticeIdx := -1
	for i, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal && codexTestTurnCapPattern.MatchString(ev.Err.Message) {
			noticeIdx = i
			break
		}
	}
	fatalCount := 0
	for i, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal {
			fatalCount++
		}
		if i > noticeIdx && ev.Kind == EventKindError {
			t.Fatalf(
				"a run ended by the turn limit must yield ONLY the limit message — an error event follows the notice at index %d (Kind=%s, message=%q)",
				noticeIdx, ev.Kind, ev.Err.Message)
		}
	}
	if fatalCount != 1 {
		t.Fatalf(
			"a cap-terminated run followed by turn.failed must yield only the limit message (one fatal error), got %d",
			fatalCount)
	}
}
