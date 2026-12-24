package middleware

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// Browser sign-ins over the session store (#1096, signed-in-browsers-spec.md
// C-1 Storage). The cookie value is "<id>.<secret>"; the id is only a lookup
// key and the secret is the proof (FR-077).

type browserSignInCtxKey struct{}

// WithBrowserSignIn records the sign-in that authenticated the request.
func WithBrowserSignIn(ctx context.Context, e *browsersession.Entry) context.Context {
	return context.WithValue(ctx, browserSignInCtxKey{}, e)
}

// browserSignInLookup is a deferred sign-in lookup stored under
// browserSignInCtxKey. WithBrowserSignInLookup wraps it in sync.OnceValue,
// so it is safe for concurrent use and runs its lookup at most once.
type browserSignInLookup func() *browsersession.Entry

// WithBrowserSignInLookup records a sign-in lookup that runs at most once, on
// the first BrowserSignInFrom call, and never if nothing asks. The
// dev_mode_bypass branch of checkBearerAuth uses it so the slow secret
// compare runs only for the few routes that need the sign-in (#1096 FR-092).
// A nil lookup records nothing. Contexts derived from the returned one see
// the same once-lookup, so the compare never runs twice for one request.
func WithBrowserSignInLookup(ctx context.Context, lookup func() *browsersession.Entry) context.Context {
	if lookup == nil {
		return ctx
	}
	return context.WithValue(ctx, browserSignInCtxKey{}, browserSignInLookup(sync.OnceValue(lookup)))
}

// BrowserSignInFrom returns the sign-in that authenticated the request, or
// nil for a bearer, CLI, env-token or anonymous request (FR-081). Under
// dev_mode_bypass it runs the request's deferred lookup (at most once) and
// returns its result: nil when the cookie does not resolve to a live sign-in.
func BrowserSignInFrom(ctx context.Context) *browsersession.Entry {
	switch v := ctx.Value(browserSignInCtxKey{}).(type) {
	case *browsersession.Entry:
		return v
	case browserSignInLookup:
		return v()
	default:
		return nil
	}
}

// ResolveBrowserSignIn resolves the omnipus-session cookie against the
// sign-in store: the cross-site subresource refusal first (FR-094), then a
// lookup by id and at most one bcrypt compare (FR-077). The account must
// still exist in users. A sign-in 24 hours old or older is refused (FR-079).
func ResolveBrowserSignIn(
	r *http.Request,
	store *browsersession.Store,
	users []config.UserConfig,
) (*config.UserConfig, *browsersession.Entry, error) {
	if r == nil || store == nil {
		return nil, nil, ErrSessionNotFound
	}
	if CredentialReadFailed(r.Context()) {
		return nil, nil, ErrSessionNotFound
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie == nil || cookie.Value == "" {
		return nil, nil, ErrSessionNotFound
	}
	if IsCrossSiteSubresourceRequest(r) {
		return nil, nil, ErrSessionCookieCrossSiteSubresource
	}
	entry, res := store.Authenticate(cookie.Value)
	if res != browsersession.AuthOK {
		return nil, nil, ErrSessionNotFound
	}
	for i := range users {
		if users[i].Username == entry.User {
			u := users[i]
			return &u, entry, nil
		}
	}
	return nil, nil, ErrSessionNotFound // removed account (C-1 Storage)
}

// WriteBrowserSignInCookie sets the omnipus-session cookie for a new sign-in.
// Its Max-Age is the sign-in lifetime; HttpOnly, SameSite=Strict, Secure
// over HTTPS (FR-081).
func WriteBrowserSignInCookie(w http.ResponseWriter, r *http.Request, value string) {
	WriteSessionCookie(w, r, value)
}

// WithPlantedCookieSessionStore makes the planted-cookie guard verify its
// re-send candidates against the browser sign-in store (FR-086).
func WithPlantedCookieSessionStore(store func() *browsersession.Store) PlantedCookieGuardOption {
	return func(o *plantedCookieGuardOptions) { o.sessionStore = store }
}

// genuineStoreResend is the planted-cookie re-send over the sign-in set (FR-086):
// distinct candidates are verified by their secrets, never by the id; at
// most plantedResendMaxComparisons compares; an expired sign-in is not
// valid; exactly one verified candidate is re-sent with its own expiry,
// otherwise nothing is re-sent.
func genuineStoreResend(r *http.Request, store *browsersession.Store) *http.Cookie {
	if store == nil || IsCrossSiteSubresourceRequest(r) {
		return nil
	}
	candidates := distinctSessionCookieValues(r)
	if len(candidates) > plantedResendMaxComparisons {
		return nil // refusing before any compare is allowed (FR-086)
	}
	var (
		genuine string
		entry   *browsersession.Entry
	)
	for _, value := range candidates {
		e, _ := store.VerifyCandidate(value)
		if e == nil {
			continue
		}
		if entry != nil {
			return nil // two verify: no single genuine sign-in
		}
		genuine, entry = value, e
	}
	if entry == nil {
		return nil
	}
	expires := entry.ExpiresAt()
	if !expires.After(plantedResendNow()) {
		return nil
	}
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    genuine,
		Path:     "/",
		Expires:  expires.UTC().Truncate(time.Second),
		HttpOnly: true,
		Secure:   requestIsSecure(r),
		SameSite: http.SameSiteStrictMode,
	}
}
