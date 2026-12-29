package browser

// parity_s050_honest_test.go — FR-050 / S-050.1 and S-050.2, this author's
// rows (REST). Oracles: the spec (FR-050's table, the message list, the
// scenario table) — never today's behaviour.
//
//	FR-050: a failed call MUST say which of these two happened, and never the
//	wrong one: "Nothing was done" ONLY for refusals before the first action on
//	the page ("Nothing was done", or "no file was attached", "nothing was
//	typed"); anything after the first action says what was done, or M-72 when
//	it is not known whether it arrived.
//
// The table of S-050.1 drives every browser refusal that promises nothing
// was done, ONE CALL EACH, and after each call the page, the files and the
// page server's record are exactly as before. The rows outside this package:
//
//   - M-36 ("No step was run.") and M-63 ("Nothing was done.") are the
//     engine's step refusals — S-022.3, S-022.4 and S-022.7 (pkg/agent) drive
//     them.
//   - M-67 ("nothing was done", a person driving) is the wheel rows' refusal
//     — the own-tabs suite (parity_s017) drives it through the deferral.
//   - The login area's promises (M-41, M-56, M-57, M-61, M-70, M-71, M-74,
//     M-75, M-76) belong to the logins author's rows and are named there.
//   - M-03 (500 MB) needs a half-gigabyte fixture to stat; the size limits
//     are the files author's rows (S-001).
//   - M-16 (drag between embedded pages) needs a draggable start element on
//     /checkout; the drag refusals are the drag author's rows (S-005).
//
// Planted mistake per row is named above each test.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityS050Registry is a parity registry whose working folder THIS test
// owns, so it can watch that the refusals write nothing (registerToolsForTest
// is the package's shared seam; the home is this test's own temp dir).
func parityS050Registry(t *testing.T) (*tools.ToolRegistry, *BrowserManager, string) {
	t.Helper()
	home := t.TempDir()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr, err := registerToolsForTest(t, registry, parityCfgProfile(t, t.TempDir()), ssrf, true, home, true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return registry, mgr, home
}

// parityS050Files lists the working folder's file names, so a row can prove
// nothing was written.
func parityS050Files(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out = append(out, filepath.Base(path))
		}
		return nil
	}))
	return out
}

// s050Case is one refusal of the table: the tool, its arguments, the page it
// needs ("" = the current one), and the fixed parts of the message.
type s050Case struct {
	name string
	url  string // navigate here first; "" keeps the current page
	tool string
	args map[string]any
	want []string
}

// TestParity_S050_1_NothingPromisedBeforeTheFirstAction — every refusal of
// the table, one call each; after each call the page, the files and the
// server record are exactly as before.
//
// Planted mistake that turns it red: any of these refusals performs an action
// first (the page changes, the server sees a request, a file appears), or
// answers without its "nothing" promise.
func TestParity_S050_1_NothingPromisedBeforeTheFirstAction(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)

	// Two small readable files for the count cases.
	dir := t.TempDir()
	f1 := filepath.Join(dir, "one.txt")
	f2 := filepath.Join(dir, "two.txt")
	require.NoError(t, os.WriteFile(f1, []byte("a"), 0o600))
	require.NoError(t, os.WriteFile(f2, []byte("b"), 0o600))
	many := make([]any, 0, 21)
	for i := 0; i < 21; i++ {
		many = append(many, "/nonexistent-2306-"+strings.Repeat("x", i)+".png")
	}

	cases := []s050Case{
		{
			name: "M-01 upload path refused",
			url:  "/upload",
			tool: "browser_upload_file",
			args: map[string]any{"selector": "#photo", "path": "/nonexistent-2306.png"},
			want: []string{"can't be used", "No file was attached."},
		},
		{
			name: "M-02 twenty-one files",
			url:  "/upload",
			tool: "browser_upload_file",
			args: map[string]any{"selector": "#photo", "path": many},
			want: []string{"files were given, at most 20", "No file was attached."},
		},
		{
			name: "M-04 one-file field, two given",
			url:  "/upload",
			tool: "browser_upload_file",
			args: map[string]any{"selector": "#photo", "path": []any{f1, f2}},
			want: []string{"this field takes one file, 2 were given", "No file was attached."},
		},
		{
			name: "M-13 url and action together",
			url:  "",
			tool: "browser_navigate",
			args: map[string]any{"url": "http://localhost:1/a", "action": "back"},
			want: []string{"can't be used together", "Nothing was done."},
		},
		{
			name: "M-29 several matches",
			url:  "/delete",
			tool: "browser_click",
			args: map[string]any{"text": "Delete"},
			want: []string{"elements match", "nothing was done"},
		},
		{
			name: "M-32 a field the browser can't read",
			url:  "/form",
			tool: "browser_type",
			args: map[string]any{"fields": []any{map[string]any{"selector": "a:bogus(", "text": "x"}}},
			want: []string{"No field was filled."},
		},
		{
			name: "M-73 text without a field",
			url:  "/form",
			tool: "browser_type",
			args: map[string]any{"text": "hello"},
			want: []string{"Nothing was typed."},
		},
		{
			name: "A15 video without record start",
			url:  "",
			tool: "browser_screenshot",
			args: map[string]any{"video": true},
			want: []string{"Nothing was done."},
		},
		{
			name: "A15 record stop without a recording",
			url:  "",
			tool: "browser_screenshot",
			args: map[string]any{"record": "stop"},
			want: []string{"Nothing was done."},
		},
	}

	current := ""
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.url != "" && c.url != current {
				parityNavigate(t, registry, pages.MainURL(c.url))
				current = c.url
			}

			// The baseline: what the page says, which files exist, what the
			// page server has recorded.
			before := parityExec(t, registry, "browser_get_text", map[string]any{"source": "page"})
			require.NotNil(t, before)
			require.False(t, before.IsError, "setup: the page must be readable; got: %s", before.ForLLM)
			filesBefore := parityS050Files(t, home)
			serverBefore := len(pages.Records())

			res := parityExec(t, registry, c.tool, c.args)
			require.NotNil(t, res)
			require.True(t, res.IsError, "%s must be refused (S-050.1); got success: %s", c.name, res.ForLLM)
			require.True(t, strings.HasPrefix(res.ForLLM, c.tool+":"),
				"every message starts with the tool's name and a colon (spec §Messages); got: %s", res.ForLLM)
			for _, part := range c.want {
				require.Contains(t, res.ForLLM, part,
					"%s must promise nothing was done in its own words (spec §Messages); got: %s", c.name, res.ForLLM)
			}

			// Page, files and server record are exactly as before.
			after := parityExec(t, registry, "browser_get_text", map[string]any{"source": "page"})
			require.NotNil(t, after)
			require.Equal(t, before.ForLLM, after.ForLLM,
				"%s: the page must be exactly as before (FR-050); got: %s", c.name, after.ForLLM)
			require.Equal(t, filesBefore, parityS050Files(t, home),
				"%s: the working folder must be exactly as before (FR-050)", c.name)
			require.Len(t, pages.Records(), serverBefore,
				"%s: the page server must have received nothing (FR-050)", c.name)
		})
	}
}

// TestParity_S050_2_ClickArrivesTabCrashesBeforeTheAnswer_M72 — a click
// arrives, then the tab crashes before the answer: M-72, never "nothing was
// done"; the server counted one click.
//
// The forcing: the button's handler makes a SYNCHRONOUS request (the page's
// main thread waits for it), the test closes the tab while the handler
// waits — the click is already sent, the page cannot confirm it. /hold
// records every arrival, so "one click" is counted on the page side.
//
// Planted mistake that turns it red: the tool reports "nothing was done"
// after a sent-but-unconfirmed click, repeats the click, or counts a second
// one on the page.
func TestParity_S050_2_ClickArrivesTabCrashesBeforeTheAnswer_M72(t *testing.T) {
	registry, mgr, _ := parityS050Registry(t)
	rp := restStart(t)
	pages := parityPages(t)
	_ = pages

	parityNavigate(t, registry, rp.URL("/crashbtn"))

	// Close the tab as soon as the click's synchronous request has arrived.
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if len(rp.Of("click")) >= 1 {
				_, _, _ = mgr.CloseTab(testSessionID, 0)
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()

	res := parityExec(t, registry, "browser_click", map[string]any{"text": "Boom"})
	<-done

	require.NotNil(t, res)
	require.True(t, res.IsError, "a sent-but-unconfirmed click is an error result (M-72); got: %s", res.ForLLM)
	require.True(t, strings.HasPrefix(res.ForLLM, "browser_click:"),
		"every message starts with the tool's name and a colon (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "was sent, but it is not known whether it arrived",
		"M-72's fixed part (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Look at the page before you repeat it.",
		"M-72 tells the agent to look before repeating (spec §Messages); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "nothing was done",
		"after the first action the result never says nothing was done (FR-050); got: %s", res.ForLLM)

	require.Len(t, rp.Of("click"), 1,
		"the server counted exactly one click (S-050.2); got: %d", len(rp.Of("click")))
}
