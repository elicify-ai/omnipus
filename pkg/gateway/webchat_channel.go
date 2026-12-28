// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/media"
)

// webchatChannel implements channels.Channel so the channel Manager can route
// outbound messages back to WebSocket clients. Without this, the Manager's
// dispatch loop logs "Unknown channel for outbound message" and drops responses.
//
// When streaming is active (via WSHandler's GetStreamer → wsStreamer), tokens
// are delivered incrementally and Finalize sends the "done" frame. In that case,
// Send() is a no-op to avoid duplicating the response.
type webchatChannel struct {
	wsHandler *WSHandler

	// streamed tracks chatIDs where wsStreamer.Finalize has already delivered
	// the response. Send() skips these to avoid duplication.
	mu       sync.Mutex
	streamed map[string]bool

	// turnIdentity carries the turn_id/message_id of the MOST RECENT turn a
	// wsStreamer finalized for a given chatID, recorded by
	// wsStreamerFinalize.publishDone (websocket_streamer.go) immediately
	// before it decides whether to markStreamed. Send's fallback path
	// (below) consumes it so a frame built directly here — bypassing the
	// streamer's own Update/Finalize, which already stamp TurnId/MessageId
	// — still carries the SAME identity a live frame would have, instead of
	// a nil turn_id/message_id. Populated for every non-shadow Finalize,
	// including the cases markStreamed itself skips (a distinct terminal
	// notice after already-persisted narration; a turn that streamed no
	// tokens at all) — exactly the cases whose delivery actually falls
	// through to Send().
	turnIdentity map[string]turnIdentity
}

// turnIdentity is the (turn, durable message) identity pair a wsStreamer
// recorded for its chatID at Finalize — see webchatChannel.turnIdentity's
// doc comment.
type turnIdentity struct {
	turnID    string
	messageID string
}

// stampFrame sets *turnID/*messageID from id, mirroring exactly what a live
// wsStreamer.Update/Finalize call stamps on TokenFrame/DoneFrame
// (websocket_streamer.go) — leaves a pointer nil (the generated frame's
// "absent" wire representation) when the corresponding id is empty.
func (id turnIdentity) stampFrame(turnID, messageID **string) {
	if id.turnID != "" {
		t := id.turnID
		*turnID = &t
	}
	if id.messageID != "" {
		m := id.messageID
		*messageID = &m
	}
}

func newWebchatChannel(wsHandler *WSHandler) *webchatChannel {
	return &webchatChannel{
		wsHandler:    wsHandler,
		streamed:     make(map[string]bool),
		turnIdentity: make(map[string]turnIdentity),
	}
}

func (c *webchatChannel) markStreamed(chatID string) {
	c.mu.Lock()
	c.streamed[chatID] = true
	c.mu.Unlock()
}

// recordTurnIdentity stashes the turn/message identity of the turn a
// wsStreamer just finalized for chatID, for a subsequent Send() fallback
// delivery to consume. A no-op when both ids are empty (nothing useful to
// hand a later fallback frame).
func (c *webchatChannel) recordTurnIdentity(chatID, turnID, messageID string) {
	if turnID == "" && messageID == "" {
		return
	}
	c.mu.Lock()
	c.turnIdentity[chatID] = turnIdentity{turnID: turnID, messageID: messageID}
	c.mu.Unlock()
}

// consumeTurnIdentity returns and clears the most recently recorded turn
// identity for chatID, so a later unrelated turn never inherits a stale id.
func (c *webchatChannel) consumeTurnIdentity(chatID string) turnIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.turnIdentity[chatID]
	delete(c.turnIdentity, chatID)
	return id
}

func (c *webchatChannel) Name() string { return "webchat" }

func (c *webchatChannel) Start(_ context.Context) error         { return nil }
func (c *webchatChannel) Stop(_ context.Context) error          { return nil }
func (c *webchatChannel) IsRunning() bool                       { return true }
func (c *webchatChannel) IsAllowed(_ string) bool               { return true }
func (c *webchatChannel) IsAllowedSender(_ bus.SenderInfo) bool { return true }

// consumeStreamedState consumes the chat's streamed-flag bookkeeping exactly
// as the ordinary Send path does — the flag and, when it was set, the stale
// recorded turn identity (#1857 X1) — and reports whether a flag was set.
// Used by the async-feedback markers (P6 fix round 1, B2/B3): a completion
// delivered as a system replay row still owns this bookkeeping, and a
// fallback completion must not be swallowed by a stale flag.
func (c *webchatChannel) consumeStreamedState(chatID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	alreadyStreamed := c.streamed[chatID]
	delete(c.streamed, chatID) // consume the flag
	if alreadyStreamed {
		delete(c.turnIdentity, chatID)
	}
	return alreadyStreamed
}

// Send delivers an outbound message to the WebSocket client.
// If the response was already delivered via streaming (wsStreamer), this is a no-op.
func (c *webchatChannel) Send(_ context.Context, msg bus.OutboundMessage) error {
	// A progress sentence is not an assistant response or turn completion.
	// Transport retries stay unannounced in webchat (provider-messages MIN-001).
	// Return before consuming either real-completion bookkeeping slot.
	if msg.ProgressNotice {
		return nil
	}
	// A chat system entry the producer already saved (#2043 HO-14: the
	// redirect's "Stopped. Your instruction was not run."). It is not a
	// turn's reply, so it consumes neither bookkeeping slot, and it goes out
	// as the saved entry, never as tokens: after a Stop the SPA discards
	// tokens that would land on the interrupted bubble.
	if msg.SystemEntry != nil {
		c.sendSystemEntry(msg)
		return nil
	}

	// P6 fix round 1 (B2): an async completion whose text was already
	// persisted and delivered live as a system replay row. Unlike a progress
	// notice this IS a real completion, so it consumes the real-completion
	// bookkeeping exactly as the ordinary Send path below would — the stale
	// streamed flag and any recorded turn identity are cleared — but the text
	// itself must not also arrive as assistant token/done.
	if msg.AsyncFeedbackLiveNotice {
		c.consumeStreamedState(msg.ChatID)
		return nil
	}

	// P6 fix round 1 (B3): the completion's transcript persistence FAILED, so
	// this ordinary outbound text is the completion's only delivery. Consume
	// any stale streamed flag (and stale identity) first so the ordinary
	// delivery below actually reaches the user.
	if msg.AsyncFeedbackFallback {
		c.consumeStreamedState(msg.ChatID)
	}

	c.mu.Lock()
	alreadyStreamed := c.streamed[msg.ChatID]
	delete(c.streamed, msg.ChatID) // consume the flag
	if alreadyStreamed {
		// #1857 X1 fix B: the streamed turn's identity was recorded for a
		// fallback that is not happening. Consume it with the flag, or a
		// later turn with no streamer (a refusal before any stream) would
		// stamp this turn's ids on its own frames and the SPA would drop
		// them as late tokens of the finished bubble.
		delete(c.turnIdentity, msg.ChatID)
	}
	c.mu.Unlock()

	if alreadyStreamed {
		slog.Debug("webchat: skipping Send — response already delivered via streaming", "chat_id", msg.ChatID)
		return nil
	}

	// This delivery bypasses the streamer's own Update/Finalize — the one
	// place that normally stamps TurnId/MessageId on a live frame — so pull
	// whatever identity the turn's streamer recorded for this chatID (see
	// turnIdentity's doc comment) and stamp it here instead. Empty when no
	// streamer ever ran for this chatID (e.g. a non-webchat-turn producer),
	// in which case the frame carries no identity, exactly as before.
	identity := c.consumeTurnIdentity(msg.ChatID)

	sid, origin := c.resolveOutbound(msg.ChatID, msg.SessionID)
	if sid == "" {
		// No session to number against: the only possible viewer is the
		// originating connection itself (if it is still open).
		if origin != nil {
			if msg.Content != "" {
				tokenFrame := generated.TokenFrame{
					Type:    string(generated.WsFrameTypeToken),
					Content: msg.Content,
				}
				identity.stampFrame(&tokenFrame.TurnId, &tokenFrame.MessageId)
				sendConnGenFrame(origin, string(generated.WsFrameTypeToken), tokenFrame)
			}
			doneFrame := generated.DoneFrame{
				Type: string(generated.WsFrameTypeDone),
			}
			identity.stampFrame(&doneFrame.TurnId, &doneFrame.MessageId)
			sendConnGenFrame(origin, string(generated.WsFrameTypeDone), doneFrame)
		}
		return nil
	}

	// #823 (BE-DESIGN.md §1.2, H17): a turn with no streamed text still gets
	// a numbered token + done through the session hub, delivered to every
	// tab bound to the session and journaled for a tab that attaches later.
	// ADR-082 D6/FR-012: zero bound connections is not a failure — the
	// content is durable in the transcript and in the journal.
	if msg.Content != "" {
		tokenFrame := generated.TokenFrame{
			Type:      string(generated.WsFrameTypeToken),
			Content:   msg.Content,
			SessionId: sid,
		}
		identity.stampFrame(&tokenFrame.TurnId, &tokenFrame.MessageId)
		c.wsHandler.hubPublishFrameMeta(sid, string(generated.WsFrameTypeToken), hubFrameMeta{
			kind: hubKindToken, content: msg.Content,
		}, tokenFrame)
	}
	doneFrame := generated.DoneFrame{
		Type:      string(generated.WsFrameTypeDone),
		SessionId: sid,
	}
	identity.stampFrame(&doneFrame.TurnId, &doneFrame.MessageId)
	c.wsHandler.hubPublishFrameMeta(sid, string(generated.WsFrameTypeDone), hubFrameMeta{kind: hubKindDone}, doneFrame)
	return nil
}

// sendSystemEntry delivers an already-saved chat system entry
// (bus.OutboundMessage.SystemEntry) as the replay_message frame a reload
// would show for it: through the session hub to every tab bound to the
// session (and journaled), or, with no session to number against, to the
// chat's own connection only.
func (c *webchatChannel) sendSystemEntry(msg bus.OutboundMessage) {
	id := msg.SystemEntry.ID
	stamp := msg.SystemEntry.Timestamp.UTC().Format(time.RFC3339Nano)
	sid, origin := c.resolveOutbound(msg.ChatID, msg.SessionID)
	frame := generated.ReplayMessageFrame{
		Type: string(generated.WsFrameTypeReplayMessage), SessionId: sid,
		Role: "system", Content: msg.Content, Id: &id, Timestamp: &stamp,
	}
	if sid != "" {
		c.wsHandler.hubPublishFrame(sid, string(generated.WsFrameTypeReplayMessage), frame, nil)
		return
	}
	if origin != nil {
		sendConnGenFrame(origin, string(generated.WsFrameTypeReplayMessage), frame)
		return
	}
	slog.Warn("webchat: a saved system entry had no session or connection to reach; it shows after a reload",
		"chat_id", msg.ChatID, "entry_id", id)
}

// resolveOutbound returns the session an outbound message belongs to (its
// own session id, else the one its chat id is bound to) and the chat's own
// connection, if it is still open.
func (c *webchatChannel) resolveOutbound(chatID, sessionID string) (string, *wsConn) {
	c.wsHandler.mu.Lock()
	defer c.wsHandler.mu.Unlock()
	sid := sessionID
	if sid == "" {
		sid = c.wsHandler.sessionIDs[chatID]
	}
	return sid, c.wsHandler.sessions[chatID]
}

func mediaRefURL(ref string) string {
	if strings.HasPrefix(ref, media.WorkspaceRefPrefix) {
		return "/api/v1/media/workspace/" + strings.TrimPrefix(ref, media.WorkspaceRefPrefix)
	}
	return "/api/v1/media/" + strings.TrimPrefix(ref, "media://")
}

// SendMedia delivers media attachments to the WebSocket client.
// Implements channels.MediaSender so the channel manager can route
// OutboundMediaMessage to the webchat channel.
//
// [ADR-082 review CR7] It reaches every connection bound to the message's
// session (a second tab, or the same tab reconnected under a new chat id) —
// #823: through one numbered publish in the session hub — and, matching
// Send's ADR-082 D6 semantics, returns nil rather than ErrSendFailed when
// nobody is watching: the caller (the agent loop's tool-media delivery)
// treats an error as fatal and would otherwise discard toolResult.Media, so
// the attachment would be lost from the transcript too.
func (c *webchatChannel) SendMedia(ctx context.Context, msg bus.OutboundMediaMessage) error {
	group := msg.Presentation == previewPresentationPageThumbnails
	if len(msg.Parts) == 0 && !group {
		slog.Warn("webchat: SendMedia called with empty parts — skipping", "chat_id", msg.ChatID)
		return nil
	}

	sid, origin := c.resolveOutbound(msg.ChatID, msg.SessionID)

	// chat-links FR-021 (live half): a sent file in this turn's workspace
	// Library carries library_ref, so the card can offer "Open in Library".
	var mediaStore media.MediaStore
	if c.wsHandler != nil && c.wsHandler.agentLoop != nil {
		mediaStore = c.wsHandler.agentLoop.GetMediaStore()
	}

	parts := make([]generated.MediaPart, 0, len(msg.Parts))
	for _, p := range msg.Parts {
		if !strings.HasPrefix(p.Ref, "media://") {
			slog.Warn("webchat: media part has unexpected ref scheme — skipping",
				"chat_id", msg.ChatID, "ref", p.Ref)
			continue
		}
		part := generated.MediaPart{
			Type:        p.Type,
			Url:         mediaRefURL(p.Ref),
			Filename:    p.Filename,
			ContentType: p.ContentType,
		}
		if p.Caption != "" {
			caption := p.Caption
			part.Caption = &caption
		}
		if p.PageNumber > 0 {
			page := p.PageNumber
			part.PageNumber = &page
		}
		part.LibraryRef = libraryRefForMedia(mediaStore, c.wsHandler.home, p.Ref, msg.WorkspaceID)
		parts = append(parts, part)
	}
	if group {
		return c.sendPreviewGroup(msg, parts, isPreviewRetryPublish(ctx))
	}
	if len(parts) == 0 {
		return fmt.Errorf(
			"webchat: all %d media parts had invalid refs — nothing sent for chat %s",
			len(msg.Parts),
			msg.ChatID,
		)
	}

	slog.Debug("webchat: sending media frame", "chat_id", msg.ChatID, "session_id", sid, "parts", len(parts))

	frame := generated.MediaFrame{
		Type:      string(generated.WsFrameTypeMedia),
		SessionId: sid,
		Parts:     parts,
	}
	if msg.ToolCallID != "" {
		frame.ToolCallId = &msg.ToolCallID // a created picture names its call (#2310)
	}
	if sid == "" {
		// No session to number against: only the originating connection.
		if origin != nil {
			sendConnGenFrame(origin, string(generated.WsFrameTypeMedia), frame)
		}
		return nil
	}
	// #823: published once through the session hub — every bound tab gets
	// it; a tab that attaches later gets it from the journal (or, until the
	// turn's done, from the active-turn projection). ADR-082 D6/CR7: no bound
	// connection is not a failure — the media refs stay durable.
	c.wsHandler.hubPublishFrameMeta(sid, string(generated.WsFrameTypeMedia), hubFrameMeta{
		kind: hubKindItem, key: "media:" + parts[0].Url + ":" + strconv.Itoa(len(parts)),
	}, frame)
	return nil
}

// sendPreviewGroup publishes one preview_document thumbnail group
// (office-preview spec §5.2), the same projection replay builds
// (replay.go::buildMediaFrame): empty parts only for an unavailable
// preview.
//
// retry marks a Retry result (rest_preview_retry.go), published after the
// chat record was settled, so the group's projected frame must hold what is
// saved. Only a successful Retry is saved: its frame replaces the earlier
// one (SFH-01: an obsolete unavailable group outlived a saved Retry, and a
// call outside the snapshot's history page got no group at all). An
// unavailable Retry result (rendering failed, or the pages could not be
// saved) leaves the saved record unchanged, so the earlier frame stays and
// this one goes to the journal only, for an incremental catch-up (B07: an
// unsaved Retry's pages must not come back in a snapshot). A group whose
// call is on the snapshot's history page comes from that page and its
// projected copy is skipped (ws_hub_projection.go::projectionFrames, B06).
// A saved Retry's item is marked savedOnly (#2017): the settled record is
// durable, so it is not unfinished turn state — it never pins the hub
// against idle eviction, and a reconnecting client still rebuilds the group
// from the transcript (or this projection copy) as before.
func (c *webchatChannel) sendPreviewGroup(msg bus.OutboundMediaMessage, parts []generated.MediaPart, retry bool) error {
	if len(parts) == 0 && (msg.Preview == nil || msg.Preview.Outcome != previewOutcomeUnavailable) {
		return fmt.Errorf("webchat: preview group for tool call %s has no stored thumbnails and is not marked unavailable", msg.ToolCallID)
	}
	sid, origin := c.resolveOutbound(msg.ChatID, msg.SessionID)
	id := msg.ToolCallID
	presentation := previewPresentationPageThumbnails
	frame := generated.MediaFrame{
		Type:         string(generated.WsFrameTypeMedia),
		SessionId:    sid,
		Parts:        parts,
		ToolCallId:   &id,
		Presentation: &presentation,
		Preview:      msg.Preview,
	}
	if sid == "" {
		if origin != nil {
			sendConnGenFrame(origin, string(generated.WsFrameTypeMedia), frame)
		}
		return nil
	}
	meta := hubFrameMeta{kind: hubKindItem, key: previewItemKey(id)}
	if retry && (msg.Preview == nil || msg.Preview.Outcome == previewOutcomeUnavailable) {
		meta = hubFrameMeta{kind: hubKindOther}
	} else if retry {
		// #2017: a saved Retry's group is durable — the settled chat record
		// reaches every snapshot's replay, so the projected copy exists only
		// for clients already bound (B06/B07). active() ignores it and the
		// idle sweep may evict the hub.
		meta.savedOnly = true
	}
	c.wsHandler.hubPublishFrameMeta(sid, string(generated.WsFrameTypeMedia), meta, frame)
	return nil
}
