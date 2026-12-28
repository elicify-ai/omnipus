// Package sandbox — dev-server registration and lifecycle for web_serve dev
// mode (Tier 3).
//
// Lifecycle:
// - Registration created when web_serve dev mode successfully spawns a
// hardened child that bound the requested port.
// - Idle deadline: 30 min from last activity (touched by the preview
// reverse proxy on each request — /preview/, /serve/, and /dev/ all
// route through Lookup).
// - Hard cap: 4 h from registration time, regardless of activity. The
// janitor enforces both.
// - Per-agent cap: 1 active dev server. Per-gateway cap from
// cfg.Sandbox.MaxConcurrentDevServers (operator-configurable).
//
// Threat model: dev servers are Tier 3 (Linux-only), trusted-prompt feature.
// The token in the URL is the gating credential — see /preview/<agent>/<token>/
// reverse proxy in pkg/gateway/rest_preview.go.
//
// Package placement: the spec calls for pkg/agent/dev_servers.go but that
// would create an import cycle — pkg/tools (which contains web_serve) is
// already imported by pkg/agent. The registry lives in pkg/sandbox so both
// pkg/agent (via the gateway wiring) and pkg/tools can import it without a cycle.

package sandbox

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// DevServerRegistration captures the per-instance state of a running Tier 3
// dev server. Stored in DevServerRegistry; surfaced (without the token) to
// operators via /api/v1/security/dev-servers in a future iteration.
type DevServerRegistration struct {
	// AgentID is the owning agent (Default uniqueness: one per agent).
	AgentID string
	// Token is the URL path component used to authenticate dev-proxy
	// requests in addition to cookie/bearer auth. 32 bytes of randomness
	// base64-RawURL encoded (43 chars).
	Token string
	// Port is the loopback port the child bound to (in
	// cfg.Sandbox.DevServerPortRange).
	Port int32
	// PID is the PID of the dev-server child process (for SIGTERM on
	// expiry / agent deletion).
	PID int
	// CreatedAt is when this registration was first inserted (drives the
	// 4-h hard cap).
	CreatedAt time.Time
	// LastActivity is the most recent preview reverse-proxy hit on any of
	// the three URL prefixes (/preview/, /serve/, /dev/) — drives the
	// 30-min idle cap.
	LastActivity time.Time
	// Command is the user-supplied command for diagnostics; not used in
	// auth decisions.
	Command string
}

// IdleTimeout is the duration of inactivity that expires a registration.
const IdleTimeout = 30 * time.Minute

// HardTimeout is the absolute lifetime of a registration regardless of
// activity. Spec v4.
const HardTimeout = 4 * time.Hour

// JanitorInterval is how often the janitor sweeps for expired registrations.
// 30 s matches the web_serve static-mode janitor cadence so expired entries
// clear within one sweep window of their deadline.
const JanitorInterval = 30 * time.Second

// devServerTokenBytes is the entropy of the URL-path token (256 bits before
// base64). Matches the pattern used by SessionCookieToken / web_serve static mode.
const devServerTokenBytes = 32

// ErrPerAgentCap is returned by Register when the agent already has an
// active dev-server registration. Tier 3 is per-agent capped to 1.
var ErrPerAgentCap = errors.New("dev_servers: agent already has an active dev server")

// ErrRegistryClosed is returned by Register and ReservePort after Close: a
// closed registry tracks no new dev server.
var ErrRegistryClosed = errors.New("dev_servers: the registry is closed")

// devServerCloseWait is how long Close waits for stops that other callers
// have in progress. It is longer than the two waits of one stop together.
const devServerCloseWait = 6 * time.Second

// GatewayCapError is returned by Register when the gateway-wide concurrency
// cap (cfg.Sandbox.MaxConcurrentDevServers) is reached. The error message
// uses the wording specified in spec v4.
type GatewayCapError struct {
	Current int
	Max     int
	// EarliestExpiry is the LastActivity+IdleTimeout (or CreatedAt+
	// HardTimeout, whichever is sooner) of the registration most likely
	// to free up first. Surfaced in the error message for operator
	// debugging and matches the spec wording.
	EarliestExpiry time.Time
}

func (e GatewayCapError) Error() string {
	return fmt.Sprintf("too many concurrent dev servers (%d/%d); previous registration expires at %s",
		e.Current, e.Max, e.EarliestExpiry.UTC().Format(time.RFC3339))
}

// DevServerRegistry tracks active Tier 3 dev servers. A single registry is
// owned by the gateway; tools and the reverse-proxy handler share it via
// pointer.
//
// Thread-safety: every public method takes mu internally. Callers must NOT
// hold any other lock when calling these methods (no specific ordering is
// required because mu has no nested-lock relationships).
type DevServerRegistry struct {
	mu      sync.Mutex
	entries map[string]*DevServerRegistration // keyed by token

	// stop and stopped form the janitor's lifecycle handshake. Close
	// stop to request shutdown; <-stopped reports the goroutine has
	// exited. closeOnce guards stop's close — Close may be invoked
	// multiple times but stop must close exactly once.
	stop      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once

	// closed is set by Close: from then on no registration is taken.
	closed bool
	// stopping counts the stops in progress (a removed registration whose
	// server is being ended). Close waits until it is 0.
	stopping int
	// stops holds, by token, the stops in progress of removed registrations.
	// A caller that finds its registration gone waits for the stop that
	// removed it (awaitRunning) and sends no signal of its own.
	stops map[string]*devServerStop
	// starting holds the reservations of ReserveStart whose start is still
	// under way. Close waits until it is empty.
	starting map[string]struct{}

	// onEvict is called (outside mu) after each token is removed from the
	// registry (idle/TTL expiry, manual Unregister, Close). Wired at boot
	// by the gateway to purge the firstServedTokens audit set (F-9 fix).
	// May be nil.
	onEvict func(token string)
}

// devServerStop is one stop in progress: whose server it ends, and done,
// closed when the stop is over.
type devServerStop struct {
	agentID string
	done    chan struct{}
}

// NewDevServerRegistry constructs an empty registry and starts its janitor.
// Callers MUST invoke Close on shutdown to terminate the janitor goroutine.
func NewDevServerRegistry() *DevServerRegistry {
	r := &DevServerRegistry{
		entries: make(map[string]*DevServerRegistration),
		stops:   make(map[string]*devServerStop),
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	go r.runJanitor()
	return r
}

// SetOnEvict installs a callback invoked (outside mu) after each token is
// removed from the registry. Gateway wires this to purgeFirstServedTokens
// so the audit firstServedTokens set stays in sync with the registry (F-9).
// Must be called before concurrent access (e.g. at boot, before StartAll).
func (r *DevServerRegistry) SetOnEvict(fn func(token string)) {
	r.mu.Lock()
	r.onEvict = fn
	r.mu.Unlock()
}

// Register inserts a new dev-server registration. agentID, port, and pid
// MUST already be validated by the caller (port-in-range, agent owned by
// user, etc.). maxConcurrent caps the gateway-wide active count. Returns
// the stored registration on success, or ErrPerAgentCap / GatewayCapError.
//
// On success, the registration's Token field is populated with a freshly
// generated 32-byte random token.
func (r *DevServerRegistry) Register(
	agentID string,
	port int32,
	pid int,
	command string,
	maxConcurrent int,
) (*DevServerRegistration, error) {
	if agentID == "" {
		return nil, errors.New("dev_servers: agentID is required")
	}
	if port <= 0 {
		return nil, errors.New("dev_servers: port must be positive")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, ErrRegistryClosed
	}
	// Per-agent cap: 1 active.
	for _, e := range r.entries {
		if e.AgentID == agentID {
			return nil, ErrPerAgentCap
		}
	}
	// Per-gateway cap from config (default 2).
	if maxConcurrent > 0 && len(r.entries) >= maxConcurrent {
		earliest := r.earliestExpiryLocked()
		return nil, GatewayCapError{
			Current:        len(r.entries),
			Max:            maxConcurrent,
			EarliestExpiry: earliest,
		}
	}

	token, err := generateDevServerToken()
	if err != nil {
		return nil, fmt.Errorf("dev_servers: token generation: %w", err)
	}
	now := time.Now()
	reg := &DevServerRegistration{
		AgentID:      agentID,
		Token:        token,
		Port:         port,
		PID:          pid,
		CreatedAt:    now,
		LastActivity: now,
		Command:      command,
	}
	r.entries[token] = reg
	slog.Info("dev_servers: registered",
		"agent_id", agentID,
		"port", port,
		"pid", pid,
	)
	return reg, nil
}

// ReservePort atomically selects and reserves a loopback port for agentID,
// inserting a placeholder registration (PID 0) under the registry lock so that
// concurrent callers cannot pick the same port. The caller MUST follow up with
// ConfirmReservation(token, pid, command) once the child has spawned, or
// Unregister(token) if the spawn (or bind probe) fails. After Close it returns
// ErrRegistryClosed.
//
// wantPort > 0 reserves that exact port if it is free; wantPort == 0
// auto-selects the lowest free port in [lo, hi], skipping ports already held by
// the registry. "Free" means not currently registered AND bindable on loopback.
// Caps mirror Register: ErrPerAgentCap (1 dev server per agent) and
// GatewayCapError (cfg.Sandbox.MaxConcurrentDevServers).
//
// This replaces the previous web_serve behavior of always auto-picking
// PortRange[0], which made every concurrent dev server collide on one port
// (#255).
func (r *DevServerRegistry) ReservePort(
	agentID string,
	wantPort, lo, hi int32,
	maxConcurrent int,
) (string, int32, error) {
	return r.reserve(agentID, wantPort, lo, hi, maxConcurrent, false)
}

// ReserveStart is ReservePort for a start that is under way. Until that start
// ends, Close waits for it (bounded). The start ends with exactly one of:
// ConfirmReservation that returns true, StopUntracked after one that returned
// false, or ReleaseReservation when no process was started.
func (r *DevServerRegistry) ReserveStart(
	agentID string,
	wantPort, lo, hi int32,
	maxConcurrent int,
) (string, int32, error) {
	return r.reserve(agentID, wantPort, lo, hi, maxConcurrent, true)
}

// reserve is ReservePort; start also notes the reservation as a start under way.
func (r *DevServerRegistry) reserve(
	agentID string,
	wantPort, lo, hi int32,
	maxConcurrent int,
	start bool,
) (string, int32, error) {
	if agentID == "" {
		return "", 0, errors.New("dev_servers: agentID is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return "", 0, ErrRegistryClosed
	}
	// Per-agent cap: 1 active.
	for _, e := range r.entries {
		if e.AgentID == agentID {
			return "", 0, ErrPerAgentCap
		}
	}
	// Per-gateway cap.
	if maxConcurrent > 0 && len(r.entries) >= maxConcurrent {
		return "", 0, GatewayCapError{
			Current:        len(r.entries),
			Max:            maxConcurrent,
			EarliestExpiry: r.earliestExpiryLocked(),
		}
	}

	used := make(map[int32]bool, len(r.entries))
	for _, e := range r.entries {
		used[e.Port] = true
	}

	var port int32
	switch {
	case wantPort > 0:
		if used[wantPort] || !portAvailable(wantPort) {
			return "", 0, fmt.Errorf("dev_servers: port %d is not available", wantPort)
		}
		port = wantPort
	default:
		for p := lo; p <= hi; p++ {
			if used[p] {
				continue
			}
			if portAvailable(p) {
				port = p
				break
			}
		}
		if port == 0 {
			return "", 0, fmt.Errorf("dev_servers: no free port available in range [%d, %d]", lo, hi)
		}
	}

	token, err := generateDevServerToken()
	if err != nil {
		return "", 0, fmt.Errorf("dev_servers: token generation: %w", err)
	}
	now := time.Now()
	r.entries[token] = &DevServerRegistration{
		AgentID:      agentID,
		Token:        token,
		Port:         port,
		PID:          0, // populated by ConfirmReservation once the child spawns
		CreatedAt:    now,
		LastActivity: now,
	}
	if start {
		if r.starting == nil {
			r.starting = make(map[string]struct{})
		}
		r.starting[token] = struct{}{}
	}
	slog.Info("dev_servers: reserved", "agent_id", agentID, "port", port)
	return token, port, nil
}

// ConfirmReservation attaches the spawned child's PID and command to a prior
// ReservePort reservation and reports whether the reservation was still there.
// false means the reservation has ended in the meantime (Unregister,
// UnregisterByAgent or Close removed it): the registry does not track the
// child, and the caller stops it (StopUntracked) and fails the start.
func (r *DevServerRegistry) ConfirmReservation(token string, pid int, command string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[token]
	if !ok {
		return false
	}
	e.PID = pid
	e.Command = command
	delete(r.starting, token) // the start is over: the server is registered
	return true
}

// StopUntracked ends a started dev server that has no registration: the one
// whose reservation (token) ConfirmReservation no longer found. It returns
// when the stop is over, and Close waits for it like for every other stop. It
// ends a start that ReserveStart noted.
func (r *DevServerRegistry) StopUntracked(token string, pid int) {
	r.mu.Lock()
	delete(r.starting, token)
	r.stopping++ // under the same lock, so Close sees the start or the stop
	r.mu.Unlock()
	r.stopCounted(nil, &DevServerRegistration{PID: pid})
}

// ReleaseReservation gives a reservation back when its start failed before a
// process existed. It ends a start that ReserveStart noted.
func (r *DevServerRegistry) ReleaseReservation(token string) {
	r.Unregister(token)
	r.mu.Lock()
	delete(r.starting, token)
	r.mu.Unlock()
}

// portAvailable reports whether a loopback TCP port can currently be bound. The
// probe is advisory — the child binds shortly after — but combined with the
// in-registry reservation it prevents both stale-port reuse and concurrent
// same-port selection.
func portAvailable(port int32) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	if closeErr := ln.Close(); closeErr != nil {
		_ = closeErr
	}
	return true
}

// Lookup returns the registration matching token, or nil if the token is
// unknown or the entry has already expired.
//
// Expiry check: before touching LastActivity, Lookup tests both the idle
// deadline (time since LastActivity > IdleTimeout) and the hard deadline
// (time since CreatedAt > HardTimeout). If either has passed the entry is
// considered expired and nil is returned immediately — the LastActivity field
// is NOT updated and the janitor remains responsible for physically removing
// the entry. This prevents the proxy from resurrecting a stale entry by
// calling Lookup on it, which was the root cause of the "expired entries live
// forever" bug (B1.4-a).
func (r *DevServerRegistry) Lookup(token string) *DevServerRegistration {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, ok := r.entries[token]
	if !ok {
		return nil
	}
	now := time.Now()
	if now.Sub(reg.CreatedAt) > HardTimeout || now.Sub(reg.LastActivity) > IdleTimeout {
		// Entry is past its deadline. Do not update LastActivity — that would
		// extend the lifetime and defeat the timeout. Leave removal to the
		// janitor's next sweep so we don't hold the write lock longer than
		// necessary here.
		return nil
	}
	reg.LastActivity = now
	// Return a copy so callers can read fields without holding mu.
	cp := *reg
	return &cp
}

// LookupByLabel resolves a Mode 1 preview label (ADR-094) back to its
// registration, or nil when no live entry carries that label. Mirrors
// Lookup's semantics exactly — same expiry check, same LastActivity touch
// (a label-host hit keeps the dev server's idle timer alive, exactly as a
// token-path hit does) — so the label is purely an alternative spelling of
// the token for the host-dispatch mux (FR-008: same store, same lock, same
// entry). The label is derived from each entry's token under the registry
// lock; there is no second store, so every Unregister/expiry path retires
// the label too.
func (r *DevServerRegistry) LookupByLabel(label string) *DevServerRegistration {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for tok, e := range r.entries {
		if middleware.PreviewLabelForToken(tok) != label {
			continue
		}
		if now.Sub(e.CreatedAt) > HardTimeout || now.Sub(e.LastActivity) > IdleTimeout {
			continue
		}
		e.LastActivity = now
		cp := *e
		return &cp
	}
	return nil
}

// Unregister removes the registration matching token and SIGTERMs its
// child process. Returns true when an entry was removed. When another caller
// has removed it and is still stopping the server, it waits for that stop
// (awaitRunning) and returns false: either way the server's processes are
// gone, or the stop's own limit has passed, when Unregister returns.
//
// Used by:
// - The agent-deletion handler (/B6 — kill any active dev server
// when the agent is deleted).
// - The janitor (idle/hard-cap expiry).
// - Operators via a future admin endpoint.
func (r *DevServerRegistry) Unregister(token string) bool {
	r.mu.Lock()
	reg, ok := r.entries[token]
	if !ok {
		var running []*devServerStop
		if s := r.stops[token]; s != nil {
			running = append(running, s)
		}
		r.mu.Unlock()
		r.awaitRunning(running)
		return false
	}
	delete(r.entries, token)
	stop := r.beginStopLocked(token, reg)
	cb := r.onEvict
	r.mu.Unlock()

	// SIGTERM outside the lock so the kernel call can't deadlock the
	// registry. Best-effort: if the process has already exited (PID
	// recycled or never existed), the error is logged but not surfaced.
	r.stopCounted(stop, reg)
	slog.Info("dev_servers: unregistered",
		"agent_id", reg.AgentID,
		"port", reg.Port,
		"pid", reg.PID,
	)
	// F-9: notify audit set outside the lock.
	if cb != nil {
		cb(token)
	}
	return true
}

// UnregisterByAgent removes any registration owned by agentID and signals
// its child. Returns true when an entry was removed. Idempotent. When none is
// left it waits for the stops in progress of that agent's servers, like
// Unregister, and returns false.
func (r *DevServerRegistry) UnregisterByAgent(agentID string) bool {
	r.mu.Lock()
	var found *DevServerRegistration
	var foundToken string
	for tok, e := range r.entries {
		if e.AgentID == agentID {
			found = e
			foundToken = tok
			break
		}
	}
	if found == nil {
		var running []*devServerStop
		for _, s := range r.stops {
			if s.agentID == agentID {
				running = append(running, s)
			}
		}
		r.mu.Unlock()
		r.awaitRunning(running)
		return false
	}
	delete(r.entries, foundToken)
	stop := r.beginStopLocked(foundToken, found)
	cb := r.onEvict
	r.mu.Unlock()
	r.stopCounted(stop, found)
	slog.Info("dev_servers: unregistered with its agent",
		"agent_id", found.AgentID,
		"port", found.Port,
		"pid", found.PID,
	)
	if cb != nil {
		cb(foundToken)
	}
	return true
}

// Count returns the number of active registrations.
func (r *DevServerRegistry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Close stops the janitor goroutine and unregisters every active server. From
// then on the registry takes no registration (ErrRegistryClosed). Before it
// returns it also waits, at most devServerCloseWait, for the stops other
// callers have in progress and for the starts under way (ReserveStart): such
// a start finds its reservation gone and stops what it started. Safe to call
// multiple times via sync.Once.
func (r *DevServerRegistry) Close() {
	r.closeOnce.Do(func() {
		// Snapshot active tokens under the lock, then signal the
		// janitor and run the per-token cleanup outside the lock so
		// signalProcess (called by Unregister) doesn't reacquire mu.
		r.mu.Lock()
		r.closed = true
		tokens := make([]string, 0, len(r.entries))
		for tok := range r.entries {
			tokens = append(tokens, tok)
		}
		r.mu.Unlock()

		// Tell the janitor to stop.
		close(r.stop)

		// H5: wait for the janitor goroutine to exit BEFORE the cleanup
		// loop. Without this, the janitor's sweepExpired → Unregister path
		// may run concurrently with the loop below and send SIGTERM twice
		// to the same PID (which may have been recycled by the OS).
		<-r.stopped

		// Side by side: each stop may wait for its server to end, and shutdown
		// must not add those waits up.
		var stops sync.WaitGroup
		for _, tok := range tokens {
			stops.Add(1)
			go func(tok string) {
				defer stops.Done()
				r.Unregister(tok)
			}(tok)
		}
		stops.Wait()
		r.awaitStops(devServerCloseWait)
	})
}

// awaitStops waits until no stop is in progress and no start is under way, at
// most wait.
func (r *DevServerRegistry) awaitStops(wait time.Duration) {
	for end := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		r.mu.Lock()
		stopping, starting := r.stopping, len(r.starting)
		r.mu.Unlock()
		if stopping == 0 && starting == 0 {
			return
		}
		if !time.Now().Before(end) {
			slog.Warn("dev_servers: close ended while stops or starts were still in progress",
				"stops", stopping, "starts", starting)
			return
		}
	}
}

// runJanitor sweeps expired registrations every JanitorInterval. Exits
// when stop is closed.
func (r *DevServerRegistry) runJanitor() {
	defer close(r.stopped)
	ticker := time.NewTicker(JanitorInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.sweepExpired()
		}
	}
}

// sweepExpired removes registrations that have hit either timer. It calls
// Unregister for each so the SIGTERM path runs uniformly.
func (r *DevServerRegistry) sweepExpired() {
	now := time.Now()
	expired := r.expiredTokens(now)
	for _, tok := range expired {
		r.Unregister(tok)
	}
}

// expiredTokens collects tokens whose registration has hit either timer,
// taking the lock once and returning a snapshot. Performed without
// signaling so signaling can happen outside the lock.
func (r *DevServerRegistry) expiredTokens(now time.Time) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var expired []string
	for tok, e := range r.entries {
		if now.Sub(e.LastActivity) >= IdleTimeout || now.Sub(e.CreatedAt) >= HardTimeout {
			expired = append(expired, tok)
		}
	}
	return expired
}

// earliestExpiryLocked returns the soonest deadline (idle or hard) across
// all current registrations. Caller MUST hold r.mu. Returns the zero time
// when entries is empty.
func (r *DevServerRegistry) earliestExpiryLocked() time.Time {
	var earliest time.Time
	first := true
	for _, e := range r.entries {
		idleDeadline := e.LastActivity.Add(IdleTimeout)
		hardDeadline := e.CreatedAt.Add(HardTimeout)
		next := idleDeadline
		if hardDeadline.Before(next) {
			next = hardDeadline
		}
		if first || next.Before(earliest) {
			earliest = next
			first = false
		}
	}
	return earliest
}

// beginStopLocked counts the stop of reg, whose entry the caller has just
// removed under r.mu, and notes it under its token for callers that come
// while it runs. Caller MUST hold r.mu; stopCounted ends it.
func (r *DevServerRegistry) beginStopLocked(token string, reg *DevServerRegistration) *devServerStop {
	r.stopping++
	stop := &devServerStop{agentID: reg.AgentID, done: make(chan struct{})}
	r.stops[token] = stop
	return stop
}

// stopCounted runs a stop that its caller has counted in r.stopping, and ends
// the count when the stop is over. stop is what beginStopLocked returned, or
// nil for a stop without a registration (StopUntracked).
func (r *DevServerRegistry) stopCounted(stop *devServerStop, reg *DevServerRegistration) {
	defer func() {
		r.mu.Lock()
		r.stopping--
		if stop != nil {
			for token, s := range r.stops {
				if s == stop {
					delete(r.stops, token)
				}
			}
		}
		r.mu.Unlock()
		if stop != nil {
			close(stop.done)
		}
	}()
	r.signalProcess(reg)
}

// awaitRunning waits, without r.mu and without a signal of its own, until
// the stops in running are over, at most devServerCloseWait in all: longer
// than a stop takes by its own limits.
func (r *DevServerRegistry) awaitRunning(running []*devServerStop) {
	if len(running) == 0 {
		return
	}
	limit := time.NewTimer(devServerCloseWait)
	defer limit.Stop()
	for _, s := range running {
		select {
		case <-s.done:
		case <-limit.C:
			slog.Warn("dev_servers: a stop in progress did not end in time", "agent_id", s.agentID)
			return
		}
	}
}

// signalProcess stops the registered dev server and the processes of its group
// (stopDevServerProcess, one file per platform). Best-effort: a server that
// has already ended, or a signal that is refused, is logged and not surfaced.
// Tier 3 is gated to Linux at the tool level, so in practice this runs there.
func (r *DevServerRegistry) signalProcess(reg *DevServerRegistration) {
	stopDevServerProcess(reg.PID)
}

// generateDevServerToken creates a fresh 32-byte cryptographically-random
// token, base64-RawURL encoded (43 chars).
func generateDevServerToken() (string, error) {
	buf := make([]byte, devServerTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("dev_servers: rand.Read: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
