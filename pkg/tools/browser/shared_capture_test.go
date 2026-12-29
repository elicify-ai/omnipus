package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/cdppipe"
)

const sharedCaptureMarker = "Shared tab capture marker"

type sharedCaptureCase struct {
	name, tool, method, param string
	args                      map[string]any
}

var sharedCaptureCases = []sharedCaptureCase{
	{"picture", "browser_screenshot", "Page.captureScreenshot", "", nil},
	{"pdf", "browser_screenshot", "Page.printToPDF", "", map[string]any{"format": "pdf"}},
	{"text", "browser_get_text", "Runtime.callFunctionOn", "this.innerText", map[string]any{"selector": "#marker"}},
	{"element", "browser_screenshot", "Page.captureScreenshot", "\"clip\"", map[string]any{"area": "element", "selector": "#tile"}},
}

func TestSharedCapture_DeliversPicturePDFAndTextDuringLiveInput(t *testing.T) {
	for _, tc := range sharedCaptureCases {
		t.Run(tc.name, func(t *testing.T) {
			reg, mgr := newSharedBrowserPage(t)
			gate := installSharedCaptureGate(mgr, tc.method, tc.param)
			pressed := make(chan string, 1)
			site := sharedCapturePage(t, pressed, "", nil)
			store := media.NewFileMediaStore()
			t.Cleanup(store.Stop)
			reg.SetMediaStore(store)
			sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": site})
			viewer := attachSharedBrowserViewer(t, mgr, "capture-viewer")
			tab := sharedBrowserTab(t, mgr)
			var ready bool
			sharedBrowserRead(t, tab, `!!document.querySelector('#mark')`, &ready)
			require.True(t, ready, "the intended input target is present before capture")
			gate.armed.Store(true)

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			var workers sync.WaitGroup
			defer func() {
				gate.release()
				cancel()
				workers.Wait()
			}()
			args := parityArgs(t, tc.args)
			result := make(chan *tools.ToolResult, 1)
			workers.Go(func() {
				call := parityAgentCtx(ctx, paritySessionKey, parityOwner, parityTurnID)
				result <- reg.ExecuteWithContext(call, tc.tool, args, "webchat", "shared-capture", nil)
			})
			select {
			case <-gate.arrived:
			case res := <-result:
				t.Fatalf("%s finished before Chrome's capture response was held: %+v", tc.tool, res)
			case <-ctx.Done():
				t.Fatalf("Chrome did not send the %s response: %v", tc.method, ctx.Err())
			}

			in := LiveInput{TabID: sharedViewerInputTabID(t, mgr, testSessionID), HasXY: true, X: 30, Y: 15, Kind: "mouse_down", Button: "left"}
			input := make(chan error, 1)
			workers.Go(func() { input <- viewer.live.InputContext(ctx, testSessionID, viewer.id, in) })
			select {
			case id := <-pressed:
				require.Equal(t, "mark", id, "the fixture received the live press before the capture could return")
			case err := <-input:
				t.Fatalf("live press finished before the fixture saw it while the capture was held: %v", err)
			case <-ctx.Done():
				t.Fatalf("the fixture did not receive the live press: %v", ctx.Err())
			}
			gate.release()
			select {
			case err := <-input:
				require.NoError(t, err, "Chrome acknowledged the concurrent live press")
			case <-ctx.Done():
				t.Fatalf("live press was not acknowledged: %v", ctx.Err())
			}
			in.Kind = "mouse_up"
			viewer.send(t, in)

			var res *tools.ToolResult
			select {
			case res = <-result:
			case <-ctx.Done():
				t.Fatalf("capture did not return after Chrome's reply was released: %v", ctx.Err())
			}
			assertSharedCapture(t, tc.name, store, res)
		})
	}
}

func TestSharedCapture_DeliversContentWithButtonAlreadyHeld(t *testing.T) {
	for _, tc := range sharedCaptureCases {
		t.Run(tc.name, func(t *testing.T) {
			reg, mgr := newSharedBrowserPage(t)
			pressed := make(chan string, 1)
			store := media.NewFileMediaStore()
			t.Cleanup(store.Stop)
			reg.SetMediaStore(store)
			sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": sharedCapturePage(t, pressed, "", nil)})
			viewer := attachSharedBrowserViewer(t, mgr, "held-capture-viewer")
			tab := sharedBrowserTab(t, mgr)
			press := LiveInput{TabID: sharedViewerInputTabID(t, mgr, testSessionID), HasXY: true, X: 30, Y: 15, Kind: "mouse_down", Button: "left"}
			viewer.send(t, press)
			var buttons int
			sharedBrowserRead(t, tab, `+(document.body.dataset.buttons || 0)`, &buttons)
			require.Equal(t, 1, buttons, "Chrome has received left-button down before the capture starts")
			call := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID)
			res := reg.ExecuteWithContext(call, tc.tool, parityArgs(t, tc.args), "webchat", "held-capture", nil)
			assertSharedCapture(t, tc.name, store, res)
			sharedBrowserRead(t, tab, `+(document.body.dataset.buttons || 0)`, &buttons)
			require.Equal(t, 1, buttons, "the button is still down after the content arrives")
			press.Kind = "mouse_up"
			viewer.send(t, press)
		})
	}
}

func TestSharedCapture_AcceptsInputDuringPageWork(t *testing.T) {
	for _, tc := range sharedCaptureCases[1:] { // PDF, text and element each have a page-side hook.
		t.Run(tc.name, func(t *testing.T) {
			reg, mgr := newSharedBrowserPage(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			var workers sync.WaitGroup
			defer func() {
				release()
				cancel()
				workers.Wait()
			}()

			pressWriting, nextWriting := make(chan struct{}), make(chan struct{})
			markPress := sync.OnceFunc(func() { close(pressWriting) })
			markNext := sync.OnceFunc(func() { close(nextWriting) })
			installSharedCaptureTrace(mgr, func(format string, args ...any) {
				if !strings.HasPrefix(format, "->") || len(args) != 1 {
					return
				}
				raw, _ := args[0].([]byte)
				if bytes.Contains(raw, []byte(`"method":"Input.dispatchMouseEvent"`)) && bytes.Contains(raw, []byte(`"type":"mousePressed"`)) {
					markPress()
				}
				if bytes.Contains(raw, []byte(`"method":"Browser.getVersion"`)) {
					select {
					case <-pressWriting:
						markNext()
					default:
					}
				}
			})
			pressed := make(chan string, 1)
			enter := sync.OnceFunc(func() { close(inside) })
			site := sharedCapturePage(t, pressed, tc.name, func() {
				enter()
				<-resume
			})
			store := media.NewFileMediaStore()
			t.Cleanup(store.Stop)
			reg.SetMediaStore(store)
			sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": site})
			viewer := attachSharedBrowserViewer(t, mgr, "page-work-viewer")
			tab := sharedBrowserTab(t, mgr)
			callArgs := parityArgs(t, tc.args)
			result := make(chan *tools.ToolResult, 1)
			workers.Go(func() {
				result <- reg.ExecuteWithContext(parityAgentCtx(ctx, paritySessionKey, parityOwner, parityTurnID),
					tc.tool, callArgs, "webchat", "page-work-capture", nil)
			})
			select {
			case <-inside:
			case res := <-result:
				t.Fatalf("%s returned before the fixture entered its page-side hook: %+v", tc.name, res)
			case <-ctx.Done():
				t.Fatalf("%s never entered its page-side hook: %v", tc.name, ctx.Err())
			}

			press := LiveInput{TabID: sharedViewerInputTabID(t, mgr, testSessionID), HasXY: true, X: 30, Y: 15, Kind: "mouse_down", Button: "left"}
			input := make(chan error, 1)
			workers.Go(func() { input <- viewer.live.InputContext(ctx, testSessionID, viewer.id, press) })
			select {
			case <-pressWriting:
			case <-ctx.Done():
				t.Fatalf("no live press was dispatched during %s page work: %v", tc.name, ctx.Err())
			}
			// The trace fires before each pipe write. The next command on the same
			// lane proves the press was written before we unblock the renderer.
			barrier := make(chan error, 1)
			workers.Go(func() {
				_, err := cdp.Call(ctx, chromedp.FromContext(tab).Browser, browser.GetVersion, cdp.Empty{})
				barrier <- err
			})
			select {
			case <-nextWriting:
			case <-ctx.Done():
				t.Fatalf("Chrome's write lane did not advance past the live press: %v", ctx.Err())
			}
			release()
			// Synchronous page work can stall DOM event handling. Once it unwinds,
			// prove that Chrome accepted the queued input and the actual target got it.
			require.NoError(t, <-barrier, "Chrome acknowledged the command after the press")
			require.NoError(t, <-input, "Chrome acknowledged the concurrent live press")
			select {
			case id := <-pressed:
				require.Equal(t, "mark", id, "the page saw the same press on the intended target")
			case <-ctx.Done():
				t.Fatalf("no browser press reached the fixture after releasing %s: %v", tc.name, ctx.Err())
			}
			assertSharedCapture(t, tc.name, store, <-result)
			press.Kind = "mouse_up"
			viewer.send(t, press)
		})
	}
}

func assertSharedCapture(t *testing.T, name string, store *media.FileMediaStore, res *tools.ToolResult) {
	t.Helper()
	require.NotNil(t, res)
	require.False(t, res.IsError, "%s must be delivered despite live input: %s", name, res.ForLLM)
	require.Nil(t, res.Deferred, "%s must not be deferred", name)
	switch name {
	case "picture", "element":
		require.Len(t, res.Media, 1, "the agent must receive the screenshot attachment")
		path, err := store.Resolve(res.Media[0])
		require.NoError(t, err)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		im, err := jpeg.Decode(bytes.NewReader(raw))
		require.NoError(t, err, "decode the delivered screenshot")
		b := im.Bounds()
		want := "red"
		if name == "element" {
			require.Equal(t, 96, b.Dx(), "the picture width is the fixture tile's CSS width")
			require.Equal(t, 48, b.Dy(), "the picture height is the fixture tile's CSS height")
			want = "blue"
		}
		r, g, blue, _ := im.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
		require.Equal(t, want, sharedBrowserPrimary(byte(r>>8), byte(g>>8), byte(blue>>8)), "screenshot shows the %s fixture content", name)
	case "pdf":
		fields := decodeJSON(t, res.ForLLM)
		require.Equal(t, float64(1), fields["pages"], "fixture fits on one printed page")
		path, ok := fields["path"].(string)
		require.True(t, ok, "the agent receives a path to the printed PDF")
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Contains(t, pdfPlainTextOf(t, raw), sharedCaptureMarker, "the delivered PDF contains the fixture's text")
	case "text":
		require.Equal(t, sharedCaptureMarker, decodeJSON(t, res.ForLLM)["text"], "the agent receives the exact fixture text")
	default:
		t.Fatalf("no content oracle for capture %q", name)
	}
}

func sharedCapturePage(t *testing.T, pressed chan<- string, hook string, hold func()) string {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pressed":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			select {
			case pressed <- r.URL.Query().Get("id"):
			default:
				t.Error("fixture received an unexpected second press")
			}
			w.WriteHeader(http.StatusNoContent)
		case "/hold":
			if hold == nil || r.URL.Query().Get("kind") != hook {
				t.Errorf("unexpected capture hook: %s", r.URL.RawQuery)
				http.NotFound(w, r)
				return
			}
			hold()
			w.WriteHeader(http.StatusNoContent)
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if _, err := io.WriteString(w, `<!doctype html><meta charset="utf-8"><style>
body{background:#f00;margin:0} button{width:80px;height:40px}
#tile{position:absolute;left:100px;top:20px;width:96px;height:48px;background:#00f}
</style><button id="mark" onpointerdown="document.body.dataset.buttons=event.buttons;fetch('/pressed?id='+this.id,{method:'POST'})"
 onpointerup="document.body.dataset.buttons=event.buttons">Mark</button>
<p id="marker">`+sharedCaptureMarker+`</p><div id="tile" aria-label="Blue tile"></div>`+sharedCaptureHookJS(hook)); err != nil {
				t.Errorf("serve capture fixture: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	return site.URL
}

func sharedCaptureHookJS(hook string) string {
	var setup string
	switch hook {
	case "element":
		setup = `Object.defineProperty(document.querySelector('#tile'), 'getBoundingClientRect', {value: function () {
  hold(); return Element.prototype.getBoundingClientRect.call(this);
}});`
	case "text":
		setup = `Object.defineProperty(document.querySelector('#marker'), 'innerText', {get: function () {
  hold(); return this.textContent;
}});`
	case "pdf":
		setup = `window.addEventListener('beforeprint', hold, {once:true});`
	default:
		return ""
	}
	return `<script>
let held = false;
function hold() {
  if (held) return; held = true;
  const request = new XMLHttpRequest();
  request.open('GET', '/hold?kind=` + hook + `', false);
  request.send();
  if (request.status !== 204) throw new Error('capture hook failed: ' + request.status);
}
` + setup + `</script>`
}

// Delay the delivery of one real Chrome reply at the process boundary. Chrome
// still receives commands on its independent write lane and the page reports
// the actual press over HTTP. No tool output or input is substituted.
type sharedCaptureGate struct {
	method, param string
	armed         atomic.Bool
	id            atomic.Int64
	arrived       chan struct{}
	resume        chan struct{}
	release       func()
}

func installSharedCaptureGate(mgr *BrowserManager, method, param string) *sharedCaptureGate {
	g := &sharedCaptureGate{method: method, param: param, arrived: make(chan struct{}), resume: make(chan struct{})}
	g.release = sync.OnceFunc(func() { close(g.resume) })
	installSharedCaptureTrace(mgr, g.debugf)
	return g
}

func installSharedCaptureTrace(mgr *BrowserManager, debugf func(string, ...any)) {
	mgr.pipeLauncherFn = func(ctx context.Context, path string, cfg pipeLaunchConfig) (*pipeLaunchResult, error) {
		var chrome *exec.Cmd
		root, cancel, err := cdppipe.NewPipeAllocatorWithStartupContext(context.Background(), ctx, path, cdppipe.PipeOptions{
			Args: cfg.args, Env: cfg.env, UserDataDir: cfg.userDataDir,
			ModifyCmd: func(cmd *exec.Cmd) { chrome = cmd }, Debugf: debugf,
		})
		if err != nil {
			return nil, err
		}
		return &pipeLaunchResult{rootCtx: root, cancel: cancel, cmd: chrome, browser: chromedp.FromContext(root).Browser}, nil
	}
}

func (g *sharedCaptureGate) debugf(format string, args ...any) {
	if !g.armed.Load() || len(args) != 1 {
		return
	}
	raw, ok := args[0].([]byte)
	if !ok {
		return
	}
	var frame struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
	}
	if json.Unmarshal(raw, &frame) != nil || frame.ID == 0 {
		return
	}
	switch {
	case strings.HasPrefix(format, "->") && frame.Method == g.method && bytes.Contains(raw, []byte(g.param)):
		g.id.CompareAndSwap(0, frame.ID)
	case strings.HasPrefix(format, "<-") && frame.ID == g.id.Load() && g.armed.CompareAndSwap(true, false):
		close(g.arrived)
		<-g.resume
	}
}
