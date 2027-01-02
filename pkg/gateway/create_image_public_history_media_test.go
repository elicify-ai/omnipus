//go:build s1seams

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestA2CreateImagePublicHistoryMediaKeepsOrderedOrdinaryPartsAndDeduplicatesWithinPage(t *testing.T) {
	f := newImageSocketFixture(t)
	require.NoError(t, os.MkdirAll(f.work, 0o700), "history-only fixture has no turn to create the working folder")
	const previewID, screenshotID, sentID = "preview-owner", "screenshot-owner", "sent-owner"
	const screenshotName, firstName, secondName = "photo.png", "summary.txt", "notes.txt"
	screenshotPath := filepath.Join(f.work, screenshotName)
	historyCrossGroupPNG(t, screenshotPath)
	screen := a2StoreHistoryPart(t, f, screenshotPath, screenshotName, "image/png", "image", "Screen caption", "screenshot")
	alias := a2StoreHistoryPart(t, f, screenshotPath, screenshotName, "image/png", "image", "Resent caption", "alias")
	require.NotEqual(t, screen.Url, alias.Url, "the two references must challenge physical-file deduplication")
	first := a2OrdinaryHistoryFile(t, f, firstName, "First caption")
	second := a2OrdinaryHistoryFile(t, f, secondName, "Second caption")
	preview := previewToolCall(previewID, "report.docx", "abc123456789", 1, 1, 1, "complete", "", []map[string]any{thumbPart(a2HistoryPartRef(t, screen), 1)})
	a2AppendMediaHistoryCall(t, f, preview)
	a2AppendMediaHistoryCall(t, f, a2SavedHistoryMediaCall(t, screenshotID, "browser_screenshot", screen))
	a2AppendMediaHistoryCall(t, f, a2SavedHistoryMediaCall(t, sentID, "send_file", alias, first, second))

	all := f.page(f.sid, "?limit=20")
	want := map[string][]generated.MediaPart{previewID: nil, screenshotID: {screen}, sentID: {first, second}}
	owners := a2AssertPublicPictureMedia(t, all.Entries, want)
	request, err := newHistoryPageRequest(f.sid, session.ChatHistoryPageOptions{Limit: 20}, f.api.historyProjectionDeps(f.store, f.sid))
	require.NoError(t, err)
	replayed, err := request.Read(t.Context(), f.store)
	require.NoError(t, err)
	var previews []generated.MediaFrame
	for _, raw := range replayed.ReplayFrames {
		if historyD16Type(t, raw) != "media" {
			continue
		}
		var frame generated.MediaFrame
		require.NoError(t, json.Unmarshal(raw, &frame))
		if frame.Presentation != nil && *frame.Presentation == "page_thumbnails" {
			previews = append(previews, frame)
		}
	}
	require.Len(t, previews, 1, "the preview is a real replay result, not a missing fixture")
	require.NotNil(t, previews[0].ToolCallId)
	require.Equal(t, previewID, *previews[0].ToolCallId)
	require.Len(t, previews[0].Parts, 1)
	require.Equal(t, screen.Url, previews[0].Parts[0].Url, "the preview and ordinary screenshot refer to the same file")
	detail := httptest.NewRecorder()
	f.api.HandleSessions(detail, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+f.sid, nil))
	require.Equal(t, http.StatusOK, detail.Code)
	message, serverErr := validateBodyAgainstSchema("SessionDetail", detail.Body.Bytes())
	require.False(t, serverErr)
	require.Empty(t, message)
	var publicDetail generated.SessionDetail
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &publicDetail))
	require.NotNil(t, publicDetail.Messages)
	a2AssertPublicPictureMedia(t, *publicDetail.Messages, want)

	before := f.page(f.sid, "?limit=20&before="+url.QueryEscape(owners[sentID]))
	a2AssertPublicPictureMedia(t, before.Entries, map[string][]generated.MediaPart{previewID: nil, screenshotID: {screen}})
	after := f.page(f.sid, "?limit=20&after="+url.QueryEscape(owners[screenshotID]))
	a2AssertPublicPictureMedia(t, after.Entries, map[string][]generated.MediaPart{sentID: {alias, first, second}})

	entry := httptest.NewRecorder()
	f.api.HandleSessions(entry, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+f.sid+"/messages/"+url.PathEscape(owners[sentID]), nil))
	require.Equal(t, http.StatusOK, entry.Code)
	var full generated.Message
	require.NoError(t, json.Unmarshal(entry.Body.Bytes(), &full))
	a2AssertPublicPictureMedia(t, []generated.Message{full}, map[string][]generated.MediaPart{sentID: nil})
}

func TestA2CreateImageHistoryPageBudgetCountsPublicMediaBytes(t *testing.T) {
	f := newImageSocketFixture(t)
	require.NoError(t, os.MkdirAll(f.work, 0o700), "history-only fixture has no turn to create the working folder")
	first := a2OrdinaryHistoryFile(t, f, "older.txt", strings.Repeat("older ", 40))
	second := a2OrdinaryHistoryFile(t, f, "newer.txt", strings.Repeat("newer ", 40))
	a2AppendMediaHistoryCall(t, f, a2SavedHistoryMediaCall(t, "older", "send_file", first))
	a2AppendMediaHistoryCall(t, f, a2SavedHistoryMediaCall(t, "newer", "send_file", second))
	ctx := t.Context()
	request, err := newHistoryPageRequest(f.sid, session.ChatHistoryPageOptions{Limit: 20, MinRows: 1}, f.api.historyProjectionDeps(f.store, f.sid))
	require.NoError(t, err)
	both, err := request.Read(ctx, f.store)
	require.NoError(t, err)
	a2AssertPublicPictureMedia(t, both.Response.Entries, map[string][]generated.MediaPart{"older": {first}, "newer": {second}})
	request.reset("")
	weight, err := request.weigh(ctx, both.Page)
	require.NoError(t, err)
	exact, err := historyMeterEnvelope(both.Response)
	require.NoError(t, err)
	require.Equal(t, exact, weight.RESTBytes, "every serialized tool_calls[].media byte counts toward the REST carrier")
	without := both.Response
	without.Entries = append([]generated.Message(nil), both.Response.Entries...)
	for i := range without.Entries {
		calls := slices.Clone(*without.Entries[i].ToolCalls)
		for j := range calls {
			calls[j].Media = nil
		}
		without.Entries[i].ToolCalls = &calls
	}
	omitted, err := historyMeterEnvelope(without)
	require.NoError(t, err)
	require.Greater(t, weight.RESTBytes, omitted, "the same calls without their public media must weigh less")

	// The same real selector is exercised just below an observed carrier boundary.
	request.opts.SoftByteBudget = weight.ProjectedBytes - 1
	limited, err := request.Read(ctx, f.store)
	require.NoError(t, err)
	require.Len(t, limited.Response.Entries, 1)
	require.True(t, limited.Response.HasEarlier)
	require.NotNil(t, limited.Response.NextBefore)
	a2AssertPublicPictureMedia(t, limited.Response.Entries, map[string][]generated.MediaPart{"newer": {second}})
	older := f.page(f.sid, "?limit=20&before="+url.QueryEscape(*limited.Response.NextBefore))
	a2AssertPublicPictureMedia(t, older.Entries, map[string][]generated.MediaPart{"older": {first}})
}

func a2AssertPublicPictureMedia(t *testing.T, entries []generated.Message, want map[string][]generated.MediaPart) map[string]string {
	t.Helper()
	positions := map[string]string{}
	for _, entry := range entries {
		if entry.ToolCalls == nil {
			continue
		}
		for _, call := range *entry.ToolCalls {
			parts, wanted := want[call.Id]
			if !wanted {
				continue
			}
			require.NotContains(t, positions, call.Id, "one owner per call in this fixture")
			require.NotNil(t, entry.HistoryPosition)
			positions[call.Id] = *entry.HistoryPosition
			if parts == nil {
				require.Nil(t, call.Media, "%s must omit media, not supply an empty array", call.Id)
				continue
			}
			require.NotNil(t, call.Media, "missing ordinary media on %s", call.Id)
			gotJSON, err := json.Marshal(call.Media)
			require.NoError(t, err)
			wantJSON, err := json.Marshal(parts)
			require.NoError(t, err)
			require.JSONEq(t, string(wantJSON), string(gotJSON), "%s must preserve ordered public parts including links and captions", call.Id)
		}
	}
	require.Len(t, positions, len(want), "all positive and negative call owners must actually be on the selected history page")
	return positions
}

func a2AppendMediaHistoryCall(t *testing.T, f *imageSocketFixture, call session.ToolCall) {
	t.Helper()
	require.NoError(t, f.store.AppendTranscriptStrict(f.sid, session.TranscriptEntry{
		ID: "entry-" + string(call.ID), Type: session.EntryTypeToolCall, Role: "assistant", AgentID: "mia",
		Timestamp: time.Now().UTC(), ViewMembership: session.ViewMembershipChat, ToolCalls: []session.ToolCall{call},
	}))
}

func a2OrdinaryHistoryFile(t *testing.T, f *imageSocketFixture, name, caption string) generated.MediaPart {
	t.Helper()
	path := filepath.Join(f.work, name)
	require.NoError(t, os.WriteFile(path, []byte("An ordinary file for this history page."), 0o600))
	return a2StoreHistoryPart(t, f, path, name, "text/plain", "file", caption, name)
}

func a2StoreHistoryPart(t *testing.T, f *imageSocketFixture, path, name, mime, kind, caption, scope string) generated.MediaPart {
	t.Helper()
	ref, err := f.loop.GetMediaStore().Store(path, media.MediaMeta{Filename: name, ContentType: mime, CleanupPolicy: media.CleanupPolicyForgetOnly},
		media.SessionInlineScopePrefix+f.sid+"-"+scope)
	require.NoError(t, err)
	id, ok := strings.CutPrefix(ref, "media://")
	require.True(t, ok)
	return generated.MediaPart{Type: kind, Url: "/api/v1/media/" + id, Filename: name, ContentType: mime,
		Caption: &caption, LibraryRef: &generated.LibraryRef{WorkspaceId: f.ws, Path: name}}
}

func a2HistoryPartRef(t *testing.T, part generated.MediaPart) string {
	t.Helper()
	id, ok := strings.CutPrefix(part.Url, "/api/v1/media/")
	require.True(t, ok)
	return "media://" + id
}

func a2SavedHistoryMediaCall(t *testing.T, id, tool string, parts ...generated.MediaPart) session.ToolCall {
	t.Helper()
	rows := make([]any, 0, len(parts))
	for _, part := range parts {
		rows = append(rows, map[string]any{"ref": a2HistoryPartRef(t, part), "filename": part.Filename,
			"content_type": part.ContentType, "type": part.Type, "caption": *part.Caption})
	}
	return session.ToolCall{ID: session.ToolCallID(id), Tool: tool, Status: "success", Result: map[string]any{"media": rows}}
}
