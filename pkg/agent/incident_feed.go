// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// incident_feed.go — the agent side of the §14.3 incident tracker
// (notifications spec §14.2; Chief Architect ruling 2026-12-24 07:49Z,
// option A). The tracker belongs to the gateway's notifier; the agent only
// observes. Every provider attempt that reached the provider is handed over
// as one finished notifications.ProviderAttempt (successes too, so an
// incident can end), after its text was masked; each change of the measured
// memory state goes to the memory feed (D74). Which incident an attempt
// belongs to is decided in one place, notifications.IncidentKindFor. Without
// a notifier (tests, the command line) nothing is sent and turns run as
// before.
package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// incidentFeedState is the loop's installed attempt feed and the
// generation of the memory feed it installed.
type incidentFeedState struct {
	attempts  atomic.Pointer[func(notifications.ProviderAttempt)]
	memoryGen atomic.Uint64
}

// SetIncidentFeed installs the gateway notifier's two feeds: attempts
// receives one ProviderAttempt per provider attempt, memory each change of
// the measured memory state. Both must never block (the notifier queues,
// and drops and counts when full). A nil func removes that feed.
//
// The memory feed is process-wide, because memory is one host-wide
// measurement and admission reads it without a loop; the latest install
// wins, and removing it removes only this loop's own install. After an
// install the next measurement is sent even if unchanged, so a seeded open
// incident can resolve.
func (al *AgentLoop) SetIncidentFeed(attempts func(notifications.ProviderAttempt), memory func(notifications.MemoryState)) {
	if al == nil {
		return
	}
	if attempts == nil {
		al.incidentFeed.attempts.Store(nil)
	} else {
		al.incidentFeed.attempts.Store(&attempts)
	}
	if memory == nil {
		releaseMemoryFeed(al.incidentFeed.memoryGen.Load())
		return
	}
	al.incidentFeed.memoryGen.Store(installMemoryFeed(memory))
}

// reportProviderAttempt observes one finished, dispatched attempt: its log
// line first (provider_attempt_log.go, written with or without a feed or a
// provider id), then the attempt feed. err is the attempt's error, already
// masked (runProviderAttempt). A cancelled attempt (Stop, shutdown) is not
// an observation and is not sent.
func (rt *agentLoopRunTurn) reportProviderAttempt(ctx context.Context, providerName, model string, err error) {
	if rt == nil || rt.al == nil {
		return
	}
	rt.logProviderAttempt(ctx, providerName, model, err)
	feed := rt.al.incidentFeed.attempts.Load()
	if feed == nil {
		return
	}
	a, ok := providerAttemptFor(err)
	if !ok {
		return
	}
	a.ProviderID = providerName
	if a.ProviderID == "" && rt.ts != nil && rt.ts.agent != nil {
		// An unpinned primary answers for the agent's configured provider.
		a.ProviderID = rt.ts.agent.PrimaryEffortProvider
	}
	if a.ProviderID == "" {
		return
	}
	if rt.ts != nil {
		a.ChatID = rt.ts.transcriptSessionID
	}
	(*feed)(a)
}

// providerAttemptFor builds the observation of one attempt from its masked
// error, without the provider and chat ids. ok is false for an attempt that
// is not observed (a cancellation).
func providerAttemptFor(err error) (notifications.ProviderAttempt, bool) {
	a := notifications.ProviderAttempt{At: time.Now()}
	if err == nil {
		a.OK = true
		return a, true
	}
	class, reason, observed := providers.ClassifyFailure(err)
	if !observed {
		return notifications.ProviderAttempt{}, false
	}
	a.Class, a.Reason = string(class), reason
	a.Code = string(TranslateTurnError(err).Code)
	pe := errorToProviderError(err)
	body := ""
	if pe != nil {
		a.Status, body = pe.Status, pe.Body
	}
	if body == "" {
		var se *common.StreamProviderError
		if errors.As(err, &se) && se != nil {
			body = se.Message
		}
	}
	if says, ok := extractProviderSays(body); ok {
		a.ProviderSays = says
	}
	return a, true
}

// The process-wide memory feed (D74).
var (
	memoryFeedMu   sync.Mutex
	memoryFeedFn   func(notifications.MemoryState)
	memoryFeedLast *notifications.MemoryState
	// memoryFeedGen counts installs, so a release removes only the feed its
	// own install put in place.
	memoryFeedGen uint64
)

// installMemoryFeed installs fn and returns its generation.
func installMemoryFeed(fn func(notifications.MemoryState)) uint64 {
	memoryFeedMu.Lock()
	defer memoryFeedMu.Unlock()
	memoryFeedGen++
	memoryFeedFn = fn
	memoryFeedLast = nil
	return memoryFeedGen
}

// releaseMemoryFeed removes the feed installed as gen, if it is still the
// installed one. gen 0 (never installed) removes nothing.
func releaseMemoryFeed(gen uint64) {
	if gen == 0 {
		return
	}
	memoryFeedMu.Lock()
	defer memoryFeedMu.Unlock()
	if memoryFeedGen != gen {
		return
	}
	memoryFeedGen++
	memoryFeedFn = nil
	memoryFeedLast = nil
}

// reportMemoryState sends a change of the measured memory state. A host that
// cannot measure memory never reports (D74: no memory kinds there).
// Admission calls this on every decision, so only a change is sent.
func reportMemoryState(high, measured, binding bool, limit int) {
	if !measured {
		return
	}
	state := notifications.MemoryState{High: high, ConcurrencyReduced: binding}
	if binding {
		state.Limit = limit
	}
	memoryFeedMu.Lock()
	defer memoryFeedMu.Unlock()
	if memoryFeedFn == nil || (memoryFeedLast != nil && *memoryFeedLast == state) {
		return
	}
	memoryFeedLast = &state
	// Sent under the lock so two changes never arrive inverted; the feed
	// only enqueues.
	memoryFeedFn(state)
}
