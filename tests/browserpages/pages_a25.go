package browserpages

// pages_a25.go — the A25 point 5 fixtures and the pages the view-holds row
// drives. All main-site, so the parity
// registry's address allowlist admits them:
//
//   /a25-after         where the forwards land: title "After", status 200
//   /a25-forward       sends the tab on at once by script (location.replace)
//   /a25-forward-meta  sends the tab on at once by meta refresh
//   /a25-forward-hang  forwards at once to /a25-hang (the next page never comes)
//   /a25-hang          a server that never answers (until the client leaves)
//   /a25-redirect      an ordinary server redirect (302) to /a25-after

import (
	"fmt"
	"net/http"
	"time"
)

// serveA25 answers the A25 fixtures; false = not one of them.
func (s *Server) serveA25(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/a25-after":
		s.pageA25After(w)
	case "/a25-forward":
		s.pageA25Forward(w)
	case "/a25-forward-meta":
		s.pageA25ForwardMeta(w)
	case "/a25-forward-hang":
		s.pageA25ForwardHang(w)
	case "/a25-hang":
		s.hangA25(w, r)
	case "/a25-redirect":
		// An ordinary server redirect (spec A25 point 5, c): 302 to
		// /a25-after, nothing page-shaped of its own.
		http.Redirect(w, r, "/a25-after", http.StatusFound)
	default:
		return false
	}
	return true
}

// pageA25After is the page the forwards land on: its own title "After" and
// status 200, so a result that names the page SHOWN is distinguishable from
// the page that was ASKED for.
func (s *Server) pageA25After(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("After")+`<h1 id="a25-marker">After</h1>`+pageFooter)
}

// pageA25Forward sends the tab on at once by script (spec A25 point 5, a).
func (s *Server) pageA25Forward(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Forward")+`<p>forwarding…</p>
<script>location.replace('/a25-after');</script>`+pageFooter)
}

// pageA25ForwardMeta sends the tab on at once by meta refresh (spec A25
// point 5, a — the second trigger). Hand-written head so the refresh meta
// sits in it; nothing on this page records.
func (s *Server) pageA25ForwardMeta(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>Forward meta</title>
<meta http-equiv="refresh" content="0;url=/a25-after"></head>
<body><p>forwarding…</p></body>
</html>`)
}

// pageA25ForwardHang forwards at once to the never-answering address (spec
// A25 point 5, b: the next page does not answer).
func (s *Server) pageA25ForwardHang(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Forward hang")+`<p>forwarding…</p>
<script>location.replace('/a25-hang');</script>`+pageFooter)
}

// hangA25 never answers: it holds the request until the client goes away
// (Chrome's load aborted, the tab closed, the server shut down) or two
// minutes pass, so it cannot leak a goroutine past the test.
func (s *Server) hangA25(_ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(2 * time.Minute):
	}
}
