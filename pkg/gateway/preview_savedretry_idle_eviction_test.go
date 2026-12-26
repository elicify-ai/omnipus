// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// #2017: a saved preview Retry must not keep an idle chat's session hub
// alive until that chat's next turn. Oracles from the issue, never from the
// code:
//   - After a turn has finished and a successful (saved) Retry published its
//     group, an idle chat's hub — no bound connection, nothing in flight —
//     must be evicted by the idle sweep. Retry starts no model turn, so no
//     later done would ever clear its projection item.
//   - The control the issue demands: a hub with an unfinished turn must
//     still NOT be evicted, and the ORIGINAL preview group published during
//     a live turn must not be reclassified — an unsaved, in-turn item keeps
//     pinning the hub exactly as before.
//   - The saved Retry item is durable: a reconnecting client must still
//     receive the saved group in its snapshot catch-up. Nothing in this
//     change may remove it from what a client sees.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// retryPreviewParts builds the generated page-thumbnail parts a successful
// Retry delivers (office-preview spec §5.2: parts in page order).
func retryPreviewParts() []generated.MediaPart {
	page := 1
	return []generated.MediaPart{{
		Type:        "image",
		Url:         "/api/v1/media/page-1.png",
		Filename:    "report.docx",
		ContentType: "image/png",
		PageNumber:  &page,
	}}
}

// publishRetryGroup drives the real production publish path for a Retry
// result: webchatChannel.sendPreviewGroup with the Retry mark. outcome is
// "complete" for a saved Retry, "unavailable" for a failed one.
func publishRetryGroup(t *testing.T, ch *webchatChannel, sessionID, callID, outcome string, retry bool) {
	t.Helper()
	parts := retryPreviewParts()
	record := &generated.MediaPreview{SourceName: "report.docx", Outcome: outcome}
	if outcome == previewOutcomeUnavailable {
		reason := "renderer_failed"
		record.UnavailableReason = &reason
	}
	msg := bus.OutboundMediaMessage{
		Channel:      previewWebChannel,
		SessionID:    sessionID,
		ToolCallID:   callID,
		Presentation: previewPresentationPageThumbnails,
		Preview:      record,
	}
	require.NoError(t, ch.sendPreviewGroup(msg, parts, retry))
}

// publishFinishedTurn reproduces the issue's step 1: the turn's final done
// went out, so the projection holds nothing of that turn any more.
// publishMeta takes the hub lock itself — it must be called unheld.
func publishFinishedTurn(t *testing.T, h *WSHandler, sessionID string) {
	t.Helper()
	hub := h.hubs.getOrCreate(sessionID)
	hub.publishMeta(hubFrameMeta{kind: hubKindDone}, []byte(`{"type":"done"}`))
}

// publishUnfinishedToolCall starts a tool call and never publishes its
// result: an unfinished turn whose projection item must pin the hub.
func publishUnfinishedToolCall(h *WSHandler, sessionID, turnID, callID string) {
	h.hubSyncTap(agent.Event{
		Kind: agent.EventKindToolExecStart,
		Meta: agent.EventMeta{TurnID: turnID},
		Payload: agent.ToolExecStartPayload{
			ToolCallID: session.ToolCallID(callID), SessionID: sessionID, Tool: "preview_document",
		},
	})
}

// TestPreviewSavedRetry_IdleSweepEvictsHub pins #2017's main claim: a
// completed turn, then a successful saved Retry, then no bound connection —
// the idle sweep must evict the hub instead of pinning it until the chat's
// next turn (or a restart).
func TestPreviewSavedRetry_IdleSweepEvictsHub(t *testing.T) {
	h := makeMinimalHandler()
	const sid = "retry-idle-sess"
	publishFinishedTurn(t, h, sid)

	ch := newWebchatChannel(h)
	publishRetryGroup(t, ch, sid, "retry-call-1", "complete", true)

	hub := h.hubs.lookup(sid)
	require.NotNil(t, hub)
	assert.False(t, hubProjActive(hub),
		"a saved Retry's item is durable (the transcript holds the settled record) — "+
			"it must not report unfinished work that pins the hub against idle eviction")
	ageHub(hub)
	assert.Equal(t, []string{sid}, h.hubs.evictIdle(time.Now()),
		"the idle chat's hub must be evicted after a saved Retry (#2017)")
}

// TestPreviewSavedRetry_UnfinishedTurnStillPinsHub is the issue's control:
// with a tool call still running, the hub must stay — even though a saved
// Retry item (which alone would no longer pin it) is also present.
func TestPreviewSavedRetry_UnfinishedTurnStillPinsHub(t *testing.T) {
	h := makeMinimalHandler()
	const sid = "retry-turn-sess"
	publishFinishedTurn(t, h, sid)

	ch := newWebchatChannel(h)
	publishRetryGroup(t, ch, sid, "retry-call-2", "complete", true)

	// A NEW turn is now in flight: its preview_document call started, no
	// result yet.
	publishUnfinishedToolCall(h, sid, "turn-2", "live-call-2")

	hub := h.hubs.lookup(sid)
	require.NotNil(t, hub)
	assert.True(t, hubProjActive(hub), "the running tool call is unfinished work")
	ageHub(hub)
	assert.Empty(t, h.hubs.evictIdle(time.Now()),
		"a hub with an unfinished turn must never be evicted, saved Retry item or not")
}

// TestPreviewSavedRetry_LiveOriginalItemStillPinsHub pins the issue's "do
// not reclassify an unfinished original item": the preview group published
// during a LIVE turn (no done yet) is not durable-only — until that turn's
// done, it keeps pinning the hub exactly as before #2017's fix.
func TestPreviewSavedRetry_LiveOriginalItemStillPinsHub(t *testing.T) {
	h := makeMinimalHandler()
	const sid = "retry-live-sess"

	ch := newWebchatChannel(h)
	publishRetryGroup(t, ch, sid, "live-call-3", "complete", false)

	hub := h.hubs.lookup(sid)
	require.NotNil(t, hub)
	assert.True(t, hubProjActive(hub),
		"the live turn's original preview item is not yet covered by a done — it must not be treated as durable-only")
	ageHub(hub)
	assert.Empty(t, h.hubs.evictIdle(time.Now()),
		"an in-turn preview group keeps the hub alive until its turn's done")
}

// TestPreviewSavedRetry_ReconnectingClientStillGetsTheItem pins the issue's
// durability expectation: the saved Retry item must survive in the
// projection a reconnecting client's snapshot catch-up reads — the fix may
// only change the eviction gate, never what a client sees.
func TestPreviewSavedRetry_ReconnectingClientStillGetsTheItem(t *testing.T) {
	h := makeMinimalHandler()
	const sid = "retry-reconnect-sess"
	publishFinishedTurn(t, h, sid)

	ch := newWebchatChannel(h)
	publishRetryGroup(t, ch, sid, "retry-call-4", "complete", true)

	hub := h.hubs.lookup(sid)
	require.NotNil(t, hub)
	conn := newFakeHubConn("reconnect")
	res := hub.bind(conn, nil, nil, h.hubs.bootID) // no cursor: snapshot rebuild
	hub.unbind(conn)
	require.False(t, res.Servable)

	frames := projectionFrames(sid, res.Proj, map[string]bool{})
	require.NotEmpty(t, frames, "the saved Retry group must reach a reconnecting client's snapshot")
	var group generated.MediaFrame
	require.NoError(t, json.Unmarshal(frames[0], &group))
	require.NotNil(t, group.ToolCallId)
	assert.Equal(t, "retry-call-4", *group.ToolCallId)
	require.NotNil(t, group.Presentation)
	assert.Equal(t, previewPresentationPageThumbnails, *group.Presentation)
	require.NotNil(t, group.Preview)
	assert.Equal(t, "complete", group.Preview.Outcome)
	require.Len(t, group.Parts, 1, "the saved pages must still be delivered")
}
