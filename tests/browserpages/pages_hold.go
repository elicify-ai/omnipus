package browserpages

// pages_hold.go — FR-049 (S-049.5): pages that hold their own read at a gate
// the test controls, so "the person takes the wheel after the start, before
// the end" is a certainty, not a timing bet.
//
// How it works: the browser tools read a page in the page's own world (a
// Runtime.CallFunctionOn on the element itself), so a getter the page defines
// is the code the read runs. A getter that sends one synchronous request to
// /s049-hold stops the read exactly there: the server notes the arrival (that
// is the page's own "the capture is running" signal, ArmHold/HoldArrived),
// waits for the test's release, and only then answers. After the release the
// read goes on and finishes normally, so the row tests what it must: a capture
// that started, was interrupted in its middle, and may not hand anything over.

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// holdGate is one hold: how many requests arrived, and, when armed, the
// channel the gate waits on until the test releases.
type holdGate struct {
	arrived int
	armed   bool
	release chan struct{}
}

// ArmHold arms a hold: from now on, arrivals of that name wait at the gate
// until ReleaseHold. The test arms before it starts the capture, so the
// arrival cannot be missed; the release happens at the latest in the test's
// cleanup, so a failed run never leaves a wedged tab behind.
func (s *Server) ArmHold(t *testing.T, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds == nil {
		s.holds = make(map[string]*holdGate)
	}
	s.holds[name] = &holdGate{armed: true, release: make(chan struct{})}
	t.Cleanup(s.ReleaseAllHolds)
}

// HoldArrived says whether the named hold saw at least one arrival.
func (s *Server) HoldArrived(name string) bool { return s.HoldArrivals(name) > 0 }

// HoldArrivals counts the requests the hold saw, armed or not — the honest
// way to find out which page-side hook a tool really passes.
func (s *Server) HoldArrivals(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.holds[name]; g != nil {
		return g.arrived
	}
	return 0
}

// ReleaseHold lets the held reads go on.
func (s *Server) ReleaseHold(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.holds[name]; g != nil && g.armed {
		g.armed = false
		close(g.release)
	}
}

// ReleaseAllHolds releases every armed hold, for a test's cleanup.
func (s *Server) ReleaseAllHolds() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.holds {
		if g.armed {
			g.armed = false
			close(g.release)
		}
	}
}

// holdArrive counts one arrival and says whether the request must wait.
func (s *Server) holdArrive(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds == nil {
		s.holds = make(map[string]*holdGate)
	}
	g := s.holds[name]
	if g == nil {
		g = &holdGate{}
		s.holds[name] = g
	}
	g.arrived++
	return g.armed
}

// holdWait is the channel an armed request waits on.
func (s *Server) holdWait(name string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holds[name].release
}

// holdPath is the gate every held getter calls, with ?name=<hold name>.
const holdPath = "/s049-hold"

// holdJS is the page-side half: one synchronous request; the server holds the
// answer until the test releases.
const holdJS = `function s049hold(name) {
  var x = new XMLHttpRequest();
  x.open('GET', '` + holdPath + `?name=' + name, false);
  x.send(null);
}`

// serveHold routes the hold gate and the three held pages.
func (s *Server) serveHold(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case holdPath:
		s.serveHoldGate(w, r)
	case "/holdtext":
		s.pageHoldText(w, r)
	case "/heldpic":
		s.pageHeldPic(w, r)
	case "/heldpdf":
		s.pageHeldPDF(w, r)
	default:
		return false
	}
	return true
}

// serveHoldGate answers one hold request: it counts the arrival, and if the
// test armed the hold it waits for the release before answering. Without an
// armed hold it answers at once, so the same page serves as a probe.
func (s *Server) serveHoldGate(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "which hold?", http.StatusBadRequest)
		return
	}
	if !s.holdArrive(name) {
		fmt.Fprint(w, "ok")
		return
	}
	select {
	case <-s.holdWait(name):
		fmt.Fprint(w, "ok")
	case <-time.After(20 * time.Second):
		// A hold the test never released must not wedge the tab for good:
		// the read fails loudly instead of hanging.
		http.Error(w, "the hold was never released", http.StatusServiceUnavailable)
	}
}

// pageHoldText: a page whose text is behind a held getter. The browser reads
// text with presentTextJS, which asks for the element's innerText — the page
// answers that with the hold. The text is written so a result that carries it
// is recognisable: the row must never hand it over.
func (s *Server) pageHoldText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>Held text</title></head><body>
<div id="held">s049 held page text for the agent</div>
<script>
`+holdJS+`
var held = document.getElementById('held');
Object.defineProperty(held, 'innerText', { get: function () {
  s049hold('text');
  return 's049 held page text for the agent';
} });
</script>
</body></html>`)
}

// pageHeldPic: a page whose only element reports its box through the hold.
// A picture of the element reads the box with getBoundingClientRect, so the
// hold sits inside the picture's own work, before Chrome draws it.
func (s *Server) pageHeldPic(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>Held picture</title></head><body>
<div id="pic" style="width:300px;height:120px;background:#244488;color:#fff;padding:8px">s049 held picture element</div>
<script>
`+holdJS+`
var pic = document.getElementById('pic');
Object.defineProperty(pic, 'getBoundingClientRect', { value: function () {
  s049hold('picture');
  return Element.prototype.getBoundingClientRect.call(this);
} });
</script>
</body></html>`)
}

// pageHeldPDF: the page a PDF is made of, with the two page-side hooks a
// print runs through: beforeprint and the frame resize the paper layout makes.
// The row arms both and holds whichever of them this Chrome really passes;
// if neither fires, the row fails and says that the print cannot be held
// from the page on this Chrome.
func (s *Server) pageHeldPDF(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><title>Held pdf</title></head><body>
<h1>s049 pdf page</h1>
<p>Enough content for a printed page, with a second line so the layout has height.</p>
<script>
`+holdJS+`
window.addEventListener('beforeprint', function () { s049hold('pdf-beforeprint'); });
window.addEventListener('resize', function () { s049hold('pdf-resize'); });
</script>
</body></html>`)
}
