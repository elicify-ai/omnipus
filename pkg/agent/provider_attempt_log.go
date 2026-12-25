// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// provider_attempt_log.go — the per-attempt WARN line and the recovery
// record line of a provider round (notifications spec §14.2, SC-008;
// FR-L2-2/FR-L2-4).
//
// Every dispatched attempt that fails writes exactly one WARN line
// "provider attempt failed". What happened next is the next line (another
// attempt, a fallback) or the ERROR "LLM call failed"; there is no `next`
// field. A successful attempt writes nothing. The line is written from
// reportProviderAttempt, which runs once per dispatched attempt, before the
// incident feed's own early returns.
//
// When this round's own answer follows at least one failed attempt
// (noteProviderRecovered), the turn records one resolved line in its own
// chat, at Verbose, with its own retry count and waiting time.

package agent

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// providerAttemptSaysMax bounds the provider's words on the WARN line.
const providerAttemptSaysMax = 500

// logProviderAttempt numbers one dispatched attempt and, when it failed,
// writes its WARN line. err is already masked.
func (rt *agentLoopRunTurn) logProviderAttempt(ctx context.Context, providerName, model string, err error) {
	seq := rt.providerAttemptSeq.Add(1)
	if err == nil {
		return
	}
	class, reason, observed := providers.ClassifyFailure(err)
	if !observed {
		return // a cancellation is not an attempt that failed
	}
	rt.providerFirstFailedAt.CompareAndSwap(0, time.Now().UnixNano())
	pos, _ := providers.AttemptPositionFrom(ctx)
	fields := map[string]any{
		"failure_class": string(class),
		"reason":        reason,
		"provider":      providerName,
		"model":         model,
		"attempt_seq":   seq,
		"candidate":     pos.Candidate,
		"retry_round":   pos.RetryRound,
	}
	if host := common.FailureHost(err); host != "" {
		fields["host"] = host
	}
	if pe := errorToProviderError(err); pe != nil {
		if class == providers.FailureClassAPI && pe.Status > 0 {
			fields["http_status"] = pe.Status
		}
		if pe.RequestID != "" {
			fields["request_id"] = pe.RequestID
		}
	}
	if says := boundedUTF8(attemptProviderSays(err), providerAttemptSaysMax); says != "" {
		fields["provider_says"] = says
	}
	if rt.ts != nil {
		fields["session_id"] = rt.ts.transcriptSessionID
		fields["turn_id"] = rt.ts.turnID
	}
	logger.WarnCF("agent", "provider attempt failed", fields)
}

// boundedUTF8 cuts s to at most limit bytes without splitting a character.
func boundedUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// recordProviderRecovery appends the round's one resolved record line to
// the turn's own chat (a helper's own chat for a helper turn; the main chat
// gets no copy) when its answer came after retries. The waiting time starts
// at this round's first observed failed attempt. Retries without an
// observed failure are an internal fault: no line and no invented time,
// but one WARN.
func (rt *agentLoopRunTurn) recordProviderRecovery(retries int) {
	if rt == nil || rt.ts == nil || retries <= 0 {
		return
	}
	first := rt.providerFirstFailedAt.Load()
	if first == 0 {
		logger.WarnCF("agent", "provider recovery line not recorded: retries without an observed failed attempt",
			map[string]any{
				"session_id": rt.ts.transcriptSessionID,
				"turn_id":    rt.ts.turnID,
				"retries":    retries,
			})
		return
	}
	seconds := int(time.Since(time.Unix(0, first)).Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	rt.publishSystemLine(NewSystemLine("resolved", "verbose",
		providerRecoveryText(rt.ts.lastProducedProvider, retries, seconds)))
}

// providerRecoveryText is the record line (notifications spec §11.4):
// "Connection to {provider} restored after {n} retries ({seconds} s)."
func providerRecoveryText(provider string, retries, seconds int) string {
	name := scrubSlotLabel(providers.DisplayName(provider))
	if name == "" {
		name = "the model provider"
	}
	unit := "retries"
	if retries == 1 {
		unit = "retry"
	}
	return fmt.Sprintf("Connection to %s restored after %d %s (%d s).", name, retries, unit, seconds)
}
