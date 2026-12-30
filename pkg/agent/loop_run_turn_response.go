// loop_run_turn_response.go: Call the provider with recovery and process its response

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/constants"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// agentLoopRunTurnResponseCallLLMWithRetries carries the shared state of callLLMWithRetries across its stages.
type agentLoopRunTurnResponseCallLLMWithRetries struct {
	rr                           *agentLoopRunTurnResponse
	maxRetries                   int
	compactionAttemptedOnTimeout bool
	tryPDFTextFallback           func() bool
	synthesizeImageRejection     func(pe *ProviderError, rejectionErr error) bool
	isTimeoutError               bool
	isContextError               bool
	ret0                         agentLoopRunTurnResponseFlow
}

// agentLoopRunTurnResponseCallLLMWithRetriesFlow reports how a block stage of agentLoopRunTurnResponseCallLLMWithRetries wants the conductor to proceed.
type agentLoopRunTurnResponseCallLLMWithRetriesFlow int

const (
	agentLoopRunTurnResponseCallLLMWithRetriesNext agentLoopRunTurnResponseCallLLMWithRetriesFlow = iota
	agentLoopRunTurnResponseCallLLMWithRetriesReturn
	agentLoopRunTurnResponseCallLLMWithRetriesContinue
	agentLoopRunTurnResponseCallLLMWithRetriesBreak
)

// callLLMWithRetries calls the LLM and applies bounded recovery for provider and media failures.
func (rr *agentLoopRunTurnResponse) callLLMWithRetries() agentLoopRunTurnResponseFlow {
	cr := &agentLoopRunTurnResponseCallLLMWithRetries{rr: rr}

	cr.rr.rq.ri.rf.callLLM = func(messagesForCall []providers.Message, toolDefsForCall []providers.ToolDefinition) (*providers.LLMResponse, error) {
		cr.rr.activityDescriptions = toolActivityDescriptions{}
		cr.rr.rq.secretCardDelivery.finalCandidate = false
		cr.rr.rq.ri.rf.callMessages = messagesForCall
		// Augment the final definitions (after filtering and BeforeLLM), then
		// use the same request's ownership set on its response. Retries start
		// from the unaugmented definitions, not from a prior wire copy.
		advertised, added := advertiseActivityDescriptions(toolDefsForCall)
		cr.rr.rq.ri.rf.providerToolDefs = advertised
		checkpointErr := cr.rr.rq.checkpointRequest(true)
		cr.rr.rq.ri.rf.providerToolDefs = toolDefsForCall
		if checkpointErr != nil {
			return nil, checkpointErr
		}
		// #1534: a new provider call starts with no pre-Stop text of its
		// own; a streamed attempt records what it shows (stop_turn_end.go).
		cr.rr.rq.ri.rf.rt.ts.setStopShown("", false)
		resp, err := cr.rr.rq.ri.rf.rt.callProviderOnce(cr.rr.rq.ri.rf.callMessages, advertised)
		if err == nil {
			cr.rr.activityDescriptions = stripActivityDescriptions(resp, added, cr.rr.rq.ri.cfg)
			// #1537 FR-006: the model answered after an announced retry
			// with no recovered note (fallback first call, outer retry).
			cr.rr.rq.ri.rf.rt.noteProviderAnswered()
			cr.rr.rq.recordSecretCardResponse(resp)
		}
		return resp, err
	}

	cr.rr.rq.ri.rf.response = nil
	cr.rr.rq.ri.rf.err = nil
	// Issue #1435: the image strip-retry is no longer one-shot per TURN.
	// The guard was hoisted to per-turn (ADR-051 RD2) when the strip was a
	// last-resort format fallback; the incident showed the flip side — the
	// oversized image comes back from history on the next iteration, the
	// guard is already spent, and every later iteration of the turn fails
	// identically. Reset the IMAGE-class guard at each LLM-call sequence
	// entry (one sequence per tool-loop iteration): within one sequence the
	// FR-019 invariant still holds (at most one image strip, no
	// strip→fail→strip loop), across iterations the retry is available
	// again. The PDF-class guard keeps its strict per-turn budget.
	cr.rr.rq.ri.rf.rt.ts.imageRetryDone.Store(false)
	cr.maxRetries = 2
	cr.compactionAttemptedOnTimeout = false

	// tryPDFTextFallback is the turn's one PDF recovery (issue #1968
	// FR-16/FR-17): it fires only when an attempt of the failed round sent a
	// native PDF and failed with its own qualifying error (a media, format or
	// size rejection, HTTP 413 or a context overflow), spends the turn's PDF
	// budget and retries once; every later request of the turn then shows the
	// PDFs as text. Returns true when the retry ran (response/err are updated
	// in place).
	cr.tryPDFTextFallback = func() bool {
		return cr.rr.rq.ri.rf.tryPDFTextFallback()
	}

	// synthesizeImageRejection restores the pre-classifier friendly path for
	// image-only capability/format rejections. Image-only failures are terminal:
	// stripping the image and retrying would silently answer a different prompt.
	// PDF or mixed-media requests continue through TryMediaDowngrade below.
	cr.synthesizeImageRejection = func(pe *ProviderError, rejectionErr error) bool {
		return cr.rr.rq.ri.rf.synthesizeImageRejection(pe, rejectionErr)
	}

agentLoopRunTurnResponseCallLLMWithRetriesLoop1:
	for retry := 0; retry <= cr.maxRetries; retry++ {
		switch cr.handleAttemptFailure(retry) {
		case agentLoopRunTurnResponseCallLLMWithRetriesReturn:
			return cr.ret0
		case agentLoopRunTurnResponseCallLLMWithRetriesContinue:
			continue agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		case agentLoopRunTurnResponseCallLLMWithRetriesBreak:
			break agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		}

		// Use ClassifyError to distinguish turn-level errors from provider errors.
		// Provider-transient errors (429, 5xx, auth) are handled by the FallbackChain;
		// break here and let the error propagate to the caller.
		//
		// C1: pass the provider name (not the model name) as the second argument.
		// The provider name comes from the first active candidate; fall back to the
		// agent's configured provider field when no candidates are resolved.

		switch cr.classifyFailure() {
		case agentLoopRunTurnResponseCallLLMWithRetriesBreak:
			break agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		}

		switch cr.retryTimeout(retry) {
		case agentLoopRunTurnResponseCallLLMWithRetriesReturn:
			return cr.ret0
		case agentLoopRunTurnResponseCallLLMWithRetriesContinue:
			continue agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		case agentLoopRunTurnResponseCallLLMWithRetriesBreak:
			break agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		}

		switch cr.retryContextOverflow(retry) {
		case agentLoopRunTurnResponseCallLLMWithRetriesContinue:
			continue agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		case agentLoopRunTurnResponseCallLLMWithRetriesBreak:
			break agentLoopRunTurnResponseCallLLMWithRetriesLoop1
		}

		break
	}
	return agentLoopRunTurnResponseNext
}

// handleAttemptFailure handles repair, media downgrade, and exhausted fallback errors for one attempt.
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) handleAttemptFailure(retry int) agentLoopRunTurnResponseCallLLMWithRetriesFlow {
	// Issue #1664 B3: the waiting notice of this call shows "attempt N of
	// max" — the loop makes at most maxRetries+1 calls.
	rt := cr.rr.rq.ri.rf.rt
	rt.providerAttempt, rt.providerMaxAttempts = retry+1, cr.maxRetries+1
	defer func() { rt.providerAttempt, rt.providerMaxAttempts = 0, 0 }()
	cr.rr.rq.ri.rf.response, cr.rr.rq.ri.rf.err = cr.rr.rq.ri.rf.callLLM(cr.rr.rq.ri.rf.callMessages, cr.rr.rq.ri.rf.providerToolDefs)
	if cr.rr.rq.ri.rf.err == nil {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	// Permanent route/model faults are not attachment failures. Refuse before
	// synthesis, strip-retry, or PDF fallback can overwrite the original error.
	// The FR-3 refusal (issue #1968) made no provider call: nothing to recover.
	var modelList *pdfModelListUnavailableError
	if permanentModelFailure(cr.rr.rq.ri.rf.err) || errors.As(cr.rr.rq.ri.rf.err, &modelList) {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	// ADR-087 D3/D9 (main call site): a tool call cut off at the
	// output-token limit gets one bounded repair before falling
	// through to ClassifyError/the media-downgrade/PDF paths below.
	if repaired, ok := cr.rr.rq.ri.rf.rt.al.evaluateTruncatedToolCallError(cr.rr.rq.ri.rf.rt.ts, cr.rr.rq.ri.rf.err, cr.rr.rq.ri.rf.callMessages, retry, cr.maxRetries, &cr.rr.rq.ri.toolCallTruncationRepairUsed, cr.rr.rq.ri.rf.rt.llmModel, cr.rr.rq.ri.rf.rt.iteration); ok {
		cr.rr.rq.ri.rf.callMessages = repaired
		return agentLoopRunTurnResponseCallLLMWithRetriesContinue
	}
	// Issue #1968 FR-16/FR-17: a native PDF that an attempt of this round
	// sent and the provider rejected gets the one text retry first. A failed
	// retry continues below with its own error (a context overflow on it
	// reaches compaction), never with the image synthesis.
	pdfRecoveryFired := cr.tryPDFTextFallback()
	if pdfRecoveryFired && cr.rr.rq.ri.rf.err == nil {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	// Preserve the friendly image-only synthesis before the generic media
	// downgrade path. PDF and mixed-media failures deliberately fall through.
	pe := errorToProviderError(cr.rr.rq.ri.rf.err)
	if !pdfRecoveryFired && cr.synthesizeImageRejection(pe, cr.rr.rq.ri.rf.err) {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	// Wave 1 (ADR-051 RD2): classifier-gated media downgrade-retry.
	// Replaces the prior inline substring "image input" strip path
	// (which only handled vision-capability errors and ran on every
	// retry iteration). The new helper:
	//   1. classifies pe via the shared classifier — only retries
	//      CodeMediaUnsupported (never content-policy/auth/unknown).
	//   2. hoists the per-turn guard onto ts.mediaRetryDone — the
	//      retry cannot fire twice in the same turn.
	//   3. handles both PDF and image media (PDF via
	//      downgradePDFMediaToText; image via stripRejectedImageMedia).
	if downgradeResult := TryMediaDowngrade(cr.rr.rq.ri.rf.rt.ts, cr.rr.rq.ri.rf.callMessages, pe); downgradeResult.Applied {
		// FR-017a (Slice E / Wave 1b): the helper's verdict decides
		// the recorded turn classifier code. The classifier-primary
		// path always reports CodeMediaUnsupported; the
		// outcome-based fallback may report a different code (the
		// original classifier was inconclusive). Read the helper's
		// verdict via the typed result (Wave 1 TD-M8 — the bool
		// return was overloaded and lost the trigger; this commit
		// adds DowngradeTrigger + MediaClass so the warn-log and
		// the FR-017a relabel are both data-derived from the
		// helper, not from a re-classification at the call site).
		// The message fallback is err.Error() (not ""): pe is never
		// actually nil on this path (errorToProviderError only
		// returns nil for a nil err, and this call site is inside
		// the `err != nil` retry branch), but classifyByProviderError
		// falls back to the message when pe is nil — passing the
		// real error text keeps this call correct if that
		// invariant is ever loosened, instead of being a latent
		// no-op that silently classifies "" today.
		helperCode := classifyByProviderError(pe, cr.rr.rq.ri.rf.err.Error())
		logger.WarnCF("agent",
			"provider rejected media input — retrying with downgraded media block",
			map[string]any{
				"agent_id":    cr.rr.rq.ri.rf.rt.ts.agent.ID,
				"model":       cr.rr.rq.ri.rf.rt.llmModel,
				"error":       cr.rr.rq.ri.rf.err.Error(),
				"code":        string(helperCode),
				"trigger":     string(downgradeResult.Trigger),
				"media_class": string(downgradeResult.MediaClass),
			})
		cr.rr.rq.ri.rf.response, cr.rr.rq.ri.rf.err = cr.rr.rq.ri.rf.callLLM(cr.rr.rq.ri.rf.callMessages, cr.rr.rq.ri.rf.providerToolDefs)
		if cr.rr.rq.ri.rf.err == nil {
			// FR-017a success edge (Slice E / Wave 1b): when the
			// outcome-based fallback fired (Trigger ==
			// TriggerOutcomeFallback) AND the retry succeeded,
			// the recorded turn classifier verdict MUST be
			// relabeled to CodeMediaUnsupported — the classifier
			// now LABELS the outcome (per the ADR §4
			// "classify the outcome" contract), not just the
			// trigger. The classifier-primary path's helperCode
			// is already CodeMediaUnsupported so no relabel is
			// needed for that branch.
			if downgradeResult.Trigger == TriggerOutcomeFallback {
				cr.rr.rq.ri.rf.rt.ts.setOutcomeRelabel(CodeMediaUnsupported)
			}
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// ADR-087 D3/D9 (media-downgrade retry call site): same
		// bounded repair as the main call site above.
		if repaired, ok := cr.rr.rq.ri.rf.rt.al.evaluateTruncatedToolCallError(cr.rr.rq.ri.rf.rt.ts, cr.rr.rq.ri.rf.err, cr.rr.rq.ri.rf.callMessages, retry, cr.maxRetries, &cr.rr.rq.ri.toolCallTruncationRepairUsed, cr.rr.rq.ri.rf.rt.llmModel, cr.rr.rq.ri.rf.rt.iteration); ok {
			cr.rr.rq.ri.rf.callMessages = repaired
			return agentLoopRunTurnResponseCallLLMWithRetriesContinue
		}
	}
	if cr.rr.rq.ri.rf.rt.ts.hardAbortRequested() && errors.Is(cr.rr.rq.ri.rf.err, context.Canceled) {
		cr.rr.rq.ri.turnStatus = TurnEndStatusAborted
		cr.rr.ret0, cr.rr.ret1 = cr.rr.rq.ri.rf.rt.al.abortTurn(cr.rr.rq.ri.rf.rt.ts, "llm_call", hardInterruptAbortReason)
		cr.ret0 = agentLoopRunTurnResponseReturn
		return agentLoopRunTurnResponseCallLLMWithRetriesReturn
	}

	// I3: if the FallbackChain already exhausted all candidates, don't retry
	// in the outer loop — the chain already tried everything. Break immediately
	// so the error surfaces to the caller without redundant delay.
	//
	// Exception: if every attempt was a transient mid-stream reset (http2
	// body closed, GOAWAY, connection reset, etc.) and no content was
	// streamed to the client yet, the chain can be retried whole — a fresh
	// connection will be attempted for each candidate. This is the primary
	// fix for "0 tokens" turns caused by HTTP/2 pooled-connection drops:
	// the FallbackChain marks candidates in cooldown and returns
	// FallbackExhaustedError even for a single-candidate config, bypassing
	// the normal ClassifyError → isTimeoutError retry path below.
	var exhaustedErr *providers.FallbackExhaustedError
	if errors.As(cr.rr.rq.ri.rf.err, &exhaustedErr) {
		// Issue #1280: the chain already ran the retry plan (1 call + 5
		// retries) on its last candidate. Retrying the exhaustion here would
		// multiply the calls and the wait past the founder's ~1.5 min;
		// surface the real cause now.
		if exhaustedRanRetryPlan(exhaustedErr) {
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// F1 interaction (§7.4): the chain's in-place retry is rate-limit-only
		// (C-8), so a single-candidate chain concludes ANY timeout-class
		// failure — a real deadline, a GOAWAY, an http2 body-closed drop — as
		// FallbackExhaustedError after one marked attempt. On release/v0.1.1
		// this error reached classifyFailure as the RAW transport error and
		// the loop's inline timeout recovery owned it (FR-019 recall-span
		// eviction, the retry event, the BoundaryRetryNotice audience
		// decision, and the timed_out turn classification). Unwrap to the
		// underlying transport error and let that machinery run exactly as it
		// would have without the chain. Multi-candidate chains keep the
		// exhaustion semantics below — the chain DID try every candidate.
		if len(cr.rr.rq.ri.rf.rt.activeCandidates) == 1 {
			var lastTimeoutErr error
			allTimeout := len(exhaustedErr.Attempts) > 0
			for _, a := range exhaustedErr.Attempts {
				if a.Skipped {
					// A cooldown/D14 skip is not a transport timeout; the
					// exhaustion conclusion did not rest on a real attempt.
					allTimeout = false
					break
				}
				fe := providers.ClassifyError(a.Error, a.Provider, a.Model)
				if fe == nil || fe.Reason != providers.FailoverTimeout {
					allTimeout = false
					break
				}
				lastTimeoutErr = a.Error
			}
			if allTimeout && lastTimeoutErr != nil {
				cr.rr.rq.ri.rf.err = lastTimeoutErr
				return agentLoopRunTurnResponseCallLLMWithRetriesNext
			}
		}
		// Check whether every failed attempt was a transient stream reset.
		// Skipped-cooldown entries (Skipped==true) are not counted as
		// streaming failures; we only need all *attempted* calls to have
		// been transient drops.
		allTransient := len(exhaustedErr.Attempts) > 0
		for _, a := range exhaustedErr.Attempts {
			if a.Skipped {
				continue // cooldown skip — not a new attempt, ignore
			}
			if !isTransientStreamError(a.Error) {
				allTransient = false
				break
			}
		}
		if allTransient && retry < cr.maxRetries {
			if cr.rr.rq.ri.rf.rt.ts.hardAbortRequested() {
				return agentLoopRunTurnResponseCallLLMWithRetriesBreak
			}
			// Issue #1664 B7: same Stop rule as the timeout retry below.
			if cr.rr.rq.ri.rf.rt.ts.cancelRequestedBeforeRetry() {
				cr.rr.rq.ri.rf.err = context.Canceled
				return agentLoopRunTurnResponseCallLLMWithRetriesBreak
			}
			// Apply the same "don't retry if partial content was already
			// streamed" guard as the isTimeoutError path to avoid duplicating
			// text in an in-progress SPA bubble.
			if sc, ok := cr.rr.rq.ri.rf.rt.ts.lastStreamer.(interface{ StreamedContentLen() int }); ok && sc.StreamedContentLen() > 0 {
				logger.WarnCF("agent", "Transient stream reset (fallback exhausted) after partial stream; not retrying to avoid duplicated text", map[string]any{
					"agent_id":  cr.rr.rq.ri.rf.rt.ts.agent.ID,
					"iteration": cr.rr.rq.ri.rf.rt.iteration,
					"streamed":  sc.StreamedContentLen(),
					"error":     cr.rr.rq.ri.rf.err.Error(),
				})
				return agentLoopRunTurnResponseCallLLMWithRetriesBreak
			}
			// Backoff: 500ms × 2^retry, capped at 4s (shorter than the
			// timeout-retry backoff — streaming resets are transient and
			// resolve quickly on a fresh connection).
			backoff := 500 * time.Millisecond * (1 << uint(retry))
			if backoff > 4*time.Second {
				backoff = 4 * time.Second
			}
			logger.WarnCF("agent", "Transient streaming reset (fallback exhausted) — retrying LLM call", map[string]any{
				"agent_id": cr.rr.rq.ri.rf.rt.ts.agent.ID,
				"model":    cr.rr.rq.ri.rf.rt.llmModel,
				"retry":    retry,
				"backoff":  backoff.String(),
				"error":    cr.rr.rq.ri.rf.err.Error(),
			})
			cr.rr.rq.ri.rf.rt.al.emitEvent(
				EventKindLLMRetry,
				cr.rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.llm.retry"),
				LLMRetryPayload{
					Attempt:    retry + 1,
					MaxRetries: cr.maxRetries,
					Reason:     "streaming_reset",
					Error:      cr.rr.rq.ri.rf.err.Error(),
					Backoff:    backoff,
				},
			)
			if sleepErr := cr.rr.rq.ri.rf.rt.ts.waitRetryBackoff(cr.rr.rq.ri.rf.rt.turnCtx, backoff); sleepErr != nil {
				if cr.rr.rq.ri.rf.rt.ts.hardAbortRequested() {
					cr.rr.rq.ri.turnStatus = TurnEndStatusAborted
					cr.rr.ret0, cr.rr.ret1 = cr.rr.rq.ri.rf.rt.al.abortTurn(cr.rr.rq.ri.rf.rt.ts, "llm_retry_backoff", hardInterruptAbortReason)
					cr.ret0 = agentLoopRunTurnResponseReturn
					return agentLoopRunTurnResponseCallLLMWithRetriesReturn
				}
				cr.rr.rq.ri.rf.err = sleepErr
				return agentLoopRunTurnResponseCallLLMWithRetriesBreak
			}
			return agentLoopRunTurnResponseCallLLMWithRetriesContinue
		}
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	return agentLoopRunTurnResponseCallLLMWithRetriesNext
}

// classifyFailure classifies the provider failure for retry handling.
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) classifyFailure() agentLoopRunTurnResponseCallLLMWithRetriesFlow {
	activeProviderName := ""
	if len(cr.rr.rq.ri.rf.rt.activeCandidates) > 0 {
		activeProviderName = cr.rr.rq.ri.rf.rt.activeCandidates[0].Provider
	}
	failErr := providers.ClassifyError(cr.rr.rq.ri.rf.err, activeProviderName, cr.rr.rq.ri.rf.rt.llmModel)
	if permanentModelFailure(cr.rr.rq.ri.rf.err) {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}

	cr.isTimeoutError = false
	cr.isContextError = false
	if failErr != nil {
		cr.isTimeoutError = failErr.Reason == providers.FailoverTimeout
		cr.isContextError = failErr.Reason == providers.FailoverContextOverflow
		// Retriable provider errors (rate limit, auth, overloaded) are handled
		// by the FallbackChain. Don't retry inline — break so the error surfaces.
		if failErr.IsRetriable() && !cr.isTimeoutError {
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// Non-retriable, non-timeout, non-context errors: break immediately.
		// (A native PDF rejection already had its one text retry in
		// handleAttemptFailure, attributed per attempt — issue #1968 FR-16.)
		if !cr.isTimeoutError && !cr.isContextError {
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
	} else {
		// ClassifyError returned nil: the error is not recognizable as a
		// provider-level condition. Before giving up, check whether it is a
		// transient mid-stream reset (e.g. a GOAWAY frame or a network drop
		// that is wrapped by layers ClassifyError does not unwrap). If so,
		// treat it as a timeout-equivalent so the isTimeoutError retry path
		// below fires, rather than breaking immediately with 0 tokens.
		if isTransientStreamError(cr.rr.rq.ri.rf.err) {
			cr.isTimeoutError = true
		} else {
			// Genuinely unknown error. Don't retry.
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
	}
	return agentLoopRunTurnResponseCallLLMWithRetriesNext
}

// retryTimeout performs bounded timeout recovery and backoff.
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) retryTimeout(retry int) agentLoopRunTurnResponseCallLLMWithRetriesFlow {
	if cr.isTimeoutError && retry < cr.maxRetries {
		// FIX 2: re-check hard-abort FIRST. A user cancel mid-stream can
		// surface as a transport-drop string (classified FailoverTimeout)
		// rather than context.Canceled. Without this guard the branch would
		// emit a spurious "Retrying…" message + stray LLMRetry/TurnTimeout
		// events before the canceled turnCtx collapses the backoff. Breaking
		// here lets the canceled turn finalize quietly.
		if cr.rr.rq.ri.rf.rt.ts.hardAbortRequested() {
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// Issue #1664 B7: a Stop that already reached the turn ends it
		// canceled — no retry frame, no further provider call.
		if cr.rr.rq.ri.rf.rt.ts.cancelRequestedBeforeRetry() {
			cr.rr.rq.ri.rf.err = context.Canceled
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// FIX 1: only inline-retry a transport-drop when NO partial content
		// was already streamed to the client for this attempt. If tokens were
		// already streamed, the dropped attempt sent no `done` frame, so the
		// SPA's bubble stays in "streaming" state; re-streaming the full
		// response on retry would concatenate attempt-2 onto attempt-1 and
		// visibly duplicate text. In that case break instead — the turn
		// surfaces the error normally and the SPA finalizes the bubble as
		// interrupted. When there is no active streamer (non-streaming /
		// Chat path) or it streamed nothing yet (drop before the first
		// token — the common, safe case), retry as before.
		if sc, ok := cr.rr.rq.ri.rf.rt.ts.lastStreamer.(interface{ StreamedContentLen() int }); ok && sc.StreamedContentLen() > 0 {
			logger.WarnCF("agent", "Transport drop after partial stream; not inline-retrying to avoid duplicated text", map[string]any{
				"agent_id":  cr.rr.rq.ri.rf.rt.ts.agent.ID,
				"iteration": cr.rr.rq.ri.rf.rt.iteration,
				"streamed":  sc.StreamedContentLen(),
				"error":     cr.rr.rq.ri.rf.err.Error(),
			})
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		// I1: emit EventKindTurnTimeout when a timeout error is detected.
		cr.rr.rq.ri.rf.rt.al.emitEvent(
			EventKindTurnTimeout,
			cr.rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.timeout"),
			TurnTimeoutPayload{
				Compacted: cr.compactionAttemptedOnTimeout,
				Retried:   retry > 0,
			},
		)
		// Timeout recovery: compact context if it's heavily loaded, then retry once.
		//
		// FR-028 / B-38: the check reads the one budget B — the retired
		// summarize_token_percent no longer scales the window here. What
		// it measures is the request the RETRY would assemble: the
		// messages of the failed call plus any recall span that became
		// active during it (the retry re-assembles from the session, so
		// an active span is part of the next request even though it was
		// not part of callMessages). windowTrim counts that span the
		// same way (FR-019 drop-span-first).
		if !cr.compactionAttemptedOnTimeout && !cr.rr.rq.ri.rf.rt.ts.opts.NoHistory && !cr.rr.rq.ri.rf.rt.ts.agent.budgetChecksExempt() {
			// The sent surface, not the whole registry — same helper
			// windowTrim measures with (FR-028; see the pre-turn site).
			toolDefsTokens := cr.rr.rq.ri.rf.rt.al.sentToolSurfaceTokens(cr.rr.rq.ri.rf.rt.ts.agent, cr.rr.rq.ri.rf.rt.ts.opts.TranscriptSessionID, cr.rr.rq.ri.rf.rt.ts.sessionKey)
			retryMessages := cr.rr.rq.ri.rf.callMessages
			if span := cr.rr.rq.ri.rf.rt.al.activeRecallSpan(cr.rr.rq.ri.rf.rt.ts.sessionKey); span != nil {
				retryMessages = append(append([]providers.Message(nil), cr.rr.rq.ri.rf.callMessages...), span.Messages()...)
			}
			if isOverContextBudgetTokens(agentContextBudget(cr.rr.rq.ri.rf.rt.ts.agent), retryMessages, toolDefsTokens) {
				cr.compactionAttemptedOnTimeout = true
				// windowTrim has three possible outcomes here:
				//  1. ok=true — a real eviction occurred, either window Turns were
				//     dropped or dropping the active recall span alone (FR-019)
				//     brought the window back under budget — rebuild messages and
				//     retry (this branch).
				//  2. ok=false, NothingToTrim=true — nothing was eligible to evict
				//     (e.g. a fresh turn with no compressible history) — not a
				//     failure; fall through to backoff+retry unchanged.
				//  3. ok=false, NothingToTrim=false — TruncateHistory was attempted
				//     but the window genuinely did not shrink — abandon the retry.
				compression, ok := cr.rr.rq.ri.rf.rt.al.windowTrim(cr.rr.rq.ri.rf.rt.ts.agent, cr.rr.rq.ri.rf.rt.ts.opts.TranscriptSessionID, cr.rr.rq.ri.rf.rt.ts.sessionKey)
				if compression.Err != nil {
					cr.rr.rq.ri.rf.err = compression.Err
					return agentLoopRunTurnResponseCallLLMWithRetriesBreak
				}
				if ok {
					cr.rr.rq.ri.rf.rt.al.emitEvent(
						EventKindContextCompress,
						cr.rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.context.compress"),
						ContextCompressPayload{
							Reason:            ContextCompressReasonRetry,
							DroppedMessages:   compression.DroppedMessages,
							RemainingMessages: compression.RemainingMessages,
						},
					)
					// I1: emit EventKindCompactionRetry when compaction is triggered
					// during timeout recovery (separate from the general compress event).
					cr.rr.rq.ri.rf.rt.al.emitEvent(
						EventKindCompactionRetry,
						cr.rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.compaction_retry"),
						CompactionRetryPayload{
							DroppedMessages:   compression.DroppedMessages,
							RemainingMessages: compression.RemainingMessages,
						},
					)
					// Site-3: post-timeout-trim assembly.
					newHistory := cr.rr.rq.ri.rf.rt.ts.agent.Sessions.GetHistory(cr.rr.rq.ri.rf.rt.ts.sessionKey)
					cr.rr.rq.ri.messages = cr.rr.rq.ri.rf.rt.al.assembleMessages(cr.rr.rq.ri.rf.rt.turnCtx, cr.rr.rq.ri.rf.rt.ts, newHistory, "", nil, activeSkillNames(cr.rr.rq.ri.rf.rt.ts.agent, cr.rr.rq.ri.rf.rt.ts.opts))
					// Resolve media references exactly like the initial and
					// proactive-trim assembly sites: the rebuilt window holds the
					// user's media:// references, and an unresolved chat PDF
					// would reach the model as nothing at all (issue #1968,
					// silent-failure finding SF-3). After the turn's PDF
					// recovery is spent the presenter shows the resolved PDF
					// as text, so the rebuilt request keeps that presentation.
					retryProvider, retryModel := cr.rr.rq.ri.rf.rt.ts.agent.primaryModelPair()
					cr.rr.rq.ri.messages = resolveMediaRefsForTurn(
						cr.rr.rq.ri.messages, cr.rr.rq.ri.turnMediaStore, cr.rr.rq.ri.maxMediaSize, retryProvider, retryModel,
						&offloadSink{workDir: cr.rr.rq.ri.wsDir}, cr.rr.rq.ri.turnCatalog, cr.rr.rq.ri.turnRefcounter,
						cr.rr.rq.ri.rf.rt.ts.opts.WorkspaceID, cr.rr.rq.ri.rf.rt.turnChatPDFs(), cr.rr.rq.ri.rf.rt.turnAttachedFilePath(),
					)
					cr.rr.continuationChain = nil
					if cr.rr.rq.ri.rf.rt.ts.continuationUnresolved() {
						// ADR-087 D6.7: a history rebuild loses the D6
						// continuation chain (it was never persisted
						// to session history) — re-append it exactly
						// once so the model still sees what it has
						// already written.
						cr.rr.continuationChain = continuationChainMessages(cr.rr.rq.ri.rf.rt.ts.continuationAccumulated())
						cr.rr.rq.ri.messages = append(cr.rr.rq.ri.messages, cr.rr.continuationChain...)
					}
					cr.rr.rq.ri.rf.callMessages = cr.rr.rq.keepSecretCardNoteOnRetry(cr.rr.rq.ri.messages)
					if cr.rr.rq.ri.gracefulTerminal {
						cr.rr.rq.ri.rf.callMessages = append(append([]providers.Message(nil), cr.rr.rq.ri.messages...), cr.rr.rq.ri.rf.rt.ts.interruptHintMessage())
					}
				} else if compression.NothingToTrim {
					// Nothing eligible to evict (e.g. a fresh turn with a
					// single-message window, no compressible history yet).
					// This is not a compaction failure — the error that got us
					// here was a transient network/streaming reset (isTimeoutError),
					// not a genuine context-overflow rejection from the provider.
					// Abandoning the whole retry here would defeat the timeout-
					// retry path for any turn that happens to sit near the
					// context-budget edge with little/no history. Fall through to
					// the backoff-and-retry below with the existing messages
					// unchanged — the retried call may simply succeed.
					logger.DebugCF("agent", "Window trim skipped during timeout recovery: nothing eligible to evict; proceeding with retry",
						map[string]any{"agent_id": cr.rr.rq.ri.rf.rt.ts.agent.ID, "iteration": cr.rr.rq.ri.rf.rt.iteration})
				} else {
					// Trim was attempted against real compressible history and
					// genuinely failed (e.g. TruncateHistory could not shrink the
					// window). Unlike the isContextError path below, though, the
					// error that got us HERE is a transient transport drop
					// (streaming reset / GOAWAY), and the trim was triggered only
					// by the isOverContextBudget check above — a conservative
					// proactive heuristic (75% of the window), NOT a hard provider
					// context-overflow rejection. So the window is not necessarily
					// over the real limit, and canceling the retry would abandon a
					// call that often just succeeds on a second try (UAT: an 11th
					// tool call tipped the 75% heuristic mid-task and a break here
					// truncated a task that completed fine on retry). Fall through
					// to the backoff-and-retry below rather than returning partial.
					logger.WarnCF("agent", "Window trim failed during timeout recovery; proceeding to retry without compaction",
						map[string]any{"agent_id": cr.rr.rq.ri.rf.rt.ts.agent.ID, "iteration": cr.rr.rq.ri.rf.rt.iteration})
				}
			}
		}

		// Exponential backoff with full jitter (base 2s, max 30s).
		base := 2 * time.Second
		calculated := base * (1 << uint(retry)) // 2^retry * base
		if calculated > 30*time.Second {
			calculated = 30 * time.Second
		}
		jitter := time.Duration(rand.Int64N(int64(calculated) + 1))
		// M3: enforce a minimum backoff floor of 500ms so jitter can never produce
		// a zero or near-zero delay (rand.Int64N(1) == 0 when calculated == 0).
		backoff := jitter
		if backoff < 500*time.Millisecond {
			backoff = 500 * time.Millisecond
		}
		// Issue #1664 R3-8: a Stop can land after the checks above (during
		// the turn-timeout event or the window trim). Re-check right before
		// announcing the retry so no retry frame follows a Stop.
		if cr.rr.rq.ri.rf.rt.ts.cancelRequestedBeforeRetry() {
			cr.rr.rq.ri.rf.err = context.Canceled
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		cr.emitTimeoutRetry(retry, backoff)
		// ADR-091 boundary 5 (FR-B-001): a steered
		// session's retry notice is never the user's audience.
		// audienceFor also calls steer.BoundaryObserver.Observe before this
		// decision is acted on (FR-B-014).
		if retry == 0 {
			cr.rr.rq.ri.rf.rt.publishRetryNotice()
		}
		logger.WarnCF("agent", "Timeout error, retrying after backoff", map[string]any{
			"error":   cr.rr.rq.ri.rf.err.Error(),
			"retry":   retry,
			"backoff": backoff.String(),
		})
		// Issue #1664 B7: a Stop during the announced backoff wakes the wait
		// (context.Canceled) and the turn ends canceled below, before any
		// further provider call or retry frame.
		if sleepErr := cr.rr.rq.ri.rf.rt.ts.waitRetryBackoff(cr.rr.rq.ri.rf.rt.turnCtx, backoff); sleepErr != nil {
			if cr.rr.rq.ri.rf.rt.ts.hardAbortRequested() {
				cr.rr.rq.ri.turnStatus = TurnEndStatusAborted
				cr.rr.ret0, cr.rr.ret1 = cr.rr.rq.ri.rf.rt.al.abortTurn(cr.rr.rq.ri.rf.rt.ts, "llm_timeout_backoff", hardInterruptAbortReason)
				cr.ret0 = agentLoopRunTurnResponseReturn
				return agentLoopRunTurnResponseCallLLMWithRetriesReturn
			}
			cr.rr.rq.ri.rf.err = sleepErr
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		return agentLoopRunTurnResponseCallLLMWithRetriesContinue
	}
	return agentLoopRunTurnResponseCallLLMWithRetriesNext
}

// retryContextOverflow forces deterministic relief against the exact rejected
// request, even when estimates fit. No progress means no unchanged resend.
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) retryContextOverflow(retry int) agentLoopRunTurnResponseCallLLMWithRetriesFlow {
	rq := cr.rr.rq
	rt := rq.ri.rf.rt
	if !cr.isContextError {
		return agentLoopRunTurnResponseCallLLMWithRetriesNext
	}
	if retry >= cr.maxRetries || rt.ts.opts.NoHistory {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	before := rq.ri.rf.callMessages
	candidate, progress, reliefErr := rt.al.checkpointWindow(rt.turnCtx, rt.ts, before, rq.ri.rf.providerToolDefs, true)
	if reliefErr != nil {
		rq.ri.rf.err = errors.Join(rq.ri.rf.err, reliefErr)
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	if !progress {
		return agentLoopRunTurnResponseCallLLMWithRetriesBreak
	}
	rq.ri.messages = retainLiveWindow(rq.ri.messages, candidate)
	rq.ri.rf.callMessages = candidate
	retryPayload := LLMRetryPayload{
		Attempt: retry + 1, MaxRetries: cr.maxRetries,
		Reason: "context_limit", Error: rq.ri.rf.err.Error(),
	}
	overflowAudience := rt.al.audienceFor(rt.turnCtx, steer.BoundaryRetryNotice, rt.ts.transcriptSessionID)
	if retry == 0 && !constants.IsInternalChannel(rt.ts.channel) && overflowAudience == steer.AudienceUser {
		frame, noticeErr := rt.ts.recordContextWindowNotice(generated.ContextWindowNotice{
			Kind:    generated.ContextWindowNoticeKindProviderRetry,
			Message: "Context window exceeded. Compressing history and retrying...",
		})
		if noticeErr != nil && !errors.Is(noticeErr, ErrContextWindowNoticeDisabled) {
			rq.ri.rf.err = errors.Join(rq.ri.rf.err, noticeErr)
			return agentLoopRunTurnResponseCallLLMWithRetriesBreak
		}
		retryPayload.ContextWindowNotice = frame
	}
	rt.al.emitEvent(EventKindLLMRetry, rt.ts.eventMeta("runTurn", "turn.llm.retry"), retryPayload)
	rt.al.emitEvent(EventKindContextCompress, rt.ts.eventMeta("runTurn", "turn.context.compress"), ContextCompressPayload{
		Reason:            ContextCompressReasonRetry,
		DroppedMessages:   max(0, len(stripContextReliefNotice(before))-len(stripContextReliefNotice(candidate))),
		RemainingMessages: len(stripContextReliefNotice(candidate)),
	})
	return agentLoopRunTurnResponseCallLLMWithRetriesContinue
}

// handleProviderResponse handles terminal provider errors and records a successful provider response.
func (rr *agentLoopRunTurnResponse) handleProviderResponse() agentLoopRunTurnResponseFlow {
	if rr.rq.ri.rf.err != nil {
		// C2: check for context cancellation/timeout before reporting a generic
		// "LLM call failed" error — these are user/system actions, not LLM failures.
		// ADR-066 D7: typed, never silent — see typedTurnExit.
		if rr.rq.ri.rf.rt.ts.endsAsTypedExit(rr.rq.ri.rf.err) {
			var res turnResult
			var exitErr error
			res, rr.rq.ri.turnStatus, exitErr = rr.rq.ri.rf.rt.al.typedTurnExit(rr.rq.ri.rf.rt.ts, rr.rq.ri.rf.rt.iteration, rr.rq.ri.rf.rt.llmModel, rr.rq.ri.rf.err)
			rr.ret0 = res
			rr.ret1 = exitErr
			return agentLoopRunTurnResponseReturn
		}
	}
	if rr.rq.ri.rf.err != nil {
		rr.rq.ri.turnStatus = TurnEndStatusError
		// Wave 1 (error-provenance hardening, ADR-051 §RD5 CRIT-001):
		// never emit raw err.Error() to the assistant-facing bus /
		// transcript. Build a *ProviderError from the wrapped chain
		// (best-effort — falls back to substring matching on err.Error()
		// when no FailoverError is in the chain) for the live
		// ErrorPayload, and classify via TranslateTurnError (ADR-087
		// D5): it recognizes a *common.ToolArgumentsError in err's chain
		// (CodeToolCallTruncated vs CodeToolArgs, per whether the
		// refusal carries real truncation evidence) before falling back
		// to the exact same errorToProviderError + TranslateLLMError
		// path this used to call directly — so a 401/413 buried in err
		// still classifies correctly (Codex C6).
		pe := finalProviderError(rr.rq.ri.rf.err)
		llm := rr.rq.ri.rf.rt.ts.translateFinalFailure(rr.rq.ri.rf.err)

		rr.rq.ri.rf.rt.al.emitEvent(
			EventKindError,
			rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.error"),
			ErrorPayload{
				Stage: "llm", ChatID: rr.rq.ri.rf.rt.ts.opts.ChatID,
				Code:          string(llm.Code),
				Message:       llm.Message,
				Detail:        llm.Detail,
				ProviderSays:  llm.ProviderSays,
				Retryable:     &llm.Retryable,
				ProviderError: pe,
				SessionID:     string(rr.rq.ri.rf.rt.ts.routingSessionID),
			},
		)
		// FR-002: persist the translated provider error to the transcript
		// through the provider stage — the trusted set entry {"provider",
		// "error"} preserves the ASSEMBLED §6 sentence verbatim
		// (MAJ-001/C-13) and persistErrorTranscript flags the entry
		// (MAJ-104/C-14). pe threaded through so the classifier sees
		// status/body, not the stringified err.
		rr.rq.ri.rf.rt.ts.appendFinalFailureError(llm)
		logger.ErrorCF("agent", "LLM call failed",
			map[string]any{
				"agent_id":  rr.rq.ri.rf.rt.ts.agent.ID,
				"iteration": rr.rq.ri.rf.rt.iteration,
				"model":     rr.rq.ri.rf.rt.llmModel,
				"error":     rr.rq.ri.rf.err.Error(),
				"code":      string(llm.Code),
				// §14.2: the final failure names its class too.
				"failure_class": llm.FailureClass,
			})
		// ADR-087 D6.8: exhausted retries make no further provider call —
		// runTurn's deferred preserveTruncatedAccumulator keeps a D6
		// continuation left unresolved by a prior round.
		rr.ret0 = turnResult{}
		rr.ret1 = fmt.Errorf("LLM call failed after retries: %w", rr.rq.ri.rf.err)
		return agentLoopRunTurnResponseReturn
	}

	if rr.rq.ri.rf.rt.al.hooks != nil {
		llmResp, decision := rr.rq.ri.rf.rt.al.hooks.AfterLLM(rr.rq.ri.rf.rt.turnCtx, &LLMHookResponse{
			Meta:     rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.llm.response"),
			Model:    rr.rq.ri.rf.rt.llmModel,
			Response: rr.rq.ri.rf.response,
			Channel:  rr.rq.ri.rf.rt.ts.channel,
			ChatID:   rr.rq.ri.rf.rt.ts.chatID,
		})
		switch decision.normalizedAction() {
		case HookActionContinue, HookActionModify:
			if llmResp != nil && llmResp.Response != nil {
				// Attribute labels against the original calls before adopting
				// the hook's response for history and dispatch.
				rr.activityDescriptions = rr.activityDescriptions.afterHook(rr.rq.ri.rf.response, llmResp.Response)
				rr.rq.ri.rf.response = llmResp.Response
			}
		case HookActionAbortTurn:
			rr.rq.ri.turnStatus = TurnEndStatusError
			rr.ret0 = turnResult{}
			rr.ret1 = rr.rq.ri.rf.rt.al.hookAbortError(rr.rq.ri.rf.rt.ts, "after_llm", decision)
			return agentLoopRunTurnResponseReturn
		case HookActionHardAbort:
			_ = rr.rq.ri.rf.rt.ts.requestHardAbort()
			rr.rq.ri.turnStatus = TurnEndStatusAborted
			rr.ret0, rr.ret1 = rr.rq.ri.rf.rt.al.abortTurn(rr.rq.ri.rf.rt.ts, "after_llm", decision.Reason)
			return agentLoopRunTurnResponseReturn
		}
	}

	// ── Orphan tool-call markup: the single strip choke point ──
	//
	// Some models emit tool calls as XML-ish markup in the completion
	// TEXT and rely on the hosting provider to parse it back into
	// `tool_calls`. When that upstream parse does not complete, the
	// unconsumed remainder is flushed into the text instead — see
	// providers.DetectOrphanToolCallMarkup for the full dialect and the
	// live evidence. Two things must happen, and they are separate:
	//
	//  1. The residue must never be shown to a user as the assistant's
	//     own words. That is THIS strip, applied once here so every
	//     downstream consumer (citations, the transcript writers, the
	//     assistant history message, the terminal answer) sees text that
	//     has already been cleaned. The live-stream surface is filtered
	//     independently at the ChatStream callback above, because the
	//     gateway streamer persists what it accumulated, not this value.
	//
	//  2. A round that produced NO tool calls has to be repaired or
	//     reported — handled in the no-tool-calls branch below. Silence
	//     is the defect there, not the malformation.
	//
	// ReasoningContent is stripped too, so no downstream consumer of the
	// private reasoning carrier sees the residue either.
	rr.orphanMarkup, rr.hasOrphanMarkup = stripOrphanToolCallMarkup(rr.rq.ri.rf.response)
	if rr.hasOrphanMarkup {
		logger.WarnCF("agent", "LLM emitted unparseable tool-call markup as text; markup suppressed",
			map[string]any{
				"agent_id":      rr.rq.ri.rf.rt.ts.agent.ID,
				"iteration":     rr.rq.ri.rf.rt.iteration,
				"model":         rr.rq.ri.rf.rt.llmModel,
				"marker":        rr.orphanMarkup.Marker,
				"markup_chars":  len(rr.orphanMarkup.Markup),
				"prose_chars":   len(rr.orphanMarkup.Prose),
				"tool_calls":    len(rr.rq.ri.rf.response.ToolCalls),
				"finish_reason": rr.rq.ri.rf.response.FinishReason,
			})
	}

	// Reasoning text is never published or logged (effort-levels spec FR-016,
	// FR-017): the debug line below carries only its length.
	reasoningContent := rr.rq.ri.rf.response.Reasoning
	if reasoningContent == "" {
		reasoningContent = rr.rq.ri.rf.response.ReasoningContent
	}
	rr.rq.ri.rf.rt.al.emitEvent(
		EventKindLLMResponse,
		rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.llm.response"),
		LLMResponsePayload{
			ContentLen:   len(rr.rq.ri.rf.response.Content),
			ToolCalls:    len(rr.rq.ri.rf.response.ToolCalls),
			HasReasoning: rr.rq.ri.rf.response.Reasoning != "" || rr.rq.ri.rf.response.ReasoningContent != "",
		},
	)

	llmResponseFields := map[string]any{
		"agent_id":        rr.rq.ri.rf.rt.ts.agent.ID,
		"iteration":       rr.rq.ri.rf.rt.iteration,
		"content_chars":   len(rr.rq.ri.rf.response.Content),
		"tool_calls":      len(rr.rq.ri.rf.response.ToolCalls),
		"reasoning_chars": len([]rune(reasoningContent)),
		"channel":         rr.rq.ri.rf.rt.ts.channel,
	}
	if rr.rq.ri.rf.response.Usage != nil {
		llmResponseFields["prompt_tokens"] = rr.rq.ri.rf.response.Usage.PromptTokens
		llmResponseFields["completion_tokens"] = rr.rq.ri.rf.response.Usage.CompletionTokens
		llmResponseFields["total_tokens"] = rr.rq.ri.rf.response.Usage.TotalTokens
	}
	logger.DebugCF("agent", "LLM response", llmResponseFields)
	return agentLoopRunTurnResponseNext
}

// recordToolCalls normalizes and records tool calls before execution begins.
func (rr *agentLoopRunTurnResponse) recordToolCalls() error {
	// #1178 (amendment §4.2): a failed continuation flush is a failed turn —
	// no new tool round is admitted and the following tool-call message is
	// never installed. The wrap, markTurnFailed, notice event and classified
	// transcript error happen here (the direct caller gets the truthful
	// error); dispatchToolCalls recognizes this handled failure and ends the
	// turn without re-reporting it.
	if flushErr := rr.rq.ri.rf.rt.al.flushContinuationAccumulator(rr.rq.ri.rf.rt.ts, &rr.continuationChain); flushErr != nil {
		notSaved := &messageNotSavedError{role: "assistant", cause: flushErr}
		rr.rq.ri.rf.rt.al.reportSessionSaveFailure(rr.rq.ri.rf.rt.ts, notSaved)
		return notSaved
	}
	if isTruncatedFinishReason(rr.rq.ri.rf.response.FinishReason) {
		rr.rq.ri.rf.rt.ts.markContinuationPending()
	} else {
		rr.rq.ri.rf.rt.ts.resolveContinuation()
	}

	rr.normalizedToolCalls = make([]providers.ToolCall, 0, len(rr.rq.ri.rf.response.ToolCalls))
	rr.argumentRefusals = make([]*tools.ToolResult, 0, len(rr.rq.ri.rf.response.ToolCalls))
	rr.recordToolArgs = make([]map[string]any, 0, len(rr.rq.ri.rf.response.ToolCalls))
	for _, tc := range rr.rq.ri.rf.response.ToolCalls {
		// r17 SR-3: the one redaction step. normalizedToolCalls keeps the
		// real arguments for execution only; recordToolArgs is the copy
		// every record, log, event and frame of this call carries.
		call, recorded, refusal := admittedToolCall(rr.rq.ri.rf.rt.ts.agent.Tools, providers.NormalizeToolCall(tc), rr.rq.ri.cfg)
		rr.normalizedToolCalls = append(rr.normalizedToolCalls, call)
		rr.recordToolArgs = append(rr.recordToolArgs, recorded)
		rr.argumentRefusals = append(rr.argumentRefusals, refusal)
	}

	toolNames := make([]string, 0, len(rr.normalizedToolCalls))
	for _, tc := range rr.normalizedToolCalls {
		toolNames = append(toolNames, tc.Name)
	}
	logger.InfoCF("agent", "LLM requested tool calls",
		map[string]any{
			"agent_id":  rr.rq.ri.rf.rt.ts.agent.ID,
			"tools":     toolNames,
			"count":     len(rr.normalizedToolCalls),
			"iteration": rr.rq.ri.rf.rt.iteration,
		})

	// FR-7.5/NFR-1: the narration text accompanying this round of tool
	// calls may reference memories recalled in a prior iteration. Scan it
	// for citations before executing the tools.
	if rr.citationTracker != nil {
		rr.citationTracker.EmitCitations(rr.rq.ri.rf.response.Content)
	}

	assistantMsg := providers.Message{
		Role:             "assistant",
		Content:          rr.rq.ri.rf.response.Content,
		ReasoningContent: rr.rq.ri.rf.response.ReasoningContent,
		ThinkingBlocks:   append([]string(nil), rr.rq.ri.rf.response.ThinkingBlocks...),
		// FR-013: the OpenRouter carrier rides the tool-call message so the
		// continuation (and every reload) replays it to that route.
		ReasoningDetails: cloneReasoningDetails(rr.rq.ri.rf.response.ReasoningDetails),
	}
	for i, tc := range rr.normalizedToolCalls {
		argumentsJSON, marshalErr := json.Marshal(rr.recordToolArgs[i])
		if marshalErr != nil {
			logger.WarnCF("agent", "failed to marshal tool call arguments", map[string]any{"tool": tc.Name, "error": marshalErr.Error()})
			argumentsJSON = []byte("{}")
		}
		// ADR-066 D4×D6 (T066-13): an over-bound arguments string never
		// enters memory. The dispatch below refuses the call from the
		// PARSED args (FR-016 — this elision cannot mask that check),
		// and the refusal result names the real size, so echoing the
		// full blob into the assistant message would plant budget-
		// busting bytes in the archive and every later request that D5
		// can never empty (an assistant message is not a tool result) —
		// DS-3 #2 at the default window would then trip the D6 guard
		// that B-19 forbids. The elided echo is what the archive, the
		// window and every reload all see, so live == reload holds with
		// no projection entry.
		if bound := toolArgumentsBound(rr.rq.ri.cfg); UserMessageChars(string(argumentsJSON)) > bound {
			elided, elideErr := json.Marshal(map[string]any{
				"_omnipus":   "arguments_elided_over_bound",
				"size_chars": UserMessageChars(string(argumentsJSON)),
				"cap_chars":  bound,
			})
			if elideErr == nil {
				argumentsJSON = elided
			} else {
				argumentsJSON = []byte("{}")
			}
		}
		extraContent := tc.ExtraContent
		thoughtSignature := ""
		if tc.Function != nil {
			thoughtSignature = tc.Function.ThoughtSignature
		}
		assistantMsg.ToolCalls = append(assistantMsg.ToolCalls, providers.ToolCall{
			ID:   tc.ID,
			Type: "function",
			Name: tc.Name,
			Function: &providers.FunctionCall{
				Name:             tc.Name,
				Arguments:        string(argumentsJSON),
				ThoughtSignature: thoughtSignature,
			},
			ExtraContent:     extraContent,
			ThoughtSignature: thoughtSignature,
		})
	}
	if _, err := rr.rq.ri.rf.rt.ts.appendWindowMessage(assistantMsg, windowProducerAssistant); err != nil {
		return err
	}
	rr.rq.ri.messages = append(rr.rq.ri.messages, assistantMsg)

	// Bug #416 fix: persist the narration text the LLM emitted alongside
	// this round's tool calls. Without this, only the FINAL iteration's text
	// reaches the transcript — intermediate "Okay, I've saved X." sentences
	// are shown live via wsStreamer.Update but never written to transcript.jsonl.
	//
	// We write BEFORE the tool_call entries so the transcript order mirrors
	// the live stream: [text segment N] → [tool_call round N] → …
	//
	// This entry owns this call's usage, including a no-text accounting entry.
	// The final reply must not count that usage a second time.
	rr.rq.ri.rf.rt.ts.appendIntermediateAssistantTranscript(rr.rq.ri.rf.response.Content)
	if err := rr.rq.ri.rf.rt.ts.callAccountingError(); err != nil {
		return err
	}
	if rr.rq.ri.rf.response.Content != "" {
		// The narration is now in the transcript. If this round's streamer
		// ends up being finalized (the turn exits via max_tool_iterations
		// exhaustion, where the last executed round is a tool-call round),
		// suppress its duplicate transcript write (#416 gate fix). The check
		// mirrors appendIntermediateAssistantTranscript's own content==""
		// early-return so the mark fires only when a write actually happened.
		rr.rq.ri.rf.rt.ts.markLastStreamerTranscriptPersisted()
	}

	rr.rq.ri.rf.rt.ts.setPhase(TurnPhaseTools)
	return nil
}

// timeoutRetryPayload is the loop's timeout-retry event (issue #1664 B5): it
// carries what the provider_retry frame renders — the call ABOUT to be made
// (the providers.RetryInfo convention, 2..max), the total calls, when the
// backoff ends (RetryAt = SentAt + Backoff) and the frame's session (the
// transcript session, u9ToolExecSessionIDs — routingSessionID is never a
// frame destination, ADR-057 consumer set). Reason
// "empty_reply" marks an empty stream (common.ErrEmptyStream), "timeout"
// every other timeout-class failure; the hub maps them to the frame's
// error_code. Error stays log-only.
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) timeoutRetryPayload(retry int, backoff time.Duration) LLMRetryPayload {
	rt := cr.rr.rq.ri.rf.rt
	reason := "timeout"
	if errors.Is(cr.rr.rq.ri.rf.err, common.ErrEmptyStream) {
		reason = "empty_reply"
	}
	provider := ""
	if len(rt.activeCandidates) > 0 {
		provider = rt.activeCandidates[0].Provider
	}
	sentAt := time.Now()
	// #1537: a helper turn's retry is addressed to its top chat and carries
	// its own chat, so the hub publishes the helper copy and the named top
	// copy. A chat's own turn keeps the transcript session as before.
	sessionID := u9ToolExecSessionIDs(rt.ts)
	top, child := providerNoticeSessions(rt.ts)
	if child != "" {
		sessionID = top
	}
	return LLMRetryPayload{
		Attempt:        retry + 2,
		MaxRetries:     cr.maxRetries,
		Reason:         reason,
		Error:          cr.rr.rq.ri.rf.err.Error(),
		Backoff:        backoff,
		Provider:       provider,
		Model:          rt.llmModel,
		SentAt:         sentAt,
		RetryAt:        sentAt.Add(backoff),
		MaxAttempts:    cr.maxRetries + 1,
		SessionID:      sessionID,
		ChildSessionID: child,
		Text:           providerRetryText(provider, cr.rr.rq.ri.rf.err),
	}
}

// emitTimeoutRetry announces the loop's timeout retry (issue #1664 B5). A
// helper turn's retry also leaves a named top-chat row that clears when the
// model answers (#1537 FR-006, noteProviderAnswered).
func (cr *agentLoopRunTurnResponseCallLLMWithRetries) emitTimeoutRetry(retry int, backoff time.Duration) {
	rt := cr.rr.rq.ri.rf.rt
	payload := cr.timeoutRetryPayload(retry, backoff)
	rt.al.emitEvent(EventKindLLMRetry, rt.ts.eventMeta("runTurn", "turn.llm.retry"), payload)
	if payload.ChildSessionID != "" {
		rt.namedRetryPending.Store(true)
	}
}

// providerNoticeSessions is the address of a turn's provider retry notice
// (#1537 FR-001/002, both retry producers: providerRetryObserver and the
// timeout retry above): top is the routing (top) chat the frame is stamped
// with; child is the turn's own chat when it differs from a non-empty top —
// a helper turn — else "". WS payload stamping (ADR-057 consumer set).
func providerNoticeSessions(ts *turnState) (top, child string) {
	top = string(ts.routingSessionID)
	if own := ts.transcriptSessionID; top != "" && own != "" && own != top {
		child = own
	}
	return top, child
}
