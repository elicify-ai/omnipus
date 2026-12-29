package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityWaitDownloadEnd waits for a terminal download answer, not merely a
// successful call. Completion rows have no short spec deadline; two minutes
// bounds their synchronization under load. Timed unfinished-wait rows do not
// use this helper for their timed call.
//
// The final real result is returned unchanged, including terminal refusals.
// Earlier real answers stay separate so a refusal named while other files
// still run is not lost when the next wait reports their completion.
func parityWaitDownloadEnd(t *testing.T, registry *tools.ToolRegistry, args map[string]any) (*tools.ToolResult, string) {
	t.Helper()
	const limit = 2 * time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var answers []string
	var last *tools.ToolResult
	for ctx.Err() == nil {
		last = parityExecCtx(t, registry, "browser_wait", ctx, args)
		require.NotNil(t, last, "download completion wait returns an answer")
		answers = append(answers, last.ForLLM)
		if last.IsError {
			if ctx.Err() != nil {
				break
			}
			return last, strings.Join(answers, "\n")
		}
		body := decodeJSON(t, last.ForLLM)
		finished, ok := body["finished"].(bool)
		require.True(t, ok, "download wait reports a boolean finished; got: %s", last.ForLLM)
		t.Logf("download completion wait %d: finished=%t; answer=%s", len(answers), finished, last.ForLLM)
		if finished {
			return last, strings.Join(answers, "\n")
		}
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}
	lastAnswer := "<no answer>"
	if last != nil {
		lastAnswer = last.ForLLM
	}
	t.Fatalf("download was not reported finished within %s; last answer: %s", limit, lastAnswer)
	return nil, ""
}
