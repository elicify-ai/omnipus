package browserpages

import (
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

// UploadReceipt records what the test website actually received in one event.
type UploadReceipt struct {
	Field string
	Files []string
}

// RepeatUploadSite serves a small form and records its network hand-overs.
type RepeatUploadSite struct {
	URL         string
	mu          sync.Mutex
	receipts    []UploadReceipt
	loads       atomic.Int64
	srv         *httptest.Server
	hold        chan struct{}
	releaseOnce sync.Once
}

// StartRepeatUploadSite starts a separate origin on a fresh loopback port.
// mode is empty for a quiet page, "reject" to display a rejection,
// "keep-first" to send everything but keep only the first file in the field,
// or "hold" to record each receipt and then keep the sending page waiting
// until Release.
func StartRepeatUploadSite(t *testing.T, mode string) *RepeatUploadSite {
	t.Helper()
	site := &RepeatUploadSite{}
	if mode == "hold" {
		site.hold = make(chan struct{})
	}
	page := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/elsewhere" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, repeatUploadPage, site.loads.Add(1), mode)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", page)
	mux.HandleFunc("GET /elsewhere", page)
	mux.HandleFunc("GET /embedded", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, repeatUploadEmbeddedPage, html.EscapeString(repeatUploadFramePage))
	})
	mux.HandleFunc("POST /receive", site.receive)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(site.Release)
	site.srv, site.URL = srv, srv.URL
	return site
}

// ServeTLS stops the plain server and serves the same pages and receipts over
// https on the same host and port, so that only the scheme of the address
// differs. The certificate is a test one: the browser has to be told to accept
// it.
func (s *RepeatUploadSite) ServeTLS(t *testing.T) {
	t.Helper()
	address, handler := s.srv.Listener.Addr().String(), s.srv.Config.Handler
	s.srv.Close()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("browserpages: listen again on %s: %v", address, err)
	}
	srv := httptest.NewUnstartedServer(handler)
	if err := srv.Listener.Close(); err != nil {
		t.Fatalf("browserpages: close the unused listener: %v", err)
	}
	srv.Listener = ln
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s.srv, s.URL = srv, srv.URL
}

// Release lets a send held by mode "hold" answer. It is harmless in other modes.
func (s *RepeatUploadSite) Release() {
	if s.hold != nil {
		s.releaseOnce.Do(func() { close(s.hold) })
	}
}

// Receipts returns the recorded hand-overs in order, with their file names
// and byte counts. Call after the tool returns: the page waits for each send.
func (s *RepeatUploadSite) Receipts() []UploadReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.receipts)
}

func (s *RepeatUploadSite) receive(w http.ResponseWriter, r *http.Request) {
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	receipt := UploadReceipt{Field: r.URL.Query().Get("field")}
	for {
		part, nextErr := reader.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			http.Error(w, nextErr.Error(), http.StatusBadRequest)
			return
		}
		size, readErr := io.Copy(io.Discard, part)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		receipt.Files = append(receipt.Files, fmt.Sprintf("%s %d", part.FileName(), size))
	}
	s.mu.Lock()
	s.receipts = append(s.receipts, receipt)
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		<-hold
	}
	w.WriteHeader(http.StatusNoContent)
}

const repeatUploadPage = `<!doctype html><title>Upload</title>
<label for="photo">Photo</label><input id="photo" type="file" multiple>
<label for="other">Other</label><input id="other" type="file" multiple>
<input id="front" name="attachment" type="file" multiple>
<input id="back" name="attachment" type="file" multiple>
<input id="resume-%d" name="resume" type="file" multiple>
<input type="file" multiple data-unnamed="one">
<input type="file" multiple data-unnamed="two">
<button id="picker" onclick="pickerCount.textContent = Number(pickerCount.textContent) + 1; photo.click()">Pick photos</button>
<output id="pickerCount">0</output>
<button id="pickFront" onclick="frontPickerCount.textContent = Number(frontPickerCount.textContent) + 1; document.getElementById('front').click()">Pick front</button>
<output id="frontPickerCount">0</output>
<button id="info" onclick="infoCount.textContent = Number(infoCount.textContent) + 1">Info</button>
<output id="infoCount">0</output>
<div id="drop" style="width:200px;height:100px">Drop here</div>
<output id="hoverCount">0</output>
<output id="status"></output>
<script>
const mode = %q;
function send(field, files) {
  const body = new FormData();
  for (const file of files) body.append('file', file);
  // A synchronous receipt makes both the presence and absence of a send
  // observable as soon as the tool returns, even across tabs and reloads.
  const req = new XMLHttpRequest();
  req.open('POST', '/receive?field=' + field, false);
  req.send(body);
  if (req.status !== 204) throw new Error('Receipt failed: ' + req.status);
}
for (const el of document.querySelectorAll('input[type=file]')) {
  el.addEventListener('change', () => {
    if (!el.files.length) return;
    send(el.getAttribute('data-send') || el.id || el.getAttribute('data-unnamed') || '', el.files);
    if (mode === 'keep-first') {
      const kept = new DataTransfer();
      kept.items.add(el.files[0]);
      el.files = kept.files;
    } else {
      el.value = '';
    }
    if (mode === 'reject') document.querySelector('#status').textContent = 'File rejected';
  });
}
const drop = document.querySelector('#drop');
const hoverCount = document.querySelector('#hoverCount');
function hovered() { hoverCount.textContent = Number(hoverCount.textContent) + 1; }
drop.addEventListener('dragenter', event => { event.preventDefault(); hovered(); });
drop.addEventListener('dragover', event => { event.preventDefault(); hovered(); });
drop.addEventListener('drop', event => {
  event.preventDefault();
  send('drop', event.dataTransfer.files);
});
</script>`

const repeatUploadEmbeddedPage = `<!doctype html><title>Top upload</title>
<label for="top-photo">Photo</label><input id="top-photo" type="file" multiple>
<script>
document.getElementById('top-photo').addEventListener('change', () => {
  const el = document.getElementById('top-photo');
  if (!el.files.length) return;
  const body = new FormData();
  for (const file of el.files) body.append('file', file);
  const req = new XMLHttpRequest();
  req.open('POST', '/receive?field=top-photo', false);
  req.send(body);
  if (req.status !== 204) throw new Error('Receipt failed: ' + req.status);
  el.value = '';
});
</script>
<iframe id="embed" title="Upload frame" width="320" height="180" srcdoc="%s"></iframe>`

const repeatUploadFramePage = `<!doctype html><title>Frame upload</title>
<label for="frame-photo">Photo</label><input id="frame-photo" type="file" multiple>
<script>
document.getElementById('frame-photo').addEventListener('change', () => {
  const el = document.getElementById('frame-photo');
  if (!el.files.length) return;
  const body = new FormData();
  for (const file of el.files) body.append('file', file);
  const req = new XMLHttpRequest();
  req.open('POST', '/receive?field=embedded-photo', false);
  req.send(body);
  if (req.status !== 204) throw new Error('Receipt failed: ' + req.status);
  el.value = '';
});
</script>`
