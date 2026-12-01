// rest_library_office_pdf.go: GET /api/v1/library/{workspace_id}/office-pdf
// (epic #2034 landing 1, spec docs/internal/specs/office-library-pdf-route-spec.md
// §3-§4; contract operationId getLibraryOfficePdf).
//
// The route returns the PDF version of a .docx, .xlsx or .pptx in the
// workspace's Library so the SPA can draw it in LibraryPdfPreview's canvas.
// It is read-only: the converted bytes are derived data with no version
// token, so there is no ETag, no conditional GET, no Range and no write path.
// It needs only the Office (LibreOffice) component, never the PDF renderer:
// the browser draws the pages.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// The five office-PDF codes (spec §3.2; contracts ErrorResponse.code).
const (
	officePDFCodeNotSetUp    = "office_preview_not_set_up"
	officePDFCodeUnsupported = "office_preview_unsupported_type"
	officePDFCodeTooLarge    = "office_preview_too_large"
	officePDFCodeTimedOut    = "office_preview_timed_out"
	officePDFCodeFailed      = "office_preview_failed"
)

// The route's own fixed sentences. The not-set-up, timed-out and failed
// sentences come from preview.ConvertOffice (SafeMessage); the nil-service
// case answers preview.OfficeNotSetUpMessage.
const (
	officePDFMsgWrongType = "This file type can't be previewed as pages: only .docx, .xlsx and .pptx files can."
	// officePDFMsgContent is the Chief Architect's fixed sentence for a file
	// whose content is not what its extension claims (spec S-23).
	officePDFMsgContent  = "This file can't be previewed: it is not a readable .docx, .xlsx or .pptx. It may be password-protected or damaged."
	officePDFMsgTooLarge = "This file is larger than the 50 MB preview limit."
	officePDFMsgInternal = "internal server error"
)

// officePDFWriteSlack is the time the route allows for writing its answer
// (the PDF or an error envelope) after the conversion ends. The gateway
// server's WriteTimeout (30 s, pkg/channels/manager.go::SetupHTTPServer) is
// armed at header read and nothing else moves it for a GET, so without this
// per-request deadline a conversion past 30 s could never be delivered (same
// failure, and the same slack, as
// rest_reload_write_deadline.go::reloadWaitResponseSlack).
const officePDFWriteSlack = 30 * time.Second

// handleLibraryReadRoute serves the Library's two read-only GET routes that
// share one method rule: inline-disposition and office-pdf. HandleLibrary
// calls it for both so that function gains no branch per route (gocyclo
// budget, scripts/check-gocyclo-budget.sh).
func (a *restAPI) handleLibraryReadRoute(w http.ResponseWriter, r *http.Request, workspaceID, route string) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if route == "office-pdf" {
		a.handleLibraryOfficePDF(w, r, workspaceID)
		return
	}
	a.handleLibraryInlineDisposition(w, r, workspaceID)
}

// handleLibraryOfficePDF serves GET /library/{workspace_id}/office-pdf?path=.
// Order (spec §4.1): workspace (404), path (400), the shared Library source
// locator (download's 403/404/500 answers), extension (415), size (413),
// bounded read (413), content check (415), preview service (503), then the
// conversion under the 120 s call deadline, which also covers the wait for
// the single office slot (504).
func (a *restAPI) handleLibraryOfficePDF(w http.ResponseWriter, r *http.Request, workspaceID string) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !workspace.Exists(a.homePath, workspaceID) {
		jsonErr(w, http.StatusNotFound, "workspace not found")
		return
	}
	rawPath := r.URL.Query().Get("path")
	if rawPath == "" {
		jsonErr(w, http.StatusBadRequest, "path is required")
		return
	}
	rel, err := library.CleanRelPath(rawPath)
	if err != nil || rel == "" {
		jsonErr(w, http.StatusBadRequest, "invalid path")
		return
	}

	src, err := a.openLibrarySource(workspaceID, rel)
	if err != nil {
		writeOfficePDFSourceError(w, workspaceID, err)
		return
	}
	defer src.close()

	ext := strings.ToLower(filepath.Ext(rel))
	if !preview.IsOffice(ext) {
		jsonErrCode(w, http.StatusUnsupportedMediaType, officePDFMsgWrongType, officePDFCodeUnsupported)
		return
	}
	if src.info.Size() > preview.MaxInputBytes {
		jsonErrCode(w, http.StatusRequestEntityTooLarge, officePDFMsgTooLarge, officePDFCodeTooLarge)
		return
	}
	data, err := src.readBounded()
	if errors.Is(err, errLibrarySourceTooLarge) {
		jsonErrCode(w, http.StatusRequestEntityTooLarge, officePDFMsgTooLarge, officePDFCodeTooLarge)
		return
	}
	if err != nil {
		logsafeError("rest: library office-pdf: source read failed", "workspace_id", workspaceID, "error", err)
		jsonErr(w, http.StatusInternalServerError, officePDFMsgInternal)
		return
	}
	if problem := tools.OfficeContentProblem(ext, data); problem != "" {
		logsafeInfo("rest: library office-pdf: content does not match the extension", "workspace_id", workspaceID, "ext", ext, "check", problem)
		jsonErrCode(w, http.StatusUnsupportedMediaType, officePDFMsgContent, officePDFCodeUnsupported)
		return
	}

	svc := preview.Shared()
	if svc == nil {
		logsafeWarn("rest: library office-pdf: no preview service", "workspace_id", workspaceID)
		jsonErrCode(w, http.StatusServiceUnavailable, preview.OfficeNotSetUpMessage, officePDFCodeNotSetUp)
		return
	}
	// Move this request's write deadline past the conversion budget before
	// any conversion work, so the answer can still leave the server.
	rc := http.NewResponseController(w)
	if !extendOfficePDFWriteDeadline(rc, workspaceID, preview.CallTimeout+officePDFWriteSlack) {
		jsonErr(w, http.StatusInternalServerError, officePDFMsgInternal)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), time.Now().Add(preview.CallTimeout))
	defer cancel()
	res, err := svc.ConvertOffice(ctx, nil, data, ext)
	// The conversion may have used the whole budget: give the response
	// write its own fresh deadline. A failure here is logged; the answer is
	// still attempted, since the conversion has already happened.
	extendOfficePDFWriteDeadline(rc, workspaceID, officePDFWriteSlack)
	if err != nil {
		// Unreachable: ext passed preview.IsOffice above.
		logsafeError("rest: library office-pdf: conversion refused", "workspace_id", workspaceID, "error", err)
		jsonErr(w, http.StatusInternalServerError, officePDFMsgInternal)
		return
	}
	switch res.Outcome {
	case preview.ConvertOK:
		// The shared byte-header helper with forceAttachment (download's
		// posture: nosniff, RFC 6266 attachment under the source's name, no
		// inline policy); the type is then the fixed, declared PDF type of
		// the converted bytes (FR-002), never the source's. No ETag, and the
		// whole body is written: no Range or conditional GET (FR-003).
		applyLibraryByteHeaders(w, path.Base(rel), true)
		h := w.Header()
		h.Set(headerContentType, "application/pdf")
		h.Set("Content-Length", strconv.Itoa(len(res.PDF)))
		w.WriteHeader(http.StatusOK)
		if _, werr := w.Write(res.PDF); werr != nil {
			logsafeError("rest: library office-pdf: write response failed", "workspace_id", workspaceID, "error", werr)
		}
	case preview.ConvertCancelled:
		// The client went away: nobody is left to answer.
		logsafeInfo("rest: library office-pdf: request cancelled during conversion", "workspace_id", workspaceID, "detail", res.Detail)
	case preview.ConvertNotSetUp:
		logsafeWarn("rest: library office-pdf: office component unavailable", "workspace_id", workspaceID, "detail", res.Detail)
		writeOfficePDFConvertError(w, workspaceID, http.StatusServiceUnavailable, res.SafeMessage, officePDFCodeNotSetUp)
	case preview.ConvertTimedOut:
		logsafeWarn("rest: library office-pdf: conversion timed out", "workspace_id", workspaceID, "detail", res.Detail)
		writeOfficePDFConvertError(w, workspaceID, http.StatusGatewayTimeout, res.SafeMessage, officePDFCodeTimedOut)
	default:
		logsafeWarn("rest: library office-pdf: conversion failed", "workspace_id", workspaceID, "detail", res.Detail)
		writeOfficePDFConvertError(w, workspaceID, http.StatusUnprocessableEntity, res.SafeMessage, officePDFCodeFailed)
	}
}

// extendOfficePDFWriteDeadline sets this request's write deadline to now+d
// and reports whether the request may go on. A writer that cannot move its
// deadline (http.ErrNotSupported: a test recorder, or a wrapper without
// Unwrap) is logged as a warning and the request continues, as
// reloadWaitWriteDeadlineMiddleware does. Any other failure leaves the
// server's 30 s deadline in force, under which a long conversion could not
// be delivered: it is logged at error level and the caller must not start
// the conversion.
func extendOfficePDFWriteDeadline(rc *http.ResponseController, workspaceID string, d time.Duration) bool {
	err := rc.SetWriteDeadline(time.Now().Add(d))
	switch {
	case err == nil:
		return true
	case errors.Is(err, http.ErrNotSupported):
		logsafeWarn("rest: library office-pdf: write deadline cannot be extended on this writer", "workspace_id", workspaceID, "error", err)
		return true
	default:
		logsafeError("rest: library office-pdf: could not extend write deadline", "workspace_id", workspaceID, "error", err)
		return false
	}
}

// writeOfficePDFConvertError writes the error envelope for a conversion
// outcome like jsonErrCode, but logs a failed write at error level: this
// answer comes after a wait of up to the conversion budget, and a lost
// sentence must show in a production log (jsonErrCode logs at Debug).
func writeOfficePDFConvertError(w http.ResponseWriter, workspaceID string, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(gen.ErrorResponse{Error: msg, Code: &code}); err != nil {
		logsafeError("rest: library office-pdf: write error response failed", "workspace_id", workspaceID, "status", status, "code", code, "error", err)
	}
}

// writeOfficePDFSourceError answers a shared-locator failure the way the
// download route answers the same input (S-21): library errors through
// mapLibraryErr, a vanished workspace as 404, a policy/root failure as 500
// (already logged). A protected Library file is refused 403.
func writeOfficePDFSourceError(w http.ResponseWriter, workspaceID string, err error) {
	switch {
	case errors.Is(err, errLibrarySourceNoWorkspace):
		jsonErr(w, http.StatusNotFound, "workspace not found")
	case errors.Is(err, errLibrarySourceInternal):
		jsonErr(w, http.StatusInternalServerError, officePDFMsgInternal)
	case errors.Is(err, errLibrarySourceProtected):
		jsonErr(w, http.StatusForbidden, "this file is protected and cannot be previewed")
	default:
		mapLibraryErr(w, "office-pdf", workspaceID, err)
	}
}
