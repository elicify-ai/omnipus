package browser

// parity_s026_recording_test.go — FR-026 / S-026.1 to .7, this author's rows
// (REST). Oracles: the spec (FR-026, the message list M-46/M-47/M-58, the
// scenario table S-026.1–.7) — never the recording
// code's own behaviour. Where a row says the video plays, is as long as the
// run and shows the page changing, this REST level asserts what a result and
// the folder can show (the file exists, holds data, the pictures stay the
// first path); the play, length and picture-change judgement is the hands-on
// row's subject and is named in REPORT.md as not drivable here.
//
// The video source is not built yet on this branch (a stub answers every
// video request), so S-026.2 and S-026.4 are RED for exactly that reason:
// the spec requires video:true to work on macOS with the live view closed.
//
// Planted mistake per row is named above each test.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// parityS026RecordingsDir returns the one recordings folder of the working
// folder, or fails: a row that recorded must have left exactly one.
func parityS026RecordingsDir(t *testing.T, home string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, "recordings"))
	require.NoError(t, err, "the working folder must hold the recordings folder; err: %v", err)
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	require.Len(t, dirs, 1, "exactly one recording folder; got: %v", dirs)
	return filepath.Join(home, "recordings", dirs[0])
}

// parityS026Pictures lists the picture files of a recording folder.
func parityS026Pictures(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	require.NoError(t, err, "the recording folder must be readable; err: %v", err)
	var pics []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasSuffix(name, ".jpg") {
			pics = append(pics, name)
		}
	}
	return pics
}

// parityS026StepsMD reads a recording folder's steps.md.
func parityS026StepsMD(t *testing.T, folder string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "steps.md"))
	require.NoError(t, err, "steps.md must exist in the recording folder; err: %v", err)
	return string(data)
}

// parityS026VideoRegistry is the video rows' registry: the browser has the
// REAL capture extension seeded (ExtensionDir + ExtensionID), the live view
// enabled, a shared Chrome carrying that extension, and the capture starter
// the recording's video path calls — without all four the start call is
// refused with "capture extension not seeded" and S-026.2/.4 can never run. No gateway
// runs in this package, so the ingest server of webrtc_ingest_repro_test.go
// stands in for it. The ordinary rows stay on
// parityS050Registry: S-026.3's oracle (video refused, M-47) needs a browser
// with NO live view.
func parityS026VideoRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager, string) {
	t.Helper()
	skipBrowserInCI(t)
	exe := requireBrowserOrFail(t)
	ext, err := captureext.Seed(t.TempDir())
	require.NoError(t, err, "seeding the capture extension; err: %v", err)
	coord, _ := spikeLaunchChrome(t, "s026-video", exe, ext)
	cfg := parityCfg(t)
	cfg.ExtensionDir, cfg.ExtensionID, cfg.LiveViewEnabled = ext, captureext.ExtensionID, true
	home := t.TempDir()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr, err := registerToolsForTest(t, registry, cfg, ssrf, true, home, true)
	require.NoError(t, err, "registering the video rows' tools; err: %v", err)
	mgr.AttachSharedChrome(coord, testKey)
	SetCaptureStarter(func(ctx context.Context, m *BrowserManager, tabSet string) (*CaptureSession, error) {
		ingest := &reproIngestServer{logf: t.Logf}
		in := httptest.NewServer(http.HandlerFunc(ingest.handle))
		t.Cleanup(in.Close)
		cs, err := m.EnsureCaptureSessionForPanel(tabSet, func() (*CaptureSession, error) {
			return NewCaptureSession(m, "s026", tabSet, webrtc.Config{}, func(string, []byte) {}, t.Logf)
		})
		if err != nil {
			return nil, err
		}
		ingest.setSession(cs)
		_, err = cs.Start(ctx, "ws"+strings.TrimPrefix(in.URL, "http"))
		return cs, err
	})
	t.Cleanup(func() {
		captureStarter.Store(nil)
		mgr.Shutdown()
		// The shutdown can leave a note for the next result of the same chat and agent.
		recordingNotes(context.Background(), turnScope{mgr: mgr, key: testKey, home: testOwner})
	})
	return registry, mgr, home
}

// TestParity_S026_1_StepsPicturesAndTheFolder — recording started; navigate,
// fill a form, click, then record: stop → steps.md with three entries and
// times; three pictures; the result names the folder.
//
// Planted mistake that turns it red: no steps.md or pictures, actions without
// their entry or time, or a stop result that does not name the folder.
func TestParity_S026_1_StepsPicturesAndTheFolder(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.False(t, start.IsError, "record: start must succeed; got: %s", start.ForLLM)

	parityNavigate(t, registry, pages.MainURL("/form"))
	res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#f-name", "text": "Mia"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the fill must succeed; got: %s", res.ForLLM)
	res = parityExec(t, registry, "browser_click", map[string]any{"text": "Send"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)

	stop := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.NotNil(t, stop)
	require.False(t, stop.IsError, "record: stop must succeed; got: %s", stop.ForLLM)
	require.Contains(t, stop.ForLLM, "recordings/",
		"the result names the folder (FR-030's path form); got: %s", stop.ForLLM)

	folder := parityS026RecordingsDir(t, home)
	steps := parityS026StepsMD(t, folder)
	for _, tool := range []string{"browser_navigate", "browser_type", "browser_click"} {
		require.Contains(t, steps, tool,
			"steps.md carries an entry per action with the tool's name (FR-026); got: %s", steps)
	}
	require.Regexp(t, `\d{1,2}:\d{2}`, steps,
		"every entry carries its time (FR-026: time per action); got: %s", steps)

	pics := parityS026Pictures(t, folder)
	require.Len(t, pics, 3,
		"one picture of the visible part after every action — three actions, three pictures (FR-026); got: %v", pics)
}

// TestParity_S026_2_VideoTrue_WebmOfTheRun — Linux or macOS, live view
// closed; the same run with video: true → the folder also holds video.webm,
// made from the live-view picture without anyone opening the live view.
//
// The video is built from the live-view picture without anyone opening the
// live view; the parity manager carries the picture driver it needs (the
// video registry helper below), so the start call must succeed.
//
// Planted mistake: video:true is silently ignored (no video.webm), or the
// video makes a second picture path.
func TestParity_S026_2_VideoTrue_WebmOfTheRun(t *testing.T) {
	registry, _, home := parityS026VideoRegistry(t)
	pages := parityPages(t)

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start", "video": true})
	require.NotNil(t, start)
	require.False(t, start.IsError,
		"S-026.2: on macOS with the live view closed, video: true must record (FR-026); got: %s", start.ForLLM)

	parityNavigate(t, registry, pages.MainURL("/a"))
	parityNavigate(t, registry, pages.MainURL("/b"))

	stop := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.NotNil(t, stop)
	require.False(t, stop.IsError, "record: stop must succeed; got: %s", stop.ForLLM)

	folder := parityS026RecordingsDir(t, home)
	info, err := os.Stat(filepath.Join(folder, "video.webm"))
	require.NoError(t, err,
		"the folder holds video.webm (FR-026: made from the live-view picture); err: %v", err)
	require.Greater(t, info.Size(), int64(0), "video.webm must hold data")
	require.NotEmpty(t, parityS026Pictures(t, folder),
		"the pictures stay the first path — the video is no second picture path (FR-026)")

	// That the video plays, is as long as the run (at most 2 s off) and shows
	// the page changing is judged on the recording itself — the hands-on row
	// of the UAT plan watches it; this level pins that the file exists and
	// holds the run's data. Named in REPORT.md as the legs not drivable here.
}

// TestParity_S026_3_LiveViewOff_VideoRefusedM47_NoFolder — live view switched
// off; record: start with video: true → refused with M-47; no folder.
//
// The parity manager has no live view attached (and none switched on), so
// video cannot work here — the refusal M-47 names it, and the working folder
// stays without a recordings folder.
//
// Planted mistake: the recording starts anyway and drops the video later, or
// an empty folder is left behind.
func TestParity_S026_3_LiveViewOff_VideoRefusedM47_NoFolder(t *testing.T) {
	registry, _, home := parityS050Registry(t)

	res := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start", "video": true})
	wantRefusal(t, res, "browser_screenshot",
		"video needs the live view, which is not available here:")

	_, err := os.Stat(filepath.Join(home, "recordings"))
	require.True(t, errors.Is(err, os.ErrNotExist),
		"no folder (S-026.3) — the refusal must leave the working folder as it was; stat err: %v", err)
}

// TestParity_S026_4_TurnEndClosesTheRecording — recording runs; the turn ends
// without stop → the folder is complete, the video plays.
//
// The recording (with video) runs before the turn ends; the turn's end closes
// and finalises what the recording opened.
//
// Planted mistake: the recording is lost or left open at the turn's end, or
// steps.md is not finalised.
func TestParity_S026_4_TurnEndClosesTheRecording(t *testing.T) {
	registry, mgr, home := parityS026VideoRegistry(t)
	pages := parityPages(t)

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start", "video": true})
	require.NotNil(t, start)
	require.False(t, start.IsError,
		"S-026.4: the recording (with video) must run before the turn ends; got: %s", start.ForLLM)

	parityNavigate(t, registry, pages.MainURL("/a"))

	// The turn ends: every manager's EndTurn closes what the turn opened —
	// the recording among it.
	mgr.EndTurn(parityTurnID)

	folder := parityS026RecordingsDir(t, home)
	require.NotEmpty(t, parityS026StepsMD(t, folder), "steps.md is complete")
	require.NotEmpty(t, parityS026Pictures(t, folder), "the pictures are kept")
	info, err := os.Stat(filepath.Join(folder, "video.webm"))
	require.NoError(t, err, "the video is kept and finalised; err: %v", err)
	require.Greater(t, info.Size(), int64(0), "video.webm must hold data")
}

// TestParity_S026_5_PersonDrivesFor5s_NoPictureAndTheGapIsNoted — recording
// runs; a person drives for 5 s → no picture of that time; the gap is noted
// in steps.md (FR-026: "While a person drives, nothing is recorded; steps.md
// notes the gap.").
//
// The video half of the row ("no video of that time") belongs to a run with
// video, whose forcing is S-026.2's; this row drives the recording-level
// contract that holds everywhere: while a person drives, nothing is recorded
// and steps.md notes the gap. The note's exact wording is the implementer's —
// the spec fixes only that the gap is noted and names whose it was, so the
// final steps.md must carry a note naming the person.
//
// Planted mistake: pictures are taken while the person drives, or steps.md
// stays silent about the gap.
func TestParity_S026_5_PersonDrivesFor5s_NoPictureAndTheGapIsNoted(t *testing.T) {
	registry, mgr, home := parityS050Registry(t)
	pages := parityPages(t)

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.False(t, start.IsError, "record: start must succeed; got: %s", start.ForLLM)

	parityNavigate(t, registry, pages.MainURL("/a"))

	// The person takes the wheel over the set this turn records, for five
	// seconds. Nothing is recorded then — the picture count must not move.
	require.True(t, mgr.Live().TakeControl(testSessionID, "human-viewer"),
		"the person must take the wheel")
	time.Sleep(5 * time.Second)
	folder := parityS026RecordingsDir(t, home)
	picsDuringHold := parityS026Pictures(t, folder)
	require.Len(t, picsDuringHold, 1,
		"no picture of the person's time — only the action before the hold; got: %v", picsDuringHold)

	// The wheel goes back; the recording continues with the agent's actions.
	mgr.Live().ReleaseControl(testSessionID, "human-viewer")
	mgr.Live().ReleaseAllStoodDown()
	parityNavigate(t, registry, pages.MainURL("/b"))

	stop := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.NotNil(t, stop)
	require.False(t, stop.IsError, "record: stop must succeed; got: %s", stop.ForLLM)

	require.Len(t, parityS026Pictures(t, folder), 2,
		"exactly the agent's own actions are recorded — one before the hold, one after; got: %v",
		parityS026Pictures(t, folder))
	steps := strings.ToLower(parityS026StepsMD(t, folder))
	require.Contains(t, steps, "person",
		"steps.md notes the gap and whose it was (FR-026: the gap is noted); got: %s", steps)
}

// TestParity_S026_6_LimitSetTo3Pictures_M46OnTheNextResult — the limit is set
// to 3 pictures in the test; a fourth action → M-46; three pictures kept.
//
// The row's trigger is the fourth action; whether M-46 rides the result of
// the action that took the last picture or the next one is delivery timing
// the spec leaves open ("the next result says …"), so the note must appear on
// one of the results the row's window produces — never on none.
//
// Planted mistake: the recording keeps running past the limit, or no result
// ever says the recording stopped and where it is kept.
func TestParity_S026_6_LimitSetTo3Pictures_M46OnTheNextResult(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)

	old := maxRecordedPictures
	maxRecordedPictures = 3
	t.Cleanup(func() { maxRecordedPictures = old })

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.False(t, start.IsError, "record: start must succeed; got: %s", start.ForLLM)

	// Three actions take three pictures — the limit. The fourth action runs
	// while the recording has stopped; M-46 arrives on a result in that
	// window (the third's, the fourth's or the next one after it). The fifth
	// is a RECORDED action, not a bare read: a get_text without a locator is
	// refused outright, and a read alone is no action the recording follows
	// (S-026.6).
	parityNavigate(t, registry, pages.MainURL("/a"))
	parityNavigate(t, registry, pages.MainURL("/b"))
	third := parityExec(t, registry, "browser_navigate", map[string]any{"url": pages.MainURL("/form")})
	require.NotNil(t, third)
	fourth := parityExec(t, registry, "browser_type", map[string]any{"selector": "#f-name", "text": "Mia"})
	require.NotNil(t, fourth)
	fifth := parityExec(t, registry, "browser_click", map[string]any{"text": "Send"})
	require.NotNil(t, fifth)

	sawM46 := strings.Contains(third.ForLLM, "the recording stopped: 3 pictures reached") ||
		strings.Contains(fourth.ForLLM, "the recording stopped: 3 pictures reached") ||
		strings.Contains(fifth.ForLLM, "the recording stopped: 3 pictures reached")
	require.True(t, sawM46,
		"M-46 must say the recording stopped, with the limit that was reached (spec §Messages); saw: %q / %q / %q",
		third.ForLLM, fourth.ForLLM, fifth.ForLLM)
	sawKept := strings.Contains(third.ForLLM, "It is kept in") ||
		strings.Contains(fourth.ForLLM, "It is kept in") ||
		strings.Contains(fifth.ForLLM, "It is kept in")
	require.True(t, sawKept,
		"M-46 says where the recording is kept (spec §Messages); saw: %q / %q / %q",
		third.ForLLM, fourth.ForLLM, fifth.ForLLM)

	folder := parityS026RecordingsDir(t, home)
	require.Len(t, parityS026Pictures(t, folder), 3,
		"three pictures kept (S-026.6); got: %v", parityS026Pictures(t, folder))
}

// TestParity_S026_7_AlreadyRunning_M58 — a recording runs; screenshot
// record: start again → refused with M-58.
//
// Planted mistake: a second recording starts over the first, or the refusal
// does not name the running folder.
func TestParity_S026_7_AlreadyRunning_M58(t *testing.T) {
	registry, _, _ := parityS050Registry(t)
	pages := parityPages(t)

	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.False(t, start.IsError, "record: start must succeed; got: %s", start.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/a"))

	res := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	wantRefusal(t, res, "browser_screenshot",
		"a recording is already running in", "Stop it first.")

	// The refusal must not have stopped the running one: it still answers
	// stop with its folder.
	halt := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.NotNil(t, halt)
	require.False(t, halt.IsError, "the first recording is untouched and stops normally; got: %s", halt.ForLLM)
	require.Contains(t, halt.ForLLM, "recordings/",
		"the stop names the folder under recordings/; got: %s", halt.ForLLM)
}

// TestParity_S026_8_NoRecordingRunning_Refused_NoFolderNoPicture: with no
// recording running, `video: true` alone is refused with M-84 and
// `record: "stop"` is refused with M-85 (spec S-026.8, two cases) — and
// neither call leaves a recordings folder or a picture behind.
//
// Planted mistake: a video that starts without a start, a stop that
// "succeeds" doing nothing visible, or a refusal that still created the
// folder.
func TestParity_S026_8_NoRecordingRunning_Refused_NoFolderNoPicture(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)
	parityNavigate(t, registry, pages.MainURL("/a"))

	t.Run("video without a start", func(t *testing.T) {
		res := parityExec(t, registry, "browser_screenshot", map[string]any{"video": true})
		wantRefusal(t, res, "browser_screenshot",
			`video needs record: "start"`, "Nothing was done")
	})

	t.Run("stop while none runs", func(t *testing.T) {
		res := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
		wantRefusal(t, res, "browser_screenshot",
			"no recording is running", "Nothing was done")
	})

	// No folder, no picture: the working folder holds no recordings folder
	// and no picture file after the two refusals.
	_, statErr := os.Stat(filepath.Join(home, "recordings"))
	require.True(t, errors.Is(statErr, os.ErrNotExist),
		"no recordings folder was made; stat err: %v", statErr)
	entries, err := os.ReadDir(home)
	require.NoError(t, err, "reading the working folder; err: %v", err)
	for _, e := range entries {
		require.NotEqual(t, "recordings", e.Name(),
			"no recordings folder was made")
		require.False(t, strings.HasSuffix(e.Name(), ".jpg") || strings.HasSuffix(e.Name(), ".webm"),
			"no picture or video was written; found: %s", e.Name())
	}
}
