// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// ADR-067 stage 1 — ONE policy on EVERY route that serves Library-resolved
// bytes (FR-008, FR-008b, FR-008c, FR-015, FR-015a).
//
// WHY THIS FILE EXISTS, and it is not the preview feature. Round 4 of the spec
// review found a LIVE exposure that predates ADR-067 entirely:
//
//	/api/v1/media/workspace/{workspace}/{id} was registered withOptionalAuth,
//	resolved a workspace-library entry, and served it with
//	"Content-Disposition: inline" through http.ServeFile carrying NO policy at
//	all. (The route has required login since issue #716.) pkg/library/entries.go maps .html -> text/html and .svg ->
//	image/svg+xml. So an HTML file in a workspace media library was served
//	inline, as a real document, ON THE GATEWAY ORIGIN — same-origin with the
//	session cookie and the whole authenticated API.
//
// The second half of the same defect is the type: http.ServeFile and
// http.ServeContent, called with no Content-Type set, ask the HOST operating
// system's MIME registry and then SNIFF the first 512 bytes. FR-015 forbids
// both, and FR-015b explains why the registry half is worse than it looks —
// the same binary answers differently on different machines, so the test
// written on a developer Mac passes while the shipped container is broken.
//
// THE RULE. Every response in pkg/gateway that carries file bytes out of a
// workspace goes through applyLibraryByteHeaders, and therefore carries:
//
//	Content-Type            from libraryExtContentTypes (library_mime.go) —
//	                        the EXTENSION decides, never the bytes, never the
//	                        host registry. Unknown extension =>
//	                        application/octet-stream, one stated default
//	                        (FR-015c, MV-24).
//	X-Content-Type-Options  nosniff, on every response — inline or not
//	                        (FR-015).
//	Content-Disposition     inline ONLY for the §10.4 allow-list; everything
//	                        else, .pdf included, is an attachment (FR-008).
//	Content-Security-Policy the §10.3 policy, on every INLINE response and only
//	                        those (FR-008b, MV-13). An attachment response
//	                        carries none — MV-13 asserts that half too. The
//	                        string is BUILT IN ONE PLACE,
//	                        library_isolation_policy.go, from §10.3's template
//	                        and the gateway's canonical origin; this file only
//	                        decides which responses carry it.
//
// HOW IT IS KEPT TRUE. inline_serving_test.go parses the package's own source
// and fails when (a) any file other than this one writes a Content-Disposition
// header, or (b) the set of functions calling into these helpers changes
// without a matching behavioural case (FR-008c). §10.5's two-URL table was
// written from an incomplete enumeration and was wrong; an enumeration nobody
// re-derives goes stale the same way.
//
// WHAT THIS FILE DOES NOT DO. It does not authenticate, authorise, or contain
// a path. Callers resolve and confine the path FIRST — os.Root for the Library
// routes, the media store's workspace-membership guard for media refs — and
// hand this code an already-authorised absolute path or an already-opened
// file. Setting a good header on bytes the caller should never have opened
// protects nobody.

import (
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// The §10.3 policy itself is BUILT, not written down, and it is built in ONE
// place: library_isolation_policy.go's buildLibraryIsolationPolicy, reached
// from here through libraryIsolationPolicy().
//
// It stopped being a compile-time constant because §10.3 became a TEMPLATE
// (amended 2026-08-23, and again 2026-09-14). The six source directives name
// the gateway's canonical browser-facing origin(s) as explicit host sources —
// under WebKit `'self'` matches nothing inside an FR-005b attribute-sandboxed
// frame — and each source is CONFINED TO THE /library-preview/ PREFIX with no
// `'self'` beside it, because WebKit sends the session cookie on a framed
// preview's subresource requests and a source that reached the API made
// untrusted HTML an authenticated caller. The same policy rides on the media
// and uploads routes' inline responses, so a document rendered from those can
// load nothing from the gateway outside the preview prefix either. The
// measurements, the substitution rules and the reason both mechanisms stay are
// documented in library_isolation_policy.go.
//
// A SECOND COPY OF THE STRING ANYWHERE IN THIS PACKAGE IS A DEFECT. Two copies
// drift, and the copy that drifts is the one nobody re-reads — a dropped
// directive has no visible symptom. inline_serving_test.go's source gate fails
// the build if a const string carrying the policy appears outside the builder.

// Header names, written once so the source scan in inline_serving_test.go has
// exactly one legal place to find the Content-Disposition literal.
const (
	headerContentType           = "Content-Type"
	headerContentDisposition    = "Content-Disposition"
	headerContentTypeOptions    = "X-Content-Type-Options"
	headerContentSecurityPolicy = "Content-Security-Policy"
	headerCacheControl          = "Cache-Control"
	nosniffValue                = "nosniff"
)

// errLibraryBytesNotAFile is returned when a caller hands a directory to
// serveLibraryPath. Directory listings are not a Library response shape;
// http.ServeFile would have produced one.
var errLibraryBytesNotAFile = errors.New("library: not a regular file")

// applyLibraryByteHeaders sets every header a Library byte response must carry
// and reports the disposition it chose.
//
// displayName is the name the READER knows the file by — the Library-relative
// filename, or the media entry's recorded filename. Its extension, and nothing
// else, decides the Content-Type and whether the response may be inline. The
// on-disk storage path is deliberately NOT consulted: workspace-library bytes
// live at <libdir>/<mediaID> with no extension at all
// (media/library.Library.rawPath), so typing from the storage name would send
// every workspace media file as application/octet-stream.
//
// forceAttachment=true pins the response to an attachment whatever the
// extension says. The authenticated Library path passes true because FR-003g
// requires it to keep serving attachments unchanged: inline serving is the
// token path's job, and only the token path carries a credential scoped to one
// file.
//
// Callers MUST call this BEFORE writing any bytes. It is not a decoration on
// the way out — http.ServeContent consults the Content-Type header it finds and
// only sniffs when there is none, so setting the type here is what makes the
// sniff structurally unreachable rather than merely unlikely.
func applyLibraryByteHeaders(
	w http.ResponseWriter,
	displayName string,
	forceAttachment bool,
) gen.LibraryInlineDispositionDisposition {
	ext := libraryExtOf(displayName)
	disposition := libraryDispositionForExt(ext)
	if forceAttachment {
		disposition = gen.LibraryInlineDispositionDispositionAttachment
	}

	h := w.Header()
	h.Set(headerContentType, libraryContentTypeForExt(ext))
	h.Set(headerContentTypeOptions, nosniffValue)

	if disposition == gen.LibraryInlineDispositionDispositionInline {
		h.Set(headerContentDisposition, contentDispositionInline(displayName))
		// FR-008b / MV-13: every inline response, whatever the file's type.
		h.Set(headerContentSecurityPolicy, libraryIsolationPolicy())
		return disposition
	}

	// RFC 6266 with both the ASCII fallback and filename* — see
	// contentDispositionAttachment (rest_library.go) for why fmt.Sprintf("%q")
	// was not good enough.
	h.Set(headerContentDisposition, contentDispositionAttachment(displayName))
	// MV-13's second half: an attachment response carries NO policy. Deleting
	// nothing here is the point — a stray Set would make the "attachment
	// responses carry none" assertion fail, which is what it is for.
	return disposition
}

// applyLibraryPreviewByteHeaders is applyLibraryByteHeaders for the
// preview-token path, where §10.3 is stricter: "Every response on the
// preview-token path MUST carry exactly this Content-Security-Policy, byte for
// byte, WHATEVER THE FILE'S TYPE" — so an attachment response there carries it
// too, unlike one on the authenticated Library path (MV-13).
//
// That is the whole difference. Type, nosniff and the §10.4 allow-list
// decision are identical, and stay identical, because they are made in one
// place. A second copy of the policy string or of the disposition rule
// anywhere in this package is a defect: two copies drift, and the copy that
// drifts silently is the one nobody re-reads.
//
// The caller still owns Content-Length, Last-Modified, Access-Control-Allow-
// Origin (FR-019's webfont case) and the body write.
func applyLibraryPreviewByteHeaders(
	w http.ResponseWriter,
	displayName string,
) gen.LibraryInlineDispositionDisposition {
	disposition := applyLibraryByteHeaders(w, displayName, false)
	w.Header().Set(headerContentSecurityPolicy, libraryIsolationPolicy())
	return disposition
}

// mailContentDisposition is the mail attachment disposition (MC-42): always
// "attachment", always the dual RFC 6266 form — filename (ASCII fallback via
// asciiFallbackFilename) plus filename* (RFC 5987) on EVERY name, ASCII or
// not. Deliberately not contentDispositionAttachment/contentDispositionWith:
// their ASCII output is pinned single-form byte-identical for existing Library
// downloads (rest_library_stage0_test.go), while the mail oracles (MC-42/C8)
// pin the dual form on every name.
func mailContentDisposition(name string) string {
	return `attachment; filename="` + asciiFallbackFilename(name) + `"; filename*=UTF-8''` + percentEncodeRFC5987(name)
}

// applyMailByteHeaders sets every header a mail attachment response must carry
// (MC-42): Content-Type derived (by the caller) from the sanitized filename's
// EXTENSION first, falling back to the part's recorded type only when the
// extension is unknown, the always-dual attachment disposition above, and
// nosniff. A mail attachment carries NO CSP — an attachment is not rendered,
// so there is nothing to isolate; MV-13's attachment half.
//
// It lives here, not in the mail route files, because FR-008c's source gate
// allows a disposition write in exactly one file of this package, and a
// handler that sets its own disposition sets its own (absent) policy and its
// own (sniffed) type. Callers MUST call this BEFORE writing any bytes.
func applyMailByteHeaders(w http.ResponseWriter, contentType, filename string) {
	h := w.Header()
	h.Set(headerContentType, contentType)
	h.Set(headerContentDisposition, mailContentDisposition(filename))
	h.Set(headerContentTypeOptions, nosniffValue)
}

// applyMailPreviewInlineByteHeaders sets the two headers the mail
// attachment-preview BYTE resource sets itself (rest_mail_attachment.go's
// serveBytes): the caller-derived Content-Type and the bare INLINE
// disposition — this route renders inside the sandboxed preview frame, and
// an .html part never reaches it (MC-42 routes HTML to the /html
// projection instead). The MC-10 header set (CSP, nosniff, no-store) is the
// prefix's serveHandler discipline and is applied before this runs.
//
// It lives here, not in the mail route file, for the same reason
// applyMailByteHeaders does: FR-008c's source gate allows a
// Content-Disposition write in exactly one file of this package, and a
// handler that sets its own disposition sets its own (absent) policy and
// its own (sniffed) type. Callers MUST call this BEFORE writing any bytes.
func applyMailPreviewInlineByteHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set(headerContentType, contentType)
	h.Set(headerContentDisposition, "inline")
}

// applyPackageDownloadHeaders sets the type, the attachment disposition and
// Cache-Control: no-store of a package export download (FR-010; spec-base
// downloadPackageExport row, CA ruling 216: a bundle can carry a person's
// agents and memory, so no browser or proxy keeps a copy). Both export
// answers use it: the GET file link and the POST export. fileName is packageFileName's output,
// already reduced to ASCII letters, digits, space, dot, dash and underscore,
// so contentDispositionAttachment yields the plain
// `attachment; filename="<name>"` form. It lives here because FR-008c's source
// gate allows a Content-Disposition write in this file only. Callers MUST call
// this BEFORE writing any bytes.
func applyPackageDownloadHeaders(w http.ResponseWriter, fileName string) {
	h := w.Header()
	h.Set(headerContentType, "application/octet-stream")
	h.Set(headerContentDisposition, contentDispositionAttachment(fileName))
	h.Set(headerCacheControl, "no-store")
}

// serveLibraryContent serves already-opened bytes with the headers above.
//
// The name argument to http.ServeContent is deliberately empty. That argument
// exists only so ServeContent can guess a type from its extension, which is
// exactly the guess FR-015b forbids; passing "" removes the code path rather
// than merely stepping around it. ServeContent is still used, and only used,
// for what it is genuinely good at: Range requests (audio and video seeking)
// and conditional GETs. It cannot sniff here, because the Content-Type header
// is already set — that is the one and only condition under which its sniffing
// branch is skipped, so the ordering above is a correctness requirement, not a
// style choice.
func serveLibraryContent(
	w http.ResponseWriter,
	r *http.Request,
	content io.ReadSeeker,
	modTime time.Time,
	displayName string,
	forceAttachment bool,
) {
	applyLibraryByteHeaders(w, displayName, forceAttachment)
	http.ServeContent(w, r, "", modTime, content)
}

// serveLibraryPath opens absPath and serves it through serveLibraryContent.
//
// absPath MUST already be resolved and confined by the caller. The file is
// opened and stat'ed BEFORE any header is written so that an open failure can
// still produce a real HTTP error status instead of a 200 with an empty body.
func serveLibraryPath(
	w http.ResponseWriter,
	r *http.Request,
	absPath string,
	displayName string,
) error {
	f, err := os.Open(absPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errLibraryBytesNotAFile
	}

	serveLibraryContent(w, r, f, fi.ModTime(), displayName, false)
	return nil
}
