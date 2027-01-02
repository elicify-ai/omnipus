package gateway

// Oracle: notifications spec S-59 (FR-035): once a newer turn exists after the
// one the restart cut, the restart notice is gone. The screens read the session
// list and the chat detail, so after the new turn ends neither may still say the
// chat was interrupted: lifecycle_state "done" (a finished turn is stored
// completed and shown done) and no stop_note.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestI1NewTurnAfterRestartLeavesNoInterruption(t *testing.T) {
	// A real turn cut by killing its process, then a real gateway boot.
	m := i1KillAdmittedRoot(t)
	t.Setenv("OMNIPUS_HOME", m.Config.Agents.Defaults.Home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	al, stg, p, msgBus := i1ReopenAndBoot(t, m)
	api := &restAPI{agentLoop: al, allowedOrigin: "http://localhost:3000", homePath: m.Config.Agents.Defaults.Home}

	sessionRow := func() (generated.Session, generated.SessionDetail) {
		t.Helper()
		w := httptest.NewRecorder()
		api.HandleSessions(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?flat=true", nil))
		require.Equal(t, http.StatusOK, w.Code, "session list: %s", w.Body.String())
		var page generated.SessionPage
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
		var rows []generated.Session
		for _, row := range page.Sessions {
			if row.Id == m.Root {
				rows = append(rows, row)
			}
		}
		require.Len(t, rows, 1, "the cut chat is listed once")
		w = httptest.NewRecorder()
		api.HandleSessions(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+m.Root, nil))
		require.Equal(t, http.StatusOK, w.Code, "chat detail: %s", w.Body.String())
		var detail generated.SessionDetail
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &detail))
		return rows[0], detail
	}

	// Before the new turn the list must show the cut, or the check after it proves nothing.
	row, detail := sessionRow()
	require.NotNil(t, row.LifecycleState)
	require.Equal(t, generated.SessionLifecycleStateInterrupted, *row.LifecycleState, "the restart-cut chat reads interrupted before the new turn")
	require.NotNil(t, row.StopNote)
	require.Equal(t, generated.SessionStopNoteCause(session.StopCauseRestart), row.StopNote.Cause)
	require.NotNil(t, detail.Session.LifecycleState)
	require.Equal(t, string(generated.SessionLifecycleStateInterrupted), string(*detail.Session.LifecycleState))

	// A person sends a new message in the same chat; the turn runs and ends.
	cut, err := stg.lifecycleStore.Load(m.Root)
	require.NoError(t, err)
	h := newWSHandler(msgBus, al, "")
	msgBus.SetStreamDelegate(h)
	wc, _ := makeForwarderTestConn(256)
	meta, err := al.GetSessionStore().GetMeta(m.Root)
	require.NoError(t, err)
	wc.userID = meta.Owner
	ctx, cancel := context.WithCancel(context.Background())
	var releaseOnce, closeOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(p.release) }) }
	runDone := make(chan error, 1)
	go func() { runDone <- al.Run(ctx) }()
	finish := func() { closeOnce.Do(func() { release(); cancel(); al.Close() }) }
	t.Cleanup(func() { finish(); <-runDone })
	reader := &wsHandlerReadLoop{h: h, wc: wc, ctx: ctx, chatID: "i1-new-turn-chat"}
	root := m.Root
	frame := generated.MessageFrame{Type: string(generated.WsFrameTypeMessage), SessionId: &root, Content: "Please continue.", AgentId: &cut.AgentID, Metadata: map[string]any{"workspace_id": cut.WorkspaceID}}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	require.Equal(t, wsHandlerReadLoopNext, reader.dispatchFrame(raw, wsTypeOnly{Type: string(generated.WsFrameTypeMessage)}))
	select {
	case <-p.entered:
	case <-time.After(cancelTestTurnStartDeadline):
		t.Fatal("the new message never reached the model")
	}
	release()
	select {
	case answer := <-msgBus.OutboundChan():
		require.Equal(t, root, answer.SessionID)
		require.Equal(t, uatD2bFinalAnswer, answer.Content)
	case <-time.After(cancelTestTurnStartDeadline):
		t.Fatal("the new turn produced no answer")
	}
	require.Eventually(t, func() bool {
		rec, loadErr := stg.lifecycleStore.Load(root)
		return loadErr == nil && rec.State != session.LifecycleQueued && rec.State != session.LifecycleRunning
	}, cancelTestTurnStartDeadline, 10*time.Millisecond, "the new turn never ended on the saved record")

	row, detail = sessionRow()
	if assert.NotNil(t, row.LifecycleState) {
		assert.Equal(t, generated.SessionLifecycleStateDone, *row.LifecycleState, "session list after the new turn ended")
	}
	assert.Nil(t, row.StopNote, "session list keeps no restart note")
	if assert.NotNil(t, detail.Session.LifecycleState) {
		assert.Equal(t, string(generated.SessionLifecycleStateDone), string(*detail.Session.LifecycleState), "chat detail after the new turn ended")
	}
	assert.Nil(t, detail.Session.StopNote, "chat detail keeps no restart note")
}
