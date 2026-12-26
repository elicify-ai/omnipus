package gateway

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// The signed-in browsers routes (#1096, signed-in-browsers-spec.md C-1,
// FR-080 to FR-082). Registered behind withAuth and RequirePersonSession.

const (
	browserSessionsPath       = "/api/v1/auth/browser-sessions"
	browserSessionsSignOutAll = "sign-out-others"

	errBrowserSessionNotFound  = "no signed-in browser with this id"
	errBrowserSessionIsCurrent = "this is the browser you are using; use sign out instead"
	errBrowserSessionRequired  = "only a signed-in browser can sign out other browsers"
	// errSignInRemovalNotSaved is the uncoded 500 of a removal that could
	// not be saved (FR-099, Chief Architect checkpoint 1).
	errSignInRemovalNotSaved = "Signed out, but the change could not be saved"
)

// initBrowserSignIns creates the sign-in hub of this gateway and connects
// the three grant stores to it (FR-092).
func (a *restAPI) initBrowserSignIns() {
	h := a.signIns()
	if h == nil {
		return
	}
	h.addRevoker(a.revokeGrantsForKey)
}

// revokeGrantsForKey revokes preview, mail-preview and attachment grants
// minted under key.
func (a *restAPI) revokeGrantsForKey(key string) {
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

// isBearerRequest reports whether the request carries a bearer token; such a
// request is never treated as a browser sign-in (FR-081).
func isBearerRequest(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// callerSignIn is the sign-in that authenticated r, nil for a bearer request.
func callerSignIn(r *http.Request) *browsersession.Entry {
	if isBearerRequest(r) {
		return nil
	}
	return middleware.BrowserSignInFrom(r.Context())
}

func callerUser(r *http.Request) *config.UserConfig {
	u, _ := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	return u
}

// HandleBrowserSessions serves GET /auth/browser-sessions.
func (a *restAPI) HandleBrowserSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	user := callerUser(r)
	store := a.signInStore()
	if user == nil || store == nil {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	var currentID string
	if e := callerSignIn(r); e != nil {
		currentID = e.ID
	}
	entries := store.LiveFor(user.Username)
	rows := make([]gen.BrowserSession, 0, len(entries))
	for _, e := range entries {
		row := gen.BrowserSession{
			Id:         e.ID,
			Label:      e.Label,
			DeviceKind: gen.BrowserSessionDeviceKind(e.DeviceKind),
			SignedInAt: e.IssuedAt.UTC().Truncate(time.Second),
			ExpiresAt:  e.ExpiresAt().UTC().Truncate(time.Second),
			Current:    e.ID == currentID,
		}
		if used, ok := e.LastUse(); ok {
			t := used.UTC().Truncate(time.Second)
			row.LastUsedAt = &t
		}
		rows = append(rows, row)
	}
	sortBrowserSessions(rows, entries)
	jsonOK(w, gen.BrowserSessionList{Sessions: rows, MaxSessions: browsersession.MaxPerUser})
}

// sortBrowserSessions applies the BrowserSessionList order: current first;
// then by last use, newest first, rows without a last use after; ties by
// signed_in_at newest first; then by id. Exact last uses order the rows,
// not their whole-second wire form.
func sortBrowserSessions(rows []gen.BrowserSession, entries []*browsersession.Entry) {
	used := make(map[string]int64, len(entries))
	for _, e := range entries {
		if t, ok := e.LastUse(); ok {
			used[e.ID] = t.UnixNano()
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Current != b.Current {
			return a.Current
		}
		ua, uok := used[a.Id]
		ub, vok := used[b.Id]
		if uok != vok {
			return uok
		}
		if ua != ub {
			return ua > ub
		}
		if !a.SignedInAt.Equal(b.SignedInAt) {
			return a.SignedInAt.After(b.SignedInAt)
		}
		return a.Id < b.Id
	})
}

// HandleBrowserSessionsSub serves DELETE /auth/browser-sessions/{id} and
// POST /auth/browser-sessions/sign-out-others.
func (a *restAPI) HandleBrowserSessionsSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.EscapedPath(), browserSessionsPath+"/")
	if rest == browserSessionsSignOutAll {
		a.handleSignOutOthers(w, r)
		return
	}
	if r.Method != http.MethodDelete {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	a.handleEndBrowserSession(w, r, rest)
}

func (a *restAPI) handleEndBrowserSession(w http.ResponseWriter, r *http.Request, id string) {
	user := callerUser(r)
	store := a.signInStore()
	if user == nil || store == nil {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	// One fixed 404 for unknown, malformed (also an escaped "/"), removed
	// and expired ids (FR-082, T7).
	if !browsersession.ValidID(id) {
		jsonErrCode(w, http.StatusNotFound, errBrowserSessionNotFound, "browser_session_not_found")
		return
	}
	current := callerSignIn(r)
	var (
		status  int
		saveErr error
	)
	_ = store.Do("end", "end-browser-session", func(tx *browsersession.Tx) error {
		// FR-095: the caller's own sign-in is checked again under the
		// registry lock; one that ended meanwhile ends nothing.
		if current != nil && tx.Lookup(user.Username, current.ID) == nil {
			status = http.StatusUnauthorized
			return nil
		}
		if current != nil && current.ID == id {
			status = http.StatusConflict
			return nil
		}
		if tx.Lookup(user.Username, id) == nil {
			status = http.StatusNotFound
			return nil
		}
		_, saveErr = tx.End(user.Username, []string{id}, browsersession.CauseEnd)
		status = http.StatusNoContent
		return nil
	})
	switch {
	case status == http.StatusUnauthorized:
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
	case status == http.StatusConflict:
		jsonErrCode(w, http.StatusConflict, errBrowserSessionIsCurrent, "browser_session_is_current")
	case status == http.StatusNotFound:
		jsonErrCode(w, http.StatusNotFound, errBrowserSessionNotFound, "browser_session_not_found")
	case saveErr != nil:
		jsonErr(w, http.StatusInternalServerError, errSignInRemovalNotSaved)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *restAPI) handleSignOutOthers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	user := callerUser(r)
	store := a.signInStore()
	if user == nil || store == nil {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	current := callerSignIn(r)
	if current == nil {
		jsonErrCode(w, http.StatusConflict, errBrowserSessionRequired, "browser_session_required")
		return
	}
	var (
		ended   []browsersession.Ended
		saveErr error
		stale   bool
	)
	_ = store.Do("sign-out-others", "sign-out-others", func(tx *browsersession.Tx) error {
		// FR-095: the caller's own sign-in is checked again under the
		// registry lock; one that ended meanwhile ends nothing.
		if tx.Lookup(user.Username, current.ID) == nil {
			stale = true
			return nil
		}
		ended, saveErr = tx.EndAllExcept(user.Username, current.ID, browsersession.CauseSignOutOthers)
		return nil
	})
	if stale {
		jsonErr(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	if saveErr != nil {
		jsonErr(w, http.StatusInternalServerError, errSignInRemovalNotSaved)
		return
	}
	jsonOK(w, gen.BrowserSessionsSignOutOthersResponse{Ended: len(ended)})
}

// ensureConfigSnapshot gives the request a config snapshot when no outer
// configSnapshotMiddleware did (RequirePersonSession reads it); an existing
// snapshot is kept.
func (a *restAPI) ensureConfigSnapshot(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if configFromContext(r.Context()) == nil {
			r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, a.agentLoop.GetConfig()))
		}
		next(w, r)
	}
}
