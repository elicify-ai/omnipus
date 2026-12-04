package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// not-wire-format: fixture bookkeeping; persisted JSON below derives from the
// operation-record table, not a hand-written gateway carrier.
type b2RecoveryFixture struct {
	api    *restAPI
	home   string // the data folder; api.homePath for an API fixture, the booted home for a real start-up fixture
	ws, id string
	doc    map[string]any
	items  []map[string]any
	edges  []workspace.DelegationEdge
}

func b2PutJSON(t *testing.T, path string, doc any) {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

func b2RecoverySeed(t *testing.T, count, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "B2 recovery", "")
	f := &b2RecoveryFixture{api: api, home: api.homePath, ws: ws, id: "33333333-3333-4333-8333-333333333333"}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	store := agentstore.New(api.homePath)
	edges := []workspace.DelegationEdge{{FromAgent: "foreign-x", ToAgent: "foreign-y"}}
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("11111111-1111-4111-8111-%012d", i+1)
		name := fmt.Sprintf("B2 Worker %d", i+1)
		soul, md := "B2 owned soul "+name, "B2 owned instructions "+name
		depth := 10 // fixed historical self-row for ownership, not current settings
		row := workspace.DelegationEdge{FromAgent: id, ToAgent: id, Modes: []workspace.DelegationMode{"direct", "task"}, Depth: &depth}
		item := map[string]any{"seq": i + 1, "source_id": fmt.Sprintf("b2-source-%02d", i), "source_name": name,
			"final_name": name, "new_id": id, "agent_kind": "worker", "seeded_self_row": row,
			"owned_files": map[string]any{"soul_sha256": sha256hex([]byte(soul)), "agent_md_sha256": sha256hex([]byte(md))}}
		if i < pendings {
			res, err := store.CreatePendingState(id, &config.AgentConfig{ID: id, Name: name, Type: "worker"}, soul, md)
			require.NoError(t, err, "real, readable pending fixture")
			item["revision"] = res.Revision
			// Instrument check: owned_files must hash the bytes the store really wrote,
			// or every byte-identical ownership decision below would be vacuous.
			require.Equal(t, soul, string(fileBytes(t, filepath.Join(api.homePath, "agents", id, "SOUL.md"))), "SOUL.md fixture bytes")
			require.Equal(t, md, string(fileBytes(t, filepath.Join(api.homePath, "agents", id, "AGENT.md"))), "AGENT.md fixture bytes")
		}
		if i < published {
			require.NoError(t, store.PublishPending(id))
			item["published"] = true
			stored, err := store.Get(id)
			require.NoError(t, err)
			cfg := api.agentLoop.GetConfig()
			cfg.Agents.List = append(cfg.Agents.List, *stored)
			addTeamMember(t, api.homePath, ws, id)
			edges = append(edges, row)
		}
		f.items = append(f.items, item)
	}
	f.edges = edges
	f.saveEdges(t)
	f.doc = map[string]any{"import_id": f.id, "staging_id": "22222222-2222-4222-8222-222222222222",
		"package_sha256": sha256hex([]byte("independent crash fixture")), "mode": "new", "workspace_id": ws,
		"created_at": now, "updated_at": now, "state": "applying", "items": f.items,
		"result_inputs": map[string]any{"needs_secrets": []any{}, "changed_since_preview": []any{}}}
	f.write(t)
	return f
}

func (f *b2RecoveryFixture) write(t *testing.T) {
	t.Helper()
	b2PutJSON(t, b2OperationPath(f.home, f.id), f.doc)
}
func (f *b2RecoveryFixture) itemID(i int) string { return f.items[i]["new_id"].(string) }
func (f *b2RecoveryFixture) commit(t *testing.T) {
	t.Helper()
	f.doc["committed_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	f.write(t)
}
func (f *b2RecoveryFixture) boot(t *testing.T) {
	t.Helper()
	require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
}
func (f *b2RecoveryFixture) read(t *testing.T) map[string]any {
	t.Helper()
	return b2ReadOperation(t, f.home, f.id)
}

func b2Outcomes(t *testing.T, doc map[string]any) []string {
	t.Helper()
	rows, ok := doc["items"].([]any)
	require.True(t, ok, "operation has an item array")
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, b2String(t, row.(map[string]any), "outcome"))
	}
	return out
}

func b2RequireGone(t *testing.T, f *b2RecoveryFixture, i int) {
	t.Helper()
	id := f.itemID(i)
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.home), id+".json"))
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.home), id+".pending"))
	require.NoDirExists(t, filepath.Join(f.home, "agents", id))
	require.NotContains(t, workspaceTeam(t, f.home, f.ws), id)
	b2RequireNoEdges(t, f.home, f.ws, id)
}

// b2RequireNoEdges asserts that no delegation row of the workspace names the
// agent on either side. An absent file is a complete, empty graph.
func b2RequireNoEdges(t *testing.T, home, ws, id string) {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	for _, row := range rows {
		edge := row.(map[string]any)
		require.NotEqual(t, id, edge["from_agent"], "a delegation row still names the agent")
		require.NotEqual(t, id, edge["to_agent"], "a delegation row still names the agent")
	}
}

func b2DeleteThroughAPI(t *testing.T, f *b2RecoveryFixture, i int) {
	t.Helper()
	id := f.itemID(i)
	rev, err := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+id+"?revision="+rev, nil)
	f.api.HandleAgents(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "real ordinary delete; body=%s", rec.Body)
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
	require.FileExists(t, filepath.Join(f.api.homePath, "agents", id, "AGENT.md"), "normal delete preserves instructions")
}

// b2SurvivorImage is the exact on-disk image of the survivors named by indexes:
// the SHA-256 of each agent's record, SOUL.md and AGENT.md, the exact JSON of
// every delegation row that is the agent's own (from and to both name it), and
// the agent's place among the survivors in W's core_team (CHECK F4, B2-S-136:
// "<id>.json, SOUL.md, AGENT.md, core_team entries and self-rows are
// byte-identical"). A survivor must be on the team; a survivor without a
// self-row has an empty self-row entry, so a row that appears or disappears
// changes the image either way.
func b2SurvivorImage(t *testing.T, f *b2RecoveryFixture, indexes ...int) map[string]string {
	t.Helper()
	image := map[string]string{}
	survivors := map[string]bool{}
	for _, i := range indexes {
		id := f.itemID(i)
		survivors[id] = true
		for _, path := range []string{filepath.Join(agentstore.RecordsDir(f.home), id+".json"), filepath.Join(f.home, "agents", id, "SOUL.md"), filepath.Join(f.home, "agents", id, "AGENT.md")} {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			image[path] = sha256hex(raw)
		}
		require.Contains(t, workspaceTeam(t, f.home, f.ws), id)
		image["self_rows:"+id] = strings.Join(b2OwnRows(t, f.home, f.ws, id), "\n")
	}
	order := []string{}
	for _, member := range workspaceTeam(t, f.home, f.ws) {
		if survivors[member] {
			order = append(order, member)
		}
	}
	image["core_team:survivors_in_order"] = strings.Join(order, ",")
	return image
}

// b2OwnRows returns, as canonical JSON in stored order, every delegation row of
// workspace ws whose two ends are both id (the agent's own self-delegation rows).
func b2OwnRows(t *testing.T, home, ws, id string) []string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	out := []string{}
	for _, row := range rows {
		edge := row.(map[string]any)
		if edge["from_agent"] == id && edge["to_agent"] == id {
			enc, err := json.Marshal(row)
			require.NoError(t, err)
			out = append(out, string(enc))
		}
	}
	return out
}

func (f *b2RecoveryFixture) saveEdges(t *testing.T) {
	t.Helper()
	unlock := workspace.LockID(f.ws)
	defer unlock()
	require.NoError(t, workspace.SaveDelegation(f.home, f.ws, f.edges))
}

type b2AuditEntry struct {
	kind   string
	fields map[string]string
}

// b2RecordAudit replaces only the audit sink (the existing AuditWrite seam) so
// every entry the code writes is seen with its fields. It never fails a write.
func b2RecordAudit(t *testing.T) *[]b2AuditEntry {
	t.Helper()
	entries := []b2AuditEntry{}
	packageT5.AuditWrite = func(kind string, fields map[string]string) error {
		entries = append(entries, b2AuditEntry{kind: kind, fields: fields})
		return nil
	}
	return &entries
}

func b2AuditKinds(entries []b2AuditEntry, kind string) []b2AuditEntry {
	out := []b2AuditEntry{}
	for _, e := range entries {
		if e.kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// b2Wire reads the operation through the real lookup route: the contract
// shape (PackageImportOperation), not the file layout.
func b2Wire(t *testing.T, api *restAPI, id string) map[string]any {
	t.Helper()
	got := b2Request(t, api, http.MethodGet, "/api/v1/packages/imports/"+id, "")
	require.Equal(t, http.StatusOK, got.Code, "operation lookup; body=%s", got.Body)
	return b2JSON(t, got.Body)
}

// b2Erase leaves the disk as a completed undo of item i leaves it: no record,
// no pending record, no owned file, no team entry, no self-row, and the emptied
// folder only when keep is "folder". keep "team" leaves the team entry and the
// self-row (what a failed LeaveImportedTeamEntry leaves behind).
func b2Erase(t *testing.T, f *b2RecoveryFixture, i int, keep string) {
	t.Helper()
	id := f.itemID(i)
	remove := func(path string) {
		if err := os.Remove(path); err != nil {
			require.True(t, os.IsNotExist(err), "remove %s: %v", path, err)
		}
	}
	records := agentstore.RecordsDir(f.api.homePath)
	remove(filepath.Join(records, id+".json"))
	remove(filepath.Join(records, id+".pending"))
	home := filepath.Join(f.api.homePath, "agents", id)
	remove(filepath.Join(home, "SOUL.md"))
	remove(filepath.Join(home, "AGENT.md"))
	if keep == "folder" {
		require.NoError(t, os.MkdirAll(home, 0o700))
	} else {
		remove(home)
	}
	if keep == "team" {
		return
	}
	removeTeamMember(t, f.api.homePath, f.ws, id)
	f.dropSelfRow(t, i)
}

// dropSelfRow removes the self-row of item i from the workspace delegation
// record, leaving every other row as stored.
func (f *b2RecoveryFixture) dropSelfRow(t *testing.T, i int) {
	t.Helper()
	id := f.itemID(i)
	kept := []workspace.DelegationEdge{}
	for _, edge := range f.edges {
		if edge.FromAgent == id && edge.ToAgent == id {
			continue
		}
		kept = append(kept, edge)
	}
	f.edges = kept
	f.saveEdges(t)
}

// b2ExcludeSelfEdge adds ids to the live self-edge exclusion list (the operator
// data the seed writers read through Config.SelfEdgeExcludeAgentIDSet).
func b2ExcludeSelfEdge(t *testing.T, api *restAPI, ids ...string) {
	t.Helper()
	cfg := api.agentLoop.GetConfig()
	cfg.WorkspaceSeedDefaults = &config.WorkspaceSeedDefaultsConfig{SelfEdge: config.SelfEdgeSeedDefaults{
		ExcludeAgentIDs: append(append([]string{}, config.DefaultSelfEdgeExcludeAgentIDs()...), ids...),
	}}
}

// b2Chat creates a real chat session naming the agent through the live session
// store and returns the path of its identity file.
func b2Chat(t *testing.T, api *restAPI, agentID string) string {
	t.Helper()
	store := api.agentLoop.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	return filepath.Join(store.BaseDir(), meta.ID, "meta.json")
}

// b2Edges returns every delegation row of the workspace as canonical JSON, in
// stored order. An absent file is a complete, empty graph.
func b2Edges(t *testing.T, home, ws string) []string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		enc, err := json.Marshal(row)
		require.NoError(t, err)
		out = append(out, string(enc))
	}
	return out
}

// b2EdgesNaming keeps the rows that name id on either side.
func b2EdgesNaming(t *testing.T, home, ws, id string, want bool) []string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	out := []string{}
	for _, row := range rows {
		edge := row.(map[string]any)
		names := edge["from_agent"] == id || edge["to_agent"] == id
		if names == want {
			enc, err := json.Marshal(row)
			require.NoError(t, err)
			out = append(out, string(enc))
		}
	}
	return out
}
