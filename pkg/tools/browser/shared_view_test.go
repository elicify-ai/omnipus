package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedView_PhoneSurvivesLiveClickAndScroll(t *testing.T) {
	reg, mgr := newSharedBrowserPage(t)
	site := sharedBrowserHTML(t, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
<style>
body { margin: 0; height: 2400px }
button { display: none; position: absolute; left: 140px; top: 160px; width: 100px; height: 60px }
@media (max-width: 600px) { button { display: block } }
</style>
<button id="phone-menu">Menu</button><output id="wheel-result">Waiting for wheel</output>
<script>
document.addEventListener('click', event => { document.body.dataset.clicked = event.target.id; });
document.body.addEventListener('wheel', event => {
  document.body.dataset.delta = event.deltaY;
  document.querySelector('#wheel-result').textContent = 'Wheel moved ' + event.deltaY + ' pixels';
}, {passive: false});
</script>`)
	sharedBrowserCall(t, reg, "browser_navigate", map[string]any{
		"url": site, "view": map[string]any{"preset": "phone"},
	})
	viewer := attachSharedBrowserViewer(t, mgr, "phone-viewer")
	tab := sharedBrowserTab(t, mgr)
	read := func() []int {
		var state []int
		sharedBrowserRead(t, tab, `[innerWidth, innerHeight, +matchMedia('(pointer:coarse)').matches]`, &state)
		return state
	}
	// FR-012's phone preset is 390 × 844 CSS pixels with touch.
	phone := []int{390, 844, 1}
	require.Equal(t, phone, read(), "phone preset before live input")
	// The preview is half-size; the fixture button's centre is (190, 190) in CSS pixels.
	in := LiveInput{TabID: sharedViewerInputTabID(t, mgr, testSessionID), HasXY: true, X: 95, Y: 95, CaptureWidth: 195, CaptureHeight: 422, Button: "left"}
	viewer.click(t, in)
	var target string
	sharedBrowserRead(t, tab, `document.body.dataset.clicked || ''`, &target)
	require.Equal(t, "phone-menu", target, "click from the scaled preview must reach the phone-only button")
	require.Equal(t, phone, read(), "phone preset after the click")

	in.Kind, in.Button, in.DeltaY = "wheel", "", 300
	viewer.send(t, in)
	// Call the agent tool straight after the wheel, before waiting for scroll to settle.
	got := sharedBrowserCall(t, reg, "browser_get_text", map[string]any{"selector": "#wheel-result"})
	require.Equal(t, "Wheel moved 300 pixels", decodeJSON(t, got.ForLLM)["text"], "the agent reads the real wheel event in the phone view")
	var scroll []int
	sharedBrowserWait(t, tab, `[scrollY, +(document.body.dataset.delta || 0)]`, &scroll, func() bool {
		return len(scroll) == 2 && scroll[0] > 0 && scroll[1] == 300
	}, "the page must receive the 300-pixel wheel event and scroll")
	require.Equal(t, phone, read(), "phone preset after scrolling")
}

func newSharedBrowserPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	cfg := parityCfg(t)
	cfg.TakeControlEnabled = true
	reg := tools.NewToolRegistry()
	mgr, err := registerToolsForTest(t, reg, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}), true, t.TempDir(), true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return reg, mgr
}

func sharedBrowserHTML(t *testing.T, body string) string {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("serve fixture page: %v", err)
		}
	}))
	t.Cleanup(site.Close)
	return site.URL
}

func sharedBrowserCall(t *testing.T, reg *tools.ToolRegistry, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	res := parityExec(t, reg, name, args)
	require.NotNil(t, res, "%s returned no result", name)
	require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
	require.Nil(t, res.Deferred, "%s was deferred: %s", name, res.ForLLM)
	return res
}

func sharedBrowserTab(t *testing.T, mgr *BrowserManager) context.Context {
	t.Helper()
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err, "read the shared tab")
	return tab
}

func sharedBrowserRead(t *testing.T, tab context.Context, script string, dst any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	require.NoError(t, runTab(ctx, evaluateScript(script, dst)), "read fixture page: %s", script)
}

func sharedBrowserWait(t *testing.T, tab context.Context, script string, dst any, satisfied func() bool, message string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		require.NoError(t, runTab(ctx, evaluateScript(script, dst)), "read fixture while waiting: %s", message)
		if satisfied() {
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("%s; last page state: %v", message, dst)
		}
	}
}

type sharedBrowserViewer struct {
	live *LiveViewRegistry
	id   string
}

func attachSharedBrowserViewer(t *testing.T, mgr *BrowserManager, id string) sharedBrowserViewer {
	t.Helper()
	v := sharedBrowserViewer{mgr.Live(), id}
	require.NoError(t, v.live.Attach(testSessionID, id, func(string) {}, func([]Tab, int) {}), "attach viewer %s", id)
	t.Cleanup(func() { v.live.Detach(testSessionID, id) })
	return v
}

func sharedViewerInputTabID(t *testing.T, mgr *BrowserManager, sid string) string {
	t.Helper()
	tabs, active, err := mgr.ListTabs(sid)
	require.NoError(t, err, "the test panel must have a visible tab")
	require.GreaterOrEqual(t, active, 0, "the test panel must have a selected tab")
	require.Less(t, active, len(tabs), "the selected tab must be listed")
	require.NotEmpty(t, tabs[active].ID, "the selected tab must have a public ID")
	return tabs[active].ID
}

func (v sharedBrowserViewer) send(t *testing.T, in LiveInput) {
	t.Helper()
	require.NoError(t, v.live.Input(testSessionID, v.id, in), "live input %s from %s", in.Kind, v.id)
}

func (v sharedBrowserViewer) click(t *testing.T, in LiveInput) {
	t.Helper()
	in.Kind = "mouse_down"
	v.send(t, in)
	in.Kind = "mouse_up"
	v.send(t, in)
}
