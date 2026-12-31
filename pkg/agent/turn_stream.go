// turn_stream.go: Streamer lifecycle for a turn — start, finalize, flush

package agent

import (
	"context"
	"errors"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/google/uuid"
)

func (ts *turnState) setLastStreamer(s bus.Streamer) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.lastStreamer = s
}

// markLastStreamerProducedModel stamps the model that produced the response
// on the active streamer. The streamer's Finalize writes the assistant
// transcript entry directly (bypassing appendAssistantTranscript); we push
// the model there so the entry carries the per-turn Model field (FR-013).
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-streaming-transcript streamers (telegram, wecom, sse, manager)
// are untouched; only wsStreamer implements SetProducedModel.
func (ts *turnState) markLastStreamerProducedModel(model string) {
	ts.mu.RLock()
	s := ts.lastStreamer
	ts.mu.RUnlock()
	if pm, ok := s.(interface{ SetProducedModel(model string) }); ok && s != nil {
		pm.SetProducedModel(model)
	}
}

// markLastStreamerTranscriptPersisted tells the active streamer that the agent
// loop has already written this round's narration to the transcript (via
// appendIntermediateAssistantTranscript), so the streamer's own Finalize must
// not write it again. Only the streamer that ends up finalized (the last one)
// matters; marking superseded streamers is harmless (they are never finalized).
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-streaming-transcript impls (telegram, wecom, sse, manager) are
// untouched; only wsStreamer implements SuppressTranscriptWrite.
func (ts *turnState) markLastStreamerTranscriptPersisted() {
	ts.mu.RLock()
	s := ts.lastStreamer
	ts.mu.RUnlock()
	if sup, ok := s.(interface{ SuppressTranscriptWrite() }); ok {
		sup.SuppressTranscriptWrite()
	}
}

// stampStreamerProducerAgentID stamps the TRUE per-turn producer (ts.agent.ID)
// onto a freshly-obtained streamer, before any token can flow through it.
//
// FIX 5a: without this, a streaming-capable streamer's own "active session
// agent" guess (computed by the channel Manager/WSHandler at GetStreamer
// time, from session metadata) leaks into both the live TokenFrame.AgentId
// and the streamer's own Finalize transcript entry. That guess is correct
// for an ordinary turn, but wrong for a background/delegated sub-turn: per
// ADR-032 (no inheritance from the parent), the delegate runs as its own
// identity, never the parent's, so the session's "active" (parent) agent and
// this specific turn's real producer (ts.agent.ID) can legitimately differ.
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-webchat streamers (telegram, wecom, sse) are untouched; only
// wsStreamer implements SetProducerAgentID.
func (ts *turnState) stampStreamerProducerAgentID(streamer bus.Streamer) {
	if pas, ok := streamer.(interface{ SetProducerAgentID(agentID string) }); ok && ts.agent != nil {
		pas.SetProducerAgentID(ts.agent.ID)
	}
}

// stampStreamerTurnID stamps this turn's own ID onto a freshly-obtained
// streamer, before any token can flow through it. Mirrors
// stampStreamerProducerAgentID exactly.
//
// FIX 5c/1: without this, the assistant transcript entry Finalize writes
// carries no TurnID at all — confirmed via live verification to break BOTH
// the frontend's turn_canceled -> assistant-message replay correlation
// (chatTurnCanceledNoMatch fires on every reload after a mid-stream cancel)
// and the former truncation rewrite's own turn-scoped backward-walk matching
// (pkg/session/unified.go), silently disabling the Truncated flag for every
// real cancel.
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-webchat streamers (telegram, wecom, sse) are untouched; only
// wsStreamer implements SetTurnID.
func (ts *turnState) stampStreamerTurnID(streamer bus.Streamer) {
	if tid, ok := streamer.(interface{ SetTurnID(turnID string) }); ok {
		tid.SetTurnID(ts.turnID)
	}
}

// stampStreamerParentSpawnCallID stamps this turn's parentSpawnCallID (empty
// for a root/non-delegated turn) onto a freshly-obtained streamer, before any
// token can flow through it. Mirrors stampStreamerTurnID exactly.
//
// A delegated child sub-turn streams through the SAME wsStreamer/wsConn
// machinery as any other turn (pre-ADR-091 it shared its parent's chatID via
// the deleted spawnSubTurn's opts.ChatID: parentTS.chatID), so the
// assistant-text entry wsStreamer.Finalize persists must carry the same
// ParentSpawnCallID correlation that appendIntermediateAssistantTranscript/
// appendAssistantTranscript already stamp for the child's non-streaming
// writes — otherwise a delegate's OWN final streamed response (the common
// case: multi-step delegations stream their last round) would round-trip
// through Finalize with no way for pkg/gateway/replay.go to tell it apart
// from a genuine top-level parent message.
//
// ADR-091 fix lane RX-SUBTURN finding (comment-only; code unchanged): see
// turn.go::turnState.parentSpawnCallID's own field doc comment — grep finds
// nothing assigns that field today, so ts.parentSpawnCallID is always "" and
// this function always stamps an empty ParentSpawnCallID. If the concern
// this paragraph describes is still real for a streamed delegate response,
// this stamping call is not currently preventing it. Flagged for the team,
// not fixed here. See session.TranscriptEntry.ParentSpawnCallID's doc
// comment for the full root-cause writeup.
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method. wsStreamer uses the value for nested webchat/replay projection; the
// channel Manager's external wrapper uses it to contain delegated narration.
// Streamers without the optional setter remain untouched.
func (ts *turnState) stampStreamerParentSpawnCallID(streamer bus.Streamer) {
	if pid, ok := streamer.(interface {
		SetParentSpawnCallID(parentSpawnCallID string)
	}); ok {
		pid.SetParentSpawnCallID(ts.parentSpawnCallID)
	}
}

// nextRoundMessageID mints (or reuses) the id for the assistant round about
// to run, records it as ts.currentMessageID, and returns it. This is the
// "message" identity #823's live/persisted unification hangs on:
//
//   - A genuinely NEW round (turn start, or the round immediately after a
//     tool call resolves) gets a fresh uuid — a new bubble.
//   - A round that continues the PREVIOUS round's own text (an ADR-087 D6
//     auto-continue, armed one-shot by markContinuationDispatched via
//     continueSameMessageID) gets the SAME id back — the model is finishing
//     the same answer, not starting a new one, so the live tokens and the
//     eventual persisted entry must share one identity across both rounds.
//
// See continueSameMessageID's doc comment (turn.go) for why the sibling D4
// "truncated with complete tool calls" carve-out (markContinuationPending)
// must NOT trigger reuse here even though it also leaves continuationPending
// true.
func (ts *turnState) nextRoundMessageID() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.continueSameMessageID {
		ts.continueSameMessageID = false
		return ts.currentMessageID
	}
	ts.currentMessageID = uuid.New().String()
	ts.recordMintedMessageIDLocked(ts.currentMessageID)
	return ts.currentMessageID
}

// getCurrentMessageID returns the message id minted by the most recent
// nextRoundMessageID call ("" if none has run yet for this turn) — for
// callers that need to stamp something else with the SAME id a live
// streamer round already carries.
func (ts *turnState) getCurrentMessageID() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.currentMessageID
}

// roundMessageIDOrNew returns the current round's message id if
// nextRoundMessageID has minted one for this turn, or a fresh uuid
// otherwise. The fallback preserves this method's pre-#823 behavior
// (uuid.New().String() on every call) exactly for callers that never go
// through callProviderOnce's streaming call site — e.g.
// external_dispatch.go's child sub-turn narration, which has no live
// streamer to correlate with in the first place, so a unique-but-otherwise-
// unremarkable per-entry id is correct.
func (ts *turnState) roundMessageIDOrNew() string {
	if id := ts.getCurrentMessageID(); id != "" {
		return id
	}
	return uuid.New().String()
}

// stampStreamerMessageID stamps this round's message id (from
// nextRoundMessageID) onto a freshly-obtained streamer, before any token can
// flow through it. Mirrors stampStreamerTurnID exactly.
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-webchat streamers (telegram, wecom, sse) are untouched; only
// wsStreamer implements SetMessageID.
func (ts *turnState) stampStreamerMessageID(streamer bus.Streamer) {
	if mid, ok := streamer.(interface{ SetMessageID(messageID string) }); ok {
		mid.SetMessageID(ts.getCurrentMessageID())
	}
}

// stampStreamerGoalID stamps this turn's captured goal id (session-core
// FR-039 / C-GOAL) onto a freshly-obtained streamer, before any token can flow
// through it. Mirrors stampStreamerTurnID exactly.
//
// Without this, the live TokenFrame/DoneFrame and the assistant entry
// wsStreamer.Finalize persists carry no goal_id, so the SPA cannot join the
// bubble to its own exact keyed goal criteria and falls back to the
// latest-goal scalar the spec forbids (FR-039). The value is captured ONCE at
// turn start (turnState.goalID) and never changes, so a later goal's frame can
// never rebind this turn's output. An empty goalID stamps nothing (UNKNOWN
// association), unlike SetTurnID/SetMessageID this is a legitimate common
// value (`no proven goal`), so the empty case is left to the setter's own
// no-op rather than treated as an error.
//
// Uses a type-assertion to an inline interface so bus.Streamer needs no new
// method — non-webchat streamers (telegram, wecom, sse) are untouched; only
// wsStreamer implements SetGoalID.
func (ts *turnState) stampStreamerGoalID(streamer bus.Streamer) {
	if gid, ok := streamer.(GoalIDStreamer); ok {
		gid.SetGoalID(ts.goalID)
	}
}

// GoalIDStreamer is the optional capability a Streamer implements to receive the
// goal the turn was dispatched under (FR-039). It is a NAMED, exported interface
// so the one implementer (the gateway's wsStreamer) can assert it at compile time:
// a renamed or re-signed SetGoalID there fails the build instead of silently
// dropping goal_id from stream frames (final-gate M11).
type GoalIDStreamer interface {
	SetGoalID(goalID string)
}

// streamerStatsSetter is an optional interface a Streamer may implement to
// receive turn-end stats (tokens, cost, duration) before Finalize is called.
// The ws streamer uses this to populate the "done" frame so the chat UI shows
// real token counts and cost instead of zeros (issue #12).
type streamerStatsSetter interface {
	SetTurnStats(tokens int64, costUSD float64, duration time.Duration)
}

// streamerIOStatsSetter is an optional interface a Streamer may implement to
// receive the provider's input/output token split, and the cache split,
// before Finalize is called.
//
// It exists because streamerStatsSetter carries only a COLLAPSED total, and
// the streamer builds its own TranscriptEntry. Without this, a streamed turn —
// which is every ordinary webchat turn — wrote an entry with no split, so
// session stats fell back to booking the whole total as output and tokens_in
// stayed 0. That is the exact defect the split was added to fix; wiring it
// only into the non-streaming path fixed headless runs and left the flagship
// chat surface reporting the same wrong numbers.
type streamerIOStatsSetter interface {
	SetTurnIOStats(promptTokens, completionTokens, cacheReadTokens, cacheWriteTokens int)
}

// streamerFailedSetter is an optional interface a Streamer may implement to
// receive the turn-failed flag before Finalize is called. When implemented,
// finalizeStreamer calls SetTurnFailed(true) whenever the turn ended via the
// engine's error/limit fallback — (1) empty response after retries (engine
// defaultResponse sentinel), (2) tool-iteration limit, (3) generic
// empty-content exhaustion that resolved to the defaultResponse sentinel
// (excluding caller-supplied success DefaultResponse strings such as the
// heartbeat path's "Background task completed."), or (4) any return path that
// left turnStatus == TurnEndStatusError, including the LLM-error early returns.
// It is also called with true when the turn's transcript could not be saved
// (#1178): finalizeStreamer passes failed || accountingErr != nil, so a latched
// or flushed call-accounting save failure sets the flag even when a real model
// response was delivered. The gateway streamer reports a late final-transcript
// write failure on the same done-frame field.
// The done frame carries DoneStats.TurnFailed=true. CLI/automation clients
// read this field to exit non-zero on a failed turn.
type streamerFailedSetter interface {
	SetTurnFailed(failed bool)
}

// streamerContinuationSetter is an optional interface a Streamer may
// implement to receive the full answer accumulated across this turn's
// ADR-087 D6 truncation-continuation rounds (D6.1, §9 fixed E→C
// interface), overriding whatever the streamer accumulated from its own
// per-call token buffer. Only the LAST streamer is ever finalized (see
// lastStreamer's own doc comment on the turn-scoped-vs-per-call mismatch,
// §2.8), and a per-call streamer's buffer holds only the FINAL
// continuation round's text — without this, a continued answer would
// persist and render only its last segment, silently dropping every
// earlier round even though the live bubble showed the full text as it
// streamed.
type streamerContinuationSetter interface {
	SetContinuationContent(full string)
}

// streamerStopLimitSetter is an optional interface a Streamer may implement
// to receive a user Stop's screen checkpoint (#1534): the number of Unicode
// code points of this message's whole text the saved stopped answer keeps.
// Called by finalizeStreamer before Finalize, only when the checkpoint limits
// the streamer's message.
type streamerStopLimitSetter interface {
	SetStopLimit(keep int)
}

// streamerBeforeDoneSetter is an optional interface a Streamer may implement
// to run one callback after Finalize saved the answer and before it publishes
// the done frame (#1524). finalizeStreamer passes
// turnState.persistCancelBeforeDone, so a reload taken when done arrives
// already shows the turn as stopped.
type streamerBeforeDoneSetter interface {
	SetBeforeDone(fn func())
}

// streamerTruncationSetter is an optional interface a Streamer may implement
// to receive ADR-087 D2's truncation reason before Finalize is called,
// mirroring streamerContinuationSetter's calling convention exactly.
//
// This is the WP C fix for the streamed (webchat) path's D4a/D4b gap: a
// streamer's own Finalize call is the choke point that actually persists the
// assistant transcript entry, so it must stamp Truncated/TruncationReason
// itself, on the SAME write, rather than have finalizeStreamer call
// the former post-hoc truncation rewrite AFTER Finalize returns. That post-hoc call was
// confirmed live-broken two ways: for a D4a zero-content turn, Finalize's own
// `content != ""` gate wrote no entry at all, so the backward-walk found
// nothing to flag (silent no-op — replay showed no assistant entry, and the
// "(cut off at the output limit)" notice never appeared on reconnect); and
// when an EARLIER same-turn assistant entry existed (this turn's own TurnID,
// written by an earlier tool-calling round via
// appendIntermediateAssistantTranscript), the backward-walk matched and
// mis-stamped THAT completed narration as truncated instead.
type streamerTruncationSetter interface {
	SetTruncation(reason string)
}

// streamOwnershipReleaser is an optional interface a Streamer may implement
// to release a live-stream ownership claim (see gateway's
// WSHandler.streamOwners doc comment) without performing the rest of
// Finalize's work — sending the done frame, persisting the transcript
// entry. finalizeStreamer's B4 abandoned-turn early return deliberately
// skips the full Finalize call so a stuck goroutine cannot send a spurious
// done signal to the frontend, but it must still relinquish any live-stream
// ownership claim the streamer holds: without this, a background delegate
// that became the live owner for a chatID and was later MarkAbandoned()'d
// by cancel.go's PHASE C left that chatID permanently shadowed — no other
// release path runs for an abandoned turn (Finalize never fires; there's no
// TTL or sweep on the gateway side either). Confirmed as a critical,
// unanimous finding across a 7-reviewer gate.
type streamOwnershipReleaser interface {
	ReleaseStreamOwnership()
}

// finalizeStreamer hands the turn's stats, failure flag, truncation reason and
// final content to the turn's streamer and runs its Finalize — the late write
// that persists the streamed answer and publishes the done frame. It returns
// that Finalize's error (#1178, amendment §4.1): finalizeTurn calls it BEFORE
// building the completed result, so a failed late write becomes the turn's
// real outcome; runTurn's deferred call (the other exits) discards the error —
// those turns already end failed/aborted, and the WARN below stays as
// operator detail there.
// CallAccountingStreamer receives the exact per-call producer records. It is
// optional for channels; non-persisting streamers use the turn's own store.
type CallAccountingStreamer interface {
	SetCallAccounting(entries []session.TranscriptEntry)
}

// TurnReasoningStreamer receives the turn's reasoning-token sum over EVERY
// provider call of the turn (nil when no call reported a count). The calls
// handed to SetCallAccounting are only the ones still pending at the end: a
// no-text call (a tool-call response) books its accounting the moment it
// completes, so a sum over the pending calls alone undercounts the turn
// (effort-levels S-95, FR-058).
type TurnReasoningStreamer interface {
	SetTurnReasoningTokens(n *int)
}

func (ts *turnState) finalizeStreamer(ctx context.Context) error {
	accountingErr := ts.callAccountingError()
	// B4: if the turn has been abandoned, suppress the final "done" frame so
	// a stuck goroutine cannot send a spurious done signal to the frontend.
	if ts.abandoned.Load() {
		abandonedWritesSuppressed.Add(1)
		ts.mu.Lock()
		s := ts.lastStreamer
		ts.lastStreamer = nil
		ts.mu.Unlock()
		// Even though the full Finalize (done frame + transcript write) is
		// skipped above, this streamer may already hold a live-stream
		// ownership claim for its chatID — claimed on its first Update()
		// call, before abandonment occurred. Release it here so a later,
		// unrelated turn on the same chatID is not shadowed forever.
		if s != nil {
			if releaser, ok := s.(streamOwnershipReleaser); ok {
				releaser.ReleaseStreamOwnership()
			}
		}
		return nil
	}
	ts.mu.Lock()
	s := ts.lastStreamer
	tokens := ts.turnTokens
	cost := ts.turnCostUSD
	duration := time.Since(ts.startedAt)
	finalContent := ts.finalContent
	failed := ts.turnFailed
	promptTokens := ts.turnPromptTokens
	completionTokens := ts.turnCompletionTokens
	cacheRead := ts.turnCacheRead
	cacheWrite := ts.turnCacheWrite
	truncReason := ts.truncationReason
	ts.lastStreamer = nil
	ts.mu.Unlock()
	if s != nil {
		if setter, ok := s.(CallAccountingStreamer); ok {
			pending, seen := ts.takeCallAccounting()
			if seen {
				setter.SetCallAccounting(pending)
			}
			if rs, ok := s.(TurnReasoningStreamer); ok {
				rs.SetTurnReasoningTokens(ts.turnReasoningTokens())
			}
		} else {
			accountingErr = errors.Join(accountingErr, ts.flushPendingCallAccounting())
		}
	} else {
		accountingErr = errors.Join(accountingErr, ts.flushPendingCallAccounting())
	}
	if s != nil {
		if setter, ok := s.(streamerStatsSetter); ok {
			setter.SetTurnStats(tokens, cost, duration)
		}
		if iosetter, ok := s.(streamerIOStatsSetter); ok {
			iosetter.SetTurnIOStats(promptTokens, completionTokens, cacheRead, cacheWrite)
		}
		if fsetter, ok := s.(streamerFailedSetter); ok {
			fsetter.SetTurnFailed(failed || accountingErr != nil)
		}
		// ADR-087 D6.1 (§9 fixed E→C interface): a continued answer's
		// per-call streamer buffer holds only the LAST round's text — hand
		// it the full accumulated answer instead so persistence and the
		// live bubble agree with turnResult.finalContent. Called AFTER
		// ts.mu.Unlock() above — both hadContinuation and
		// continuationAccumulated take ts.mu.RLock() themselves, and
		// sync.RWMutex is not reentrant.
		if cs, ok := s.(streamerContinuationSetter); ok && ts.hadContinuation() {
			cs.SetContinuationContent(ts.continuationAccumulated())
		}
		// ADR-087 D2/D4a/D4b, WP C: stamp the truncation reason on the
		// streamer BEFORE Finalize, mirroring the continuation-content probe
		// immediately above, so Finalize can persist Truncated/
		// TruncationReason on the SAME write that creates (or annotates) the
		// assistant transcript entry — including the D4a zero-content case,
		// which Finalize's own content-gate previously skipped writing an
		// entry for at all. This REPLACES the old post-hoc
		// the former post-hoc truncation rewrite call that used to run AFTER Finalize
		// returned: on the streamed path that call either found no entry to
		// flag (D4a: Finalize wrote nothing) or, worse, walked back and
		// mis-stamped an EARLIER same-turn narration entry sharing this
		// turn's TurnID (written by an earlier tool-calling round via
		// appendIntermediateAssistantTranscript) as truncated. The
		// non-streaming path (loop.go's own write choke point, gated on
		// !hasActiveStreamer) now has an equivalent single-write fix of its
		// own — appendAssistantTranscriptTruncated — so neither path calls
		// the former post-hoc truncation rewrite post-hoc anymore; this streamer probe only
		// covers the streamed case.
		if truncReason != "" {
			if tset, ok := s.(streamerTruncationSetter); ok {
				tset.SetTruncation(truncReason)
			}
		}
		// #1534 W2: hand the client's screen checkpoint to the streamer that
		// saves the stopped answer, BEFORE Finalize, mirroring the
		// continuation probe above. The streamer cuts the whole message text
		// it persists (W1). The last streamer always carries the turn's
		// current message id (stamped right after nextRoundMessageID).
		if ls, ok := s.(streamerStopLimitSetter); ok {
			if keep, limited := ts.stopKeepFor(ts.getCurrentMessageID()); limited {
				ls.SetStopLimit(keep)
			}
		}
		// #1524: a stopped turn's turn_canceled record must be readable when
		// its done frame is published. Finish (which writes it through the
		// cancel callback) runs only after this Finalize, so hand the streamer
		// the same once-only write to run between saving the answer and
		// publishing done. The record still lands after the assistant entry.
		if bd, ok := s.(streamerBeforeDoneSetter); ok {
			// #1775: a typed exit's stop notice is saved here too, between
			// the answer and the marker, so it is readable at done.
			bd.SetBeforeDone(ts.persistExitNoticeThenCancel)
		}
		// Pass finalContent so the streamer can persist the assistant message
		// even when its own accumulated-from-token buffer is empty — happens
		// when the WS client disconnects mid-stream and every Update() call
		// silently failed against a closed sendCh, leaving the streamer
		// without any tokens to record.
		if ts.toolSaveTerminal != nil {
			ctx = context.WithValue(ctx, ordinaryToolSaveFinalizeKey{}, ts)
		}
		if saver, ok := s.(streamerChatSaveBoundary); ok {
			ts.bindStreamerChatSave(saver)
		}
		if err := s.Finalize(ctx, finalContent); err != nil {
			// #1178 (amendment §4.1): the late write's error is returned to the
			// caller — the turn loop decides the outcome from it. The WARN
			// stays as operator detail.
			logger.WarnCF("agent", "Turn-end streaming finalize error", map[string]any{"error": err.Error()})
			return errors.Join(accountingErr, err)
		}
	}
	return accountingErr
}
