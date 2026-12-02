package gateway

// Epic #2034 landing 1 — the office-PDF Library route (spec
// docs/internal/specs/office-library-pdf-route-spec.md §10 T-6..T-12, T-20,
// T-21, T-22; §3, §4; datasets D-1..D-24).
//
// RED reason (the whole route half of this file): the "office-pdf" dispatch
// case does not exist in HandleLibrary, so every request lands in the switch's
// default and the probe helper below fails with the named missing-route
// message. The probe is deliberately the FIRST assertion of every test so the
// RED reason here (missing route) is never masked by a missing real-LibreOffice
// fixture on a pod that has none.
//
// Fixture ladder (each row uses the weakest fixture that can answer):
//   - no shared preview service (or one without a registered office
//     component): the 503 rows and every pre-service refusal row — run
//     anywhere;
//   - the TrustedOffice process-edge fixture (tests/officepreview): the
//     component RESOLVES but its converter always fails, so any row whose
//     answer must show "the size gate passed and conversion was attempted"
//     (422 generic sentence, per §3.2's catalogue for start failures AND
//     unreadable output alike) runs without a real LibreOffice;
//   - real LibreOffice (officepreview.Service(t, true, …) — the spec's own
//     named pattern, S-25/T-6): the 200/byte rows, the cache rows, the
//     renderer-absent row. These need OMNIPUS_TEST_OFFICE_ROOT; on a runner
//     without it they fail loudly at the fixture gate, which is the
//     dedicated real-program CI job's concern (the test names are listed for
//     it — a coordination item recorded in the RED report).
//
// T-21's busy-slot row has a second, independent blocker: the route's 120 s
// deadline is the fixed preview.CallTimeout constant (§4.4 forbids a new
// setting), and no stall fixture exists for real LibreOffice, so no runner can
// execute "past the deadline" in bounded time. The row is written as specified
// and flagged in the RED report for a harness decision; the wrapper's
// timed-out classification itself is pinned by TestServiceConvertOffice_Classification
// (pkg/preview), which exercises the same deadline→outcome mapping the route
// maps to 504.
//
// Every expected value comes from the spec: statuses and codes from §3.2's
// table, the content-mismatch sentence verbatim from S-23 (chief wording,
// 2026-11-30 10:51Z), the message rules from §3.2/FR-005..FR-010, the header
// rules from §3.1/FR-002/FR-003, and the path-rule parity from §4.1 step 4 /
// S-21 ("byte-identical messages to download's answers").

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

// The chief's fixed content-check sentences (S-23, verbatim from the spec).
const (
	officePdfContentSentence = "This file can't be previewed: it is not a readable .docx, .xlsx or .pptx. It may be password-protected or damaged."
	officePdfRegisterFix     = "omnipus office register <folder>"
	officePdfGenericFailed   = "LibreOffice could not convert this file into a PDF."
	// officePdfTimeoutSentence is the route's ONE fixed 504 sentence (§3.2:
	// "Fixed sentence stating the time limit"; the wording is the server's,
	// adjusted under omnipus-voice like every other fixed sentence here).
	// Pinned exactly — the SPA test in
	// src/components/library/preview/LibraryPdfPreview.test.tsx injects this
	// same sentence for its stalled-then-504 card, so the two ends cannot
	// drift apart silently; a wording change updates both in one change.
	officePdfTimeoutSentence = "The conversion to PDF took longer than the 120-second limit."
)

// officePdfData is the D-1 style minimal valid OOXML .docx: a zip whose
// [Content_Types].xml declares the WordprocessingML main type — what the
// content check must accept and what LibreOffice can convert.
func officePdfData(t *testing.T, marker string) []byte {
	t.Helper()
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + marker + `</w:t></w:r></w:p></w:body></w:document>`,
	}
	return officePdfZip(t, files)
}

// officePdfZip builds a real zip archive from the named files, in sorted name
// order (deterministic bytes).
func officePdfZip(t *testing.T, files map[string]string) []byte {
	return officePdfZipMethod(t, files, zip.Deflate)
}

// officePdfZipMethod is officePdfZip with the per-entry storage method made
// explicit; zip.Store keeps every byte literal so the stall fixture's grep
// can find its marker in the input.
func officePdfZipMethod(t *testing.T, files map[string]string, method uint16) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		h := &zip.FileHeader{Name: name, Method: method}
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		_, err = w.Write([]byte(files[name]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// officePdfStallData is the 504 rows' input: a valid minimal OOXML .docx
// (the content check accepts it) whose entries are STORED (uncompressed) so
// the tests/officepreview stall fixture finds OfficeStallMarker literally in
// in/document.docx and stalls — officePdfData's deflated package would hide
// the marker bytes from grep. A file WITHOUT the marker is built by
// officePdfData as usual and converts immediately, which is what makes "the
// slot is released afterwards — a following conversion succeeds" (S-24)
// observable in bounded time.
func officePdfStallData(t *testing.T) []byte {
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>stall ` + officepreview.OfficeStallMarker + `</w:t></w:r></w:p></w:body></w:document>`,
	}
	return officePdfZipMethod(t, files, zip.Store)
}

// officePdfOLEEncrypted is D-10/D-21's password-protected document: an OLE
// compound file carrying an EncryptedPackage stream — the shape
// officeContentCheck answers officeEncrypted for.
func officePdfOLEEncrypted() []byte {
	magic := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	name := []byte("EncryptedPackage")
	utf16 := make([]byte, 0, 2*len(name))
	for _, r := range name {
		utf16 = append(utf16, r, 0)
	}
	header := make([]byte, 0, len(magic)+len(utf16))
	header = append(header, magic...)
	return append(header, utf16...)
}

// --- fixtures ---------------------------------------------------------------

type officePdfFixture struct {
	api  *restAPI
	wsID string
}

func newOfficePdfFixture(t *testing.T) *officePdfFixture {
	t.Helper()
	api, id := buildLibraryTestAPI(t)
	require.NoError(t, os.MkdirAll(workDir(api, id), 0o700))
	return &officePdfFixture{api: api, wsID: id}
}

func (f *officePdfFixture) seed(t *testing.T, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(workDir(f.api, f.wsID), filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(t, os.WriteFile(full, data, 0o600))
}

func (f *officePdfFixture) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return libGet(t, f.api, "/api/v1/library/"+f.wsID+"/office-pdf?path="+url.QueryEscape(path))
}

func (f *officePdfFixture) download(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return libGet(t, f.api, "/api/v1/library/"+f.wsID+"/download?path="+url.QueryEscape(path))
}

// getWithin drives the route with a TEST-OWNED request deadline — the short
// clock of the 504 rows. The handler's production line,
// context.WithDeadline(r.Context(), time.Now().Add(preview.CallTimeout)),
// inherits the earlier parent deadline unchanged, and Go propagates the
// parent deadline's error as context.DeadlineExceeded (verified in
// isolation, logs/probe-deadline.log) — so the REAL deadline→timed-out
// classification (stopFailure → classifyConvertFailure → route 504) runs.
// No production seam was added or is wanted (PM ruling on the 504/busy rows:
// a test-only stall, no production change just to make a test possible); the
// full 120 s wall clock stays with the real-program CI job's rows.
func (f *officePdfFixture) getWithin(t *testing.T, path string, within time.Duration) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	t.Cleanup(cancel)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/library/"+f.wsID+"/office-pdf?path="+url.QueryEscape(path), nil).WithContext(ctx)
	w := httptest.NewRecorder()
	f.api.HandleLibrary(w, req)
	return w
}

// requireRouteExists is the RED probe: the unimplemented dispatch case falls to
// HandleLibrary's default and answers http.NotFound's "404 page not found"
// body, which no implemented answer of this route (including its own real 404s)
// can produce. Named so the RED log states the reason.
func requireRouteExists(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	require.NotContains(t, w.Body.String(), "404 page not found",
		"BLOCKED: the office-pdf dispatch case does not exist in HandleLibrary's switch — required by spec §4.1/FR-001 (RED reason: missing route)")
}

// requireEnvelopeError asserts status + envelope code + the message rules that
// hold on EVERY row: no absolute path (the temp home and the requested rel),
// no leaked component reason talk.
func requireEnvelopeError(t *testing.T, w *httptest.ResponseRecorder, status int, code string, home, rel string) string {
	t.Helper()
	require.Equal(t, status, w.Code, "%s", w.Body.String())
	var response generated.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.NotNil(t, response.Code, "%s", w.Body.String())
	require.Equal(t, code, *response.Code)
	require.NotEmpty(t, response.Error)
	message := w.Body.String()
	if home != "" {
		require.NotContains(t, message, home, "no absolute path may leak (FR-005)")
	}
	if rel != "" {
		require.NotContains(t, message, rel, "the requested path must not be echoed (FR-005)")
	}
	require.NotContains(t, message, "preview-calls", "no scratch path may leak (FR-005)")
	return response.Error
}

// --- shared preview service fixtures ----------------------------------------

func officePdfUseShared(t *testing.T, svc *preview.Service) {
	t.Helper()
	previous := preview.Shared()
	preview.SetShared(svc)
	t.Cleanup(func() { preview.SetShared(previous) })
}

// officePdfSharedTrustedOffice registers the exit-73 converter fixture in the
// fixture's home and publishes a real shared service over it: the office
// component RESOLVES (ready) but every conversion fails — the weakest fixture
// that reaches the conversion step.
func officePdfSharedTrustedOffice(t *testing.T, f *officePdfFixture) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(f.api.homePath)
	require.NoError(t, err)
	self, err := os.Executable()
	require.NoError(t, err)
	root := filepath.Join(officepreview.OwnRoot(t), "office-gw-trusted")
	officepreview.TrustedOffice(t, resolved, root)
	svc, err := preview.New(preview.Config{Home: resolved, Self: self, Resolver: &component.Resolver{Home: resolved, Executable: self}})
	require.NoError(t, err)
	require.Equal(t, "ready", svc.ComponentStatus().Office,
		"instrument: the TrustedOffice fixture must resolve so the conversion step is really reached")
	officePdfUseShared(t, svc)
}

// officePdfSharedRealOffice publishes a real-LibreOffice shared service
// (officepreview.Service — the spec's S-25 pattern). Renderer absent when
// withRenderer is false (T-22).
func officePdfSharedRealOffice(t *testing.T, withRenderer bool) {
	t.Helper()
	svc := officepreview.Service(t, true, withRenderer)
	officePdfUseShared(t, svc)
}

// officePdfSharedStallOffice publishes a shared service whose office
// component is the tests/officepreview STALL fixture (stall.go): registered,
// fingerprinted, resolving "ready" — the same "the conversion step is really
// reached" instrument the TrustedOffice helper asserts, with a converter
// that stalls on the marker input and succeeds immediately otherwise. It
// returns the service so a test can hold the single office slot itself to
// model a stalled conversion (or an agent's preview_document) holding it.
func officePdfSharedStallOffice(t *testing.T, f *officePdfFixture) *preview.Service {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(f.api.homePath)
	require.NoError(t, err)
	self, err := os.Executable()
	require.NoError(t, err)
	root := filepath.Join(officepreview.OwnRoot(t), "office-gw-stall")
	officepreview.StallOffice(t, resolved, root, officepreview.OfficeStallMarker)
	svc, err := preview.New(preview.Config{Home: resolved, Self: self, Resolver: &component.Resolver{Home: resolved, Executable: self}})
	require.NoError(t, err)
	require.Equal(t, "ready", svc.ComponentStatus().Office,
		"instrument: the stall fixture must resolve so the conversion step is really reached")
	officePdfUseShared(t, svc)
	return svc
}

// --- T-6 --------------------------------------------------------------------

func TestLibraryOfficePDF_HappyPath(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfData(t, "happy path body")
	f.seed(t, "report.docx", data)
	requireRouteExists(t, f.get(t, "report.docx"))

	officePdfSharedRealOffice(t, false)

	w := f.get(t, "report.docx")
	requireRouteExists(t, w)
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"),
		"success is a fixed declared Content-Type (FR-002, FR-015 discipline)")
	disposition := w.Header().Get("Content-Disposition")
	require.Contains(t, disposition, "attachment",
		"the authenticated Library path never serves inline (FR-002/FR-018)")
	require.Contains(t, disposition, "report.docx",
		"the attachment carries the SOURCE file's name (§3.1)")
	require.NotEmpty(t, w.Header().Get("Content-Length"), "the whole body is served")
	require.True(t, strings.HasPrefix(w.Body.String(), "%PDF-"),
		"the served bytes are the converted PDF (D-1)")
	require.NotEqual(t, data, w.Body.Bytes(), "the served bytes are not the source file echoed back")

	// S-4/FR-020: Download still yields the ORIGINAL bytes.
	dl := f.download(t, "report.docx")
	require.Equal(t, http.StatusOK, dl.Code, "%s", dl.Body.String())
	require.Equal(t, data, dl.Body.Bytes(), "the download route keeps serving the original .docx (FR-020)")
}

// --- T-7 --------------------------------------------------------------------

func TestLibraryOfficePDF_ErrorCodesTable(t *testing.T) {
	f := newOfficePdfFixture(t)

	// D-4 row: a text file through the office route → 415 naming the three
	// types. Needs no preview service at all (the extension check precedes
	// every service step).
	t.Run("415 extension", func(t *testing.T) {
		f.seed(t, "notes.txt", []byte("plain text"))
		w := f.get(t, "notes.txt")
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusUnsupportedMediaType, "office_preview_unsupported_type", f.api.homePath, "notes.txt")
		for _, ext := range []string{".docx", ".xlsx", ".pptx"} {
			require.Contains(t, message, ext, "the 415 message names the three supported types (S-6/FR-007)")
		}
	})

	// D-6: 50 MiB + 1 byte → 413 before any process start.
	t.Run("413 over the size limit", func(t *testing.T) {
		big := make([]byte, preview.MaxInputBytes+1)
		f.seed(t, "big.docx", big)
		w := f.get(t, "big.docx")
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusRequestEntityTooLarge, "office_preview_too_large", f.api.homePath, "big.docx")
		require.Contains(t, message, "50", "the 413 message states the limit in plain words (§3.2)")
	})

	// S-5 first half: no shared service at all → 503 naming the fix.
	t.Run("503 no preview service", func(t *testing.T) {
		data := officePdfData(t, "unregistered")
		f.seed(t, "unregistered.docx", data)
		officePdfUseShared(t, nil)
		w := f.get(t, "unregistered.docx")
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusServiceUnavailable, "office_preview_not_set_up", f.api.homePath, "unregistered.docx")
		require.Contains(t, message, officePdfRegisterFix, "the 503 sentence names the fix (FR-006/S-5)")
	})

	// S-5 second half: a live service whose office component does not resolve
	// → the same 503 through the wrapper's classification.
	t.Run("503 component not registered", func(t *testing.T) {
		data := officePdfData(t, "missing component")
		f.seed(t, "missing-component.docx", data)
		resolved, err := filepath.EvalSymlinks(f.api.homePath)
		require.NoError(t, err)
		self, err := os.Executable()
		require.NoError(t, err)
		svc, err := preview.New(preview.Config{Home: resolved, Self: self, Resolver: &component.Resolver{Home: resolved, Executable: self}})
		require.NoError(t, err)
		require.NotEqual(t, "ready", svc.ComponentStatus().Office, "instrument: this home registers no office component")
		officePdfUseShared(t, svc)

		w := f.get(t, "missing-component.docx")
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusServiceUnavailable, "office_preview_not_set_up", f.api.homePath, "missing-component.docx")
		require.Contains(t, message, officePdfRegisterFix, "every component problem answers the one fixed sentence (FR-006)")
	})

	// S-9: a conversion failure → 422 with the fixed generic sentence. The
	// TrustedOffice fixture makes the component resolve and the conversion
	// fail (start failure or unreadable output both land the catalogue's
	// generic sentence, §3.2).
	t.Run("422 conversion failed", func(t *testing.T) {
		data := officePdfData(t, "conversion failure")
		f.seed(t, "corrupt-inside.docx", data)
		officePdfSharedTrustedOffice(t, f)

		w := f.get(t, "corrupt-inside.docx")
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusUnprocessableEntity, "office_preview_failed", f.api.homePath, "corrupt-inside.docx")
		require.Equal(t, officePdfGenericFailed, message,
			"the 422 message is the fixed generic conversion sentence (§3.2 catalogue)")
		require.NotContains(t, message, "no readable PDF", "raw conversion text is never sent (FR-010)")
	})

	// S-8/D-11: the timed-out mapping, really reached in bounded time (fix
	// round 2). The old shape of this row fatalled BLOCKED: the route's
	// deadline is the fixed preview.CallTimeout (§4.4 forbids a new setting)
	// and no stall existed, so the request converted fine and never reached
	// the mapping. Now the conversion is the tests/officepreview STALL
	// fixture, killed by the call's deadline; the short clock is the
	// request's own context deadline (test-owned input — the production
	// WithDeadline(r.Context(), …+CallTimeout) inherits it unchanged and Go
	// propagates the parent deadline as DeadlineExceeded, which
	// classifyConvertFailure maps to ConvertTimedOut). No production seam was
	// added (PM ruling on the 504 rows); the full 120 s wall clock stays the
	// real-program job's row, and the wrapper's deadline classification is
	// additionally pinned in pkg/preview
	// (TestServiceConvertOffice_Classification).
	t.Run("504 timed out", func(t *testing.T) {
		data := officePdfStallData(t)
		f.seed(t, "stalled.docx", data)
		officePdfSharedStallOffice(t, f)
		w := f.getWithin(t, "stalled.docx", 2*time.Second)
		requireRouteExists(t, w)
		message := requireEnvelopeError(t, w, http.StatusGatewayTimeout, "office_preview_timed_out", f.api.homePath, "stalled.docx")
		require.Equal(t, officePdfTimeoutSentence, message,
			"the 504 message is the ONE fixed sentence stating the time limit (§3.2) — pinned so this route and the SPA card cannot drift")
		require.Contains(t, message, "120", "the 504 sentence states the time limit in plain words (§3.2)")
		require.NotEqual(t, http.StatusTooManyRequests, w.Code,
			"there is no 429/busy code on this route (§3.2 'not adopted')")
	})
}

// --- T-8 --------------------------------------------------------------------

func TestLibraryOfficePDF_PathRulesMatchDownload(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfData(t, "path rules")
	f.seed(t, "real.docx", data)
	require.NoError(t, os.MkdirAll(filepath.Join(workDir(f.api, f.wsID), "sub"), 0o700))
	f.seed(t, "sub/nested.docx", data)
	// D-12's out-of-root symlink: a link inside the work tree pointing out.
	require.NoError(t, os.Symlink(filepath.Join(f.api.homePath, "config.json"), filepath.Join(workDir(f.api, f.wsID), "outside.docx")))

	cases := []struct {
		name string
		path string
	}{
		{"missing path query", ""},
		{"traversal", "../../etc/passwd"},
		{"symlink out of the root", "outside.docx"},
		{"missing file", "nope.docx"},
		{"directory", "sub"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dl := f.download(t, tc.path)
			w := f.get(t, tc.path)
			requireRouteExists(t, w)
			require.Equal(t, dl.Code, w.Code, "office answers %s; download answers %s (%s)", w.Body.String(), dl.Body.String(), tc.name)
			require.Equal(t, dl.Body.String(), w.Body.String(),
				"byte-identical messages to download's answers for the same input (S-21)")
		})
	}

	t.Run("unknown workspace", func(t *testing.T) {
		dl := libGet(t, f.api, "/api/v1/library/no-such-workspace/download?path=real.docx")
		w := libGet(t, f.api, "/api/v1/library/no-such-workspace/office-pdf?path=real.docx")
		requireRouteExists(t, w)
		require.Equal(t, dl.Code, w.Code)
		require.Equal(t, dl.Body.String(), w.Body.String(), "S-21: unknown workspace answers exactly as download")
	})

	t.Run("POST is method-not-allowed", func(t *testing.T) {
		dl := httptest.NewRecorder()
		dlReq := httptest.NewRequest(http.MethodPost, "/api/v1/library/"+f.wsID+"/download?path=real.docx", nil)
		f.api.HandleLibrary(dl, dlReq)
		w := httptest.NewRecorder()
		officeReq := httptest.NewRequest(http.MethodPost, "/api/v1/library/"+f.wsID+"/office-pdf?path=real.docx", nil)
		f.api.HandleLibrary(w, officeReq)
		requireRouteExists(t, w)
		require.Equal(t, dl.Code, w.Code, "GET-only, the same 405 shape as the download case (§3.1)")
		require.Equal(t, dl.Body.String(), w.Body.String())
	})
}

// --- T-9 --------------------------------------------------------------------

func TestLibraryOfficePDF_VaultFileServes(t *testing.T) {
	f := newOfficePdfFixture(t)
	host := stage0Mount(t, f.api, f.wsID)
	data := officePdfData(t, "vault file")
	require.NoError(t, os.MkdirAll(filepath.Join(host, "research"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(host, "research", "notes.docx"), data, 0o600))
	// Reachability control that needs no converter: a vault .txt passes the
	// path rules far enough to be judged on its extension (415, not 404/403).
	require.NoError(t, os.WriteFile(filepath.Join(host, "research", "notes.txt"), []byte("text"), 0o600))

	t.Run("vault path resolves through the route (reachability control)", func(t *testing.T) {
		w := f.get(t, "vault/research/notes.txt")
		requireRouteExists(t, w)
		require.Equal(t, http.StatusUnsupportedMediaType, w.Code,
			"a vault file travels the same path rules and reaches the type check (D-13's path half)")
		requireEnvelopeError(t, w, http.StatusUnsupportedMediaType, "office_preview_unsupported_type", f.api.homePath, "notes.txt")
	})

	t.Run("vault .docx serves like any workspace file", func(t *testing.T) {
		requireRouteExists(t, f.get(t, "vault/research/notes.docx"))
		officePdfSharedRealOffice(t, false)
		w := f.get(t, "vault/research/notes.docx")
		requireRouteExists(t, w)
		require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
		require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
		require.True(t, strings.HasPrefix(w.Body.String(), "%PDF-"), "vault files serve their converted PDF (S-3/D-13)")
	})
}

// --- T-10 -------------------------------------------------------------------

func TestLibraryOfficePDF_SizeBoundaries(t *testing.T) {
	f := newOfficePdfFixture(t)

	// D-5: exactly MaxInputBytes passes the size gate; with the always-failing
	// TrustedOffice converter the gate-pass is visible as a CONVERSION failure
	// (422), never a size refusal (413).
	t.Run("50 MiB exactly passes the size gate", func(t *testing.T) {
		base := officePdfData(t, "boundary")
		padded := append(make([]byte, 0, preview.MaxInputBytes), make([]byte, preview.MaxInputBytes-len(base))...)
		padded = append(padded, base...)
		require.Equal(t, preview.MaxInputBytes, len(padded), "instrument: the fixture is exactly MaxInputBytes")
		f.seed(t, "exact.docx", padded)
		officePdfSharedTrustedOffice(t, f)
		w := f.get(t, "exact.docx")
		requireRouteExists(t, w)
		require.NotEqual(t, http.StatusRequestEntityTooLarge, w.Code,
			"the size gate passes at exactly MaxInputBytes (D-5)")
		require.Equal(t, http.StatusUnprocessableEntity, w.Code,
			"with the failing fixture the boundary file reaches the conversion (422), proving the gate passed")
	})

	// D-6: one byte over → 413 before any process start. The service is left
	// unset: a 413 that still started a conversion would surface as 503.
	t.Run("50 MiB plus one byte is refused before any process", func(t *testing.T) {
		big := make([]byte, preview.MaxInputBytes+1)
		f.seed(t, "over.docx", big)
		callsRoot := filepath.Join(f.api.homePath, "tmp", "preview-calls")
		_ = os.MkdirAll(callsRoot, 0o700)
		before, _ := os.ReadDir(callsRoot)

		w := f.get(t, "over.docx")
		requireRouteExists(t, w)
		requireEnvelopeError(t, w, http.StatusRequestEntityTooLarge, "office_preview_too_large", f.api.homePath, "over.docx")
		after, _ := os.ReadDir(callsRoot)
		require.Equal(t, len(before), len(after), "no scratch call folder was created — no conversion attempt (D-6)")
	})

	// D-7's grow-between-stat-and-read row is recorded as a deliberate gap in
	// the RED report: no deterministic external seam exists between the
	// handler's stat and its read, and the extracted locator's unit test
	// needs the implementer's helper name (§4.6 leaves the name open). The
	// LimitReader cap itself is pinned by the "+1 byte" row above and by the
	// retry route's unchanged bounded read (T-24).
}

// --- T-11 -------------------------------------------------------------------

func TestLibraryOfficePDF_CacheSecondOpenSingleConversion(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfData(t, "cache version one")
	f.seed(t, "cached.docx", data)
	requireRouteExists(t, f.get(t, "cached.docx"))

	officePdfSharedRealOffice(t, false)

	first := f.get(t, "cached.docx")
	requireRouteExists(t, first)
	require.Equal(t, http.StatusOK, first.Code, "%s", first.Body.String())

	// S-11's observable half: the second open returns the SAME bytes. Real
	// LibreOffice output drifts between runs (the reason the cache keys on
	// the SOURCE — addendum point 4), so byte equality can only be a cache
	// hit; the converter-start COUNT half is pinned where the start hook
	// exists (pkg/preview TestServiceConvertOffice_CacheHitSkipsAdmissionAndStart).
	second := f.get(t, "cached.docx")
	requireRouteExists(t, second)
	require.Equal(t, http.StatusOK, second.Code, "%s", second.Body.String())
	require.Equal(t, first.Body.Bytes(), second.Body.Bytes(),
		"the second open serves the cached conversion — one conversion total (S-11/D-14's single-path half)")

	// D-15/S-13: after the file's bytes change, the next request converts anew.
	edited := officePdfData(t, "cache version two")
	f.seed(t, "cached.docx", edited)
	third := f.get(t, "cached.docx")
	requireRouteExists(t, third)
	require.Equal(t, http.StatusOK, third.Code, "%s", third.Body.String())
	require.NotEqual(t, first.Body.Bytes(), third.Body.Bytes(),
		"edited content converts anew — no staleness (S-13/D-15)")
}

// --- T-12 -------------------------------------------------------------------

func TestLibraryOfficePDF_NoETagNoRange(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfData(t, "no etag")
	f.seed(t, "plain.docx", data)
	requireRouteExists(t, f.get(t, "plain.docx"))

	officePdfSharedRealOffice(t, false)

	full := f.get(t, "plain.docx")
	requireRouteExists(t, full)
	require.Equal(t, http.StatusOK, full.Code, "%s", full.Body.String())
	require.Empty(t, full.Header().Get("ETag"),
		"no ETag on the office route — the converted bytes have no version token (FR-003/§3.1)")

	// Range is ignored: the whole body, status 200 (FR-003/§8.2.8).
	ranged := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/library/"+f.wsID+"/office-pdf?path="+url.QueryEscape("plain.docx"), nil)
	req.Header.Set("Range", "bytes=0-99")
	f.api.HandleLibrary(ranged, req)
	requireRouteExists(t, ranged)
	require.Equal(t, http.StatusOK, ranged.Code, "Range requests are not honoured (FR-003)")
	require.Equal(t, full.Body.Bytes(), ranged.Body.Bytes(), "a Range request receives the full body")
	require.Empty(t, ranged.Header().Get("Content-Range"), "no Range machinery answers (FR-003)")
}

// --- T-20 -------------------------------------------------------------------

func TestLibraryOfficePDF_ContentMismatch415(t *testing.T) {
	f := newOfficePdfFixture(t)
	// The component resolves (ready) — the 415 must happen BEFORE any of it
	// is used, which is what makes "no LibreOffice process started" observable.
	officePdfSharedTrustedOffice(t, f)
	callsRoot := filepath.Join(f.api.homePath, "tmp", "preview-calls")
	_ = os.MkdirAll(callsRoot, 0o700)

	cases := []struct {
		name string
		rel  string
		data []byte
	}{
		{"renamed text bytes", "fake.docx", []byte("this is not an OOXML package at all")},
		{"password-protected OLE", "secret.docx", officePdfOLEEncrypted()},
		{"zero-byte docx", "empty.docx", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.seed(t, tc.rel, tc.data)
			before, _ := os.ReadDir(callsRoot)

			w := f.get(t, tc.rel)
			requireRouteExists(t, w)
			message := requireEnvelopeError(t, w, http.StatusUnsupportedMediaType, "office_preview_unsupported_type", f.api.homePath, tc.rel)

			// The chief's wording (S-23): the CONTENT-check failure says
			// exactly this sentence — not the extension sentence.
			require.Equal(t, officePdfContentSentence, message,
				"the content-check failure carries the chief's exact sentence (S-23, 2026-11-30)")

			after, _ := os.ReadDir(callsRoot)
			require.Equal(t, len(before), len(after),
				"no LibreOffice process was started — the check precedes any conversion attempt (D-21/FR-026)")
		})
	}

	// S-23's last clause: the two cases are NOT distinguished by any extra
	// code — the mismatch and the encrypted case answer the same envelope.
	t.Run("one code for both non-OK outcomes", func(t *testing.T) {
		f.seed(t, "fake2.docx", []byte("text again"))
		w1 := f.get(t, "fake2.docx")
		requireRouteExists(t, w1)
		w2 := f.get(t, "secret.docx")
		require.Equal(t, w1.Code, w2.Code)
		var e1, e2 generated.ErrorResponse
		require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &e1))
		require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &e2))
		require.Equal(t, *e1.Code, *e2.Code, "mismatch and encrypted answer the same code (S-23)")
		require.Equal(t, w1.Body.String(), w2.Body.String(), "and the same fixed sentence")
	})
}

// --- T-21 -------------------------------------------------------------------

func TestLibraryOfficePDF_BusySlotTimesOut504(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfStallData(t)
	f.seed(t, "second.docx", data)
	// A file WITHOUT the stall marker: the fixture converter serves it
	// immediately, which is what makes the release oracle below observable.
	f.seed(t, "quick.docx", officePdfData(t, "after release"))
	requireRouteExists(t, f.get(t, "second.docx"))

	// D-24/S-24, in bounded time. The single office slot is held while the
	// second request waits: the holder here is the test's own admission on
	// the SAME shared service the route drives (preview.Shared) — the exact
	// state a stalled conversion (or an agent's preview_document) presents to
	// a queued request; the slot is production state, the holder is
	// test-owned, and no production code changed to make this possible (PM
	// ruling on the 504/busy rows). The waiting request carries a short
	// TEST-OWNED request deadline (getWithin): the route's production
	// WithDeadline(r.Context(), …+preview.CallTimeout) inherits it unchanged,
	// Admit's queue wait fails with the inherited DeadlineExceeded, and the
	// real classification answers 504 — the queue wait is inside the budget,
	// with the same code and sentence as any other timeout and no busy code.
	svc := officePdfSharedStallOffice(t, f)

	held, err := svc.Admit(context.Background(), true)
	require.NoError(t, err, "instrument: the slot is free; the test takes it to model a busy office slot")

	w := f.getWithin(t, "second.docx", 2*time.Second)
	requireRouteExists(t, w)
	message := requireEnvelopeError(t, w, http.StatusGatewayTimeout, "office_preview_timed_out", f.api.homePath, "second.docx")
	require.Equal(t, officePdfTimeoutSentence, message,
		"a slot busy past the deadline answers the SAME 504 and fixed sentence as any other timeout (FR-009/S-24)")
	require.NotEqual(t, http.StatusTooManyRequests, w.Code,
		"there is no 429/busy code on this route (§3.2 'not adopted')")

	// The slot is released afterwards: a following conversion succeeds
	// (S-24). quick.docx carries no marker, so the stall fixture writes its
	// fake PDF as soon as the conversion starts; a LEAKED slot (a dropped
	// Release on the deadline path) would keep this request queued past the
	// 5 s budget below and fail here instead — the same leak the CHECK audit
	// caught with a dropped defer taken.Release().
	held.Release()
	follow := f.getWithin(t, "quick.docx", 5*time.Second)
	requireRouteExists(t, follow)
	require.Equal(t, http.StatusOK, follow.Code, "%s", follow.Body.String())
	require.Equal(t, "application/pdf", follow.Header().Get("Content-Type"))
	require.True(t, strings.HasPrefix(follow.Body.String(), "%PDF-"),
		"after the busy deadline the slot is released and a following conversion succeeds (S-24)")
}

// TestLibraryOfficePDF_RouteOwnsItsBudget504 guards the route's OWN 120 s
// deadline (FR-009). Every other timeout row gives the request a short
// test-owned deadline, which the route's WithDeadline inherits, so a route that
// lost its own deadline would still pass them. Here the request has NO
// deadline: the slot is held and only the route's own budget can end the wait.
// The outer guard fails the test (instead of hanging) if no answer comes.
// Real wall clock (about 120 s), so it runs in the real-program CI job only.
func TestLibraryOfficePDF_RouteOwnsItsBudget504(t *testing.T) {
	f := newOfficePdfFixture(t)
	f.seed(t, "second.docx", officePdfStallData(t))
	requireRouteExists(t, f.get(t, "second.docx"))

	svc := officePdfSharedStallOffice(t, f)
	held, err := svc.Admit(context.Background(), true)
	require.NoError(t, err, "instrument: the slot is free; the test takes it to model a busy office slot")

	start := time.Now()
	// FR-005 (epic #2035 item 7): the request is cancellable. The guard path
	// cancels while the slot is still held, waits for the handler with a
	// bounded guard, and only then releases the holder. The normal path
	// releases after the answer, as before.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/library/"+f.wsID+"/office-pdf?path="+url.QueryEscape("second.docx"), nil).WithContext(ctx)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		f.api.HandleLibrary(rec, req)
		done <- rec
	}()

	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(preview.CallTimeout + 30*time.Second):
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			held.Release()
			t.Fatalf("the handler did not return within 10s of cancel while the slot was held (FR-005)")
		}
		held.Release()
		t.Fatalf("no answer within %s: the route has lost its own %s deadline (FR-009)",
			preview.CallTimeout+30*time.Second, preview.CallTimeout)
	}
	elapsed := time.Since(start)
	held.Release()

	message := requireEnvelopeError(t, w, http.StatusGatewayTimeout, "office_preview_timed_out", f.api.homePath, "second.docx")
	require.Equal(t, officePdfTimeoutSentence, message)
	require.GreaterOrEqual(t, elapsed, preview.CallTimeout-5*time.Second,
		"the wait ran to the route's own budget, not to a shorter caller deadline")
	require.Less(t, elapsed, preview.CallTimeout+25*time.Second)
}

// --- T-22 -------------------------------------------------------------------

func TestLibraryOfficePDF_MissingRendererStillServes(t *testing.T) {
	f := newOfficePdfFixture(t)
	data := officePdfData(t, "renderer absent")
	f.seed(t, "renderer-absent.docx", data)
	requireRouteExists(t, f.get(t, "renderer-absent.docx"))

	// D-23/S-25: office registered, renderer absent. The spec's exact fixture
	// call shape: tests/officepreview.Service(t, true, false).
	svc := officepreview.Service(t, true, false)
	require.NotEqual(t, "ready", svc.ComponentStatus().Renderer,
		"instrument: the renderer component is absent in this fixture")
	require.Equal(t, "ready", svc.ComponentStatus().Office)
	officePdfUseShared(t, svc)

	w := f.get(t, "renderer-absent.docx")
	requireRouteExists(t, w)
	require.Equal(t, http.StatusOK, w.Code,
		"a missing renderer must not fail this route — only the Office component matters (FR-027/S-25)")
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
	require.True(t, strings.HasPrefix(w.Body.String(), "%PDF-"))
}
