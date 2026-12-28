//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageCallIdentitySurvivesReopeningAndOlderHistory(t *testing.T) {
	const createName, sentName, screenshotName = "made.png", "sent-different.png", "screenshot-control.png"
	made := imageSocketStep{id: "real-created-call", prompt: "Make a picture.", tool: "create_image", name: createName}
	resent := imageSocketStep{id: "resend-same-file", prompt: "Send back the exact file you already made.", tool: "send_file", path: "images/" + createName}
	sent := imageSocketStep{id: "ordinary-sent-call", prompt: "Send the other file.", tool: "send_file", path: sentName}
	created := imagefixture.Picture(t, color.NRGBA{B: 87, A: 255})
	server := imagefixture.NewServer(t, func(_ imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(created, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	f := newImageSocketFixture(t, made, resent, sent)
	_, liveMade, result := f.turn(made, "", createName)
	require.Equal(t, "success", result.Status)
	require.NotNil(t, liveMade.ToolCallId)
	require.Equal(t, made.id, *liveMade.ToolCallId)
	require.Len(t, server.Requests(), 1)

	_, liveResent, result := f.turn(resent, "", createName)
	require.Equal(t, "success", result.Status)
	require.Nil(t, liveResent.ToolCallId, "the real duplicate send is not a second created picture")
	store := f.loop.GetMediaStore()
	createdPath, err := store.Resolve(imageSocketRef(t, liveMade))
	require.NoError(t, err)
	sentPath, err := store.Resolve(imageSocketRef(t, liveResent))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(f.work, "images", createName), createdPath)
	require.Equal(t, createdPath, sentPath, "the two actual carriers refer to the same physical file")

	require.NoError(t, os.WriteFile(filepath.Join(f.work, sentName), imagefixture.Picture(t, color.NRGBA{R: 18, A: 255}), 0o600))
	_, liveSent, result := f.turn(sent, "", sentName)
	require.Equal(t, "success", result.Status)
	require.Nil(t, liveSent.ToolCallId, "ordinary sent file remains present, without a created-picture call id")
	screen := f.deliverScreenshotAtGateway(screenshotName)
	require.Nil(t, screen.ToolCallId, "ordinary screenshot also remains present, without a created-picture call id")

	want := map[string]string{createName: made.id, sentName: "", screenshotName: ""}
	createdPart := liveMade.Parts[0]
	require.Equal(t, &generated.LibraryRef{WorkspaceId: f.ws, Path: "images/" + createName}, createdPart.LibraryRef)
	publicMedia := map[string][]generated.MediaPart{
		made.id: {createdPart}, resent.id: nil, sent.id: liveSent.Parts, "screenshot-control-call": screen.Parts,
	}
	newest := f.page(f.sid, "")
	a2AssertPublicPictureMedia(t, newest.Entries, publicMedia)
	detail := f.detail(f.sid)
	require.NotNil(t, detail.Messages)
	a2AssertPublicPictureMedia(t, *detail.Messages, publicMedia)
	reopened := f.attach(f.connect(), f.sid)
	assertA2HistoryMediaIdentifiers(t, f.sid, reopened, want, "fresh socket snapshot")

	// Use the latest public page's actual opaque cursor. The REST response
	// keeps tools with their owning calls; the common preparation also rebuilds
	// the MediaFrames for that exact older range. Neither shape is seeded here
	// with a created-picture call id.
	for i := 0; i < 20; i++ {
		_, appendErr := f.store.AppendTranscriptAddressed(f.sid, session.TranscriptEntry{
			ID: fmt.Sprintf("picture-id-newer-%02d", i), Role: "user", Content: "newer history boundary control",
			Timestamp: time.Now().UTC().Add(time.Duration(i+1) * time.Second), ViewMembership: session.ViewMembershipChat,
		})
		require.NoError(t, appendErr)
	}
	latest := f.page(f.sid, "?limit=20")
	require.True(t, latest.HasEarlier)
	require.NotNil(t, latest.NextBefore)
	older := f.page(f.sid, "?limit=20&before="+*latest.NextBefore)
	require.True(t, older.HasLater)
	a2AssertPublicPictureMedia(t, older.Entries, publicMedia)
	request, err := newHistoryPageRequest(f.sid, session.ChatHistoryPageOptions{Limit: 20, Before: session.HistoryPosition(*latest.NextBefore)},
		f.api.historyProjectionDeps(f.store, f.sid))
	require.NoError(t, err)
	prepared, err := request.Read(context.Background(), f.store)
	require.NoError(t, err)
	require.Equal(t, older.Entries, prepared.Response.Entries, "inspected frame projection is for the exact public older page")
	assertA2HistoryMediaIdentifiers(t, f.sid, prepared.ReplayFrames, want, "older page projection")
}

// The screenshot is a gateway-side control: the Browser service edge supplies
// actual registered PNG bytes and the legacy generic screenshot descriptor.
// This row tests gateway live/history adaptation, not a browser capture.
func (f *imageSocketFixture) deliverScreenshotAtGateway(name string) generated.MediaFrame {
	f.t.Helper()
	path := filepath.Join(f.work, name)
	require.NoError(f.t, os.WriteFile(path, imagefixture.Picture(f.t, color.NRGBA{G: 168, A: 255}), 0o600))
	ref, err := f.loop.GetMediaStore().Store(path, media.MediaMeta{Filename: name, ContentType: "image/png", CleanupPolicy: media.CleanupPolicyForgetOnly},
		media.SessionInlineScopePrefix+f.sid)
	require.NoError(f.t, err)
	require.NoError(f.t, f.handler.webchatCh.SendMedia(f.t.Context(), bus.OutboundMediaMessage{SessionID: f.sid, WorkspaceID: f.ws,
		Parts: []bus.MediaPart{{Ref: ref, Filename: name, ContentType: "image/png", Type: "image"}},
	}))
	var frame generated.MediaFrame
	f.readUntil(f.peer, func(raw []byte) bool {
		if historyD16Type(f.t, raw) != "media" {
			return false
		}
		require.NoError(f.t, json.Unmarshal(raw, &frame))
		return len(frame.Parts) == 1 && frame.Parts[0].Filename == name
	})
	require.Equal(f.t, f.sid, frame.SessionId)
	require.Equal(f.t, "image/png", frame.Parts[0].ContentType)
	// Model the normal handoff: publish live, save the tool call, then end
	// the turn. SendMedia alone leaves an active item for a snapshot to replay.
	require.NoError(f.t, f.store.AppendTranscriptStrict(f.sid, session.TranscriptEntry{ID: "screenshot-control-entry",
		Type: session.EntryTypeToolCall, Role: "assistant", AgentID: "mia", Timestamp: time.Now().UTC(), ViewMembership: session.ViewMembershipChat,
		ToolCalls: []session.ToolCall{{ID: "screenshot-control-call", Tool: "browser_screenshot", Status: "success", Parameters: map[string]any{},
			Result: map[string]any{"media": []any{map[string]any{"ref": ref, "filename": name, "content_type": "image/png", "type": "image"}}}}},
	}))
	require.NoError(f.t, f.handler.webchatCh.Send(f.t.Context(), bus.OutboundMessage{SessionID: f.sid}))
	f.readUntil(f.peer, func(raw []byte) bool {
		if historyD16Type(f.t, raw) != "done" {
			return false
		}
		var done generated.DoneFrame
		require.NoError(f.t, json.Unmarshal(raw, &done))
		return done.SessionId == f.sid
	})
	return frame
}

func assertA2HistoryMediaIdentifiers(t *testing.T, sid string, rawFrames [][]byte, want map[string]string, carrier string) {
	t.Helper()
	got := map[string]string{}
	for _, raw := range rawFrames {
		if historyD16Type(t, raw) != "media" {
			continue
		}
		var f generated.MediaFrame
		require.NoError(t, json.Unmarshal(raw, &f))
		require.Equal(t, sid, f.SessionId, carrier)
		require.Len(t, f.Parts, 1, carrier)
		require.Equal(t, "image/png", f.Parts[0].ContentType, carrier)
		name := f.Parts[0].Filename
		require.NotContains(t, got, name, "%s contains a duplicate representation of %s", carrier, name)
		if f.ToolCallId == nil {
			got[name] = ""
		} else {
			require.NotEmpty(t, *f.ToolCallId, "%s: no identifier must be omitted, not encoded as an empty string", carrier)
			got[name] = *f.ToolCallId
		}
	}
	require.Equal(t, want, got, "%s retains the created picture with its call id and both ordinary media without one", carrier)
}
