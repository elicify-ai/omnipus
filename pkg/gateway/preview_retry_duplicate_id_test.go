// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// #1610 refusal: when the
// requested call id is not unique in the chat, Retry is REFUSED — the settle
// addresses the physically last carrier of the id
// (transcript_effects.go::LocateChatToolCall) while the check reads the
// first, so picking either occurrence could render one call's file and
// settle the result onto the other's record. Oracles from the decisions,
// never from the code:
//   - two preview calls sharing one id → refused, before admission and
//     before any source read; nothing opened, nothing settled or written;
//   - a preview call whose id is shared with a DIFFERENT tool's call is
//     equally ambiguous (the settle matches any carrier of the id) →
//     refused;
//   - an EMPTY id is refused even when it matches exactly once, and when
//     every call shares it (the shape of a provider that omits ids) —
//     with such a provider Retry is never available; the preview itself
//     works;
//   - a unique id keeps today's success path unchanged. Relied-on existing
//     test: TestOfficePreview_RetryOffpageSnapshotKeepsSavedGroup
//     (202 → real render → settle → snapshot, unique id).
//
// No ids are generated anywhere here and the provider surface is untouched.
// The refusal sentence is the approved user-facing wording; the tests
// assert it exactly, alongside the status and the code.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

// seedPreviewCall appends one preview_document chat record with the given
// call id, pointing at source (a real Library file) with a rendered-but-
// unavailable record — the realistic pre-Retry state.
func seedPreviewCall(t *testing.T, f *officeRetryFixture, entryID, callID, source string, data []byte) {
	t.Helper()
	tc := previewToolCall(session.ToolCallID(callID), "report.pdf", officeRetryDigest(data), 1, 1, 1, "unavailable", "renderer_failed", nil)
	tc.Parameters = map[string]any{"file": source, "pages": "1"}
	require.NoError(t, f.api.agentLoop.GetSessionStore().AppendTranscriptStrict(f.sid, session.TranscriptEntry{
		ID: entryID, Type: session.EntryTypeToolCall, Role: "assistant", AgentID: "mia",
		Timestamp: time.Now(), ViewMembership: session.ViewMembershipChat, ToolCalls: []session.ToolCall{tc},
	}))
}

// seedOtherToolCall appends one non-preview chat record carrying callID —
// the cross-tool duplicate shape.
func seedOtherToolCall(t *testing.T, f *officeRetryFixture, entryID, callID, tool string) {
	t.Helper()
	tc := session.ToolCall{ID: session.ToolCallID(callID), Tool: tool, Status: "success", Result: map[string]any{"text": "ok"}}
	require.NoError(t, f.api.agentLoop.GetSessionStore().AppendTranscriptStrict(f.sid, session.TranscriptEntry{
		ID: entryID, Type: session.EntryTypeToolCall, Role: "assistant", AgentID: "mia",
		Timestamp: time.Now(), ViewMembership: session.ViewMembershipChat, ToolCalls: []session.ToolCall{tc},
	}))
}

// retryCallID POSTs the retry route for callID as a person, like
// officeRetryFixture.retry but for an arbitrary id.
func retryCallID(t *testing.T, f *officeRetryFixture, callID string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+f.sid+"/previews/"+callID+"/retry", nil)
	r = r.WithContext(contextWithUser(r.Context(), "alice"))
	w := httptest.NewRecorder()
	f.api.HandleSessions(w, r)
	return w
}

// seedLibraryFile writes data into the session workspace's work folder under
// rel, like the authority tests do.
func seedLibraryFile(t *testing.T, f *officeRetryFixture, rel string, data []byte) string {
	t.Helper()
	path := filepath.Join(workDir(f.api, f.wsID), rel)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// requireDuplicateRefusal asserts the duplicate-id refusal: 409 with the
// new code, the exact approved sentence, and no source path echoed (the
// route never echoes a source).
func requireDuplicateRefusal(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusConflict, w.Code, "%s", w.Body.String())
	var response generated.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.NotNil(t, response.Code, "%s", w.Body.String())
	require.Equal(t, "preview_call_id_not_unique", *response.Code)
	require.Equal(t,
		"This preview cannot be retried here. Ask the agent to preview the file again.",
		response.Error, "the approved refusal sentence, verbatim")
	require.NotContains(t, w.Body.String(), ".pdf", "refusal must not echo a source path")
}

// requireEmptyIDRefused asserts the empty-id refusal (the route's existing
// guard): 404, plain "preview not found", no code field.
func requireEmptyIDRefused(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusNotFound, w.Code, "%s", w.Body.String())
	require.Contains(t, w.Body.String(), "preview not found")
}

// TestPreviewRetry_DuplicateCallIDRefused is the decision's main case: two
// preview calls share one id (two DIFFERENT files, so picking an occurrence
// could show pages of the wrong file) → refused; nothing opened, nothing
// settled or written.
func TestPreviewRetry_DuplicateCallIDRefused(t *testing.T) {
	f := newOfficeRetryFixture(t)
	data1, data2 := officepreview.PDF(1), officepreview.PDF(2)
	seedLibraryFile(t, f, "a.pdf", data1)
	seedLibraryFile(t, f, "b.pdf", data2)
	seedPreviewCall(t, f, "dup-entry-1", "retry-original-call", "a.pdf", data1)
	seedPreviewCall(t, f, "dup-entry-2", "retry-original-call", "b.pdf", data2)

	// No renderer is registered on purpose: the refusal must happen before
	// admission and before any source open, so the shared preview service is
	// never needed. (A run that wrongly proceeds cannot fake a 409 — with no
	// renderer it would fail 503 instead.)
	w := retryCallID(t, f, "retry-original-call")
	requireDuplicateRefusal(t, w)

	// Nothing settled: the settle's own address
	// (UnifiedStore.LocateChatToolCall, the physically last carrier) still
	// holds the original unavailable record, with no media added.
	store := f.api.agentLoop.GetSessionStore()
	_, call, found, err := store.LocateChatToolCall(f.sid, "retry-original-call")
	require.NoError(t, err)
	require.True(t, found)
	record, _ := call.Result["preview"].(map[string]any)
	require.Equal(t, "unavailable", record["outcome"], "the settle-target record must be untouched")
	// The record shape always carries a media list; "nothing settled" means
	// the list stayed empty, never that the key is absent.
	media, hasMedia := call.Result["media"].([]any)
	require.True(t, hasMedia, "the record shape holds")
	require.Empty(t, media, "no media was settled onto the last carrier")

	// Nothing written: both duplicate records still carry their original
	// outcome.
	entries, err := store.ReadTranscript(f.sid)
	require.NoError(t, err)
	outcomes := 0
	for _, entry := range entries {
		for _, tc := range entry.ToolCalls {
			if string(tc.ID) != "retry-original-call" {
				continue
			}
			outcomes++
			rec, _ := tc.Result["preview"].(map[string]any)
			require.Equal(t, "unavailable", rec["outcome"], "record %s unchanged", entry.ID)
		}
	}
	require.Equal(t, 2, outcomes, "both duplicate records still present")

	// Nothing delivered: no MediaFrame for the call reached the bound conn.
	require.Empty(t, f.conn.sendCh, "a refusal sends no frame")
}

// TestPreviewRetry_CrossToolDuplicateIDRefused pins the id-level rule: a
// preview call whose id is later reused by a DIFFERENT tool is equally
// ambiguous — the settle addresses the last carrier of the id whatever its
// tool, so Retry must refuse instead of settling preview media onto the
// other tool's record.
func TestPreviewRetry_CrossToolDuplicateIDRefused(t *testing.T) {
	f := newOfficeRetryFixture(t)
	data := officepreview.PDF(1)
	seedLibraryFile(t, f, "a.pdf", data)
	seedPreviewCall(t, f, "x-entry-1", "shared-call", "a.pdf", data)
	seedOtherToolCall(t, f, "x-entry-2", "shared-call", "read_file")

	w := retryCallID(t, f, "shared-call")
	requireDuplicateRefusal(t, w)

	_, call, found, err := f.api.agentLoop.GetSessionStore().LocateChatToolCall(f.sid, "shared-call")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "read_file", call.Tool, "the last carrier is the other tool's record and stays untouched")
}

// TestPreviewRetry_EmptyCallIDRefused pins the empty-id rule: an empty id is refused even when it matches exactly once,
// and when every call in the chat shares the same empty id — the
// provider-omits-ids shape.
func TestPreviewRetry_EmptyCallIDRefused(t *testing.T) {
	f := newOfficeRetryFixture(t)
	data := officepreview.PDF(1)
	seedLibraryFile(t, f, "a.pdf", data)

	// A single empty-id call in the chat.
	seedPreviewCall(t, f, "empty-entry-1", "", "a.pdf", data)
	w := retryCallID(t, f, "")
	requireEmptyIDRefused(t, w)

	// The duplicated empty-id shape: every preview call carries "".
	seedPreviewCall(t, f, "empty-entry-2", "", "a.pdf", data)
	w = retryCallID(t, f, "")
	requireEmptyIDRefused(t, w)

	// Control: a UNIQUE non-empty id in the same chat is not made ambiguous
	// by the empty carriers — it must not get the duplicate refusal. With no
	// renderer registered the run correctly fails further down (503); the
	// oracle is only that it is NOT the duplicate refusal.
	seedPreviewCall(t, f, "unique-entry", "unique-call", "a.pdf", data)
	w = retryCallID(t, f, "unique-call")
	require.NotEqual(t, http.StatusConflict, w.Code, "%s", w.Body.String())
}

// TestPreviewRetry_UnknownCallStillNotFound pins the genuine not-found case
// (steering 07:43Z): the approved duplicate-id sentence must not touch the
// plain 404 "preview not found" a request gets when no record carries the
// requested id at all.
func TestPreviewRetry_UnknownCallStillNotFound(t *testing.T) {
	f := newOfficeRetryFixture(t)
	data := officepreview.PDF(1)
	seedLibraryFile(t, f, "a.pdf", data)
	seedPreviewCall(t, f, "known-entry", "known-call", "a.pdf", data)

	w := retryCallID(t, f, "no-such-call")
	require.Equal(t, http.StatusNotFound, w.Code, "%s", w.Body.String())
	require.Contains(t, w.Body.String(), "preview not found")
}
