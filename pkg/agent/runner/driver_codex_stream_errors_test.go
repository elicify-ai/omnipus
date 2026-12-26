// Error lines from a Codex stream.
//
// An error line is remembered, not sent. A newer line replaces the older one.
// turn.failed sends exactly one fatal error, and the message is that line's own.
// turn.completed forgets the remembered error: the run succeeded, no error
// reaches the chat, and the run ends once.
// Output that ends with neither turn.completed nor turn.failed sends the
// remembered error as the one fatal error.
//
// A completed tool item with no earlier start still yields one tool-call event
// then one tool-result event with the same id, and the turn limit counts that
// item once. file_change is counted the same way as command_execution.

package runner

import (
	"fmt"
	"strings"
	"testing"
)

// codexStreamUsageLimitMessage is the sentence Codex renders when no retry
// time is known. The apostrophe is U+2019.
const codexStreamUsageLimitMessage = "You\u2019ve hit your usage limit. Try again later."

func codexStreamTestJoin(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n"))
}

func codexStreamTestFatalMessages(events []RunEvent) []string {
	var msgs []string
	for _, ev := range events {
		if ev.Kind == EventKindError && ev.Err != nil && ev.Err.Fatal {
			msgs = append(msgs, ev.Err.Message)
		}
	}
	return msgs
}

func codexStreamTestErrorCount(events []RunEvent) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == EventKindError {
			n++
		}
	}
	return n
}

func codexStreamTestEndCount(events []RunEvent) (n int, last bool) {
	for i, ev := range events {
		if ev.Kind == EventKindEnd {
			n++
			last = i == len(events)-1
		}
	}
	return n, last && n == 1
}

// codexStreamTestRequireCallThenResult requires one tool-call event then one
// tool-result event per id, same id, call before its result, and no other
// tool event between that pair or outside this list.
func codexStreamTestRequireCallThenResult(t *testing.T, events []RunEvent, ids []string) {
	t.Helper()
	var gotCalls, gotResults []string
	callAt := map[string]int{}
	resultAt := map[string]int{}
	for i, ev := range events {
		switch ev.Kind {
		case EventKindToolCall:
			if ev.ToolCall == nil {
				t.Errorf("tool-call at index %d has no payload", i)
				continue
			}
			gotCalls = append(gotCalls, ev.ToolCall.CallID)
			if _, seen := callAt[ev.ToolCall.CallID]; !seen {
				callAt[ev.ToolCall.CallID] = i
			}
		case EventKindToolResult:
			if ev.ToolResult == nil {
				t.Errorf("tool-result at index %d has no payload", i)
				continue
			}
			gotResults = append(gotResults, ev.ToolResult.CallID)
			if _, seen := resultAt[ev.ToolResult.CallID]; !seen {
				resultAt[ev.ToolResult.CallID] = i
			}
		}
	}
	if strings.Join(gotCalls, ",") != strings.Join(ids, ",") {
		t.Errorf("tool-call ids = %q, want exactly %q in that order", gotCalls, ids)
	}
	if strings.Join(gotResults, ",") != strings.Join(ids, ",") {
		t.Errorf("tool-result ids = %q, want exactly %q in that order", gotResults, ids)
	}
	for _, id := range ids {
		callIdx, okCall := callAt[id]
		resultIdx, okResult := resultAt[id]
		if !okCall || !okResult {
			t.Errorf("item %s must have one tool-call and one tool-result (call=%v result=%v)", id, okCall, okResult)
			continue
		}
		if callIdx >= resultIdx {
			t.Errorf("item %s tool-call (index %d) must come before its tool-result (index %d)", id, callIdx, resultIdx)
		}
		for i := callIdx + 1; i < resultIdx; i++ {
			if events[i].Kind == EventKindToolCall || events[i].Kind == EventKindToolResult {
				t.Errorf("item %s has another tool event at index %d between its call (%d) and result (%d)", id, i, callIdx, resultIdx)
			}
		}
	}
}

// A command_execution and a file_change each arrive only as item.completed.
// Each must yield one call then one result with its own id, and the limit
// counts the two items as two, not as four and not as zero.
func TestCodexStream_CompletedWithoutStart_EmitsOneCallThenOneResultAndCountsOnce(t *testing.T) {
	const (
		cmdID  = "item-command-1"
		fileID = "item-file-1"
	)
	data := codexStreamTestJoin(
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000101"}`,
		`{"type":"turn.started"}`,
		fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"command_execution","command":"echo probe","aggregated_output":"","exit_code":0,"status":"completed"}}`, cmdID),
		fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"file_change","changes":[{"path":"a.txt","kind":"add"}],"status":"completed"}}`, fileID),
		`{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}`,
	)
	ids := []string{cmdID, fileID}

	below := ParseCodexStreamJSON(data, "run-completed-without-start", 10)
	codexStreamTestRequireCallThenResult(t, below, ids)
	if n := codexStreamTestErrorCount(below); n != 0 {
		t.Errorf("below the cap a completed-only pair must not raise an error, got %d (%q)", n, codexStreamTestFatalMessages(below))
	}
	if n, last := codexStreamTestEndCount(below); n != 1 || !last {
		t.Errorf("below the cap the run must end once, as the last event (end count=%d last=%v)", n, last)
	}

	// Two completed items, cap 2: the notice names 2. Cap 3 must not fire,
	// so the same items were not counted twice.
	atCap := ParseCodexStreamJSON(data, "run-completed-without-start-at-cap", 2)
	codexStreamTestRequireCallThenResult(t, atCap, ids)
	fatals := codexStreamTestFatalMessages(atCap)
	if len(fatals) != 1 || fatals[0] != "turn cap exceeded: 2 turns (max 2)" {
		t.Errorf("two completed-only items must count once each (notice %q), got %q", "turn cap exceeded: 2 turns (max 2)", fatals)
	}
	if n := codexStreamTestErrorCount(atCap); n != 1 {
		t.Errorf("the cap notice must be the only error, got %d", n)
	}

	above := ParseCodexStreamJSON(data, "run-completed-without-start-above-cap", 3)
	codexStreamTestRequireCallThenResult(t, above, ids)
	if msgs := codexStreamTestFatalMessages(above); len(msgs) != 0 {
		t.Errorf("cap 3 must not fire for two items (they must not be counted twice), got %q", msgs)
	}
}

// A reconnect line during the turn is not a failure when the turn then completes.
func TestCodexStream_ReconnectThenCompleted_SendsNoErrorAndEndsOnce(t *testing.T) {
	const answer = "still going"
	data := codexStreamTestJoin(
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000103"}`,
		`{"type":"turn.started"}`,
		`{"type":"error","message":"Reconnecting... 1/5"}`,
		fmt.Sprintf(`{"type":"item.completed","item":{"id":"item-message-1","type":"agent_message","text":%q}}`, answer),
		`{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}`,
	)
	events := ParseCodexStreamJSON(data, "run-reconnect-completed", 10)
	if n := codexStreamTestErrorCount(events); n != 0 {
		t.Errorf("reconnect then turn.completed must send no error event at all, got %d fatal=%q", n, codexStreamTestFatalMessages(events))
	}
	outputs := 0
	for _, ev := range events {
		if ev.Kind == EventKindOutput && ev.Output != nil && ev.Output.Text == answer {
			outputs++
		}
	}
	if outputs != 1 {
		t.Errorf("the completed turn must still deliver the agent message %q once, got %d", answer, outputs)
	}
	if n, last := codexStreamTestEndCount(events); n != 1 || !last {
		t.Errorf("the run must end once, successfully, as the last event (end count=%d last=%v)", n, last)
	}
}

// turn.failed replaces the remembered reconnect line with its own message.
func TestCodexStream_ReconnectThenUsageLimit_SendsOnlyTheLimitMessage(t *testing.T) {
	data := codexStreamTestJoin(
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000104"}`,
		`{"type":"turn.started"}`,
		`{"type":"error","message":"Reconnecting... 1/5"}`,
		fmt.Sprintf(`{"type":"turn.failed","error":{"message":%q}}`, codexStreamUsageLimitMessage),
	)
	events := ParseCodexStreamJSON(data, "run-reconnect-usage-limit", 10)
	fatals := codexStreamTestFatalMessages(events)
	if len(fatals) != 1 {
		t.Fatalf("reconnect then turn.failed must reach the chat as exactly one fatal error, got %d (%q)", len(fatals), fatals)
	}
	if !strings.Contains(fatals[0], "hit your usage limit") {
		t.Errorf("the fatal message must contain %q, got %q", "hit your usage limit", fatals[0])
	}
	if strings.Contains(fatals[0], "Reconnecting") {
		t.Errorf("the fatal message must not contain the remembered reconnect line, got %q", fatals[0])
	}
	if fatals[0] != codexStreamUsageLimitMessage {
		t.Errorf("the fatal message must be turn.failed's own message %q, got %q", codexStreamUsageLimitMessage, fatals[0])
	}
	if n := codexStreamTestErrorCount(events); n != 1 {
		t.Errorf("there must be no second error event, got %d", n)
	}
}

// The stream ends with neither turn.completed nor turn.failed, so the
// remembered error is the one fatal error.
func TestCodexStream_ErrorThenStreamEnd_SendsThatFatalOnce(t *testing.T) {
	const msg = "upstream refused the request"
	data := codexStreamTestJoin(
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000105"}`,
		`{"type":"turn.started"}`,
		fmt.Sprintf(`{"type":"error","message":%q}`, msg),
	)
	events := ParseCodexStreamJSON(data, "run-error-then-end", 10)
	fatals := codexStreamTestFatalMessages(events)
	if len(fatals) != 1 || fatals[0] != msg {
		t.Fatalf("an error line then end-of-output must send exactly one fatal error %q, got %q", msg, fatals)
	}
	if n := codexStreamTestErrorCount(events); n != 1 {
		t.Errorf("that fatal error must be the only error event, got %d", n)
	}
}

// Two error lines and then end of output: only the newest is sent.
func TestCodexStream_NewerErrorReplacesOlder_StreamEndSendsOnlyTheNewest(t *testing.T) {
	data := codexStreamTestJoin(
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-000000000106"}`,
		`{"type":"turn.started"}`,
		`{"type":"error","message":"Reconnecting... 1/5"}`,
		`{"type":"error","message":"Reconnecting... 2/5"}`,
	)
	events := ParseCodexStreamJSON(data, "run-newest-error", 10)
	fatals := codexStreamTestFatalMessages(events)
	if len(fatals) != 1 {
		t.Fatalf("two error lines then end-of-output must send exactly one fatal error, got %d (%q)", len(fatals), fatals)
	}
	if !strings.Contains(fatals[0], "2/5") || strings.Contains(fatals[0], "1/5") {
		t.Errorf("the fatal message must contain %q and not %q, got %q", "2/5", "1/5", fatals[0])
	}
	if n := codexStreamTestErrorCount(events); n != 1 {
		t.Errorf("the newest error must be the only error event, got %d", n)
	}
}
