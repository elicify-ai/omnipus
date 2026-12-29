package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	quotedAddressName  = "paper-linen"
	quotedAddressValue = "quiet-plum"
	quotedAddressClean = "Check https://[redacted]@host.example:8443/v1 for details."
)

// Clean addresses in quoted provider messages (§15.1 M3). Use a synthetic
// provider response and an in-memory wire, not a listening server.
func Test1604QuotedAddressTurn(t *testing.T) {
	for _, tc := range []struct{ name, signIn string }{
		{"pair", quotedAddressName + ":" + quotedAddressValue},
		{"one_part", quotedAddressValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			words := "Check https://" + tc.signIn + "@host.example:8443/v1 for details."
			ctx, cancel := context.WithTimeout(t.Context(), busDeliveryTimeout)
			defer cancel()
			fixture, sid, frames, logPath := runQuotedAddressTurn(t, ctx, words)
			t.Run("live", func(t *testing.T) { checkQuotedAddressLive(t, sid, frames) })
			reopened, err := session.NewUnifiedStoreWithHome(fixture.store.BaseDir(), fixture.home)
			require.NoError(t, err)
			records, err := reopened.ReadTranscript(sid)
			require.NoError(t, reopened.Close())
			require.NoError(t, err)
			record := readQuotedAddressArchive(t, records)
			t.Run("saved", func(t *testing.T) {
				assert.Equal(t, quotedAddressClean, record.ErrorProviderSays, "saved provider words keep the endpoint and clean the sign-in part")
				assert.Contains(t, record.Content, `"`+quotedAddressClean+`"`, "saved reply quotes the cleaned provider words")
				checkQuotedAddressFiles(t, filepath.Join(fixture.store.BaseDir(), sid), record.ID)
			})
			t.Run("replay", func(t *testing.T) {
				checkQuotedAddressReplay(t, ctx, fixture.handler, sid, record.ID)
			})
			t.Run("older", func(t *testing.T) { checkOlderQuotedAddress(t, fixture, sid, record) })
			t.Run("log", func(t *testing.T) { checkQuotedAddressLog(t, logPath) })
		})
	}
}

func runQuotedAddressTurn(t *testing.T, ctx context.Context, words string) (*historyD16Harness, string, [][]byte, string) {
	t.Helper()
	home, cfg := historyD16Config(t)
	body, err := json.Marshal(map[string]any{"error": map[string]string{"message": words}})
	require.NoError(t, err)
	failure := &providers.FailoverError{
		Reason: providers.FailoverOverloaded, Provider: "openrouter", Model: "d16-frozen-model",
		Status: http.StatusServiceUnavailable,
		Wrapped: &common.ProviderError{
			Status: http.StatusServiceUnavailable, ContentType: "application/json", Host: "provider.example",
			Body: string(body), BodyPreview: string(body),
		},
	}
	provider := testutil.NewScenario()
	for range 12 {
		provider.WithError(failure)
	}
	logPath := filepath.Join(t.TempDir(), "turn.jsonl")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	messages := bus.NewMessageBus()
	t.Cleanup(messages.Close)
	loop := mustAgentLoop(t, cfg, messages, provider)
	loop.SetProviderRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	hub := newWSHandler(messages, loop, "")
	t.Cleanup(func() { loop.SetEventSyncTap(nil) })
	fixture := &historyD16Harness{t: t, home: home, store: loop.GetSessionStore(), handler: hub, api: &restAPI{agentLoop: loop, homePath: home}}
	sid := fixture.session()
	peer, wire := makeForwarderTestConn(128)
	t.Cleanup(peer.close)
	const chatID = "quoted-address-fixture"
	bindTestConnToSession(hub, chatID, sid, peer)
	_, err = loop.ProcessScheduled(ctx, "mia", sid, "Say hello.", "webchat", chatID)
	require.ErrorContains(t, err, "status=503", "the provider failure ended the real turn")
	require.Positive(t, provider.CallCount(), "the configured provider received the turn")
	return fixture, sid, drainQuotedAddressFrames(t, wire), logPath
}

// Neither harness connection has a background reader. If the test buffer
// filled, the overflow mover could still be holding frames when we inspect it.
func drainQuotedAddressFrames(t *testing.T, wire chan []byte) [][]byte {
	t.Helper()
	frames := drainAllFrames(wire)
	require.Less(t, len(frames), cap(wire), "the in-memory queue never filled")
	return frames
}

func checkQuotedAddressLive(t *testing.T, sid string, frames [][]byte) {
	t.Helper()
	var errorsOnWire [][]byte
	for _, raw := range frames {
		if historyD16Type(t, raw) == "error" {
			errorsOnWire = append(errorsOnWire, raw)
		}
	}
	require.Len(t, errorsOnWire, 1, "the turn produced exactly one live error")
	var frame generated.ErrorFrame
	require.NoError(t, json.Unmarshal(errorsOnWire[0], &frame))
	require.NotNil(t, frame.SessionId)
	require.Equal(t, sid, *frame.SessionId)
	require.NotNil(t, frame.Payload)
	llm := frame.Payload.LlmError
	require.Equal(t, "provider_error", llm.Code)
	require.NotNil(t, llm.ProviderSays, "the live carrier quotes the provider")
	assert.Equal(t, quotedAddressClean, *llm.ProviderSays, "live provider words keep the endpoint and clean the sign-in part")
	assert.Contains(t, frame.Message, `"`+quotedAddressClean+`"`, "live reply quotes the cleaned provider words")
	checkQuotedAddressFrameBytes(t, frames, "all live turn frames contain neither sign-in part")
}

func readQuotedAddressArchive(t *testing.T, rows []session.TranscriptEntry) session.TranscriptEntry {
	t.Helper()
	var failures []session.TranscriptEntry
	for _, row := range rows {
		if row.Status == "error" || row.ErrorCode != "" {
			failures = append(failures, row)
		}
	}
	require.Len(t, failures, 1, "the reopened archive contains exactly one failed reply")
	require.Equal(t, "provider_error", failures[0].ErrorCode)
	require.Equal(t, "error", failures[0].Status)
	require.NotEmpty(t, failures[0].ID)
	return failures[0]
}

func checkQuotedAddressFiles(t *testing.T, dir, entryID string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var matchingFailureLines int
	var uncleanFiles []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if name != "transcript.jsonl" {
			// Rollover retains an ISO date in the partition filename.
			if _, err := time.Parse(time.DateOnly, strings.TrimSuffix(name, ".jsonl")); err != nil {
				continue
			}
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		if hasQuotedAddressParts(string(raw)) {
			uncleanFiles = append(uncleanFiles, name)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var row session.TranscriptEntry
			require.NoError(t, json.Unmarshal([]byte(line), &row))
			if row.ID == entryID && row.Status == "error" && row.ErrorCode == "provider_error" {
				matchingFailureLines++
			}
		}
	}
	require.Equal(t, 1, matchingFailureLines, "the physical archive contains the addressed failure")
	assert.Empty(t, uncleanFiles, "raw transcript files contain neither sign-in part")
}

func checkQuotedAddressReplay(t *testing.T, ctx context.Context, h *WSHandler, sid, id string) {
	t.Helper()
	peer, wire := makeForwarderTestConn(128)
	t.Cleanup(peer.close)
	request := generated.AttachSessionFrame{Type: "attach_session", SessionId: sid}
	raw, err := json.Marshal(request)
	require.NoError(t, err)
	reader := &wsHandlerReadLoop{h: h, ctx: ctx, wc: peer, chatID: "quoted-address-reload"}
	require.Equal(t, wsHandlerReadLoopNext, reader.dispatchFrame(raw, wsTypeOnly{Type: request.Type}))
	frames := drainQuotedAddressFrames(t, wire)
	var snapshots []generated.SessionSnapshotFrame
	var completions []generated.CatchUpCompleteFrame
	var failures []generated.ReplayErrorFrame
	var snapshotAt, failureAt, completionAt int
	for i, raw := range frames {
		switch historyD16Type(t, raw) {
		case "session_snapshot":
			var frame generated.SessionSnapshotFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			snapshots = append(snapshots, frame)
			snapshotAt = i
		case "replay_error":
			var frame generated.ReplayErrorFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			failures = append(failures, frame)
			failureAt = i
		case "catch_up_complete":
			var frame generated.CatchUpCompleteFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			completions = append(completions, frame)
			completionAt = i
		}
	}
	require.Len(t, snapshots, 1, "a fresh attach uses the saved-history snapshot")
	require.Equal(t, sid, snapshots[0].SessionId)
	require.Len(t, completions, 1, "the fresh attach reaches the completion boundary")
	require.Equal(t, sid, completions[0].SessionId)
	require.Equal(t, "snapshot", completions[0].Mode)
	require.Equal(t, snapshots[0].Seq, completions[0].Seq)
	require.Len(t, failures, 1, "new socket reloads exactly one saved error")
	require.Less(t, snapshotAt, failureAt, "the snapshot starts before error replay")
	require.Less(t, failureAt, completionAt, "the saved error is delivered before completion")
	frame := failures[0]
	require.Equal(t, sid, frame.SessionId)
	require.Equal(t, id, frame.EntryId)
	require.NotNil(t, frame.Payload)
	llm := frame.Payload.LlmError
	require.Equal(t, "provider_error", llm.Code)
	require.NotNil(t, llm.ProviderSays, "replay quotes the provider again")
	assert.Equal(t, quotedAddressClean, *llm.ProviderSays, "replay provider words keep the endpoint and clean the sign-in part")
	assert.Contains(t, frame.Message, `"`+quotedAddressClean+`"`, "replay reply quotes the cleaned provider words")
	checkQuotedAddressFrameBytes(t, frames, "all reload frames contain neither sign-in part")
}

func checkQuotedAddressFrameBytes(t *testing.T, frames [][]byte, marker string) {
	t.Helper()
	var unclean []int
	for i, frame := range frames {
		if hasQuotedAddressParts(string(frame)) {
			unclean = append(unclean, i)
		}
	}
	assert.Empty(t, unclean, marker)
}

func checkOlderQuotedAddress(t *testing.T, h *historyD16Harness, sid string, saved session.TranscriptEntry) {
	t.Helper()
	id := saved.ID
	for i := range 20 {
		require.NoError(t, h.store.AppendTranscriptStrict(sid, session.TranscriptEntry{
			ID: fmt.Sprintf("newer-address-fixture-%02d", i), Role: "user", AgentID: "mia", Content: "Later user message.",
			Timestamp: saved.Timestamp.Add(time.Duration(i+1) * time.Second), ViewMembership: session.ViewMembershipChat,
		}))
	}
	latest := h.page(sid, "?limit=20&min_rows=20")
	require.True(t, latest.HasEarlier, "the failed reply is behind a real returned boundary")
	require.NotNil(t, latest.NextBefore)
	require.NotContains(t, pagingIDs(latest), id, "the failed reply is not in the latest page")
	older := pagingRequest(h.api, sid, "limit=20&min_rows=20&before="+url.QueryEscape(*latest.NextBefore))
	require.Equal(t, http.StatusOK, older.Code)
	var page generated.SessionHistoryResponse
	require.NoError(t, json.Unmarshal(older.Body.Bytes(), &page))
	require.Equal(t, "older", page.PageInfo.Mode)
	require.Equal(t, sid, page.SessionId)
	for _, row := range page.Entries {
		if row.Id == id {
			require.NotNil(t, row.Content, "the older public row carries the reply's text")
			assert.Contains(t, *row.Content, `"`+quotedAddressClean+`"`, "older history quotes the cleaned provider words")
			assertAddressPartsAbsent(t, older.Body.String(), "older history contains neither sign-in part")
			return
		}
	}
	t.Fatal("the older page did not return the saved failure")
}

func checkQuotedAddressLog(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var failureRows []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var entry struct {
			Message   string `json:"message"`
			Component string `json:"component"`
			Error     string `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if entry.Component == "agent" && entry.Message == "LLM call failed" {
			failureRows = append(failureRows, entry.Error)
		}
	}
	require.Len(t, failureRows, 1, "the real failed turn logged one final error")
	require.True(t, strings.Contains(failureRows[0], "Check ") && strings.Contains(failureRows[0], "for details."), "the log instrument saw the provider's quoted diagnostic")
	assertAddressPartsAbsent(t, string(raw), "final error log contains neither sign-in part")
}

func hasQuotedAddressParts(text string) bool {
	return strings.Contains(text, quotedAddressName) || strings.Contains(text, quotedAddressValue)
}

func assertAddressPartsAbsent(t *testing.T, text, marker string) {
	t.Helper()
	assert.False(t, hasQuotedAddressParts(text), marker)
}
