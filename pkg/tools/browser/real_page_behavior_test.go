package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// These tests check what an input does to a real page, not what was sent.

// openRealPage opens a page with the given body in a real browser.
func openRealPage(t *testing.T, agentID, body string) (*BrowserManager, context.Context) {
	t.Helper()
	skipIfNoBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><html><body>" + body + "</body></html>"))
	}))
	t.Cleanup(srv.Close)
	mgr, _ := newUATReproManager(t, agentID)
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(tab, 60*time.Second)
	t.Cleanup(cancel)
	require.NoError(t, runTab(ctx, tabStep(chromedp.Navigate(srv.URL))))
	return mgr, ctx
}

// sendLiveInput performs the inputs the way the live view does.
func sendLiveInput(t *testing.T, ctx context.Context, inputs ...LiveInput) {
	t.Helper()
	for _, in := range inputs {
		action, err := buildInputAction(in)
		require.NoError(t, err)
		require.NoError(t, runTab(ctx, action), "input %s", in.Kind)
	}
}

func readPage[T any](t *testing.T, ctx context.Context, script string) T {
	t.Helper()
	var v T
	require.NoError(t, runTab(ctx, evaluateScript(script, &v)))
	return v
}

func TestLiveInput_RealPage_WheelScrollsInEveryDirection(t *testing.T) {
	_, ctx := openRealPage(t, "wheel-page", `<div style="width:6000px;height:6000px">big</div>`)
	const position = `[Math.round(window.scrollX), Math.round(window.scrollY)]`
	type xy = [2]int
	for _, step := range []struct {
		name   string
		dx, dy float64
		want   xy
	}{
		{"down", 0, 400, xy{0, 400}},
		{"up", 0, -150, xy{0, 250}},
		{"right", 300, 0, xy{300, 250}},
		{"left", -100, 0, xy{200, 250}},
	} {
		sendLiveInput(t, ctx, LiveInput{Kind: "wheel", HasXY: true, X: 200, Y: 200, DeltaX: step.dx, DeltaY: step.dy})
		require.Eventually(t, func() bool { return readPage[xy](t, ctx, position) == step.want },
			10*time.Second, 50*time.Millisecond, "scroll %s did not reach %v, page is at %v", step.name, step.want,
			readPage[xy](t, ctx, position))
	}
}

func TestLiveInput_WheelAlwaysStatesBothDistances(t *testing.T) {
	for name, in := range map[string]LiveInput{
		"down only":     {Kind: "wheel", HasXY: true, X: 1, Y: 2, DeltaY: 5},
		"sideways only": {Kind: "wheel", HasXY: true, X: 1, Y: 2, DeltaX: -5},
	} {
		t.Run(name, func(t *testing.T) {
			action, err := buildInputAction(in)
			require.NoError(t, err)
			session := &recordingExecutor{}
			require.NoError(t, action.Do(context.Background(), session))
			require.Equal(t, []string{"Input.dispatchMouseEvent"}, session.methods)
			raw, err := json.Marshal(session.params[0])
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, json.Unmarshal(raw, &sent))
			require.Equal(t, "mouseWheel", sent["type"])
			require.Equal(t, in.DeltaX, sent["deltaX"], "sent: %s", raw)
			require.Equal(t, in.DeltaY, sent["deltaY"], "sent: %s", raw)
		})
	}
}

func TestEvaluate_RealPage_NoValueIsANormalResult(t *testing.T) {
	mgr, ctx := openRealPage(t, "no-value-page", `<p>text</p>`)
	tool := &EvaluateTool{res: newFixedResolver(mgr), executeEnabled: true}
	for script, note := range map[string]bool{
		"null": false, "undefined": true, "void 0": true, "(() => {})()": true,
	} {
		out := decodeToolJSON(t, tool.Execute(context.Background(), map[string]any{"js": script}))
		value, present := out["result"]
		require.True(t, present, script)
		require.Nil(t, value, script)
		_, hasNote := out["note"]
		require.Equal(t, note, hasNote, "script %q answered %v", script, out)
	}

	// The same for the program's own scripts: null is the zero value.
	text := "before"
	require.NoError(t, runTab(ctx, evaluateScript("null", &text)))
	list := []string{"before"}
	require.NoError(t, runTab(ctx, evaluateScript("null", &list)))
	require.Empty(t, list)
	require.NoError(t, runTab(ctx, evaluateScript("undefined", nil)))
}

func windowOfTab(t *testing.T, tab context.Context) browser.WindowID {
	t.Helper()
	var id browser.WindowID
	require.NoError(t, runTab(tab, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		w, err := cdp.Call(ctx, s, browser.GetWindowForTarget, browser.GetWindowForTargetParams{})
		if err == nil {
			id = w.WindowID
		}
		return err
	})))
	return id
}

func TestOpenTab_RealPage_NewTabStaysInTheSameWindow(t *testing.T) {
	mgr, first := openRealPage(t, "one-window", `<button id="b" onclick="window.open('about:blank')">open</button>`)
	window := windowOfTab(t, first)

	_, err := mgr.OpenTab(testSessionID)
	require.NoError(t, err)
	second, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	require.False(t, sameChromedpContext(first, second))
	require.Equal(t, window, windowOfTab(t, second), "the new tab opened in another window")
	require.Equal(t, "visible", readPage[string](t, second, `document.visibilityState`))
}

// TestOpenTab_RealPage_PictureFollowsTheNewTab keeps the live view running
// while a second tab opens: the capture films the visible tab of the window,
// so a tab in a window of its own would leave the picture on the old one.
func TestOpenTab_RealPage_PictureFollowsTheNewTab(t *testing.T) {
	if os.Getenv("OMNIPUS_BROWSER_E2E") != "1" {
		t.Skip("set OMNIPUS_BROWSER_E2E=1 to run the live picture against a real Chrome")
	}
	execPath := requireBrowserOrFail(t)
	extDir, err := captureext.Seed(t.TempDir())
	require.NoError(t, err)
	coord, _ := spikeLaunchChrome(t, "picture-tab", execPath, extDir)
	mgr, err := NewBrowserManager(BrowserConfig{
		Enabled: true, Headless: true, PageTimeout: 30 * time.Second,
		ExecPath: execPath, ExtensionDir: extDir, ExtensionID: captureext.ExtensionID, TrustPathChrome: true,
	}, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, browserTestKey("picture-tab"))
	t.Cleanup(mgr.Shutdown)
	ingest := &reproIngestServer{logf: t.Logf}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/browser/capture-ingest", ingest.handle)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	panel := mgr.OperatorSessionID()
	cs, err := mgr.EnsureCaptureSessionForPanel(panel, func() (*CaptureSession, error) {
		return NewCaptureSession(mgr, "picture-tab", panel, webrtc.Config{StunServer: ""}, func(string, []byte) {}, t.Logf)
	})
	require.NoError(t, err)
	ingest.setSession(cs)
	t.Cleanup(cs.Stop)
	_, err = mgr.live.AttachContext(context.Background(), panel, "viewer", nil, nil, nil)
	require.NoError(t, err)
	_, err = cs.Start(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/browser/capture-ingest")
	require.NoError(t, err)
	first, firstTarget, err := mgr.activeTargetSnapshot(panel)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		frame := cs.FrameState()
		return frame.Ready && frame.TargetID == string(firstTarget) && cs.Stats().VideoPackets > 0
	}, 45*time.Second, 100*time.Millisecond, "no first picture")
	window := windowOfTab(t, first)

	_, err = mgr.OpenTab(panel)
	require.NoError(t, err)
	second, secondTarget, err := mgr.activeTargetSnapshot(panel)
	require.NoError(t, err)
	require.NotEqual(t, firstTarget, secondTarget)
	require.Equal(t, window, windowOfTab(t, second), "the new tab opened in another window")
	require.Equal(t, "visible", readPage[string](t, second, `document.visibilityState`))

	require.NoError(t, runTab(second, evaluateScript(`setInterval(() => {document.body.style.background = "hsl(" + Date.now() % 360 + ",80%,50%)"}, 50); 1`, nil)))
	require.Eventually(t, func() bool {
		frame := cs.FrameState()
		return frame.Ready && frame.TargetID == string(secondTarget)
	}, 45*time.Second, 100*time.Millisecond, "the picture did not follow to the new tab")
	before := cs.Stats().VideoPackets
	require.Eventually(t, func() bool { return cs.Stats().VideoPackets > before+20 },
		20*time.Second, 100*time.Millisecond, "the picture of the new tab stands still")
}
