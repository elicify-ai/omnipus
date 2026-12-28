// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// OfficeRenderer draws Office files for preview_document (#2054 stage 2): it
// starts the built-in Chrome (ADR-052) for one call, opens the Office render
// host page — the same page and viewers the Library uses — hands it the file
// bytes, and takes one picture per page, slide or sheet.
//
// Render page contract (A1's host page, src/office-render/protocol.ts):
//
//   - URL: the SPA's office-render.html, loaded at officeRenderOrigin. Every
//     request the page makes is answered in process by the gateway's own SPA
//     handler (same file, same headers, including the host page's strict
//     policy), so nothing reaches the network; any other origin is refused.
//   - Messages: the page posts {source: "omnipus-office-render", type:
//     "ready"} to its parent once it listens, then "rendered" or "failed".
//     "rendered" carries noCache: true when the pictures show values of that
//     moment (Excel volatile functions or a stopped time budget); the result
//     is then marked NoCache and never kept in the page cache (AD-9).
//     Opened as a top-level tab its parent is itself, so a recorder installed
//     before the page's own scripts sees every message.
//   - Input: {source: "omnipus-office-render", type: "render", format:
//     "docx"|"pptx", bytes: ArrayBuffer}, posted with the buffer transferred
//     (the same message the Library frame sends).
//   - Pages: every element with data-office-page, in document order, with the
//     optional data-page-aspect (Word page height/width) and, for Excel,
//     data-sheet-name, data-rows-shown, data-cols-shown, data-rows-total and
//     data-cols-total. Until the page marks its pages, Word falls back to
//     docx-preview's page sections (section.docx, aspect from their page
//     size). PowerPoint needs the markers (the Library list mounts slides
//     lazily, so counting mounted slides would be wrong), and the page does
//     not draw Excel yet: both fail with that reason instead of guessing.
//
// One render at a time per renderer (the preview admission's Office slot
// already serialises calls; this lock keeps a second caller honest).
type OfficeRenderer struct {
	cfg      func() (BrowserConfig, error)
	host     http.Handler
	execPath execPathCaches
	mu       sync.Mutex

	// launch is a test seam; nil means launchManagedPipe.
	launch func(ctx context.Context, execPath string, cfg pipeLaunchConfig) (*pipeLaunchResult, error)
}

// officeRenderOrigin is the page's origin. It never resolves (.invalid, RFC
// 6761) and Chrome is started with every name mapped to "not found" and a
// dead proxy, so even a request that escaped the interception could not
// leave the machine.
const officeRenderOrigin = "https://office-render.omnipus.invalid"

// OfficeRenderHostFile is the host page's file name in the SPA build. It is
// the gateway's officeRenderHostPath; the gateway passes the SPA handler and
// tests tie both to vite.config.ts.
const OfficeRenderHostFile = "office-render.html"

// officeRenderReadyTimeout bounds the wait for the page to draw the file,
// inside the call's own deadline.
const officeRenderReadyTimeout = 90 * time.Second

// officeRenderSource marks every message of the host page's protocol.
const officeRenderSource = "omnipus-office-render"

// officeRenderPageFormats are the formats the host page draws today.
var officeRenderPageFormats = map[string]bool{"docx": true, "pptx": true, "xlsx": true}

// officeRenderViewport is the window size the page is drawn at: wider than a
// Word page, so the page's fit-to-width never scales pages down.
const officeRenderViewportW, officeRenderViewportH = 1600, 1200

// officeRenderRecorder runs before the page's own scripts and records the
// protocol messages the page posts to its parent (itself, in a tab).
const officeRenderRecorder = `(() => {
  const st = { ready: false, outcome: "", noCache: false };
  Object.defineProperty(window, "__omnipusOfficeRender", { value: st });
  window.addEventListener("message", (e) => {
    const d = e.data;
    if (!d || typeof d !== "object" || d.source !== "omnipus-office-render") return;
    if (d.type === "ready") st.ready = true;
    else if (d.type === "rendered" || d.type === "failed") { st.outcome = d.type; st.noCache = d.noCache === true; }
  });
})()`

// NewOfficeRenderer builds the renderer. cfg returns the current browser
// configuration (exec path, profile folder, packaged/PATH trust); host
// serves the SPA build (the gateway's SPA handler).
func NewOfficeRenderer(cfg func() (BrowserConfig, error), host http.Handler) *OfficeRenderer {
	return &OfficeRenderer{cfg: cfg, host: host}
}

// OfficeRenderBrowserConfig is the browser configuration an Office render
// uses: the defaults plus the operator's exec path, profile folder and the
// packaged/PATH trust switches — the same keys the browser tools honour.
func OfficeRenderBrowserConfig(c *config.Config) (BrowserConfig, error) {
	bc, err := DefaultConfig()
	if err != nil {
		return BrowserConfig{}, err
	}
	if c == nil {
		return bc, nil
	}
	b := c.Tools.Browser
	if b.ProfileDir != "" {
		bc.ProfileDir = b.ProfileDir
	}
	if b.ExecPath != "" {
		bc.ExecPath = b.ExecPath
	}
	bc.PreferPackaged = b.PreferPackaged
	bc.TrustPathChrome = b.TrustPathChrome
	return bc, nil
}

// officePageBox is one page element's geometry and notes, read from the page.
type officePageBox struct {
	X, Y, W, H float64
	Aspect     float64
	Sheet      string
	RowsShown  int
	ColsShown  int
	RowsTotal  int
	ColsTotal  int
}

// officeShot is one picture to take.
type officeShot struct {
	clip page.Viewport
	note string
}

// RenderOffice implements preview.OfficeRenderer.
func (r *OfficeRenderer) RenderOffice(ctx context.Context, req preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	if r == nil || r.host == nil {
		return nil, &preview.BrowserMissingError{Detail: "the render page is not part of this build"}
	}
	format := strings.TrimPrefix(req.Ext, ".")
	if format != "docx" && format != "xlsx" && format != "pptx" {
		return nil, fmt.Errorf("unsupported Office format %q", req.Ext)
	}
	if !officeRenderPageFormats[format] {
		return nil, fmt.Errorf("the render page cannot draw .%s files yet", format)
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg == nil {
		return nil, errors.New("no browser configuration")
	}
	bc, err := r.cfg()
	if err != nil {
		return nil, fmt.Errorf("browser configuration: %w", err)
	}
	bc.Headless = true
	bc.ExtensionID, bc.ExtensionDir = "", ""
	// AD-4 (#2054 shape 1): every Chrome start of this call, the resolver's
	// version probe included, first passes the preview's start-time writer
	// check; a refusal is returned unchanged and nothing is started.
	execPath, err := r.execPath.resolveChecked(ctx, bc, func(path string) error {
		return officeChromeStartCheck(req, path)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var refused *startCheckError
		if errors.As(err, &refused) {
			return nil, refused.err
		}
		return nil, &preview.BrowserMissingError{Detail: err.Error()}
	}
	// Pin one absolute program: a bare exec_path such as "chrome" was checked
	// as the file in the working folder, but launched as-is the system would
	// search PATH and could run a different, unchecked file. The absolute path
	// is what the check below covers and exactly what is launched.
	execPath, err = filepath.Abs(execPath)
	if err != nil {
		return nil, &preview.BrowserMissingError{Detail: fmt.Sprintf("browser path: %v", err)}
	}

	profile, err := officeRenderProfileDir(bc.ProfileDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rmErr := os.RemoveAll(profile); rmErr != nil {
			logger.WarnCF("browser", "Office render: removing the temporary profile failed",
				map[string]any{"dir": profile, "error": rmErr.Error()})
		}
	}()
	bc.ProfileDir = profile
	cmdline := managedExecAllocatorOpts(bc, "")
	args := append(cmdline.Args, officeRenderIsolationFlags()...)
	launch := r.launch
	if launch == nil {
		launch = launchManagedPipe
	}
	// The resolver hands back a configured, cached or packaged path without
	// running it, and an authority may have appeared while a probe ran:
	// check the binary about to be launched, with the authorities read now.
	if refusal := officeChromeStartCheck(req, execPath); refusal != nil {
		return nil, refusal
	}
	started, err := launch(ctx, execPath, pipeLaunchConfig{args: args, env: cmdline.Env, userDataDir: profile})
	if err != nil {
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	defer started.cancel()

	tab, closeTab := chromedp.NewContext(started.rootCtx)
	defer closeTab()
	stopOnCall := context.AfterFunc(ctx, closeTab)
	defer stopOnCall()

	return r.render(ctx, tab, req, format)
}

// officeChromeProgram names the built-in Chrome in the AD-4 refusal text.
const officeChromeProgram = "The built-in browser for Office previews"

// officeChromeStartCheck is the preview's one start-time writer check
// (preview.CheckProgramStart) for a Chrome binary about to be started for
// an Office preview, with the write authorities read now (req.WriteRoots).
// A request without WriteRoots comes from outside the preview service and
// has no agent authorities to check against.
func officeChromeStartCheck(req preview.OfficeRenderRequest, execPath string) error {
	var roots []component.WriteRoot
	if req.WriteRoots != nil {
		roots = req.WriteRoots()
	}
	for _, root := range chromeProgramRoots(execPath) {
		if err := preview.CheckProgramStart(officeChromeProgram, root, roots); err != nil {
			return err
		}
	}
	return nil
}

// chromeProgramRoots are the folders the writer check covers for a Chrome
// binary: the folder it is run from and, when the binary is a symlink (a
// Chrome on PATH), the folder of the file it resolves to. On macOS the folder
// is the enclosing .app bundle, whose frameworks the binary loads. A binary
// that cannot be resolved keeps the first only; its start then fails on its
// own.
func chromeProgramRoots(execPath string) []string {
	roots := []string{chromeBundleRoot(execPath)}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		if root := chromeBundleRoot(resolved); root != roots[0] {
			roots = append(roots, root)
		}
	}
	return roots
}

// chromeBundleRoot is the nearest enclosing ".app" folder of execPath, else
// the folder execPath is in. The suffix is matched in any letter case: macOS
// volumes are usually case-insensitive, so "Google Chrome.APP" names the same
// bundle as "Google Chrome.app", and matching only the lowercase spelling
// would check the MacOS folder alone and miss its sibling resources.
func chromeBundleRoot(execPath string) string {
	dir := filepath.Dir(execPath)
	for d := dir; ; {
		if strings.EqualFold(filepath.Ext(d), ".app") {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

// officeRenderProfileDir makes a fresh, private Chrome profile next to the
// browser tools' profiles (inside the gateway's allowed folders), removed
// after the call: no cookies, storage or history survive a render.
func officeRenderProfileDir(profileDir string) (string, error) {
	base := filepath.Join(filepath.Dir(profileDir), "office-render")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", fmt.Errorf("the render profile folder could not be made: %w", err)
	}
	dir, err := os.MkdirTemp(base, "render-")
	if err != nil {
		return "", fmt.Errorf("the render profile folder could not be made: %w", err)
	}
	return dir, nil
}

// officeRenderIsolationFlags is the network floor under the interception:
// every host name resolves to nothing and every connection goes to a dead
// proxy, loopback included.
func officeRenderIsolationFlags() []string {
	return []string{
		"--host-resolver-rules=MAP * ~NOTFOUND",
		"--proxy-server=http://127.0.0.1:9",
		"--proxy-bypass-list=<-loopback>",
		"--disable-component-update",
		"--disable-domain-reliability",
		"--no-pings",
	}
}

func (r *OfficeRenderer) render(ctx context.Context, tab context.Context, req preview.OfficeRenderRequest, format string) (*preview.OfficeRenderResult, error) {
	// The tab must exist before it can be watched.
	if err := chromedp.Do(tab); err != nil {
		return nil, fmt.Errorf("the render page did not open: %w", err)
	}
	listenTab(tab, func(ev any) {
		if paused, ok := ev.(*fetch.EventRequestPaused); ok {
			go r.answer(tab, paused)
		}
	})
	if err := runTab(tab,
		newTabCommand(fetch.Enable, fetch.EnableParams{
			Patterns: []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}},
		}),
		tabStep(chromedp.EmulateViewport(officeRenderViewportW, officeRenderViewportH)),
		// A tab opened in headless Chrome is hidden (visibilityState "hidden"), so
		// requestAnimationFrame never fires and the viewers never finish drawing.
		// Activate it so the page runs as a shown page.
		newTabCommand(page.BringToFront, cdp.Empty{}),
		newTabCommand(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: officeRenderRecorder}),
		tabStep(chromedp.Navigate(officeRenderOrigin+"/"+OfficeRenderHostFile)),
	); err != nil {
		return nil, fmt.Errorf("the render page did not open: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(tab, officeRenderReadyTimeout)
	defer cancel()
	if err := waitOfficeState(waitCtx, false); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("the render page did not start: %w", err)
	}
	if err := postOfficeBytes(tab, req, format); err != nil {
		return nil, fmt.Errorf("the file could not be handed to the render page: %w", err)
	}
	noCache, err := waitOfficeOutcome(waitCtx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	boxes, err := readOfficeBoxes(tab, format)
	if err != nil {
		return nil, err
	}
	if len(boxes) == 0 && format == "pptx" {
		return nil, errors.New("the render page does not mark its slides (data-office-page) yet")
	}
	shots, approximate := planOfficeShots(boxes, format, req.MaxLongEdge)
	if len(shots) == 0 {
		return nil, errors.New("the render page drew no pages")
	}
	first, last, err := req.Select(len(shots))
	if err != nil {
		return nil, err
	}
	out := &preview.OfficeRenderResult{PageCount: len(shots), Approximate: approximate, NoCache: noCache}
	for n := first; n <= last; n++ {
		shot := shots[n-1]
		clip := shot.clip
		whole := true
		picture, err := chromedp.Call(tab, page.CaptureScreenshot, page.CaptureScreenshotParams{
			Format:                page.CaptureScreenshotFormatPng,
			Clip:                  &clip,
			CaptureBeyondViewport: &whole,
			FromSurface:           &whole,
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("picture of page %d failed: %w", n, err)
		}
		out.Pages = append(out.Pages, preview.Page{
			Number: n,
			Width:  int(math.Round(clip.Width * clip.Scale)),
			Height: int(math.Round(clip.Height * clip.Scale)),
			PNG:    picture.Data,
		})
		if shot.note != "" {
			out.Notes = append(out.Notes, shot.note)
		}
	}
	return out, nil
}

// answer serves one paused request from the SPA build, or refuses it. Only
// GET requests to the render origin are answered; everything else (another
// origin, data the page tries to send) fails as blocked.
func (r *OfficeRenderer) answer(tab context.Context, ev *fetch.EventRequestPaused) {
	u, err := url.Parse(ev.Request.URL)
	if err != nil || ev.Request.Method != http.MethodGet || u.Scheme+"://"+u.Host != officeRenderOrigin {
		_, failErr := chromedp.Call(tab, fetch.FailRequest, fetch.FailRequestParams{
			RequestID:   ev.RequestID,
			ErrorReason: network.ErrorReasonBlockedByClient,
		})
		if failErr != nil && tab.Err() == nil {
			logger.DebugCF("browser", "Office render: refusing a request failed", map[string]any{"error": failErr.Error()})
		}
		return
	}
	rec := &officeResponse{header: http.Header{}, status: http.StatusOK}
	hreq, err := http.NewRequestWithContext(tab, http.MethodGet, u.RequestURI(), nil)
	if err == nil {
		r.host.ServeHTTP(rec, hreq)
	} else {
		rec.status = http.StatusBadRequest
	}
	headers := make([]*fetch.HeaderEntry, 0, len(rec.header))
	for name, values := range rec.header {
		for _, v := range values {
			headers = append(headers, &fetch.HeaderEntry{Name: name, Value: v})
		}
	}
	_, err = chromedp.Call(tab, fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID:       ev.RequestID,
		ResponseCode:    int64(rec.status),
		ResponseHeaders: headers,
		Body:            rec.body.Bytes(),
	})
	if err != nil && tab.Err() == nil {
		logger.DebugCF("browser", "Office render: answering a request failed",
			map[string]any{"path": u.Path, "error": err.Error()})
	}
}

// officeResponse is an in-memory http.ResponseWriter for the SPA handler.
type officeResponse struct {
	header http.Header
	status int
	wrote  bool
	body   bytes.Buffer
}

func (w *officeResponse) Header() http.Header { return w.header }

func (w *officeResponse) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
}

func (w *officeResponse) Write(p []byte) (int, error) {
	w.wrote = true
	return w.body.Write(p)
}

// waitOfficeState polls the recorder until the page said "ready"
// (outcome=false) or until it reported its outcome (outcome=true). A
// "failed" report carries no reason by design (the page never sends text
// from the file).
func waitOfficeState(ctx context.Context, outcome bool) error {
	_, err := pollOfficeState(ctx, outcome)
	return err
}

// waitOfficeOutcome waits for the page's "rendered" report and returns its
// noCache flag (true: never keep these pictures, AD-9).
func waitOfficeOutcome(ctx context.Context) (noCache bool, err error) {
	return pollOfficeState(ctx, true)
}

func pollOfficeState(ctx context.Context, outcome bool) (noCache bool, err error) {
	const expr = `(() => { const s = window.__omnipusOfficeRender; return s ? [String(s.ready), s.outcome, String(s.noCache === true)] : ["false", "", "false"]; })()`
	for {
		var state []string
		// A third field is the "rendered" report's noCache flag; a state
		// without it reports no flag, which is the page's own default.
		if err := runTab(ctx, evaluateScript(expr, &state)); err == nil && len(state) >= 2 {
			switch {
			case state[1] == "failed":
				return false, errors.New("the render page could not draw the file")
			case outcome && state[1] == "rendered":
				return len(state) >= 3 && state[2] == "true", nil
			case !outcome && state[0] == "true":
				return false, nil
			}
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("the render page did not finish within %s", officeRenderReadyTimeout)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// officeChunkBytes is the size of one byte chunk sent to the page (decoded).
const officeChunkBytes = 3 << 20

// postOfficeBytes sends the file to the page in chunks and posts it as one
// transferred ArrayBuffer, the same message shape the Library frame gets.
func postOfficeBytes(tab context.Context, req preview.OfficeRenderRequest, format string) error {
	const slot = "__omnipusOfficeRenderBytes"
	if err := runTab(tab, evaluateScript(fmt.Sprintf("window.%s = new Uint8Array(%d); 0", slot, len(req.Data)), nil)); err != nil {
		return err
	}
	for off := 0; off < len(req.Data); off += officeChunkBytes {
		end := min(off+officeChunkBytes, len(req.Data))
		expr := fmt.Sprintf(`(() => { const s = atob(%q); const b = window.%s; for (let i = 0; i < s.length; i++) b[%d + i] = s.charCodeAt(i); return 0; })()`,
			base64.StdEncoding.EncodeToString(req.Data[off:end]), slot, off)
		if err := runTab(tab, evaluateScript(expr, nil)); err != nil {
			return err
		}
	}
	meta, err := json.Marshal(map[string]any{
		"source": officeRenderSource,
		"type":   "render",
		"format": format,
	})
	if err != nil {
		return err
	}
	post := fmt.Sprintf(`(() => { const b = window.%s; delete window.%s; const m = Object.assign(%s, {bytes: b.buffer}); window.postMessage(m, "*", [b.buffer]); return 0; })()`,
		slot, slot, meta)
	return runTab(tab, evaluateScript(post, nil))
}

// readOfficeBoxes reads every page element's position (document
// coordinates) and its optional attributes. Word falls back to
// docx-preview's page sections when the page marks none; their aspect comes
// from the page size docx-preview writes (width and min-height, same unit).
func readOfficeBoxes(tab context.Context, format string) ([]officePageBox, error) {
	fallback := ""
	if format == "docx" {
		fallback = "section.docx"
	}
	expr := fmt.Sprintf(`(() => {
  let els = [...document.querySelectorAll("[data-office-page]")];
  const fb = %q;
  if (els.length === 0 && fb) els = [...document.querySelectorAll(fb)];
  return els.map((e) => {
    const r = e.getBoundingClientRect(); const d = e.dataset;
    let aspect = d.pageAspect || "";
    if (!aspect && e.style.width && e.style.minHeight) {
      const w = parseFloat(e.style.width), h = parseFloat(e.style.minHeight);
      if (w > 0 && h > 0 && e.style.width.replace(/[0-9.]/g, "") === e.style.minHeight.replace(/[0-9.]/g, "")) aspect = h / w;
    }
    return [r.left + window.scrollX, r.top + window.scrollY, r.width, r.height,
      aspect, d.sheetName || "", d.rowsShown || "", d.colsShown || "", d.rowsTotal || "", d.colsTotal || ""].map(String);
  });
})()`, fallback)
	var raw [][]string
	if err := runTab(tab, evaluateScript(expr, &raw)); err != nil {
		return nil, fmt.Errorf("the page layout could not be read: %w", err)
	}
	boxes := make([]officePageBox, 0, len(raw))
	for _, row := range raw {
		if len(row) != 10 {
			return nil, errors.New("the page layout could not be read")
		}
		num := func(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }
		count := func(s string) int { n, _ := strconv.Atoi(s); return n }
		boxes = append(boxes, officePageBox{
			X: num(row[0]), Y: num(row[1]), W: num(row[2]), H: num(row[3]),
			Aspect: num(row[4]), Sheet: row[5],
			RowsShown: count(row[6]), ColsShown: count(row[7]), RowsTotal: count(row[8]), ColsTotal: count(row[9]),
		})
	}
	return boxes, nil
}

// wordPageAspect is the fallback Word page proportion (A4 portrait,
// height/width) when the page does not state one.
const wordPageAspect = 297.0 / 210.0

// planOfficeShots turns page elements into pictures: Word pages taller than
// one page are cut into fixed-height slices at page proportions (ruling Q6);
// Excel sheets are clipped to the top-left area that fits maxLongEdge
// (ruling Q5); every picture's long edge stays within maxLongEdge (ruling
// Q4).
func planOfficeShots(boxes []officePageBox, format string, maxLongEdge int) ([]officeShot, bool) {
	limit := float64(maxLongEdge)
	var shots []officeShot
	approximate := false
	for _, b := range boxes {
		if b.W < 1 || b.H < 1 {
			continue
		}
		switch format {
		case "docx":
			aspect := b.Aspect
			if aspect <= 0 {
				aspect = wordPageAspect
			}
			sliceH := b.W * aspect
			// A page up to 2% over its proportion is one page (rounding).
			if b.H <= sliceH*1.02 {
				shots = append(shots, officeShot{clip: scaledClip(b.X, b.Y, b.W, b.H, limit)})
				continue
			}
			approximate = true
			for y := 0.0; y < b.H-0.5; y += sliceH {
				shots = append(shots, officeShot{clip: scaledClip(b.X, b.Y+y, b.W, math.Min(sliceH, b.H-y), limit)})
			}
		case "xlsx":
			w, h := math.Min(b.W, limit), math.Min(b.H, limit)
			shots = append(shots, officeShot{clip: scaledClip(b.X, b.Y, w, h, limit), note: excelSheetNote(len(shots)+1, b)})
		default:
			shots = append(shots, officeShot{clip: scaledClip(b.X, b.Y, b.W, b.H, limit)})
		}
	}
	return shots, approximate
}

// scaledClip is the clip with the largest scale (at most 2, for sharp text)
// whose long edge stays within limit pixels.
func scaledClip(x, y, w, h, limit float64) page.Viewport {
	scale := math.Min(2, limit/math.Max(w, h))
	return page.Viewport{X: x, Y: y, Width: w, Height: h, Scale: scale}
}

// excelSheetNote is the ruling-Q5 line for one sheet picture.
func excelSheetNote(n int, b officePageBox) string {
	name := ""
	if b.Sheet != "" {
		name = " (" + clipRunesEllipsis(b.Sheet, 80) + ")"
	}
	if b.RowsShown > 0 && b.ColsShown > 0 {
		return fmt.Sprintf("sheet %d%s: first %d rows and %d columns shown; read_file has all cells", n, name, b.RowsShown, b.ColsShown)
	}
	return fmt.Sprintf("sheet %d%s: top-left area shown; read_file has all cells", n, name)
}

func clipRunesEllipsis(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// OfficePictureChromeOffline reports where Office page pictures would get
// their Chrome from, without launching, probing or downloading anything (the
// doctor check, #2054 stage 2): the operator's exec path, the package
// Chrome, or an earlier managed download. ok=false means none is on disk;
// the runtime then downloads one on first use, which needs internet access.
func OfficePictureChromeOffline(bc BrowserConfig) (where string, ok bool) {
	if bc.ExecPath != "" {
		info, err := os.Stat(bc.ExecPath)
		if err != nil || info.IsDir() {
			return "the configured tools.browser.exec_path " + bc.ExecPath + " is not a file", false
		}
		return "the configured tools.browser.exec_path " + bc.ExecPath, true
	}
	if root, status := packageChromeRootProbe(); status == ProbeUsable {
		if bin, _ := findPackageChrome(root); bin != "" {
			return "the packaged Chrome at " + bin, true
		}
	}
	if bc.TrustPathChrome && os.Getenv("OMNIPUS_BROWSER_FORCE_MANAGED") != "1" {
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
			if path, err := exec.LookPath(name); err == nil {
				return "the trusted Chrome on PATH at " + path, true
			}
		}
	}
	if platform, err := cftPlatform(); err == nil {
		if bin := findInstalledBinary(InstallRootForProfileDir(bc.ProfileDir), platform); bin != "" {
			return "the downloaded Chrome at " + bin, true
		}
	}
	return "no Chrome is installed", false
}
