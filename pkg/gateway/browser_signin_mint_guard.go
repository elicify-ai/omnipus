package gateway

import (
	"errors"
	"net/http"
	"strings"
)

// Preview-mint side of an ended browser sign-in (#1096 FR-092, FR-095,
// signed-in-browsers-spec.md C-1 "Ending is ordered" item 6). Each grant
// store (library preview, mail preview, mail attachment) calls its admit
// check while holding its own lock, before it publishes a grant. The end
// publishes the set before it takes that lock to revoke, so a mint is either
// published before the end (and then revoked by it) or refused.

// errGrantSignInEnded is a grant store's refusal of a mint whose browser
// sign-in ended (or expired) after the request authenticated.
var errGrantSignInEnded = errors.New("browser sign-in ended before the grant was published")

// grantSignInEndedMessage is the 401 text of such a refused mint.
const grantSignInEndedMessage = "unauthorized: this browser's sign-in has ended"

// grantKeyLive is the grant stores' admit check: a browser key
// ("browser:<id>") is admitted only while that sign-in is live in the
// published set; any other key (bearer, CLI, legacy) is admitted. It is one
// atomic read of the published set: it never loads browser_sessions.json and
// takes neither the session registry lock nor any other store lock, so it is
// safe under a grant store's lock (lock order: registry, then grant store).
// A store that has not published its first load yet admits no browser key
// (#1096 FR-092, FR-095, C-1 item 6; deny-by-default, Hard Constraint 6).
func (a *restAPI) grantKeyLive(sessionKey string) bool {
	id, isBrowser := strings.CutPrefix(sessionKey, browserGrantKeyPrefix)
	if !isBrowser {
		return true
	}
	return a.signInStore().IsLivePublished(id)
}

// writeGrantSignInEnded answers a mint refused by errGrantSignInEnded with
// 401 and reports whether it did.
func writeGrantSignInEnded(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, errGrantSignInEnded) {
		return false
	}
	jsonErr(w, http.StatusUnauthorized, grantSignInEndedMessage)
	return true
}

// grantMintGuard wraps a mint route only for the FR-099 test barrier
// (SetPreviewPublishBarrierForTest): with no barrier armed it calls next
// directly. With one armed, the mint pauses after authentication and before
// its store publishes, then reports whether it published a grant (2xx).
func (a *restAPI) grantMintGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hook := takePreviewBarrier()
		if hook == nil {
			next(w, r)
			return
		}
		<-hook.hold()
		sw := &mintStatusWriter{ResponseWriter: w, status: http.StatusOK}
		next(sw, r)
		if hook.done != nil {
			hook.done(sw.status >= 200 && sw.status < 300)
		}
	}
}

// mintStatusWriter records the status of a barrier-held mint; it passes
// every write straight through.
type mintStatusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (m *mintStatusWriter) WriteHeader(status int) {
	if !m.wrote {
		m.status, m.wrote = status, true
	}
	m.ResponseWriter.WriteHeader(status)
}

func (m *mintStatusWriter) Write(b []byte) (int, error) {
	m.wrote = true
	return m.ResponseWriter.Write(b)
}
