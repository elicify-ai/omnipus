package gateway

// browser_sessions_seams_test.go — the product seams the lane C RED pack's
// BLOCKED rows wait for (epic #1096, signed-in-browsers-spec.md).
//
// RED (2026-12-19, commit d951a24050): every var below is nil on release, so
// each seam-dependent row dies at its nil check with
// t.Fatal("BLOCKED: <seam> not implemented on release - spec <ref>") — never
// t.Skip. The row's full assertion body sits below its nil check and runs
// the moment the builder assigns the real product seam.
//
// Builder contract (CA ruling 22:42Z): the green change edits ONLY the
// assignment of these vars — nil becomes the real product seam, each one a
// test-only hook following the existing Set…ForTest pattern
// (rest_channels_outbound_guard.go::SetOutboundGuardTransformForTest); no
// production path sets them (FR-099). The checker diffs every seam-dependent
// test byte for byte between red and green; any other change to those tests
// is a BLOCK. If a signature cannot be satisfied, the builder stops and asks
// the Chief Architect. Every stop is idempotent.
//
// Every signature is product-implementable on purpose — all parameter and
// result types are primitives, stdlib types or function values — because
// production files cannot construct or reference types declared in a
// _test.go file. The test-side wrappers below (laneCArmedWriteFail,
// laneCTryLogin, laneCListedIDs) turn those primitive seams into the
// per-test controls the rows read.

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// laneCBrowserSessionsWriteFailSeam is the FR-099 write-failure seam ("a
// test-only hook, following the existing Set…ForTest pattern … makes the
// write of browser_sessions.json fail and records each attempted write,
// leaving config.json writes alone"). The product calls fail() once before
// every attempt to write browser_sessions.json; when fail returns true that
// write fails as if the disk refused it. config.json writes are never
// affected. stop disarms the hook.
var laneCBrowserSessionsWriteFailSeam func(fail func() bool) (stop func()) // = nil until the builder adds the product seam

// laneCBrowserSessionsWriteBarrierSeam is FR-099's second hook ("a second
// hook holds a write at a barrier", order 13): the product calls hold() when
// a browser_sessions.json write reaches the barrier and blocks that write on
// the returned channel until the test closes it, then completes the write.
// stop disarms the hook.
var laneCBrowserSessionsWriteBarrierSeam func(hold func() <-chan struct{}) (stop func()) // = nil until the builder adds the product seam

// laneCConfigWriteBarrierSeam holds a config.json writer at a barrier (the
// "No config.json writer can bring a removed sign-in back" scenario, order
// 10). writer names the writer ("searxng-repair" — the config watcher's
// reload with the SearXNG repair — or "web-search-roles" — the reload's
// web-search role migration). Arming writes the field that writer rewrites
// into home's config.json (the scenario's Given: "config.json holding a
// field that <writer> rewrites"); that change is what the config watcher
// reloads on. The product calls hold() when that writer has read config.json
// and is paused before it writes, blocking the writer on the returned
// channel; after the released write completes (saved or failed) the product
// calls done() once. stop disarms the hook.
var laneCConfigWriteBarrierSeam func(home, writer string, hold func() <-chan struct{}, done func()) (stop func()) // = nil until the builder adds the product seam

// laneCSocketRegistrationBarrierSeam pauses a WebSocket registration between
// authentication and registration (D-6 row 9 / FR-095). path names the
// socket route ("/api/v1/chat/ws" or "/api/v1/browser/ws"); the product
// calls hold() when the next upgrade on that path has passed authentication,
// blocking it before registration on the returned channel. stop disarms.
var laneCSocketRegistrationBarrierSeam func(path string, hold func() <-chan struct{}) (stop func()) // = nil until the builder adds the product seam

// laneCPreviewPublishBarrierSeam pauses a grant mint between authentication
// and publication (order 15 / FR-095, "A preview mint racing the end is
// refused"): the product calls hold() when the next preview, mail-preview or
// attachment mint has passed authentication, blocking it before it publishes
// the grant; when the released mint finishes, done(published) reports
// whether it published a grant — false is the spec's "no grant for B exists
// in any of the three stores". stop disarms the hook.
var laneCPreviewPublishBarrierSeam func(hold func() <-chan struct{}, done func(published bool)) (stop func()) // = nil until the builder adds the product seam

// laneCRegistryLockBarrierSeam is the FR-091 registry-lock barrier (C-1
// "Ending is ordered" item 2, R3-CRIT-001). operation is "sign-in" or
// "password-change"; the product calls hold() when the NEXT operation of
// that kind holds the session registry lock (its password check done, before
// it publishes, ends sign-ins or writes any file) and blocks it on the
// returned channel — the test stages the other operation while the lock is
// held. stop disarms the hook.
var laneCRegistryLockBarrierSeam func(operation string, hold func() <-chan struct{}) (stop func()) // = nil until the builder adds the product seam

// laneCRegistryLockHookSeam is the lock-hook instrument the socket scenario
// names ("lock hooks record every registry-lock acquisition with its
// goroutine", order 13, Chief Architect checkpoint-1 R4-MAJ-001). While
// armed, the product calls record(goroutine, site) for EVERY acquisition of
// the session registry lock: goroutine is the product's classification of
// the acquiring goroutine ("socket-io" for socket-I/O goroutines, "request"
// for the HTTP request path, …) and site names the acquisition site. The
// rows assert no recorded acquisition carries "socket-io". stop disarms.
var laneCRegistryLockHookSeam func(record func(goroutine, site string)) (stop func()) // = nil until the builder adds the product seam

// laneCArmedWriteFail arms laneCBrowserSessionsWriteFailSeam for one subtest
// and returns its control. The caller must have checked the seam is non-nil
// first (each row's BLOCKED nil check). The disarm is registered with
// t.Cleanup.
func laneCArmedWriteFail(t *testing.T) *laneCWriteFailControl {
	t.Helper()
	c := &laneCWriteFailControl{}
	stop := laneCBrowserSessionsWriteFailSeam(func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.attempts++
		return c.failing
	})
	t.Cleanup(stop)
	return c
}

// laneCWriteFailControl is the test-side control of one armed FR-099
// write-failure seam.
type laneCWriteFailControl struct {
	mu       sync.Mutex
	failing  bool
	attempts int
}

// setFailing flips the seam's failure (false = "the seam cleared", row 14).
func (c *laneCWriteFailControl) setFailing(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failing = v
}

// Attempts reports how many browser_sessions.json write attempts the seam
// has seen since it was armed (FR-099: "records each attempted write").
func (c *laneCWriteFailControl) Attempts() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.attempts
}

// laneCLoginAttempt is one POST /auth/login answer: the status, the body and
// the browser carrying whatever cookies the answer set. Unlike laneCLogin it
// asserts nothing — the rows own their expected status.
type laneCLoginAttempt struct {
	status  int
	body    string
	browser *laneCBrowser
}

// laneCTryLogin posts a login for laneCUsername with laneCPassword without
// asserting the answer.
func laneCTryLogin(t *testing.T, srv *httptest.Server) *laneCLoginAttempt {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	b := &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	res := b.raw(http.MethodPost, "/api/v1/auth/login",
		map[string]any{"username": laneCUsername, "password": laneCPassword})
	defer res.Body.Close()
	att := &laneCLoginAttempt{status: res.StatusCode, body: laneCReadBody(t, res), browser: b}
	for _, c := range res.Cookies() {
		switch c.Name {
		case laneCSessionCookie:
			b.session = c.Value
		case laneCCSRFCookie, middleware.CSRFCookieName:
			b.csrf = c.Value
		}
	}
	return att
}

// laneCListedIDs lists b's signed-in browsers and returns their ids.
func laneCListedIDs(t *testing.T, b *laneCBrowser) []string {
	t.Helper()
	rows := laneCListSessions(t, b)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if id, _ := row["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
