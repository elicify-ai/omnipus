package browser

// The browser is replaced or switched off while a turn is running, for example
// because somebody saved a browser setting. What the turn had open is closed as at
// the end of a turn, and once only.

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

const (
	recordingEndRow = "end of the recording: "
	endedByBrowser  = recordingEndRow + "the browser was restarted or switched off"
	endedByTurn     = recordingEndRow + "the turn ended"
)

// startTurnWithRecording runs a turn that records a video and has one more thing
// open. undone counts how often that was undone.
func startTurnWithRecording(t *testing.T) (mgr *BrowserManager, folder string, undone func() int) {
	t.Helper()
	registry, mgr, home := parityS026VideoRegistry(t)
	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start", "video": true})
	require.False(t, start.IsError, "the recording must start; got: %s", start.ForLLM)
	parityNavigate(t, registry, parityPages(t).MainURL("/a"))

	rec := newTestsBaseRecorder()
	_, err := mgr.atTurnEnd(testsBaseTurnCtx(parityTurnID), "counted", rec.step("counted", false))
	require.NoError(t, err)
	return mgr, parityS026RecordingsDir(t, home), func() int { return rec.count("counted") }
}

func requireClosedOnce(t *testing.T, mgr *BrowserManager, folder, end string) {
	t.Helper()
	steps := parityS026StepsMD(t, folder)
	require.Equal(t, 1, strings.Count(steps, recordingEndRow), "one end in steps.md; got:\n%s", steps)
	require.Contains(t, steps, end)
	require.NotContains(t, steps, "the video is not complete")
	video, err := os.Stat(filepath.Join(folder, recordingVideoFile))
	require.NoError(t, err)
	require.Positive(t, video.Size())

	recordings.Lock()
	defer recordings.Unlock()
	for id := range recordings.running {
		require.NotSame(t, mgr, id.mgr, "no recording of this browser runs anymore")
	}
}

func TestShutdown_InTheMiddleOfATurn_ClosesTheRecording(t *testing.T) {
	mgr, folder, undone := startTurnWithRecording(t)

	mgr.Shutdown()
	requireClosedOnce(t, mgr, folder, endedByBrowser)
	require.Equal(t, 1, undone())

	// A reload shuts the old one down twice, and then the turn itself ends.
	mgr.Shutdown()
	mgr.EndTurn(parityTurnID)
	requireClosedOnce(t, mgr, folder, endedByBrowser)
	require.Equal(t, 1, undone(), "nothing is undone twice")
}

func TestShutdown_AfterTheTurnEnded_ChangesNothing(t *testing.T) {
	mgr, folder, undone := startTurnWithRecording(t)

	mgr.EndTurn(parityTurnID)
	requireClosedOnce(t, mgr, folder, endedByTurn)
	mgr.Shutdown()
	requireClosedOnce(t, mgr, folder, endedByTurn)
	require.Equal(t, 1, undone(), "nothing is undone twice")
}

// Chrome goes on running when a setting is saved, so nothing but the shutdown of the
// old manager ends its download. The agent hears of it from the new one.
func TestShutdown_InTheMiddleOfATurn_CancelsTheDownload(t *testing.T) {
	registry, mgr, home := parityS026VideoRegistry(t)
	pages := parityPages(t)
	parityNavigate(t, registry, pages.MainURL("/downloads"))
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#slow"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Eventually(t, func() bool { return parityRunningDownloads(mgr) == 1 },
		10*time.Second, 50*time.Millisecond, "the download must run before the browser is replaced")

	mgr.Shutdown()

	require.Eventually(t, func() bool { return len(pages.Of("download-ended")) == 1 },
		10*time.Second, 100*time.Millisecond, "the server must see the connection end")
	require.Less(t, pages.Of("download-ended")[0].Num("elapsed_ms"), float64(25_000),
		"it was cancelled, not complete after 30 s")
	require.Zero(t, parityRunningDownloads(mgr))

	next := tools.NewToolRegistry()
	nextMgr, err := registerToolsForTest(t, next, mgr.cfg,
		security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}), true, home, true)
	require.NoError(t, err)
	nextMgr.AttachSharedChrome(mgr.coordinator, testKey)
	t.Cleanup(nextMgr.Shutdown)
	res = parityExec(t, next, "browser_wait", map[string]any{"state": "download"})
	require.True(t, res.IsError, "nothing was saved; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "was cancelled: the browser was restarted or switched off")
	require.NoFileExists(t, filepath.Join(home, "downloads", "slow.csv"))
}

// A step that hangs holds up the shutdown only for its own time, and not the steps
// of another turn.
func TestShutdown_AHangingStepOfOneTurn_LeavesTheOthersTheirTime(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()
	for turn, hangs := range map[string]bool{"turn-hangs": true, "turn-works": false} {
		_, err := m.atTurnEnd(testsBaseTurnCtx(turn), turn, rec.step(turn, hangs))
		require.NoError(t, err)
	}
	begun := time.Now()
	m.Shutdown()
	require.Less(t, time.Since(begun), turnEndStepTimeout+3*time.Second)
	require.Equal(t, 1, rec.count("turn-hangs"))
	require.Equal(t, 1, rec.count("turn-works"))
	require.Less(t, rec.starts["turn-works"].Sub(begun), 2*time.Second)
}
