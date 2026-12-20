package gateway

import (
	"bytes"
	"net/http"
	"strings"
)

// grantMintGuard wraps a preview, mail-preview or attachment mint route
// (#1096 FR-092, FR-095, "A preview mint racing the end is refused"). After
// authentication it passes the test barrier point, runs the mint with its
// answer held back, then checks the minting sign-in again: if it ended
// meanwhile, every grant under its key is revoked and the mint is refused
// like an unauthenticated one, so no grant of an ended sign-in survives
// whichever of the end and the mint finished first (the end publishes the
// set before it revokes).
func (a *restAPI) grantMintGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hook := takePreviewBarrier()
		if hook != nil {
			<-hook.hold()
		}
		key, _ := PreviewSessionKey(r)
		id, isBrowser := strings.CutPrefix(key, "browser:")
		if !isBrowser {
			next(w, r)
			if hook != nil && hook.done != nil {
				hook.done(true)
			}
			return
		}
		rec := &heldResponse{header: http.Header{}, status: http.StatusOK}
		next(rec, r)
		published := rec.status >= 200 && rec.status < 300
		store := a.signInStore()
		if published && (store == nil || !store.IsLive(id)) {
			a.revokeGrantsForKey(key)
			if hook != nil && hook.done != nil {
				hook.done(false)
			}
			jsonErr(w, http.StatusUnauthorized, "unauthorized: this browser's sign-in has ended")
			return
		}
		rec.flush(w)
		if hook != nil && hook.done != nil {
			hook.done(published)
		}
	}
}

// heldResponse buffers a mint answer until the post-mint check is done.
type heldResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (h *heldResponse) Header() http.Header { return h.header }

func (h *heldResponse) WriteHeader(status int) {
	if !h.wrote {
		h.status, h.wrote = status, true
	}
}

func (h *heldResponse) Write(b []byte) (int, error) {
	h.wrote = true
	return h.body.Write(b)
}

func (h *heldResponse) flush(w http.ResponseWriter) {
	for k, v := range h.header {
		w.Header()[k] = v
	}
	w.WriteHeader(h.status)
	_, _ = w.Write(h.body.Bytes())
}
