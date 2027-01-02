// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// websocket_forward_hub.go: #823 catch-up redesign — the EventBus sync tap
// (BE-DESIGN.md §1.3) that replaces websocket_forward.go's per-connection
// eventForwarder for every SESSION-SCOPED conversation frame. This is the
// fix for the "per-connection production" root flaw the pre-#823 forwarder
// had: eventForwarder subscribes to the EventBus once PER CONNECTION, so a
// session with N attached tabs independently translated and (if it also
// numbered) would have numbered the SAME event N different ways. The sync
// tap runs exactly once per Emit call, regardless of how many tabs are
// attached, translates the event into a frame exactly once, numbers it
// exactly once through the session's hub, and delivers the identical
// seq-stamped bytes to every connection currently resolved for that
// session.
package gateway

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// hubSyncTap is the function installed via AgentLoop.SetEventSyncTap
// (pkg/agent/loop_events.go). It runs synchronously on the emitting
// goroutine for EVERY event, before the lossy per-subscriber fan-out
// (EventBus.Emit's own doc comment) — see this file's header for why that
// matters. Only event kinds that produce a session-scoped CONVERSATION
// frame are handled here; every other kind (whatsapp_pairing, notification,
// task_status_changed, plan_status_changed, task_run_status — the "not
// sequenced" list, BE-DESIGN.md §1.2) stays on the per-connection
// eventForwarder path for DELIVERY. One exception is state, not delivery:
// whatsapp_pairing also updates the reconnect cache here, so an outcome
// emitted while no connection is open is not lost (gate r1 SFH T2-SF-06).
func (h *WSHandler) hubSyncTap(evt agent.Event) {
	switch evt.Kind {
	case agent.EventKindTurnStart:
		if p, ok := evt.Payload.(agent.TurnStartPayload); ok {
			if p.ChatNotice != nil {
				h.hubPublishFrame(p.ChatNotice.SessionId, string(generated.WsFrameTypeReplayMessage), *p.ChatNotice, nil)
			}
			h.hubDeliverTurnStarted(evt.Meta, p)
		}
	case agent.EventKindTurnEnd:
		h.hubTurnEnd(evt)
	case agent.EventKindSubTurnSpawn:
		h.hubSubTurnSpawn(evt)
	case agent.EventKindSubTurnEnd:
		h.hubSubTurnEnd(evt)
	case agent.EventKindSubagentMessage:
		h.hubSubagentMessage(evt)
	case agent.EventKindSubagentState:
		h.hubSubagentState(evt)
	case agent.EventKindToolExecStart:
		h.hubToolExecStart(evt)
	case agent.EventKindToolExecEnd:
		h.hubToolExecEnd(evt)
	case agent.EventKindToolExecSkipped:
		h.hubToolExecDenied(evt)
	case agent.EventKindRateLimit:
		h.hubRateLimit(evt)
	case agent.EventKindError:
		h.hubError(evt)
	case agent.EventKindToolResultProjection:
		h.hubToolResultProjection(evt)
	case agent.EventKindGoalStatusChanged:
		h.hubGoalStatusChanged(evt)
	case agent.EventKindGoalOutcome:
		h.hubGoalOutcome(evt)
	case agent.EventKindHelperEvent:
		h.hubHelperEvent(evt)
	case agent.EventKindJudgeVerdict:
		h.hubJudgeVerdict(evt)
	case agent.EventKindLoopStatusChanged:
		h.hubLoopStatusChanged(evt)
	case agent.EventKindLLMRetry:
		h.hubLLMRetry(evt)
	case agent.EventKindProviderRetry:
		h.hubProviderRetry(evt)
	case agent.EventKindProviderStatus:
		h.hubProviderStatus(evt)
	case agent.EventKindProviderFallback:
		h.hubProviderFallback(evt)
	case agent.EventKindUserMessagePersisted:
		h.hubUserMessagePersisted(evt)
	case agent.EventKindSystemLine:
		h.hubSystemLine(evt)
	case agent.EventKindWhatsAppPairing:
		h.hubWhatsAppPairing(evt)
	}
}

// hubResolveSessionIDForChat mirrors eventForwardState.sessionIDForChat
// (websocket_forward.go) exactly, as a WSHandler-level (not
// connection-level) helper: the durable session_id for a given chatID,
// following the task-chat alias when the direct lookup misses.
func (h *WSHandler) hubResolveSessionIDForChat(chatID string) string {
	h.mu.Lock()
	sid := h.sessionIDs[chatID]
	if sid == "" {
		if tid := h.taskChatIDs[chatID]; tid != "" {
			sid = h.sessionIDs[tid]
		}
	}
	h.mu.Unlock()
	return sid
}

// hubPublishAndDeliver numbers frame through sessionID's hub, which appends
// the seq-stamped bytes to the ordered queue of every connection bound to
// that session (BE-DESIGN.md §1.1/§1.2) — one publish regardless of how many
// tabs are attached, and the only way a session-scoped frame reaches a
// connection. A no-op when sessionID is empty (nothing to number against)
// or the registry is unset (a bare test fixture).
func (h *WSHandler) hubPublishAndDeliver(sessionID, frameType string, frame []byte) {
	h.hubPublishMetaAlsoTo(sessionID, frameType, hubFrameMeta{}, frame, nil)
}

// hubPublishAndDeliverAlsoTo is hubPublishAndDeliver plus BE-DESIGN.md
// §1.4's alsoUnsequencedTo=conn rule: when alsoTo is non-nil and is NOT
// bound to sessionID, it additionally receives the frame WITHOUT a seq.
// This is for the one connection that must see a frame even while it is not
// (yet, or any more) bound to the frame's session — the tab that sent a
// message or pressed Stop. An unsequenced frame never moves a client's
// cursor (§6.2), so the extra copy can never create a gap or a duplicate
// position.
func (h *WSHandler) hubPublishAndDeliverAlsoTo(sessionID, frameType string, frame []byte, alsoTo *wsConn) {
	h.hubPublishMetaAlsoTo(sessionID, frameType, hubFrameMeta{}, frame, alsoTo)
}

// hubPublishMetaAlsoTo is the one publish entry point every producer in
// this package goes through; meta tells the hub how the frame affects the
// active-turn projection (ws_hub_projection.go).
func (h *WSHandler) hubPublishMetaAlsoTo(sessionID, frameType string, meta hubFrameMeta, frame []byte, alsoTo *wsConn) {
	if sessionID == "" || h.hubs == nil {
		if alsoTo != nil {
			sendRawFrameBytes(alsoTo, frameType, frame)
		}
		return
	}
	h.hubs.getOrCreate(sessionID).publishMeta(meta, frame)
	if meta.turnID != "" && meta.kind != hubKindToken {
		// Token items come only from a web streamer, whose own done (or
		// abandoned-turn release) clears them; the rest may belong to a turn
		// with no streamer at all — see hubTurnEnd.
		h.hubs.noteTurnSession(meta.turnID, sessionID)
	}
	if alsoTo != nil && !h.connBoundToSession(alsoTo, sessionID) {
		sendRawFrameBytes(alsoTo, frameType, frame)
	}
}

// hubPublishFrame marshals a generated frame struct and publishes it through
// sessionID's hub via hubPublishAndDeliverAlsoTo. Marshal failures are
// logged, never panicked on — a frame that cannot be encoded is a
// programming error, and the turn that produced it must keep running.
func (h *WSHandler) hubPublishFrame(sessionID, frameType string, frame any, alsoTo *wsConn) {
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal frame for hub failed", "type", frameType, "session_id", sessionID, "error", err)
		return
	}
	h.hubPublishAndDeliverAlsoTo(sessionID, frameType, data, alsoTo)
}

// hubPublishFrameMeta marshals a generated frame and publishes it through
// sessionID's hub with its projection meta.
func (h *WSHandler) hubPublishFrameMeta(sessionID, frameType string, meta hubFrameMeta, frame any) {
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal frame for hub failed", "type", frameType, "session_id", sessionID, "error", err)
		return
	}
	h.hubPublishMetaAlsoTo(sessionID, frameType, meta, data, nil)
}

// hubBroadcastWithSequencedCopy implements BE-DESIGN.md §1.4's
// alsoUnsequencedTo=broadcastOthers rule for goal/loop status, goal outcome,
// and judge verdict frames: every tab sees them, as before, but only the
// tabs bound to the frame's own session get the numbered, journaled copy;
// every other connection gets the identical bytes WITHOUT a seq (§6.2: "no
// seq -> apply as state, cursor untouched"), so a tab on another session
// never moves this session's cursor and still receives the numbered
// original through catch-up when it attaches later.
func (h *WSHandler) hubBroadcastWithSequencedCopy(sessionID, frameType string, frame []byte) {
	if sessionID != "" && h.hubs != nil {
		h.hubs.getOrCreate(sessionID).publishBytes(frame)
	}
	h.mu.Lock()
	others := make([]*wsConn, 0, len(h.sessions))
	for _, wc := range h.sessions {
		if sessionID != "" && wc.boundHub != nil && wc.boundHub.id == sessionID {
			continue
		}
		others = append(others, wc)
	}
	h.mu.Unlock()
	for _, conn := range others {
		sendRawFrameBytes(conn, frameType, frame)
	}
}

// ---------------------------------------------------------------------
// Tool exec start/end
// ---------------------------------------------------------------------

func (h *WSHandler) hubToolExecStart(evt agent.Event) {
	p, ok := evt.Payload.(agent.ToolExecStartPayload)
	if !ok {
		return
	}
	startSID := p.SessionID
	if startSID == "" {
		startSID = h.hubResolveSessionIDForChat(p.ChatID)
	}
	if startSID == "" {
		return
	}
	startArgs := p.Arguments
	if startArgs == nil {
		startArgs = map[string]any{}
	}
	startF := generated.ToolCallStartFrame{
		Type:      string(generated.WsFrameTypeToolCallStart),
		SessionId: startSID,
		CallId:    string(p.ToolCallID),
		Tool:      p.Tool,
		Params:    startArgs,
	}
	startF.StartedAt, startF.ActivityDescription = toolFrameDisplayMetadata(p.StartedAt, p.ActivityDescription)
	if p.AgentID != "" {
		aid := p.AgentID
		startF.AgentId = &aid
	}
	if p.ParentSpawnCallID != "" {
		pc := string(p.ParentSpawnCallID)
		startF.ParentCallId = &pc
	}
	// ADR-091 D7: the payload's session ID is the tool-producing session's
	// own identity (producing_session_id is retired).
	data, err := json.Marshal(startF)
	if err != nil {
		logsafeError("ws: marshal tool_call_start for hub failed", "session_id", startSID, "error", err)
		return
	}
	h.hubPublishMetaAlsoTo(startSID, string(generated.WsFrameTypeToolCallStart),
		hubFrameMeta{kind: hubKindToolStart, key: string(p.ToolCallID), turnID: evt.Meta.TurnID}, data, nil)
}

func (h *WSHandler) hubToolExecEnd(evt agent.Event) {
	p, ok := evt.Payload.(agent.ToolExecEndPayload)
	if !ok {
		return
	}
	status := "success"
	if p.Cancelled {
		status = "cancelled"
	} else if p.IsError {
		status = "error"
	}
	evtSID := p.SessionID
	if evtSID == "" {
		evtSID = h.hubResolveSessionIDForChat(p.ChatID)
	}
	if evtSID == "" {
		return
	}
	var liveResult any = p.Result
	if p.Cancelled && p.Result == "" {
		liveResult = nil // No admitted output is an explicit null, not fake text.
	}
	var structuredErr string
	if status == "error" {
		if obj, reason, isStructured := parseStructuredToolFailure(p.Result); isStructured {
			liveResult = obj
			structuredErr = reason
		}
	}
	if p.DisplayText != "" {
		liveResult = map[string]any{"display_text": p.DisplayText}
	}
	if liveResult == any(p.Result) && len(p.Result) > InlineToolResultMaxBytes {
		if encoded, merr := json.Marshal(p.Result); merr == nil {
			if sentinel, offloaded := maybeOffloadResult(h.toolStore, evtSID, encoded); offloaded {
				liveResult = sentinel
			}
		}
	}
	resultF := generated.ToolCallResultFrame{
		Type:      string(generated.WsFrameTypeToolCallResult),
		SessionId: evtSID,
		CallId:    string(p.ToolCallID),
		Tool:      p.Tool,
		Result:    liveResult,
		Status:    status,
	}
	resultF.StartedAt, resultF.ActivityDescription = toolFrameDisplayMetadata(p.StartedAt, p.ActivityDescription)
	if p.Duration != 0 {
		dm := int(p.Duration.Milliseconds())
		resultF.DurationMs = &dm
	}
	if p.AgentID != "" {
		aid := p.AgentID
		resultF.AgentId = &aid
	}
	if p.ParentSpawnCallID != "" {
		pc := string(p.ParentSpawnCallID)
		resultF.ParentCallId = &pc
	}
	switch {
	case structuredErr != "":
		se := truncateRunesForFrame(structuredErr, maxLiveErrorChars)
		resultF.Error = &se
	case status == "error" && p.DisplayText == "" && p.Result != "" && liveResult != any(p.Result):
		liveErr := truncateRunesForFrame(p.Result, maxLiveErrorChars)
		resultF.Error = &liveErr
	}
	// ADR-091 D7: the payload's session ID is the tool-producing session's
	// own identity (producing_session_id is retired).
	data, err := json.Marshal(resultF)
	if err != nil {
		logsafeError("ws: marshal tool_call_result for hub failed", "session_id", evtSID, "error", err)
		return
	}
	h.hubPublishMetaAlsoTo(evtSID, string(generated.WsFrameTypeToolCallResult),
		hubFrameMeta{kind: hubKindToolResult, key: string(p.ToolCallID), turnID: evt.Meta.TurnID}, data, nil)
	// chat-links: a successful show_to_user call also sends the live-only
	// open_in_library frame (unsequenced, unjournaled; ws_session_hub_live.go).
	h.hubDeliverOpenInLibrary(evtSID, p)
}

// hubToolExecDenied forwards a denied asked call (#2084, CA ruling
// 2026-12-05 option 1) as the call's one ordinary tool_call_result frame:
// status "error", and as result the exact text the transcript saved for the
// call (agent.DeniedAskResult.Text), so the live chat and a reopened chat
// show the same sentence from one source. A denied call never executes, so
// no tool_exec_end follows and this is the only result frame for it. Every
// other skip (no DeniedAsk) produces no frame, as before.
func (h *WSHandler) hubToolExecDenied(evt agent.Event) {
	p, ok := evt.Payload.(agent.ToolExecSkippedPayload)
	if !ok || p.DeniedAsk == nil {
		return
	}
	d := p.DeniedAsk
	evtSID := d.SessionID
	if evtSID == "" {
		evtSID = h.hubResolveSessionIDForChat(d.ChatID)
	}
	if evtSID == "" {
		return
	}
	resultF := generated.ToolCallResultFrame{
		Type:      string(generated.WsFrameTypeToolCallResult),
		SessionId: evtSID,
		CallId:    string(d.ToolCallID),
		Tool:      p.Tool,
		Result:    d.Text,
		Status:    "error",
	}
	if d.AgentID != "" {
		aid := d.AgentID
		resultF.AgentId = &aid
	}
	if d.ParentSpawnCallID != "" {
		pc := string(d.ParentSpawnCallID)
		resultF.ParentCallId = &pc
	}
	data, err := json.Marshal(resultF)
	if err != nil {
		logsafeError("ws: marshal denied tool_call_result for hub failed", "session_id", evtSID, "error", err)
		return
	}
	h.hubPublishMetaAlsoTo(evtSID, string(generated.WsFrameTypeToolCallResult),
		hubFrameMeta{kind: hubKindToolResult, key: string(d.ToolCallID), turnID: evt.Meta.TurnID}, data, nil)
}

// ---------------------------------------------------------------------
// Rate limit (session-scoped only — global scope stays on the legacy
// per-connection broadcast path, matching BE-DESIGN.md's "not sequenced"
// list) and error
// ---------------------------------------------------------------------

func (h *WSHandler) hubRateLimit(evt agent.Event) {
	p, ok := evt.Payload.(agent.RateLimitPayload)
	if !ok || p.Scope == "global" {
		// Global-scope rate_limit (daily cost cap etc.) is not tied to a
		// session — it stays on the legacy eventForwarder broadcast path,
		// unchanged (BE-DESIGN.md §1.2's "not sequenced" list).
		return
	}
	rateSID := p.SessionID
	if rateSID == "" {
		rateSID = h.hubResolveSessionIDForChat(p.ChatID)
	}
	if rateSID == "" {
		return
	}
	rateF := generated.RateLimitFrame{
		Type:              string(generated.WsFrameTypeRateLimit),
		SessionId:         rateSID,
		Scope:             p.Scope,
		Resource:          p.Resource,
		PolicyRule:        p.PolicyRule,
		RetryAfterSeconds: p.RetryAfterSeconds,
	}
	if p.AgentID != "" {
		aid := p.AgentID
		rateF.AgentId = &aid
	}
	if p.Tool != "" {
		tool := p.Tool
		rateF.Tool = &tool
	}
	data, err := json.Marshal(rateF)
	if err != nil {
		logsafeError("ws: marshal rate_limit for hub failed", "session_id", rateSID, "error", err)
		return
	}
	h.hubPublishAndDeliver(rateSID, string(generated.WsFrameTypeRateLimit), data)
}

func (h *WSHandler) hubError(evt agent.Event) {
	p, ok := evt.Payload.(agent.ErrorPayload)
	if !ok {
		return
	}
	if notice := p.ChatNotice; notice != nil && p.SessionID != "" && notice.SessionId == p.SessionID &&
		notice.Type == string(generated.WsFrameTypeReplayMessage) && notice.Role == "system" && notice.Id != nil && *notice.Id != "" {
		h.hubPublishFrame(p.SessionID, string(generated.WsFrameTypeReplayMessage), *notice, nil)
		return
	}
	// P6 fix round 1 (B1): an async completion saved with status "error" is
	// delivered live as the SAME replay_error frame a reload renders for the
	// entry (entry_id = the saved entry's id) — same exactly-once hub route
	// as the ChatNotice above.
	if errNotice := p.ErrorNotice; errNotice != nil && p.SessionID != "" && errNotice.SessionId == p.SessionID &&
		errNotice.Type == string(generated.WsFrameTypeReplayError) && errNotice.EntryId != "" {
		h.hubPublishFrame(p.SessionID, string(generated.WsFrameTypeReplayError), *errNotice, nil)
		return
	}
	errSID := p.SessionID
	if errSID == "" {
		errSID = h.hubResolveSessionIDForChat(p.ChatID)
	}
	if errSID == "" {
		return
	}
	if p.RefusedInput {
		h.hubRefusedInput(errSID, p)
		return
	}
	// MAJ-001: the agent assembles sentence + facts + flag at WireLLMError;
	// the hub is a thin translator and forwards them untouched (D1: the
	// detail stays the BuildDetail residual).
	wire := agent.WireLLMError(p)
	errF := generated.ErrorFrame{
		Type:      string(generated.WsFrameTypeError),
		SessionId: &errSID,
		Message:   wire.Message,
	}
	errF.Payload = &generated.ErrorPayload{
		LlmError: wire,
	}
	data, err := json.Marshal(errF)
	if err != nil {
		logsafeError("ws: marshal error frame for hub failed", "session_id", errSID, "error", err)
		return
	}
	// A turn-level error stays in the active-turn projection until the
	// turn's done, so a snapshot taken meanwhile still shows it.
	h.hubPublishMetaAlsoTo(errSID, string(generated.WsFrameTypeError),
		hubFrameMeta{
			kind: hubKindItem, key: "error:" + evt.Meta.TurnID + ":" + strconv.FormatInt(evt.Time.UnixNano(), 10),
			turnID: evt.Meta.TurnID,
		},
		data, nil)
}

// hubProviderRetry forwards the fallback chain's per-candidate retry as one
// provider_retry frame (provider-messages spec §7.4, C-8/MAJ-102). C-2/
// MAJ-015: built from the payload's NAMED fields only — LLMRetryPayload.Error
// is log-only and never read here (the sentinel-scan test proves the raw
// error text reaches no field). Finding 3 (round 0): error_code is set to
// the ACTUAL classified code — reason "rate_limit" maps to "rate_limited",
// anything else passes through as-is.
func (h *WSHandler) hubProviderRetry(evt agent.Event) {
	p, ok := evt.Payload.(agent.LLMRetryPayload)
	if !ok {
		return
	}
	sid := p.SessionID
	if sid == "" {
		sid = h.hubResolveSessionIDForChat(evt.Meta.SessionKey)
	}
	if sid == "" {
		return
	}
	frame := generated.ProviderRetryFrame{
		Type:     string(generated.WsFrameTypeProviderRetry),
		TurnId:   evt.Meta.TurnID,
		Provider: p.Provider,
		Model:    p.Model,
		// json.Marshal renders time.Time as RFC3339Nano in the time's own
		// location — Format(RFC3339Nano) is byte-identical to that, so the
		// frame strings match what a decoder of the marshaled payload sees.
		SentAt:            p.SentAt.Format(time.RFC3339Nano),
		RetryAt:           p.RetryAt.Format(time.RFC3339Nano),
		RetryAfterSeconds: retryAfterSeconds(p.SentAt, p.RetryAt),
		Attempt:           p.Attempt,
		MaxAttempts:       p.MaxAttempts,
		ErrorCode:         providerRetryErrorCode(p.Reason),
		// Notifications spec §7.4: the cause sentence the agent assembled.
		Text: p.FrameText(),
	}
	// Gate finding F3 / spec section 2 (MAJ-108): the retry frame registers
	// as a projection item under a stable per-turn key - a newer retry for
	// the same turn replaces the item's frame (the rebuild shows only the
	// pending attempt), and the item leaves with the turn (forgetTurn at
	// TurnEnd). Empty-meta publishing never registered the retry with the
	// projection, so a mid-retry snapshot/rebuild showed a turn with no
	// visible retry. #1537: a helper turn's retry goes to the helper's chat
	// and, named, to the top chat (ws_helper_notices.go).
	h.hubPublishProviderNotice(string(generated.WsFrameTypeProviderRetry), evt, sid, p.ChildSessionID, false,
		func(sessionID string, child, agentID *string) ([]byte, error) {
			copyFrame := frame
			copyFrame.SessionId, copyFrame.ChildSessionId, copyFrame.AgentId = sessionID, child, agentID
			return json.Marshal(copyFrame)
		})
}

// providerRetryErrorCode maps the retry payload's reason to the frame's
// error_code (Finding 3): "rate_limit" → "rate_limited"; the agent loop's
// timeout retry "timeout" → "no_response" (issue #1664 B5: the call sent no
// response in time); any other reason ("empty_reply" included) passes
// through unchanged.
func providerRetryErrorCode(reason string) string {
	switch reason {
	case "rate_limit":
		return "rate_limited"
	case "timeout":
		return "no_response"
	}
	return reason
}

// retryAfterSeconds is the frame's whole-second wait, at least 1 (the
// contract's minimum): the loop's timeout backoff can be under a second
// (500 ms floor), which truncation would send as 0.
func retryAfterSeconds(sentAt, retryAt time.Time) int {
	secs := int(retryAt.Sub(sentAt).Seconds())
	if secs < 1 {
		return 1
	}
	return secs
}

// hubProviderFallback forwards the fallback-answered event as one
// provider_fallback frame (provider-messages spec §7.4, MIN-102/MIN-103).
// C-18: the cooldown-skip fallback path emits the same event, so the frame
// and the transcript note cover both paths.
func (h *WSHandler) hubProviderFallback(evt agent.Event) {
	p, ok := evt.Payload.(agent.ProviderFallbackPayload)
	if !ok {
		return
	}
	sid := p.SessionID
	if sid == "" {
		sid = h.hubResolveSessionIDForChat(evt.Meta.SessionKey)
	}
	if sid == "" {
		return
	}
	turnID := evt.Meta.TurnID
	if p.TurnID != "" {
		turnID = p.TurnID
	}
	frame := generated.ProviderFallbackFrame{
		Type:             string(generated.WsFrameTypeProviderFallback),
		SessionId:        sid,
		TurnId:           turnID,
		AnsweredModel:    p.AnsweredModel,
		UnavailableModel: p.UnavailableModel,
		UnavailableCode:  p.UnavailableCode,
		// Notifications spec §11.4 item 3: byte-identical to the saved note.
		Text: p.Text,
	}
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal provider_fallback for hub failed", "session_id", sid, "error", err)
		return
	}
	// Gate finding F3 / spec section 2 (MAJ-108): same registration as the
	// retry - the fallback frame is a per-turn item under a stable key,
	// replaced by a newer fallback for the same turn and cleared with the
	// turn.
	h.hubPublishMetaAlsoTo(sid, string(generated.WsFrameTypeProviderFallback), hubFrameMeta{
		kind:   hubKindItem,
		key:    "provider_fallback:" + turnID,
		turnID: turnID,
	}, data, nil)
}

// hubUserMessagePersisted forwards a scheduled/heartbeat run's persisted
// prompt (#1442) as one user_message frame: the same frame shape, id and
// echo semantics as the interactive publishUserMessage (both build through
// buildUserMessageFrame), published after the transcript append (the emit
// site's rule) and delivered only to the viewers bound to the payload's
// session. There is no alsoTo connection: a scheduled run has no
// originating tab. It deliberately skips rememberAcceptedMessage, which is
// interactive client_message_id retry/dedupe state a scheduled prompt has
// no part in.
func (h *WSHandler) hubUserMessagePersisted(evt agent.Event) {
	p, ok := evt.Payload.(agent.UserMessagePersistedPayload)
	if !ok {
		logsafeError("ws: user_message_persisted event with unexpected payload; prompt not shown live",
			"session_key", evt.Meta.SessionKey, "payload_type", fmt.Sprintf("%T", evt.Payload))
		return
	}
	if p.SessionID == "" {
		logsafeError("ws: user_message_persisted event without a session id; prompt not shown live",
			"session_key", evt.Meta.SessionKey, "entry_id", p.Entry.ID)
		return
	}
	data, err := json.Marshal(buildUserMessageFrame(p.SessionID, p.Entry))
	if err != nil {
		logsafeError("ws: marshal user_message for hub failed", "session_id", p.SessionID, "error", err)
		return
	}
	h.hubPublishAndDeliver(p.SessionID, string(generated.WsFrameTypeUserMessage), data)
}

// ---------------------------------------------------------------------
// Tool result projection
// ---------------------------------------------------------------------

func (h *WSHandler) hubToolResultProjection(evt agent.Event) {
	p, ok := evt.Payload.(agent.ToolResultProjectionPayload)
	if !ok {
		return
	}
	projSID := p.SessionID
	if projSID == "" {
		projSID = h.hubResolveSessionIDForChat(p.ChatID)
	}
	if projSID == "" {
		return
	}
	projF := generated.ToolResultProjectionFrame{
		Type:         string(generated.WsFrameTypeToolResultProjection),
		SessionId:    projSID,
		ToolCallId:   string(p.ToolCallID),
		ArchiveLine:  p.ArchiveLine,
		ContentState: p.ContentState,
	}
	if p.Mark != "" {
		mark := p.Mark
		projF.Mark = &mark
	}
	// ADR-091 D7: the payload's session ID is the projection-producing
	// session's own identity (producing_session_id is retired).
	data, err := json.Marshal(projF)
	if err != nil {
		logsafeError("ws: marshal tool_result_projection for hub failed", "session_id", projSID, "error", err)
		return
	}
	h.hubPublishAndDeliver(projSID, string(generated.WsFrameTypeToolResultProjection), data)
}

// ---------------------------------------------------------------------
// goal_status, goal_outcome, judge_verdict, loop_status: sequenced for the
// session's own connections, unsequenced broadcast to every other
// connection (BE-DESIGN.md §1.4).
// ---------------------------------------------------------------------

func (h *WSHandler) hubGoalStatusChanged(evt agent.Event) {
	p, ok := evt.Payload.(agent.GoalStatusChangedPayload)
	if !ok {
		return
	}
	if p.ChatNotice != nil {
		h.hubPublishFrame(p.ChatNotice.SessionId, string(generated.WsFrameTypeReplayMessage), *p.ChatNotice, nil)
	}
	goalF := generated.GoalStatusFrame{
		Type:         string(generated.WsFrameTypeGoalStatus),
		SessionId:    p.SessionID,
		Condition:    p.Condition,
		Round:        p.Round,
		MaxRounds:    p.MaxRounds,
		LatestReason: p.LatestReason,
		ActiveLoops:  p.ActiveLoops,
		Cap:          p.Cap,
		State:        p.State,
	}
	if p.GoalID != "" {
		gid := p.GoalID
		goalF.GoalId = &gid
	}
	setGoalStatusCriteria(&goalF, p.Criteria)
	if p.Definition != "" {
		def := p.Definition
		goalF.Definition = &def
	}
	setGoalStatusDoD(&goalF, p.DoD)
	data, err := json.Marshal(goalF)
	if err != nil {
		logsafeError("ws: marshal goal_status for hub failed", "session_id", p.SessionID, "error", err)
		return
	}
	h.hubBroadcastWithSequencedCopy(p.SessionID, string(generated.WsFrameTypeGoalStatus), data)
}

func (h *WSHandler) hubGoalOutcome(evt agent.Event) {
	p, ok := evt.Payload.(agent.GoalOutcomePayload)
	if !ok {
		return
	}
	frame := goalOutcomeFrame(p.SessionID, p.MessageID, p.Outcome)
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal goal_outcome for hub failed", "session_id", p.SessionID, "error", err)
		return
	}
	h.hubBroadcastWithSequencedCopy(p.SessionID, string(generated.WsFrameTypeGoalOutcome), data)
}

func (h *WSHandler) hubJudgeVerdict(evt agent.Event) {
	p, ok := evt.Payload.(agent.JudgeVerdictPayload)
	if !ok {
		return
	}
	frame := toJudgeVerdictFrame(p.SessionID, p.Verdict)
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal judge_verdict for hub failed", "session_id", p.SessionID, "error", err)
		return
	}
	// p.SessionID may be "" for a scope=plan verdict (never emitted today) —
	// hubBroadcastWithSequencedCopy's own empty-sessionID handling degrades
	// to "everyone gets the plain frame", matching pre-#823 behavior.
	h.hubBroadcastWithSequencedCopy(p.SessionID, string(generated.WsFrameTypeJudgeVerdict), data)
}

func (h *WSHandler) hubLoopStatusChanged(evt agent.Event) {
	p, ok := evt.Payload.(agent.LoopStatusChangedPayload)
	if !ok {
		return
	}
	loopF := generated.LoopStatusFrame{
		Type:      string(generated.WsFrameTypeLoopStatus),
		SessionId: p.SessionID,
		Mode:      p.Mode,
		Run:       p.Run,
		MaxRuns:   p.MaxRuns,
		State:     p.State,
	}
	if p.NextDelay != nil {
		nd := int64(*p.NextDelay)
		loopF.NextDelay = &nd
	}
	data, err := json.Marshal(loopF)
	if err != nil {
		logsafeError("ws: marshal loop_status for hub failed", "session_id", p.SessionID, "error", err)
		return
	}
	h.hubBroadcastWithSequencedCopy(p.SessionID, string(generated.WsFrameTypeLoopStatus), data)
}

// hubTurnEnd forgets a finished turn's projection items in every hub it left
// them in, unless a web streamer holds that session's live-stream claim for
// the turn — that turn is closed by its own `done`, published after TurnEnd
// once its answer is persisted (merge-review F1). A turn with no web
// streamer (an ADR-091 steered child — the launcher gives it no channel — or
// a Telegram/system task session) never publishes a done, so without this
// its tool cards stayed in the projection forever and pinned the hub against
// idle eviction. Everything it published is already persisted by the time
// the turn ends (tool calls on completion, errors and media as transcript
// entries), so a later snapshot's transcript read covers it. Emits no frame
// and never touches spans (ADR-091: a child outlives its parent's turn).
func (h *WSHandler) hubTurnEnd(evt agent.Event) {
	turnID := evt.Meta.TurnID
	if turnID == "" || h.hubs == nil {
		return
	}
	for _, sid := range h.hubs.takeTurnSessions(turnID) {
		if v, ok := h.streamOwners.Load(sid); ok {
			if claim, ok := v.(streamOwnerClaim); ok && claim.turnID == turnID {
				continue
			}
		}
		if hub := h.hubs.lookup(sid); hub != nil {
			hub.forgetTurn(turnID)
		}
	}
	// #1537 FR-012: a helper turn that left a named notice in its top chat
	// clears it there with exactly one sequenced provider_status `ended`.
	h.hubHelperNoticeEnded(turnID)
}
