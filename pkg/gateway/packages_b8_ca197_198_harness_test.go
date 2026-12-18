package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

// not-wire-format: local setup; all public responses use generated carriers.
type ca197UndoFixture struct {
	f        *b8GatewayFixture
	u        *packageUndoRun
	id, sid  string
	sessions *session.UnifiedStore
	before   agentstore.RawState
	message  session.TranscriptEntry
}

func ca197PrepareUndo(t *testing.T) *ca197UndoFixture {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	got := b8Apply(t, f, f.first, "new", nil, nil)
	require.Equal(t, http.StatusOK, got.Code, "real Apply; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	require.Len(t, result.Created, 1)
	id := result.Created[0].NewId
	before, err := agentstore.New(f.api.homePath).ReadRaw(id)
	require.NoError(t, err)
	require.True(t, before.Entity.Present)
	sessions := f.api.agentLoop.GetSessionStore()
	require.NotNil(t, sessions)
	sid, err := session.MainSessionID(f.ws, id)
	require.NoError(t, err)
	meta, err := sessions.GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, []string{id}, meta.AgentIDs)
	u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
	require.NoError(t, u.load())
	t.Cleanup(u.close)
	require.Empty(t, u.j.Items, "agents-only bundle: no workspace inverse supplies marks")
	require.NoError(t, u.decide())
	require.Len(t, u.agents, 1)
	require.Empty(t, u.agents[0].kept)
	require.Equal(t, u.agents[0].base.Parts, u.agents[0].approved)
	require.Equal(t, meta.UpdatedAt.UTC().Format(time.RFC3339Nano), u.agents[0].approved[packageAgentPart(id, "session:"+sid)])
	require.NoError(t, u.writeIntent())
	require.Empty(t, u.loop.UndoMarks())
	return &ca197UndoFixture{f: f, u: u, id: id, sid: sid, sessions: sessions, before: before,
		message: session.TranscriptEntry{ID: "ca197-person-continued", Role: "user", AgentID: id,
			Content: "Keep this message written during Undo.", Timestamp: meta.UpdatedAt.Add(time.Second)}}
}

func ca197Answer(t *testing.T, x *ca197UndoFixture) gen.PackageImportUndoResult {
	t.Helper()
	w := httptest.NewRecorder()
	x.u.answer(w)
	require.Equal(t, http.StatusOK, w.Code, "real answer; body=%s", w.Body.String())
	var answer gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	require.Equal(t, x.f.id, answer.StagingId)
	return answer
}

func ca197RequireKept(t *testing.T, x *ca197UndoFixture, answer gen.PackageImportUndoResult) {
	t.Helper()
	after, err := agentstore.New(x.f.api.homePath).ReadRaw(x.id)
	require.NoError(t, err)
	require.Equal(t, x.before, after, "late change keeps exact original agent files")
	require.Empty(t, answer.RemovedItems)
	require.Len(t, answer.KeptItems, 1)
	require.Equal(t, "agent:"+specSourceID, answer.KeptItems[0].Ref)
	require.Equal(t, "changed_during_undo", string(answer.KeptItems[0].Reason))
	require.NotNil(t, answer.KeptItems[0].TargetId)
	require.Equal(t, x.id, *answer.KeptItems[0].TargetId)
	j, err := omnpkg.ReadJournal(x.u.dir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalRolledBack, j.State)
	require.Len(t, j.Items, 1)
	require.Equal(t, "changed_during_undo", j.Items[0].KeptReason)
	entries, err := x.sessions.ReadTranscript(x.sid)
	require.NoError(t, err, "person's continued session survives")
	require.Len(t, entries, 1)
	require.Equal(t, x.message.ID, entries[0].ID)
	require.Equal(t, x.message.Content, entries[0].Content)
}

// not-wire-format: a transparent scheduling/observation wrapper, not fake data.
type ca197SessionEdge struct {
	systools.AgentSessionStore
	beforeList func(int)
	calls      int
}

func (s *ca197SessionEdge) ListSessionsFiltered(keep func(*session.UnifiedMeta) bool) ([]*session.UnifiedMeta, error) {
	s.calls++
	s.beforeList(s.calls)
	return s.AgentSessionStore.ListSessionsFiltered(keep)
}

func ca197AppendConcurrently(t *testing.T, x *ca197UndoFixture) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- x.sessions.AppendTranscript(x.sid, x.message) }()
	require.NoError(t, <-done, "real session writer finishes while Undo is at the chosen boundary")
	entries, err := x.sessions.ReadTranscript(x.sid)
	require.NoError(t, err)
	require.Len(t, entries, 1, "instrument: the new archive entry really exists before removal continues")
	require.Equal(t, x.message.ID, entries[0].ID)
	require.Equal(t, x.message.Content, entries[0].Content)
}
