package gateway

// Gate fix round — epic #2034 landing 1, the two findings the round exists
// for, both on the office-PDF Library route (spec
// docs/internal/specs/office-library-pdf-route-spec.md §3.1-§3.2, §4.4,
// FR-002/FR-026; the round's gate reports in
// /workspace/.cache/tmp/g3j0/review-2034-gate/).
//
// TestLibraryOfficePDF_ResponseDeliveredPastWriteDeadline (silent-failure
// finding 1, lead-verified): the production gateway server arms
// WriteTimeout 30 s at header read (pkg/channels/manager.go::SetupHTTPServer),
// and nothing moves it for a GET — waitsForReload answers false for GET, and
// handleLibraryOfficePDF does all of its work, including a conversion of up
// to preview.CallTimeout (120 s), BEFORE its first write. A conversion past
// 30 s therefore dies as a dropped connection at the handler's late write:
// the SPA's fetch rejects with a network error, and neither the 200 PDF nor
// the fixed 504 sentence can leave the server. This suite proves DELIVERY on
// a REAL http.Server (httptest.NewUnstartedServer with Config.WriteTimeout
// armed — net/http arms it at header read, exactly as production arms it) at
// compressed scale: WriteTimeout 1 s, conversion 2.1 s (success row) and a
// 3 s conversion deadline (504 row, the test-owned parent-deadline stand-in
// for preview.CallTimeout — the same accepted pattern as getWithin on the
// recorder path). RED today, reason named in the assertions: the client
// receives a network error (EOF / connection reset) instead of the response.
//
// TestLibraryOfficePDF_NoProcessStartsForInvalidContent (test-analysis
// finding 2): T-20's "no LibreOffice process started" claim was inferred
// from a scratch-folder COUNT, which a completed conversion also satisfies
// (call.finish removes the folder, scratch_anchor removes the call folder) —
// a convert-then-415 change would pass every T-20 assertion. The claim is
// now PROVEN: a live-attempt watcher plus a valid-input positive control on
// the same fixture, then zero observed attempts for the three malformed
// inputs, with T-20's exact status/code/sentence checks retained. No
// production seam was invented (the watcher reads only the test's own
// preview-calls root; the always-stall fixture is tests/officepreview, the
// PM-ruled test-only fixture home).
//
// Every expected value traces to the spec or to a lead-verified finding —
// none to observed output.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

// --- shared helpers ----------------------------------------------------------

// officePdfRealServer starts a REAL http.Server over the production library
// dispatch (HandleLibrary — the same entry libGet and the recorder suite
// drive; the upload-auth and rate-limit middleware are skipped as orthogonal
// to delivery mechanics, which is what this suite proves) with the server's
// WriteTimeout armed. within > 0 additionally gives every request a
// TEST-OWNED server-side deadline — the compressed stand-in for the route's
// production WithDeadline(r.Context(), time.Now().Add(preview.CallTimeout)),
// which inherits the parent deadline unchanged (the same accepted pattern as
// getWithin; no production seam was added or is wanted).
func officePdfRealServer(t *testing.T, f *officePdfFixture, writeTimeout, within time.Duration) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/library/", func(w http.ResponseWriter, r *http.Request) {
		if within > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), within)
			defer cancel()
			r = r.WithContext(ctx)
		}
		f.api.HandleLibrary(w, r)
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.WriteTimeout = writeTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// officePdfGetLive sends the route request from a real HTTP client over the
// server's loopback socket. The RED reason is named here: a failure of the
// request itself is the dropped connection of silent-failure finding 1, not
// a fixture problem.
func officePdfGetLive(t *testing.T, srv *httptest.Server, wsID, rel string) *http.Response {
	t.Helper()
	client := srv.Client()
	client.Timeout = 30 * time.Second
	resp, err := client.Get(srv.URL + "/api/v1/library/" + wsID + "/office-pdf?path=" + url.QueryEscape(rel))
	require.NoError(t, err,
		"RED reason (silent-failure finding 1): net/http dropped the connection at the handler's late write — the server's WriteTimeout arms at header read and nothing moves it for this GET, so the client saw a network error instead of the response the route wrote; expected the delivered response (spec §3.1/§4.4)")
	return resp
}

// officePdfSharedSlowOffice publishes a shared service whose office component
// is the tests/officepreview SLOW fixture (slow.go): registered,
// fingerprinted, resolving "ready". marker non-empty stalls only marker
// input; an EMPTY marker stalls on EVERY input (the zero-start detector
// rows). The stall is bounded: after it the fixture writes a fake PDF, so a
// stalled-then-succeeding conversion is reachable in bounded time.
func officePdfSharedSlowOffice(t *testing.T, f *officePdfFixture, marker string, stall time.Duration) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(f.api.homePath)
	require.NoError(t, err)
	self, err := os.Executable()
	require.NoError(t, err)
	root := filepath.Join(officepreview.OwnRoot(t), "office-gw-slow")
	officepreview.SlowOffice(t, resolved, root, marker, stall)
	svc, err := preview.New(preview.Config{Home: resolved, Self: self, Resolver: &component.Resolver{Home: resolved, Executable: self}})
	require.NoError(t, err)
	require.Equal(t, "ready", svc.ComponentStatus().Office,
		"instrument: the slow fixture must resolve so the conversion step is really reached")
	officePdfUseShared(t, svc)
}

// --- silent-failure finding 1: delivery past the server write deadline -------

func TestLibraryOfficePDF_ResponseDeliveredPastWriteDeadline(t *testing.T) {
	t.Run("a conversion that outlasts the write deadline still delivers the 200 PDF", func(t *testing.T) {
		f := newOfficePdfFixture(t)
		// The marker input stalls the fixture converter ~2 s, then it succeeds
		// and caches — the finding's success path: the handler writes its 200
		// (and the whole PDF body) well after the write deadline expired.
		f.seed(t, "slow-success.docx", officePdfStallData(t))
		officePdfSharedSlowOffice(t, f, officepreview.OfficeStallMarker, 2500*time.Millisecond)
		srv := officePdfRealServer(t, f, 1*time.Second, 0)

		resp := officePdfGetLive(t, srv, f.wsID, "slow-success.docx")
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode,
			"the conversion finished past the server's WriteTimeout — the client must still receive the delivered 200 and its PDF body, never a dropped connection (spec §3.1/FR-002; silent-failure finding 1)")
		require.Equal(t, "application/pdf", resp.Header.Get("Content-Type"),
			"the delivered success is the route's fixed declared type (FR-002)")
		require.True(t, strings.HasPrefix(string(body), "%PDF-"),
			"the delivered body is the converted PDF, delivered whole (FR-002)")
	})

	t.Run("the 504 sentence is delivered past the write deadline", func(t *testing.T) {
		f := newOfficePdfFixture(t)
		// The forever-stall fixture (stall.go) is killed by the request's
		// 3 s test-owned deadline; the handler then writes the 504 envelope —
		// two seconds after the 1 s write deadline expired. This is the
		// finding's "the sentence cannot leave this server" row.
		f.seed(t, "stalled-504.docx", officePdfStallData(t))
		officePdfSharedStallOffice(t, f)
		srv := officePdfRealServer(t, f, 1*time.Second, 3*time.Second)

		resp := officePdfGetLive(t, srv, f.wsID, "stalled-504.docx")
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusGatewayTimeout, resp.StatusCode,
			"the 504 must be DELIVERED even though its conversion ran well past the WriteTimeout — the person's card needs the server's sentence, not a network error (spec §3.2/§4.4; silent-failure finding 1)")
		var response generated.ErrorResponse
		require.NoError(t, json.Unmarshal(body, &response), "the delivered 504 carries the error envelope")
		require.NotNil(t, response.Code)
		require.Equal(t, "office_preview_timed_out", *response.Code,
			"the envelope code arrives at the client (FR-004)")
		require.Equal(t, officePdfTimeoutSentence, response.Error,
			"the ONE fixed 504 sentence arrives verbatim (§3.2; the same sentence the SPA card test pins)")
	})
}

// --- test-analysis finding 2: the zero-start claim becomes provable -----------

// officeAttemptWatcher counts OBSERVATIONS of a live conversion attempt: any
// call folder directly under the preview-calls root while it runs. A call
// folder is created BEFORE the converter starts (newCall precedes the spawn),
// so folder presence is a strictly stronger signal than a running process:
// it fires on any ConvertOffice attempt, including one that dies before its
// process does. The always-stall fixture keeps every attempt's folder alive
// for the full stall, so an attempt can never hide between two polls — that
// is what turns "no attempt" into a provable claim. The old scratch-folder
// COUNT could not: a completed conversion removes its folder, ending with
// the same count as no conversion (test-analysis finding 2). The counts live
// in the TEST process, so scratch cleanup cannot un-see them.
type officeAttemptWatcher struct {
	root     string
	stop     chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	polls    int
	attempts int
}

func startOfficeAttemptWatcher(t *testing.T, root string) *officeAttemptWatcher {
	t.Helper()
	w := &officeAttemptWatcher{root: root, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for {
			select {
			case <-w.stop:
				return
			default:
			}
			w.poll()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	return w
}

func (w *officeAttemptWatcher) poll() {
	live := 0
	if entries, err := os.ReadDir(w.root); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				live++
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.polls++
	if live > 0 {
		w.attempts++
	}
}

func (w *officeAttemptWatcher) result() (polls, attempts int) {
	close(w.stop)
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.polls, w.attempts
}

func officePdfLiveCallFolders(t *testing.T, root string) int {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	live := 0
	for _, e := range entries {
		if e.IsDir() {
			live++
		}
	}
	return live
}

// officePdfAttemptObserved drives one office-route request with the watcher
// running over the whole request window.
func officePdfAttemptObserved(t *testing.T, f *officePdfFixture, callsRoot, rel string, within time.Duration) (attempts, polls int, resp *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, 0, officePdfLiveCallFolders(t, callsRoot), "instrument: the calls root starts clean for this row")
	watch := startOfficeAttemptWatcher(t, callsRoot)
	resp = f.getWithin(t, rel, within)
	polls, attempts = watch.result()
	return attempts, polls, resp
}

func TestLibraryOfficePDF_NoProcessStartsForInvalidContent(t *testing.T) {
	f := newOfficePdfFixture(t)
	callsRoot := filepath.Join(f.api.homePath, "tmp", "preview-calls")
	require.NoError(t, os.MkdirAll(callsRoot, 0o700))
	// The ALWAYS-stall fixture (empty marker): any conversion attempt — the
	// current code's or a future change's — holds its call folder and its
	// stalled process for the full stall, which is what makes the
	// zero-attempt rows below provable (tests/officepreview/slow.go; the
	// PM-ruled test-only fixture home, no production change).
	officePdfSharedSlowOffice(t, f, "", 300*time.Second)

	// Positive control (the detector's proof, on the same fixture): a VALID
	// input really reaches the conversion, and the watcher sees it. The
	// always-stall converter runs until the request's own deadline kills it,
	// so the answer is the 504 the route maps a conversion timeout to (§4.4).
	t.Run("detector proof: a real conversion attempt is observed", func(t *testing.T) {
		f.seed(t, "control.docx", officePdfData(t, "positive control"))
		attempts, polls, resp := officePdfAttemptObserved(t, f, callsRoot, "control.docx", 3*time.Second)
		message := requireEnvelopeError(t, resp, http.StatusGatewayTimeout, "office_preview_timed_out", f.api.homePath, "control.docx")
		require.Equal(t, officePdfTimeoutSentence, message,
			"instrument: the control's conversion really ran to its deadline (the component is used, never short-circuited)")
		require.Equal(t, 0, officePdfLiveCallFolders(t, callsRoot),
			"instrument: the attempt's folder is cleaned up after the request — a folder COUNT after the fact cannot distinguish a conversion from no conversion (the gap this test closes)")
		require.Greater(t, polls, 0, "instrument: the watcher polled during the request window")
		require.Greater(t, attempts, 0,
			"the watcher must observe a live attempt while a conversion really runs — without this proof the zero rows below would say nothing (FR-026)")
	})

	// D-21's three malformed/encrypted rows (S-23), with T-20's exact
	// status/code/sentence checks retained and the zero-attempt claim PROVEN:
	// a future change that converts first would hold the always-stall
	// converter's call folder for the full 300 s stall and be caught by the
	// watcher, no matter how thoroughly it cleans up afterwards.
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
			attempts, _, resp := officePdfAttemptObserved(t, f, callsRoot, tc.rel, 5*time.Second)
			message := requireEnvelopeError(t, resp, http.StatusUnsupportedMediaType, "office_preview_unsupported_type", f.api.homePath, tc.rel)
			require.Equal(t, officePdfContentSentence, message,
				"the content-check failure carries the chief's exact sentence (S-23, 2026-11-30) — retained from T-20")
			require.Equal(t, 0, attempts,
				"no conversion attempt happened for content that is not what its extension claims — the check must precede any process start (FR-026/S-23/D-21); a convert-first change holds the always-stall converter's call folder for the full stall and is caught here")
		})
	}
}
