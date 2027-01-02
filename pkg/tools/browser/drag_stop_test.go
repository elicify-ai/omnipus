package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/cdppipe"
)

// The browser reports a drag of the page a little after the page has begun it.
// These rows stop a drag in between: the person's next click is a normal one
// (S-049.2).

// plainPointer returns a pointer for the tab that nobody stops.
func plainPointer(t *testing.T, tab context.Context) *pointer {
	t.Helper()
	p, err := newPointer(tab, tab, func() bool { return false }, dialogWatch{ctx: tab, tab: tab, newTab: &atomic.Value{}})
	require.NoError(t, err)
	return p
}

// spotOn returns the point 5 pixels inside an element of the page.
func spotOn(t *testing.T, tab context.Context, id string) spot {
	t.Helper()
	at, err := chromedp.Run(tab, chromedp.Evaluate[position](
		`(() => { const r = document.getElementById('`+id+`').getBoundingClientRect(); return {x: r.x + 5, y: r.y + 5}; })()`))
	require.NoError(t, err)
	return spot{own: at, tab: at}
}

func TestDrag_StoppedBeforeItIsReported_TheNextClickArrives(t *testing.T) {
	for _, row := range []struct{ name, from, begun string }{
		{"the page drags a card", "card", "dragstart"},
		{"the page follows the mouse", "slider-handle", "slider-press"},
	} {
		t.Run(row.name, func(t *testing.T) {
			srv, w := parityPages(t), newControlParityWheel(t)
			res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/board")})
			require.False(t, res.IsError, res.ForLLM)
			w.personCaptureReady(t)
			tab := w.personTabCtx(t)
			intercept := func(on bool) {
				require.NoError(t, runTab(tab, newTabCommand(input.SetInterceptDrags, input.SetInterceptDragsParams{Enabled: on})))
			}

			// The pointer never hears of the drag: nothing listens for the report.
			p, from, to := plainPointer(t, tab), spotOn(t, tab, row.from), spotOn(t, tab, "done")
			intercept(true)
			require.NoError(t, p.press(tab, from, input.MouseButtonLeft, 1))
			for step := 1; step <= 3; step++ {
				require.NoError(t, p.move(tab, from.towards(to, float64(step)/dragSteps)))
			}
			require.Eventually(t, func() bool { return len(srv.Of(row.begun)) == 1 },
				5*time.Second, 10*time.Millisecond, "the page has begun its drag")
			require.NoError(t, p.letGo(tab))
			intercept(false)
			if row.from == "slider-handle" {
				require.Eventually(t, func() bool { return len(srv.Of("slider")) == 1 },
					5*time.Second, 10*time.Millisecond, "the slider was let go")
			}

			presses, releases := len(srv.Of("slider-press")), len(srv.Of("slider"))
			at := spotOn(t, tab, "slider-handle").own
			w.personClickAt(t, at.X, at.Y)
			require.Eventually(t, func() bool {
				return len(srv.Of("slider-press")) == presses+1 && len(srv.Of("slider")) == releases+1
			}, 5*time.Second, 20*time.Millisecond, "the person's first click arrives, press and release")
		})
	}
}

// The person takes the wheel while the page is still in its dragstart.
func TestDrag_WheelTakenWhileItBegins_TheNextClickArrives(t *testing.T) {
	pages, w := a16PageServer(t), newControlParityWheel(t)
	begins := make(chan struct{}, 1)
	pages.mux.HandleFunc("/begins", func(http.ResponseWriter, *http.Request) {
		select {
		case begins <- struct{}{}:
		default:
		}
	})
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": pages.serveAt(t, "/drag", `<!doctype html>
<div id="card" draggable="true" style="position:absolute;left:20px;top:20px;width:100px;height:40px;background:#ddd">card</div>
<div id="done" style="position:absolute;left:20px;top:300px;width:100px;height:40px;background:#ddd">done</div>
<button id="go" style="position:absolute;left:300px;top:20px;width:100px;height:40px">Go</button>
<script>var seen = [];
document.getElementById('card').addEventListener('dragstart', function (e) {
  e.dataTransfer.setData('text/plain', 'card');
  fetch('/begins');
});
['mousedown', 'mouseup', 'click'].forEach(function (k) {
  document.getElementById('go').addEventListener(k, function () { seen.push(k); });
});</script>`)})
	require.False(t, res.IsError, res.ForLLM)
	w.personCaptureReady(t)
	tab := w.personTabCtx(t)

	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_click",
			map[string]any{"selector": "#card", "drag_to": map[string]any{"selector": "#done"}})
	}()
	select {
	case <-begins:
	case <-time.After(5 * time.Second):
		t.Fatal("Chrome never reported dragstart")
	}
	w.personActivityClick(t)
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drag did not return after the person's click")
	}
	require.True(t, res.IsError)
	require.Contains(t, res.ForLLM, wantPersonStoppedAction)

	at := spotOn(t, tab, "go").own
	w.personClickAt(t, at.X, at.Y)
	var seen string
	require.Eventually(t, func() bool {
		var err error
		seen, err = chromedp.Run(tab, chromedp.Evaluate[string](`seen.join(' ')`))
		return err == nil && seen != ""
	}, 5*time.Second, 20*time.Millisecond, "the person's first click arrives")
	require.Equal(t, "mousedown mouseup click", seen)
}

// sentInputs keeps the kinds of the mouse and drag commands Chrome is sent.
type sentInputs struct {
	mu    sync.Mutex
	kinds []string
}

func (s *sentInputs) recordf(format string, args ...any) {
	frame, sent := strings.CutPrefix(fmt.Sprintf(format, args...), "-> ")
	var command struct {
		Method string `json:"method"`
		Params struct {
			Type string `json:"type"`
		} `json:"params"`
	}
	if !sent || json.Unmarshal([]byte(frame), &command) != nil {
		return
	}
	if command.Method == input.CommandDispatchMouseEvent || command.Method == input.CommandDispatchDragEvent {
		s.mu.Lock()
		s.kinds = append(s.kinds, command.Params.Type)
		s.mu.Unlock()
	}
}

func (s *sentInputs) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.kinds)
}

// A drag that reached its target is over: letting go of the button is the last
// thing Chrome is sent, and no cancel follows.
func TestDrag_Finished_IsNotCancelled(t *testing.T) {
	for _, row := range []struct {
		name, from, to, done string
		draggable            bool
		drops                int
	}{
		{"the page follows the mouse", "slider-handle", "slider-val", "slider", false, 0},
		{"the page drags a card", "card", "done", "drag", true, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			registry, mgr := parityRegistry(t)
			var sent sentInputs
			mgr.pipeLauncherFn = func(ctx context.Context, path string, cfg pipeLaunchConfig) (*pipeLaunchResult, error) {
				var chrome *exec.Cmd
				root, cancel, err := cdppipe.NewPipeAllocatorWithStartupContext(context.Background(), ctx, path, cdppipe.PipeOptions{
					Args: cfg.args, Env: cfg.env, UserDataDir: cfg.userDataDir,
					ModifyCmd: func(cmd *exec.Cmd) { chrome = cmd }, Debugf: sent.recordf,
				})
				if err != nil {
					return nil, err
				}
				return &pipeLaunchResult{rootCtx: root, cancel: cancel, cmd: chrome, browser: chromedp.FromContext(root).Browser}, nil
			}
			srv := parityPages(t)
			parityNavigate(t, registry, srv.MainURL("/board"))
			_, tab := onlyTab(t, mgr)
			p, from, to := plainPointer(t, tab), spotOn(t, tab, row.from), spotOn(t, tab, row.to)

			require.NoError(t, p.dragTo(tab, tab, from, to, row.draggable,
				func(_ []string, send func() error) error { return send() }))
			require.Eventually(t, func() bool { return len(srv.Of(row.done)) == 1 },
				5*time.Second, 10*time.Millisecond, "the drag reached its target")
			require.Empty(t, p.stillDown())

			kinds := sent.all()
			require.Equal(t, 1, countOf(kinds, "mousePressed"), "%v", kinds)
			require.Equal(t, row.drops, countOf(kinds, "drop"), "%v", kinds)
			require.Zero(t, countOf(kinds, "dragCancel"), "%v", kinds)
			require.Equal(t, "mouseReleased", kinds[len(kinds)-1], "%v", kinds)
		})
	}
}

func countOf(kinds []string, kind string) (n int) {
	for _, k := range kinds {
		if k == kind {
			n++
		}
	}
	return n
}
