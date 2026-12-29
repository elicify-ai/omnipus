package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
)

// chromeWithScrollBars returns a program that starts Chrome as usual, but shows the
// scroll bars that Chrome leaves out when it has no window.
func chromeWithScrollBars(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script in front of Chrome")
	}
	start := filepath.Join(t.TempDir(), "chrome")
	script := fmt.Sprintf(`#!/bin/sh
for option do
	shift
	[ "$option" = --hide-scrollbars ] || set -- "$@" "$option"
done
exec '%s' "$@"
`, requireBrowserOrFail(t))
	require.NoError(t, os.WriteFile(start, []byte(script), 0o700))
	return start
}

// The size of a page without its scroll bar is what a request for its picture names, but
// Chrome records the page with the bar. So clicks are mapped with the whole width: with
// the smaller one they would land beside the target, most of all at the right edge.
func TestClickInANewTabHitsWhatThePictureShowsNextToAScrollBar(t *testing.T) {
	skipBrowserInCI(t)
	const bar = 15
	site := sharedBrowserHTML(t, `<style>::-webkit-scrollbar{width:15px;background:#00f}
body{margin:0;height:4000px;background:#fff}
#target{position:fixed;top:0;bottom:0;right:45px;width:10px;background:#f00}</style><div id="target"></div><script>
addEventListener('mousedown', e => { window.hit = [e.clientX] })
let n = 0; setInterval(() => { target.style.opacity = ++n % 2 ? 1 : .99 }, 30) // the recording needs new pictures</script>`)
	chrome := chromeWithScrollBars(t)
	extension, err := captureext.Seed(t.TempDir())
	require.NoError(t, err)
	coordinator, _ := spikeLaunchChrome(t, "scroll-bar", chrome, extension)
	if coordinator.LoadedExtensionID() != captureext.ExtensionID {
		_, err = coordinator.LoadExtension(t.Context())
		require.NoError(t, err)
	}
	mgr, err := NewBrowserManager(BrowserConfig{
		Enabled: true, Headless: true, TakeControlEnabled: true, PageTimeout: 30 * time.Second,
		ExecPath: chrome, ExtensionDir: extension, ExtensionID: captureext.ExtensionID, TrustPathChrome: true,
	}, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coordinator, browserTestKey("scroll-bar"))
	t.Cleanup(mgr.Shutdown)

	sharedBrowserTab(t, mgr)
	viewer := attachSharedBrowserViewer(t, mgr, "panel")
	_, err = viewer.live.SetViewportContext(t.Context(), testSessionID, 1000, 700, 1)
	require.NoError(t, err)
	lv, ok := viewer.live.lookup(testSessionID)
	require.True(t, ok)
	cs, _ := adapterFixture(t)
	cs.mgr, cs.panelSessionID = mgr, lv.sessionID
	mgr.captureMu.Lock()
	mgr.captures = map[string]*CaptureSession{lv.sessionID: cs}
	mgr.captureMu.Unlock()
	_, _, err = cs.BindIngestRecaptureContext(t.Context(), func(string, *string, int, int, int) error { return nil },
		func(context.Context, CaptureFrameState, func() bool) error { return nil }, func() {})
	require.NoError(t, err)

	opened, err := mgr.openTab(t.Context(), testSessionID)
	require.NoError(t, err)
	page := opened.entry.ctx
	require.NoError(t, viewer.live.RefreshCaptureFrameContext(t.Context(), lv.sessionID, cs))
	require.NoError(t, runTab(page, tabStep(chromedp.Navigate(site))))
	var size struct{ Inner, Client, Target float64 }
	sharedBrowserRead(t, page, `({Inner: innerWidth, Client: document.documentElement.clientWidth, Target: target.getBoundingClientRect().left + 5})`, &size)
	require.InDelta(t, bar, size.Inner-size.Client, 0, "the page must have a scroll bar that takes room")
	var frame CaptureFrameState
	require.Eventually(t, func() bool { frame = cs.FrameState(); return frame.Width == int(size.Client) }, 10*time.Second, 20*time.Millisecond,
		"the request for the picture of the page must come")

	root, ok := coordinator.RootContext()
	require.True(t, ok)
	recorder, stop := chromedp.NewContext(root)
	defer stop()
	require.NoError(t, runTab(recorder, tabStep(chromedp.Navigate("chrome-extension://"+captureext.ExtensionID+"/encoder.html"))))
	require.NoError(t, runTab(page, focusedTabActions()...))
	var picture struct {
		Width, Height, Target float64
		Bar                   bool
	}
	// The same recording as the live view starts, and where its picture shows the target.
	require.NoError(t, runTab(recorder, evaluateScript(fmt.Sprintf(`(async () => {
	const tab = (await chrome.tabs.query({})).find(t => (t.url || '').startsWith(%q))
	const id = await chrome.tabCapture.getMediaStreamId({targetTabId: tab.id})
	const size = budgetedCaptureDims(%d, %d, 1)
	const stream = await navigator.mediaDevices.getUserMedia({video: {mandatory: {chromeMediaSource: 'tab', chromeMediaSourceId: id,
		minWidth: size.w, maxWidth: size.w, minHeight: size.h, maxHeight: size.h, minFrameRate: 15, maxFrameRate: 30}}})
	const video = document.createElement('video')
	video.muted = true
	video.srcObject = stream
	await video.play()
	const w = video.videoWidth, h = video.videoHeight, g = new OffscreenCanvas(w, h).getContext('2d', {willReadFrequently: true})
	const found = {Width: w, Height: h, Target: 0, Bar: false}
	for (let i = 0; i < 100 && !(found.Target && found.Bar); i++) {
		await new Promise(r => setTimeout(r, 50))
		g.drawImage(video, 0, 0)
		const line = g.getImageData(0, h >> 1, w, 1).data, red = []
		for (let x = 0; x < w; x++) {
			const [r, gr, b] = line.slice(4 * x, 4 * x + 3)
			if (r > 180 && gr < 90 && b < 90) red.push(x)
			if (b > 180 && gr < 90 && r < 90) found.Bar = true
		}
		if (red.length) found.Target = (red[0] + red[red.length - 1] + 1) / 2
	}
	stream.getTracks().forEach(t => t.stop())
	return found
})()`, site, frame.Width, frame.Height), &picture, chromedp.EvalAwaitPromise)))
	require.NotZero(t, picture.Target, "the picture must show the target")
	require.True(t, picture.Bar, "the picture shows the scroll bar, too")

	viewer.click(t, LiveInput{Button: "left", HasXY: true, X: picture.Target, Y: picture.Height / 2, ReceivedAt: time.Now(),
		CaptureWidth: picture.Width, CaptureHeight: picture.Height, TabID: sharedViewerInputTabID(t, mgr, testSessionID)})
	var hit []float64
	sharedBrowserWait(t, page, `window.hit || []`, &hit, func() bool { return len(hit) == 1 }, "the click must reach the page")
	t.Logf("page %v wide, %v without the bar; picture %vx%v shows the target at %v; target at %v, clicked at %v",
		size.Inner, size.Client, picture.Width, picture.Height, picture.Target, size.Target, hit[0])
	require.InDelta(t, size.Target, hit[0], 2)
}
