package browser

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// S-049.13: a drag is stopped while the page is busy, so the page takes the letting
// go only 3 seconds later. The call waits for that at most 2 s, and the page gets
// one letting go, also after another call on the tab.
func TestParity_S049_13_StoppedDrag_BusyPage_LetsGoOnce(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	busy, answer, once := make(chan struct{}), make(chan struct{}), sync.Once{}
	goOn := sync.OnceFunc(func() { close(answer) })
	t.Cleanup(goOn)
	pages.mux.HandleFunc("/busy", func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(busy) })
		<-answer
	})
	parityNavigate(t, registry, pages.serveAt(t, "/drag", `<!doctype html><title>drag</title>
<div id="from" style="position:absolute;left:20px;top:20px;width:100px;height:50px;background:#ddd">from</div>
<div id="to" style="position:absolute;left:20px;top:300px;width:100px;height:50px;background:#ddd">to</div>
<script>var downs = 0, ups = 0, waited = false;
addEventListener('mousedown', function () { downs++; });
addEventListener('mouseup', function () { ups++; });
addEventListener('mousemove', function (e) {
  if (e.buttons !== 1 || waited) { return; }
  waited = true;
  var r = new XMLHttpRequest(); r.open('GET', '/busy', false); r.send();
});</script>`))

	turn, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- parityExecCtx(t, registry, "browser_click", turn,
			map[string]any{"selector": "#from", "drag_to": map[string]any{"selector": "#to"}})
	}()
	select {
	case <-busy:
	case res := <-done:
		t.Fatalf("the test needs a drag that is under way; got: %s", res.ForLLM)
	case <-time.After(20 * time.Second):
		t.Fatal("the drag never moved")
	}

	stopped := time.Now()
	time.AfterFunc(3*time.Second, goOn)
	stop()
	res := <-done
	took := time.Since(stopped)
	t.Logf("the call ended %s after the Stop", took.Round(time.Millisecond))
	require.Less(t, took, letGoTimeout+500*time.Millisecond)
	require.True(t, res.IsError, "the drag did not arrive; got: %s", res.ForLLM)
	require.Zero(t, mgr.InFlight())

	// The next call waits until the page answers again.
	count := func() string {
		res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "downs + ' down, ' + ups + ' up'"})
		require.False(t, res.IsError, res.ForLLM)
		return res.ForLLM
	}
	require.Eventually(t, func() bool {
		return parityExec(t, registry, "browser_evaluate", map[string]any{"js": "ups"}).ForLLM != ""
	},
		10*time.Second, 100*time.Millisecond)
	require.Contains(t, count(), "1 down, 1 up")
	clicked := parityExec(t, registry, "browser_press_key", map[string]any{"key": "Escape"})
	require.False(t, clicked.IsError, clicked.ForLLM)
	time.Sleep(500 * time.Millisecond)
	require.Contains(t, count(), "1 down, 1 up", "nothing comes a second time")
}
