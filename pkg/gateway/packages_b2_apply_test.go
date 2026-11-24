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

// B2-S-050 and B2-S-051: a 3-agent preview and the import it feeds. D3 row 2:
// one name equals an existing agent, two names equal each other.
func TestPackagesB2PreviewAndApplyOrder(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	audits := b2RecordAudit(t)
	seedClashNames(t, api, []string{"X"})
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	reloads := 0
	packageT5.Reload = func() (bool, error) { reloads++; return true, nil }
	prev := b2Stage(t, api, "X", "Y", "Y")
	rows, ok := prev["will_add"].([]any)
	require.True(t, ok, "B2-S-050: the preview lists every agent")
	names := []string{}
	for _, raw := range rows {
		names = append(names, b2String(t, raw.(map[string]any), "proposed_name"))
	}
	require.Equal(t, []string{"X (imported)", "Y", "Y (imported)"}, names, "B2-S-050: manifest order, clash suffixes")
	digest := b2String(t, prev, "plan_digest")
	require.NotEmpty(t, digest, "B2-S-050: the preview carries the plan digest")

	got := callPackageApply(t, api, b2String(t, prev, "staging_id"), b2ApplyBody(t, ws, b2ApplyID, digest))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-051: body=%s", got.Body)
	result := b2JSON(t, got.Body)
	require.Equal(t, b2ApplyID, result["import_id"], "B2-S-051: the answer names the import")
	created, ok := result["created"].([]any)
	require.True(t, ok)
	require.Len(t, created, 3, "B2-S-051: three created rows")
	seen := map[string]bool{"b2-source-00": true, "b2-source-01": true, "b2-source-02": true}
	team := workspaceTeam(t, api.homePath, ws)
	for i, raw := range created {
		row := raw.(map[string]any)
		require.Equal(t, names[i], row["name"], "created rows keep manifest order")
		id := b2String(t, row, "new_id")
		require.False(t, seen[id], "a fresh ID, different from every source ID and every earlier new ID")
		seen[id] = true
		require.Contains(t, team, id, "each agent is on the workspace team")
	}
	require.Equal(t, "done", b2Wire(t, api, b2ApplyID)["state"], "B2-S-051: the lookup reads done")
	doc := b2ReadOperation(t, api.homePath, b2ApplyID)
	require.Equal(t, "done", doc["state"])
	require.NotEmpty(t, doc["committed_at"], "B2-S-051: committed_at is set")
	require.Equal(t, 1, reloads, "B2-S-051: one reload for the whole import")
	imports := b2AuditKinds(*audits, "import")
	require.Len(t, imports, 1, "B2-S-051: one audit entry for the whole import")
	require.Equal(t, "3", imports[0].fields["agent_count"], "B2-S-051: the entry carries agent_count 3")
}

// B2-S-054: the command line applies without a digest and the import proceeds.
func TestPackagesB2ApplyWithoutDigest(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	prev := b2Preview(t, api, "Writer")
	got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-054: body=%s", got.Body)
	require.Equal(t, b2ApplyID, b2JSON(t, got.Body)["import_id"], "B2-S-054: the answer carries the import_id the request named")
	require.Equal(t, "done", b2ReadOperation(t, api.homePath, b2ApplyID)["state"], "B2-S-054: the operation record is done")
}

// B2-S-053: the preview proposed Y; Y is then taken (D3 row 3).
func TestPackagesB2StalePreviewRefused(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	prev := b2Stage(t, api, "Y")
	staging := b2String(t, prev, "staging_id")
	_, hasDigest := prev["plan_digest"]
	require.True(t, hasDigest, "B2-S-053 / DB2-9: the import preview carries plan_digest")
	digest := b2String(t, prev, "plan_digest")
	require.Regexp(t, "^[0-9a-f]{64}$", digest, "DB2-9: plan_digest is 64 lowercase hex")
	seedClashNames(t, api, []string{"Y"})
	before := b2StoreImage(t, api.homePath)
	got := callPackageApply(t, api, staging, b2ApplyBody(t, ws, b2ApplyID, digest))
	requirePackageStatus(t, got, http.StatusConflict, "plan_changed")
	require.Equal(t, before, b2StoreImage(t, api.homePath), "B2-S-053: no store changed")
	replan := b2Request(t, api, http.MethodGet, "/api/v1/packages/import/"+staging+"/preview?mode=new", "")
	require.Equal(t, http.StatusOK, replan.Code, "B2-S-053: the staging is ready, so the re-plan answers; body=%s", replan.Body)
	rows, ok := b2JSON(t, replan.Body)["will_add"].([]any)
	require.True(t, ok)
	require.Len(t, rows, 1)
	require.Equal(t, "Y (imported)", b2String(t, rows[0].(map[string]any), "proposed_name"), "B2-S-053: the new preview shows the suffixed name")
	b2RequireStagingReady(t, api, staging)
}

// B2-S-055: the client import ID is the operation identity; reuse is refused.
func TestPackagesB2ClientImportID(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	prev := b2Preview(t, api, "First")
	got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "first apply; body=%s", got.Body)
	require.Equal(t, b2ApplyID, b2JSON(t, got.Body)["import_id"], "B2-S-055: the client UUID is the answer's import_id")
	other := b2Preview(t, api, "Second")
	before := b2StoreImage(t, api.homePath)
	reused := callPackageApply(t, api, other.StagingId, b2ApplyIDBody(t, ws))
	requirePackageStatus(t, reused, http.StatusConflict, "import_id_in_use")
	require.Equal(t, before, b2StoreImage(t, api.homePath), "B2-S-055: nothing written for the refused reuse")
	b2RequireStagingReady(t, api, other.StagingId)
}

// B2-S-056: name Z with every suffix up to (imported 99) taken (D3 row 4). The
// one-agent form is the B1 rule carried over (it already holds on the base, so
// it is a guard, not RED proof). The three-agent form is what B2 adds (spec
// test dataset: one agent of several): the refusal comes before any write for
// the other agents too and before the operation record.
func TestPackagesB2NameSuffixExhausted(t *testing.T) {
	for _, names := range [][]string{{"Writer"}, {"First", "Second", "Writer"}} {
		t.Run(fmt.Sprintf("%d_agents", len(names)), func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			ws := createWorkspaceViaAPI(t, api, "Destination", "")
			prev := b2Preview(t, api, names...)
			seedClashNames(t, api, writerClashNames(99))
			before := b2StoreImage(t, api.homePath)
			got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
			er := requirePackageStatus(t, got, http.StatusConflict, "name_suffix_exhausted")
			require.Equal(t, "Writer", packageDetail(er, "name"), "B2-S-056: details.name")
			require.Equal(t, before, b2StoreImage(t, api.homePath), "B2-S-056: nothing written, for any agent of the bundle")
			require.NoFileExists(t, b2OperationPath(api.homePath, b2ApplyID), "B2-S-056: no operation record")
		})
	}
}

// B2-S-057: the re-plan route refuses a busy staging and an unsupported mode.
func TestPackagesB2ReplanGuards(t *testing.T) {
	for _, kind := range []string{"applying", "replace"} {
		t.Run(kind, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			prev := b2Preview(t, api, "Writer")
			control := b2Request(t, api, http.MethodGet, "/api/v1/packages/import/"+prev.StagingId+"/preview?mode=new", "")
			require.Equal(t, http.StatusOK, control.Code, "positive control: a ready staging re-plans; body=%s", control.Body)
			path := "/api/v1/packages/import/" + prev.StagingId + "/preview?mode=new"
			if kind == "applying" {
				require.NoError(t, api.packageRegistry().BeginApply(prev.StagingId))
				requirePackageStatus(t, b2Request(t, api, http.MethodGet, path, ""), http.StatusConflict, "staging_busy")
				return
			}
			path = "/api/v1/packages/import/" + prev.StagingId + "/preview?mode=replace"
			requirePackageStatus(t, b2Request(t, api, http.MethodGet, path, ""), http.StatusUnprocessableEntity, "import_mode_not_available")
		})
	}
}

// B2-S-058: the record is durable before the first write (W1) and holds the
// first agent's revision before its publication (W2). W1 is observed at the
// directory sync that follows the record's first rename (the existing fault
// hook sees every sync, and returns nil here); W2 at the first publication
// seam. The scenario's own pause seam at the first pending create does not
// exist, so this reads the same two points through the seams that do.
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
	dataset := b2PlantD6(t, api.homePath, len(names)) // CHECK F4/M14: the record is scanned for them
	prev := b2Preview(t, api, names...)
	opPath := b2OperationPath(api.homePath, b2ApplyID)
	opDir := filepath.Dir(opPath)
	records, agents := agentstore.RecordsDir(api.homePath), filepath.Join(api.homePath, "agents")
	beforeRecords, beforeAgents := b2DirNames(t, records), b2DirNames(t, agents)
	beforeTeam, err := workspaceTeamObserved(api.homePath, ws)
	require.NoError(t, err, "the team could be observed before the import")

	// CHECK F7: the two observation points below run inside seams, where a
	// failed require would be on the wrong goroutine. They note what they could not
	// read and the test asserts it right after the apply; a record or store that
	// cannot be read is never the same as "nothing was written".
	obs := &b2Observer{}
	var w1 map[string]any
	var w1Raw []byte
	var w1Records, w1Agents, w1Team []string
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != opDir || w1 != nil {
			return nil
		}
		doc, raw, present, err := b2ReadRawJSONIfPresent(opPath)
		obs.note(err)
		if !present {
			return nil // not written yet: the sync of the operation folder before the record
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

	var w2 map[string]any
	var w2Raw []byte
	var w2First, w2Folder string
	var w2Mode, w2DirMode os.FileMode
	var w2Entries []string
	packageT5.PublishRename = func(from, _ string) error {
		if w2 != nil {
			return nil
		}
		w2First = strings.TrimSuffix(filepath.Base(from), ".pending")
		doc, raw, present, err := b2ReadRawJSONIfPresent(opPath)
		obs.note(err)
		if !present {
			return nil
		}
		w2, w2Raw, w2Folder = doc, raw, filepath.Dir(opPath)
		info, err := os.Stat(opPath)
		obs.note(err)
		if err == nil {
			w2Mode = info.Mode().Perm()
		}
		dirInfo, err := os.Stat(w2Folder)
		obs.note(err)
		if err == nil {
			w2DirMode = dirInfo.Mode().Perm()
		}
		listed, err := b2ListDir(w2Folder)
		obs.note(err)
		w2Entries = listed
		return nil
	}
	got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	obs.require(t, "the operation record, the stores and the team at W1 and W2")

	require.NotNil(t, w1, "W1: the record was durable (renamed and synced) at some point")
	require.Equal(t, "applying", w1["state"], "W1: the first durable record reads applying")
	require.NotContains(t, w1, "committed_at", "W1: not committed")
	items, ok := w1["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, len(names), "W1: every item is listed")
	for _, raw := range items {
		item := raw.(map[string]any)
		id := b2String(t, item, "new_id")
		require.NotContains(t, item, "revision", "W1: no revision before the pending create")
		require.NotContains(t, w1Records, id+".pending", "W1: no pending record exists yet")
		require.NotContains(t, w1Agents, id, "W1: no agent folder exists yet")
	}
	require.Equal(t, beforeRecords, w1Records, "W1: the records folder is untouched")
	require.Equal(t, beforeAgents, w1Agents, "W1: the agents folder is untouched")
	require.Equal(t, beforeTeam, w1Team, "W1: the team is untouched")

	require.NotNil(t, w2, "W2: the record was readable at the first publication")
	require.Equal(t, "applying", w2["state"])
	require.NotContains(t, w2, "committed_at")
	w2Items, ok := w2["items"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, w2Items)
	first := w2Items[0].(map[string]any)
	require.Equal(t, w2First, b2String(t, first, "new_id"), "W2: the first publication is item 1")
	require.NotEmpty(t, first["revision"], "W2: item 1's revision is durable before its rename")
	require.Contains(t, first, "owned_files")
	require.Contains(t, first, "seeded_self_row")
	require.Equal(t, os.FileMode(0o600), w2Mode, "the operation record is private")
	require.Equal(t, os.FileMode(0o700), w2DirMode, "the operation folder is private")
	require.Equal(t, []string{"operation.json"}, w2Entries, "the operation folder holds no other file")

	// B2-S-058 / D6: the record holds no canary at W1, at W2 or when the apply is
	// done (CHECK F4, M14). The scan reads the exact bytes the assertions above read,
	// and trips on a canary planted into the same bytes (b2RequireNoD6).
	finalRaw, err := os.ReadFile(opPath)
	require.NoError(t, err, "the final operation record is readable")
	b2RequireNoD6(t, dataset, map[string][]byte{"W1": w1Raw, "W2": w2Raw, "the final record": finalRaw},
		[]string{"W1", "W2", "the final record"})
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

// B2-S-062: the first agent is refused by the create rules (a tool-policy
// coverage gap): nothing is written, no operation record is kept, and the same
// apply succeeds once the gap is closed (the instrument check). The one-agent
// form already holds on the base (the existing create rules), so it is a guard,
// not RED proof; the three-agent form is the B2 behaviour (no agent of the
// bundle is written when the first is refused).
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

	got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
	requirePackageStatus(t, got, http.StatusUnprocessableEntity, "element_not_creatable")
	require.Equal(t, before, b2StoreImage(t, api.homePath), "B2-S-062: nothing remains in any store")
	require.NoFileExists(t, b2OperationPath(api.homePath, b2ApplyID), "B2-S-062: no operation record is kept")
	b2RequireStagingReady(t, api, prev.StagingId)

	cfg.Sandbox.ToolPolicies[coverageToolT] = shipped
	again := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
	require.Equal(t, http.StatusOK, again.Code, "control: with the gap closed the same apply imports every agent; body=%s", again.Body)
	require.Len(t, b2JSON(t, again.Body)["created"], len(names))
}
