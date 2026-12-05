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
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
)

// Office page pictures from the built-in Chrome (#2054 stage 2).
//
// For .docx, .xlsx and .pptx, preview_document no longer converts the file
// with LibreOffice: the built-in Chrome (ADR-052) opens the Office render
// host page — the same viewers the person sees in the Library — and takes
// one picture per page (Word), slide (PowerPoint) or sheet (Excel). The text
// comes from pkg/docextract, the pure-Go extractor read_file uses, so it is
// there with or without a browser (Chief Architect ruling Q1).
//
// A Chrome failure on one call is reported with its reason; there is no
// per-call LibreOffice fallback (ruling Q2). LibreOffice stays only as the
// per-format rollback switch below until stage 3.

// officeChromeFormats is the per-format rollback switch (ruling Q2, design
// §1): a format set to false goes back to today's LibreOffice → PDF →
// pdfium path for every call. It is a plain code switch on purpose — a
// format that fails a gate is switched back by a one-line change and a
// release, never by a setting an agent or a file could flip.
var officeChromeFormats = map[string]bool{
	".docx": true,
	".xlsx": true,
	".pptx": true,
}

// OfficeUsesChrome reports whether ext's page pictures come from the
// built-in Chrome (true) or from the LibreOffice rollback path (false).
func OfficeUsesChrome(ext string) bool { return IsOffice(ext) && officeChromeFormats[ext] }

// ReasonBrowserMissing is the contract value (MediaPreview.unavailable_reason
// browser_missing) for "no usable built-in Chrome on this machine".
const ReasonBrowserMissing = "browser_missing"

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
	// N rows and M columns shown" line, ruling Q5).
	Notes []string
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

// officeRendererHolder wraps the interface so atomic.Pointer can hold it.
type officeRendererHolder struct{ r OfficeRenderer }

var officeRenderer atomic.Pointer[officeRendererHolder]

// SetOfficeRenderer installs the gateway's Office renderer (nil uninstalls).
func SetOfficeRenderer(r OfficeRenderer) {
	if r == nil {
		officeRenderer.Store(nil)
		return
	}
	officeRenderer.Store(&officeRendererHolder{r: r})
}

func currentOfficeRenderer() OfficeRenderer {
	if h := officeRenderer.Load(); h != nil {
		return h.r
	}
	return nil
}

// noRendererDetail is the browser_missing detail when this process has no
// Office renderer installed at all (a lite build, or a preview call outside
// a gateway).
const noRendererDetail = "this process has no built-in browser for Office page pictures"

// previewOfficeChrome fills res for an Office file through the built-in
// Chrome. The admission's Office slot keeps it to one Office render at a
// time (ruling Q8). Errors are MV-1 failures, as Preview's.
func (s *Service) previewOfficeChrome(ctx context.Context, req Request, res *Result) (*Result, error) {
	res.OfficeText, res.Ext = true, req.Ext
	officeText(req, res)

	renderer := currentOfficeRenderer()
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
		if errors.As(err, &missing) {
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
	return res, nil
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
