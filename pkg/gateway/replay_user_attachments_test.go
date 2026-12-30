package gateway

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ReplayMessageFrame.yaml:13-35 identifies the replayed message. The optional
// attachments follow UserMessageFrame.yaml:48-52 and Attachment.yaml:3-30;
// Messages use the same list in Message.yaml:191-195.
func TestReplayUserAttachments(t *testing.T) {
	t.Run("ordered_picture_and_pdf", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		entry := appendReplayAttachmentEntry(t, f, "person-files", "user", replayAttachmentPair())
		frames, _ := replayAttachmentSnapshot(t, f, "reload-person-files")
		assertReplayAttachmentList(t, replayAttachmentMessage(t, frames, f.sid, entry), entry.Attachments)
	})

	t.Run("live_replay_and_rest_agree", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		store := newTestFileMediaStore(t)
		f.loop.SetMediaStore(store)
		input := replayAttachmentFiles(t, store, f.sid)
		entry, live := persistReplayAttachmentSend(t, f, input)
		assertReplayAttachmentList(t, live, input)
		rest := replayAttachmentRESTEntry(t, pagingAPIForAttach(f), f.sid, "", entry)
		assertReplayAttachmentList(t, rest, input)
		frames, _ := replayAttachmentSnapshot(t, f, "reload-sent-files")
		assertReplayAttachmentList(t, replayAttachmentMessage(t, frames, f.sid, entry), input)
	})

	t.Run("text_only_omits_key", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		entry := appendReplayAttachmentEntry(t, f, "person-text", "user", nil)
		frames, _ := replayAttachmentSnapshot(t, f, "reload-person-text")
		fields := replayAttachmentMessage(t, frames, f.sid, entry)
		assert.NotContains(t, fields, "attachments", "text-only replay omits the key, not just its items")
	})

	t.Run("assistant_omits_key", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		entry := appendReplayAttachmentEntry(t, f, "assistant-files", "assistant", replayAttachmentPair())
		frames, _ := replayAttachmentSnapshot(t, f, "reload-assistant-files")
		fields := replayAttachmentMessage(t, frames, f.sid, entry)
		assert.NotContains(t, fields, "attachments", "assistant replay does not carry the user attachment list")
	})

	t.Run("missing_file_keeps_saved_metadata", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		store := &pagingCountedMedia{MediaStore: newTestFileMediaStore(t), resolves: map[string]int{}}
		f.loop.SetMediaStore(store)
		path := filepath.Join(t.TempDir(), "sent.png")
		historyCrossGroupPNG(t, path)
		attachment := replayAttachmentFile(t, store, f.sid, path, "image", "image/png")
		input := []session.Attachment{attachment}
		entry, live := persistReplayAttachmentSend(t, f, input)
		assertReplayAttachmentList(t, live, input)
		// The registered path disappears after the echo. Keep the fixture bytes
		// aside so only the saved path's availability changes.
		require.NoError(t, os.Rename(path, path+".moved"))
		_, err := os.Stat(path)
		require.ErrorIs(t, err, os.ErrNotExist)
		frames, _ := replayAttachmentSnapshot(t, f, "reload-after-file-move")
		store.mu.Lock()
		assert.Equal(t, map[string]int{attachment.Path: 1}, store.resolves, "resolve once at send time, never again on replay")
		store.mu.Unlock()
		assertReplayAttachmentList(t, replayAttachmentMessage(t, frames, f.sid, entry), input)
	})

	// AttachSessionFrame.yaml:31-41 covers the latest WebSocket snapshot only.
	// Older pages use the REST before cursor and the same prepared history reader.
	t.Run("latest_snapshot_and_older_page_agree", func(t *testing.T) {
		f := newAttachFixture(t, "attachment-turn", "attachment-narration")
		entry := appendReplayAttachmentEntry(t, f, "person-files-to-page", "user", replayAttachmentPair())
		frames, _ := replayAttachmentSnapshot(t, f, "reload-before-older-page")
		assertReplayAttachmentList(t, replayAttachmentMessage(t, frames, f.sid, entry), entry.Attachments)

		// One full snapshot of newer rows moves this same entry off the tail.
		pagingSeed(t, f.store, f.sid, "newer", session.DefaultChatHistoryLimit)
		frames, latest := replayAttachmentSnapshot(t, f, "reload-after-newer-page")
		for _, frame := range frames {
			if frame.Type == "replay_message" && frame.ID != nil {
				require.NotEqual(t, entry.ID, *frame.ID, "the attached tail no longer contains the older entry")
			}
		}
		require.True(t, latest.HasEarlier)
		require.NotNil(t, latest.NextBefore)
		before := *latest.NextBefore
		api := pagingAPIForAttach(f)
		older := replayAttachmentRESTEntry(t, api, f.sid, "limit=20&before="+url.QueryEscape(before), entry)
		assertReplayAttachmentList(t, older, entry.Attachments)

		cursor, err := session.ParseHistoryPosition(before)
		require.NoError(t, err)
		request, err := newHistoryPageRequest(f.sid, session.ChatHistoryPageOptions{Limit: 20, Before: cursor}, api.historyProjectionDeps(f.store, f.sid))
		require.NoError(t, err)
		prepared, err := request.Read(t.Context(), f.store)
		require.NoError(t, err)
		require.Equal(t, []string{entry.ID}, pagingIDs(prepared.Response))
		olderFrames := make([]wireFrame, 0, len(prepared.ReplayFrames))
		for _, raw := range prepared.ReplayFrames {
			olderFrames = append(olderFrames, decodeWire(t, raw))
		}
		assertReplayAttachmentList(t, replayAttachmentMessage(t, olderFrames, f.sid, entry), entry.Attachments)
	})
}

func replayAttachmentPair() []session.Attachment {
	return []session.Attachment{
		{Type: "image", Path: "uploads/z-photo.png", Size: 87, MIMEType: "image/png"},
		{Type: "file", Path: "uploads/a-report.pdf", Size: 260, MIMEType: "application/pdf"},
	}
}

func appendReplayAttachmentEntry(t *testing.T, f *attachFixture, id, role string, attachments []session.Attachment) session.TranscriptEntry {
	t.Helper()
	entry := session.TranscriptEntry{
		ID: id, Role: role, AgentID: "mia", Content: "Text for " + id,
		ViewMembership: session.ViewMembershipChat,
		// Use the same day as pagingSeed so accepted order decides the page.
		Timestamp: time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC), Attachments: attachments,
	}
	require.NoError(t, f.store.AppendTranscriptStrict(f.sid, entry))
	require.Equal(t, attachments, savedReplayAttachmentEntry(t, f, id).Attachments)
	return entry
}

func savedReplayAttachmentEntry(t *testing.T, f *attachFixture, id string) session.TranscriptEntry {
	t.Helper()
	entries, err := f.store.ReadTranscript(f.sid)
	require.NoError(t, err)
	var matching []session.TranscriptEntry
	for _, entry := range entries {
		if entry.ID == id {
			matching = append(matching, entry)
		}
	}
	require.Len(t, matching, 1, "exactly one persisted source message")
	return matching[0]
}

func replayAttachmentFiles(t *testing.T, store media.MediaStore, sid string) []session.Attachment {
	t.Helper()
	dir := t.TempDir()
	picture, pdf := filepath.Join(dir, "z-photo.png"), filepath.Join(dir, "a-report.pdf")
	historyCrossGroupPNG(t, picture)
	// This test uses the uploaded file's metadata, not a document renderer.
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.4\n%%EOF\n"), 0o600))
	return []session.Attachment{
		replayAttachmentFile(t, store, sid, picture, "image", "image/png"),
		replayAttachmentFile(t, store, sid, pdf, "file", "application/pdf"),
	}
}

func replayAttachmentFile(t *testing.T, store media.MediaStore, sid, path, kind, mime string) session.Attachment {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	ref, err := store.Store(path, media.MediaMeta{
		Filename: filepath.Base(path), ContentType: mime, Source: "upload:webchat", CleanupPolicy: media.CleanupPolicyForgetOnly,
	}, "upload:"+sid)
	require.NoError(t, err)
	return session.Attachment{Type: kind, Path: ref, Size: info.Size(), MIMEType: mime}
}

// Start at the accepted-media boundary: persist and publish through the real
// gateway path, without starting an unrelated inference turn.
func persistReplayAttachmentSend(t *testing.T, f *attachFixture, input []session.Attachment) (session.TranscriptEntry, map[string]json.RawMessage) {
	t.Helper()
	wc := makeTestConn()
	wc.userID = "replay-attachment-person"
	t.Cleanup(wc.close)
	bindTestConnToSession(f.h, "attachment-sender", f.sid, wc)
	refs := make([]string, 0, len(input))
	for _, attachment := range input {
		refs = append(refs, attachment.Path)
	}
	const content, clientID = "My attached files", "person-attachment-send"
	send := wsHandlerHandleChatMessage{
		h: f.h, ctx: t.Context(), chatID: "attachment-sender", wc: wc,
		sessionID: f.sid, frameSessionID: f.sid, store: f.store, targetAgentID: "mia",
		content: content, clientMessageID: clientID, acceptedMedia: refs,
	}
	require.False(t, send.persistUserMessage(), "save-before-echo did not refuse the message")
	require.True(t, send.transcriptPersisted)
	var echoes []generated.UserMessageFrame
	var raw []byte
	for _, frame := range pagingDrain(t, wc) {
		if frame.Type == "user_message" {
			var live generated.UserMessageFrame
			require.NoError(t, json.Unmarshal(frame.raw, &live))
			echoes = append(echoes, live)
			raw = frame.raw
		}
	}
	require.Len(t, echoes, 1, "exactly one real live echo")
	live := echoes[0]
	require.Equal(t, f.sid, live.SessionId)
	require.Equal(t, send.transcriptEntryID, live.Id)
	require.NotNil(t, live.ClientMessageId)
	require.Equal(t, clientID, *live.ClientMessageId)
	require.Equal(t, content, live.Content)
	entry := savedReplayAttachmentEntry(t, f, live.Id)
	require.Equal(t, "user", entry.Role)
	require.Equal(t, input, entry.Attachments, "the canonical write kept the fixture attachments")
	return entry, replayAttachmentFields(t, raw)
}

func replayAttachmentSnapshot(t *testing.T, f *attachFixture, view string) ([]wireFrame, generated.SessionSnapshotFrame) {
	t.Helper()
	wc := f.newConn(view)
	t.Cleanup(wc.close)
	f.h.handleAttachSession(t.Context(), view, f.sid, nil, wc)
	frames := pagingDrain(t, wc)
	snapshot, complete := indexOfType(frames, "session_snapshot"), indexOfType(frames, "catch_up_complete")
	require.Zero(t, snapshot, "fresh attach must produce a saved snapshot, not journal catch-up")
	require.Equal(t, -1, indexOfType(frames, "error"))
	require.Greater(t, complete, snapshot, "saved history actually finished replaying")
	require.Equal(t, "snapshot", frames[complete].Mode)
	var info generated.SessionSnapshotFrame
	require.NoError(t, json.Unmarshal(frames[snapshot].raw, &info))
	require.Equal(t, f.sid, info.SessionId)
	return frames, info
}

func replayAttachmentMessage(t *testing.T, frames []wireFrame, sid string, entry session.TranscriptEntry) map[string]json.RawMessage {
	t.Helper()
	var matching []wireFrame
	for _, frame := range frames {
		if frame.Type == "replay_message" && frame.ID != nil && *frame.ID == entry.ID {
			matching = append(matching, frame)
		}
	}
	require.Len(t, matching, 1, "exactly one replay_message for the saved entry %s", entry.ID)
	var replay generated.ReplayMessageFrame
	require.NoError(t, json.Unmarshal(matching[0].raw, &replay))
	require.Equal(t, sid, replay.SessionId)
	require.Equal(t, entry.Role, replay.Role)
	require.Equal(t, entry.Content, replay.Content)
	require.NotNil(t, replay.HistoryOrigin)
	require.Equal(t, &entry.ID, replay.HistoryOrigin.EntryId)
	return replayAttachmentFields(t, matching[0].raw)
}

func replayAttachmentRESTEntry(t *testing.T, api *restAPI, sid, query string, entry session.TranscriptEntry) map[string]json.RawMessage {
	t.Helper()
	response := pagingRequest(api, sid, query)
	require.Equal(t, http.StatusOK, response.Code)
	page := replayAttachmentFields(t, response.Body.Bytes())
	var sessionID string
	require.NoError(t, json.Unmarshal(page["session_id"], &sessionID))
	require.Equal(t, sid, sessionID)
	var rows []json.RawMessage
	require.NoError(t, json.Unmarshal(page["entries"], &rows))
	var matching []map[string]json.RawMessage
	for _, row := range rows {
		fields := replayAttachmentFields(t, row)
		var id string
		require.NoError(t, json.Unmarshal(fields["id"], &id))
		if id == entry.ID {
			matching = append(matching, fields)
		}
	}
	require.Len(t, matching, 1, "exactly one REST message for the saved entry %s", entry.ID)
	return matching[0]
}

func replayAttachmentFields(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	return fields
}

func assertReplayAttachmentList(t *testing.T, fields map[string]json.RawMessage, want []session.Attachment) {
	t.Helper()
	// Compare contract field names independently of the generated replay type.
	// JSON object key order is irrelevant; attachment array order is not.
	expected := make([]map[string]any, 0, len(want))
	for _, a := range want {
		expected = append(expected, map[string]any{"type": a.Type, "path": a.Path, "size": a.Size, "mime_type": a.MIMEType})
	}
	wire, err := json.Marshal(expected)
	require.NoError(t, err)
	if assert.Contains(t, fields, "attachments", "the message carries its saved attachments") {
		assert.JSONEq(t, string(wire), string(fields["attachments"]), "same ordered attachment objects as saved")
	}
}
