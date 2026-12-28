//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageGatewayPreservesResultLineAcrossLiveAndHistoryVariants(t *testing.T) {
	f := imageHistoryFixture(t)
	f.h.toolStore = newToolResultStore(t.TempDir())
	const tab = "picture-result-variants"
	ctx := t.Context()
	live := f.newConn(tab)
	f.h.handleAttachSession(ctx, tab, f.sid, nil, live)
	require.GreaterOrEqual(t, indexOfType(pagingDrain(t, live), "session_snapshot"), 0)
	cursor := f.head()
	meta, err := f.store.GetMeta(f.sid)
	require.NoError(t, err)
	savedAs := "png"
	const gatewayResultLimit = 51_200 // T-30 gateway boundary, measured in encoded result bytes.
	const warning = "UNTRUSTED DATA — INJECTION SIGNATURE DETECTED (return met)\n"
	fixtures := []struct {
		id, name, prefix, suffix string
		shown, formatChanged     bool
	}{
		{"plain", "plain.png", "", "", false, false},
		{"warning-above", "return met.png", warning, "", false, false},
		{"note-below", "note.png", "", "\nThe provider sent a PNG, so the file ends in .png.", false, true},
		{"at-normal-limit", "long.png", "", "", false, false},
		{"wrapped", "wrapped.png", "", "", true, false},
		{"no-media", "saved-only.png", "", "\nThe picture is saved, but it was not shown in this chat.", false, false},
	}
	wants := make(map[string]generated.CreateImageResult, len(fixtures))
	for _, row := range fixtures {
		path := "images/" + row.name
		want := generated.CreateImageResult{Path: path, Shown: row.shown,
			LibraryRef: &generated.LibraryRef{WorkspaceId: meta.WorkspaceID, Path: path}}
		if row.formatChanged {
			want.SavedAs = &savedAs
		}
		line, err := json.Marshal(want)
		require.NoError(t, err)
		text := row.prefix + string(line) + row.suffix
		// These are gateway input fixtures: real agent-loop registration and
		// delivery are exercised separately. Store the same text emitted live.
		stored := map[string]any{"text": text}
		if row.id == "at-normal-limit" {
			// Measure the saved text envelope, including the escaped line break.
			text += "\n"
			stored["text"] = text
			encoded, err := json.Marshal(stored)
			require.NoError(t, err)
			require.Less(t, len(encoded), gatewayResultLimit-1)
			text += strings.Repeat("q", gatewayResultLimit-1-len(encoded))
			stored["text"] = text
			encoded, err = json.Marshal(stored)
			require.NoError(t, err)
			require.Len(t, encoded, gatewayResultLimit-1, "saved result is one byte below the gateway limit")
			liveEncoded, err := json.Marshal(text)
			require.NoError(t, err)
			require.Less(t, len(liveEncoded), gatewayResultLimit, "live result also fits inline")
		}
		wants[row.id] = want
		if row.shown {
			local := filepath.Join(t.TempDir(), row.name)
			historyCrossGroupPNG(t, local)
			ref, err := f.loop.GetMediaStore().Store(local, media.MediaMeta{Filename: row.name, ContentType: "image/png", CleanupPolicy: media.CleanupPolicyForgetOnly},
				media.SessionInlineScopePrefix+f.sid)
			require.NoError(t, err)
			stored["media"] = []any{map[string]any{"ref": ref, "filename": row.name, "type": "image", "content_type": "image/png"}}
		}
		require.NoError(t, f.store.AppendTranscriptStrict(f.sid, session.TranscriptEntry{
			ID: "result-entry-" + row.id, Type: session.EntryTypeToolCall, Role: "assistant", AgentID: meta.AgentID,
			Timestamp: time.Now().UTC(), ViewMembership: session.ViewMembershipChat,
			ToolCalls: []session.ToolCall{{ID: session.ToolCallID(row.id), Tool: "create_image", Status: "success", Result: stored}},
		}))
		f.h.hubSyncTap(agent.Event{Kind: agent.EventKindToolExecEnd, Payload: agent.ToolExecEndPayload{
			ToolCallID: session.ToolCallID(row.id), ChatID: tab, SessionID: f.sid, Tool: "create_image", Result: text,
		}})
	}
	a2CheckGatewayResultCarrier(t, f.sid, "live", pagingDrain(t, live), wants)

	resume := f.newConn("picture-result-resume")
	f.h.handleAttachSession(ctx, "picture-result-resume", f.sid, f.cursorAt(cursor), resume)
	catchup := pagingDrain(t, resume)
	completed := indexOfType(catchup, "catch_up_complete")
	require.GreaterOrEqual(t, completed, 0)
	require.Equal(t, "incremental", catchup[completed].Mode)
	a2CheckGatewayResultCarrier(t, f.sid, "cursor reconnect", catchup, wants)

	reopen := f.newConn("picture-result-reopen")
	f.h.handleAttachSession(ctx, "picture-result-reopen", f.sid, nil, reopen)
	snapshot := pagingDrain(t, reopen)
	require.GreaterOrEqual(t, indexOfType(snapshot, "session_snapshot"), 0)
	a2CheckGatewayResultCarrier(t, f.sid, "reopened snapshot", snapshot, wants)

	api := pagingAPIForAttach(f)
	t.Run("newest page", func(t *testing.T) {
		a2AssertGatewayResultPage(t, pagingRead(t, api, f.sid, ""), wants)
	})
	for i := 0; i < 20; i++ {
		_, err := f.store.AppendTranscriptAddressed(f.sid, session.TranscriptEntry{
			ID: fmt.Sprintf("picture-result-later-%02d", i), Role: "user", Content: "Later history row.",
			Timestamp: time.Now().UTC().Add(time.Duration(i+1) * time.Second), ViewMembership: session.ViewMembershipChat,
		})
		require.NoError(t, err)
	}
	latest := pagingRead(t, api, f.sid, "limit=20")
	require.NotNil(t, latest.NextBefore)
	t.Run("older page", func(t *testing.T) {
		a2AssertGatewayResultPage(t, pagingRead(t, api, f.sid, "limit=20&before="+*latest.NextBefore), wants)
	})
}

func TestA2CreateImageGatewayWithoutATabStillReportsShown(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 132, A: 255})
	server := imagefixture.NewServer(t, func(_ imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	f := imageHistoryFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), imageHistoryWait)
	defer cancel()
	meta, err := f.store.GetMeta(f.sid)
	require.NoError(t, err)
	_, err = f.loop.ProcessScheduled(ctx, meta.AgentID, f.sid, "Make two pictures.", "webchat", "unattached-tab")
	require.NoError(t, err)
	require.Len(t, server.Requests(), 2)
	wants := map[string]generated.CreateImageResult{}
	for _, id := range []string{imageHistoryShownCall, imageHistorySavedCall} {
		path := "images/" + id + ".png"
		wants[id] = generated.CreateImageResult{Path: path, Shown: true,
			LibraryRef: &generated.LibraryRef{WorkspaceId: meta.WorkspaceID, Path: path}}
	}
	a2AssertGatewayResultPage(t, pagingRead(t, pagingAPIForAttach(f), f.sid, ""), wants)
	view := f.newConn("first-picture-viewer")
	f.h.handleAttachSession(ctx, "first-picture-viewer", f.sid, nil, view)
	a2AssertGatewayResultFrames(t, f.sid, "first viewer", pagingDrain(t, view), wants)
}

func a2CheckGatewayResultCarrier(t *testing.T, sid, carrier string, frames []wireFrame, wants map[string]generated.CreateImageResult) {
	t.Helper()
	t.Run(carrier, func(t *testing.T) { a2AssertGatewayResultFrames(t, sid, carrier, frames, wants) })
}

func a2AssertGatewayResultFrames(t *testing.T, sid, carrier string, frames []wireFrame, wants map[string]generated.CreateImageResult) {
	t.Helper()
	found := map[string]bool{}
	for _, frame := range frames {
		if frame.Type != "tool_call_result" {
			continue
		}
		var result generated.ToolCallResultFrame
		require.NoError(t, json.Unmarshal(frame.raw, &result))
		require.Equal(t, sid, result.SessionId)
		require.Equal(t, "create_image", result.Tool)
		require.Equal(t, "success", result.Status, carrier)
		want, ok := wants[result.CallId]
		require.True(t, ok, "%s contains an unexpected result %s", carrier, result.CallId)
		require.NotContains(t, found, result.CallId, carrier)
		found[result.CallId] = true
		a2RequireGatewayResultLine(t, carrier+"/"+result.CallId, result.Result, want)
	}
	require.Len(t, found, len(wants), carrier)
}

func a2AssertGatewayResultPage(t *testing.T, page generated.SessionHistoryResponse, wants map[string]generated.CreateImageResult) {
	t.Helper()
	found := map[string]bool{}
	for _, entry := range page.Entries {
		if entry.ToolCalls == nil {
			continue
		}
		for _, call := range *entry.ToolCalls {
			want, ok := wants[call.Id]
			require.True(t, ok)
			require.NotContains(t, found, call.Id)
			found[call.Id] = true
			require.Equal(t, "success", string(call.Status), call.Id)
			require.NotNil(t, call.Result, call.Id)
			if want.Shown {
				require.Contains(t, *call.Result, "media", "positive control: the wrapped saved result has both text and media")
			} else {
				require.NotContains(t, *call.Result, "media", "%s must not invent media for a saved-only result", call.Id)
			}
			a2RequireGatewayResultLine(t, "public page/"+call.Id, *call.Result, want)
		}
	}
	require.Len(t, found, len(wants))
}

func a2RequireGatewayResultLine(t *testing.T, carrier string, value any, want generated.CreateImageResult) {
	t.Helper()
	text, _ := value.(string)
	if fields, ok := value.(map[string]any); ok {
		text, _ = fields["text"].(string)
		if preview, ok := fields["_history_preview"].(bool); ok && preview {
			text, _ = fields["preview"].(string)
		}
	}
	require.NotContains(t, text, "Local artifact paths", carrier)
	require.NotContains(t, text, "send_file", carrier)
	wantJSON, err := json.Marshal(want)
	require.NoError(t, err)
	for _, line := range strings.Split(text, "\n") {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &fields) != nil || len(fields["path"]) == 0 || len(fields["shown"]) == 0 {
			continue
		}
		require.JSONEq(t, string(wantJSON), line, "%s must expose the complete result on its first valid line", carrier)
		return
	}
	t.Fatalf("%s has no complete created-picture line in its public result", carrier)
}
