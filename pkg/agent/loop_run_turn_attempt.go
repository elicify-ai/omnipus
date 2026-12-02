// loop_run_turn_attempt.go — ONE provider attempt for callProviderOnce
// (§7.4 D3 migration, gate finding F1). Extracted so the plain path and the
// fallback-chain closure (one candidate or several) run the SAME body:
// inspection-image attach, then streaming when the provider supports it and a
// streamer exists for the channel, plain Chat otherwise. Several candidates
// stream too (effort-levels S-88/S-95, which need the primary's streamed
// usage); the chain ends instead of falling back once an attempt showed bytes
// (C-10 across candidates, pkg/providers/fallback.go).
//
// streamed is the C-10 counter the fallback chain consults through its
// ctx-carried StreamedBytesCheck: the caller resets it at attempt entry and
// this body adds every visible delta BEFORE forwarding it to the streamer,
// so "bytes already flowed this attempt" is fail-closed.

package agent

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// runProviderAttempt runs ONE attempt against p/model: image attach, then
// streaming when supported, plain Chat otherwise. providerName feeds the
// image resize budget (the candidate's pinned provider name); model is the
// model this attempt calls with. streamed must be non-nil.
func (rt *agentLoopRunTurn) runProviderAttempt(
	ctx context.Context,
	p providers.LLMProvider,
	providerName string,
	model string,
	messagesForCall []providers.Message,
	toolDefsForCall []providers.ToolDefinition,
	streamed *atomic.Int64,
	opts map[string]any,
) (response *providers.LLMResponse, err error) {
	// callStarted (notifications spec §14.2, R2-MAJ-008) is set immediately
	// before the provider is called, so the per-attempt observation sees
	// every dispatched request exactly once and nothing that failed during
	// the preparation below.
	callStarted := false
	defer func() {
		// D81: the provider's response is masked before anything reads it.
		maskProviderErrorText(err)
		if callStarted {
			rt.observeProviderAttempt(providerName, model, err)
			rt.reportIncidentOutcome(providerName, err)
		}
		rt.accountProviderAttempt(providerName, model, response, err)
	}()
	var imageErr error
	cat := rt.al.getCapabilityCatalog()
	budget := resizeBudgetForModel(cat, providerName, model, int(catalog.DefaultResizeLimits.MaxBytes))
	// §7.4 (read paths): reuse this round's attach for this candidate — the
	// in-place retry re-sends the same request, so the attach (and its
	// per-call Reauthorize) runs once per candidate, not once per call
	// (the inspection-media boundary test pins 2 candidates → 2 rechecks).
	// Reading a nil cache is safe; a nil cache (delegated retry path) keeps
	// the attach-per-call behavior. Cache-miss on ERROR: a failed attach is
	// re-attempted on the next call, as before.
	attachKey := providerName + "/" + model
	if cached, ok := rt.providerCallAttachCache[attachKey]; ok {
		messagesForCall = cached
	} else {
		messagesForCall, imageErr = attachTurnInspectionImagesWithBudget(ctx, messagesForCall, rt.inspectionImages, modelSupportsImage(cat, providerName, model), budget)
		if imageErr != nil {
			return nil, imageErr
		}
		messagesForCall, imageErr = attachTurnDocumentPreviews(ctx, messagesForCall, rt.documentPreviews, rt.previewForms(cat, providerName, model, budget))
		if imageErr != nil {
			return nil, imageErr
		}
		// Issue #1435 R1: ordinary inline image media (fresh tool results
		// and history replays alike) must fit THIS candidate's budget at
		// the actual send boundary — admission fitting used the tool
		// round's selection, which can be looser than the candidate now
		// being attempted. Request-local copy; canonical history bytes are
		// untouched (the R1 send matrix pins that).
		messagesForCall = fitOrdinaryImageMediaToBudget(messagesForCall, budget)
		// B-10: after a provider rejected a native PDF this turn, no request
		// of the turn carries one — an uploaded PDF still in the history goes
		// as its extracted text (request-local copy; history is untouched).
		if rt.ts.pdfRejected.Load() && requestCarriesPDF(messagesForCall) {
			messagesForCall = append([]providers.Message(nil), messagesForCall...)
			downgradePDFMediaToText(messagesForCall)
		}
		if rt.providerCallAttachCache != nil {
			rt.providerCallAttachCache[attachKey] = messagesForCall
		}
	}
	rt.ts.lastRequestCarriedPDF.Store(requestCarriesPDF(messagesForCall))
	rt.ts.setLastProducedModel(model)
	rt.ts.setLastProducedProvider(providerName)
	// Use streaming if the provider supports it and we have a streamer for this channel.
	// U8 (FR-028): never stream to a connector from a main - which sender would it be?
	if sp, ok := p.(providers.StreamingProvider); ok && rt.al.bus != nil && !rt.al.mainConnectorTurn(rt.ts.channel, rt.ts.transcriptSessionID) {
		logger.DebugCF("agent", "Provider supports streaming, checking for streamer", map[string]any{"channel": rt.ts.channel, "chat_id": rt.ts.chatID})
		streamer, hasStreamer := rt.al.bus.GetStreamer(ctx, rt.ts.streamerChannel(), rt.ts.chatID, rt.ts.transcriptSessionID)
		rt.streamerLookupDeclined = !hasStreamer
		if hasStreamer {
			logger.InfoCF("agent", "Using streaming for response", map[string]any{"channel": rt.ts.channel, "chat_id": rt.ts.chatID})
			// FIX 5a/5c: stamp the TRUE per-turn producer and this turn's own
			// ID before any token can flow — see stampStreamerProducerAgentID
			// and stampStreamerTurnID's doc comments. stampStreamerParentSpawnCallID
			// additionally stamps this turn's delegation-nesting correlation
			// (empty for a root turn) so a delegate's own streamed final
			// response round-trips through Finalize with the same
			// ParentSpawnCallID its non-streaming siblings carry — see its
			// own doc comment.
			rt.ts.stampStreamerProducerAgentID(streamer)
			rt.ts.stampStreamerTurnID(streamer)
			rt.ts.stampStreamerParentSpawnCallID(streamer)
			// session-core FR-039 / C-GOAL: stamp the turn's captured goal id
			// so the live TokenFrame/DoneFrame and the persisted entry join to
			// the EXACT keyed goal criteria. Empty (no proven goal) is a valid
			// no-op — see stampStreamerGoalID's doc comment.
			rt.ts.stampStreamerGoalID(streamer)
			// #823: mint (or, for an ADR-087 D6 auto-continue round, reuse)
			// this round's message id BEFORE any token can flow — mirrors the
			// three stamps immediately above. nextRoundMessageID must run
			// before the stamp so the freshly-obtained streamer and this
			// round's later appendIntermediateAssistantTranscript call (if
			// this round ends in tool calls) agree on the SAME id. Under the
			// chain (F1) each attempt re-runs this: a retried attempt mints a
			// fresh id only after a failed attempt that streamed nothing
			// (C-10 blocks any retry once bytes flowed), so no id was ever
			// visible to anyone.
			rt.ts.nextRoundMessageID()
			rt.ts.stampStreamerMessageID(streamer)
			// #1534: register this round's streamer as the turn's last one
			// BEFORE any token flows, so a Stop claimed mid-stream
			// (claimCancel → CutoffAtStop) cuts the streamer that is
			// actually receiving the deltas, and the tail flush below runs
			// after that cut.
			rt.ts.setLastStreamer(streamer)
			var lastChunk string
			// #1534: the visible text this attempt showed before a Stop
			// claim — the part of a stopped answer the turn must keep.
			var shownBeforeStop string
			// Residual native tool-call markup must never reach the
			// live view. This is not only a rendering concern: the
			// gateway streamer PERSISTS what it accumulated from these
			// Update calls (wsStreamer.Finalize prefers its own buffer
			// over the turn's final content), so anything forwarded
			// here also lands in transcript.jsonl. Filtering at this
			// seam is what keeps the live bubble and the persisted
			// entry identical — and both clean. See
			// providers.StreamTextFilter.
			var streamFilter providers.StreamTextFilter
			callStarted = true
			resp, streamErr := sp.ChatStream(ctx, messagesForCall, toolDefsForCall, model, opts, func(accumulated string) {
				// B4: if the turn has been abandoned (stuck-goroutine detach),
				// suppress further frame emits so a zombie goroutine cannot
				// push frames to disconnected clients.
				if rt.ts.abandoned.Load() {
					abandonedWritesSuppressed.Add(1)
					return
				}
				visible := streamFilter.Visible(accumulated)
				// Send only the new delta (visible minus what we already sent).
				//
				// Defensive: this slice panics with index-out-of-range if a
				// provider ever emits an accumulated string SHORTER than its
				// predecessor. The contract is monotonic growth, but a provider
				// bug, a block reorder, or an SDK revision changing accumulation
				// semantics would otherwise take down the whole turn. Treat a
				// non-growing value as "nothing new" and skip it. The filter
				// upholds the same non-shrinking contract on its own output.
				if len(visible) < len(lastChunk) {
					logger.DebugCF("agent", "Streaming callback emitted a shorter accumulated string; ignoring", map[string]any{
						"previous_len": len(lastChunk),
						"new_len":      len(visible),
					})
					return
				}
				delta := visible[len(lastChunk):]
				lastChunk = visible
				if delta != "" {
					// This attempt-local counter is independent of the concrete
					// streamer. Some channels expose no buffer-length method, and
					// WebSocket creates a fresh streamer per round. Count before
					// Update so an attempted partial emit fails closed even if the
					// client disconnects during the write.
					streamed.Add(int64(len(delta)))
					rt.ts.recordAttemptShown(&shownBeforeStop, delta)
					if err := streamer.Update(ctx, delta); err != nil {
						logger.DebugCF("agent", "Streaming update error (client may have disconnected)", map[string]any{"error": err.Error()})
					}
				}
			}, rt.onToolCallProgress)
			// Reconcile against the provider's final text. Two things
			// need this: the few bytes the filter holds back mid-stream
			// in case they start a marker split across SSE chunks, and
			// a provider that returned content without ever invoking
			// the callback. Without it those bytes would be dropped
			// silently — the streamer's buffer is what gets persisted.
			if streamErr == nil && resp != nil && !rt.ts.abandoned.Load() {
				finalVisible := resp.Content
				if om, isOrphan := providers.DetectOrphanToolCallMarkup(finalVisible); isOrphan {
					finalVisible = om.Prose
				}
				if len(finalVisible) > len(lastChunk) && strings.HasPrefix(finalVisible, lastChunk) {
					rt.ts.recordAttemptShown(&shownBeforeStop, finalVisible[len(lastChunk):])
					if err := streamer.Update(ctx, finalVisible[len(lastChunk):]); err != nil {
						logger.DebugCF("agent", "Streaming tail flush error (client may have disconnected)", map[string]any{"error": err.Error()})
					}
				}
			}
			// Do NOT finalize here — the turn may continue with tool calls.
			// Store the streamer so the turn-level code can finalize once,
			// after the last LLM call, preventing premature "done" frames
			// that tell the frontend the response is complete mid-turn.
			// (Registered as the turn's last streamer before streaming.)
			rt.ts.setLastProducedModel(model)
			rt.ts.setLastProducedProvider(providerName)
			// FR-013: also push to the streamer so Finalize stamps the
			// per-turn Model field on the streamed assistant entry.
			rt.ts.markLastStreamerProducedModel(model)
			rt.ts.setStopShown(shownBeforeStop, streamErr == nil)
			return resp, streamErr
		}
	}
	rt.ts.setLastProducedModel(model)
	rt.ts.setLastProducedProvider(providerName)
	callStarted = true
	return p.Chat(ctx, messagesForCall, toolDefsForCall, model, opts)
}
