package browser

// parity_rest_pages_test.go — the REST author's OWN page server, for the rows
// the shared page set (tests/browserpages, not this author's files) does not
// carry. New file; nothing existing was touched.
//
// Same shape as tests/browserpages: one listener on 127.0.0.1, started per
// test, closed by the test's cleanup. It records what really arrived where a
// row looks at the page side (S-050.2's one click, S-039.1's input events).

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// restPages is the extra page server of this author's rows.
type restPages struct {
	t *testing.T
	// P is the port the server answers on (127.0.0.1, chosen by the kernel).
	P   int
	srv *http.Server

	mu      sync.Mutex
	records []map[string]any
}

// restStart starts the extra page server and registers its close.
func restStart(t *testing.T) *restPages {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "the extra page server must bind a loopback port")
	rp := &restPages{t: t, P: portOf(t, ln)}
	mux := http.NewServeMux()
	mux.HandleFunc("/", rp.serve)
	rp.srv = &http.Server{Handler: mux}
	go func() { _ = rp.srv.Serve(ln) }()
	t.Cleanup(func() { _ = rp.srv.Close() })
	return rp
}

// URL is the absolute address of a path on the extra server.
func (rp *restPages) URL(path string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", rp.P, path)
}

// record stores one "what really arrived" entry.
func (rp *restPages) record(kind string, fields map[string]any) {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	row := map[string]any{"kind": kind}
	for k, v := range fields {
		row[k] = v
	}
	rp.records = append(rp.records, row)
}

// Of returns every recorded entry of one kind.
func (rp *restPages) Of(kind string) []map[string]any {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	var out []map[string]any
	for _, row := range rp.records {
		if row["kind"] == kind {
			out = append(out, row)
		}
	}
	return out
}

func (rp *restPages) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/console1000":
		rp.pageConsole1000(w)
	case "/favicon.ico":
		rp.favicon(w)
	case "/bigtext":
		rp.bigText(w)
	case "/pic.png":
		rp.pic(w)
	case "/fetchpage":
		rp.pageFetch(r, w)
	case "/textarea":
		rp.pageTextarea(w)
	case "/hang":
		<-r.Context().Done() // never answers; S-037.2's never-finished load
	case "/neverdone":
		rp.pageNeverDone(w)
	case "/redirect-refused":
		// An allowed address that redirects to a refused one (S-042.2):
		// 127.0.0.2 is not on the parity checker's allow list.
		http.Redirect(w, r, "http://127.0.0.2:9/out", http.StatusFound)
	case "/crashbtn":
		rp.pageCrashBtn(w)
	case "/hold":
		rp.record("click", map[string]any{"at": time.Now().UTC()})
		time.Sleep(900 * time.Millisecond)
		fmt.Fprint(w, "held")
	default:
		http.NotFound(w, r)
	}
}

// favicon serves a minimal valid ICO so Chrome logs no console entry of its
// own on /console1000 (S-010.3 counts its messages exactly).
func (rp *restPages) favicon(w http.ResponseWriter) {
	// 16x16, 1 entry palette ICO header + a 16x16 monochrome bitmap.
	header := []byte{
		0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x10, 0x10, 0x00, 0x00, 0x01, 0x00,
		0x20, 0x00, 0x68, 0x04, 0x00, 0x00, 0x16, 0x00, 0x00, 0x00,
	}
	ico := make([]byte, len(header)+0x468)
	copy(ico, header)
	w.Header().Set("Content-Type", "image/x-icon")
	_, _ = w.Write(ico)
}

// pageConsole1000 writes exactly 1,000 console messages while loading and
// serves its own favicon, so the page's console holds exactly those 1,000
// (S-010.3: newest 200 kept, 800 older ones dropped).
func (rp *restPages) pageConsole1000(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><title>console1000</title>`)
	sb.WriteString(`<link rel="icon" href="/favicon.ico">`)
	sb.WriteString(`<script>`)
	sb.WriteString(`for (var i = 1; i <= 1000; i++) {`)
	sb.WriteString(`  console.log('msg-' + ('000' + i).slice(-4));`)
	sb.WriteString(`}`)
	sb.WriteString(`</script></head><body><p>console1000</p></body></html>`)
	_, _ = w.Write([]byte(sb.String()))
}

// bigText is a 5,000-character text answer with a marker at each end, so a
// test can see a cut at 4,000 (S-011.3: the start stays, the end cannot).
func (rp *restPages) bigText(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// 10 + 4,980 + 8 = 4,998 characters; the "-BIG-END" marker begins at
	// character 4,991, so a cut at 4,000 keeps the start and loses the end.
	body := "BIG-START-" + strings.Repeat("x", 4980) + "-BIG-END"
	_, _ = w.Write([]byte(body))
}

// picPNG is a 1x1 transparent PNG (67 bytes, standard test fixture bytes).
var picPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
	0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

func (rp *restPages) pic(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(picPNG)
}

// pageFetch loads a page whose script fetches the named same-origin paths on
// load, and — with port — one fetch to a port where nobody answers (S-011.4).
func (rp *restPages) pageFetch(r *http.Request, w http.ResponseWriter) {
	q := r.URL.Query()
	var fetches strings.Builder
	if to := q.Get("to"); to != "" {
		fmt.Fprintf(&fetches, `fetch('%s').then(function () {});`, to)
	}
	if also := q.Get("also"); also != "" {
		fmt.Fprintf(&fetches, `fetch('%s').then(function () {});`, also)
	}
	if port := q.Get("port"); port != "" {
		if !isPlainPort(port) {
			http.Error(w, "bad port", http.StatusBadRequest)
			return
		}
		fmt.Fprintf(&fetches, `fetch('http://127.0.0.1:%s/dead').catch(function () {});`, port)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><html><head><title>fetchpage</title><script>%s</script>`+
		`</head><body><p>fetchpage</p></body></html>`, fetches.String())
}

// isPlainPort refuses anything that is not a plain port number — the test
// page must never become a way to fetch an arbitrary address.
func isPlainPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && n < 65536
}

// pageTextarea is a textarea with an input-event counter the test reads back
// (S-039.1: the page saw an input event; the exact text arrived).
func (rp *restPages) pageTextarea(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>textarea</title></head><body>
<textarea id="ta"></textarea>
<script>
window.__inputs = 0;
document.getElementById('ta').addEventListener('input', function () {
  window.__inputs++;
});
</script></body></html>`)
}

// pageNeverDone references a subresource that never answers, so the page's
// load event never fires while the heading is already visible (S-037.2).
func (rp *restPages) pageNeverDone(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>neverdone</title></head><body>
<h1>never done</h1><img src="/hang"></body></html>`)
}

// pageCrashBtn is S-050.2's forcing page: the button's handler makes a
// SYNCHRONOUS same-origin request (the browser's main thread waits for the
// answer), so the tab cannot answer anything while /hold sleeps. The test
// closes the tab while the handler waits — the click is already sent, the
// page cannot confirm it. /hold records every arrival, so the test can count
// the clicks the page really received.
func (rp *restPages) pageCrashBtn(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>crashbtn</title></head><body>
<button id="boom">Boom</button>
<script>
document.getElementById('boom').addEventListener('click', function () {
  var x = new XMLHttpRequest();
  x.open('GET', '/hold', false); // synchronous: the main thread waits
  x.send(null);
});
</script></body></html>`)
}

// portOf returns the port that a listener has got.
func portOf(t *testing.T, ln net.Listener) int {
	t.Helper()
	addr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok, "the listener has a TCP address; got: %v", ln.Addr())
	return addr.Port
}

// deadPort finds a loopback port where nobody answers: it opens a listener,
// takes its port and closes it again (S-011.4's "a port where nobody answers").
func deadPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := portOf(t, ln)
	require.NoError(t, ln.Close(), "fixture: the probe listener must close")
	// Give the kernel a moment to release the port so the page's fetch really
	// finds nobody there.
	time.Sleep(100 * time.Millisecond)
	return port
}
