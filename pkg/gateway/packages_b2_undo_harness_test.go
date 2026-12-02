package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// b2UndoOpts shapes one apply whose publication phase is driven through the
// existing PublishRename seam. That seam runs inside the join helper's hold of
// the workspace lock, just before agent N's commit rename, so a hook there sees
// agents 1..N-1 published and may use only lock-free direct writes (never the
// delete API, a cascade or a LockID call: the hold is not re-entrant).
type b2UndoOpts struct {
	count   int // agents in the bundle, named "Agent 1" .. "Agent N"
	failAt  int // 1-based publication whose rename fails; 0 = none
	hookAt  int // 1-based publication at which hook runs; 0 = failAt
	prepare func(t *testing.T, r *b2UndoRun)
	hook    func(t *testing.T, r *b2UndoRun, published []string)
}

// not-wire-format: test bookkeeping of one apply run.
type b2UndoRun struct {
	api     *restAPI
	ws      string
	staging string
	calls   []string // agent IDs of the publications, in order
	reloads int
	got     packageHTTP

	// journalDocs/journalRaws are the extended journal (B2A-15) as readable at
	// each publication, in publication order — B2A-15 writes it again before
	// each publication, so every publication must see it with the full list.
	journalDocs []map[string]any
	journalRaws [][]byte

	// audit is the run's audit sink when a test installs it (prepare).
	audit *[]b2AuditEntry
}

func b2RunUndo(t *testing.T, o b2UndoOpts) *b2UndoRun {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	r := &b2UndoRun{api: api}
	r.ws = createWorkspaceViaAPI(t, api, "Destination", "")
	names := make([]string, o.count)
	for i := range names {
		names[i] = fmt.Sprintf("Agent %d", i+1)
	}
	r.staging = b2Preview(t, api, names...).StagingId
	packageT5.Reload = func() (bool, error) {
		r.reloads++
		return true, nil
	}
	hookAt := o.hookAt
	if hookAt == 0 {
		hookAt = o.failAt
	}
	packageT5.PublishRename = func(from, _ string) error {
		id := strings.TrimSuffix(filepath.Base(from), ".pending")
		r.calls = append(r.calls, id)
		n := len(r.calls)
		// B2A-15: the journal is durable again before each publication. A
		// journal that exists but cannot be read is noted and fails the test
		// after the apply; an unreadable journal is never a clean reading.
		doc, raw, present, err := b2ReadRawJSONIfPresent(b2JournalPath(r.api.homePath, r.staging))
		if err != nil {
			t.Errorf("the journal of %s is readable at publication %d: %v", r.staging, n, err)
		} else if present {
			r.journalDocs = append(r.journalDocs, doc)
			r.journalRaws = append(r.journalRaws, raw)
		}
		if o.hook != nil && n == hookAt {
			o.hook(t, r, append([]string(nil), r.calls[:n-1]...))
		}
		if n == o.failAt {
			return fmt.Errorf("b2 seam: publication %d of %s fails", n, id)
		}
		return nil
	}
	if o.prepare != nil {
		o.prepare(t, r)
	}
	r.got = callPackageApply(t, api, r.staging, b2ApplyBody(t, r.ws))
	return r
}

// ids are the new agent IDs in manifest order, read from the journal the run
// captured — at its first publication, or in the pending phase (which never
// reaches one) at the journal's first durable write (B2A-15: the journal lists
// every agent of the import; after the end the journal is gone, so the capture
// is the record).
func (r *b2UndoRun) ids(t *testing.T) []string {
	t.Helper()
	require.NotEmpty(t, r.journalDocs,
		"the journal was readable at the first publication (B2A-15); nothing was captured")
	return b2JournalIDs(t, r.journalDocs[0])
}

// answer is the apply's answer body as generic JSON.
func (r *b2UndoRun) answer(t *testing.T) map[string]any {
	t.Helper()
	return b2JSON(t, r.got.Body)
}

// removedRows lists the removed_with_work rows the answer names: the removed
// agents with the cascade's counts (B2A-19, B2A-21; no why). The contract is
// not frozen yet, so the locator accepts the array at the answer's top level or
// under details, but the name is the concept's.
func (r *b2UndoRun) removedRows(t *testing.T) []map[string]any {
	t.Helper()
	doc := r.answer(t)
	rows, _ := doc["removed_with_work"].([]any)
	if rows == nil {
		details, _ := doc["details"].(map[string]any)
		if details != nil {
			rows, _ = details["removed_with_work"].([]any)
		}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, raw := range rows {
		row, isObj := raw.(map[string]any)
		require.True(t, isObj, "removed_with_work rows are objects")
		out = append(out, row)
	}
	return out
}

// b2RemovedWork returns the removed_with_work row of agent id. There is no
// why: every published agent goes through the cascade (re-pointing table).
func b2RemovedWork(t *testing.T, r *b2UndoRun, id string) map[string]any {
	t.Helper()
	for _, row := range r.removedRows(t) {
		if row["new_id"] == id {
			require.NotContains(t, row, "why", "B2A-18: no why, every published agent goes through the cascade")
			return row
		}
	}
	require.Failf(t, "agent missing from removed_with_work", "agent %s not in %v", id, r.removedRows(t))
	return nil
}

// b2WorkCount reads one numeric counter of a removed_with_work row.
func b2WorkCount(t *testing.T, row map[string]any, key string) float64 {
	t.Helper()
	value, ok := row[key].(float64)
	require.True(t, ok, "removed_with_work row carries %s: %v", key, row)
	return value
}

// b2OtherAgent is the second agent a shared chat names (a session shared by two
// agents, DB2-35 safety rule: a shared session is kept, never deleted).
const b2OtherAgent = "b2-other-agent"

// b2UseChat creates a chat naming agent id through the live session store and
// returns the session folder. With shared set, the identity file also names a
// second agent AND the live store's cached entry is dropped, so the store's own
// listing (the call the cleanup makes, session.UnifiedStore.ListSessionsFiltered)
// reloads the edited identity file and sees one session shared by two agents.
//
// CHECK F1: NewSession caches the one-agent record, and the listing does not
// reread a cached identity, so editing meta.json alone left the live store
// reporting an own (unshared) chat: the fixture passed for a session the cleanup
// would delete. The fixture now asserts, through the live store and before it
// returns, exactly which agents the session names; a cache that still lists one
// agent fails here, not later as a mysterious count.
func b2UseChat(t *testing.T, api *restAPI, id string, shared bool) string {
	t.Helper()
	store := api.agentLoop.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", id)
	require.NoError(t, err)
	dir := filepath.Join(store.BaseDir(), meta.ID)
	want := []string{id}
	if shared {
		identity := filepath.Join(dir, "meta.json")
		var doc map[string]any
		require.NoError(t, json.Unmarshal(fileBytes(t, identity), &doc))
		doc["agent_ids"] = []any{id, b2OtherAgent}
		b2PutJSON(t, identity, doc)
		// The live store's own exported call: flush any pending counters, then
		// drop the cached entry; the next listing reloads it from the edited file.
		require.NoError(t, store.FlushAndEvictSessionMeta(meta.ID))
		want = []string{id, b2OtherAgent}
	}
	listed, err := store.ListSessionsFiltered(func(m *session.UnifiedMeta) bool { return m.ID == meta.ID })
	require.NoError(t, err)
	require.Len(t, listed, 1, "the live store lists the fixture chat %s", meta.ID)
	require.Equal(t, want, listed[0].AgentIDs,
		"fixture: the live store's listing names exactly these agents for chat %s (shared=%v); "+
			"the cleanup keeps a session only when this list is not exactly one agent", meta.ID, shared)
	return dir
}

// b2UseTask creates a task through the live task store: assigned to agent id,
// or (createdOnly) created by it and assigned to nobody. Returns the task file.
func b2UseTask(t *testing.T, api *restAPI, ws, id string, createdOnly bool) string {
	t.Helper()
	tk := &task.Task{ID: "b2-task-assigned", Title: "B2 task", Prompt: "B2 prompt", WorkspaceID: ws,
		Status: task.StatusInbox, Action: task.ActionLLM}
	if createdOnly {
		tk.ID = "b2-task-created"
		require.NoError(t, api.taskStore.CreateByAgent(tk, id))
	} else {
		tk.AgentID = id
		require.NoError(t, api.taskStore.Create(tk))
	}
	return filepath.Join(api.homePath, "tasks", tk.ID+".json")
}

func b2ForeignFile(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

// b2OrdinaryDelete is the ordinary agent delete, minus the workspace cascade
// the hold of the workspace lock forbids: the record goes through the store's
// own DeleteState (which keeps AGENT.md and every home file), then the team
// entry and the self-row are removed with direct writes. It is what a person's
// delete leaves behind.
func b2OrdinaryDelete(t *testing.T, api *restAPI, ws, id string) {
	t.Helper()
	store := agentstore.New(api.homePath)
	rev, err := store.PeekRevision(id)
	require.NoError(t, err)
	_, err = store.DeleteState(id, rev)
	require.NoError(t, err)
	removeTeamMember(t, api.homePath, ws, id)
	b2DropSelfRow(t, api.homePath, ws, id)
	require.FileExists(t, filepath.Join(api.homePath, "agents", id, "AGENT.md"), "the ordinary delete keeps the home files")
}

// b2DropSelfRow removes the (id, id) row of the workspace's delegation record
// by a direct write, leaving every other row as stored.
func b2DropSelfRow(t *testing.T, home, ws, id string) {
	t.Helper()
	edges, ok := workspace.LoadDelegation(home, ws)
	require.True(t, ok, "fixture: the delegation record is readable")
	kept := []workspace.DelegationEdge{}
	for _, e := range edges {
		if e.FromAgent == id && e.ToAgent == id {
			continue
		}
		kept = append(kept, e)
	}
	require.NoError(t, workspace.SaveDelegation(home, ws, kept))
}

// b2AddEdge appends one delegation row to a workspace record by a direct write.
func b2AddEdge(t *testing.T, home, ws string, edge workspace.DelegationEdge) {
	t.Helper()
	edges, ok := workspace.LoadDelegation(home, ws)
	require.True(t, ok, "fixture: the delegation record is readable")
	require.NoError(t, workspace.SaveDelegation(home, ws, append(edges, edge)))
}

func b2Edge(from, to string) workspace.DelegationEdge {
	depth := 2
	return workspace.DelegationEdge{FromAgent: from, ToAgent: to, Modes: []workspace.DelegationMode{"direct"}, Depth: &depth}
}

// b2EditSettings is a person's edit of the agent's settings record only.
func b2EditSettings(t *testing.T, api *restAPI, id string) {
	t.Helper()
	store := agentstore.New(api.homePath)
	rev, err := store.PeekRevision(id)
	require.NoError(t, err)
	_, err = store.MutateState(id, rev, func(c *config.AgentConfig) error {
		c.Description = "person changed settings"
		return nil
	}, nil)
	require.NoError(t, err)
}

// b2RequireOnNoTeam asserts that no workspace record lists the agent in core_team.
func b2RequireOnNoTeam(t *testing.T, home, id string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(home, "workspaces", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, paths, "fixture: workspace records exist")
	for _, path := range paths {
		var doc map[string]any
		require.NoError(t, json.Unmarshal(fileBytes(t, path), &doc))
		require.NotContains(t, teamFrom(doc), id, "%s still lists the agent in core_team", path)
	}
}

// b2RequireAgentGone asserts the agent has no record, no pending record, no
// folder, no team entry and no delegation row in the workspace.
func b2RequireAgentGone(t *testing.T, api *restAPI, ws, id string) {
	t.Helper()
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".json"))
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".pending"))
	require.NoDirExists(t, filepath.Join(api.homePath, "agents", id))
	b2RequireOnNoTeam(t, api.homePath, id)
	b2RequireNoEdges(t, api.homePath, ws, id)
}
