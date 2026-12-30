// Chat system lines survive a reload and history paging: notifications-spec.md
// §7.5 (history integration items 1–4), scenarios S-55 and S-106, test plan
// T-28; notifications-1604-landing2-spec.md FR-L2-1.
package gateway

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const t28OrdinaryRow = "row t28-before 1"

// t28Page reads the latest prepared history page: the one the REST messages
// route serves and the one whose frames a reload replays (§7.5 items 3 and 4).
func t28Page(t *testing.T, f *stopHelperApprovalFixture, sid string) preparedHistoryPage {
	t.Helper()
	request, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 20, MinRows: 1},
		historyPageProjectionDeps{ToolStore: newToolResultStore(os.Getenv("OMNIPUS_HOME"))})
	require.NoError(t, err)
	page, err := request.Read(context.Background(), f.al.GetSessionStore())
	require.NoError(t, err, "S-106: a saved system line never breaks a history page")
	return page
}

// t28Attach is what a reloaded tab does: a new connection attaches to the chat.
func t28Attach(t *testing.T, f *stopHelperApprovalFixture, sid, chatID string) []wireFrame {
	t.Helper()
	view := &attachFixture{h: f.h, store: f.al.GetSessionStore(), sid: sid}
	conn := view.newConn(chatID)
	conn.userID = f.wc.userID
	f.h.handleAttachSession(context.Background(), chatID, sid, nil, conn)
	return pagingDrain(t, conn)
}

// assertT28HistoryCopies checks the historical copies of the lines: each once,
// in order, with the live content and nothing else, and stamped with where it
// came from (§7.5: live seq and history_origin differ by design).
func assertT28HistoryCopies(t *testing.T, where string, frames [][]byte, want []map[string]any) {
	t.Helper()
	var lines []map[string]any
	for _, raw := range frames {
		var frame struct {
			Type   string         `json:"type"`
			Line   map[string]any `json:"line"`
			Origin *struct {
				Position string `json:"position"`
			} `json:"history_origin"`
		}
		require.NoError(t, json.Unmarshal(raw, &frame), "%s: %s", where, raw)
		if frame.Type != "system_line" {
			continue
		}
		require.NotNil(t, frame.Origin, "%s: §7.5: every historical copy carries history_origin", where)
		assert.NotEmpty(t, frame.Origin.Position, "%s: §7.5: the origin names the history position", where)
		lines = append(lines, frame.Line)
	}
	assert.Equal(t, want, lines, "%s: S-55: the live content, once per line_id, in order", where)
}

func t28JSONObject(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var object map[string]any
	require.NoError(t, json.Unmarshal(encoded, &object))
	return object
}

func t28Raw(frames []wireFrame) [][]byte {
	raw := make([][]byte, 0, len(frames))
	for _, frame := range frames {
		raw = append(raw, frame.raw)
	}
	return raw
}

func TestSystemLineHistoryContract(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	owner := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
	f.al.SetEventSyncTap(func(event agent.Event) { f.h.hubSyncTap(event) })
	pagingSeed(t, f.al.GetSessionStore(), owner, "t28-before", 1)

	// Instrument control: the same readers see the ordinary row before any line.
	before := t28Page(t, f, owner)
	require.Len(t, before.Response.Entries, 1, "control: the page holds the ordinary row")
	require.Equal(t, t28OrdinaryRow, t28JSONObject(t, before.Response.Entries[0])["content"])
	beforeReload := t28Attach(t, f, owner, "t28-reload-before")
	require.GreaterOrEqual(t, indexOfType(beforeReload, "catch_up_complete"), 0, "control: the reload completes")
	require.Contains(t, joinFrames(t28Raw(beforeReload)), t28OrdinaryRow, "control: the reload replays history")

	// Two real Stop outcome producers (FR-L2-3); each line arrives live.
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 2, "FR-L2-3: the originating chat receives both lines")
	live := []l2StopLineFrame{
		assertL2StopSystemLine(t, frames[0], owner, l2StopLatch),
		assertL2StopSystemLine(t, frames[1], owner, l2StopApproved),
	}
	want := []map[string]any{live[0].Line, live[1].Line}
	assert.NotEqual(t, live[0].Line["line_id"], live[1].Line["line_id"], "§7.5: line_id identifies one line")

	after := t28Page(t, f, owner)

	// Replayed frames of the prepared page (§7.5 items 2 and 3).
	assertT28HistoryCopies(t, "history page frames", after.ReplayFrames, want)

	// REST messages: Message.system_line (§7.5 items 1 and 4).
	var restLines []map[string]any
	for _, entry := range after.Response.Entries {
		object := t28JSONObject(t, entry)
		if object["system_subtype"] != "system_line" {
			continue
		}
		assert.Equal(t, "system", object["type"], "§7.5: a saved line is a system entry")
		line, ok := object["system_line"].(map[string]any)
		require.True(t, ok, "§7.5: REST history carries Message.system_line")
		restLines = append(restLines, line)
	}
	assert.Equal(t, want, restLines, "S-55: REST history shows each line once with the live content")

	// The page weighs the line like every other carrier (§7.5 item 3).
	var lineBytes int
	for _, raw := range after.ReplayFrames {
		if decodeWire(t, raw).Type == "system_line" {
			lineBytes += len(raw)
		}
	}
	assert.Positive(t, lineBytes, "instrument: the page frames contain the lines")
	assert.GreaterOrEqual(t, after.Response.PageInfo.ProjectedBytes-before.Response.PageInfo.ProjectedBytes, int64(lineBytes),
		"S-106: the page byte budget counts the lines' encoded bytes")

	// A reload after the fact (§7.5: replay re-emits the line).
	reload := t28Attach(t, f, owner, "t28-reload")
	require.GreaterOrEqual(t, indexOfType(reload, "catch_up_complete"), 0, "S-106: the reload completes")
	assertT28HistoryCopies(t, "reload", t28Raw(reload), want)
}
