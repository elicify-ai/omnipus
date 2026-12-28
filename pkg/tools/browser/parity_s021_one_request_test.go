package browser

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/stretchr/testify/require"
)

// describedPages counts, by page title, how often Chrome is asked for the
// description of a page (its accessibility tree) until the test ends.
func describedPages(t *testing.T) func() map[string]int {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	original := askForTree
	t.Cleanup(func() { askForTree = original })
	askForTree = func(ctx context.Context, page accessibility.GetFullAXTreeParams) (accessibility.GetFullAXTreeResult, error) {
		tree, err := original(ctx, page)
		title := "a page without an answer"
		for _, n := range tree.Nodes {
			if axValueString(n.Role) == "RootWebArea" {
				title = axValueString(n.Name)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		counts[title]++
		return tree, err
	}
	return func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(counts)
	}
}

// TestParity_S021_9_FindAsksOncePerFrame: a snapshot with find gets the
// description of every frame from Chrome exactly once (spec S-021.9). On a long
// page that answer takes most of the time, so a second request would double it.
func TestParity_S021_9_FindAsksOncePerFrame(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		want       map[string]int
	}{
		{"without embedded pages", "/inner", map[string]int{"Inner": 1}},
		{"with an embedded page", "/outer", map[string]int{"Outer": 1, "Inner": 1}},
		{"with an embedded page of another site", "/other", map[string]int{"Outer": 1, "Inner": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := http.NewServeMux()
			srv := httptest.NewServer(pages)
			t.Cleanup(srv.Close)
			otherSite := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
			for path, html := range map[string]string{
				"/inner": `<title>Inner</title><p>Invoice 1042 inside</p>`,
				"/outer": `<title>Outer</title><p>Invoice 1042 outside</p><iframe src="/inner"></iframe>`,
				"/other": `<title>Outer</title><p>Invoice 1042 outside</p><iframe src="` + otherSite + `/inner"></iframe>`,
			} {
				pages.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					_, _ = fmt.Fprint(w, "<!doctype html>"+html)
				})
			}
			registry, _ := parityRegistry(t)
			parityNavigate(t, registry, srv.URL+tc.path)
			described := describedPages(t)

			res := parityExec(t, registry, "browser_snapshot", map[string]any{"find": "Invoice 1042"})

			require.False(t, res.IsError, "the snapshot must succeed; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "Invoice 1042 inside")
			require.Equal(t, tc.want, described(), "one request for each frame, no more (spec S-021.9)")
		})
	}
}
