// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// ADR-066 D2 rung 4 — the live provider limits query (T066-10; FR-003,
// FR-001, FR-007; B-04, B-08).
//
// LiveLimits answers "what context window does the PROVIDER say this model
// has?" from a 24 h on-disk cache at $OMNIPUS_HOME/cache/model_limits.json,
// keyed by (provider id, base URL, model) — a catalog `api` change therefore
// yields a new key and a fresh answer.
//
// The query is made ON DEMAND ONLY: at the first resolution that reaches
// this rung for a key, never at boot (constructing or installing the rung
// performs no I/O beyond reading the cache file) and never on a timer. It
// is also never on the turn path: Lookup NEVER blocks on the network. A
// cache miss returns (0, false) immediately — ResolveWindow continues to
// the next rung now — and starts one background fetch for that key; the
// live value applies at the next resolution (the next reload, the next
// settings write, the next catalog projection). One caller waits: a turn
// that would otherwise be refused for its unknown window waits for a fetch
// that is already running (InFlight, unknown_window_wait.go, #2366).
// A failed fetch caches nothing (E9: an expired entry plus a dead endpoint
// falls through to the catalog/floor for a cloud row and to the
// context_window_unknown refusal for a local row) and backs off for
// liveLimitsFailureBackoff so repeated resolutions do not hammer a dead
// endpoint.
//
// Credential: a cloud row is queried only when the credential store has a
// key for the provider (rung skipped without one, nothing fetched). Local
// rows (ADR-067 `locality: local`) and OpenRouter need none.
//
// E17: a hand-edited cache can only LOWER the window — ResolveWindow clamps
// a live value to the catalog's capability when the catalog knows one.
//
// Per-protocol endpoints (ADR-066 D2, 2026-08-22 survey):
//   - ollama (local): GET {host}/api/ps → models[].context_length, the
//     window the model is LOADED with; then POST {host}/api/show →
//     model_info["<arch>.context_length"], the architecture maximum, for a
//     model that is not resident. Both field names were verified against a
//     running daemon (Ollama 0.32.3, 2026-08-24; ADR §16's "unverified" is
//     resolved). The native API lives at the row's host, not under /v1.
//   - openai-compatible, google, anthropic, xai: GET {base}/models (xAI:
//     /language-models; Google: `models[]` with `name: models/<id>` and
//     `inputTokenLimit`), matching the model's `id`/`name` and reading the
//     first present of context_length, context_window, max_input_tokens,
//     max_context_length, inputTokenLimit, max_model_len (vLLM). Providers
//     whose list carries no limit (OpenAI, DeepSeek, Z.ai, Moonshot,
//     MiniMax) simply miss and the ladder continues to the catalog.

const (
	// liveLimitsTTL is how long a fetched window is trusted (FR-003).
	liveLimitsTTL = 24 * time.Hour
	// liveLimitsFailureBackoff is how long a failed fetch suppresses a
	// retry for the same key. In-memory only — a restart retries.
	liveLimitsFailureBackoff = 15 * time.Minute
	// liveLimitsRequestTimeout bounds one background fetch.
	liveLimitsRequestTimeout = 10 * time.Second
	// liveLimitsMaxBody caps an upstream response body.
	liveLimitsMaxBody = 4 << 20
	// liveLimitsMaxWindow is the sanity ceiling on any reported window; a
	// value above it (tampered cache, broken endpoint) is ignored.
	liveLimitsMaxWindow = 100_000_000
	// liveLimitsFileVersion is the on-disk cache format version.
	liveLimitsFileVersion = 1
)

// LiveLimitsOptions configures NewLiveLimits.
type LiveLimitsOptions struct {
	// CachePath is the cache file, normally
	// $OMNIPUS_HOME/cache/model_limits.json. Required.
	CachePath string
	// Credential returns the provider's API key from the credential store,
	// or "" when there is none. nil means "no credential for anyone": every
	// cloud row that needs a key is skipped. Local providers use
	// LocalCredential instead.
	Credential func(provider string) string
	// LocalCredential returns the key of the one saved connection of a local
	// provider that the size question for model goes to at baseURL, or "" when
	// that connection has none. It must never return another connection's key
	// (#2366). nil sends no key to any local provider.
	LocalCredential func(provider, baseURL, model string) string
	// ConnectionCredential returns the own key of one saved connection, or "".
	// LookupConnection uses it for a local provider, with the connection its
	// caller names; nil sends no key there.
	ConnectionCredential func(saved *config.ModelConfig) string
	// Client performs the upstream requests. nil uses a plain client with
	// liveLimitsRequestTimeout.
	Client *http.Client
	// Now is the clock; nil uses time.Now. Tests drive the TTL with it.
	Now func() time.Time
	// OnWindowLanded is called, off the caller's goroutine, whenever a
	// background fetch stores a NEW or CHANGED window for a key. nil
	// disables the notification.
	//
	// It exists because Lookup never blocks (FR-003): the resolution that
	// reached the rung has already returned by the time the answer arrives,
	// and an AgentInstance caches its window at construction. For a
	// `locality: local` row with no catalog entry that resolution is
	// WindowResolution{Unknown} — and runTurn refuses every subsequent turn
	// with context_window_unknown. Without a notification the live value
	// would sit in the cache, correct and unused, until something else
	// happened to trigger a reload; the gateway wires this to TriggerReload
	// so the refused resolution simply re-runs and the endpoint's own
	// reported window applies (FR-007, US-2.AC2).
	//
	// It is NOT a timer: it fires only as the tail of a fetch some
	// resolution asked for.
	OnWindowLanded func(provider, baseURL, model string, window int)
}

// LiveLimits is rung 4's implementation. Install with
// SetLiveWindowLookup(ll.Lookup).
type LiveLimits struct {
	cachePath  string
	credential func(string) string
	localKey   func(provider, baseURL, model string) string
	connKey    func(saved *config.ModelConfig) string
	client     *http.Client
	now        func() time.Time
	onLanded   func(provider, baseURL, model string, window int)

	mu        sync.Mutex
	loaded    bool
	entries   map[string]liveLimitEntry // key → entry (the on-disk mirror)
	inflight  map[string]chan struct{}  // key → closed when its fetch has ended
	failedAt  map[string]time.Time
	failedHow map[string]LiveWindowFailure // key → how the query marked in failedAt ended
	failedOn  map[string]string            // key → liveConnectionMark of the connection that query used
	saveMu    sync.Mutex                   // one cache file write at a time; never held with mu
	wg        sync.WaitGroup

	// lifetime bounds every background fetch and every cache write. Close
	// cancels it; a fetch that is in flight aborts, and one that has just
	// landed discards its answer instead of writing the cache file. Before
	// this existed the fetch ran on context.Background() and the instance was
	// never retained by the gateway, so a write could land AFTER shutdown —
	// on 2026-09-12 every one of 130 integration-test gateways re-created
	// $OMNIPUS_HOME/cache/model_limits.json after its home dir had been
	// removed, and one landed mid-RemoveAll ("directory not empty").
	lifetime  context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
}

// liveLimitEntry is one cached answer. not-wire-format: the on-disk cache
// record, never emitted to the SPA.
type liveLimitEntry struct {
	Provider  string    `json:"provider"`
	BaseURL   string    `json:"base_url"`
	Model     string    `json:"model"`
	Window    int       `json:"window"`
	FetchedAt time.Time `json:"fetched_at"`
}

// liveLimitsFile is the cache file. not-wire-format: on-disk only.
type liveLimitsFile struct {
	Version int              `json:"version"`
	Entries []liveLimitEntry `json:"entries"`
}

// NewLiveLimits builds the rung. It performs no I/O: the cache file is read
// lazily at the first Lookup and nothing is ever fetched until a resolution
// reaches the rung.
func NewLiveLimits(opts LiveLimitsOptions) *LiveLimits {
	ll := &LiveLimits{
		cachePath:  opts.CachePath,
		credential: opts.Credential,
		localKey:   opts.LocalCredential,
		connKey:    opts.ConnectionCredential,
		client:     opts.Client,
		now:        opts.Now,
		onLanded:   opts.OnWindowLanded,
		entries:    map[string]liveLimitEntry{},
		inflight:   map[string]chan struct{}{},
		failedAt:   map[string]time.Time{},
		failedHow:  map[string]LiveWindowFailure{},
		failedOn:   map[string]string{},
	}
	ll.lifetime, ll.cancel = context.WithCancel(context.Background())
	if ll.credential == nil {
		ll.credential = func(string) string { return "" }
	}
	if ll.localKey == nil {
		ll.localKey = func(string, string, string) string { return "" }
	}
	if ll.client == nil {
		ll.client = &http.Client{Timeout: liveLimitsRequestTimeout}
	}
	if ll.now == nil {
		ll.now = time.Now
	}
	// The question follows no redirect, whichever client asks: the answer is
	// at the saved address or there is none, and neither the key nor the
	// model name is sent on to another address.
	client := *ll.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ll.client = &client
	return ll
}

// Lookup is the LiveWindowLookup. It returns (window, true) from a fresh
// cache entry; otherwise (0, false) at once, starting a background fetch
// for the key when one is warranted (not already in flight, not backing
// off, credential present when required).
func (ll *LiveLimits) Lookup(provider, baseURL, model string) (int, bool) {
	provider, baseURL, model = strings.TrimSpace(provider), strings.TrimSpace(baseURL), strings.TrimSpace(model)
	return ll.lookup(provider, baseURL, model, func() string { return ll.localKey(provider, baseURL, model) }, false)
}

// LookupConnection is Lookup for a caller that knows the saved connection the
// address came from (LiveWindowConnectionLookup). A local provider's question
// carries that connection's own key, read from the settings the caller
// resolved the address with, or no key when saved is nil.
func (ll *LiveLimits) LookupConnection(provider, baseURL, model string, saved *config.ModelConfig) (int, bool) {
	provider, baseURL, model = strings.TrimSpace(provider), strings.TrimSpace(baseURL), strings.TrimSpace(model)
	return ll.lookup(provider, baseURL, model, func() string {
		if saved == nil || ll.connKey == nil {
			return ""
		}
		return ll.connKey(saved)
	}, true)
}

// lookup is the body of Lookup and LookupConnection. localKey supplies the key
// of the connection asked and is called only when a query is planned; named is
// true for LookupConnection.
func (ll *LiveLimits) lookup(provider, baseURL, model string, localKey func() string, named bool) (int, bool) {
	if provider == "" || model == "" {
		return 0, false
	}
	key := liveLimitsKey(provider, baseURL, model)
	now := ll.now()

	ll.mu.Lock()
	defer ll.mu.Unlock()
	ll.loadLocked()

	if e, ok := ll.entries[key]; ok && liveEntryFresh(e, now) {
		return e.Window, true
	}
	if _, busy := ll.inflight[key]; busy {
		return 0, false
	}
	target, ok := ll.planLocked(provider, baseURL, model, localKey, named)
	if !ok {
		return 0, false
	}
	// The pause after a failure belongs to the connection as it was saved
	// then: the same address with a corrected key or password is asked.
	if at, failed := ll.failedAt[key]; failed && now.Sub(at) < liveLimitsFailureBackoff &&
		ll.failedOn[key] == liveConnectionMark(target) {
		return 0, false
	}
	if ll.lifetime.Err() != nil {
		// Closed: serve the cache above, never start a fetch that would
		// write after shutdown.
		return 0, false
	}
	ll.inflight[key] = make(chan struct{})
	ll.wg.Add(1)
	go ll.fetchAndStore(key, target)
	return 0, false
}

// InFlight returns a channel that is closed when the fetch now running for the
// key has ended, whatever its outcome, or nil when none is running. It starts
// nothing and never blocks. Any number of callers may wait on the channel;
// Close ends the fetch and so closes it too.
func (ll *LiveLimits) InFlight(provider, baseURL, model string) <-chan struct{} {
	key := liveLimitsKey(strings.TrimSpace(provider), strings.TrimSpace(baseURL), strings.TrimSpace(model))
	ll.mu.Lock()
	defer ll.mu.Unlock()
	return ll.inflight[key]
}

// CachePath returns the resolved on-disk cache file (FR-003:
// $OMNIPUS_HOME/cache/model_limits.json). Exported so the boot wiring can be
// asserted against the real value rather than a re-derived one.
func (ll *LiveLimits) CachePath() string { return ll.cachePath }

// Wait blocks until every background fetch started so far has finished.
// Shutdown and tests use it; the resolver never does.
func (ll *LiveLimits) Wait() { ll.wg.Wait() }

// Close aborts every in-flight fetch, forbids new ones, and returns once
// the last fetch goroutine has exited — after which the instance performs
// no further I/O of any kind. Idempotent. The gateway calls it in shutdown
// step 1, alongside the other turn-triggering background services, so no
// cache write can outlive RunContext.
func (ll *LiveLimits) Close() {
	ll.closeOnce.Do(ll.cancel)
	ll.wg.Wait()
}

// Closed reports whether Close has been called.
func (ll *LiveLimits) Closed() bool { return ll.lifetime.Err() != nil }

// liveTarget is one planned fetch.
type liveTarget struct {
	provider string
	baseURL  string
	model    string
	protocol catalog.Protocol
	apiKey   string
}

// planLocked decides whether and how the key is fetched: the row's
// protocol (catalog first, then inferred for a custom row) and whether a
// credential is required and present. localKey supplies the key of a local
// provider's connection; named says that the caller named the connection
// (LookupConnection). ll.mu must be held.
func (ll *LiveLimits) planLocked(provider, baseURL, model string, localKey func() string, named bool) (liveTarget, bool) {
	t := liveTarget{provider: provider, baseURL: baseURL, model: model}
	var locality catalog.Locality
	selfAdded := false
	if row, ok := windowCatalog().Provider(provider); ok {
		t.protocol = row.Protocol
		locality = row.Locality
		if baseURL == "" {
			t.baseURL = row.API
		}
	} else {
		t.protocol = catalog.ProtocolOpenAICompatible
		if provider == "ollama" {
			t.protocol = catalog.ProtocolOllama
		}
		locality = catalog.DeriveLocality(provider, t.protocol, true, t.baseURL)
		selfAdded = true
	}
	if t.baseURL == "" {
		return t, false
	}
	if locality == catalog.LocalityLocal || (selfAdded && named) {
		// The key of the one connection asked, also for a self-added provider
		// whose connection the caller named. Sent when that connection has
		// one, never required.
		t.apiKey = strings.TrimSpace(localKey())
		return t, true
	}
	if liveNeedsCredential(provider) {
		t.apiKey = strings.TrimSpace(ll.credential(provider))
		if t.apiKey == "" {
			logger.DebugCF("agent", "Live limits query skipped: no credential in the store for the provider",
				map[string]any{"provider": provider, "model": model})
			return t, false
		}
	} else {
		t.apiKey = strings.TrimSpace(ll.credential(provider)) // sent when present, never required
	}
	return t, true
}

// liveNeedsCredential: OpenRouter needs no key; every other cloud row does
// (FR-003 "rung skipped without one"). Local rows never get here.
func liveNeedsCredential(provider string) bool {
	return provider != "openrouter"
}

// LiveWindowFailure says how the last query for a key ended when it brought no
// context window (#2366 FR-12). The three ways need different words for the
// person, and only an answer of the server is a reason not to ask again.
type LiveWindowFailure uint8

const (
	// LiveWindowNoFailure: no failed query is remembered for the key.
	LiveWindowNoFailure LiveWindowFailure = iota
	// LiveWindowNoAnswer: nobody answered (no connection, or the time limit).
	LiveWindowNoAnswer
	// LiveWindowModelMissing: the server says it does not have the model.
	LiveWindowModelMissing
	// LiveWindowNoSize: the server answered without a usable context window,
	// or refused the question.
	LiveWindowNoSize
)

// liveAnswerError is a failed query the server did answer: a status outside
// 2xx, an empty body, or a body that can't be read as the expected JSON.
type liveAnswerError struct {
	status       int
	modelMissing bool
	text         string
}

func (e *liveAnswerError) Error() string { return e.text }

// liveFailureOf classifies the end of a query without a usable window. err is
// nil when the server answered and named no window.
func liveFailureOf(err error) LiveWindowFailure {
	var answered *liveAnswerError
	switch {
	case err == nil:
		return LiveWindowNoSize
	case errors.As(err, &answered) && answered.modelMissing:
		return LiveWindowModelMissing
	case answered != nil:
		return LiveWindowNoSize
	default:
		return LiveWindowNoAnswer
	}
}

// LastFailure reports how the last query for the key ended, or
// LiveWindowNoFailure when it brought a window or none was made.
func (ll *LiveLimits) LastFailure(provider, baseURL, model string) LiveWindowFailure {
	key := liveLimitsKey(strings.TrimSpace(provider), strings.TrimSpace(baseURL), strings.TrimSpace(model))
	ll.mu.Lock()
	defer ll.mu.Unlock()
	return ll.failedHow[key]
}

// RetryUnanswered forgets a query nobody answered, and one the server answered
// with "model not found", so that the next Lookup for the key asks again at
// once. A turn calls it before it resolves an unknown window: a local program
// that was started after Omnipus, or a model that was installed meanwhile, is
// then found by the next message, with no timer in between. An answer without
// a context window, or a refusal, keeps its pause (liveLimitsFailureBackoff).
// It starts nothing itself.
func (ll *LiveLimits) RetryUnanswered(provider, baseURL, model string) {
	key := liveLimitsKey(strings.TrimSpace(provider), strings.TrimSpace(baseURL), strings.TrimSpace(model))
	ll.mu.Lock()
	defer ll.mu.Unlock()
	if how := ll.failedHow[key]; how == LiveWindowNoAnswer || how == LiveWindowModelMissing {
		delete(ll.failedAt, key)
		delete(ll.failedHow, key)
		delete(ll.failedOn, key)
	}
}

// fetchAndStore runs one background fetch and records the outcome. The turns
// that wait for it are released as soon as the outcome is in memory; the cache
// file is written afterwards and outside the lock a lookup needs, so a slow
// disk holds up neither them nor another chat.
func (ll *LiveLimits) fetchAndStore(key string, t liveTarget) {
	defer ll.wg.Done()
	ctx, cancel := context.WithTimeout(ll.lifetime, liveLimitsRequestTimeout)
	defer cancel()
	window, err := ll.fetch(ctx, t)
	if !ll.recordOutcome(key, t, window, err) {
		return
	}
	if err := ll.persist(); err != nil {
		logger.WarnCF("agent", "Could not persist the live model limits cache", map[string]any{
			"path": ll.cachePath, "error": err.Error(),
		})
	}
	logger.InfoCF("agent", "Live context window cached", map[string]any{
		"provider": t.provider, "model": t.model, "window": window, "ttl": liveLimitsTTL.String(),
	})
}

// recordOutcome puts the end of a fetch into memory and releases everyone who
// waits for it. It reports whether a window was stored.
func (ll *LiveLimits) recordOutcome(key string, t liveTarget, window int, err error) (stored bool) {
	ll.mu.Lock()
	ended := ll.inflight[key]
	delete(ll.inflight, key)
	defer func() {
		ll.mu.Unlock()
		if ended != nil {
			close(ended)
		}
	}()
	if ll.lifetime.Err() != nil {
		// Closed while the fetch was in flight: the answer (or the error the
		// cancellation produced) is discarded — no backoff mark, no cache
		// write, no reload notification.
		return false
	}
	now := ll.now()
	if err != nil || window <= 0 || window > liveLimitsMaxWindow {
		ll.failedAt[key] = now
		ll.failedHow[key] = liveFailureOf(err)
		ll.failedOn[key] = liveConnectionMark(t)
		fields := map[string]any{"provider": t.provider, "model": t.model, "base_url": liveSafeURL(t.baseURL)}
		if err != nil {
			fields["error"] = err.Error()
		} else {
			fields["window"] = window
		}
		logger.DebugCF("agent", "Live limits query did not yield a usable context window; next rung applies", fields)
		return false
	}
	delete(ll.failedAt, key)
	delete(ll.failedHow, key)
	delete(ll.failedOn, key)
	changed := true
	if prev, ok := ll.entries[key]; ok && prev.Window == window {
		changed = false
	}
	ll.entries[key] = liveLimitEntry{Provider: t.provider, BaseURL: liveSafeURL(t.baseURL), Model: t.model, Window: window, FetchedAt: now}
	if changed && ll.onLanded != nil {
		// Off this goroutine and outside ll.mu: the callback re-resolves
		// windows (a registry reload), which calls back into Lookup.
		go ll.onLanded(t.provider, t.baseURL, t.model, window)
	}
	return true
}

// persist writes the cache file from the entries as they are now. Writes are
// serialized by saveMu and never hold ll.mu, and nothing is written after Close.
func (ll *LiveLimits) persist() error {
	ll.saveMu.Lock()
	defer ll.saveMu.Unlock()
	ll.mu.Lock()
	raw, err := ll.encodeLocked()
	closed := ll.lifetime.Err() != nil
	ll.mu.Unlock()
	if err != nil || closed {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ll.cachePath), 0o700); err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(ll.cachePath, raw, 0o600)
}

// fetch dispatches on the row's protocol.
func (ll *LiveLimits) fetch(ctx context.Context, t liveTarget) (int, error) {
	switch t.protocol {
	case catalog.ProtocolOllama:
		return ll.fetchOllama(ctx, t)
	case catalog.ProtocolGoogle:
		return ll.fetchModelList(ctx, t, "/models?pageSize=1000", func(req *http.Request) {
			req.Header.Set("X-Goog-Api-Key", t.apiKey)
		})
	case catalog.ProtocolAnthropic:
		return ll.fetchModelList(ctx, t, "/models?limit=1000", func(req *http.Request) {
			req.Header.Set("X-Api-Key", t.apiKey)
			req.Header.Set("Anthropic-Version", "2023-06-01")
		})
	default:
		path := "/models"
		if t.provider == "xai" {
			path = "/language-models"
		}
		return ll.fetchModelList(ctx, t, path, func(req *http.Request) {
			if t.apiKey != "" {
				req.Header.Set("Authorization", "Bearer "+t.apiKey)
			}
		})
	}
}

// fetchModelList GETs a model list and extracts the model's window.
func (ll *LiveLimits) fetchModelList(ctx context.Context, t liveTarget, path string, auth func(*http.Request)) (int, error) {
	body, err := ll.do(ctx, http.MethodGet, strings.TrimSuffix(t.baseURL, "/")+path, nil, auth)
	if err != nil {
		return 0, err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, &liveAnswerError{text: "model list: " + err.Error()}
	}
	var items []map[string]any
	for _, k := range []string{"data", "models"} {
		if raw, ok := doc[k]; ok {
			if err := json.Unmarshal(raw, &items); err == nil && len(items) > 0 {
				break
			}
		}
	}
	for _, item := range items {
		if !liveModelMatches(item, t.model) {
			continue
		}
		return liveWindowField(item), nil
	}
	return 0, nil
}

// fetchOllama reads the loaded window from /api/ps, then the architecture
// maximum from /api/show. The native API is at the row's host: the catalog
// `api` is the OpenAI-compatible http://host:11434/v1 and /v1 is dropped.
//
// /api/ps and /api/show are two INDEPENDENT data sources (loaded window vs.
// architecture maximum) — a failure of the first (network hiccup, the model
// isn't currently loaded, a non-2xx) must not abort before the second is
// even tried. It is logged and swallowed here, not returned, so this rung
// still answers from /api/show exactly as it would if /api/ps had simply
// found no match.
//
// Both requests carry the connection's own key when it has one, as the chat
// request to the same address does (#2366).
func (ll *LiveLimits) fetchOllama(ctx context.Context, t liveTarget) (int, error) {
	host := strings.TrimSuffix(strings.TrimSuffix(t.baseURL, "/"), "/v1")
	auth := func(req *http.Request) {
		if t.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+t.apiKey)
		}
	}
	if body, err := ll.do(ctx, http.MethodGet, host+"/api/ps", nil, auth); err == nil {
		var ps struct { // not-wire-format: Ollama /api/ps response
			Models []map[string]any `json:"models"`
		}
		if jsonErr := json.Unmarshal(body, &ps); jsonErr == nil {
			for _, m := range ps.Models {
				if liveModelMatches(m, t.model) {
					if w := liveWindowField(m); w > 0 {
						return w, nil
					}
				}
			}
		}
	} else {
		logger.DebugCF("agent", "Ollama /api/ps failed; falling back to /api/show",
			map[string]any{"host": liveSafeURL(host), "model": t.model, "error": err.Error()})
	}
	payload, _ := json.Marshal(map[string]string{"model": t.model})
	body, err := ll.do(ctx, http.MethodPost, host+"/api/show", payload, func(req *http.Request) {
		auth(req)
		req.Header.Set("Content-Type", "application/json")
	})
	if err != nil {
		// /api/show is asked about this one model: its 404 says that the
		// program does not have the model.
		var answered *liveAnswerError
		if errors.As(err, &answered) && answered.status == http.StatusNotFound {
			answered.modelMissing = true
		}
		return 0, err
	}
	var show struct { // not-wire-format: Ollama /api/show response
		ModelInfo map[string]any `json:"model_info"`
	}
	if err := json.Unmarshal(body, &show); err != nil {
		return 0, &liveAnswerError{text: "ollama show: " + err.Error()}
	}
	for k, v := range show.ModelInfo {
		if strings.HasSuffix(k, ".context_length") {
			if w := liveInt(v); w > 0 {
				return w, nil
			}
		}
	}
	return 0, nil
}

// do performs one bounded request and returns the body on a 2xx JSON reply.
func (ll *LiveLimits) do(ctx context.Context, method, rawURL string, payload []byte, auth func(*http.Request)) ([]byte, error) {
	// No error below repeats the address as it was saved: it may hold a password.
	if _, err := url.Parse(rawURL); err != nil {
		return nil, errors.New("live limits: the saved address is not a valid URL")
	}
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, errors.New("live limits: no request could be built for the saved address")
	}
	req.Header.Set("Accept", "application/json")
	if auth != nil {
		auth(req)
	}
	resp, err := ll.client.Do(req)
	if err != nil {
		// The client's error names the address as it was asked. It is named in
		// the safe form instead; the cause stays wrapped, so a time limit or a
		// refused connection is still recognised.
		var asked *url.Error
		if errors.As(err, &asked) {
			return nil, &url.Error{Op: asked.Op, URL: liveSafeURL(rawURL), Err: asked.Err}
		}
		return nil, fmt.Errorf("live limits: %s %s: the request could not be sent", method, liveSafeURL(rawURL))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &liveAnswerError{status: resp.StatusCode, text: fmt.Sprintf("live limits: %s %s → status %d", method, liveSafeURL(rawURL), resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, liveLimitsMaxBody))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, &liveAnswerError{status: resp.StatusCode, text: "live limits: empty response"}
	}
	return body, nil
}

// liveModelMatches: the item's id/name/model equals the model, with
// Google's "models/<id>" prefix and Ollama's ":latest" normalisation.
func liveModelMatches(item map[string]any, model string) bool {
	for _, k := range []string{"id", "name", "model"} {
		s, _ := item[k].(string)
		if s == "" {
			continue
		}
		s = strings.TrimPrefix(s, "models/")
		if s == model || s == model+":latest" {
			return true
		}
	}
	return false
}

// liveWindowField reads the first present limit field.
func liveWindowField(item map[string]any) int {
	for _, k := range []string{"context_length", "context_window", "max_input_tokens", "max_context_length", "inputTokenLimit", "max_model_len"} {
		if w := liveInt(item[k]); w > 0 {
			return w
		}
	}
	return 0
}

func liveInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return 0
}

func liveLimitsKey(provider, baseURL, model string) string {
	return provider + "\x1f" + liveSafeURL(baseURL) + "\x1f" + model
}

// liveSafeURL is a saved address as it may be written to the log, to an error
// text and to the cache file: user name, password, the query and the part
// after "#" are replaced. An address without any of them comes back
// unchanged.
func liveSafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(address not readable)"
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return raw
	}
	safe := *u
	if u.User != nil {
		safe.User = url.User("xxxxx")
	}
	if u.RawQuery != "" {
		// The whole query, names included: a key can stand there alone.
		safe.RawQuery = "xxxxx"
	}
	safe.Fragment, safe.RawFragment = "", ""
	return safe.String()
}

// liveMarkSeed is new at every start, so a mark says nothing outside this run.
var liveMarkSeed = maphash.MakeSeed()

// liveConnectionMark tells one saved connection from the same address saved
// with another secret: a seeded hash of the address as saved and the key sent
// with it. It is kept in memory only, beside a remembered failure, so that a
// corrected key or password is asked at once.
func liveConnectionMark(t liveTarget) string {
	return strconv.FormatUint(maphash.String(liveMarkSeed, t.baseURL+"\x00"+t.apiKey), 16)
}

func liveEntryFresh(e liveLimitEntry, now time.Time) bool {
	if e.Window <= 0 || e.Window > liveLimitsMaxWindow || e.FetchedAt.IsZero() {
		return false
	}
	age := now.Sub(e.FetchedAt)
	return age >= 0 && age < liveLimitsTTL
}

// loadLocked reads the cache file once. A missing or corrupt file is a cold
// cache, never an error. ll.mu must be held.
func (ll *LiveLimits) loadLocked() {
	if ll.loaded {
		return
	}
	ll.loaded = true
	raw, err := os.ReadFile(ll.cachePath)
	if err != nil {
		return
	}
	var f liveLimitsFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != liveLimitsFileVersion {
		logger.WarnCF("agent", "Ignoring an unreadable live model limits cache; it will be rebuilt on demand",
			map[string]any{"path": ll.cachePath})
		return
	}
	for _, e := range f.Entries {
		if e.Provider == "" || e.Model == "" {
			continue
		}
		ll.entries[liveLimitsKey(e.Provider, e.BaseURL, e.Model)] = e
	}
}

// encodeLocked is the cache file's content: the fresh entries. ll.mu must be
// held.
func (ll *LiveLimits) encodeLocked() ([]byte, error) {
	now := ll.now()
	f := liveLimitsFile{Version: liveLimitsFileVersion}
	for _, e := range ll.entries {
		if liveEntryFresh(e, now) {
			f.Entries = append(f.Entries, e)
		}
	}
	return json.MarshalIndent(f, "", "  ")
}
