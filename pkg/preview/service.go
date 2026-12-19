// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package preview runs office preview's out-of-process document programs for
// the preview_document tool (docs/internal/specs/office-preview-spec.md):
// admission (AD-6), the PDF renderer with its extract-text fallback (AD-2,
// AD-15), Office page pictures from the built-in Chrome (office_chrome.go,
// #2054), the rendered-page cache (AD-9), per-call scratch with owner records
// and startup recovery (AD-8), and component trust (AD-4,
// pkg/preview/component).
//
// Nothing here is loaded into the gateway: pdfium and the PDF text extractor
// always run as separate, resource-limited, sandboxed child processes started
// through run-limited (pkg/preview/launcher).
package preview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/preview/extracttext"
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
)

// Admission budgets (AD-6).
const (
	maxRendererRuns = 2
	// maxOfficeRenders keeps Office page pictures to one built-in Chrome
	// render at a time per gateway (#2054).
	maxOfficeRenders = 1
	// DefaultPages is the default batch size (AD-1).
	DefaultPages = 10
	// MaxLongEdge is the longest page side in pixels (AD-2).
	MaxLongEdge = protocol.MaxLongEdgePx
	// MaxInputBytes is the preview input limit (AD-5).
	MaxInputBytes = protocol.MaxInputPDF
	// CallTimeout is the whole-call budget including queue wait (AD-6).
	CallTimeout = 120 * time.Second
)

// Rendering outcome reasons (contract enum MediaFrame.preview.unavailable_reason).
const (
	ReasonRendererMissing = "renderer_missing"
	ReasonRendererDamaged = "renderer_damaged"
	ReasonRendererFailed  = "renderer_failed"
)

// Config wires a Service.
type Config struct {
	// Home is $OMNIPUS_HOME.
	Home string
	// Self is the running omnipus executable (it hosts run-limited and
	// extract-text).
	Self string
	// Resolver finds the components.
	Resolver *component.Resolver
	// WriteRoots returns every agent write root known from configuration
	// (writer exclusion, AD-4). Nil means none known.
	WriteRoots func() []component.WriteRoot
}

// Service is safe for concurrent use.
type Service struct {
	cfg          Config
	rendererRuns chan struct{}
	officeRuns   chan struct{}
	cache        *pageCache
	gatewayPID   int
	gatewayStart string

	// memoryUnenforced is the §3.1 D1.4 reason, "" when the memory limit is
	// enforced (computed once at New).
	memoryUnenforced string
}

// New builds a Service. It does not touch any component yet.
func New(cfg Config) (*Service, error) {
	if cfg.Home == "" || cfg.Self == "" || cfg.Resolver == nil {
		return nil, errors.New("preview: home, executable and resolver are required")
	}
	start, err := processStart(os.Getpid())
	if err != nil {
		return nil, fmt.Errorf("preview: identify gateway: %w", err)
	}
	unenforced, note := HostMemoryLimitUnenforced()
	if note != "" {
		logger.InfoCF("preview", "document preview memory limit check: "+note, nil)
	}
	if unenforced != "" {
		logger.WarnCF("preview", "document preview: memory limit not enforced: "+unenforced, nil)
	}
	return &Service{
		cfg:              cfg,
		rendererRuns:     make(chan struct{}, maxRendererRuns),
		officeRuns:       make(chan struct{}, maxOfficeRenders),
		cache:            newPageCache(pageCacheBytes),
		gatewayPID:       os.Getpid(),
		gatewayStart:     start,
		memoryUnenforced: unenforced,
	}, nil
}

// Recover runs startup recovery over the scratch folders (AD-8).
func (s *Service) Recover() RecoveryReport {
	return Recover(s.cfg.Home, s.gatewayPID, s.gatewayStart)
}

// Admission is a held renderer slot (and the Office render slot for Office
// input).
type Admission struct {
	once    sync.Once
	release func()
}

// Release returns the slots. Safe to call more than once.
func (a *Admission) Release() {
	if a == nil {
		return
	}
	a.once.Do(a.release)
}

// Admit takes the call's slots before the source is read or copied (AD-6,
// T-39). It waits until ctx ends ("stopped" / "timed out after 120 s").
func (s *Service) Admit(ctx context.Context, office bool) (*Admission, error) {
	var held []chan struct{}
	release := func() {
		for _, ch := range held {
			<-ch
		}
	}
	take := func(ch chan struct{}) error {
		select {
		case ch <- struct{}{}:
			held = append(held, ch)
			return nil
		case <-ctx.Done():
			release()
			return stopFailure(ctx)
		}
	}
	if office {
		if err := take(s.officeRuns); err != nil {
			return nil, err
		}
	}
	if err := take(s.rendererRuns); err != nil {
		return nil, err
	}
	return &Admission{release: release}, nil
}

// Request is one preview.
type Request struct {
	// Name is the source's file name (for the person and the model).
	Name string
	// Ext is ".pdf", ".docx", ".xlsx" or ".pptx" (already validated).
	Ext string
	// Data is the authorized source content (≤ MaxInputBytes).
	Data []byte
	// First/Last is the requested range; Default marks "pages omitted".
	First, Last int
	Default     bool
	// CallerWriteRoots are the calling turn's write roots (per-call writer
	// exclusion, AD-4).
	CallerWriteRoots []component.WriteRoot
}

// Page is a rendered page.
type Page struct {
	Number int
	Width  int
	Height int
	PNG    []byte
}

// Result is a successful preview. Rendering may still be unavailable
// (AD-15): Pages is then empty and RenderReason says why.
type Result struct {
	// SourceVersion is the first 12 hex of the source's SHA-256.
	SourceVersion string
	// PDF is the PDF the model may receive natively (the source; nil for
	// Office input).
	PDF       []byte
	PageCount int
	First     int
	Last      int
	// Clamped is set when the requested range was cut to the document.
	Clamped bool
	// RequestedFirst/RequestedLast echo the request (for the clamp note).
	RequestedFirst, RequestedLast int
	Pages                         []Page
	// Text is the extracted text of First..Last (≤ 4 MiB).
	Text []protocol.TextPage
	// TextTruncated reports that a text limit cut the text: one page's frame
	// limit (about 1 MiB) or the 4 MiB budget of the call (protocol.TextCut).
	TextTruncated bool
	// TextProblem is why no text could be extracted at all (Text is then
	// nil); "" otherwise. A single page that failed is named in Text instead.
	TextProblem string
	// RenderReason is "" when pages were rendered, else a Reason* value;
	// RenderDetail is the human reason.
	RenderReason string
	RenderDetail string
	// Validity is "rendered", "structural" (Office without pictures) or
	// "not checked" (PDF without a renderer).
	Validity string
	// Unconfined is the "converted without sandbox" reason, if any (the
	// disclosure text pkg/tools prints).
	Unconfined string
	// MemoryUnenforced is the "memory limit not enforced" reason, if any
	// (spec §3.1 D1.4).
	MemoryUnenforced string
	// RendererBuild identifies the renderer for the cache key, if used.
	RendererBuild string

	// OfficeText marks an Office result drawn by the built-in Chrome (or
	// refused by it): PDF is nil, the text is DocText, not Text.
	OfficeText bool
	// Ext is the source's extension (set on the Office path).
	Ext string
	// DocText is the whole document's text from pkg/docextract (read_file's
	// extractor), capped at the 4 MiB text budget.
	DocText string
	// PagesUncounted reports that no page count could be taken (no
	// pictures): PageCount/First/Last then hold 1 only for the record.
	PagesUncounted bool
	// Approximate reports Word pages cut at page proportions (no stored
	// page breaks).
	Approximate bool
	// Notes are extra model lines from the Office render (Excel sheet area).
	Notes []string
}

// IsOffice reports whether ext is an Office file (.docx, .xlsx, .pptx). Its
// pictures come from the built-in Chrome (previewOfficeChrome).
func IsOffice(ext string) bool { return ext == ".docx" || ext == ".xlsx" || ext == ".pptx" }

// Preview runs one preview under adm. Errors are MV-1 failures whose
// Error() is the text after "preview_document: ".
func (s *Service) Preview(ctx context.Context, adm *Admission, req Request) (*Result, error) {
	if adm == nil {
		return nil, errors.New("preview: admission required")
	}
	sum := sha256.Sum256(req.Data)
	res := &Result{SourceVersion: hex.EncodeToString(sum[:])[:12], RequestedFirst: req.First, RequestedLast: req.Last}
	if IsOffice(req.Ext) {
		// No child program and no scratch folder: the built-in Chrome draws
		// the pictures, pkg/docextract gives the text (#2054 stage 2).
		return s.previewOfficeChrome(ctx, req, res, sum)
	}
	c, err := newCall(s.cfg.Home, s.gatewayPID, s.gatewayStart)
	if err != nil {
		return nil, programFailure("preview scratch unavailable")
	}
	defer c.finish()

	// The rendered-page cache is keyed by the SHA-256 of the PDF rendered,
	// which is the source itself (AD-9).
	pdf := req.Data
	const maxInput = int64(protocol.MaxInputPDF)
	res.PDF = pdf

	renderer, rendererReason, rendererDetail := s.rendererComponent(req.CallerWriteRoots)
	extract := protocolProgram{self: s.cfg.Self, target: s.cfg.Self, args: []string{extracttext.ModeArg},
		confine: confinement{readExec: []string{filepath.Dir(s.cfg.Self)}}, call: c, maxInput: maxInput}
	var render *protocolProgram
	if renderer != nil {
		render = &protocolProgram{self: s.cfg.Self, target: renderer.Executable, observe: testHookRendererStart,
			// run-limited (the omnipus executable) runs first and becomes the
			// renderer by execve: both folders need read + execute.
			confine: confinement{readExec: []string{renderer.Root, filepath.Dir(s.cfg.Self)}}, call: c, maxInput: maxInput}
		res.RendererBuild = renderer.Manifest.BuildID + "/p" + fmt.Sprint(renderer.Manifest.ProtocolVersion)
	}

	// info: page count (and encryption) before any page work (AD-5 step 2).
	meta, infoErr := s.info(ctx, render, extract, pdf)
	if infoErr != nil {
		var f *failure
		if render != nil && errors.As(infoErr, &f) && f.Kind == failProgram {
			// The renderer failed; fall back to extract-text (AD-15).
			render = nil
			rendererReason, rendererDetail = ReasonRendererFailed, f.Message
			meta, infoErr = s.info(ctx, nil, extract, pdf)
		}
		if infoErr != nil {
			return nil, infoErr
		}
	}
	if err := clamp(res, meta.PageCount, req); err != nil {
		return nil, err
	}
	if render != nil {
		if renderErr := s.renderPages(ctx, render, pdf, sum, res); renderErr != nil {
			var f *failure
			if errors.As(renderErr, &f) && f.Kind == failStopped {
				return nil, renderErr
			}
			if errors.As(renderErr, &f) && f.Kind == failDocument {
				return nil, renderErr
			}
			render = nil
			res.Pages = nil
			rendererReason, rendererDetail = ReasonRendererFailed, renderErr.Error()
		}
	}
	if render != nil {
		res.Validity = "rendered"
	} else {
		res.RenderReason, res.RenderDetail = rendererReason, rendererDetail
		res.Validity = "not checked"
	}
	textProg := extract
	if render != nil {
		textProg = *render
	}
	text, textErr := s.text(ctx, textProg, pdf, res.First, res.Last)
	if textErr != nil && render != nil {
		text, textErr = s.text(ctx, extract, pdf, res.First, res.Last)
	}
	if f := (*failure)(nil); errors.As(textErr, &f) && f.Kind == failText {
		// One page's text could not be extracted: extract page by page so
		// the other pages keep their text and the failed page is named, not
		// delivered as a blank page (AD-15, SF-02).
		text, textErr = s.textByPage(ctx, extract, pdf, res.First, res.Last)
	}
	if textErr != nil {
		var f *failure
		if errors.As(textErr, &f) && f.Kind == failStopped {
			return nil, textErr
		}
		// Text is a fallback form; its failure does not undo a render, but
		// the cause is kept for the model and the log (SF-02).
		logger.WarnCF("preview", "document text extraction failed",
			map[string]any{"name": req.Name, "first_page": res.First, "last_page": res.Last, "error": textErr.Error()})
		res.Text = nil
		res.TextProblem = textErr.Error()
	} else {
		res.Text = text
		res.TextTruncated = protocol.TextCut(text)
	}
	res.Unconfined = c.unconfinedReason()
	res.MemoryUnenforced = s.memoryUnenforced
	return res, nil
}

func (s *Service) info(ctx context.Context, render *protocolProgram, extract protocolProgram, pdf []byte) (protocol.Meta, error) {
	prog := extract
	if render != nil {
		prog = *render
	}
	resp, _, err := prog.run(ctx, protocol.Request{Op: protocol.OpInfo}, pdf, nil)
	if err != nil {
		return protocol.Meta{}, err
	}
	if resp.Meta.Encrypted {
		return protocol.Meta{}, docFailure("password-protected documents cannot be previewed")
	}
	if resp.Meta.PageCount < 1 {
		return protocol.Meta{}, docFailure("the PDF could not be opened (damaged or unsupported)")
	}
	return resp.Meta, nil
}

// clamp applies AD-5 step 2 to the requested range.
func clamp(res *Result, pageCount int, req Request) error {
	res.PageCount = pageCount
	if req.Default {
		res.First, res.Last = 1, min(DefaultPages, pageCount)
		return nil
	}
	if req.First > pageCount {
		return docFailure(fmt.Sprintf("the document has %d pages", pageCount))
	}
	res.First, res.Last = req.First, req.Last
	if req.Last > pageCount {
		res.Last = pageCount
		res.Clamped = true
	}
	return nil
}

func (s *Service) renderPages(ctx context.Context, render *protocolProgram, pdf []byte, sum [32]byte, res *Result) error {
	key := func(page int) cacheKey {
		return cacheKey{source: sum, page: page, settings: fmt.Sprintf("2x/%d/forms", MaxLongEdge), renderer: res.RendererBuild}
	}
	missing := false
	cached := make(map[int]Page, res.Last-res.First+1)
	for p := res.First; p <= res.Last; p++ {
		if pg, ok := s.cache.get(key(p)); ok {
			cached[p] = pg
		} else {
			missing = true
		}
	}
	if missing {
		req := protocol.Request{Op: protocol.OpRender, FirstPage: uint32(res.First), LastPage: uint32(res.Last),
			MaxLongEdge: MaxLongEdge, Flags: protocol.FlagRenderForms}
		_, _, err := render.run(ctx, req, pdf, func(p protocol.Page) error {
			pg := Page{Number: int(p.Number), Width: int(p.Width), Height: int(p.Height), PNG: append([]byte(nil), p.PNG...)}
			cached[pg.Number] = pg
			s.cache.put(key(pg.Number), pg)
			return nil
		})
		if err != nil {
			return err
		}
	}
	for p := res.First; p <= res.Last; p++ {
		if pg, ok := cached[p]; ok {
			res.Pages = append(res.Pages, pg)
		}
	}
	if len(res.Pages) != res.Last-res.First+1 {
		return programFailure("PDF renderer failed (pages missing)")
	}
	return nil
}

func (s *Service) text(ctx context.Context, prog protocolProgram, pdf []byte, first, last int) ([]protocol.TextPage, error) {
	firstPage, lastPage, err := protocolPageRange(first, last)
	if err != nil {
		return nil, err
	}
	req := protocol.Request{Op: protocol.OpText, FirstPage: firstPage, LastPage: lastPage}
	resp, _, err := prog.run(ctx, req, pdf, nil)
	if err != nil {
		return nil, err
	}
	return resp.Text, nil
}

// protocolPageRange converts a 1-based page range to the protocol's uint32
// fields. The tools already limit page numbers (preview_document accepts at
// most 9999), so a number outside int32 is a caller bug: it is refused as a
// program failure, never wrapped into a different page.
func protocolPageRange(first, last int) (uint32, uint32, error) {
	if first < 1 || first > math.MaxInt32 || last < first || last > math.MaxInt32 {
		return 0, 0, programFailure(fmt.Sprintf("PDF renderer failed (page range %d-%d out of range)", first, last))
	}
	return uint32(first), uint32(last), nil
}

// textByPage extracts first..last one page per run after a page's text
// failed: a page that fails again is kept as a "[text extraction failed on
// page n: …]" entry; any other failure (Stop, a crash, a limit) ends it. The
// 4 MiB whole-call budget still applies across the runs.
func (s *Service) textByPage(ctx context.Context, prog protocolProgram, pdf []byte, first, last int) ([]protocol.TextPage, error) {
	var out []protocol.TextPage
	total := 0
	for p := first; p <= last && total < protocol.MaxTextTotalBytes; p++ {
		number, _, err := protocolPageRange(p, p)
		if err != nil {
			return nil, err
		}
		pages, err := s.text(ctx, prog, pdf, p, p)
		var f *failure
		switch {
		case err == nil:
		case errors.As(err, &f) && f.Kind == failText:
			pages = []protocol.TextPage{{Number: number, Text: "[" + f.Message + "]"}}
		default:
			return nil, err
		}
		for _, page := range pages {
			if room := protocol.MaxTextTotalBytes - total; len(page.Text) > room {
				page.Text = protocol.TruncateUTF8(page.Text, room)
			}
			total += len(page.Text)
			out = append(out, page)
		}
	}
	return out, nil
}

func (s *Service) writeRoots(caller []component.WriteRoot) []component.WriteRoot {
	var roots []component.WriteRoot
	if s.cfg.WriteRoots != nil {
		roots = append(roots, s.cfg.WriteRoots()...)
	}
	return append(roots, caller...)
}

// rendererComponent resolves and re-hashes the renderer before every launch
// (AD-4). A nil component comes with the unavailable reason.
func (s *Service) rendererComponent(caller []component.WriteRoot) (*component.Component, string, string) {
	comp, problem := s.cfg.Resolver.Resolve(component.KindPDFRenderer)
	if problem != nil {
		switch problem.Status {
		case component.StatusMissing:
			return nil, ReasonRendererMissing, "PDF renderer not installed"
		case component.StatusAfterStart:
			return nil, ReasonRendererDamaged, rendererAfterStartText
		case component.StatusUnsafe:
			return nil, ReasonRendererDamaged, fmt.Sprintf("PDF renderer is in a folder an agent can write (%s); disabled until that access is removed", problem.Reason)
		case component.StatusOutsideOwn:
			return nil, ReasonRendererDamaged, fmt.Sprintf(rendererOutsideOwnText, problem.Root, problem.Own, problem.Own)
		}
		if refusedUnderStartupRecord(problem) {
			return nil, ReasonRendererDamaged, fmt.Sprintf(rendererAccessRefusedText, problem.Reason)
		}
		return nil, ReasonRendererDamaged, "PDF renderer damaged (" + problem.Reason + ")"
	}
	if f := programStartFailure("PDF renderer", comp.Root, s.writeRoots(caller)); f != nil {
		// The call falls back to extract-text; the detail keeps its old
		// wording, without the full stop.
		return nil, ReasonRendererDamaged, strings.TrimSuffix(f.Message, ".")
	}
	return comp, "", ""
}

// The BR-2.5 text (office-preview spec §3.8, MV-1): a renderer installed,
// registered or replaced after a confined Linux start is not used until
// Omnipus is stopped and started.
const rendererAfterStartText = "PDF renderer was installed or registered after Omnipus started; stop and start Omnipus (for example with your service manager) to use it; the in-app restart is not enough in the confined sandbox"

// The OF-4 text (office-preview spec §3.9): on Linux a registration outside
// Omnipus's own folder is not used. Verbs: the recorded root, then the own
// folder twice.
const rendererOutsideOwnText = `PDF renderer is disabled: the registered folder %s is outside Omnipus's own folder (%s); on Linux, Omnipus uses only preview programs inside it. Remove the registration with "omnipus pdf-renderer unregister", or put the renderer in a folder inside %s and register that folder`

// The RS-1 text (office-preview spec §3.9): under an active startup record a
// refused read may be the restriction an in-app restart inherited. The verb
// is today's damaged reason.
const rendererAccessRefusedText = "PDF renderer cannot read its program files (%s); if Omnipus was restarted from inside the app after it was installed or registered, stop and start Omnipus (for example with your service manager); otherwise reinstall or re-register it"

// refusedUnderStartupRecord reports whether p is a refused access while the
// gateway's startup record is active (RS-1). Without a record a refused
// read is an ordinary file-permission problem and keeps the damaged text.
func refusedUnderStartupRecord(p *component.ComponentError) bool {
	return p.Status == component.StatusDamaged && p.AccessRefused && component.StartupGrantsActive()
}

// Status describes the PDF renderer component for doctor and the tool.
type Status struct {
	Renderer string
}

// ComponentStatus reports the renderer component without launching anything.
func (s *Service) ComponentStatus() Status {
	var st Status
	if _, reason, detail := s.rendererComponent(nil); reason == "" {
		st.Renderer = "ready"
	} else {
		st.Renderer = detail
	}
	return st
}
