package browser

// parity_s010_messages_test.go — FR-010 / S-010.1 to .4, the page-messages
// rows of this author (REST). Expected values come from the spec
// (browser-agent-parity-spec.md, FR-010, the message list, the scenario
// table) — never from today's behaviour.
//
//	FR-010: browser_get_text MUST accept source: "messages" and return the
//	page's error messages, warnings and uncaught script errors since the page
//	was opened, also those written before the agent asked, with time, kind,
//	text, file and line; level: "all" adds ordinary messages; the newest 200
//	are kept per tab, 1,000 characters each; dropped ones are counted; none:
//	M-21.
//
// Planted mistake per row is named above each test.

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParity_S010_1_MessagesIncludeOnesWrittenBeforeTheAsk — S-010.1 happy:
// /broken opened BEFORE the first question; get text source: messages must
// return "total is not a function" (uncaught script error) and the "old
// browser" warning, each with time, kind, text, file and line.
//
// Planted mistake that turns it red: only messages written after the ask are
// returned (the "since the page was opened" promise broken), or the fields
// time/kind/file/line are missing.
func TestParity_S010_1_MessagesIncludeOnesWrittenBeforeTheAsk(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/broken"))

	res := parityExec(t, registry, "browser_get_text", map[string]any{"source": "messages"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading the messages of a loaded page must succeed; got: %s", res.ForLLM)

	require.Contains(t, res.ForLLM, "total is not a function",
		"the uncaught script error written while the page loaded must be listed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "old browser",
		"the warning must be listed too; got: %s", res.ForLLM)

	// The line that carries the script error must show all the fields
	// FR-010 names: a time, the kind, the text, and file and line.
	errLine := lineContaining(res.ForLLM, "total is not a function")
	require.NotEmpty(t, errLine, "the script error must be its own line; got: %s", res.ForLLM)
	require.Regexp(t, `\d{4}-\d{2}-\d{2}T\d{2}:\d{2}`, errLine,
		"the error line must carry a time; got: %s", errLine)
	require.Regexp(t, `(?i)error`, errLine,
		"the error line must name the kind; got: %s", errLine)
	require.Regexp(t, `\(.+:\d+\)`, errLine,
		"the error line must end with file and line; got: %s", errLine)

	warnLine := lineContaining(res.ForLLM, "old browser")
	require.NotEmpty(t, warnLine, "the warning must be its own line; got: %s", res.ForLLM)
	require.Regexp(t, `(?i)warn`, warnLine,
		"the warning line must name the kind; got: %s", warnLine)
}

// TestParity_S010_2_NoMessagesRefusedWithM21 — S-010.2 alternate: a page that
// wrote nothing answers M-21 ("the page wrote no error messages or warnings
// since it was opened.").
//
// Planted mistake: an empty result, or a success that claims messages exist.
func TestParity_S010_2_NoMessagesRefusedWithM21(t *testing.T) {
	registry, _ := parityRegistry(t)
	// The page is one that writes nothing, on the server that answers its
	// own icon request — otherwise Chrome writes a console entry of its own
	// for the missing icon and M-21 can never come (the same fixture reason
	// as the thousand-message page below).
	rp := restStart(t)

	parityNavigate(t, registry, rp.URL("/textarea"))

	res := parityExec(t, registry, "browser_get_text", map[string]any{"source": "messages"})
	require.NotNil(t, res)
	require.True(t, len(res.ForLLM) > 0, "M-21 must be the answer, not an empty result")
	require.Contains(t, res.ForLLM, "browser_get_text:",
		"every message starts with the tool's name and a colon (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the page wrote no error messages or warnings since it was opened.",
		"M-21's exact fixed part must be the answer (spec §Messages); got: %s", res.ForLLM)
}

// TestParity_S010_3_Newest200KeptAndDroppedCounted — S-010.3 edge: a page
// that writes 1,000 messages; get text source: messages, level: all returns
// the newest 200 and says "800 older ones dropped".
//
// The fixture page serves its own favicon, so Chrome adds no console entry of
// its own and the count is exactly the page's.
//
// Planted mistake: the buffer keeps all 1,000 (no cut, no dropped count), or
// keeps the OLDEST 200, or miscounts the dropped ones.
func TestParity_S010_3_Newest200KeptAndDroppedCounted(t *testing.T) {
	registry, _ := parityRegistry(t)
	rp := restStart(t)

	parityNavigate(t, registry, rp.URL("/console1000"))

	res := parityExec(t, registry, "browser_get_text", map[string]any{"source": "messages", "level": "all"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading a page with messages must succeed; got: %s", res.ForLLM)

	require.Contains(t, res.ForLLM, "800 older ones dropped",
		"the dropped ones are counted (S-010.3: 800 older ones dropped); got: %s", res.ForLLM)

	kept := regexp.MustCompile(`msg-\d{4}`).FindAllString(res.ForLLM, -1)
	require.Len(t, kept, 200,
		"exactly the newest 200 are kept; got %d; got: %s", len(kept), res.ForLLM)

	// The newest 200 are msg-0801 … msg-1000.
	require.Contains(t, res.ForLLM, "msg-1000", "the newest message must be kept; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "msg-0801", "the 200th-newest message must be kept; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "msg-0800", "the 201st-newest message must be dropped; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "msg-0001", "the oldest message must be dropped; got: %s", res.ForLLM)
}

// lineContaining returns the first line of text that contains s.
func lineContaining(text, s string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, s) {
			return line
		}
	}
	return ""
}

// TestParity_S010_4_SourceWithLocatorOrFrame_Refused_M13 — S-010.4 error:
// on /broken, get text with source: "messages" AND a selector, and with
// source: "network" AND a frame (two cases) — both refused with M-13 and
// nothing was done. RED on a tree that silently ignores one of the two
// options: the call would succeed and read a source the agent did not ask
// for, or a locator the source cannot take.
func TestParity_S010_4_SourceWithLocatorOrFrame_Refused_M13(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/broken"))

	t.Run("source messages with a selector", func(t *testing.T) {
		res := parityExec(t, registry, "browser_get_text",
			map[string]any{"source": "messages", "selector": "#headline"})
		wantRefusal(t, res, "browser_get_text",
			`source "messages" and selector can't be used together. Nothing was done.`)
	})
	t.Run("source network with a frame", func(t *testing.T) {
		res := parityExec(t, registry, "browser_get_text",
			map[string]any{"source": "network", "frame": "main"})
		wantRefusal(t, res, "browser_get_text",
			`source "network" and frame can't be used together. Nothing was done.`)
	})
}
