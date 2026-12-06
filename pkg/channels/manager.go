// Omnipus - Ultra-lightweight personal AI agent
// Inspired by and based on nanobot: https://github.com/HKUDS/nanobot
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package channels

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/commands"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/constants"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/health"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	defaultChannelQueueSize = 16
	defaultRateLimit        = 10 // default 10 msg/s
	maxRetries              = 3
	rateLimitDelay          = 1 * time.Second
	baseBackoff             = 500 * time.Millisecond
	maxBackoff              = 8 * time.Second

	janitorInterval = 10 * time.Second
	typingStopTTL   = 5 * time.Minute
	placeholderTTL  = 10 * time.Minute

	// dropNoticePrefix tags user-facing drop notifications so that a
	// notification which itself gets dropped (queue still full) is only logged
	// and never re-notified — preventing an amplification loop.
	dropNoticePrefix = "\x00omnipus-drop-notice\x00"
)

// typingEntry wraps a typing stop function with a creation timestamp for TTL eviction.
type typingEntry struct {
	stop      func()
	createdAt time.Time
}

// reactionEntry wraps a reaction undo function with a creation timestamp for TTL eviction.
type reactionEntry struct {
	undo      func()
	createdAt time.Time
}

// placeholderEntry wraps a placeholder ID with a creation timestamp for TTL eviction.
type placeholderEntry struct {
	id        string
	createdAt time.Time
}

// streamEntry marks that a stream finalized a message for a channel:chatID,
// carrying a creation timestamp so the TTL janitor can evict stale markers that
// were never consumed by preSend/preSendMedia (e.g. when the agent errors after
// Finalize and never publishes an outbound message for the key).
type streamEntry struct {
	createdAt time.Time
}

// channelRateConfig maps channel name to per-second rate limit.
var channelRateConfig = map[string]float64{
	"telegram": 20,
	"discord":  1,
	"slack":    1,
	"matrix":   2,
	"line":     10,
	"qq":       5,
	"irc":      2,
}

type channelWorker struct {
	ch         Channel
	queue      chan bus.OutboundMessage
	mediaQueue chan bus.OutboundMediaMessage
	done       chan struct{}
	mediaDone  chan struct{}
	limiter    *rate.Limiter
	// gen is the dispatch generation (Manager.dispatchGen) the worker's
	// goroutines run on. A reload joins only workers of the generation it
	// cancelled, never one started on its own new context during its
	// unlocked handoff (gate r3 CR-T2-R3-01).
	gen uint64
}

// ChannelInitError records an enabled channel that failed to construct.
// Name is the registry identifier (e.g. "whatsapp_native") as passed to
// recordChannelFailure; Channel is the human-readable display name
// (e.g. "WhatsApp Native"). Both are populated on every failure.
//
// CredentialScoped marks a failure whose plausible cause is that one of the
// instance's configured credential references did not resolve into the secret
// bundle (#1277, founder decision 2026-10-12): at least one of the refs
// credentials.CredentialRefs declares is absent from the bundle the factory
// was handed. Such a failure is recorded and surfaced (FailedChannels, the
// Settings degraded overlay, doctor) but does NOT abort boot or roll a reload
// back — only the affected integration is down, exactly like a provider whose
// api_key_ref is missing. Failures with the flag false keep the historical
// boot-fatal semantics (a constructor bug, an unregistered factory).
type ChannelInitError struct {
	Name             string // registry id, e.g. "whatsapp_native"
	Channel          string // human-readable display name, e.g. "WhatsApp Native"
	Err              error
	CredentialScoped bool // #1277: at least one configured ref is missing from the bundle
}

func (e *ChannelInitError) Error() string {
	return fmt.Sprintf("channel %q: %v", e.Channel, e.Err)
}

func (e *ChannelInitError) Unwrap() error { return e.Err }

type Manager struct {
	channels map[string]Channel
	workers  map[string]*channelWorker
	bus      *bus.MessageBus
	config   *config.Config
	// liveCfg mirrors config for lock-free reads from workers (see liveConfig).
	liveCfg atomic.Pointer[config.Config]
	// policySource is the live policy source of the dispatch and dequeue
	// start checks (FR-044, SetPolicySource); read lock-free.
	policySource atomic.Pointer[func() *config.Config]
	// Test-only observation points (manager_test_hooks.go); nil in production.
	beforeDequeueStartHook    atomic.Pointer[func(msg bus.OutboundMessage)]
	reloadWriteLockHook       atomic.Pointer[func(stage string)]
	workerJoinHook            atomic.Pointer[func(instance, phase string)]
	workerJoinObservationHook atomic.Pointer[func(WorkerJoinObservation)]
	// returnRefusalObserver is told about answers the return-route check refused.
	returnRefusalObserver atomic.Pointer[ReturnRefusalObserver]
	secrets               credentials.SecretBundle // resolved plaintext secrets; never written to env
	mediaStore            media.MediaStore
	dispatchTask          *asyncTask
	dispatchCtx           context.Context // stored so RegisterChannel can spin up workers after Start
	dispatchGen           uint64          // increments with every new dispatchCtx; tags its workers
	mux                   *dynamicServeMux
	httpServer            *http.Server
	mu                    sync.RWMutex
	placeholders          sync.Map          // "channel:chatID" → placeholderEntry
	typingStops           sync.Map          // "channel:chatID" → typingEntry
	reactionUndos         sync.Map          // "channel:chatID" → reactionEntry
	streamActive          sync.Map          // "channel:chatID" → streamEntry (set when streamer.Finalize sent the message)
	channelHashes         map[string]string // channel name → config hash
	resourceConfigOrders  map[string]uint64 // originating snapshot carried by each constructed resource
	// pendingDisposals pins failed cleanup across reloads until that exact
	// resource stops. It is independent of config hashes and restart intents.
	pendingDisposals map[string]Channel
	// credSigs mirrors channelHashes with a credential-availability signature
	// per enabled instance (#1277): which of the instance's configured refs
	// were present in the bundle when the hash was committed. Reload diffs it
	// so a secret that disappears (deleted, unreadable) or reappears
	// re-initializes exactly that instance even though its config bytes did
	// not change.
	credSigs          map[string]string
	streamFallback    bus.StreamDelegate // optional fallback for channels not in m.channels (e.g., webchat WebSocket)
	failedChannels    []ChannelInitError // enabled channels that failed to start
	cancelInterceptor CancelRequester    // set after construction via SetCancelInterceptor; may be nil

	// steerAudience is ADR-091 I-5's injected steer.AudienceResolver
	// (injected into every package that hosts a
	// boundary — pkg/channels for boundary 7). Nil until
	// SetSteerAudienceResolver is called — GetStreamer then falls back to
	// today's parentSpawnCallID-only suppression.
	steerAudience steer.AudienceResolver
	// steerObserver is the paired steer.BoundaryObserver; defaults to
	// steer.NopBoundaryObserver{} once steerAudience is wired.
	steerObserver steer.BoundaryObserver

	// pairingObserver, if set before StartAll, is wired into every channel that
	// implements PairingObservable so linked-device pairing updates (QR/status)
	// reach the SPA (#283). channelID is the channel name (e.g. "whatsapp_native").
	pairingObserver func(channelID string, status PairingStatus, qr, message string)
	// pairingAttemptObserver receives attempt-carrying pairing progress from
	// PairingAttemptObservable channels (gate r3 M8).
	pairingAttemptObserver func(channelID, attemptID string, status PairingStatus, qr, message string)
	// pairingAttempts is the manager-owned pairing-attempt store (gate r3).
	// It is reached without m.mu: a pairing observer reads it from inside a
	// channel's Start, which runs under m.mu.
	pairingAttempts atomic.Pointer[PairingAttempts]
	// forcedRestarts names instances the next reload restarts even with an
	// unchanged configuration (RequestRestart), each with the pairing attempt
	// it restarts for ("" for none): a restart for an attempt that is no
	// longer ready is dropped (gate r4 R4-A01).
	forcedRestarts map[string]pairingRestartIntent
	// startErrors keeps each channel's last Start failure (cleared when it
	// starts), so an approved connect can name the cause (gate r2 T2-SF-10).
	startErrors map[string]error
	// applied is the pending-application marker state (FR-050 leg 5;
	// manager_applied.go). It has its own lock.
	applied applicationMarkers
	// reloadHandoffHook is a test seam (gate r3 CR-T2-R3-01): it runs while a
	// reload waits for the old dispatchers with m.mu released. Nil in production.
	reloadHandoffHook func()
}

// SetPairingObserver registers a callback to receive linked-device pairing
// updates (QR/status) from all PairingObservable channels and propagates it to
// channels already initialized — mirroring SetCancelInterceptor, since the
// channels map is populated during NewManager (#283).
func (m *Manager) SetPairingObserver(fn func(channelID string, status PairingStatus, qr, message string)) {
	m.mu.Lock()
	m.pairingObserver = fn
	for name, ch := range m.channels {
		if obs, ok := ch.(PairingObservable); ok {
			chName := name
			obs.SetPairingObserver(func(status PairingStatus, qr, message string) {
				fn(chName, status, qr, message)
			})
		}
	}
	m.mu.Unlock()
}

// SetPairingAttemptObserver registers the attempt-carrying pairing callback
// and propagates it to channels already initialized (gate r3 M8).
func (m *Manager) SetPairingAttemptObserver(fn func(channelID, attemptID string, status PairingStatus, qr, message string)) {
	m.mu.Lock()
	m.pairingAttemptObserver = fn
	for name, ch := range m.channels {
		if obs, ok := ch.(PairingAttemptObservable); ok {
			chName := name
			obs.SetPairingAttemptObserver(func(attemptID string, status PairingStatus, qr, message string) {
				fn(chName, attemptID, status, qr, message)
			})
		}
	}
	m.mu.Unlock()
}

type asyncTask struct {
	cancel context.CancelFunc
	// wg tracks the dispatcher goroutines bound to this task's context so a
	// caller can wait for them to actually EXIT, not merely be signalled.
	//
	// Cancelling is not enough before closing a worker queue: enqueueOutbound
	// selects on `w.queue <- msg` and `<-ctx.Done()`, and a select whose send
	// case is already runnable can take it even though the context is done —
	// so a cancel-then-close still races, and a send on a closed channel
	// PANICS. The race detector caught exactly this pair once pkg/gateway
	// became race-buildable:
	//
	//	Write at … runtime.closechan() ← Manager.StopAll        manager.go:986
	//	Read  at … runtime.chansend()  ← Manager.enqueueOutbound manager.go:1328
	//
	// Never Wait() while holding m.mu: dispatchLoop takes m.mu.RLock to
	// resolve a worker, so a dispatcher mid-loop would deadlock against the
	// write lock. StopAll drops the lock for the wait deliberately.
	wg sync.WaitGroup
}

// ChannelRegistered reports whether a channel with the given name is currently
// registered (constructed and tracked) on this manager. Used by the scheduled
// runner to validate a deliver=true target before publishing, so a publish to a
// channel nobody is subscribed to is recorded as a failure instead of a silent
// success (M2).
func (m *Manager) ChannelRegistered(name string) bool {
	if name == "" {
		return false
	}
	m.mu.RLock()
	_, ok := m.channels[name]
	m.mu.RUnlock()
	return ok
}

// RecordPlaceholder registers a placeholder message for later editing.
// Implements PlaceholderRecorder.
func (m *Manager) RecordPlaceholder(channel, chatID, placeholderID string) {
	key := channel + ":" + chatID
	m.placeholders.Store(key, placeholderEntry{id: placeholderID, createdAt: time.Now()})
}

// SendPlaceholder sends a "Thinking…" placeholder for the given channel/chatID
// and records it for later editing. Returns true if a placeholder was sent.
func (m *Manager) SendPlaceholder(ctx context.Context, channel, chatID string) bool {
	m.mu.RLock()
	ch, ok := m.channels[channel]
	m.mu.RUnlock()
	if !ok {
		return false
	}
	pc, ok := ch.(PlaceholderCapable)
	if !ok {
		return false
	}
	phID, err := pc.SendPlaceholder(ctx, chatID)
	if err != nil {
		logger.DebugCF("channels", "SendPlaceholder failed", map[string]any{
			"channel": channel, "chat_id": chatID, "error": err.Error(),
		})
		return false
	}
	if phID == "" {
		return false
	}
	m.RecordPlaceholder(channel, chatID, phID)
	return true
}

// RecordTypingStop registers a typing stop function for later invocation.
// Implements PlaceholderRecorder.
func (m *Manager) RecordTypingStop(channel, chatID string, stop func()) {
	key := channel + ":" + chatID
	entry := typingEntry{stop: stop, createdAt: time.Now()}
	if previous, loaded := m.typingStops.Swap(key, entry); loaded {
		if oldEntry, ok := previous.(typingEntry); ok && oldEntry.stop != nil {
			oldEntry.stop()
		}
	}
}

// InvokeTypingStop invokes the registered typing stop function for the given channel and chatID.
// It is safe to call even when no typing indicator is active (no-op).
// Used by the agent loop to stop typing when processing completes (success, error, or panic),
// regardless of whether an outbound message is published.
func (m *Manager) InvokeTypingStop(channel, chatID string) {
	key := channel + ":" + chatID
	if v, loaded := m.typingStops.LoadAndDelete(key); loaded {
		if entry, ok := v.(typingEntry); ok {
			entry.stop()
		}
	}
}

// RecordReactionUndo registers a reaction undo function for later invocation.
// Implements PlaceholderRecorder.
func (m *Manager) RecordReactionUndo(channel, chatID string, undo func()) {
	key := channel + ":" + chatID
	m.reactionUndos.Store(key, reactionEntry{undo: undo, createdAt: time.Now()})
}

// preSend handles typing stop, reaction undo, and placeholder editing before sending a message.
// Returns true if the message was already delivered (skip Send).
func (m *Manager) preSend(ctx context.Context, name string, msg bus.OutboundMessage, ch Channel) bool {
	key := name + ":" + msg.ChatID

	// 1. Stop typing
	if v, loaded := m.typingStops.LoadAndDelete(key); loaded {
		if entry, ok := v.(typingEntry); ok {
			entry.stop() // idempotent, safe
		}
	}

	// 2. Undo reaction
	if v, loaded := m.reactionUndos.LoadAndDelete(key); loaded {
		if entry, ok := v.(reactionEntry); ok {
			entry.undo() // idempotent, safe
		}
	}

	// 3. If a stream already finalized this message, delete the placeholder and skip send
	if _, loaded := m.streamActive.LoadAndDelete(key); loaded {
		if v, loaded := m.placeholders.LoadAndDelete(key); loaded {
			if entry, ok := v.(placeholderEntry); ok && entry.id != "" {
				// Prefer deleting the placeholder (cleaner UX than editing to same content)
				if deleter, ok := ch.(MessageDeleter); ok {
					deleter.DeleteMessage(ctx, msg.ChatID, entry.id) // best effort
				} else if editor, ok := ch.(MessageEditor); ok {
					// F10: a content-carrying edit is a delivery - re-check the
					// captured route AFTER the cleanup callbacks above ran.
					if !m.refuseReturnRoute(m.liveConfig(), msg, "edit") {
						return true // refused: nothing is delivered, Send is skipped too
					}
					editor.EditMessage(ctx, msg.ChatID, entry.id, msg.Content) // fallback
				}
			}
		}
		return true
	}

	// 4. Try editing placeholder
	if v, loaded := m.placeholders.LoadAndDelete(key); loaded {
		if entry, ok := v.(placeholderEntry); ok && entry.id != "" {
			if editor, ok := ch.(MessageEditor); ok {
				// F10: re-check the captured route immediately before the edit,
				// after the cleanup callbacks (typing stop, reaction undo) ran.
				if !m.refuseReturnRoute(m.liveConfig(), msg, "edit") {
					return true // refused: nothing is delivered, Send is skipped too
				}
				if err := editor.EditMessage(ctx, msg.ChatID, entry.id, msg.Content); err == nil {
					return true // edited successfully, skip Send
				} else {
					logger.WarnCF(
						"channels",
						"Placeholder edit failed, falling through to Send",
						map[string]any{
							"channel":        name,
							"chat_id":        msg.ChatID,
							"placeholder_id": entry.id,
							"error":          err.Error(),
						},
					)
				}
				// edit failed → fall through to normal Send
			}
		}
	}

	return false
}

// preSendMedia handles typing stop, reaction undo, and placeholder cleanup
// before sending media attachments. Unlike preSend for text messages, media
// delivery never edits the placeholder because there is no text payload to
// replace it with; it only attempts to delete the placeholder when possible.
func (m *Manager) preSendMedia(ctx context.Context, name string, msg bus.OutboundMediaMessage, ch Channel) {
	key := name + ":" + msg.ChatID

	// 1. Stop typing
	if v, loaded := m.typingStops.LoadAndDelete(key); loaded {
		if entry, ok := v.(typingEntry); ok {
			entry.stop() // idempotent, safe
		}
	}

	// 2. Undo reaction
	if v, loaded := m.reactionUndos.LoadAndDelete(key); loaded {
		if entry, ok := v.(reactionEntry); ok {
			entry.undo() // idempotent, safe
		}
	}

	// 3. Clear any finalized stream marker for this chat before media delivery.
	m.streamActive.LoadAndDelete(key)

	// 4. Delete placeholder if present.
	if v, loaded := m.placeholders.LoadAndDelete(key); loaded {
		if entry, ok := v.(placeholderEntry); ok && entry.id != "" {
			if deleter, ok := ch.(MessageDeleter); ok {
				deleter.DeleteMessage(ctx, msg.ChatID, entry.id) // best effort
			}
		}
	}
}

func NewManager(
	cfg *config.Config,
	secrets credentials.SecretBundle,
	messageBus *bus.MessageBus,
	store media.MediaStore,
) (*Manager, error) {
	m := &Manager{
		channels:      make(map[string]Channel),
		workers:       make(map[string]*channelWorker),
		bus:           messageBus,
		config:        cfg,
		secrets:       secrets,
		mediaStore:    store,
		channelHashes: make(map[string]string),
	}
	m.liveCfg.Store(cfg)

	// Register as streaming delegate so the agent loop can obtain streamers
	messageBus.SetStreamDelegate(m)

	if err := m.initChannels(cfg.Channels); err != nil {
		return nil, err
	}

	// Store initial config hashes for all channels
	m.channelHashes = toChannelHashes(cfg)
	// #1277: and the initial credential-availability signatures, so a reload
	// can tell a secret-set change from an unchanged config.
	m.credSigs = credentialSignatures(cfg, secrets)

	return m, nil
}

// NewManagerForTesting creates a minimal Manager with pre-seeded ChannelInitError
// entries accessible via FailedChannels(). No real channels are constructed and
// no MessageBus or MediaStore is required.
//
// This constructor exists so integration tests in external packages (e.g.
// pkg/gateway) can inject degraded state into a Manager without needing a live
// credential store, network connectivity, or a real channel factory.  Production
// code should use NewManager; callers of this function must only appear in
// _test.go files.
func NewManagerForTesting(failed []ChannelInitError) *Manager {
	m := &Manager{
		channels:      make(map[string]Channel),
		workers:       make(map[string]*channelWorker),
		channelHashes: make(map[string]string),
	}
	m.failedChannels = append(m.failedChannels, failed...)
	return m
}

// SetStreamFallback registers a fallback StreamDelegate for channels not managed
// by the Manager (e.g., the webchat WebSocket handler).
func (m *Manager) SetStreamFallback(d bus.StreamDelegate) {
	m.streamFallback = d
}

// SetCancelInterceptor registers the CancelRequester (typically the agent
// loop) so that Tier B text-parsing channels can fire /cancel. Must be called
// after the Manager is constructed and before channels receive messages.
// It is safe to call multiple times (last write wins).
func (m *Manager) SetCancelInterceptor(ci CancelRequester) {
	m.mu.Lock()
	m.cancelInterceptor = ci
	// Propagate to all channels already initialized.
	for _, ch := range m.channels {
		if setter, ok := ch.(interface{ SetCancelInterceptor(ci CancelRequester) }); ok {
			setter.SetCancelInterceptor(ci)
		}
	}
	m.mu.Unlock()
}

// SetSteerAudienceResolver injects ADR-091 I-5's steer.AudienceResolver and
// steer.BoundaryObserver (boundary 7, FR-B-001/FR-B-014). A nil observer
// defaults to steer.NopBoundaryObserver{}. Mirrors SetCancelInterceptor's
// "set after construction, last write wins" contract — GetStreamer reads it
// live, so no already-open stream needs re-wiring.
func (m *Manager) SetSteerAudienceResolver(resolver steer.AudienceResolver, observer steer.BoundaryObserver) {
	if observer == nil {
		observer = steer.NopBoundaryObserver{}
	}
	m.mu.Lock()
	m.steerAudience = resolver
	m.steerObserver = observer
	m.mu.Unlock()
}

// GetStreamer implements bus.StreamDelegate.
// It checks if the named channel supports streaming and returns a Streamer.
// Falls back to streamFallback for channels not in the Manager (e.g., webchat).
func (m *Manager) GetStreamer(ctx context.Context, channelName, chatID, sessionID string) (bus.Streamer, bool) {
	m.mu.RLock()
	ch, exists := m.channels[channelName]
	resolver, observer := m.steerAudience, m.steerObserver
	m.mu.RUnlock()

	if !exists {
		if m.streamFallback != nil {
			return m.streamFallback.GetStreamer(ctx, channelName, chatID, sessionID)
		}
		return nil, false
	}

	sc, ok := ch.(StreamingCapable)
	if !ok {
		// Channel exists but doesn't implement StreamingCapable —
		// try the fallback (e.g., webchat channel delegates streaming to WSHandler)
		if m.streamFallback != nil {
			return m.streamFallback.GetStreamer(ctx, channelName, chatID, sessionID)
		}
		return nil, false
	}

	streamer, err := sc.BeginStream(ctx, chatID)
	if err != nil {
		logger.DebugCF("channels", "Streaming unavailable, falling back to placeholder", map[string]any{
			"channel": channelName,
			"error":   err.Error(),
		})
		return nil, false
	}

	// ADR-091 boundary 7 (FR-B-001): a steered session's
	// audience is resolved ONCE here (not per Update call — the resolver is
	// a store read, and this is the hot streaming path) and stamped onto
	// the wrapper below, alongside today's parentSpawnCallID suppression.
	// audienceFor also calls steer.BoundaryObserver.Observe before this
	// decision is acted on (FR-B-014).
	audience := steer.AudienceUser
	if resolver != nil && sessionID != "" {
		if observer == nil {
			observer = steer.NopBoundaryObserver{}
		}
		resolved, _, aerr := resolver.Audience(ctx, sessionID)
		if aerr != nil {
			resolved = steer.AudienceNone
		}
		observer.Observe(steer.BoundaryExternalChannelStreaming, sessionID, resolved)
		audience = resolved
	}

	// Mark completed root streams so preSend knows to clean up the placeholder.
	// Streams stamped with a non-empty parentSpawnCallID, OR whose audience
	// is not the user, are suppressed by the wrapper and never marked active.
	key := channelName + ":" + chatID
	return &finalizeHookStreamer{
		Streamer:   streamer,
		onFinalize: func() { m.streamActive.Store(key, streamEntry{createdAt: time.Now()}) },
		audience:   audience,
	}, true
}

// finalizeHookStreamer suppresses stamped delegated streams and tracks completed root streams.
type finalizeHookStreamer struct {
	Streamer
	onFinalize        func()
	parentSpawnCallID string
	// audience is ADR-091 boundary 7's resolved audience (steer.AudienceUser
	// by default when steering is not wired) — see GetStreamer.
	audience steer.Audience
}

// SetParentSpawnCallID receives the turn's existing delegation-nesting
// correlation before any tokens flow. This is temporary containment until
// turn publication policy owns the decision for every output class.
func (s *finalizeHookStreamer) SetParentSpawnCallID(parentSpawnCallID string) {
	s.parentSpawnCallID = parentSpawnCallID
}

// suppressed reports whether this stream is contained — either today's
// delegation-nesting stamp, or (ADR-091) a resolved audience that is not
// the user.
func (s *finalizeHookStreamer) suppressed() bool {
	return s.parentSpawnCallID != "" || (s.audience != "" && s.audience != steer.AudienceUser)
}

func (s *finalizeHookStreamer) Update(ctx context.Context, content string) error {
	if s.suppressed() {
		return nil
	}
	return s.Streamer.Update(ctx, content)
}

func (s *finalizeHookStreamer) Finalize(ctx context.Context, content string) error {
	if s.suppressed() {
		return nil
	}
	if err := s.Streamer.Finalize(ctx, content); err != nil {
		return err
	}
	s.onFinalize()
	return nil
}

func (s *finalizeHookStreamer) Cancel(ctx context.Context) {
	if s.suppressed() {
		return
	}
	s.Streamer.Cancel(ctx)
}

// initChannel is a helper that looks up a factory by name and creates the
// channel. instanceID is the config.Channels map key for this instance (e.g.
// "whatsapp" for a bare-type key or "whatsapp.eu" for a namespaced instance).
// It is passed through to the factory so the factory can select the right
// config entry (ADR-029 Gate 0). It returns an error if the factory is not
// registered or construction fails.
// errFactoryNotRegistered marks the failure initChannel returns when no
// factory is registered for the channel type — a build/registration mismatch,
// never a credential problem: no factory code ran, so the #1277
// credential-scoped classification must not apply (such a failure stays
// boot-fatal, like every non-credential construction failure).
var errFactoryNotRegistered = errors.New("factory not registered")

func (m *Manager) initChannel(name, instanceID, displayName string) error {
	f, ok := getFactory(name)
	if !ok {
		return fmt.Errorf("factory not registered for channel %q: %w", displayName, errFactoryNotRegistered)
	}
	logger.DebugCF("channels", "Attempting to initialize channel", map[string]any{
		"channel":    displayName,
		"instanceID": instanceID,
	})
	ch, err := f(m.config, instanceID, m.secrets, m.bus)
	if err != nil {
		logger.ErrorCF("channels", "Failed to initialize channel", map[string]any{
			"channel": displayName,
			"error":   err.Error(),
		})
		return err
	}
	// Inject MediaStore if channel supports it
	if m.mediaStore != nil {
		if setter, ok := ch.(interface{ SetMediaStore(s media.MediaStore) }); ok {
			setter.SetMediaStore(m.mediaStore)
		}
	}
	// Inject PlaceholderRecorder if channel supports it
	if setter, ok := ch.(interface{ SetPlaceholderRecorder(r PlaceholderRecorder) }); ok {
		setter.SetPlaceholderRecorder(m)
	}
	// Inject owner reference so BaseChannel.HandleMessage can auto-trigger typing/reaction
	if setter, ok := ch.(interface{ SetOwner(ch Channel) }); ok {
		setter.SetOwner(ch)
	}
	// Inject CancelRequester if one has been registered (may be nil at init time;
	// SetCancelInterceptor propagates to all channels when called later).
	if m.cancelInterceptor != nil {
		if setter, ok := ch.(interface{ SetCancelInterceptor(ci CancelRequester) }); ok {
			setter.SetCancelInterceptor(m.cancelInterceptor)
		}
	}
	// Inject pairing observer (#283) so QR/status updates reach the SPA. Capture
	// the instanceID so the observer tags which instance emitted the event.
	if m.pairingObserver != nil {
		if obs, ok := ch.(PairingObservable); ok {
			instID := instanceID
			obs.SetPairingObserver(func(status PairingStatus, qr, message string) {
				m.pairingObserver(instID, status, qr, message)
			})
		}
	}
	m.wirePairingAttemptsLocked(instanceID, ch)
	// Stamp the trusted instance key onto the channel so every inbound message
	// carries the correct InstanceID (FR-020 / FR-021). The key is always the
	// config-map instanceID, never derived from message content.
	if setter, ok := ch.(interface{ SetInstanceID(id string) }); ok {
		setter.SetInstanceID(instanceID)
	}
	// Key m.channels by instanceID (FR-015 / WS-B): supports N-per-type
	// because "whatsapp.eu" and "whatsapp.us" occupy distinct slots. For
	// legacy single-instance the instanceID equals the type name, so the
	// behavior is unchanged (e.g. "telegram" → m.channels["telegram"]).
	order := m.PairingAttempts().LockChannel(instanceID)
	if !order.MatchesConfig(m.config) {
		order.Unlock()
		return nil // construction lost to a newer exact config write; never publish it
	}
	m.channels[instanceID] = ch
	m.recordResourceConfigOrder(instanceID, m.config)
	order.Unlock()
	logger.InfoCF("channels", "Channel enabled successfully", map[string]any{
		"channel":    displayName,
		"instanceID": instanceID,
	})
	return nil
}

// notifyDrop surfaces user-facing feedback when an outbound message is dropped
// due to backpressure (queue full). It publishes a short notice back through the
// bus, tagged with dropNoticePrefix so that a notice which itself gets dropped is
// only logged (see the dispatch enqueue callbacks) — preventing amplification.
// The prefix is stripped by runWorker before the notice is delivered, so the user
// never sees the sentinel.
//
// The publish MUST be non-blocking. notifyDrop runs synchronously inside the
// dispatch loop, which is the SOLE consumer of the outbound channel. The drop
// condition is "outbound buffer full", so a blocking publish here would wait for
// a slot that only this same loop can drain — a self-deadlock. TryPublishOutbound
// drops the notice (logged) rather than block when the buffer is still full.
func (m *Manager) notifyDrop(channel, chatID, text string) {
	if channel == "" || chatID == "" || m.bus == nil {
		return
	}
	notice := bus.OutboundMessage{
		Channel: channel,
		ChatID:  chatID,
		Content: dropNoticePrefix + text,
	}
	if !m.bus.TryPublishOutbound(notice) {
		logger.WarnCF("channels", "Drop notice dropped (bus full or closed)", map[string]any{
			"channel": channel,
			"chat_id": chatID,
		})
	}
}

// warnMisconfigured logs a WARN when a channel is enabled in config but is
// missing a required field, so it is silently skipped by the init if-ladder.
// Without this an operator who enables a channel but forgets to set its token /
// URL gets no feedback about why the channel never started.
func warnMisconfigured(displayName, missing string) {
	logger.WarnCF("channels", "Enabled channel skipped — required configuration missing", map[string]any{
		"channel":        displayName,
		"missing_fields": missing,
	})
}

// recordChannelFailure records a failed enabled-channel init and logs it.
func (m *Manager) recordChannelFailure(name, displayName string, err error) {
	m.recordChannelFailureScoped(name, displayName, err, false)
}

// recordChannelFailureScoped records a failed enabled-channel init, logging it
// and — when credentialScoped is set (#1277) — saying plainly that only this
// integration is down and naming the class of cause, so the log line an
// operator greps for matches the degraded-not-fatal behaviour.
func (m *Manager) recordChannelFailureScoped(name, displayName string, err error, credentialScoped bool) {
	m.failedChannels = append(m.failedChannels, ChannelInitError{
		Name:             name,
		Channel:          displayName,
		Err:              err,
		CredentialScoped: credentialScoped,
	})
	logger.ErrorCF("channels", "Enabled channel failed to initialize", map[string]any{
		"channel":           displayName,
		"error":             err.Error(),
		"credential_scoped": credentialScoped,
	})
}

// instanceCredentialRefMissing reports whether any credential reference the
// instance configures is absent (or empty) in the supplied secret bundle —
// the signature of the one-integration missing/unreadable-secret failure
// #1277 scopes. The bundle, not the store, is the right witness: it is exactly
// what the factory was handed, and a factory that found its refs present in
// it did not fail for a missing secret. An instance that configures no refs
// at all is never credential-scoped — its failures keep the historical
// boot-fatal semantics.
func instanceCredentialRefMissing(inst config.ChannelInstanceConfig, secrets credentials.SecretBundle) bool {
	for _, ref := range inst.CredentialRefs() {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		if secrets.GetString(ref) == "" {
			return true
		}
	}
	return false
}

// FailedChannels returns a copy of the list of enabled channels that failed to
// start. A copy is returned so the caller cannot mutate internal state and so
// that a concurrent Reload write does not race with the caller's iteration.
func (m *Manager) FailedChannels() []ChannelInitError {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ChannelInitError, len(m.failedChannels))
	copy(out, m.failedChannels)
	return out
}

// managerHasFailureFor reports whether the failed list already carries an
// entry recorded under the given instance id.
func managerHasFailureFor(failed []ChannelInitError, name string) bool {
	for i := range failed {
		if failed[i].Name == name {
			return true
		}
	}
	return false
}

// channelTypeToFactory maps a channel instance type to the factory name
// registered via channels.RegisterFactory. For most channel types the factory
// name equals the type; WhatsApp is the one exception (type="whatsapp",
// factory="whatsapp_native" — the legacy bridge was removed and all builds use
// whatsmeow).
var channelTypeToFactory = map[string]string{
	"whatsapp": "whatsapp_native",
}

// factoryNameForType returns the registered factory name for a channel type.
func factoryNameForType(channelType string) string {
	if name, ok := channelTypeToFactory[channelType]; ok {
		return name
	}
	return channelType
}

// initChannels activates all enabled instances in the channels map. The
// if-ladder over typed ChannelsConfig fields is replaced by a loop over the
// instance map + a type→factory map (Spec-2 FR-2.4).
func (m *Manager) initChannels(channels map[string]config.ChannelInstanceConfig) error {
	logger.InfoC("channels", "Initializing channel manager")

	for instanceID, inst := range channels {
		if !inst.Enabled {
			continue
		}
		// Normalize: if Type is unset, treat the map key as the type. This mirrors
		// what normalizeChannelMap does at config-load time, but initChannels is also
		// called with a synthesized subset map (toChannelConfig) whose entries may
		// have been created from a zero-value ChannelInstanceConfig (e.g. a map-key
		// lookup on an empty DefaultConfig().Channels, which skips normalizeChannelMap).
		// Without this guard, inst.Type == "" falls through every check and produces
		// a "factory not registered for channel """ error that aborts the reload.
		if inst.Type == "" {
			inst.Type = instanceID
		}
		factoryName := factoryNameForType(inst.Type)
		displayName := inst.Type // factories use the type as display name

		if inst.Type == "whatsapp" {
			// WhatsApp is always native (whatsmeow). The legacy bridge channel was
			// removed; on a lite/stub build (or an architecture where
			// modernc.org/sqlite is unavailable) whatsapp_native fails to construct
			// and we record a clear failure rather than silently no-op.
			// initChannel keys m.channels by instanceID (FR-015 / WS-B resolved);
			// for multi-instance "whatsapp.eu" and "whatsapp.us" get distinct slots.
			if err := m.initChannel(factoryName, instanceID, "WhatsApp Native"); err != nil {
				wrapped := fmt.Errorf(
					"WhatsApp requires the native build (bridge removed); "+
						"unavailable on this build variant: %w",
					err,
				)
				// Record under instanceID (not factoryName) so degraded status
				// refers to the operator-visible config key.
				m.recordChannelFailureScoped(instanceID, "WhatsApp Native", wrapped,
					instanceCredentialRefMissing(inst, m.secrets) &&
						!errors.Is(err, errFactoryNotRegistered))
			}
			continue
		}

		// Per-type prerequisite checks (misconfiguration guard). Data-driven:
		// each channel type registers a PrerequisiteChecker (see
		// prerequisites.go / channel subpackage init). A type with no
		// registered checker activates without gating.
		if checker, ok := getPrerequisite(inst.Type); ok {
			missing, ok := checker(inst)
			if !ok {
				warnMisconfigured(inst.Type, missing)
				continue
			}
		}

		// initChannel keys m.channels by instanceID (FR-015 / WS-B resolved).
		if err := m.initChannel(factoryName, instanceID, displayName); err != nil {
			// #1277 (founder decision 2026-10-12): a failure whose configured
			// credential reference is missing from the bundle is one
			// integration's missing/unreadable secret — recorded and surfaced,
			// never boot-fatal. The classification runs against the same
			// bundle the factory just failed under (m.secrets). An unregistered
			// factory is a build/registration mismatch, not a credential
			// problem, and keeps the historical fatal semantics.
			scoped := instanceCredentialRefMissing(inst, m.secrets) &&
				!errors.Is(err, errFactoryNotRegistered)
			m.recordChannelFailureScoped(instanceID, displayName, err, scoped)
		}
	}

	logger.InfoCF("channels", "Channel initialization completed", map[string]any{
		"enabled_channels": len(m.channels),
		"failed_channels":  len(m.failedChannels),
	})

	// If any enabled channel failed to construct, abort boot per deny-by-default
	// policy — with the whatsapp_native exception (see bootFatalError).
	return bootFatalError(m.failedChannels)
}

// isNonFatalChannelName reports whether a channel failure recorded under name
// should NOT abort gateway boot. WhatsApp (any instance: bare "whatsapp",
// namespaced "whatsapp.eu", etc.) and the legacy factory name "whatsapp_native"
// are non-fatal: on a lite/stub build or an arch where modernc.org/sqlite is
// unavailable WhatsApp cannot construct, and the legacy bridge fallback was
// removed. Aborting the whole gateway over it would brick every other channel
// for an operator who left channels.whatsapp.enabled=true. The failure is still
// recorded and surfaced as degraded via FailedChannels, so status shows a clear
// "requires the native build" message.
//
// Matrix (any instance: bare "matrix", namespaced "matrix.eu", etc.) is the
// same story on a build without the goolm tag: matrix.go and its real init.go
// are excluded (see pkg/channels/matrix), and pkg/channels/matrix/init_stub.go
// registers a "matrix" factory that always errors with a clear "requires a
// goolm-tagged build" message. That failure must degrade the gateway, not
// abort boot, for an operator who left channels.matrix.enabled=true on a
// non-goolm/lite build.
//
// Failures are now recorded under instanceID (e.g. "whatsapp", "whatsapp.eu",
// "matrix", "matrix.eu"), so we match on the "whatsapp"/"matrix" prefix or the
// legacy factory name.
func isNonFatalChannelName(name string) bool {
	return name == "whatsapp_native" ||
		name == "whatsapp" ||
		strings.HasPrefix(name, "whatsapp.") ||
		name == "matrix" ||
		strings.HasPrefix(name, "matrix.")
}

// bootFatalError returns a joined error for the subset of failed channels whose
// failure is boot-fatal, or nil if every failure is non-fatal (or there were
// none). Non-fatal failures remain recorded in FailedChannels for degraded
// status; they simply do not abort boot. Non-fatal classes: the legacy
// build-variant names (isNonFatalChannelName) and — since #1277 (founder
// decision 2026-10-12) — failures flagged CredentialScoped, the
// one-integration missing/unreadable-secret class.
func bootFatalError(failed []ChannelInitError) error {
	joinedErrs := make([]error, 0, len(failed))
	for i := range failed {
		if isNonFatalChannelName(failed[i].Name) {
			continue
		}
		if failed[i].CredentialScoped {
			continue
		}
		joinedErrs = append(joinedErrs, &failed[i])
	}
	if len(joinedErrs) > 0 {
		return errors.Join(joinedErrs...)
	}
	return nil
}

// SetupHTTPServer creates a shared HTTP server with the given listen address.
// It registers health endpoints from the health server and discovers channels
// that implement WebhookHandler and/or HealthChecker to register their handlers.
func (m *Manager) SetupHTTPServer(addr string, healthServer *health.Server) {
	m.mux = newDynamicServeMux()

	// Register health endpoints
	if healthServer != nil {
		healthServer.RegisterOnMux(m.mux)
		// Issues #276/#640: the health mux serves /reload — a mutating admin
		// action (full config reload). The pre-fix mount left it open to any
		// local process able to reach the gateway port. The authorizer is
		// wired unconditionally at the ONLY production mount: a bearer the
		// ordinary mutating REST routes accept (any Gateway.Users account or
		// the machine-only CLI token) passes; everything else gets 401
		// without the reload callback ever firing. /health and /ready stay
		// open — #640 keeps liveness probes unauthenticated.
		healthServer.SetReloadAuthorizer(m.reloadBearerAuthorizer())
		// RegisterOnMux only attaches handlers; it does NOT mark the server
		// as ready the way Start()/StartContext() do. Without this explicit
		// SetReady(true), /ready returns 503 forever in the embedded-mux
		// path, which breaks k8s readiness probes and load balancer health
		// checks.
		healthServer.SetReady(true)
	}

	// Discover and register webhook handlers and health checkers
	m.registerHTTPHandlersLocked()

	m.httpServer = &http.Server{
		Addr:         addr,
		Handler:      m.mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
}

// reloadBearerAuthorizer returns the POST /reload authorization gate
// (issues #276/#640). It accepts ONLY a bearer: an Authorization: Bearer
// header matching a Gateway.Users account or the machine-only
// Gateway.CLIToken. It is STRICTER than the ordinary mutating REST routes,
// which also accept the omnipus-session cookie, the OMNIPUS_BEARER_TOKEN
// env fallback, and dev_mode_bypass — this gate accepts none of those. The
// bearer checks deliberately mirror gateway's resolveBearerIdentity
// (pkg/gateway/auth.go) without its identity detail: the ID-tagged-first
// ordering there is a bcrypt-count optimization only, so "any user match OR
// CLI match" is the same accept/reject decision. gateway cannot be imported
// from here (it imports this package), hence the local re-check.
//
// The config is read from the request context FIRST (the same
// ctxkey.ConfigContextKey snapshot configSnapshotMiddleware injects in
// production, and the reload harness injects in tests), falling back to the
// Manager's construction-time config. Context-first matters: /reload itself
// swaps the config pointer, and a bearer minted after a reload must
// authenticate against the config it was minted on — the construction-time
// pointer can go stale.
//
// Fail-closed by construction: a nil config, a missing/non-Bearer
// Authorization header, and an empty raw token all reject; with zero
// configured credentials every VerifyToken call errs, so an install with
// no accounts and no CLI token rejects all /reload traffic.
func (m *Manager) reloadBearerAuthorizer() func(*http.Request) bool {
	return func(r *http.Request) bool {
		cfg := m.config
		if snap, ok := r.Context().Value(ctxkey.ConfigContextKey{}).(*config.Config); ok && snap != nil {
			cfg = snap
		}
		if cfg == nil {
			return false
		}
		const prefix = "Bearer "
		authz := r.Header.Get("Authorization")
		if !strings.HasPrefix(authz, prefix) {
			return false
		}
		raw := strings.TrimPrefix(authz, prefix)
		if raw == "" {
			return false
		}
		for i := range cfg.Gateway.Users {
			if cfg.Gateway.Users[i].VerifyToken(raw) == nil {
				return true
			}
		}
		return cfg.Gateway.VerifyCLIToken(raw) == nil
	}
}

// WrapHTTPHandler wraps the HTTP server's root handler with the given middleware.
// Must be called after SetupHTTPServer and before StartAll. This allows callers
// to inject cross-cutting concerns (e.g., config snapshot middleware) without
// modifying individual handler registrations.
func (m *Manager) WrapHTTPHandler(middleware func(http.Handler) http.Handler) error {
	if m.httpServer == nil || m.httpServer.Handler == nil {
		return fmt.Errorf("WrapHTTPHandler: httpServer not initialized")
	}
	m.httpServer.Handler = middleware(m.httpServer.Handler)
	return nil
}

// registerHTTPHandlersLocked registers webhook and health-check handlers for
// all channels currently in m.channels. Caller must hold m.mu (or ensure
// exclusive access).
func (m *Manager) registerHTTPHandlersLocked() {
	for name, ch := range m.channels {
		m.registerChannelHTTPHandler(name, ch)
	}
}

// registerChannelHTTPHandler registers the webhook/health handlers for a
// single channel onto m.mux.
func (m *Manager) registerChannelHTTPHandler(name string, ch Channel) {
	if wh, ok := ch.(WebhookHandler); ok {
		m.mux.Handle(wh.WebhookPath(), wh)
		logger.InfoCF("channels", "Webhook handler registered", map[string]any{
			"channel": name,
			"path":    wh.WebhookPath(),
		})
	}
	if hc, ok := ch.(HealthChecker); ok {
		m.mux.HandleFunc(hc.HealthPath(), hc.HealthHandler)
		logger.InfoCF("channels", "Health endpoint registered", map[string]any{
			"channel": name,
			"path":    hc.HealthPath(),
		})
	}
}

// RegisterHTTPHandler registers an arbitrary HTTP handler at the given path pattern
// on the shared mux. Must be called after SetupHTTPServer.
func (m *Manager) RegisterHTTPHandler(pattern string, handler http.Handler) {
	if m.mux != nil {
		m.mux.Handle(pattern, handler)
	}
}

// ServesHTTPPath reports whether a request for path would already reach a
// handler on the shared mux, by an exact pattern or a subtree prefix, using
// the same matching the mux dispatches with. RegisterHTTPHandler replaces an
// existing pattern silently, and an exact pattern takes a path away from a
// prefix handler, so a caller that must not shadow a route checks here first.
func (m *Manager) ServesHTTPPath(path string) bool {
	return m.mux != nil && m.mux.serves(path)
}

// HasPatternUnder reports whether any pattern registered on the shared mux
// starts with prefix. A subtree pattern (one ending in "/") takes every
// otherwise unmatched path below it, so a caller about to register prefix as
// a subtree checks here for routes it would surround.
func (m *Manager) HasPatternUnder(prefix string) bool {
	return m.mux != nil && m.mux.hasPatternUnder(prefix)
}

// unregisterChannelHTTPHandler removes the webhook/health handlers for a
// single channel from m.mux.
func (m *Manager) unregisterChannelHTTPHandler(name string, ch Channel) {
	if wh, ok := ch.(WebhookHandler); ok {
		m.mux.Unhandle(wh.WebhookPath())
		logger.InfoCF("channels", "Webhook handler unregistered", map[string]any{
			"channel": name,
			"path":    wh.WebhookPath(),
		})
	}
	if hc, ok := ch.(HealthChecker); ok {
		m.mux.Unhandle(hc.HealthPath())
		logger.InfoCF("channels", "Health endpoint unregistered", map[string]any{
			"channel": name,
			"path":    hc.HealthPath(),
		})
	}
}

// newDispatchContext derives a fresh cancelable context from ctx and wires it
// into m.dispatchTask and m.dispatchCtx. Both StartAll and Reload use it so that
// the dispatch context (which RegisterChannel and post-start workers bind to) is
// always refreshed in lockstep with m.dispatchTask — preventing the class of bug
// where a reload canceled the old context but forgot to refresh m.dispatchCtx,
// leaving newly-added channels bound to a dead context. Caller must hold m.mu.
// Returns the new context and its cancel func (the caller is responsible for
// calling cancel on an early-abort path, e.g. all channels failed to start).
func (m *Manager) newDispatchContext(ctx context.Context) (context.Context, context.CancelFunc) {
	dispatchCtx, cancel := context.WithCancel(ctx)
	m.dispatchTask = &asyncTask{cancel: cancel}
	m.dispatchCtx = dispatchCtx
	m.dispatchGen++
	return dispatchCtx, cancel
}

// startDispatchers launches the long-lived dispatch goroutines (text + media
// outbound dispatchers and the TTL janitor) bound to dispatchCtx. Both StartAll
// and Reload call it so the janitor is never forgotten on a reload (its omission
// previously leaked typing/placeholder/stream entries after a reload). Caller
// must hold m.mu.
func (m *Manager) startDispatchers(dispatchCtx context.Context) {
	// Track the goroutines on the task that owns dispatchCtx so StopAll can
	// wait for them to exit before closing any worker queue (see asyncTask.wg).
	// A nil task means no cancellable owner was installed — run untracked
	// rather than panicking, matching the pre-existing nil-tolerant style.
	task := m.dispatchTask
	if task != nil {
		task.wg.Add(3)
	}
	run := func(fn func(context.Context)) {
		go func() {
			if task != nil {
				defer task.wg.Done()
			}
			fn(dispatchCtx)
		}()
	}
	run(m.dispatchOutbound)
	run(m.dispatchOutboundMedia)
	run(m.runTTLJanitor)
}

func (m *Manager) StartAll(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.channels) == 0 {
		logger.WarnC("channels", "No channels enabled")
	}

	logger.InfoC("channels", "Starting all channels")

	dispatchCtx, cancel := m.newDispatchContext(ctx)

	startedCount := 0
	configuredCount := len(m.channels)
	for name, channel := range m.channels {
		logger.InfoCF("channels", "Starting channel", map[string]any{
			"channel": name,
		})
		// The gateway's boot start: a pairing a restart cut off is reported
		// interrupted, never silently resumed (founder ruling 2026-10-21).
		if err := channel.Start(WithPairingStart(ctx, "", true)); err != nil {
			logger.ErrorCF("channels", "Failed to start channel", map[string]any{
				"channel": name,
				"error":   err.Error(),
			})
			m.noteStartLocked(name, err)
			continue
		}
		m.noteStartLocked(name, nil)
		// Lazily create worker only after channel starts successfully. Rate
		// limiting is keyed by channel TYPE, not instance ID (name here is the
		// instanceID under N-per-type instancing) — resolve the type so a second
		// instance of a rate-limited type doesn't silently fall back to
		// defaultRateLimit.
		w := newChannelWorker(m.channelTypeForRateLimit(name), channel)
		w.gen = m.dispatchGen
		m.workers[name] = w
		// Snapshot m.config while still holding m.mu.Lock() (see runWorker's doc
		// comment for why runWorker must never read m.config itself).
		go m.runWorker(dispatchCtx, name, w, m.config)
		go m.runMediaWorker(dispatchCtx, name, w)
		startedCount++
	}

	if configuredCount > 0 && startedCount == 0 {
		cancel()
		return fmt.Errorf("channels: all %d configured channels failed to start", configuredCount)
	}

	// Start the bus dispatchers (text + media) and the TTL janitor.
	m.startDispatchers(dispatchCtx)

	// Start shared HTTP server if configured.
	//
	// The listener is bound SYNCHRONOUSLY before StartAll returns: a
	// startup-time bind failure (e.g. "bind: address already in use") is a
	// HARD boot error. This server is the gateway's sole HTTP listener —
	// every route (SPA, /api/v1/*, /preview/, chat, WS, webhooks, health)
	// rides on m.mux, which is this server's Handler. Historically
	// ListenAndServe ran inside the goroutine and only logged its error, so
	// StartAll returned nil and the process stayed alive SERVING NOTHING — a
	// silent running-dead state. Binding up front turns a port collision into
	// an immediate, clear boot abort propagated through setupAndStartServices
	// → Run.
	//
	// Serve itself still runs in a goroutine. Its error handling keeps
	// swallowing http.ErrServerClosed / net.ErrClosed — those are EXPECTED
	// during graceful shutdown (StopAll calls httpServer.Shutdown, which
	// closes the listener mid-Accept) and MUST NOT be fatal. That is a
	// different lifecycle point from the startup bind above. Any OTHER Serve
	// error after a successful bind is unexpected (the listener was known-good
	// a moment ago) and is logged at Error; it is not made fatal because the
	// bind already succeeded and the common cause is a shutdown-time socket
	// race, not a startup misconfiguration.
	if m.httpServer != nil {
		// Bind synchronously so a startup-time failure is fatal to boot
		// (not silently swallowed as a running-dead process). Retry with a
		// short backoff: CI test harnesses launch gateways on fixed ports
		// in quick succession, and a previous shard's gateway may not have
		// released the port the instant this one starts. 3 attempts × 500ms
		// tolerates that transition race without masking a genuine conflict.
		var ln net.Listener
		var bindErr error
		for attempt := 0; attempt < 3; attempt++ {
			ln, bindErr = net.Listen("tcp", m.httpServer.Addr)
			if bindErr == nil {
				break
			}
			if attempt < 2 {
				logger.InfoCF("channels", "Shared HTTP server bind retry — port may be in transient use",
					map[string]any{"addr": m.httpServer.Addr, "attempt": attempt + 1, "error": bindErr.Error()})
				select {
				case <-time.After(500 * time.Millisecond):
				case <-ctx.Done():
				}
			}
		}
		if bindErr != nil {
			cancel()
			return fmt.Errorf("channels: bind shared HTTP server at %s: %w", m.httpServer.Addr, bindErr)
		}
		// Capture the server: StopAll may nil m.httpServer (after Shutdown)
		// before this goroutine is scheduled; Serve on a shut-down server
		// returns http.ErrServerClosed, which is handled below.
		srv := m.httpServer
		go func() {
			logger.InfoCF("channels", "Shared HTTP server listening", map[string]any{
				"addr": srv.Addr,
			})
			if err := srv.Serve(ln); err != nil &&
				!errors.Is(err, http.ErrServerClosed) &&
				!errors.Is(err, net.ErrClosed) {
				// Log at Error and return — do NOT call os.Exit here.
				// A listener race during shutdown (net.ErrClosed) or a
				// SIGPIPE / aggressive socket close must not kill the process
				// mid-shutdown, leaving audit flush and credential store in
				// an indeterminate state.
				logger.ErrorCF("channels", "Shared HTTP server error — server stopped unexpectedly", map[string]any{
					"error": err.Error(),
				})
			}
		}()
	}

	logger.InfoC("channels", "All channels started")

	// C1 fix: invoke RegisterCommands on every started channel that implements
	// CommandRegistrarCapable (FR-28 fallback: failures are WARN-logged, channel
	// startup continues). This registers canonical channel-surfaced commands with
	// the upstream platform (Telegram BotCommand, Slack slash commands, etc.) so
	// they appear in the platform's command menu.
	// Only non-hidden, Channel-surfaced commands are registered — hidden/deprecated
	// commands and web-only commands are excluded from the platform menu.
	allDefs := commands.BuiltinDefinitions()
	channelDefs := make([]commands.Definition, 0, len(allDefs))
	for _, def := range allDefs {
		if def.Hidden {
			continue
		}
		if !def.AllowsSurface(commands.SurfaceChannel) {
			continue
		}
		channelDefs = append(channelDefs, def)
	}
	for name, ch := range m.channels {
		if reg, ok := ch.(CommandRegistrarCapable); ok {
			name, reg := name, reg // capture for goroutine
			go func() {
				regCtx, regCancel := context.WithTimeout(dispatchCtx, 30*time.Second)
				defer regCancel()
				if err := reg.RegisterCommands(regCtx, channelDefs); err != nil {
					logger.WarnCF("channels", "RegisterCommands failed — platform command menu not updated",
						map[string]any{
							"channel": name,
							"error":   err.Error(),
						})
				} else {
					logger.InfoCF("channels", "RegisterCommands succeeded",
						map[string]any{"channel": name, "command_count": len(channelDefs)})
				}
			}()
		}
	}

	return nil
}

func (m *Manager) StopAll(ctx context.Context) error {
	// PHASE 1 — quiesce the dispatchers BEFORE anything closes a worker queue,
	// and do it WITHOUT holding m.mu.
	//
	// Cancelling alone is not sufficient: enqueueOutbound selects on
	// `w.queue <- msg` vs `<-ctx.Done()`, and a select whose send case is
	// already runnable may take it even after cancellation — so a
	// cancel-then-close still races, and a send on a closed channel PANICS,
	// crashing a gateway that was merely shutting down.
	//
	// The lock must be released for the wait: dispatchLoop takes m.mu.RLock to
	// resolve a worker, so waiting under m.mu.Lock would deadlock against a
	// dispatcher mid-iteration. Taking the lock only to swap the handle out
	// keeps that window as small as possible.
	m.mu.Lock()
	task := m.dispatchTask
	m.dispatchTask = nil
	m.mu.Unlock()
	if task != nil {
		task.cancel()
		task.wg.Wait() // dispatchers have EXITED; nothing can send to w.queue now
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	logger.InfoC("channels", "Stopping all channels")

	// Shutdown shared HTTP server first
	if m.httpServer != nil {
		shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := m.httpServer.Shutdown(shutdownCtx); err != nil {
			logger.ErrorCF("channels", "Shared HTTP server shutdown error", map[string]any{
				"error": err.Error(),
			})
		}
		m.httpServer = nil
	}

	// Dispatchers were cancelled AND waited for in phase 1 above, so the
	// close below can no longer race a send.

	// Close all worker queues and wait for them to drain
	for _, w := range m.workers {
		if w != nil {
			close(w.queue)
		}
	}
	for _, w := range m.workers {
		if w != nil {
			<-w.done
		}
	}
	// Close all media worker queues and wait for them to drain
	for _, w := range m.workers {
		if w != nil {
			close(w.mediaQueue)
		}
	}
	for _, w := range m.workers {
		if w != nil {
			<-w.mediaDone
		}
	}

	// Stop all channels
	for name, channel := range m.channels {
		logger.InfoCF("channels", "Stopping channel", map[string]any{
			"channel": name,
		})
		if err := channel.Stop(ctx); err != nil {
			logger.ErrorCF("channels", "Error stopping channel", map[string]any{
				"channel": name,
				"error":   err.Error(),
			})
		}
	}

	logger.InfoC("channels", "All channels stopped")
	return nil
}

// channelTypeForRateLimit resolves the channel TYPE (e.g. "discord") for an
// instance ID (e.g. "discord" for a bare single-instance key, or "discord.2"
// for a second Discord instance under N-per-type instancing, FR-015 / WS-B).
// channelRateConfig is keyed by TYPE, not instance ID, so a second instance of
// a rate-limited channel type must resolve to the same conservative limit as
// the first — otherwise it silently falls back to defaultRateLimit (10 msg/s)
// instead of the type's configured limit (e.g. Discord's 1 msg/s).
//
// Looks up the instance's normalized Type from m.config.Channels (populated by
// config.normalizeChannelMap at load time, so it is always present for a
// config-driven instance). Falls back to instanceID itself when no config
// entry exists (e.g. a synthetic/internal registration like "webchat" via
// RegisterChannel, which has no config.Channels entry) — matching the
// pre-existing behavior for that case. Caller must hold m.mu (all three
// production call sites — StartAll, Reload, RegisterChannel — already do).
//
// The fallback covers two distinct cases, logged at two distinct levels:
//   - No config.Channels entry at all for instanceID: a benign synthetic/
//     internal registration with nothing to look up — DEBUG.
//   - A config.Channels entry exists but its Type is empty: config-driven
//     entries always get Type populated by config.normalizeChannelMap, so
//     this means the entry and its Type went out of sync — a genuine
//     config/instance desync bug, not a benign registration. This project's
//     shipped default LogLevel is "warn" (pkg/config/defaults.go), so this
//     case is logged at WARN — a DEBUG-only line here would never reach a
//     default-level operator's logs, hiding the one diagnostic explaining why
//     a configured multi-instance channel is silently using the wrong rate
//     limit.
func (m *Manager) channelTypeForRateLimit(instanceID string) string {
	if m.config != nil {
		if inst, ok := m.config.Channels[instanceID]; ok {
			if inst.Type != "" {
				return inst.Type
			}
			logger.WarnCF(
				"channels",
				"config.Channels entry exists for instance but has no Type set; using instance ID as rate-limit type — this indicates a config/instance desync bug, not a benign synthetic registration",
				map[string]any{
					"instance_id": instanceID,
				},
			)
			return instanceID
		}
	}
	logger.DebugCF(
		"channels",
		"No config.Channels entry for instance; using instance ID as rate-limit type",
		map[string]any{
			"instance_id": instanceID,
		},
	)
	return instanceID
}

// newChannelWorker creates a channelWorker with a rate limiter configured for
// the given channel TYPE. Callers must pass the channel's TYPE (e.g.
// "discord"), not its instance ID — channelRateConfig is keyed by type so that
// every instance of a given type shares the same rate limit. Use
// Manager.channelTypeForRateLimit to resolve an instance ID to its type.
func newChannelWorker(channelType string, ch Channel) *channelWorker {
	rateVal := float64(defaultRateLimit)
	if r, ok := channelRateConfig[channelType]; ok {
		rateVal = r
	}
	burst := int(math.Max(1, math.Ceil(rateVal/2)))

	return &channelWorker{
		ch:         ch,
		queue:      make(chan bus.OutboundMessage, defaultChannelQueueSize),
		mediaQueue: make(chan bus.OutboundMediaMessage, defaultChannelQueueSize),
		done:       make(chan struct{}),
		mediaDone:  make(chan struct{}),
		limiter:    rate.NewLimiter(rate.Limit(rateVal), burst),
	}
}

// runWorker processes outbound messages for a single channel.
// Message processing follows this order:
//  1. SplitByMarker (if enabled in config) - LLM semantic marker-based splitting
//  2. SplitMessage - channel-specific length-based splitting (MaxMessageLength)
//
// cfg is a config SNAPSHOT captured by the caller (StartAll / Reload /
// RegisterChannel — all of which spawn this goroutine while already holding
// m.mu.Lock()), not a live read of m.config. This is deliberate, not merely
// lock-avoidance: runWorker previously read m.config directly with no lock at
// all, racing Reload's m.mu-protected write (`go test -race`: "WARNING: DATA
// RACE ... Read ... runWorker ... manager.go:1179" vs "Previous write ...
// Reload"). Taking m.mu.RLock() here instead was considered and rejected —
// Reload's "restart workers for existing (unchanged) channels" step
// (see below in Reload) blocks on `<-w.done`/`<-w.mediaDone` for the OLD
// runWorker generation to exit while STILL HOLDING m.mu.Lock() (the write
// lock is held across nearly all of Reload, released only briefly for the
// separate dispatch-generation quiesce earlier in that function). If this
// goroutine's select loop is mid-processing a message when cancellation
// races the queue's ready case (both become selectable simultaneously, and
// Go's select does not prefer ctx.Done()), it can keep dequeuing and
// processing messages after ctx is canceled; an RLock in that path would
// then block forever on the writer Reload is holding while Reload itself
// blocks on this very goroutine's exit — a deadlock, not just a slow path.
// A snapshot avoids taking any lock in the hot path.
//
// This does not change real-world semantics: every Reload (and StartAll/
// RegisterChannel) already restarts every runWorker goroutine — including
// ones for unchanged channels — on a fresh dispatchCtx, so a given runWorker
// generation was already conceptually paired 1:1 with the config in effect
// when it was (re)started; only the brief in-flight-message window during a
// live Reload could previously observe a torn/racy value. A worker will not
// see a config change until its next Reload-driven restart, exactly as
// before, minus the race.
func (m *Manager) runWorker(ctx context.Context, name string, w *channelWorker, cfg *config.Config) {
	defer close(w.done)
	for {
		select {
		case msg, ok := <-w.queue:
			if !ok {
				return
			}
			// Strip the internal drop-notice sentinel before delivery so the
			// user only sees the human-readable notice text. Capture whether this
			// was a manager-injected notice first — once stripped, sendWithRetry
			// can no longer detect it, so it relies on this flag to avoid a
			// notice-of-a-failed-notice amplification loop.
			isNotice := strings.HasPrefix(msg.Content, dropNoticePrefix)
			msg.Content = strings.TrimPrefix(msg.Content, dropNoticePrefix)
			maxLen := 0
			if mlp, ok := w.ch.(MessageLengthProvider); ok {
				maxLen = mlp.MaxMessageLength()
			}

			// Collect all message chunks to send
			var chunks []string

			// Step 1: Try marker-based splitting if enabled
			if cfg != nil && cfg.Agents.Defaults.SplitOnMarker {
				if markerChunks := SplitByMarker(msg.Content); len(markerChunks) > 1 {
					for _, chunk := range markerChunks {
						chunks = append(chunks, splitByLength(chunk, maxLen)...)
					}
				}
			}

			// Step 2: Fallback to length-based splitting if no chunks from marker
			if len(chunks) == 0 {
				chunks = splitByLength(msg.Content, maxLen)
			}

			// Step 3: Send all chunks
			for _, chunk := range chunks {
				chunkMsg := msg
				chunkMsg.Content = chunk
				m.sendWithRetry(ctx, name, w, chunkMsg, isNotice)
			}
		case <-ctx.Done():
			return
		}
	}
}

// splitByLength splits content by maxLen if needed, otherwise returns single chunk.
func splitByLength(content string, maxLen int) []string {
	if maxLen > 0 && len([]rune(content)) > maxLen {
		return SplitMessage(content, maxLen)
	}
	return []string{content}
}

// sendWithRetry sends a message through the channel with rate limiting and
// retry logic. It classifies errors to determine the retry strategy:
//   - ErrNotRunning / ErrSendFailed: permanent, no retry
//   - ErrRateLimit: fixed delay retry
//   - ErrTemporary / unknown: exponential backoff retry
//
// sendWithRetry delivers msg, retrying transient errors. isNotice must be true
// when msg is a manager-injected drop/failure notice (the dropNoticePrefix
// sentinel is stripped before delivery, so the prefix can no longer be detected
// from msg.Content here — the caller passes the flag instead). It gates the
// terminal-failure fallback so a notice that itself fails to send does not
// recurse into an unbounded notice storm.
func (m *Manager) sendWithRetry(
	ctx context.Context,
	name string,
	w *channelWorker,
	msg bus.OutboundMessage,
	isNotice bool,
) {
	// Rate limit: wait for token
	if err := w.limiter.Wait(ctx); err != nil {
		// ctx canceled, shutting down
		return
	}

	// Final egress binding check (C-REPLY): before the placeholder edit and
	// again before every attempt below. Nothing is sent on refusal, and no
	// failure notice is posted to the chat (that would be a guessed send).
	if !m.refuseReturnRoute(m.liveConfig(), msg, "pre-send") {
		return
	}
	// FR-044 dequeue start check, lock-free, before preSend. A start never
	// enters preSend's reply bookkeeping (T-11, S-85): it always goes to Send.
	isStart := msg.Operation == bus.OperationStart
	if isStart {
		m.observeBeforeDequeueStart(msg)
		if !m.startMayProceed(msg, w.ch, startStageDequeue) {
			return
		}
	}

	// Pre-send: stop typing and try to edit placeholder
	if !isStart && m.preSend(ctx, name, msg, w.ch) {
		return // placeholder was edited successfully, skip Send
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		// F2: the captured route is re-checked immediately before EVERY actual
		// Send - the first one included, which can follow a failed placeholder
		// edit that gave a rebind the time to happen.
		boundary := "send"
		if attempt > 0 {
			boundary = "retry"
		}
		if !m.refuseReturnRoute(m.liveConfig(), msg, boundary) {
			return
		}
		lastErr = w.ch.Send(ctx, msg)
		if lastErr == nil {
			return
		}

		// Permanent failures — don't retry
		if errors.Is(lastErr, ErrNotRunning) || errors.Is(lastErr, ErrSendFailed) {
			break
		}

		// Last attempt exhausted — don't sleep
		if attempt == maxRetries {
			break
		}

		// Rate limit error — fixed delay
		if errors.Is(lastErr, ErrRateLimit) {
			select {
			case <-time.After(rateLimitDelay):
				continue
			case <-ctx.Done():
				return
			}
		}

		// ErrTemporary or unknown error — exponential backoff
		backoff := min(time.Duration(float64(baseBackoff)*math.Pow(2, float64(attempt))), maxBackoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
	}

	// All retries exhausted or permanent failure
	logger.ErrorCF("channels", "Send failed", map[string]any{
		"channel": name,
		"chat_id": msg.ChatID,
		"error":   lastErr.Error(),
		"retries": maxRetries,
	})

	// Surface a short user-facing notice so a failed text send is not silent.
	// Guard against re-notifying our own fallback (isNotice marks manager-injected
	// notices, whose dropNoticePrefix sentinel runWorker already stripped) so a
	// fallback that itself fails to send does not recurse into a notice storm. The
	// publish is non-blocking (see notifyDrop) to avoid stalling the worker when
	// the bus is saturated.
	// FR-048 (S-87): no fallback is derived from a start; it would post as
	// unrestricted system traffic. The error log above is the signal.
	if !isNotice && !isStart {
		m.notifyDrop(name, msg.ChatID, "[message delivery failed]")
	}
}

func dispatchLoop[M any](
	ctx context.Context,
	m *Manager,
	ch <-chan M,
	getChannel func(M) string,
	enqueue func(context.Context, *channelWorker, M) bool,
	startMsg, stopMsg, unknownMsg, noWorkerMsg string,
) {
	logger.InfoC("channels", startMsg)

	for {
		select {
		case <-ctx.Done():
			logger.InfoC("channels", stopMsg)
			return

		case msg, ok := <-ch:
			if !ok {
				logger.InfoC("channels", stopMsg)
				return
			}

			channel := getChannel(msg)

			// Silently skip internal channels
			if constants.IsInternalChannel(channel) {
				continue
			}

			m.mu.RLock()
			_, exists := m.channels[channel]
			w, wExists := m.workers[channel]
			m.mu.RUnlock()

			if !exists {
				logger.WarnCF("channels", unknownMsg, map[string]any{"channel": channel})
				continue
			}

			if wExists && w != nil {
				if !safeEnqueue(ctx, w, msg, enqueue) {
					return
				}
			} else if exists {
				logger.WarnCF("channels", noWorkerMsg, map[string]any{"channel": channel})
			}
		}
	}
}

// safeEnqueue invokes the per-message enqueue closure with a recover guard. The
// enqueue closures send on a worker queue inside a select that also watches
// ctx.Done(); during shutdown/reload the worker queue may be closed concurrently
// (StopAll/Reload close(w.queue)). If the queue is closed AND the send case is
// chosen before ctx.Done() is observed (Go selects randomly among ready cases),
// the send panics with "send on closed channel". We recover from that, treat it
// as "stop dispatching" (return false), and exit the loop cleanly instead of
// crashing the process mid-shutdown.
func safeEnqueue[M any](
	ctx context.Context,
	w *channelWorker,
	msg M,
	enqueue func(context.Context, *channelWorker, M) bool,
) (cont bool) {
	defer func() {
		if r := recover(); r != nil {
			logger.WarnCF("channels", "Enqueue panic recovered (queue closed during shutdown)",
				map[string]any{"panic": fmt.Sprintf("%v", r)})
			cont = false
		}
	}()
	return enqueue(ctx, w, msg)
}

// enqueueOutbound attempts to hand a text message to the channel worker's queue.
// It returns true to keep the dispatch loop running, false to stop it (ctx done).
// On backpressure (queue full) it drops the message and publishes a user-facing
// drop notice — unless the message is itself a drop notice (the dropNoticePrefix
// guard), which would otherwise amplify notices on a saturated channel. Extracted
// from the dispatchOutbound closure so the drop/notify decision is unit-testable
// without a running dispatcher goroutine.
func (m *Manager) enqueueOutbound(ctx context.Context, w *channelWorker, msg bus.OutboundMessage) bool {
	select {
	case w.queue <- msg:
		return true
	case <-ctx.Done():
		// Shutting down/reloading: do not attempt the send (the worker
		// queue may already be closed, which would panic). Exit the loop.
		return false
	default:
		// Backpressure: the worker queue is full. Report the drop instead
		// of silently swallowing it, and surface user-facing feedback the
		// same way a failed media send does so the user is not left
		// waiting on a reply that will never arrive.
		logger.ErrorCF("channels", "Outbound queue full, message dropped",
			map[string]any{"channel": msg.Channel, "chat_id": msg.ChatID})
		// Don't re-notify if a drop notice itself got dropped (avoids
		// an amplification loop). FR-048 (S-86): no notice is derived from a
		// dropped start either.
		if !strings.HasPrefix(msg.Content, dropNoticePrefix) && msg.Operation != bus.OperationStart {
			m.notifyDrop(msg.Channel, msg.ChatID, "[message dropped: channel is overloaded, please retry]")
		}
		return true
	}
}

func (m *Manager) dispatchOutbound(ctx context.Context) {
	dispatchLoop(
		ctx, m,
		m.bus.OutboundChan(),
		func(msg bus.OutboundMessage) string { return msg.Channel },
		func(ctx context.Context, w *channelWorker, msg bus.OutboundMessage) bool {
			// ADR-065 FR-7: the last common point before the wire. Only
			// agent-originated sends are in scope; see
			// allowAgentOriginatedSend for why a second check exists.
			// Returning false here would TERMINATE the dispatcher: dispatchLoop
			// treats this as its continuation signal (`if !safeEnqueue(...) {
			// return }`), and enqueueOutbound returns false only for
			// ctx.Done(). An earlier version of this hook returned false on a
			// refusal, which would have killed outbound messaging on EVERY
			// channel, permanently, on the first refused send. Skip the
			// message; keep the loop alive.
			if !m.authorizeOutbound(msg) {
				return true
			}
			// FR-044 dispatch start check, on the worker this loop resolved;
			// a refusal skips the message and keeps the loop alive too.
			if msg.Operation == bus.OperationStart && !m.startMayProceed(msg, w.ch, startStageDispatch) {
				return true
			}
			return m.enqueueOutbound(ctx, w, msg)
		},
		"Outbound dispatcher started",
		"Outbound dispatcher stopped",
		"Unknown channel for outbound message",
		"Channel has no active worker, skipping message",
	)
}

// authorizeOutbound is the dispatch-time authorization of one outbound message
// (true = hand it to the worker). A message carrying a captured return route is
// authorized by checkReturnRoute - the instance must still belong to the owner
// captured at admission - and NOT by the ordinary ownership check: the author of
// a captured return is the answering guest, who by design does not own the
// connector (F6). Every other agent-originated message keeps the ownership
// check unchanged. bus.ReturnRoute is set only by the server's reply path
// (pkg/agent replyViaConnector), never by a tool argument.
func (m *Manager) authorizeOutbound(msg bus.OutboundMessage) bool {
	if msg.Return != nil {
		return m.refuseReturnRoute(m.configSnapshot(), msg, "dispatch")
	}
	return allowAgentOriginatedSend(m.configSnapshot(), msg)
}

func (m *Manager) dispatchOutboundMedia(ctx context.Context) {
	dispatchLoop(
		ctx, m,
		m.bus.OutboundMediaChan(),
		func(msg bus.OutboundMediaMessage) string { return msg.Channel },
		func(ctx context.Context, w *channelWorker, msg bus.OutboundMediaMessage) bool {
			select {
			case w.mediaQueue <- msg:
				return true
			case <-ctx.Done():
				// Shutting down/reloading: do not attempt the send (the worker
				// queue may already be closed, which would panic). Exit the loop.
				return false
			default:
				// Backpressure: the media queue is full. Report the drop and
				// surface user-facing feedback.
				logger.ErrorCF("channels", "Outbound media queue full, message dropped",
					map[string]any{"channel": msg.Channel, "chat_id": msg.ChatID})
				m.notifyDrop(msg.Channel, msg.ChatID, "[media dropped: channel is overloaded, please retry]")
				return true
			}
		},
		"Outbound media dispatcher started",
		"Outbound media dispatcher stopped",
		"Unknown channel for outbound media message",
		"Channel has no active worker, skipping media message",
	)
}

// runMediaWorker processes outbound media messages for a single channel.
func (m *Manager) runMediaWorker(ctx context.Context, name string, w *channelWorker) {
	defer close(w.mediaDone)
	for {
		select {
		case msg, ok := <-w.mediaQueue:
			if !ok {
				return
			}
			if err := m.sendMediaWithRetry(ctx, name, w, msg); err != nil {
				logger.ErrorCF("channels", "Failed to send media message", map[string]any{
					"channel": name,
					"chat_id": msg.ChatID,
					"error":   err.Error(),
				})
				// Publish a text fallback so the user knows delivery failed.
				fallbackMsg := bus.OutboundMessage{
					Channel: msg.Channel,
					ChatID:  msg.ChatID,
					Content: "[media delivery failed]",
				}
				if sendErr := m.bus.PublishOutbound(ctx, fallbackMsg); sendErr != nil {
					logger.WarnCF("channels", "Failed to publish media fallback message", map[string]any{
						"channel": name,
						"error":   sendErr.Error(),
					})
				}
			}
		case <-ctx.Done():
			return
		}
	}
}

// sendMediaWithRetry sends a media message through the channel with rate limiting and
// retry logic. It returns nil on success, or the last error after retries,
// including when the channel does not support MediaSender.
func (m *Manager) sendMediaWithRetry(
	ctx context.Context,
	name string,
	w *channelWorker,
	msg bus.OutboundMediaMessage,
) error {
	ms, ok := w.ch.(MediaSender)
	if !ok {
		err := fmt.Errorf("channel %q does not support media sending", name)
		logger.WarnCF("channels", "Channel does not support MediaSender", map[string]any{
			"channel": name,
			"error":   err.Error(),
		})
		return err
	}

	// Rate limit: wait for token
	if err := w.limiter.Wait(ctx); err != nil {
		return err
	}

	// Pre-send: stop typing and clean up any placeholder before sending media.
	m.preSendMedia(ctx, name, msg, w.ch)

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		lastErr = ms.SendMedia(ctx, msg)
		if lastErr == nil {
			return nil
		}

		// Permanent failures — don't retry
		if errors.Is(lastErr, ErrNotRunning) || errors.Is(lastErr, ErrSendFailed) {
			break
		}

		// Last attempt exhausted — don't sleep
		if attempt == maxRetries {
			break
		}

		// Rate limit error — fixed delay
		if errors.Is(lastErr, ErrRateLimit) {
			select {
			case <-time.After(rateLimitDelay):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		// ErrTemporary or unknown error — exponential backoff
		backoff := min(time.Duration(float64(baseBackoff)*math.Pow(2, float64(attempt))), maxBackoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// All retries exhausted or permanent failure
	logger.ErrorCF("channels", "SendMedia failed", map[string]any{
		"channel": name,
		"chat_id": msg.ChatID,
		"error":   lastErr.Error(),
		"retries": maxRetries,
	})
	return lastErr
}

// runTTLJanitor periodically scans the typingStops, reactionUndos, placeholders
// and streamActive maps and evicts entries that have exceeded their TTL. This
// prevents memory accumulation when outbound paths fail to trigger preSend
// (e.g. LLM errors). The per-tick sweep is delegated to evictStale so it can be
// unit-tested deterministically without a wall-clock timer.
func (m *Manager) runTTLJanitor(ctx context.Context) {
	ticker := time.NewTicker(janitorInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.evictStale(now)
		}
	}
}

// evictStale performs a single TTL sweep over all expiry-tracked maps, evicting
// (and invoking the idempotent cleanup of) every entry older than its TTL as of
// now. Extracted from runTTLJanitor so the eviction logic is testable without
// relying on the ticker.
func (m *Manager) evictStale(now time.Time) {
	m.typingStops.Range(func(key, value any) bool {
		if entry, ok := value.(typingEntry); ok {
			if now.Sub(entry.createdAt) > typingStopTTL {
				if _, loaded := m.typingStops.LoadAndDelete(key); loaded {
					entry.stop() // idempotent, safe
				}
			}
		}
		return true
	})
	m.reactionUndos.Range(func(key, value any) bool {
		if entry, ok := value.(reactionEntry); ok {
			if now.Sub(entry.createdAt) > typingStopTTL {
				if _, loaded := m.reactionUndos.LoadAndDelete(key); loaded {
					entry.undo() // idempotent, safe
				}
			}
		}
		return true
	})
	m.placeholders.Range(func(key, value any) bool {
		if entry, ok := value.(placeholderEntry); ok {
			if now.Sub(entry.createdAt) > placeholderTTL {
				m.placeholders.Delete(key)
			}
		}
		return true
	})
	// Evict stale streamActive markers. A marker is normally consumed by
	// preSend/preSendMedia, but if the agent errors after Finalize and
	// never publishes an outbound message for the key, the marker leaks.
	m.streamActive.Range(func(key, value any) bool {
		if entry, ok := value.(streamEntry); ok {
			if now.Sub(entry.createdAt) > placeholderTTL {
				m.streamActive.Delete(key)
			}
		}
		return true
	})
}

// notifyPairingLocked reports one pairing event of attemptID through the
// attempt observer, for a pairing the manager itself ended.
func (m *Manager) notifyPairingLocked(name, attemptID string, status PairingStatus, message string) {
	if m.pairingAttemptObserver != nil {
		m.pairingAttemptObserver(name, attemptID, status, "", message)
	}
}

// RequestRestart asks the next reload to restart name even when its
// configuration is unchanged, so an admitted pairing start (a chat Retry, or
// connect_channel for a connector stopped in place) gets a fresh platform
// start through the serialized reload lifecycle — never a start published
// beside it (gate r3 M4, M10). An unknown or disabled name is ignored.
// attemptID binds the restart to that admitted pairing attempt: when a Stop,
// disable or delete revoked it before the reload ran, the restart is dropped,
// so a revoked admission never restarts anything (gate r4 R4-A01). An empty
// attemptID requests an unconditional restart (no pairing involved).
func (m *Manager) RequestRestart(name, attemptID string, snapshots ...*config.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := m.config
	if len(snapshots) > 0 {
		cfg = snapshots[0]
	}
	order := m.PairingAttempts().LockChannel(name)
	defer order.Unlock()
	intent, accepted := order.restartIntent(attemptID, cfg)
	if !accepted {
		return
	}
	if m.forcedRestarts == nil {
		m.forcedRestarts = make(map[string]pairingRestartIntent)
	}
	if previous, exists := m.forcedRestarts[name]; !exists || previous.generation <= intent.generation {
		m.forcedRestarts[name] = intent
	}
}

// LastStartError returns name's most recent Start failure, or nil once it
// started (gate r2 T2-SF-10: the cause behind "saved but not working").
func (m *Manager) LastStartError(name string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.startErrors[name]
}

// noteStartLocked records name's Start result. Caller holds m.mu.
func (m *Manager) noteStartLocked(name string, err error) {
	if err == nil {
		delete(m.startErrors, name)
		return
	}
	if m.startErrors == nil {
		m.startErrors = make(map[string]error)
	}
	m.startErrors[name] = err
}

// PairingAttempts returns the manager-owned pairing-attempt store, creating it
// on first use. It takes no manager lock, so a pairing observer may call it
// from inside a channel's Start (which runs under m.mu) — the store has its
// own lock and never calls out under it.
func (m *Manager) PairingAttempts() *PairingAttempts {
	if store := m.pairingAttempts.Load(); store != nil {
		return store
	}
	m.pairingAttempts.CompareAndSwap(nil, NewPairingAttempts())
	return m.pairingAttempts.Load()
}

// wirePairingAttemptsLocked hands an attempt-aware channel the store and its
// attempt observer. Caller holds m.mu.
func (m *Manager) wirePairingAttemptsLocked(instanceID string, ch Channel) {
	if m.pairingAttemptObserver != nil {
		if obs, ok := ch.(PairingAttemptObservable); ok {
			fn := m.pairingAttemptObserver
			obs.SetPairingAttemptObserver(func(attemptID string, status PairingStatus, qr, message string) {
				fn(instanceID, attemptID, status, qr, message)
			})
		}
	}
	if aware, ok := ch.(PairingAttemptAware); ok {
		aware.SetPairingAttempts(m.PairingAttempts(), instanceID)
	}
}

// ChannelRevision returns name's configuration revision in cfg (its config
// hash): what a pairing admission binds to and its start must match (M14).
// It is the adapter-view hash (FR-015): an outbound-only change does not move
// it. The user-facing FR-088 conflict token, which includes outbound, is
// config.ChannelConfigRevision.
func ChannelRevision(cfg *config.Config, name string) string {
	return toChannelHashes(cfg)[name]
}

func (m *Manager) GetChannel(name string) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	channel, ok := m.channels[name]
	return channel, ok
}

func (m *Manager) GetStatus() map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()

	status := make(map[string]any)
	for name, channel := range m.channels {
		status[name] = map[string]any{
			"enabled": true,
			"running": channel.IsRunning(),
		}
	}
	return status
}

func (m *Manager) GetEnabledChannels() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.channels))
	for name := range m.channels {
		names = append(names, name)
	}
	return names
}

// managerReload carries the shared state of Reload across its stages.
type managerReload struct {
	m           *Manager
	ctx         context.Context
	cfg         *config.Config
	secrets     credentials.SecretBundle
	oldConfig   *config.Config
	oldSecrets  credentials.SecretBundle
	oldCredSigs map[string]string
	credSigs    map[string]string
	list        map[string]string
	added       []string
	removed     []string
	oldTask     *asyncTask
	dispatchCtx context.Context
	cancel      context.CancelFunc
	deferFuncs  []func()
	// removedInstances carries the stale instance pointer of every removed
	// channel until restartExisting's deferred unregister actually deletes it
	// (#1277 — see removeChannels/startAdded).
	removedInstances map[string]Channel
	cc               map[string]config.ChannelInstanceConfig
	startCleanupErr  error
	// captureVersion is the credential-write version stamped before secrets
	// were resolved (FR-050 (ii)); it bounds which markers a completed
	// rebuild may acknowledge.
	captureVersion uint64
}

// Reload applies configuration changes to the channel manager. It compares
// channel config hashes to detect additions and removals: removed channels are
// stopped, added channels are initialized and started, and existing (unchanged)
// channel workers are restarted on a fresh context to ensure continued routing.
func (m *Manager) Reload(ctx context.Context, cfg *config.Config, secrets credentials.SecretBundle) error {
	return m.ReloadCaptured(ctx, cfg, secrets, NoCredentialCapture)
}

// ReloadCaptured is Reload for a bundle whose credential capture was stamped
// with CredentialWriteVersion before it was resolved: a rebuilt adapter that
// starts acknowledges only the pending-application markers that capture
// includes (FR-050 (iii)).
func (m *Manager) ReloadCaptured(ctx context.Context, cfg *config.Config, secrets credentials.SecretBundle, captureVersion uint64) error {
	mr := &managerReload{m: m, ctx: ctx, cfg: cfg, secrets: secrets, captureVersion: captureVersion}

	mr.m.mu.Lock()
	defer mr.m.mu.Unlock()
	mr.m.observeReloadWriteLock(reloadLockAcquired)

	if !mr.publishConfigSnapshot() {
		return nil // obsolete continuation; the coalesced current reload owns the effect
	}
	mr.prepareDispatch()

	mr.quiesceDispatch()

	mr.removeChannels()
	// An unfinished captured resource cannot be overwritten by construction of
	// its replacement. Retain the old hash/order until a later Stop succeeds.
	mr.added = slices.DeleteFunc(mr.added, func(id string) bool { return mr.m.pendingDisposals[id] != nil })
	if r0, stop := mr.initializeAdded(); stop {
		return errors.Join(mr.startCleanupErr, r0)
	}
	mr.startAdded()

	return mr.restartExisting()
}

// prepareDispatch computes this published snapshot's diff and refreshes dispatch.
// publishConfigSnapshot already guarded the config/rollback-state publication.
func (mr *managerReload) prepareDispatch() {
	mr.list = toChannelHashes(mr.cfg)
	mr.added, mr.removed = compareChannels(mr.m.channelHashes, mr.list)
	mr.addGenerationRestarts()
	// #1277 (founder decision 2026-10-12): a config-hash-identical instance
	// whose credential availability changed — its secret was deleted from the
	// vault, became unreadable, or was restored — must still be re-initialized,
	// or a deleted credential would keep the old channel instance running on
	// its stale in-process secret forever. Force the same removed+added pair a
	// config change produces so removeChannels stops the stale instance and
	// initializeAdded re-attempts the factory against the new bundle.
	// Stage availability; only commit it with the applied resource hash.
	mr.credSigs = credentialSignatures(mr.cfg, mr.secrets)
	for id, sig := range mr.credSigs {
		if _, stillEnabled := mr.list[id]; !stillEnabled {
			continue
		}
		if oldSig, ok := mr.oldCredSigs[id]; !ok || oldSig == sig {
			continue
		}
		if !slices.Contains(mr.added, id) {
			mr.added = append(mr.added, id)
			mr.removed = append(mr.removed, id)
		}
	}
	// Explicit restarts (RequestRestart): an admitted pairing start for a
	// connector whose configuration did not change. The same removed+added
	// pair stops the current instance and starts a fresh one, consuming the
	// admission's token on this serialized path (gate r3 M4, M10).
	for id, intent := range mr.m.forcedRestarts {
		order := mr.m.PairingAttempts().LockChannel(id)
		if !order.MatchesConfig(mr.cfg) {
			order.Unlock()
			continue // this snapshot must not consume a later accepted restart
		}
		_, enabled := mr.list[id]
		_, known := mr.m.channelHashes[id]
		if order.acceptsRestart(intent, mr.cfg) && enabled && known && !slices.Contains(mr.added, id) {
			mr.added = append(mr.added, id)
			mr.removed = append(mr.removed, id)
		}
		delete(mr.m.forcedRestarts, id)
		order.Unlock()
	}

	// Failed teardown belongs to the captured resource, not the reason that
	// first selected its restart. Retry even when settings/credentials are now
	// identical or an unconditional restart intent has already been consumed.
	for id := range mr.m.pendingDisposals {
		if !slices.Contains(mr.removed, id) {
			mr.removed = append(mr.removed, id)
		}
		if _, enabled := mr.list[id]; enabled && !slices.Contains(mr.added, id) {
			mr.added = append(mr.added, id)
		}
	}

	// Fix 16: cancel the existing dispatcher before creating a new one to prevent context leak.
	//
	// Capture the OLD task locally before it is replaced: newDispatchContext
	// (below) immediately overwrites m.dispatchTask/m.dispatchCtx with a fresh
	// generation, so oldTask is the only reference we will have left to wait on
	// the OLD generation's goroutines in the quiesce phase further down.
	mr.oldTask = mr.m.dispatchTask
	if mr.oldTask != nil {
		mr.oldTask.cancel()
	}

	// Refresh the dispatch context (and m.dispatchCtx, used by RegisterChannel and
	// post-reload workers) in lockstep with m.dispatchTask. Without this, dispatch
	// goroutines for channels added after a reload run on the just-canceled context
	// and silently drop messages.
	//
	// Moved up from after the removed-channels loop (below) so it runs BEFORE the
	// quiesce wait releases m.mu: a concurrent RegisterChannel landing in that
	// released window must bind its worker to this live context, not the one we
	// just cancelled above.
	mr.dispatchCtx, mr.cancel = mr.m.newDispatchContext(mr.ctx)
}

// quiesceDispatch waits for the previous dispatch generation to exit without holding the manager lock.
func (mr *managerReload) quiesceDispatch() {
	// Quiesce the OLD dispatch generation before ANY worker queue for a removed
	// channel is closed (see unregisterChannelLocked, invoked from deferFuncs at
	// the end of this function).
	//
	// Cancelling oldTask above is not sufficient: enqueueOutbound and its media
	// counterpart select on `w.queue <- msg` vs `<-ctx.Done()`, and a select whose
	// send case is already runnable can be taken even after cancellation — so
	// closing a removed channel's queue while the OLD dispatchOutbound /
	// dispatchOutboundMedia goroutines might still be mid-select races a send
	// against the close. A send on a closed channel PANICS — this is the same
	// shape as the StopAll bug fixed in f5cfa241, just triggered by Reload
	// instead of shutdown.
	//
	// The wait MUST run with m.mu released: dispatchLoop takes m.mu.RLock() to
	// resolve a worker before it can even reach that select, so waiting under
	// m.mu.Lock() — held for the rest of this function via the defer above —
	// would deadlock against an OLD dispatch goroutine that has not yet gotten
	// past the RLock gate.
	//
	// Releasing here is safe: in production, Reload is only ever invoked from the
	// gateway's single reload-consumer loop (pkg/gateway/gateway.go's `for { select
	// { ... } }`), which is itself single-flight (reloadCoalesceMu /
	// beginReload+finishReload coalesce concurrent triggers into the in-flight
	// cycle rather than starting a second one) and mutually exclusive with the
	// shutdown path that calls StopAll — both are arms of the very same select, so
	// only one of {Reload, StopAll} ever runs at a time. Nothing can therefore
	// mutate m.dispatchTask/m.workers/m.channels out from under this wait via
	// another Reload or StopAll call. The one real concurrent caller of a Manager
	// method, RegisterChannel, is handled above (it observes the already-refreshed
	// dispatchCtx). A concurrent RLock reader (GetStatus/GetChannel/
	// GetEnabledChannels/SendMessage/SendToChannel/SendMedia) can observe the NEW
	// m.config/m.secrets paired with the OLD m.channels/m.workers/m.channelHashes
	// during this window, but none of those readers combine config with the
	// channel set, so that transient mismatch is not observable as a bug.
	if mr.oldTask != nil {
		hook := mr.m.reloadHandoffHook
		mr.m.mu.Unlock()
		if hook != nil {
			hook()
		}
		mr.oldTask.wg.Wait() // OLD dispatchers have EXITED; nothing can send on a removed channel's queue now
		mr.m.mu.Lock()
		mr.m.observeReloadWriteLock(reloadLockReacquired)
	}
}

// removeChannels stops removed channels and schedules their locked unregister operations.
func (mr *managerReload) removeChannels() {
	// Fix 14 (removed loop): capture loop variable with a local copy to avoid Go closure capture bug.
	mr.deferFuncs = make([]func(), 0, len(mr.removed)+len(mr.added))
	mr.removedInstances = make(map[string]Channel, len(mr.removed))
	for _, name := range mr.removed {
		n := name // local copy — prevents closure from capturing the loop variable
		// Select the exact resource at the guarded dispatch effect. Never look
		// it up again after releasing this guard for native teardown.
		order := mr.m.PairingAttempts().LockChannel(n)
		if !order.MatchesConfig(mr.cfg) {
			order.Unlock()
			continue
		}
		channel := mr.m.channels[n]
		if pending := mr.m.pendingDisposals[n]; pending != nil {
			channel = pending // retry the captured object, never a successor by name
		}
		order.Unlock()
		// #1277: remember the stale instance pointer. The unregister is
		// deferred to restartExisting, so until then m.channels[n] still
		// holds it; startAdded must not mistake it for an instance THIS
		// pass constructed when the same instance is also in added
		// (a credential-signature-forced re-attempt whose factory failed).
		mr.removedInstances[n] = channel
		// Defense-in-depth: a "removed" name that never resolved to a registered
		// channel (e.g. it failed to construct on a prior boot/reload) leaves
		// m.channels[n] nil. Calling Stop would panic and crash the gateway. Skip the
		// Stop but still queue the unregister so any stale bookkeeping is cleaned up.
		if channel == nil {
			logger.WarnCF("channels", "Skipping stop for unregistered channel", map[string]any{
				"channel": n,
			})
			staleWorker := mr.m.workers[n]
			mr.deferFuncs = append(mr.deferFuncs, func() {
				mr.m.unregisterInstanceLocked(n, nil, staleWorker)
			})
			continue
		}
		logger.InfoCF("channels", "Stopping channel", map[string]any{
			"channel": n,
		})
		if err := channel.Stop(mr.ctx); err != nil {
			logger.ErrorCF("channels", "Error stopping channel", map[string]any{
				"channel": n,
				"error":   err.Error(),
			})
			mr.retainFailedDisposal(n, channel, err)
			continue // unfinished cleanup must not schedule unregister
		}
		if mr.m.pendingDisposals[n] == channel {
			delete(mr.m.pendingDisposals, n)
		}
		// Tear down exactly the instance and worker being removed. When the
		// same name is also added (a forced or credential-driven restart),
		// startAdded has already published the new instance and worker under
		// that name; they must survive this deferred removal (gate r3 M10).
		oldWorker := mr.m.workers[n]
		if oldWorker != nil && oldWorker.ch != channel {
			oldWorker = nil // the successor worker does not belong to this disposal
		}
		mr.deferFuncs = append(mr.deferFuncs, func() {
			mr.m.unregisterInstanceLocked(n, channel, oldWorker)
		})
	}
}

// initializeAdded builds added-channel configuration, filters stale failures, and initializes new channels.
func (mr *managerReload) initializeAdded() (error, bool) {
	// dispatchCtx/cancel were already created above (before the quiesce wait), so
	// added-channel workers below bind to that same refreshed generation.
	var err error
	mr.cc, err = toChannelConfig(mr.cfg, mr.added)
	if err != nil {
		logger.ErrorC("channels", fmt.Sprintf("toChannelConfig error: %v", err))
		mr.m.config = mr.oldConfig
		mr.m.liveCfg.Store(mr.oldConfig)
		mr.m.secrets = mr.oldSecrets
		mr.m.credSigs = mr.oldCredSigs
		mr.cancel()
		return err, true
	}
	// Capture the current failure list before clearing so we can revert it if
	// initChannels fails — preventing a false-positive degraded signal after a
	// rolled-back reload.
	oldFailed := append([]ChannelInitError(nil), mr.m.failedChannels...)

	// Scope the clear to (a) the channels being re-attempted (the added set)
	// and (b) any channel that is no longer enabled in the NEW config at all.
	// Entries for channels that are unchanged AND still enabled are left
	// intact so that an unchanged-but-still-failed channel continues to be
	// reported as degraded. Entries in added are dropped here; initChannels
	// will re-record a failure if they fail again.
	//
	// (b) closes a real, reproduced defect: enable_channel("irc") with no
	// credentials yet fails ITS PREREQUISITE CHECK before ever reaching
	// initChannel — so it is NEVER hash-committed to m.channelHashes (the
	// added-loop below deletes it from `list` on failure, same as a real
	// construction failure). A channel that was never hash-committed can
	// never appear in a later reload's `removed` diff either (compareChannels
	// only emits `removed` for keys PRESENT in the old m.channelHashes) — so
	// disable_channel("irc") afterward produces neither an `added` nor a
	// `removed` entry for it, and the ORIGINAL added-only clear left its
	// ChannelInitError orphaned in m.failedChannels forever. /health then
	// reported "degraded" permanently, surviving every subsequent reload,
	// because no future reload's added/removed diff could ever reach an
	// instanceID that was never successfully committed in the first place —
	// only a full gateway restart (which rebuilds m.failedChannels from
	// scratch) cleared it. `list` here is toChannelHashes(cfg) — the set of
	// instanceIDs enabled in the NEW config — computed above and not yet
	// mutated by the added-loop's own `delete(list, n)` failure bookkeeping,
	// so checking membership in it is exactly "is this channel enabled at
	// all right now", independent of whether it was ever hash-committed.
	// Disabling a channel is a clean state, never a degraded one, regardless
	// of whether it was running, never-started, or already failed.
	addedNames := make(map[string]struct{}, len(mr.added))
	for _, n := range mr.added {
		addedNames[n] = struct{}{}
	}
	kept := mr.m.failedChannels[:0]
	for _, f := range mr.m.failedChannels {
		if _, stillEnabled := mr.list[f.Name]; !stillEnabled {
			continue // no longer enabled in the new config — stale, drop it
		}
		if _, inAdded := addedNames[f.Name]; !inAdded {
			kept = append(kept, f)
		}
	}
	mr.m.failedChannels = kept

	err = mr.m.initChannels(mr.cc)
	if err != nil {
		logger.ErrorC("channels", fmt.Sprintf("initChannels error: %v", err))
		mr.m.config = mr.oldConfig
		mr.m.liveCfg.Store(mr.oldConfig)
		mr.m.secrets = mr.oldSecrets
		mr.m.credSigs = mr.oldCredSigs
		mr.m.failedChannels = oldFailed
		mr.cancel()
		return err, true
	}
	return nil, false
}

// startAdded starts newly initialized channels and creates their workers.
func (mr *managerReload) startAdded() {
	// Fix 14 (added loop): capture loop variables with local copies.
	for _, name := range mr.added {
		n := name // local copy — prevents closure from capturing the loop variable
		channel := mr.m.channels[n]
		// Defense-in-depth: if the diff produced an "added" name that does not resolve
		// to a constructed channel (e.g. a config-key/registered-name mismatch, or an
		// initChannels if-ladder that skipped a misconfigured channel), m.channels[n]
		// is nil. Calling Start on it would panic and crash the entire gateway. Record
		// a degraded failure, drop the hash so the channel is re-attempted on the next
		// reload, and continue — a single missing channel must NEVER take down the bus.
		//
		// #1277: the same guard covers the stale case — when n was ALSO removed
		// this reload, m.channels[n] still holds the OLD (stopped) instance
		// because the unregister is deferred to restartExisting. A pointer
		// match with the removed instance means this pass's factory FAILED to
		// construct a replacement, and starting the stale instance here would
		// resurrect the removed credential's channel.
		if stale, wasRemoved := mr.removedInstances[n]; wasRemoved && channel == stale {
			channel = nil
		}
		if channel == nil {
			// Give a specific, actionable reason when this is the ordinary,
			// well-understood case of an enabled channel that simply hasn't
			// been configured yet (initChannels's prerequisite-checker branch
			// skips construction silently rather than erroring, so from here
			// the only signal is that m.channels[n] never got populated).
			// Falling back to the generic "config/registration name mismatch
			// or skipped init" text for THIS case reads as an internal bug to
			// whoever is troubleshooting it, when it is normal, expected
			// behavior for "enable_channel called before configure_channel".
			// Reserve the generic text for the case it actually describes: a
			// genuinely unexpected nil registration with no missing
			// prerequisite to explain it.
			reason := fmt.Errorf(
				"reload: channel %q was marked for start but is not registered "+
					"(config/registration name mismatch or skipped init)", n)
			if inst, ok := mr.cc[n]; ok {
				instType := inst.Type
				if instType == "" {
					instType = n
				}
				if checker, hasChecker := getPrerequisite(instType); hasChecker {
					if missing, prereqOK := checker(inst); !prereqOK {
						reason = fmt.Errorf(
							"channel %q is enabled but missing required configuration (%s) — "+
								"configure it, then it will connect on the next reload", n, missing)
					}
				}
			}
			// initChannels already recorded the specific factory failure when
			// construction errored for this instance (the same reason this
			// channel is nil). Appending the generic not-registered reason on
			// top would double-count the instance in FailedChannels — #1277's
			// RED pack pins exactly one failure entry per degraded connection —
			// and would bury the actionable cause under boilerplate. Record the
			// generic reason only when no failure for this instance exists yet
			// (the genuine mismatch/skip case, e.g. the prerequisite-check skip).
			if !managerHasFailureFor(mr.m.failedChannels, n) {
				mr.m.recordChannelFailure(n, n, reason)
			}
			delete(mr.list, n)
			continue
		}
		logger.InfoCF("channels", "Starting channel", map[string]any{
			"channel": n,
		})
		// An admitted pairing start for n (ready, at this revision) is
		// consumed by this start only (gate r3 M2, M14).
		// Only an attempt committed at this reload's own revision starts; any
		// other is left to the reload built for it (gate r5 R5-A05).
		token, stamp, current := mr.m.PairingAttempts().ReadyForSnapshot(n, mr.cfg)
		if !current {
			delete(mr.list, n)
			continue
		}
		if err := channel.Start(WithPairingStart(mr.ctx, token, false, stamp)); err != nil {
			logger.ErrorCF("channels", "Failed to start channel", map[string]any{
				"channel": n,
				"error":   err.Error(),
			})
			if token != "" && mr.m.PairingAttempts().Release(n, token, PairingOutcomeStartFailed) {
				// The admitted pairing ended before its start: its chat (or
				// Connectors) is told why, never left waiting for a code
				// (gate r4 T2-SF-16).
				mr.m.notifyPairingLocked(n, token, PairingStatusError, PairingStartFailureMessage(err))
			}
			mr.recordStartFailure(n, channel, err)
			continue
		}
		if token != "" {
			// The start ran without activating a pairing for its admission
			// (the channel needed none): close it, so it can never start late.
			mr.m.PairingAttempts().Release(n, token, PairingOutcomeNoPairing)
		}
		mr.publishStartedWorker(n, channel)
	}
}

// restartExisting commits channel hashes and restarts dispatchers and unchanged-channel workers.
func (mr *managerReload) restartExisting() error {
	// Commit hashes only for successfully started channels.
	mr.commitAppliedHashes()

	// Restart the bus dispatchers + TTL janitor against the new dispatchCtx so
	// outbound routing and stale-entry eviction resume after the old context was
	// canceled above. (Reload previously forgot the janitor here — startDispatchers
	// keeps StartAll and Reload in lockstep so it can't be omitted again.)
	mr.m.startDispatchers(mr.dispatchCtx)

	// Restart workers for existing (unchanged) channels on the new dispatch context.
	// Without this, unchanged channel workers retain the old (canceled) context
	// and stop routing messages after a Reload.
	//
	// We must wait for old worker goroutines to finish (they close w.done/w.mediaDone
	// on exit) and then reset those channels before launching new goroutines.
	// Without this, the new goroutines' defer close() would panic with
	// "close of closed channel".
	addedSet := make(map[string]struct{}, len(mr.added))
	for _, n := range mr.added {
		addedSet[n] = struct{}{}
	}
	for name, w := range mr.m.workers {
		if pending := mr.m.pendingDisposals[name]; pending != nil && pending == w.ch {
			continue // do not resume dispatch over unfinished captured cleanup
		}
		if _, isNew := addedSet[name]; isNew {
			continue // already started above
		}
		if w.gen == mr.m.dispatchGen {
			// Started on this reload's own live context during the unlocked
			// handoff (RegisterChannel): it belongs to the new generation and
			// must not be joined as if it were cancelled.
			continue
		}
		mr.restartDrainedWorker(name, w)
	}

	// Execute the register/unregister mutations while STILL holding m.mu.
	//
	// These call registerChannelLocked / unregisterChannelLocked, which mutate the
	// shared m.channels / m.workers / m.mux maps. Concurrent readers take m.mu.RLock
	// (SendMessage, GetStatus, GetChannel, the dispatchLoop goroutines restarted by
	// startDispatchers above) and a concurrent RegisterChannel takes m.mu.Lock, so
	// mutating these maps with the lock released is a data race (and a concurrent
	// map read+write panic). We therefore keep the lock held: the deferred
	// m.mu.Unlock() at the top releases it on return.
	//
	// This is deadlock-free: unregisterChannelLocked blocks on <-w.done / <-w.mediaDone
	// (and runs synchronously), but runWorker/runMediaWorker close those channels on
	// ctx cancellation or queue close WITHOUT acquiring m.mu, so the wait cannot block
	// on the lock we hold. The *Locked helpers must never acquire m.mu themselves
	// (only their exported wrappers RegisterChannel/UnregisterChannel do) — calling
	// them here while holding the lock relies on that invariant.
	for _, f := range mr.deferFuncs {
		f()
	}
	return mr.startCleanupErr
}

func (m *Manager) RegisterChannel(name string, channel Channel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.registerChannelLocked(name, channel)
	m.wirePairingAttemptsLocked(name, channel)

	// Spin up a worker so SendMessage/SendMedia can route to this channel.
	// Without a worker, synchronous delivery (e.g., media frames) fails with
	// "channel has no active worker".
	if _, hasWorker := m.workers[name]; !hasWorker && m.dispatchCtx != nil {
		w := newChannelWorker(m.channelTypeForRateLimit(name), channel)
		w.gen = m.dispatchGen
		m.workers[name] = w
		// Snapshot m.config while still holding m.mu.Lock() — see runWorker's
		// doc comment.
		go m.runWorker(m.dispatchCtx, name, w, m.config)
		go m.runMediaWorker(m.dispatchCtx, name, w)
	}
}

// registerChannelLocked registers a channel. Caller must hold m.mu.
func (m *Manager) registerChannelLocked(name string, channel Channel) {
	m.channels[name] = channel
	if m.mux != nil {
		m.registerChannelHTTPHandler(name, channel)
	}
}

func (m *Manager) UnregisterChannel(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unregisterChannelLocked(name)
}

// unregisterInstanceLocked removes one specific channel instance and its
// worker: the HTTP handlers of oldCh, oldW's queues, and the map entries only
// while they still point at them, so a replacement published under the same
// name is untouched. Caller must hold m.mu.
func (m *Manager) unregisterInstanceLocked(name string, oldCh Channel, oldW *channelWorker) {
	if oldCh != nil && m.mux != nil {
		m.unregisterChannelHTTPHandler(name, oldCh)
	}
	if oldW != nil {
		close(oldW.queue)
		<-oldW.done
		close(oldW.mediaQueue)
		<-oldW.mediaDone
	}
	if m.workers[name] == oldW {
		delete(m.workers, name)
	}
	if m.channels[name] == oldCh {
		delete(m.channels, name)
	}
}

// unregisterChannelLocked unregisters a channel. Caller must hold m.mu.
func (m *Manager) unregisterChannelLocked(name string) {
	if ch, ok := m.channels[name]; ok && m.mux != nil {
		m.unregisterChannelHTTPHandler(name, ch)
	}
	if w, ok := m.workers[name]; ok && w != nil {
		close(w.queue)
		<-w.done
		close(w.mediaQueue)
		<-w.mediaDone
	}
	delete(m.workers, name)
	delete(m.channels, name)
}

// SendMessage sends an outbound message synchronously through the channel
// worker's rate limiter and retry logic. It blocks until the message is
// delivered (or all retries are exhausted), which preserves ordering when
// a subsequent operation depends on the message having been sent.
func (m *Manager) SendMessage(ctx context.Context, msg bus.OutboundMessage) error {
	m.mu.RLock()
	_, exists := m.channels[msg.Channel]
	w, wExists := m.workers[msg.Channel]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("channel %s not found", msg.Channel)
	}
	if !wExists || w == nil {
		return fmt.Errorf("channel %s has no active worker", msg.Channel)
	}

	maxLen := 0
	if mlp, ok := w.ch.(MessageLengthProvider); ok {
		maxLen = mlp.MaxMessageLength()
	}
	// The direct send path does not carry manager-injected notices (those flow
	// via notifyDrop -> bus -> runWorker), but detect the sentinel defensively so
	// the no-amplification guard holds here too.
	isNotice := strings.HasPrefix(msg.Content, dropNoticePrefix)
	if maxLen > 0 && len([]rune(msg.Content)) > maxLen {
		for _, chunk := range SplitMessage(msg.Content, maxLen) {
			chunkMsg := msg
			chunkMsg.Content = chunk
			m.sendWithRetry(ctx, msg.Channel, w, chunkMsg, isNotice)
		}
	} else {
		m.sendWithRetry(ctx, msg.Channel, w, msg, isNotice)
	}
	return nil
}

// SendMedia sends outbound media synchronously through the channel worker's
// rate limiter and retry logic. It blocks until the media is delivered (or all
// retries are exhausted), which preserves ordering when later agent behavior
// depends on actual media delivery.
func (m *Manager) SendMedia(ctx context.Context, msg bus.OutboundMediaMessage) error {
	m.mu.RLock()
	_, exists := m.channels[msg.Channel]
	w, wExists := m.workers[msg.Channel]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("channel %s not found", msg.Channel)
	}
	if !wExists || w == nil {
		return fmt.Errorf("channel %s has no active worker", msg.Channel)
	}

	return m.sendMediaWithRetry(ctx, msg.Channel, w, msg)
}

func (m *Manager) SendToChannel(ctx context.Context, channelName, chatID, content string) error {
	m.mu.RLock()
	channel, exists := m.channels[channelName]
	w, wExists := m.workers[channelName]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("channel %s not found", channelName)
	}

	msg := bus.OutboundMessage{
		Channel: channelName,
		ChatID:  chatID,
		Content: content,
	}

	if wExists && w != nil {
		select {
		case w.queue <- msg:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Fallback: direct send (should not happen in normal operation).
	// channel was captured under the lock above, so this access is safe.
	return channel.Send(ctx, msg)
}
