package browserpages

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Record is one thing that really arrived at the page server: either an event
// a page script reported (its own click, key, file …) or a request a Go
// handler received (a form submit, a login POST, a download …).
type Record struct {
	Order int64          `json:"order"`
	At    time.Time      `json:"at"`
	Site  string         `json:"site"` // "main" | "second" | "third"
	Page  string         `json:"page"` // path of the page that recorded it
	Kind  string         `json:"kind"` // e.g. "click", "key", "form", "login"
	Det   map[string]any `json:"detail"`
}

// Str returns a string field of the record's detail ("" when absent).
func (r Record) Str(key string) string {
	s, _ := r.Det[key].(string)
	return s
}

// Num returns a float field of the record's detail (0 when absent).
func (r Record) Num(key string) float64 {
	f, _ := r.Det[key].(float64)
	return f
}

// Bool returns a bool field of the record's detail (false when absent).
func (r Record) Bool(key string) bool {
	b, _ := r.Det[key].(bool)
	return b
}

// Server is one test-page server on its own port serving all three sites.
type Server struct {
	P               int // the port, the spec's <P>
	mu              sync.Mutex
	records         []Record
	seq             int64
	visitsA         int          // /a visit counter (S-003.3)
	frameNo         atomic.Int64 // /frame-no own numbers (S-014.11)
	ln              net.Listener
	srv             *http.Server
	receivedUploads []map[string]any     // /upload-receive (?auto) and everywhere file posts
	approved        map[string]bool      // /approve: the test has approved on the server, per host:port
	codeCue         map[string]string    // /code: "go" or "drop", armed after the card is open
	holds           map[string]*holdGate // pages_hold.go: held reads, per hold name
}

// Start starts one test-page server. It closes itself when the test ends.
func Start(t *testing.T) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("browserpages: listen: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("browserpages: listen: %v is no TCP address", ln.Addr())
	}
	s := &Server{P: addr.Port, ln: ln}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serve)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(ctx)
	})
	return s
}

// MainURL renders a main-site address (http://localhost:<P><path>).
func (s *Server) MainURL(path string) string { return fmt.Sprintf("http://localhost:%d%s", s.P, path) }

// SecondURL renders a second-site address (http://127.0.0.1:<P><path>).
func (s *Server) SecondURL(path string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", s.P, path)
}

// ThirdURL renders a third-site address (http://c.localhost:<P><path>).
func (s *Server) ThirdURL(path string) string {
	return fmt.Sprintf("http://c.localhost:%d%s", s.P, path)
}

// Reset clears the recording. The counters (/a visits, /frame-no numbers) are
// deliberately kept: they are page state, not page output.
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = nil
	s.receivedUploads = nil
}

// Records returns a copy of the recording in arrival order.
func (s *Server) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Record, len(s.records))
	copy(out, s.records)
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// Of returns the records of one kind (all sites, all pages), in arrival order.
func (s *Server) Of(kind string) []Record {
	var out []Record
	for _, r := range s.Records() {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// UploadsReceived returns the files the server actually received on an upload
// endpoint (the "?auto" posts and the everywhere file posts), oldest first.
func (s *Server) UploadsReceived() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, len(s.receivedUploads))
	copy(out, s.receivedUploads)
	return out
}

// FrameNumbers reports how many /frame-no pages were served so far.
func (s *Server) FrameNumbers() int64 { return s.frameNo.Load() }

// record is the server-side recorder (Go handlers).
func (s *Server) record(site, page, kind string, det map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.records = append(s.records, Record{
		Order: s.seq, At: time.Now(), Site: site, Page: page, Kind: kind, Det: det,
	})
}

func siteOfHost(host string) string {
	h := host
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h, "]") {
		h = h[:i]
	}
	switch h {
	case "localhost":
		return "main"
	case "127.0.0.1":
		return "second"
	case "c.localhost":
		return "third"
	default:
		return "main"
	}
}

// serve is the single handler; it routes by site (Host header), then path.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	site := siteOfHost(r.Host)
	if r.URL.Path == "/__record" {
		s.serveRecorder(w, r, site)
		return
	}
	if r.URL.Path == "/__events" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Records())
		return
	}
	switch site {
	case "main":
		s.serveMain(w, r, site)
	case "second":
		s.serveSecond(w, r, site)
	case "third":
		s.serveThird(w, r, site)
	}
}

// serveRecorder stores one page-reported event. The JSON body is
// {"page": "...", "kind": "...", ...detail}.
func (s *Server) serveRecorder(w http.ResponseWriter, r *http.Request, site string) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	page, _ := body["page"].(string)
	kind, _ := body["kind"].(string)
	delete(body, "page")
	delete(body, "kind")
	s.record(site, page, kind, body)
	w.WriteHeader(http.StatusNoContent)
}

// client is an HTTP client whose dialer forces every hostname onto the
// loopback listener, so Go test code can fetch http://localhost/… and
// http://c.localhost/… addresses even where the system resolver would not.
func (s *Server) client() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		},
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second}
}

// Fetch performs a GET of an absolute URL through the loopback-forcing client
// and returns status code and body. It is what the no-Chrome checks use.
func (s *Server) Fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := s.client().Get(url)
	if err != nil {
		t.Fatalf("browserpages: GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

// FetchHdr performs a GET and returns the status, the Content-Disposition
// header and the body (the download endpoints' claims are their headers).
func (s *Server) FetchHdr(t *testing.T, url string) (int, string, string) {
	t.Helper()
	resp, err := s.client().Get(url)
	if err != nil {
		t.Fatalf("browserpages: GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, resp.Header.Get("Content-Disposition"), sb.String()
}

// FetchHead performs a GET and returns only the status and the
// Content-Disposition header; the body is closed unread (the download
// endpoints that stream for half a minute must not be drained by a header
// check).
func (s *Server) FetchHead(t *testing.T, rawURL string) (int, string, int64) {
	t.Helper()
	resp, err := s.client().Get(rawURL)
	if err != nil {
		t.Fatalf("browserpages: GET %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Content-Disposition"), resp.ContentLength
}

// PostForm posts a urlencoded form body to an absolute URL and returns the
// status and body.
func (s *Server) PostForm(t *testing.T, rawURL string, values map[string]string) (int, string) {
	t.Helper()
	form := url.Values{}
	for k, v := range values {
		form.Set(k, v)
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("browserpages: POST %s: %v", rawURL, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp2, err := s.client().Do(req)
	if err != nil {
		t.Fatalf("browserpages: POST %s: %v", rawURL, err)
	}
	defer resp2.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 32*1024)
	for {
		n, err := resp2.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp2.StatusCode, sb.String()
}

// pageHeader is the shared HTML head: the recorder helper every page gets.
// rec(kind, detail) posts the event to the page's own site; the trusted flag
// travels with events that have one.
func pageHeader(title string) string {
	return `<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>` + title + `</title>
<script>
function _rec(kind, detail) {
  window.__recSeq = window.__recSeq || 0;
  var d = detail || {};
  d.seq = ++window.__recSeq;
  if (typeof d.trusted === 'undefined' && typeof event !== 'undefined' && event && typeof event.isTrusted !== 'undefined') d.trusted = event.isTrusted;
  d.page = location.pathname;
  try { fetch('/__record', {method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify(Object.assign({kind: kind}, d)), keepalive: true}); } catch (e) {}
}
function _trust(e) { return !!(e && e.isTrusted); }
</script>
<style>
body { font-family: sans-serif; margin: 12px; }
</style>
</head>
<body>
`
}

const pageFooter = `
</body>
</html>
`
