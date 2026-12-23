package gateway

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// browserSignIns ties the browser sign-in store of one gateway (#1096,
// signed-in-browsers-spec.md C-1) to what an ended sign-in must stop: its
// live sockets (FR-084) and its preview, mail-preview and attachment grants
// (FR-092). One per agent loop, so the REST API and both socket handlers
// share it; the store reads its file on first use.
type browserSignIns struct {
	store *browsersession.Store
	al    *agent.AgentLoop
	home  string

	revokeMu sync.Mutex
	revokers []func(key string)

	sockMu   sync.Mutex
	sockets  map[string]map[*signInSocket]struct{}
	checking bool

	// timerMu guards the expiry timer only (a leaf lock: nothing else is
	// taken while it is held). The timer ends every expired sign-in, with or
	// without a socket or a request (FR-088, FR-092, C-1 item 4).
	timerMu sync.Mutex
	timer   *time.Timer
	timerAt time.Time

	// now is the hub's clock, read by the store and by the expiry timer;
	// maxWait is the longest single expiry wait (FR-088, C-1 item 4).
	now     func() time.Time
	maxWait time.Duration
}

// signInSocket is one registered socket of a sign-in. term is the one-slot
// terminal request its own writer reads with priority (C-1 item 5).
type signInSocket struct {
	term chan time.Time
}

func newSignInSocket() *signInSocket { return &signInSocket{term: make(chan time.Time, 1)} }

// requestClose puts the terminal request without blocking and without any
// socket I/O (FR-084).
func (s *signInSocket) requestClose(at time.Time) {
	if s == nil {
		return
	}
	select {
	case s.term <- at:
	default:
	}
}

// terminalCh is nil for a socket not authenticated by a browser sign-in, so
// a select on it never fires.
func (s *signInSocket) terminalCh() <-chan time.Time {
	if s == nil {
		return nil
	}
	return s.term
}

var browserSignInHubs sync.Map // weak.Pointer[agent.AgentLoop] -> *browserSignIns

// browserSignInsFor returns the hub of al, creating it for home on first
// use. An empty home falls back to the Omnipus home folder.
func browserSignInsFor(al *agent.AgentLoop, home string) *browserSignIns {
	if al == nil {
		return nil
	}
	key := weak.Make(al)
	if v, ok := browserSignInHubs.Load(key); ok {
		if h, isHub := v.(*browserSignIns); isHub {
			return h
		}
	}
	if home == "" {
		home = config.OmnipusHomeDir()
	}
	h := &browserSignIns{
		al: al, home: home, sockets: map[string]map[*signInSocket]struct{}{},
		now: time.Now, maxWait: time.Minute,
	}
	h.store = browsersession.New(home, browsersession.Hooks{
		OnEnded:     h.onEnded,
		OnSaved:     h.onSaved,
		OnCreated:   h.onCreated,
		UserExists:  h.userExists,
		OnPublished: h.armExpiry,
		Now:         func() time.Time { return h.now() },
	})
	actual, loaded := browserSignInHubs.LoadOrStore(key, h)
	if !loaded {
		runtime.AddCleanup(al, func(k weak.Pointer[agent.AgentLoop]) { browserSignInHubs.Delete(k) }, key)
	}
	if stored, isHub := actual.(*browserSignIns); isHub {
		return stored
	}
	return h
}

// signInStore returns the sign-in store of this gateway.
func (a *restAPI) signInStore() *browsersession.Store {
	if h := a.signIns(); h != nil {
		return h.store
	}
	return nil
}

func (a *restAPI) signIns() *browserSignIns {
	if a == nil {
		return nil
	}
	return browserSignInsFor(a.agentLoop, a.homePath)
}

// userExists reports whether user is an account in config.json (spec C-1
// Storage, "A removed user"): the live config first, then config.json on
// disk, so an account the live config has not reloaded yet is not pruned.
func (h *browserSignIns) userExists(user string) bool {
	cfg := h.al.GetConfig()
	if cfg == nil {
		return true
	}
	for _, u := range cfg.Gateway.Users {
		if u.Username == user {
			return true
		}
	}
	return userInConfigFile(filepath.Join(h.home, "config.json"), user)
}

// userInConfigFile reports whether config.json at path lists user. An
// unreadable or unparsable file keeps the entry (true): pruning is only for
// an account that config.json is known not to hold.
func userInConfigFile(path, user string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("browser sign-ins: config.json unreadable for the account check; entry kept",
			"path", path, "error", err)
		return true
	}
	var doc struct { // not-wire-format: decode-only view of the local config.json account list, never sent over any wire
		Gateway struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
		} `json:"gateway"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		slog.Warn("browser sign-ins: config.json unparsable for the account check; entry kept",
			"path", path, "error", err)
		return true
	}
	for _, u := range doc.Gateway.Users {
		if u.Username == user {
			return true
		}
	}
	return false
}

// addRevoker registers a grant revocation by session key (FR-092).
func (h *browserSignIns) addRevoker(fn func(key string)) {
	h.revokeMu.Lock()
	defer h.revokeMu.Unlock()
	h.revokers = append(h.revokers, fn)
}

// browserGrantKey is the preview-grant key of a sign-in (FR-092).
func browserGrantKey(id string) string { return browserGrantKeyPrefix + id }

// browserGrantKeyPrefix starts every browser sign-in grant key.
const browserGrantKeyPrefix = "browser:"

// onEnded runs right after ids stop being accepted: revoke the grants in
// all three stores, then put a terminal request to each socket (C-1 item 1).
func (h *browserSignIns) onEnded(ended []browsersession.Ended) {
	now := time.Now()
	h.revokeMu.Lock()
	revokers := append([]func(string){}, h.revokers...)
	h.revokeMu.Unlock()
	for _, e := range ended {
		for _, fn := range revokers {
			fn(browserGrantKey(e.ID))
		}
		h.closeSockets(e.ID, now)
	}
}

func (h *browserSignIns) auditor() *audit.Logger { return h.al.AuditLogger() }

func (h *browserSignIns) onSaved(ended []browsersession.Ended, saved bool) {
	logger := h.auditor()
	if logger == nil {
		return
	}
	for _, e := range ended {
		audit.EmitEntry(logger, &audit.Entry{
			Timestamp: time.Now().UTC(),
			Event:     "browser_sign_in.ended",
			Decision:  audit.DecisionAllow,
			User:      e.User,
			Details:   map[string]any{"account": e.User, "id": e.ID, "cause": e.Cause, "saved": saved},
		})
	}
}

func (h *browserSignIns) onCreated(user, id string) {
	logger := h.auditor()
	if logger == nil {
		return
	}
	audit.EmitEntry(logger, &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     "browser_sign_in.created",
		Decision:  audit.DecisionAllow,
		User:      user,
		Details:   map[string]any{"account": user, "id": id},
	})
}

// registerSocket admits a socket of sign-in id after authentication: the
// test barrier point, then a second check of the published set under the
// socket registry's own lock (FR-095). The check is one atomic read of the
// published set: no file load and no session registry lock under sockMu
// (lock order: registry, then socket registry). A store that has not
// published its first load refuses the socket (deny-by-default, Hard
// Constraint 6). false means the id ended meanwhile or is not published.
func (h *browserSignIns) registerSocket(path, id string) (*signInSocket, bool) {
	socketRegistrationBarrier(path)
	s := newSignInSocket()
	h.sockMu.Lock()
	defer h.sockMu.Unlock()
	if !h.store.IsLivePublished(id) {
		return nil, false
	}
	set := h.sockets[id]
	if set == nil {
		set = map[*signInSocket]struct{}{}
		h.sockets[id] = set
	}
	set[s] = struct{}{}
	if !h.checking {
		h.checking = true
		go h.expiryCheck()
	}
	return s, true
}

func (h *browserSignIns) unregisterSocket(id string, s *signInSocket) {
	if h == nil || s == nil {
		return
	}
	h.sockMu.Lock()
	defer h.sockMu.Unlock()
	if set := h.sockets[id]; set != nil {
		delete(set, s)
		if len(set) == 0 {
			delete(h.sockets, id)
		}
	}
}

// closeSockets takes every socket of id out of the registry and puts its
// terminal request (no socket I/O, never under the registry lock).
func (h *browserSignIns) closeSockets(id string, at time.Time) {
	h.sockMu.Lock()
	set := h.sockets[id]
	delete(h.sockets, id)
	h.sockMu.Unlock()
	for s := range set {
		s.requestClose(at)
	}
}

// armExpiry sets the expiry timer to the earliest pending end of lifetime,
// waiting at most maxWait, unless it is already set at or before that. While
// any sign-in has not ended, each firing arms it again, so a clock that
// jumps forward still ends sign-ins within maxWait (FR-088). It reads the
// published set and takes only timerMu.
func (h *browserSignIns) armExpiry() {
	next, ok := h.store.NextExpiry()
	if !ok {
		return
	}
	h.timerMu.Lock()
	defer h.timerMu.Unlock()
	now := h.now()
	if limit := now.Add(h.maxWait); limit.Before(next) {
		next = limit
	}
	if h.timer != nil && !h.timerAt.After(next) {
		return
	}
	if h.timer != nil {
		h.timer.Stop()
	}
	h.timerAt = next
	h.timer = time.AfterFunc(next.Sub(now), h.sweepExpired)
}

// sweepExpired ends every expired sign-in through HandleExpired, which runs
// each end once (one browser_sign_in.ended per expiry, FR-088) and revokes
// its grants and closes its sockets (FR-092, FR-084). It holds no registry
// lock; then it sets the timer for the next expiry.
func (h *browserSignIns) sweepExpired() {
	h.timerMu.Lock()
	h.timer = nil
	h.timerAt = time.Time{}
	h.timerMu.Unlock()
	for _, e := range h.store.Expired() {
		h.store.HandleExpired(e)
	}
	h.armExpiry()
}

// expiryCheckInterval is how often open sockets are checked for an expired
// sign-in (C-1 item 4: at least once a second).
const expiryCheckInterval = 500 * time.Millisecond

// expiryCheck runs while any sign-in socket is registered. It reads the
// published set (never the registry lock) and closes through the socket
// registry's own lock (FR-084).
func (h *browserSignIns) expiryCheck() {
	ticker := time.NewTicker(expiryCheckInterval)
	defer ticker.Stop()
	for range ticker.C {
		h.sockMu.Lock()
		if len(h.sockets) == 0 {
			h.checking = false
			h.sockMu.Unlock()
			return
		}
		ids := make([]string, 0, len(h.sockets))
		for id := range h.sockets {
			ids = append(ids, id)
		}
		h.sockMu.Unlock()
		now := time.Now()
		for _, id := range ids {
			e := h.store.Get(id)
			switch {
			case e == nil:
				h.closeSockets(id, now)
			case e.ExpiredAt(now):
				h.store.HandleExpired(e)
				h.closeSockets(id, e.ExpiresAt())
			}
		}
	}
}

// Socket-registration and preview-publish barriers (FR-095 test seams).

var (
	sockBarrierMu sync.Mutex
	sockBarriers  = map[string]func() <-chan struct{}{}

	previewBarrier atomic.Pointer[previewBarrierHook]
)

type previewBarrierHook struct {
	hold func() <-chan struct{}
	done func(published bool)
}

func socketRegistrationBarrier(path string) {
	sockBarrierMu.Lock()
	hold, ok := sockBarriers[path]
	if ok {
		delete(sockBarriers, path)
	}
	sockBarrierMu.Unlock()
	if ok {
		<-hold()
	}
}

// SetSocketRegistrationBarrierForTest pauses the next upgrade on path after
// authentication and before registration. Test-only; stop is idempotent.
func SetSocketRegistrationBarrierForTest(path string, hold func() <-chan struct{}) (stop func()) {
	sockBarrierMu.Lock()
	sockBarriers[path] = hold
	sockBarrierMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			sockBarrierMu.Lock()
			delete(sockBarriers, path)
			sockBarrierMu.Unlock()
		})
	}
}

// SetPreviewPublishBarrierForTest pauses the next grant mint after
// authentication and before publication; done reports whether it published.
func SetPreviewPublishBarrierForTest(hold func() <-chan struct{}, done func(published bool)) (stop func()) {
	previewBarrier.Store(&previewBarrierHook{hold: hold, done: done})
	var once sync.Once
	return func() { once.Do(func() { previewBarrier.Store(nil) }) }
}

// takePreviewBarrier claims the armed preview barrier for one mint.
func takePreviewBarrier() *previewBarrierHook {
	for {
		p := previewBarrier.Load()
		if p == nil {
			return nil
		}
		if previewBarrier.CompareAndSwap(p, nil) {
			return p
		}
	}
}

// SetBrowserSessionsWriteFailForTest: see browsersession.SetWriteFailForTest.
func SetBrowserSessionsWriteFailForTest(fail func() bool) (stop func()) {
	return browsersession.SetWriteFailForTest(fail)
}

// SetBrowserSessionsWriteBarrierForTest: see browsersession.SetWriteBarrierForTest.
func SetBrowserSessionsWriteBarrierForTest(hold func() <-chan struct{}) (stop func()) {
	return browsersession.SetWriteBarrierForTest(hold)
}

// SetRegistryLockBarrierForTest: see browsersession.SetRegistryLockBarrierForTest.
func SetRegistryLockBarrierForTest(operation string, hold func() <-chan struct{}) (stop func()) {
	return browsersession.SetRegistryLockBarrierForTest(operation, hold)
}

// SetRegistryLockHookForTest: see browsersession.SetRegistryLockHookForTest.
func SetRegistryLockHookForTest(record func(goroutine, site string)) (stop func()) {
	return browsersession.SetRegistryLockHookForTest(record)
}
