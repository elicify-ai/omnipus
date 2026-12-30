package browserpages

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// UploadReceipt records what the test website actually received in one event.
type UploadReceipt struct {
	Field string
	Files []string
}

// RepeatUploadSite serves a small form and records its network hand-overs.
type RepeatUploadSite struct {
	URL      string
	mu       sync.Mutex
	receipts []UploadReceipt
}

// StartRepeatUploadSite starts a separate origin on a fresh loopback port.
// mode is empty for a quiet page, "reject" to display a rejection, or
// "keep-first" to send everything but keep only the first file in the field.
func StartRepeatUploadSite(t *testing.T, mode string) *RepeatUploadSite {
	t.Helper()
	site := &RepeatUploadSite{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, repeatUploadPage, mode)
	})
	mux.HandleFunc("POST /receive", site.receive)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	site.URL = srv.URL
	return site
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
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

const repeatUploadPage = `<!doctype html><title>Upload</title>
<label for="photo">Photo</label><input id="photo" type="file" multiple>
<label for="other">Other</label><input id="other" type="file" multiple>
<button id="picker" onclick="pickerCount.textContent = Number(pickerCount.textContent) + 1; photo.click()">Choose files</button>
<output id="pickerCount">0</output>
<button id="info" onclick="infoCount.textContent = Number(infoCount.textContent) + 1">Info</button>
<output id="infoCount">0</output>
<div id="drop" style="width:200px;height:100px">Drop here</div>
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
    send(el.id, el.files);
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
drop.addEventListener('dragover', event => event.preventDefault());
drop.addEventListener('drop', event => {
  event.preventDefault();
  send('drop', event.dataTransfer.files);
});
</script>`
