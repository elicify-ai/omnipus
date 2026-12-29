package browser

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A changed setting gives the agent a new browser manager while it records. The
// agent hears once that its recording ended, with its next action or when it stops
// the recording.
func TestRecordingRestart_TheAgentIsTold(t *testing.T) {
	for _, broken := range []bool{false, true} {
		for _, stops := range []bool{false, true} {
			t.Run(fmt.Sprintf("part missing %t, stops first %t", broken, stops), func(t *testing.T) {
				m, scope, ctx, h := recordingAuditFixture(t)
				rec, refusal := startRecording(ctx, scope, h.log, false)
				require.Nil(t, refusal)
				if broken {
					breakSteps(t, rec)
				}
				scope.mgr = newTestManagerWithFakeTabs(t)
				t.Cleanup(scope.mgr.Shutdown)
				m.Shutdown()
				m.EndTurn("turn-1") // the end of the turn adds nothing

				begins := "your last recording ended because the browser was restarted or switched off. It is kept in "
				ends := begins + rec.place + "."
				if broken {
					begins = "your last recording ended because the browser was restarted or switched off, and part of it is missing: "
					ends = ". The rest is kept in " + rec.place + "."
				} else {
					list := string(parityReadFile(t, filepath.Join(rec.place, recordingSteps)))
					require.Contains(t, list, "end of the recording: the browser was restarted or switched off")
				}
				requireText := func(text string) {
					require.True(t, strings.HasPrefix(text, begins), text)
					require.True(t, strings.HasSuffix(text, ends), text)
					require.Equal(t, broken, strings.Contains(text, "failed to save"), text)
					require.NotContains(t, text, "ended with the turn")
				}
				if stops {
					stopped := stopRecording(ctx, scope)
					require.False(t, stopped.IsError, stopped.ForLLM)
					var answer map[string]any
					require.NoError(t, json.Unmarshal([]byte(stopped.ForLLM), &answer))
					requireText(fmt.Sprint(answer["note"]))
					require.Equal(t, rec.place, answer["folder"])
					if broken {
						require.Contains(t, answer["problem"], "part of the recording is missing")
					} else {
						require.NotContains(t, answer, "problem")
					}
				} else {
					told := notesOf(ctx, scope)
					require.Len(t, told, 1)
					requireText(told[0])
				}
				require.Empty(t, notesOf(ctx, scope), "told once")
				require.Contains(t, stopRecording(ctx, scope).ForLLM, "no recording is running")
			})
		}
	}
}

// The same with a real browser: the first result of the new manager has the note, the
// second does not.
func TestParity_S026_15_RecordingEndedByRestart_InTheNextBrowserResult(t *testing.T) {
	ownDataFolder(t)
	registry, mgr, home := parityS026VideoRegistry(t)
	pages := parityPages(t)
	started := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.False(t, started.IsError, started.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/a"))
	folder, err := filepath.EvalSymlinks(parityS026RecordingsDir(t, home))
	require.NoError(t, err)

	mgr.Shutdown()
	next := tools.NewToolRegistry()
	nextMgr, err := registerToolsForTest(t, next, mgr.cfg,
		security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}), true, home, true)
	require.NoError(t, err)
	nextMgr.AttachSharedChrome(mgr.coordinator, testKey)
	t.Cleanup(nextMgr.Shutdown)

	open := func(page string) map[string]any {
		res := parityExec(t, next, "browser_navigate", map[string]any{"url": pages.MainURL(page)})
		require.False(t, res.IsError, res.ForLLM)
		require.NotContains(t, res.ForLLM, "ended with the turn")
		var answer map[string]any
		require.NoError(t, json.NewDecoder(strings.NewReader(res.ForLLM)).Decode(&answer), res.ForLLM)
		return answer
	}
	require.Equal(t,
		"your last recording ended because the browser was restarted or switched off. It is kept in "+folder+".",
		open("/a")["recording"])
	require.NotContains(t, open("/b"), "recording")
}
