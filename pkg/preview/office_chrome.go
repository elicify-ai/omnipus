// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
)

// Office page pictures from the built-in Chrome (#2054).
//
// For .docx, .xlsx and .pptx, the built-in Chrome (ADR-052) opens the Office
// render host page — the same viewers the person sees in the Library — and
// takes one picture per page (Word), slide (PowerPoint) or sheet (Excel). The
// text comes from pkg/docextract, the pure-Go extractor read_file uses, so it
// is there with or without a browser (Chief Architect ruling Q1).
//
// A Chrome failure on one call is reported with its reason; there is no
// other picture path to fall back to (ruling Q2, stage 3).

// ReasonBrowserMissing is the contract value (MediaPreview.unavailable_reason
// browser_missing) for "no usable built-in Chrome on this machine".
const ReasonBrowserMissing = "browser_missing"

// ReasonPlatformUnsupported is the contract value
// (MediaPreview.unavailable_reason platform_unsupported) for "Office page
// pictures are not drawn on this operating system in this version" (Windows,
// #2054 Windows C). The model still receives the text.
const ReasonPlatformUnsupported = "platform_unsupported"

// OfficeRenderRequest is one Office render.
type OfficeRenderRequest struct {
	// Name is the file's base name, Ext ".docx", ".xlsx" or ".pptx".
	Name string
	Ext  string
	// Data is the authorized, already checked file content.
	Data []byte
	// MaxLongEdge bounds every picture's longest side in pixels (today's
	// pdfium limit, ruling Q4).
	MaxLongEdge int
	// Select is called once the page count is known and returns the 1-based
	// inclusive range to picture, or a document failure (a range past the
	// end). The renderer pictures only that range.
	Select func(pageCount int) (first, last int, err error)
	// WriteRoots reads the write authorities in force now (AD-4). The
	// renderer calls it before every Chrome start, the version probe
	// included, and passes the result to CheckProgramStart, so an authority
	// that appears during the call is seen by the next start (#2054 AD-4
	// shape 1).
	WriteRoots func() []component.WriteRoot
}

// OfficeRenderResult is a finished Office render.
type OfficeRenderResult struct {
	// PageCount is the number of pages (Word, after slicing), slides or
	// sheets.
	PageCount int
	// Pages are the pictures of the selected range, in order.
	Pages []Page
	// Approximate is set when a Word page had no stored break and was cut
	// into fixed-height slices at page proportions (ruling Q6).
	Approximate bool
	// Notes are extra lines for the model, in page order (the Excel "first
	// N rows and M columns shown" line, ruling Q5): none, or one per picture.
	Notes []string
	// NoCache is set when the pictures show values of this moment (an Excel
	// workbook that calculated NOW, TODAY, RAND or RANDBETWEEN, or whose time
	// budget stopped early): they are never kept in the page cache (AD-9).
	NoCache bool
}

// OfficeRenderer draws Office files in the built-in Chrome. The gateway
// installs the browser package's implementation (SetOfficeRenderer).
type OfficeRenderer interface {
	RenderOffice(ctx context.Context, req OfficeRenderRequest) (*OfficeRenderResult, error)
}

// BrowserMissingError is returned by an OfficeRenderer when no usable Chrome
// could be resolved on this machine. Detail is the resolver's reason.
type BrowserMissingError struct{ Detail string }

func (e *BrowserMissingError) Error() string {
	if e.Detail == "" {
		return "no browser"
	}
	return "no browser (" + e.Detail + ")"
}

// PlatformUnsupportedError is returned by an OfficeRenderer that never draws
// pages on this operating system (the Windows stand-in, #2054 Windows C).
// Detail is the plain sentence shown with the text. It unwraps to a
// *BrowserMissingError with the same Detail (no built-in browser can be used
// on this operating system), so a caller that only knows BrowserMissingError
// still treats the preview as text only; previewOfficeChrome checks this
// type first so the reason is platform_unsupported, not browser_missing.
type PlatformUnsupportedError struct{ Detail string }

func (e *PlatformUnsupportedError) Error() string {
	if e.Detail == "" {
		return "Office page pictures are not available on this operating system"
	}
	return e.Detail
}

func (e *PlatformUnsupportedError) Unwrap() error {
	return &BrowserMissingError{Detail: e.Detail}
}

// officeRendererHolder wraps the interface so atomic.Pointer can hold it,
// together with the generation it was installed as.
type officeRendererHolder struct {
	r   OfficeRenderer
	gen uint64
}

var (
	officeRenderer atomic.Pointer[officeRendererHolder]
	// officeRendererGen goes up at every SetOfficeRenderer call. It is the
	// renderer part of the page-cache key on the Chrome path (AD-9, #2054
	// ruling D2/D3): the render page is embedded in the binary and the cache
	// lives only in memory, so pictures are reused only while the same
	// installed renderer draws them.
	officeRendererGen atomic.Uint64
)

// SetOfficeRenderer installs the gateway's Office renderer (nil uninstalls).
func SetOfficeRenderer(r OfficeRenderer) {
	gen := officeRendererGen.Add(1)
	if r == nil {
		officeRenderer.Store(nil)
		return
	}
	officeRenderer.Store(&officeRendererHolder{r: r, gen: gen})
}

func currentOfficeRenderer() OfficeRenderer {
	r, _ := currentOfficeRendererID()
	return r
}

// currentOfficeRendererID returns the installed renderer and its cache
// identity, read together so a concurrent SetOfficeRenderer cannot pair one
// renderer with another's identity.
func currentOfficeRendererID() (OfficeRenderer, string) {
	if h := officeRenderer.Load(); h != nil {
		return h.r, fmt.Sprintf("office-renderer#%d", h.gen)
	}
	return nil, ""
}

// noRendererDetail is the browser_missing detail when this process has no
// Office renderer installed at all (a lite build, or a preview call outside
// a gateway).
const noRendererDetail = "this process has no built-in browser for Office page pictures"

// previewOfficeChrome fills res for an Office file through the built-in
// Chrome. The admission's Office slot keeps it to one Office render at a
// time (ruling Q8). Errors are MV-1 failures, as Preview's. sum is the
// SHA-256 of the Office file: with the renderer's identity it keys the page
// cache (AD-9), checked before Chrome is started.
func (s *Service) previewOfficeChrome(ctx context.Context, req Request, res *Result, sum [32]byte) (*Result, error) {
	res.OfficeText, res.Ext = true, req.Ext
	officeText(req, res)

	renderer, rendererID := currentOfficeRendererID()
	key := func(page int) cacheKey {
		return cacheKey{source: sum, page: page, settings: fmt.Sprintf("chrome%s/%d", req.Ext, MaxLongEdge), renderer: rendererID}
	}
	if renderer != nil && s.officeFromCache(req, res, key) {
		res.Validity = "rendered"
		res.MemoryUnenforced = s.memoryUnenforced
		return res, nil
	}
	var out *OfficeRenderResult
	err := error(&BrowserMissingError{Detail: noRendererDetail})
	if renderer != nil {
		out, err = renderer.RenderOffice(ctx, OfficeRenderRequest{
			Name:        req.Name,
			Ext:         req.Ext,
			Data:        req.Data,
			MaxLongEdge: MaxLongEdge,
			Select: func(pageCount int) (int, int, error) {
				if clampErr := clamp(res, pageCount, req); clampErr != nil {
					return 0, 0, clampErr
				}
				return res.First, res.Last, nil
			},
			WriteRoots: func() []component.WriteRoot { return s.writeRoots(req.CallerWriteRoots) },
		})
	}
	if err == nil && (out == nil || len(out.Pages) != res.Last-res.First+1 || res.PageCount != out.PageCount) {
		err = fmt.Errorf("the browser returned %d pictures for pages %d–%d", pagesLen(out), res.First, res.Last)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, stopFailure(ctx)
		}
		var f *failure
		if errors.As(err, &f) && f.Kind == failDocument {
			return nil, f
		}
		var missing *BrowserMissingError
		var unsupported *PlatformUnsupportedError
		if errors.As(err, &unsupported) {
			res.RenderReason, res.RenderDetail = ReasonPlatformUnsupported, unsupported.Error()
		} else if errors.As(err, &missing) {
			res.RenderReason, res.RenderDetail = ReasonBrowserMissing, missing.Error()
		} else {
			logger.WarnCF("preview", "Office page pictures failed",
				map[string]any{"name": req.Name, "error": err.Error()})
			res.RenderReason, res.RenderDetail = ReasonRendererFailed, "Office page pictures failed: "+err.Error()
		}
		if res.PageCount == 0 {
			// No page count without pictures: the record still needs a valid
			// range, and the result text says the pages were not counted.
			res.PageCount, res.First, res.Last, res.PagesUncounted = 1, 1, 1, true
		}
		res.Pages = nil
		res.Validity = "structural"
		res.MemoryUnenforced = s.memoryUnenforced
		return res, nil
	}
	res.Pages = out.Pages
	res.Approximate = out.Approximate
	res.Notes = out.Notes
	res.Validity = "rendered"
	res.MemoryUnenforced = s.memoryUnenforced
	if !out.NoCache {
		s.officeToCache(req, res, key)
	}
	return res, nil
}

// officeFromCache fills res from the page cache when every page of the
// request is there, and reports whether it did. The page count comes from
// the cached first page, so the range is clamped exactly as a render would.
func (s *Service) officeFromCache(req Request, res *Result, key func(int) cacheKey) bool {
	first := req.First
	if req.Default {
		first = 1
	}
	_, facts, ok := s.cache.getOffice(key(first))
	if !ok {
		return false
	}
	probe := *res
	if clamp(&probe, facts.pageCount, req) != nil {
		return false
	}
	pages := make([]Page, 0, probe.Last-probe.First+1)
	var notes []string
	approximate := false
	for p := probe.First; p <= probe.Last; p++ {
		pg, f, ok := s.cache.getOffice(key(p))
		if !ok || f.pageCount != facts.pageCount {
			return false
		}
		pages = append(pages, pg)
		if f.note != "" {
			notes = append(notes, f.note)
		}
		approximate = approximate || f.approximate
	}
	*res = probe
	res.Pages, res.Notes, res.Approximate = pages, notes, approximate
	return true
}

// officeToCache keeps a successful render's pages, each with the document
// facts a cache hit must give back. A render whose pages or notes do not
// line up with the range is served but not kept, because a later hit could
// not return the same result; the log says why.
func (s *Service) officeToCache(req Request, res *Result, key func(int) cacheKey) {
	notesPerPage := len(res.Notes) == len(res.Pages)
	if len(res.Notes) != 0 && !notesPerPage {
		logger.WarnCF("preview", "Office page pictures not cached: the browser returned notes that do not match its pictures",
			map[string]any{"name": req.Name, "pictures": len(res.Pages), "notes": len(res.Notes)})
		return
	}
	for i, pg := range res.Pages {
		if pg.Number != res.First+i {
			logger.WarnCF("preview", "Office page pictures not cached: the browser numbered a picture out of order",
				map[string]any{"name": req.Name, "want_page": res.First + i, "got_page": pg.Number})
			return
		}
	}
	for i, pg := range res.Pages {
		facts := officePageFacts{pageCount: res.PageCount, approximate: res.Approximate}
		if notesPerPage {
			facts.note = res.Notes[i]
		}
		s.cache.putOffice(key(pg.Number), pg, facts)
	}
}

func pagesLen(out *OfficeRenderResult) int {
	if out == nil {
		return 0
	}
	return len(out.Pages)
}

// officeText extracts the document text with read_file's extractor, capped
// at the call's 4 MiB text budget (AD-15).
func officeText(req Request, res *Result) {
	text, ok, reason := docextract.ExtractBytes(req.Data, "", req.Name)
	if !ok {
		res.TextProblem = reason
		return
	}
	if len(text) > protocol.MaxTextTotalBytes {
		text = protocol.TruncateUTF8(text, protocol.MaxTextTotalBytes)
		res.TextTruncated = true
	}
	res.DocText = text
}
