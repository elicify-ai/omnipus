package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// B2A-11 and B2A-12: a 3-agent preview and the import it feeds. The preview
// lists every agent in manifest order with B1's clash suffixes, carries no
// plan_digest (B2A-11), and the apply creates every agent first, publishes them
// one at a time (the last publication is the commit point), then reloads once,
// writes one package_import audit entry carrying agent_count, and answers 200
// with the created rows in manifest order — no import_id anywhere (B8).
func TestPackagesB2PreviewAndApplyOrder(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	audits := b2RecordAudit(t)
	seedClashNames(t, api, []string{"X"})
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	reloads := 0
	packageT5.Reload = func() (bool, error) { reloads++; return true, nil }

	staged := callPackageImport(t, api, b2GatewayBundle(t, []string{"X", "Y", "Y"}, 1))
	require.Equal(t, http.StatusCreated, staged.Code, "B2A-11: the 3-agent bundle stages; body=%s", staged.Body)
	require.NotContains(t, string(staged.Body), "plan_digest", "B2A-11: the preview carries no plan_digest")
	prev := b2JSON(t, staged.Body)
	staging := b2String(t, prev, "staging_id")
	rows, ok := prev["will_add"].([]any)
	require.True(t, ok, "B2A-11: the preview lists every agent")
	names := make([]string, 0, len(rows))
	for _, raw := range rows {
		added, isObj := raw.(map[string]any)
		require.True(t, isObj, "B2A-11: will_add rows are objects")
		names = append(names, b2String(t, added, "proposed_name"))
	}
	require.Equal(t, []string{"X (imported)", "Y", "Y (imported)"}, names, "B2A-11: manifest order, clash suffixes")

	got := callPackageApply(t, api, staging, b2ApplyBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "B2A-12: body=%s", got.Body)
	require.NotContains(t, string(got.Body), "import_id", "B2A-12: the answer carries no import_id (B8)")
	result := b2JSON(t, got.Body)
	created, ok := result["created"].([]any)
	require.True(t, ok)
	require.Len(t, created, 3, "B2A-12: three created rows")
	seen := map[string]bool{"b2-source-00": true, "b2-source-01": true, "b2-source-02": true}
	team := workspaceTeam(t, api.homePath, ws)
	for i, raw := range created {
		row, isObj := raw.(map[string]any)
		require.True(t, isObj, "created rows are objects")
		require.Equal(t, names[i], row["name"], "created rows keep manifest order")
		id := b2String(t, row, "new_id")
		require.False(t, seen[id], "a fresh ID, different from every source ID and every earlier new ID")
		seen[id] = true
		require.Contains(t, team, id, "each agent is on the workspace team")
	}
	require.Equal(t, 1, reloads, "B2A-12: one reload for the whole import")
	imports := b2AuditKinds(*audits, "import")
	require.Len(t, imports, 1, "B2A-12: one audit entry for the whole import")
	require.Equal(t, staging, imports[0].fields["staging_id"], "the audit entry names the import's staging")
	require.Equal(t, "3", imports[0].fields["agent_count"], "B2A-12: the entry carries agent_count 3")
	requireRetainedStaging(t, api.homePath, staging)
}

// B2A-11: name Z with every suffix up to (imported 99) taken. The refusal comes
// before any write for any agent of the bundle and before the journal (B2A-15
// writes the journal before the first pending create). The one-agent form is
// the B1 rule carried over (it already holds on the base, so it is a guard, not
// RED proof); the three-agent form is what B2 adds.
func TestPackagesB2NameSuffixExhausted(t *testing.T) {
	for _, names := range [][]string{{"Writer"}, {"First", "Second", "Writer"}} {
		t.Run(fmt.Sprintf("%d_agents", len(names)), func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			ws := createWorkspaceViaAPI(t, api, "Destination", "")
			prev := b2Preview(t, api, names...)
			seedClashNames(t, api, writerClashNames(99))
			before := b2StoreImage(t, api.homePath)
			got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
			er := requirePackageStatus(t, got, http.StatusConflict, "name_suffix_exhausted")
			require.Equal(t, "Writer", packageDetail(er, "name"), "B2A-11: details.name")
			require.Equal(t, before, b2StoreImage(t, api.homePath), "B2A-11: nothing written, for any agent of the bundle")
			require.NoFileExists(t, b2JournalPath(api.homePath, prev.StagingId), "B2A-11: no journal is kept")
		})
	}
}

// B2A-15 (with B2A-22): the journal is durable before the first write (W1) and
// readable again before each publication (W2), and holds the ordered list of
// new agent IDs plus the workspace, no secret and no file content. W1 is
// observed at the staging folder's directory sync (WriteFileAtomicSyncDir);
// W2 at each publication seam. The one-agent form pins the journal shape on a
// landing base that already imports one agent; the three-agent form is the B2
// behaviour.
func TestPackagesB2RecordPrecedesPublish(t *testing.T) {
	for _, names := range [][]string{{"Agent 1"}, {"Agent 1", "Agent 2", "Agent 3"}} {
		t.Run(fmt.Sprintf("%d_agents", len(names)), func(t *testing.T) { b2RecordPrecedesPublish(t, names) })
	}
}

func b2RecordPrecedesPublish(t *testing.T, names []string) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	dataset := b2PlantD6(t, api.homePath, len(names)) // CHECK F4: the journal is scanned for them
	prev := b2Preview(t, api, names...)
	journalPath := b2JournalPath(api.homePath, prev.StagingId)
	stagingDir := filepath.Dir(journalPath)
	records, agents := agentstore.RecordsDir(api.homePath), filepath.Join(api.homePath, "agents")
	beforeRecords, beforeAgents := b2DirNames(t, records), b2DirNames(t, agents)
	beforeTeam, err := workspaceTeamObserved(api.homePath, ws)
	require.NoError(t, err, "the team could be observed before the import")

	// CHECK F7: the observation points below run inside seams, where a failed
	// require would be on the wrong goroutine. They note what they could not
	// read and the test asserts it right after the apply; a journal or store
	// that cannot be read is never the same as "nothing was written".
	obs := &b2Observer{}
	var w1 map[string]any
	var w1Raw []byte
	var w1Records, w1Agents, w1Team []string
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != stagingDir || w1 != nil {
			return nil
		}
		doc, raw, present, err := b2ReadRawJSONIfPresent(journalPath)
		obs.note(err)
		if !present {
			return nil // not written yet: a staging sync before the journal
		}
		listedRecords, err := b2ListDir(records)
		obs.note(err)
		listedAgents, err := b2ListDir(agents)
		obs.note(err)
		team, err := workspaceTeamObserved(api.homePath, ws)
		obs.note(err)
		w1, w1Raw, w1Records, w1Agents, w1Team = doc, raw, listedRecords, listedAgents, team
		return nil
	}))

	// B2A-15: the journal is written again before each publication; capture it
	// at every publication so the test sees a durable, complete journal at each.
	var atPublish []map[string]any
	var atPublishRaw [][]byte
	var w2First string
	var w2Mode os.FileMode
	packageT5.PublishRename = func(from, _ string) error {
		if w2First == "" { // the FIRST publication's agent; later ones must not overwrite it
			w2First = strings.TrimSuffix(filepath.Base(from), ".pending")
		}
		doc, raw, present, err := b2ReadRawJSONIfPresent(journalPath)
		obs.note(err)
		if !present {
			t.Errorf("B2A-15: the journal is readable before publication %d", len(atPublish)+1)
			return nil
		}
		atPublish = append(atPublish, doc)
		atPublishRaw = append(atPublishRaw, raw)
		info, err := os.Stat(journalPath)
		obs.note(err)
		if err == nil && w2Mode == 0 {
			w2Mode = info.Mode().Perm()
		}
		return nil
	}
	got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	obs.require(t, "the journal, the stores and the team at W1 and at every publication")

	// W1: the journal was durable (renamed and synced) before any agent write.
	require.NotNil(t, w1, "W1: the journal was durable (renamed and synced) before the first create")
	require.Equal(t, "started", w1["state"], "W1: the durable journal reads started")
	ids := b2JournalIDs(t, w1)
	require.Len(t, ids, len(names), "W1: the journal lists every agent of the import before the first create (B2A-15)")
	require.Equal(t, ws, b2String(t, w1, "workspace_id"), "W1: the journal names the destination workspace")
	require.Equal(t, beforeRecords, w1Records, "W1: the records folder is untouched")
	require.Equal(t, beforeAgents, w1Agents, "W1: the agents folder is untouched")
	require.Equal(t, beforeTeam, w1Team, "W1: the team is untouched")

	// W2: every publication saw the journal, with the same complete ordered list.
	require.NotEmpty(t, atPublish, "W2: at least one publication ran")
	require.Equal(t, w2First, ids[0], "W2: the first publication publishes the journal's first agent")
	require.Len(t, atPublish, len(names), "W2: the journal was readable at every publication (B2A-15 writes it again before each)")
	for i, doc := range atPublish {
		require.Equal(t, ids, b2JournalIDs(t, doc), "W2: publication %d saw the complete ordered list", i+1)
	}
	require.Equal(t, os.FileMode(0o600), w2Mode, "the journal file is private")

	// B2A-22 / D6: the journal holds no secret and no file content — scanned at
	// W1 and at every publication (CHECK F4, M14). The scan reads the exact
	// bytes the assertions above read, and trips on a planted canary.
	surfaces := map[string][]byte{"W1": w1Raw}
	order := make([]string, 0, 1+len(atPublishRaw))
	order = append(order, "W1")
	for i, raw := range atPublishRaw {
		label := fmt.Sprintf("publication %d", i+1)
		surfaces[label] = raw
		order = append(order, label)
	}
	for _, label := range order {
		require.NotContains(t, string(surfaces[label]), "B2 prompt", "%s: the journal carries no file content", label)
	}
	b2RequireNoD6(t, dataset, surfaces, order)
}

// workspaceTeamObserved is workspaceTeam for use inside a seam: no assertions;
// any read problem is returned (a seam must not fail the test goroutine's require,
// and an unreadable record must never read as an empty team). CHECK F7.
func workspaceTeamObserved(home, ws string) ([]string, error) {
	path := filepath.Join(home, "workspaces", ws+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the workspace record %s: %w", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode the workspace record %s: %w", path, err)
	}
	return teamFrom(doc), nil
}

// B2A-13: the first agent is refused by the create rules (a tool-policy
// coverage gap): nothing is written, no journal is kept, and the same apply
// succeeds once the gap is closed (the instrument check). The one-agent form
// already holds on the base (the existing create rules), so it is a guard, not
// RED proof; the three-agent form is the B2 behaviour (no agent of the bundle
// is written when the first is refused).
func TestPackagesB2FirstAgentRefusedByCreateRules(t *testing.T) {
	for _, names := range [][]string{{"Agent 1"}, {"Agent 1", "Agent 2", "Agent 3"}} {
		t.Run(fmt.Sprintf("%d_agents", len(names)), func(t *testing.T) { b2FirstAgentRefused(t, names) })
	}
}

func b2FirstAgentRefused(t *testing.T, names []string) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	cfg := api.agentLoop.GetConfig()
	shipped, ok := cfg.Sandbox.ToolPolicies[coverageToolT]
	require.True(t, ok, "fixture: the reconciled ceiling carries %s", coverageToolT)
	delete(cfg.Sandbox.ToolPolicies, coverageToolT)
	seedListedAgent(t, api, config.AgentConfig{ID: coverageGapAgentA, Name: "CeilingA", Type: "custom"})
	require.Nil(t, agentTools(t, api, coverageGapAgentA), "fixture: agent A has no entry for the missing ceiling tool")
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	prev := b2Preview(t, api, names...)
	before := b2StoreImage(t, api.homePath)

	got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
	requirePackageStatus(t, got, http.StatusUnprocessableEntity, "element_not_creatable")
	require.Equal(t, before, b2StoreImage(t, api.homePath), "B2A-13: nothing remains in any store")
	require.NoFileExists(t, b2JournalPath(api.homePath, prev.StagingId), "B2A-13: no journal is kept")
	b2RequireStagingReady(t, api, prev.StagingId)

	cfg.Sandbox.ToolPolicies[coverageToolT] = shipped
	again := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
	require.Equal(t, http.StatusOK, again.Code, "control: with the gap closed the same apply imports every agent; body=%s", again.Body)
	require.Len(t, b2JSON(t, again.Body)["created"], len(names))
}
