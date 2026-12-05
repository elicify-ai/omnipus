package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// not-wire-format: fixture bookkeeping; the journal the fixture writes is
// internal (B2A-24: the journal is not read by the page and is not a wire
// type), so its shape is the extended S1a journal of B2A-15, written by hand
// the way a stop mid-import leaves it: state, the ordered list of new agent
// IDs, the workspace.
type b2RecoveryFixture struct {
	api     *restAPI
	home    string // the data folder; api.homePath for an API fixture, the booted home for a real start-up fixture
	ws      string
	staging string
	doc     map[string]any // the journal document while the import is unfinished
	items   []map[string]any
	edges   []workspace.DelegationEdge
}

func b2PutJSON(t *testing.T, path string, doc any) {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// b2RecoverySeed builds, under a REST API fixture's home, the disk a stop in a
// count-agent import leaves: the first pendings agents as real pending records
// with their owned files, the first published agents renamed, on W's team with
// their self-row — and the extended journal (B2A-15) naming all count agents
// in order, state started (written before the first pending create).
func b2RecoverySeed(t *testing.T, count, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "B2 recovery", "")
	// One earlier team member, as every install the import runs on has (the boot
	// fixture's b2BootSeedState seeds the same member): the crash tests' "W's
	// team is as before the import" compares against it.
	addTeamMember(t, api.homePath, ws, b2BootExistingMember)
	f := &b2RecoveryFixture{api: api, home: api.homePath, ws: ws, staging: b2FixtureStagingID}
	store := agentstore.New(api.homePath)
	edges := []workspace.DelegationEdge{{FromAgent: "foreign-x", ToAgent: "foreign-y"}}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("11111111-1111-4111-8111-%012d", i+1)
		name := fmt.Sprintf("B2 Worker %d", i+1)
		soul, md := "B2 owned soul "+name, "B2 owned instructions "+name
		depth := 10 // fixed historical self-row for ownership, not current settings
		row := workspace.DelegationEdge{FromAgent: id, ToAgent: id, Modes: []workspace.DelegationMode{"direct", "task"}, Depth: &depth}
		item := map[string]any{"source_id": fmt.Sprintf("b2-source-%02d", i), "final_name": name,
			"new_id": id, "agent_kind": "worker", "seeded_self_row": row}
		if i < pendings {
			res, err := store.CreatePendingState(id, &config.AgentConfig{ID: id, Name: name, Type: "worker"}, soul, md)
			require.NoError(t, err, "real, readable pending fixture")
			item["revision"] = res.Revision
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
		ids = append(ids, id)
		f.items = append(f.items, item)
	}
	f.edges = edges
	f.saveEdges(t)
	f.doc = map[string]any{"state": string(omnpkg.JournalStarted), "staging_id": f.staging,
		"workspace_id": ws, "new_agent_ids": ids}
	f.write(t)
	return f
}

func (f *b2RecoveryFixture) write(t *testing.T) {
	t.Helper()
	b2PutJSON(t, b2JournalPath(f.home, f.staging), f.doc)
}

// setJournalState writes the journal in another state (the fixture's stand-in
// for the journal a stop at another point leaves).
func (f *b2RecoveryFixture) setJournalState(t *testing.T, state omnpkg.JournalState) {
	t.Helper()
	f.doc["state"] = string(state)
	f.write(t)
}

func (f *b2RecoveryFixture) itemID(i int) string {
	id, ok := f.items[i]["new_id"].(string)
	if !ok {
		panic(fmt.Sprintf("fixture: item %d carries no new_id", i))
	}
	return id
}

func (f *b2RecoveryFixture) boot(t *testing.T) {
	t.Helper()
	require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
}

// b2RequireGone asserts every import-owned artifact of item i is gone: the
// record, the pending record, the owned files, the folder, the team entry and
// every delegation row naming it (B2A-18).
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
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	for _, row := range rows {
		edge, isObj := row.(map[string]any)
		require.True(t, isObj, "delegation rows are objects")
		require.NotEqual(t, id, edge["from_agent"], "a delegation row still names the agent")
		require.NotEqual(t, id, edge["to_agent"], "a delegation row still names the agent")
	}
}

// b2SettledStaging asserts the import's staging folder is gone, journal
// included: recovery finishes the journal and removes the folder as S1a does,
// and a finished apply retires the staging (B2A-15/16, re-pointing table).
func b2SettledStaging(t *testing.T, home, stagingID string) {
	t.Helper()
	require.NoDirExists(t, filepath.Join(home, "backups", ".staging", stagingID),
		"the settled import's staging folder (journal included) is removed")
}

// b2SurvivorImage is the exact on-disk image of the survivors named by indexes:
// the SHA-256 of each agent's record, SOUL.md and AGENT.md, the exact JSON of
// every delegation row that is the agent's own (from and to both name it), and
// the agent's place among the survivors in W's core_team. A survivor must be on
// the team; a survivor without a self-row has an empty self-row entry, so a row
// that appears or disappears changes the image either way.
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
	if errors.Is(err, os.ErrNotExist) {
		return []string{}
	}
	require.NoError(t, err)
	rows, _ := b2JSON(t, raw)["delegation"].([]any)
	out := []string{}
	for _, row := range rows {
		edge, isObj := row.(map[string]any)
		require.True(t, isObj, "delegation rows are objects")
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
// The replaced seam is restored when the test ends: a left-behind AuditWrite
// would keep later tests' package audit entries out of the real logger and fail
// them (ProductionSeamsAreNil, the FR-040 refusal-audit and wire tests).
func b2RecordAudit(t *testing.T) *[]b2AuditEntry {
	t.Helper()
	entries := []b2AuditEntry{}
	prev := packageT5.AuditWrite
	t.Cleanup(func() { packageT5.AuditWrite = prev })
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

// b2WantRecoveryAudit asserts B2A-16's one recovery audit entry for the
// settled import: exactly one entry of kind recovery, outcome as wanted
// (rolled_back or done) and the import's staging id.
func b2WantRecoveryAudit(t *testing.T, entries []b2AuditEntry, stagingID, outcome string) {
	t.Helper()
	got := b2AuditKinds(entries, "recovery")
	require.Len(t, got, 1, "B2A-16: one recovery audit entry per settled import; entries=%v", entries)
	require.Equal(t, outcome, got[0].fields["outcome"], "the recovery audit entry's outcome")
	require.Equal(t, stagingID, got[0].fields["staging_id"], "the recovery audit entry names the import's staging")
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
			require.True(t, errors.Is(err, os.ErrNotExist), "remove %s: %v", path, err)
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

// b2Edges returns every delegation row of the workspace as canonical JSON, in
// stored order. An absent file is a complete, empty graph.
func b2Edges(t *testing.T, home, ws string) []string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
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
