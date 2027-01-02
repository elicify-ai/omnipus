package browserpages

// pages_files.go — /upload, /downloads and the /dl/* download endpoints
// (spec rows /upload, /downloads; FR-001, FR-002).
//
// Download endpoint claims (scenario S-002.x, all fixed by the spec):
//   Export    report.csv, 12 bytes, exactly "a;b\n1;2\n3;4\n"
//   Slow      streams for 30 s
//   Broken    announces 5 MB, cuts the connection after 1 MB
//   Huge      announces 600 MB
//   Odd name  suggested name "../../x:y?.csv" (the tool sanitises it, S-002.3)
//   Umlaut    suggested name "Überblick mit Leerzeichen.txt"
//   Many      starts six slow downloads with one click (S-002.12)
//   BigA/BigB announce 400 MB each and really complete (S-002.13)

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// ExportCSVBody is the exact body of /dl/report.csv (spec S-002.1: 12 bytes).
	ExportCSVBody = "a;b\n1;2\n3;4\n"
	// HugeAnnouncedBytes is what "Huge" announces (600 MB, 600 · 2^20).
	HugeAnnouncedBytes = 600 << 20
	// BrokenAnnouncedBytes / BrokenSentBytes: announces 5 MB, sends 1 MB.
	BrokenAnnouncedBytes = 5 << 20
	BrokenSentBytes      = 1 << 20
	// BigAnnouncedBytes is what BigA/BigB announce (400 MB, S-002.13).
	BigAnnouncedBytes = 400 << 20
)

func (s *Server) serveMainFiles(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/upload":
		s.pageUpload(w, r, site)
		return true
	case "/upload-receive":
		s.receiveUpload(w, r, site, "/upload")
		return true
	case "/downloads":
		s.pageDownloads(w, r, site)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/dl/") {
		s.serveDownload(w, r, site)
		return true
	}
	return false
}

// pageUpload: visible file field "Photo" (one file); button "Choose files"
// with a hidden field for several; drop area "Drop here"; the page prints
// names and sizes. With ?auto it sends a file as soon as it is chosen.
func (s *Server) pageUpload(w http.ResponseWriter, r *http.Request, site string) {
	// "?auto" is a valueless flag: presence decides (Get("auto") is "" for
	// /upload?auto, so the switch never turned on).
	auto := r.URL.Query().Has("auto")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Upload")+`
<h1 id="form-title">Upload</h1>
<label for="photo">Photo</label>
<input type="file" id="photo" name="photo">
<button type="button" id="pick">Choose files</button>
<input type="file" id="files" name="files" multiple style="display:none">
<button type="button" id="info">Info</button>
<span id="info-count">0</span>
<div id="drop" style="border:2px dashed #888; padding:24px; margin:8px;">Drop here</div>
<pre id="picked">nothing chosen</pre>
<script>
(function () {
  var auto = `+boolJS(auto)+`;
  function print(id, files) {
    var lines = files.map(function (f) { return f.name + ' ' + f.size; });
    document.getElementById('picked').textContent = lines.join('\n');
  }
  function chosen(id, files) {
    _rec('file-chosen', { id: id, files: files.map(function (f) { return { name: f.name, size: f.size }; }) });
    print(id, files);
  }
  document.getElementById('photo').addEventListener('change', function (e) {
    var files = Array.prototype.slice.call(e.target.files);
    chosen('photo', files);
    if (auto) send(files);
  });
  document.getElementById('pick').addEventListener('click', function () {
    document.getElementById('files').click();
  });
  // "Info" is a plain button with NO file picker; the page counts its clicks
  // (S-001.6: upload onto it clicks it once, then names that in the refusal).
  var infoClicks = 0;
  document.getElementById('info').addEventListener('click', function () {
    infoClicks++;
    document.getElementById('info-count').textContent = String(infoClicks);
    _rec('info-click', { count: infoClicks, trusted: true });
  });
  document.getElementById('files').addEventListener('change', function (e) {
    var files = Array.prototype.slice.call(e.target.files);
    chosen('files', files);
  });
  var drop = document.getElementById('drop');
  drop.addEventListener('dragover', function (e) { e.preventDefault(); });
  drop.addEventListener('drop', function (e) {
    e.preventDefault();
    var files = Array.prototype.slice.call(e.dataTransfer.files);
    _rec('file-dropped', { id: 'drop', trusted: _trust(e),
      files: files.map(function (f) { return { name: f.name, size: f.size }; }) });
    print('drop', files);
  });
  function send(files) {
    if (!files.length) return;
    var fd = new FormData();
    files.forEach(function (f) { fd.append('file', f, f.name); });
    fetch('/upload-receive', { method: 'POST', body: fd })
      .then(function () { _rec('upload-sent', { id: 'photo', count: files.length }); });
  }
})();
</script>
`+pageFooter)
}

func boolJS(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// receiveUpload parses a multipart upload and records the files the server
// actually received: names, declared sizes and received byte counts.
func (s *Server) receiveUpload(w http.ResponseWriter, r *http.Request, site, page string) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, "bad multipart: "+err.Error(), http.StatusBadRequest)
		return
	}
	files := []map[string]any{}
	for _, headers := range r.MultipartForm.File {
		for _, h := range headers {
			f, err := h.Open()
			if err != nil {
				continue
			}
			var buf strings.Builder
			chunk := make([]byte, 32*1024)
			for {
				n, rerr := f.Read(chunk)
				buf.Write(chunk[:n])
				if rerr != nil {
					break
				}
			}
			_ = f.Close()
			files = append(files, map[string]any{
				"name": h.Filename, "size": h.Size, "bytes": buf.Len(),
			})
		}
	}
	s.mu.Lock()
	s.receivedUploads = append(s.receivedUploads, files...)
	s.mu.Unlock()
	s.record(site, page, "upload-received", map[string]any{"files": files})
	w.WriteHeader(http.StatusNoContent)
}

// pageDownloads: the export/slow/broken/huge/odd/many/big buttons (spec row
// /downloads). Every button is an <a> so a plain click starts the download
// the way a page would.
func (s *Server) pageDownloads(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Downloads")+`
<h1 id="form-title">Downloads</h1>
<p><a id="export" href="/dl/report.csv">Export</a></p>
<p><a id="slow" href="/dl/slow.csv">Slow</a></p>
<p><a id="broken" href="/dl/broken.csv">Broken</a></p>
<p><a id="huge" href="/dl/huge.csv">Huge</a></p>
<p><a id="odd" href="/dl/odd.csv">Odd name</a></p>
<p><a id="umlaut" href="/dl/umlaut.txt">Umlaut</a></p>
<p><button type="button" id="many" onclick="startMany()">Many</button></p>
<p><button type="button" id="burst" onclick="burstGroup(1)">Burst</button></p>
<p><a id="big-a" href="/dl/big-a.csv">Big A</a></p>
<p><a id="big-b" href="/dl/big-b.csv">Big B</a></p>
<script>
function startMany() {
  for (var i = 1; i <= 6; i++) {
    var a = document.createElement('a');
    a.href = '/dl/many-' + i + '.csv';
    a.download = 'many-' + i + '.csv';
    document.body.appendChild(a);
    a.click();
  }
}
// "Burst" starts instant (non-streamed) downloads that all END quickly —
// the 25-ended state S-002.7's named-20-"5 more" result needs. The links
// carry the "download" attribute: without it each plain link is a page
// change and replaces the one before (only burst-25 ever
// started). Chrome starts only a few per go, so the 25 are pressed in five
// groups of five, each group after the one before is saved;
// the test calls burstGroup(n) itself, outside the tools.
function burstGroup(n) {
  for (var i = 1; i <= 5; i++) {
    var k = (n - 1) * 5 + i;
    if (k > 25) return;
    var a = document.createElement('a');
    a.href = '/dl/burst-' + k + '.csv';
    a.download = 'burst-' + k + '.csv';
    document.body.appendChild(a);
    a.click();
  }
}
</script>
`+pageFooter)
}

// serveDownload dispatches /dl/*.
func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, site string) {
	name := strings.TrimPrefix(r.URL.Path, "/dl/")
	switch name {
	case "report.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "report.csv", "announced": float64(len(ExportCSVBody))})
		attachment(w, `filename="report.csv"`)
		http.ServeContent(w, r, "report.csv", time.Now(), strings.NewReader(ExportCSVBody))
	case "slow.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "slow.csv", "announced": float64(30 << 20)})
		attachment(w, `filename="slow.csv"`)
		w.Header().Set("Content-Length", "31457280")
		start := time.Now()
		// The announced 30 MB are really sent: 30 MiB in 128 KiB pieces with
		// a 125 ms pause is about half a minute of stream. The old 1 KB/10 ms
		// stream sent only about 3 MB, so Chrome saw the announced length
		// never arrive and failed the download — S-008.4's file never existed.
		writeChunked(w, 30<<20, 128<<10, 125*time.Millisecond)
		// When the connection really ended — S-002.8 asserts the turn's end
		// reaches the page well before the 30 s stream is over.
		s.record(site, r.URL.Path, "download-ended", map[string]any{
			"name": "slow.csv", "elapsed_ms": float64(time.Since(start).Milliseconds())})
	case "broken.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "broken.csv", "announced": float64(BrokenAnnouncedBytes)})
		attachment(w, `filename="broken.csv"`)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", BrokenAnnouncedBytes))
		writeChunked(w, BrokenSentBytes, 16<<10, 5*time.Millisecond)
		// cut: return without the announced bytes; the hijacked conn dies below
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	case "huge.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "huge.csv", "announced": float64(HugeAnnouncedBytes)})
		attachment(w, `filename="huge.csv"`)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", HugeAnnouncedBytes))
		s.streamFor(w, r, 30*time.Second)
	case "odd.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "odd.csv"})
		// Suggested name "../../x:y?.csv" — every separator the spec's name
		// rule lists, delivered as RFC 5987 filename* so Chrome's suggested
		// name carries them to the download manager.
		attachment(w, `filename*=UTF-8''%2E%2E%2F%2E%2E%2Fx%3Ay%3F.csv`)
		http.ServeContent(w, r, "odd.csv", time.Now(), strings.NewReader("odd\n"))
	case "umlaut.txt":
		s.record(site, r.URL.Path, "download", map[string]any{"name": "umlaut.txt"})
		attachment(w, `filename*=UTF-8''%C3%9Cberblick%20mit%20Leerzeichen.txt`)
		http.ServeContent(w, r, "umlaut.txt", time.Now(), strings.NewReader("umlaut\n"))
	case "big-a.csv", "big-b.csv":
		s.record(site, r.URL.Path, "download", map[string]any{"name": name, "announced": float64(BigAnnouncedBytes)})
		attachment(w, `filename="`+name+`"`)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", BigAnnouncedBytes))
		// Really complete: 400 MiB of zeros in 8 MiB chunks (~2.6 s on loopback).
		chunk := make([]byte, 8<<20)
		for sent := 0; sent < BigAnnouncedBytes; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
	default:
		if strings.HasPrefix(name, "many-") {
			s.record(site, r.URL.Path, "download", map[string]any{"name": name, "announced": float64(4 << 20)})
			attachment(w, `filename="`+name+`"`)
			// Announced and sent size must MATCH: the old
			// 8 s stream sent only ~0.8 MB of the announced 4 MB, so every
			// download ended broken off (M-07). Exactly 4 MB in ~2.7 s — long
			// enough that all six requests of one Many click overlap, short
			// enough that the five kept ones end well within a wait.
			w.Header().Set("Content-Length", "4194304")
			writeChunked(w, 4<<20, 32<<10, 80*time.Millisecond)
			return
		}
		if strings.HasPrefix(name, "burst-") {
			// Instant: served in one write, so all 25 END within moments
			// (S-002.7 needs 25 ENDED downloads, not 25 running ones).
			s.record(site, r.URL.Path, "download", map[string]any{"name": name, "announced": float64(16)})
			attachment(w, `filename="`+name+`"`)
			http.ServeContent(w, r, name, time.Now(), strings.NewReader("burst\n"))
			return
		}
		http.NotFound(w, r)
	}
}

func attachment(w http.ResponseWriter, filenameParam string) {
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; "+filenameParam)
}

// writeChunked writes total bytes in chunk-size pieces with the given pause,
// flushing after each piece, until done or the client goes away.
func writeChunked(w http.ResponseWriter, total, chunk int, pause time.Duration) {
	buf := make([]byte, chunk)
	for sent := 0; sent < total; sent += chunk {
		if _, err := w.Write(buf); err != nil {
			return
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(pause)
	}
}

// streamFor writes 1 KB every 10 ms until the total duration passes or the
// client (or the test's context deadline) goes away.
func (s *Server) streamFor(w http.ResponseWriter, r *http.Request, total time.Duration) {
	ctx := r.Context()
	deadline := time.Now().Add(total)
	kbBuf := make([]byte, 1024)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if _, err := w.Write(kbBuf); err != nil {
			return
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(10 * time.Millisecond)
	}
}
