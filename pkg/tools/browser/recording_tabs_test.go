package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// countedVideo stands in for the picture of a tab and notes what it is told.
type countedVideo struct {
	mu     sync.Mutex
	tabSet string
	closed bool
}

func (v *countedVideo) finish(context.Context) error { return nil }
func (v *countedVideo) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
}

func (v *countedVideo) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

func countVideo(t *testing.T) *countedVideo {
	t.Helper()
	v, before := &countedVideo{}, startVideoSource
	t.Cleanup(func() { startVideoSource = before })
	startVideoSource = func(_ context.Context, _ *BrowserManager, tabSet string, sink videoSink) (videoSource, error) {
		v.tabSet = tabSet
		sink.piece(0, []byte("a piece"))
		return v, nil
	}
	return v
}

// recordingTabs is an agent whose chat has a blue tab, and a red tab of the workspace.
type recordingTabs struct {
	registry *tools.ToolRegistry
	mgr      *BrowserManager
	home     string
	url      string
}

func newRecordingTabs(t *testing.T) *recordingTabs {
	t.Helper()
	r := &recordingTabs{}
	mux := http.NewServeMux()
	for name, color := range map[string]string{"/blue": "#00f", "/red": "#f00"} {
		mux.HandleFunc(name, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `<!doctype html><title>x</title><body style="background:%s">`, color)
		})
	}
	mux.HandleFunc("/video.webm", func(w http.ResponseWriter, req *http.Request) {
		found, err := filepath.Glob(filepath.Join(r.home, "recordings", "*", recordingVideoFile))
		if err != nil || len(found) != 1 {
			t.Errorf("one video is expected, found %v (%v)", found, err)
			return
		}
		http.ServeFile(w, req, found[0])
	})
	mux.HandleFunc("/play", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>x</title><video id=v muted autoplay src="/video.webm"></video><script>
v.ontimeupdate = () => {
  const c = document.createElement('canvas'); c.width = c.height = 1;
  const x = c.getContext('2d'); x.drawImage(v, v.videoWidth / 2, v.videoHeight / 2, 1, 1, 0, 0, 1, 1);
  window.color = [...x.getImageData(0, 0, 1, 1).data].slice(0, 3).map(n => n > 200 ? 1 : n < 60 ? 0 : '?').join('');
};
</script>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r.url = srv.URL
	ownDataFolder(t)
	r.registry, r.mgr, r.home = parityS026VideoRegistry(t)

	r.do(t, "browser_navigate", map[string]any{"url": r.url + "/blue"})
	_, err := r.mgr.OpenTab(testOperatorSessionID)
	require.NoError(t, err)
	return r
}

func (r *recordingTabs) do(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	res := parityExec(t, r.registry, tool, args)
	require.False(t, res.IsError, "%s: %s", tool, res.ForLLM)
	return res.ForLLM
}

// goToWorkspaceTab makes the agent work in the tab of the workspace.
func (r *recordingTabs) goToWorkspaceTab(t *testing.T) {
	t.Helper()
	require.Contains(t, r.do(t, "browser_switch_tab", map[string]any{"tab_id": testTabIDAt(r.mgr, testOperatorSessionID, 0)}), "workspace_operator")
	r.do(t, "browser_navigate", map[string]any{"url": r.url + "/red"})
}

func (r *recordingTabs) record(t *testing.T, args map[string]any) string {
	t.Helper()
	return r.do(t, "browser_screenshot", args)
}

func (r *recordingTabs) list(t *testing.T) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(r.home, "recordings", "*", recordingSteps))
	require.NoError(t, err)
	require.Len(t, found, 1)
	data, err := os.ReadFile(found[0])
	require.NoError(t, err)
	return string(data)
}

func TestRecordingVideo_ShowsTheTabTheAgentWorksIn(t *testing.T) {
	r := newRecordingTabs(t)
	r.goToWorkspaceTab(t)
	r.record(t, map[string]any{"record": "start", "video": true})
	time.Sleep(2 * time.Second)
	require.NotContains(t, r.record(t, map[string]any{"record": "stop"}), "problem")

	r.do(t, "browser_navigate", map[string]any{"url": r.url + "/play"})
	var color any
	require.Eventually(t, func() bool {
		color = decodeJSON(t, r.do(t, "browser_evaluate", map[string]any{"js": "window.color || ''"}))["result"]
		return color != ""
	}, 15*time.Second, 200*time.Millisecond, "the video plays")
	require.Equal(t, "100", color, "red is the tab the agent worked in, blue (001) the one of its chat")
}

func TestRecordingVideo_EndsWhenTheAgentGoesOnInOtherTabs(t *testing.T) {
	r := newRecordingTabs(t)
	video := countVideo(t)
	r.record(t, map[string]any{"record": "start", "video": true})
	require.Equal(t, testSessionID, video.tabSet)
	r.do(t, "browser_navigate", map[string]any{"url": r.url + "/blue"})
	require.False(t, video.isClosed(), "still the same tabs")

	r.goToWorkspaceTab(t)
	require.Eventually(t, video.isClosed, 5*time.Second, 20*time.Millisecond)
	const why = "the agent went on in other tabs"
	require.Eventually(t, func() bool {
		data, err := filepath.Glob(filepath.Join(r.home, "recordings", "*", "003.jpg"))
		return err == nil && len(data) == 1
	}, 5*time.Second, 20*time.Millisecond, "the pictures go on")
	stopped := r.record(t, map[string]any{"record": "stop"})
	require.Contains(t, stopped, why)
	require.Contains(t, stopped, recordingVideoFile, "what there is of the video is kept")
	require.Contains(t, r.list(t), why)
}
