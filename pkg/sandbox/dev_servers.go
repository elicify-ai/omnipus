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
	// workspaceID records the workspace of the turn that reserved the preview.
	workspaceID string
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

	// child is the owner of the server's program (ConfirmStart). A stop
	// signals through it. nil when only a process number was registered.
	child *DevServerChild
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

// ErrDevServerWorkspaceGone means the workspace was deleted before reservation.
var ErrDevServerWorkspaceGone = errors.New("dev_servers: the workspace no longer exists")

// ErrDevServerStillRunning is the outcome of a stop after which something of
// the dev server still runs: the forced stop was refused, or the processes
// were still there when its wait ended. The server's link is dead either way.
var ErrDevServerStillRunning = errors.New("dev_servers: the dev server is still running after the forced stop")

// ErrDevServerStopPending is what a caller gets that waited for a stop another
// caller runs, when that stop had not ended within devServerCloseWait. The
// stop is neither confirmed nor failed.
var ErrDevServerStopPending = errors.New("dev_servers: the stop of the dev server has not ended yet")

// ErrDevServerNotRegistered is returned by FinishStart when the dev server's
// reservation has ended (its agent was removed, or it was stopped).
var ErrDevServerNotRegistered = errors.New("dev_servers: the dev server is no longer registered")

// devServerCloseWait is the one time limit of Close, counted from its start,
// for everything it waits for. It is longer than the two waits of one stop
// together. A caller that waits for somebody else's stop waits as long.
const devServerCloseWait = 6 * time.Second

// Keep a small window for late token-only lookups. Active stops and callers
// that already own the stop record never rely on this cache.
const recentDevServerFailures = 32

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
	// stops holds active stops and the last recentDevServerFailures completed
	// failures. Only completed failures enter the eviction ring: waiters own
	// their stop pointer and still read its outcome if the ring wraps.
	stops      map[string]*devServerStop
	recent     [recentDevServerFailures]*devServerStop
	recentNext int
	// starting holds the reservations of ReserveStart whose start is still
	// under way. Close waits until it is empty.
	starting        map[string]*devServerStop
	workspaceExists func(string) bool

	// onEvict is called (outside mu) after each token is removed from the
	// registry (idle/TTL expiry, manual Unregister, Close). Wired at boot
	// by the gateway to purge the firstServedTokens audit set (F-9 fix).
	// May be nil.
	onEvict func(token string)

	// hooks are observation points of the stop path. They are empty unless a
	// test build sets them.
	hooks devServerStopHooks
}

// devServerStop is one stop: whose server it ends, done, closed when the stop
// is over, and err, the stop's outcome for everybody who waits for it. err is
// set before done is closed and read only afterwards.
type devServerStop struct {
	token       string
	agentID     string
	workspaceID string
	done        chan struct{}
	err         error
}

// devServerStopHooks are the observation points of the stop path.
type devServerStopHooks struct {
	// beforeSignal runs right before each stop signal goes out. An error
	// stands in for the signal's own result; the signal is then not sent.
	beforeSignal func() error
	// beforeHardStop runs right before the forced stop. An error stands in
	// for the forced stop's result; it is then not sent.
	beforeHardStop func() error
	// joined runs when a caller starts to wait for a stop another caller runs.
	joined func()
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
	return r.reserve(agentID, "", wantPort, lo, hi, maxConcurrent, false)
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
	return r.ReserveWorkspaceStart(agentID, "", wantPort, lo, hi, maxConcurrent)
}

// SetWorkspaceLookup installs the gateway's workspace record check. The
// callback runs under the registry lock and must not call into the registry.
func (r *DevServerRegistry) SetWorkspaceLookup(exists func(string) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.workspaceExists = exists
}

// ReserveWorkspaceStart records the workspace before spawning the child.
func (r *DevServerRegistry) ReserveWorkspaceStart(agentID, workspaceID string, wantPort, lo, hi int32, maxConcurrent int) (string, int32, error) {
	return r.reserve(agentID, workspaceID, wantPort, lo, hi, maxConcurrent, true)
}

// reserve is ReservePort; start also notes the reservation as a start under way.
func (r *DevServerRegistry) reserve(
	agentID, workspaceID string,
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
	// Workspace teardown removes the record before taking this lock. It
	// either sees this reservation or this check rejects the late start.
	if workspaceID != "" && r.workspaceExists != nil && !r.workspaceExists(workspaceID) {
		return "", 0, ErrDevServerWorkspaceGone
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
		workspaceID:  workspaceID,
		CreatedAt:    now,
		LastActivity: now,
	}
	if start {
		if r.starting == nil {
			r.starting = make(map[string]*devServerStop)
		}
		r.starting[token] = &devServerStop{token: token, agentID: agentID, workspaceID: workspaceID, done: make(chan struct{})}
	}
	slog.Info("dev_servers: reserved", "agent_id", agentID, "port", port)
	return token, port, nil
}

// ConfirmReservation attaches a process number and command to a prior
// reservation and reports whether the reservation was still there. false means
// the reservation has ended in the meantime (Unregister, UnregisterByAgent or
// Close removed it): the registry does not track the process, and the caller
// stops it (StopUntracked) and fails the start.
//
// The registry knows only the number here, so a later stop addresses that
// number as it finds it. A caller that started the program itself uses
// ConfirmStart, which hands over the program's owner.
func (r *DevServerRegistry) ConfirmReservation(token string, pid int, command string) bool {
	return r.confirm(token, pid, nil, command)
}

// ConfirmStart attaches the started program (child) and its command to a prior
// reservation and reports whether the reservation was still there. From here
// on the registry looks after the program: when it ends by itself, what it
// left in its process group is ended while its number is still held, and then
// it is collected. false means the reservation has ended in the meantime: the
// caller stops the program with StopUntrackedChild and fails the start.
func (r *DevServerRegistry) ConfirmStart(token string, child *DevServerChild, command string) bool {
	if !r.confirm(token, child.PID(), child, command) {
		return false
	}
	go r.collectWhenEnded(token, child)
	return true
}

func (r *DevServerRegistry) confirm(token string, pid int, child *DevServerChild, command string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[token]
	if !ok {
		return false
	}
	e.PID = pid
	e.child = child
	e.Command = command
	r.finishReservationLocked(token) // the start is over: the server is registered
	return true
}

// collectWhenEnded waits for the end of a registered program, ends what is
// left of its group while the program's number is still held, and collects
// the program. When somebody else stops the server, it waits for that stop
// first, however long it takes: nothing is signalled after the collection.
func (r *DevServerRegistry) collectWhenEnded(token string, child *DevServerChild) {
	<-child.Ended()
	if _, err := r.stopToken(token, -1, true, child); err != nil {
		slog.Warn("dev_servers: the dev server's program ended, and something of it still runs",
			"pid", child.PID(), "error", err)
	}
	child.Collect()
}

// FinishStart is the last look before a started dev server's link is handed
// out. Under the registry's lock it checks that the reservation still exists
// and runs lastLook (the caller's own conditions; it must not block). nil
// means the link may be handed out: a stop cannot have come in between
// unnoticed, and one that comes later ends the link like any other stop.
// Otherwise it returns ErrRegistryClosed, ErrDevServerNotRegistered or
// lastLook's error.
func (r *DevServerRegistry) FinishStart(token string, lastLook func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[token]; !ok {
		if r.closed {
			return ErrRegistryClosed
		}
		return ErrDevServerNotRegistered
	}
	if lastLook != nil {
		return lastLook()
	}
	return nil
}

// StopUntracked ends a started dev server that has no registration, by its
// process number: the one whose reservation (token) ConfirmReservation no
// longer found. It returns when the stop is over, and Close waits for it like
// for every other stop. It ends a start that ReserveStart noted.
func (r *DevServerRegistry) StopUntracked(token string, pid int) {
	if err := r.stopUntracked(token, &DevServerRegistration{PID: pid}); err != nil {
		slog.Warn("dev_servers: an untracked dev server is still running after its stop", "pid", pid, "error", err)
	}
}

// StopUntrackedChild ends a started program whose reservation (token)
// ConfirmStart no longer found, and collects it. It returns the stop's
// outcome when the stop is over: nil, or ErrDevServerStillRunning. Close waits
// for it like for every other stop. It ends a start that ReserveStart noted.
func (r *DevServerRegistry) StopUntrackedChild(token string, child *DevServerChild) error {
	err := r.stopUntracked(token, &DevServerRegistration{PID: child.PID(), child: child})
	// After the stop: a program that is still running is collected when it ends.
	go child.Collect()
	return err
}

func (r *DevServerRegistry) stopUntracked(token string, reg *DevServerRegistration) error {
	r.mu.Lock()
	start := r.starting[token]
	delete(r.starting, token)
	if start != nil {
		reg.AgentID, reg.workspaceID = start.agentID, start.workspaceID
	}
	// Under the same lock, so Close and workspace deletion see either the
	// reservation or the real stop of its child (never a gap between them).
	stop := r.beginStopLocked(token, reg)
	r.mu.Unlock()
	err := r.runStop(stop, reg)
	if start != nil {
		start.err = err
		close(start.done)
	}
	return err
}

// ReleaseReservation gives a reservation back when its start failed before a
// process existed. It ends a start that ReserveStart noted.
func (r *DevServerRegistry) ReleaseReservation(token string) {
	r.Unregister(token)
	r.mu.Lock()
	r.finishReservationLocked(token)
	r.mu.Unlock()
}

func (r *DevServerRegistry) finishReservationLocked(token string) {
	if start := r.starting[token]; start != nil {
		delete(r.starting, token)
		close(start.done)
	}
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

// Unregister removes the registration matching token and stops its server.
// Returns true when an entry was removed. When another caller has removed it
// and is still stopping the server, it waits for that stop and returns false.
// A stop after which something still runs is logged here; StopPreview returns
// that outcome instead.
//
// Used by:
// - The agent-deletion handler (/B6 — kill any active dev server
// when the agent is deleted).
// - The janitor (idle/hard-cap expiry).
// - Operators via a future admin endpoint.
func (r *DevServerRegistry) Unregister(token string) bool {
	removed, err := r.stopToken(token, devServerCloseWait, false, nil)
	if err != nil {
		slog.Warn("dev_servers: the dev server's stop did not end it", "error", err)
	}
	return removed
}

// StopPreview ends the dev server registered under token and returns the
// stop's outcome: nil when nothing of it runs any more (also when there was
// nothing to stop), ErrDevServerStillRunning when something still runs after
// the forced stop, ErrDevServerStopPending when another caller's stop had not
// ended in time. The server's link is dead as soon as the stop starts. Late
// token-only callers get the outcome while it is in the recent-failure window.
func (r *DevServerRegistry) StopPreview(token string) error {
	_, err := r.stopToken(token, devServerCloseWait, false, nil)
	return err
}

// StopStartedPreview is StopPreview for the tool that started child. Unlike a
// token-only lookup, it can read its own outcome even after cache eviction.
func (r *DevServerRegistry) StopStartedPreview(token string, child *DevServerChild) error {
	_, err := r.stopToken(token, devServerCloseWait, false, child)
	return err
}

// stopToken is Unregister and StopPreview: removed says whether this call
// removed the registration, err is the stop's outcome. A caller that finds a
// stop of that token instead of a registration waits for it, at most wait
// (without limit when wait is negative). byItself says that the caller stops
// the server because its program has ended by itself; when this call then
// removes the registration, the program's owner is told so in the same step
// (DevServerChild.EndedByItself).
func (r *DevServerRegistry) stopToken(token string, wait time.Duration, byItself bool, child *DevServerChild) (removed bool, err error) {
	r.mu.Lock()
	reg, ok := r.entries[token]
	if !ok {
		stop := r.stops[token]
		if child != nil {
			if owned := child.stop.Load(); owned != nil && owned.token == token {
				stop = owned
			}
		}
		r.mu.Unlock()
		if stop == nil {
			return false, nil
		}
		return false, r.awaitStop(stop, wait)
	}
	delete(r.entries, token)
	if byItself && reg.child != nil {
		reg.child.byItself.Store(true)
	}
	stop := r.beginStopLocked(token, reg)
	cb := r.onEvict
	r.mu.Unlock()

	// The signals go out outside the lock: a stop may wait some seconds.
	err = r.runStop(stop, reg)
	slog.Info("dev_servers: unregistered",
		"agent_id", reg.AgentID,
		"port", reg.Port,
		"pid", reg.PID,
	)
	// F-9: notify audit set outside the lock.
	if cb != nil {
		cb(token)
	}
	return true, err
}

// UnregisterByAgent removes any registration owned by agentID and stops its
// server. Returns true when an entry was removed. Idempotent. When none is
// left it waits for the stops in progress of that agent's servers, like
// Unregister, and returns false.
func (r *DevServerRegistry) UnregisterByAgent(agentID string) bool {
	r.mu.Lock()
	var foundToken string
	for tok, e := range r.entries {
		if e.AgentID == agentID {
			foundToken = tok
			break
		}
	}
	var running []*devServerStop
	if foundToken == "" {
		for _, s := range r.stops {
			if s.agentID == agentID {
				running = append(running, s)
			}
		}
	}
	r.mu.Unlock()
	if foundToken != "" {
		// Another caller may take the registration first; this call then
		// waits for that caller's stop.
		return r.Unregister(foundToken)
	}
	limit := time.Now().Add(devServerCloseWait)
	for _, s := range running {
		if err := r.awaitStop(s, max(time.Until(limit), 0)); err != nil {
			slog.Warn("dev_servers: a stop of the agent's dev server did not end it",
				"agent_id", agentID, "error", err)
		}
	}
	return false
}

// StopWorkspace revokes only previews in the removed workspace and waits for
// their existing stop path. A reservation without a registered child is also
// revoked; its caller releases it or stops the child when the spawn returns.
func (r *DevServerRegistry) StopWorkspace(workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	limit := time.Now().Add(devServerCloseWait)
	r.mu.Lock()
	taken := r.takeLocked(func(reg *DevServerRegistration) bool { return reg.workspaceID == workspaceID })
	cb := r.onEvict
	var pending []*devServerStop
	for _, stop := range r.stops {
		if stop.workspaceID == workspaceID {
			pending = append(pending, stop)
		}
	}
	for _, start := range r.starting {
		if start.workspaceID == workspaceID {
			pending = append(pending, start)
		}
	}
	r.mu.Unlock()
	for _, item := range taken {
		go r.runTaken(item, cb)
	}
	var outcome error
	for _, stop := range pending {
		outcome = errors.Join(outcome, r.awaitStop(stop, max(time.Until(limit), 0)))
	}
	return outcome
}

// Count returns the number of active registrations.
func (r *DevServerRegistry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Close stops the janitor goroutine and every registered server. From then
// on the registry takes no registration (ErrRegistryClosed). It has one time
// limit, devServerCloseWait from its start, for everything it waits for, side
// by side: the stops of the servers it found registered, an expiry sweep that
// is running, the stops other callers have in progress, and the starts under
// way (ReserveStart): such a start finds its reservation gone and stops what
// it started. What has not ended at the limit is logged. Safe to call
// multiple times via sync.Once.
func (r *DevServerRegistry) Close() {
	r.closeOnce.Do(func() {
		limit := time.Now().Add(devServerCloseWait)

		// Everything registered leaves the registry in one step, under the
		// lock, so each server is stopped by exactly one caller.
		r.mu.Lock()
		r.closed = true
		taken := r.takeLocked(func(*DevServerRegistration) bool { return true })
		cb := r.onEvict
		r.mu.Unlock()

		// Tell the janitor to stop. A sweep it is in the middle of has its
		// stops counted like every other stop.
		close(r.stop)

		for _, t := range taken {
			go r.runTaken(t, cb)
		}
		r.awaitQuiet(limit)
	})
}

// devServerTaken is a registration taken out of the registry, with its stop.
type devServerTaken struct {
	token string
	reg   *DevServerRegistration
	stop  *devServerStop
}

// takeLocked removes the registrations pick chooses and begins their stops.
// Caller MUST hold r.mu, and runs each stop afterwards (runTaken).
func (r *DevServerRegistry) takeLocked(pick func(*DevServerRegistration) bool) []devServerTaken {
	var taken []devServerTaken
	for tok, reg := range r.entries {
		if !pick(reg) {
			continue
		}
		delete(r.entries, tok)
		taken = append(taken, devServerTaken{token: tok, reg: reg, stop: r.beginStopLocked(tok, reg)})
	}
	return taken
}

// runTaken runs the stop of a taken registration.
func (r *DevServerRegistry) runTaken(t devServerTaken, onEvict func(token string)) {
	// F-9: the link is dead already; the audit set learns it without
	// waiting for the processes.
	if onEvict != nil {
		onEvict(t.token)
	}
	if err := r.runStop(t.stop, t.reg); err != nil {
		slog.Warn("dev_servers: the dev server's stop did not end it",
			"agent_id", t.reg.AgentID, "port", t.reg.Port, "error", err)
	}
	slog.Info("dev_servers: unregistered",
		"agent_id", t.reg.AgentID,
		"port", t.reg.Port,
		"pid", t.reg.PID,
	)
}

// awaitQuiet waits until the janitor has ended, no stop is in progress and no
// start is under way, at most until limit.
func (r *DevServerRegistry) awaitQuiet(limit time.Time) {
	for ; ; time.Sleep(20 * time.Millisecond) {
		sweeping := true
		select {
		case <-r.stopped:
			sweeping = false
		default:
		}
		r.mu.Lock()
		stopping, starting := r.stopping, len(r.starting)
		r.mu.Unlock()
		if !sweeping && stopping == 0 && starting == 0 {
			return
		}
		if !time.Now().Before(limit) {
			slog.Warn("dev_servers: close reached its time limit while stops or starts were still in progress",
				"stops", stopping, "starts", starting, "sweep_running", sweeping)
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

// sweepExpired removes the registrations that have hit either timer and
// stops their servers side by side. It returns when those stops are over.
// After Close it does nothing: Close has taken every registration.
func (r *DevServerRegistry) sweepExpired() {
	now := time.Now()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	taken := r.takeLocked(func(e *DevServerRegistration) bool {
		return now.Sub(e.LastActivity) >= IdleTimeout || now.Sub(e.CreatedAt) >= HardTimeout
	})
	cb := r.onEvict
	r.mu.Unlock()

	var stops sync.WaitGroup
	for _, t := range taken {
		stops.Add(1)
		go func(t devServerTaken) {
			defer stops.Done()
			r.runTaken(t, cb)
		}(t)
	}
	stops.Wait()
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
// removed under r.mu (or which never had one), and notes it under its token
// for callers that come while it runs. Caller MUST hold r.mu; runStop ends it.
func (r *DevServerRegistry) beginStopLocked(token string, reg *DevServerRegistration) *devServerStop {
	r.stopping++
	stop := &devServerStop{token: token, agentID: reg.AgentID, workspaceID: reg.workspaceID, done: make(chan struct{})}
	r.stops[token] = stop
	if reg.child != nil {
		reg.child.stop.Store(stop)
	}
	return stop
}

// runStop publishes the outcome before waking waiters. Failed stops have a
// bounded token cache; an owned child and any existing waiters keep the exact
// outcome independently of the cache.
func (r *DevServerRegistry) runStop(stop *devServerStop, reg *DevServerRegistration) error {
	r.mu.Lock()
	hooks := r.hooks
	r.mu.Unlock()
	err := stopDevServerProcess(reg.PID, reg.child, hooks)

	r.mu.Lock()
	defer r.mu.Unlock()
	stop.err = err
	close(stop.done)
	r.stopping--
	if r.stops[stop.token] != stop {
		return err // a later stop of this token is already tracked
	}
	if err == nil {
		delete(r.stops, stop.token)
		return nil
	}
	old := r.recent[r.recentNext]
	if old != nil && r.stops[old.token] == old {
		delete(r.stops, old.token)
	}
	r.recent[r.recentNext] = stop
	r.recentNext = (r.recentNext + 1) % len(r.recent)
	return err
}

// awaitStop waits, without r.mu and without a signal of its own, until stop
// is over, and returns its outcome. It waits at most wait (without limit when
// wait is negative) and then returns ErrDevServerStopPending.
func (r *DevServerRegistry) awaitStop(stop *devServerStop, wait time.Duration) error {
	select {
	case <-stop.done:
		return stop.err
	default:
	}
	r.mu.Lock()
	joined := r.hooks.joined
	r.mu.Unlock()
	if joined != nil {
		joined()
	}
	var limit <-chan time.Time
	if wait >= 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		limit = timer.C
	}
	select {
	case <-stop.done:
		return stop.err
	case <-limit:
		return fmt.Errorf("%w (agent %s)", ErrDevServerStopPending, stop.agentID)
	}
}

// signalProcess stops the registered dev server and the processes of its group
// (stopDevServerProcess, one file per platform), outside any stop the registry
// counts. An outcome with something still running is logged.
// Tier 3 is gated to Linux at the tool level, so in practice this runs there.
func (r *DevServerRegistry) signalProcess(reg *DevServerRegistration) {
	r.mu.Lock()
	hooks := r.hooks
	r.mu.Unlock()
	if err := stopDevServerProcess(reg.PID, reg.child, hooks); err != nil {
		slog.Warn("dev_servers: the dev server's stop did not end it", "pid", reg.PID, "error", err)
	}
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
