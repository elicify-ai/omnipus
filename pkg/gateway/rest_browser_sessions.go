// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, docs/internal/specs/signed-in-browsers-spec.md):
// the three /auth/browser-sessions routes, the request-scoped browser
// sign-in, and the preview-grant identity every end cause revokes.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

const (
	browserSessionsPath          = "/api/v1/auth/browser-sessions"
	browserSessionsItemPrefix    = browserSessionsPath + "/"
	browserSessionsSignOutOthers = browserSessionsPath + "/sign-out-others"
)

// browserSessionContextKey carries the *middleware.BrowserSessionMatch of a
// request authenticated by the session cookie. Absent on a bearer request,
// even one that also carries the cookie (FR-081).
type browserSessionContextKey struct{}

func withBrowserSession(ctx context.Context, m *middleware.BrowserSessionMatch) context.Context {
	if m == nil {
		return ctx
	}
	return context.WithValue(ctx, browserSessionContextKey{}, m)
}

// browserSessionFromContext returns the browser sign-in that authenticated
// the request, or nil.
func browserSessionFromContext(ctx context.Context) *middleware.BrowserSessionMatch {
	m, _ := ctx.Value(browserSessionContextKey{}).(*middleware.BrowserSessionMatch)
	return m
}

// browserPreviewKey is the preview-grant identity of a browser sign-in
// (C-1 "One browser identity"): the non-secret id, never the cookie.
func browserPreviewKey(id string) string { return "browser:" + id }

// browserSessionOwners holds, per restAPI (one per gateway; a new gateway on
// the same home is what a restart is), the once that opens the process
// session store for it. Concurrent first callers wait for that open.
var browserSessionOwners sync.Map // *restAPI -> *sync.Once

// browserSessions returns the session store, opening it for this gateway on
// first use: bound to $OMNIPUS_HOME/browser_sessions.json (CA ruling
// 2026-12-03), with this gateway's preview-grant revoker (FR-092) and audit
// log (FR-088). Safe to call on every request.
func (a *restAPI) browserSessions() *middleware.BrowserSessionStore {
	store := middleware.BrowserSessions
	if a == nil {
		return store
	}
	once, _ := browserSessionOwners.LoadOrStore(a, &sync.Once{})
	once.(*sync.Once).Do(func() {
		users := func() []config.UserConfig {
			if a.agentLoop == nil {
				return nil
			}
			return a.agentLoop.GetConfig().Gateway.Users
		}
		path := filepath.Join(a.homePath, config.BrowserSessionsFileName)
		if err := store.Open(a, path, users); err != nil {
			// FR-100: logged with the path and the kind of problem only; the
			// set starts empty and the old single-slot sign-in is not migrated.
			slog.Error("auth: the browser sign-in file could not be read; every browser has to sign in "+
				"again, and the next sign-in replaces the file", "error", err)
		}
		store.AddRevoker(func(id string) {
			a.revokePreviewGrantsForKey(browserPreviewKey(id))
		})
		store.SetAuditHook(a.auditBrowserSessionEvent)
	})
	return store
}

// revokePreviewGrantsForKey revokes every grant of one session key in all
// three preview stores.
func (a *restAPI) revokePreviewGrantsForKey(key string) {
	if key == "" {
		return
	}
	if store := a.previewTokenStore(); store != nil {
		store.InvalidateSession(key)
	}
	if store := a.mailPreviewTokenStoreOf(); store != nil {
		store.invalidateSession(key)
	}
	if grants := a.mailAttachmentTokens.Load(); grants != nil {
		grants.revokeSession(key)
	}
}

// refuseMintOfEndedBrowser closes the race between a preview mint and the
// end of the sign-in that minted it (FR-095). It runs AFTER the grant is
// published: End marks the id ended before it revokes, so either End's
// revocation saw the grant, or this check sees the end, revokes the grant
// itself and answers 401. Returns true when the response was written.
func (a *restAPI) refuseMintOfEndedBrowser(w http.ResponseWriter, r *http.Request) bool {
	m := browserSessionFromContext(r.Context())
	if m == nil {
		return false
	}
	if !a.browserSessions().IsEnded(m.ID) && middleware.BrowserSessionNow().Before(m.ExpiresAt) {
		return false
	}
	a.revokePreviewGrantsForKey(browserPreviewKey(m.ID))
	jsonErr(w, http.StatusUnauthorized, "this browser's sign-in has ended")
	return true
}

// registerBrowserSessionRoutes opens the session store and registers the
// three routes behind withAuth and RequirePersonSession (FR-080), in both
// auth modes.
func (a *restAPI) registerBrowserSessionRoutes(cm httpHandlerRegistrar) {
	a.browserSessions()
	cm.RegisterHTTPHandler(browserSessionsPath,
		a.withAuth(middleware.RequirePersonSession(a.HandleListBrowserSessions)))
	cm.RegisterHTTPHandler(browserSessionsItemPrefix,
		a.withAuth(middleware.RequirePersonSession(a.handleBrowserSessionItem)))
}

// handleBrowserSessionItem routes /auth/browser-sessions/{id} and
// /auth/browser-sessions/sign-out-others.
func (a *restAPI) handleBrowserSessionItem(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == browserSessionsSignOutOthers {
		a.HandleSignOutOtherBrowsers(w, r)
		return
	}
	a.HandleEndBrowserSession(w, r)
}

// sessionUsername returns the signed-in account's name.
func sessionUsername(r *http.Request) (string, bool) {
	u, _ := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if u == nil || u.Username == "" {
		return "", false
	}
	return u.Username, true
}

// browserSessionLive reports whether a stored entry is a live sign-in at
// now: not ended in this process and not past its 24 hours.
func browserSessionLive(store *middleware.BrowserSessionStore, e config.BrowserSessionEntry, now time.Time) bool {
	return !e.ExpiredAt(now) && !store.IsEnded(e.ID)
}

// HandleListBrowserSessions handles GET /api/v1/auth/browser-sessions.
func (a *restAPI) HandleListBrowserSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	username, ok := sessionUsername(r)
	if !ok {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	store := a.browserSessions()
	sessions := store.Sessions(username)
	currentID := ""
	if m := browserSessionFromContext(r.Context()); m != nil {
		currentID = m.ID
	}
	now := middleware.BrowserSessionNow()
	rows := make([]gen.BrowserSession, 0, len(sessions))
	for _, e := range sessions {
		if !browserSessionLive(store, e, now) {
			continue
		}
		rows = append(rows, browserSessionRow(store, e, e.ID == currentID))
	}
	sortBrowserSessionRows(rows)
	if len(rows) > config.MaxBrowserSessions {
		// Never more than the cap on the wire (contract maxItems); the set
		// itself is capped at admission, so this only trims a hand-edited file.
		slog.Warn("auth: browser sign-in set over its cap; listing the first entries",
			"count", len(rows), "cap", config.MaxBrowserSessions)
		rows = rows[:config.MaxBrowserSessions]
	}
	// The generated list inlines its item type (oapi-codegen does so for a
	// $ref inside a schema file); copy the rows field by field. Never null.
	list := gen.BrowserSessionList{
		MaxSessions: config.MaxBrowserSessions,
		Sessions: make([]struct {
			Current    bool                                     `json:"current"`
			DeviceKind gen.BrowserSessionListSessionsDeviceKind `json:"device_kind"`
			ExpiresAt  time.Time                                `json:"expires_at"`
			Id         string                                   `json:"id"`
			Label      string                                   `json:"label"`
			LastUsedAt *time.Time                               `json:"last_used_at,omitempty"`
			SignedInAt time.Time                                `json:"signed_in_at"`
		}, len(rows)),
	}
	for i, row := range rows {
		item := &list.Sessions[i]
		item.Current = row.Current
		item.DeviceKind = gen.BrowserSessionListSessionsDeviceKind(row.DeviceKind)
		item.ExpiresAt = row.ExpiresAt
		item.Id = row.Id
		item.Label = row.Label
		item.LastUsedAt = row.LastUsedAt
		item.SignedInAt = row.SignedInAt
	}
	jsonOK(w, list)
}

// sortBrowserSessionRows puts rows in the BrowserSessionList order: the
// current sign-in, then by last use (newest first, rows without one after),
// ties by sign-in time (newest first), then by id.
func sortBrowserSessionRows(rows []gen.BrowserSession) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Current != b.Current {
			return a.Current
		}
		if (a.LastUsedAt == nil) != (b.LastUsedAt == nil) {
			return a.LastUsedAt != nil
		}
		if a.LastUsedAt != nil && !a.LastUsedAt.Equal(*b.LastUsedAt) {
			return a.LastUsedAt.After(*b.LastUsedAt)
		}
		if !a.SignedInAt.Equal(b.SignedInAt) {
			return a.SignedInAt.After(b.SignedInAt)
		}
		return a.Id < b.Id
	})
}

// browserSessionRow renders one stored entry for the wire. It never carries
// the hash. last_used_at is absent when the sign-in has not been used since
// the gateway started (Q113 B).
func browserSessionRow(store *middleware.BrowserSessionStore, e config.BrowserSessionEntry, current bool) gen.BrowserSession {
	issued, _ := e.IssuedTime() // unexpired entries have a parseable issue time
	exp, _ := e.ExpiresAt()
	label, kind := e.Label, e.DeviceKind
	if l, k, ok := store.Label(e.ID); ok {
		label, kind = l, k
	}
	if label == "" {
		label = config.UnknownBrowserLabel
	}
	if kind == "" {
		kind = config.DeviceKindUnknown
	}
	row := gen.BrowserSession{
		Id:         e.ID,
		Label:      label,
		DeviceKind: gen.BrowserSessionDeviceKind(kind),
		SignedInAt: issued.UTC(),
		ExpiresAt:  exp.UTC(),
		Current:    current,
	}
	if t, ok := store.LastUse(e.ID); ok {
		used := t.UTC()
		row.LastUsedAt = &used
	}
	return row
}

// The fixed answers of the three routes (C-1 error table).
const (
	browserSessionNotFoundCode     = "browser_session_not_found"
	browserSessionNotFoundMessage  = "no signed-in browser with this id"
	browserSessionIsCurrentCode    = "browser_session_is_current"
	browserSessionIsCurrentMessage = "this is the browser you are using; use sign out instead"
	browserSessionRequiredCode     = "browser_session_required"
	browserSessionRequiredMessage  = "only a signed-in browser can sign out other browsers"
	browserSessionNotSavedMessage  = "Signed out, but the change could not be saved"
)

// writeBrowserSessionNotSaved answers the plain 500 of an end whose write
// failed (CA checkpoint 1): the sign-ins are ended and refused; the store
// already logged the error.
func writeBrowserSessionNotSaved(w http.ResponseWriter) {
	jsonErr(w, http.StatusInternalServerError, browserSessionNotSavedMessage)
}

// HandleEndBrowserSession handles DELETE /api/v1/auth/browser-sessions/{id}.
func (a *restAPI) HandleEndBrowserSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	username, ok := sessionUsername(r)
	if !ok {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	store := a.browserSessions()
	sessions := store.Sessions(username)
	id := strings.TrimPrefix(r.URL.Path, browserSessionsItemPrefix)
	if cur := browserSessionFromContext(r.Context()); cur != nil && cur.ID == id {
		jsonErrCode(w, http.StatusConflict, browserSessionIsCurrentMessage, browserSessionIsCurrentCode)
		return
	}
	idx := -1
	if config.ValidBrowserSessionID(id) {
		idx = config.FindBrowserSession(sessions, id)
	}
	// One 404 for unknown, malformed, ended and expired ids.
	if idx < 0 || !browserSessionLive(store, sessions[idx], middleware.BrowserSessionNow()) {
		jsonErrCode(w, http.StatusNotFound, browserSessionNotFoundMessage, browserSessionNotFoundCode)
		return
	}
	if err := store.EndAndSave(username, []string{id}, middleware.EndCauseEnd); err != nil {
		writeBrowserSessionNotSaved(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleSignOutOtherBrowsers handles POST
// /api/v1/auth/browser-sessions/sign-out-others.
func (a *restAPI) HandleSignOutOtherBrowsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	username, ok := sessionUsername(r)
	if !ok {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	store := a.browserSessions()
	sessions := store.Sessions(username)
	cur := browserSessionFromContext(r.Context())
	if cur == nil {
		jsonErrCode(w, http.StatusConflict, browserSessionRequiredMessage, browserSessionRequiredCode)
		return
	}
	now := middleware.BrowserSessionNow()
	var others []string
	for _, e := range sessions {
		if e.ID == cur.ID || !browserSessionLive(store, e, now) {
			continue
		}
		others = append(others, e.ID)
	}
	if err := store.EndAndSave(username, others, middleware.EndCauseSignOutOthers); err != nil {
		writeBrowserSessionNotSaved(w)
		return
	}
	jsonOK(w, gen.BrowserSessionsSignOutOthersResponse{Ended: len(others)})
}

// auditBrowserSessionEvent writes one sign-in audit entry through the
// gateway auditor (FR-088): the event, the account and the sign-in id, and
// for an end its cause and whether its removal was saved. Never a cookie
// value, hash or User-Agent. Without an auditor nothing is written; a failed
// write is logged, never returned.
func (a *restAPI) auditBrowserSessionEvent(e middleware.BrowserSessionAuditEvent) {
	if a.auditor == nil {
		return
	}
	details := map[string]any{"sign_in_id": e.ID}
	if e.Event == middleware.BrowserSignInEndedEvent {
		details["cause"] = string(e.Cause)
		details["saved"] = e.Saved
	}
	if err := a.auditor.Log(&audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     e.Event,
		Decision:  audit.DecisionAllow,
		User:      e.Username,
		Details:   details,
	}); err != nil {
		slog.Warn("auth: browser sign-in audit write failed", "event", e.Event, "error", err)
	}
}

// stripAccountCredentialsForWire removes, from every gateway.users[] entry
// of a config map about to be served, every sign-in field and bcrypt hash
// (#1096 FR-089): a hand-written sessions[] (sign-ins live in their own
// file), the old single-slot fields, and each bearer-token entry's hash. The keyword redaction in
// redactSensitiveFields does not reach these (their key names hold no
// keyword, or the value is an array), and they are credential material, not
// settings. Writes to gateway.users stay refused (blockedPaths).
func stripAccountCredentialsForWire(m map[string]any) {
	gw, ok := m["gateway"].(map[string]any)
	if !ok {
		return
	}
	users, ok := gw["users"].([]any)
	if !ok {
		return
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		delete(um, "sessions")
		delete(um, "session_token_hash")
		delete(um, "session_issued_at")
		if tokens, ok := um["tokens"].([]any); ok {
			for _, t := range tokens {
				if tm, ok := t.(map[string]any); ok {
					delete(tm, "hash")
				}
			}
		}
	}
}

// browserSessionClosedReason is the close-frame text of a socket whose
// sign-in ended (C-1 item 5). The close code is the same policy violation
// (1008) every WebSocket auth refusal uses, which the SPA turns into the
// sign-in screen (src/lib/ws.ts, src/lib/browserLiveWs.ts), unlike an
// ordinary transport drop it reconnects after.
const browserSessionClosedReason = "sign-in ended"

// browserSignInEndedMessage is the message of the error frame a socket of an
// ended sign-in gets, at the handshake and on an established socket alike.
const browserSignInEndedMessage = "This browser's sign-in has ended."

// browserSignInEndedRefusal is the refusal an ended sign-in's socket gets:
// the generated error frame, then close code 1008 (FR-084).
var browserSignInEndedRefusal = wsAuthRefusal{
	userMessage: browserSignInEndedMessage,
	closeReason: browserSessionClosedReason,
	code:        "browser_sign_in_ended",
}

// browserSignInEndedWriteWait bounds the two terminal writes together (the
// error frame, then close 1008) once a socket's writer reads the close
// request. With the write in progress bounded by wsWriteWait (10 s) and
// the once-a-second expiry check, a socket is closed within 15 s of the end
// (C-1 item 5, CA checkpoint 1).
const browserSignInEndedWriteWait = 2 * time.Second

// Points at which browserSignInAdmitHook runs.
const (
	// browserSignInAdmitSocket: a WebSocket upgrade authenticated by the
	// sign-in, before its socket is registered (FR-095, order 14).
	browserSignInAdmitSocket = "socket_register"
	// browserSignInAdmitPreviewMint: a preview mint authenticated by the
	// sign-in, before its grant is published (FR-095 item 6, order 15).
	browserSignInAdmitPreviewMint = "preview_mint"
)

// browserSignInAdmitHook, when set, runs after a request has been
// authenticated by a browser sign-in and before that sign-in's socket is
// registered or its preview grant is published — the window a concurrent
// end must win (spec FR-095, "A socket registration racing the end is
// refused" and "A preview mint racing the end is refused"). point is one of
// the browserSignInAdmit* constants, signInID the sign-in's id (never a
// cookie value). A test may block in it; it holds no lock. A var only so
// tests can drive that window; always nil in production.
var browserSignInAdmitHook func(point, signInID string)

// admitBrowserSessionSocket registers a socket authenticated by a browser
// sign-in, re-checking the published sign-in set under the socket registry
// lock (FR-095). closeFn is the socket's close handle for any later end
// cause: called at most once, with a store lock held, so it must not block
// and must not write to the connection (FR-084). m nil (bearer or frame
// auth) admits with nothing to register. ok false: the socket was refused
// at the handshake with the error frame and 1008 here (no writer runs yet,
// so this is the one place the direct writers are used) and the caller must
// return.
func admitBrowserSessionSocket(
	scope string, conn *websocket.Conn, m *middleware.BrowserSessionMatch, closeFn func(),
) (unregister func(), ok bool) {
	if m == nil {
		return func() {}, true
	}
	if hook := browserSignInAdmitHook; hook != nil {
		hook(browserSignInAdmitSocket, m.ID)
	}
	unregister, ok = middleware.BrowserSessions.RegisterSocket(m.ID, m.User.Username, m.ExpiresAt, closeFn)
	if !ok {
		refuseWSAuth(scope, conn, nil, nil, browserSignInEndedRefusal, nil)
		return func() {}, false
	}
	return unregister, true
}

// writeSignInEnded is a socket writer's side of the close request: the
// generated error frame, then close 1008, both within
// browserSignInEndedWriteWait, then the network connection is closed. Only
// the socket's own writer goroutine calls it. A failed write is logged at
// debug level: on a stalled or broken connection the frames are best
// effort, closing is not (FR-084).
func writeSignInEnded(scope string, conn *websocket.Conn) {
	if conn == nil {
		return
	}
	defer func() {
		if err := conn.Close(); err != nil {
			slog.Debug(scope+": close an ended sign-in's socket", "error", err)
		}
	}()
	slog.Info(scope+": closing the socket of an ended browser sign-in", "reason", browserSignInEndedRefusal.code)
	if err := conn.SetWriteDeadline(time.Now().Add(browserSignInEndedWriteWait)); err != nil {
		slog.Debug(scope+": SetWriteDeadline for an ended sign-in's socket", "error", err)
		return
	}
	data, err := json.Marshal(gen.ErrorFrame{
		Type:    string(gen.WsFrameTypeError),
		Message: browserSignInEndedRefusal.userMessage,
	})
	if err != nil {
		slog.Error(scope+": marshal the ended sign-in's error frame", "error", err)
	} else if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		slog.Debug(scope+": write the ended sign-in's error frame", "error", err)
		return
	}
	if err := conn.WriteMessage(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, truncateCloseReason(browserSessionClosedReason)),
	); err != nil {
		slog.Debug(scope+": write the ended sign-in's close frame", "error", err)
	}
}

// closeEndedSignIn is the chat socket's close handle (FR-084, C-1 item 5):
// a one-time request that writePump reads ahead of queued frames, like the
// 4008 closeReq. Never blocks, never writes.
func (c *wsConn) closeEndedSignIn() {
	c.signInEndOnce.Do(func() {
		if c.signInEnded != nil {
			c.signInEnded <- struct{}{} // cap 1, sent once: never blocks
		}
	})
}

// writeSignInEndedClose is writePump's side of closeEndedSignIn; writePump
// returns after it.
func (c *wsConn) writeSignInEndedClose() {
	writeSignInEnded("ws", c.conn)
}

// closeEndedSignIn is the live-browser socket's close handle (FR-084): a
// one-time request of its own (not a frame on the 64-slot sendCh, which can
// be full) that writePump reads ahead of queued frames. Closing the
// connection ends readLoop, which detaches the WebRTC viewer. Never blocks,
// never writes.
func (c *browserWSConn) closeEndedSignIn() {
	c.signInEndOnce.Do(func() {
		if c.signInEnded != nil {
			c.signInEnded <- struct{}{} // cap 1, sent once: never blocks
		}
	})
}
