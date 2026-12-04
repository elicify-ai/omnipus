package agent

import (
	"errors"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// attemptProviderSaysMaxBytes caps provider_says in the per-attempt WARN
// (§14.2: masked, at most 500 bytes).
const attemptProviderSaysMaxBytes = 500

// observeProviderAttempt is the §14.2 per-attempt observation. It runs once
// for every dispatched provider request (runProviderAttempt sets callStarted
// just before the call). A failed attempt writes one WARN "provider attempt
// failed"; a successful one writes nothing. Cancellation (Stop, shutdown) is
// not observed.
func (rt *agentLoopRunTurn) observeProviderAttempt(providerID, model string, err error) {
	if rt == nil || err == nil {
		return
	}
	class, reason, ok := providers.ClassifyFailure(err)
	if !ok {
		return
	}
	seq := rt.attemptSeq.Add(1)
	fields := map[string]any{
		"failure_class": string(class),
		"reason":        reason,
		"provider":      providerID,
		"model":         model,
		"attempt_seq":   seq,
		"candidate":     rt.candidateIndex(providerID, model),
		"retry_round":   rt.nextRetryRound(providerID, model),
	}
	if host := providerHost(providerID); host != "" {
		fields["host"] = host
	}
	var pe *common.ProviderError
	if errors.As(err, &pe) {
		if pe.Status > 0 {
			fields["http_status"] = pe.Status
		}
		if pe.RequestID != "" {
			fields["request_id"] = pe.RequestID
		}
		if says, found := extractProviderSays(pe.Body); found {
			fields["provider_says"] = capUTF8(says, attemptProviderSaysMaxBytes)
		}
	}
	if ts := rt.ts; ts != nil {
		fields["session_id"] = ts.transcriptSessionID
		fields["turn_id"] = ts.turnID
	}
	logger.WarnCF("agent", "provider attempt failed", fields)
}

// candidateIndex is the attempt's index in the turn's fallback chain (0 for
// the primary, and for a call made without a chain).
func (rt *agentLoopRunTurn) candidateIndex(providerID, model string) int {
	for i, c := range rt.activeCandidates {
		if c.Model == model && (c.Provider == providerID || c.Provider == "") {
			return i
		}
	}
	return 0
}

// nextRetryRound returns how many failed attempts this provider/model pair
// already had in this turn (0 on its first failure), and counts this one.
func (rt *agentLoopRunTurn) nextRetryRound(providerID, model string) int64 {
	key := providerID + "\x00" + model
	v, _ := rt.candidateFailures.LoadOrStore(key, new(atomic.Int64))
	counter, ok := v.(*atomic.Int64)
	if !ok {
		return 0
	}
	return counter.Add(1) - 1
}
