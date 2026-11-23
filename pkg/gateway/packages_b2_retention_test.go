package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	b2RetentionDoneOld   = "aaaaaaaa-aaaa-4aaa-8aaa-000000000001"
	b2RetentionUndoneOld = "aaaaaaaa-aaaa-4aaa-8aaa-000000000002"
	b2RetentionBoundary  = "aaaaaaaa-aaaa-4aaa-8aaa-000000000003"
	b2RetentionAttention = "aaaaaaaa-aaaa-4aaa-8aaa-000000000004"
	b2RetentionUnreadble = "aaaaaaaa-aaaa-4aaa-8aaa-000000000005"
)

// b2SeedOperation writes a settled-looking operation record whose last change
// was age ago. Finished records carry retain_until = last change + 7 days, as
// the operation record table requires.
func b2SeedOperation(t *testing.T, home, id, ws, state string, age time.Duration) {
	t.Helper()
	updated := time.Now().UTC().Add(-age)
	outcome := map[string]string{"done": "added", "undone": "not_added", "needs_attention": "still_present"}[state]
	doc := map[string]any{
		"import_id": id, "staging_id": "bbbbbbbb-bbbb-4bbb-8bbb-000000000001", "package_sha256": sha256hex([]byte(id)),
		"mode": "new", "workspace_id": ws,
		"created_at": updated.Add(-time.Minute).Format(time.RFC3339Nano), "updated_at": updated.Format(time.RFC3339Nano),
		"state": state,
		"items": []any{map[string]any{"seq": 1, "source_id": "b2-source-00", "source_name": "Retention", "final_name": "Retention",
			"new_id": "cccccccc-cccc-4ccc-8ccc-00000000000" + id[len(id)-1:], "agent_kind": "worker", "outcome": outcome,
			"owned_files": map[string]any{"soul_sha256": sha256hex([]byte("s")), "agent_md_sha256": sha256hex([]byte("a"))}}},
		"result_inputs": map[string]any{"needs_secrets": []any{}, "changed_since_preview": []any{}},
	}
	switch state {
	case "done":
		doc["committed_at"] = updated.Format(time.RFC3339Nano)
		doc["retain_until"] = updated.Add(7 * 24 * time.Hour).Format(time.RFC3339Nano)
	case "undone":
		doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "Retention could not be added."}
		doc["retain_until"] = updated.Add(7 * 24 * time.Hour).Format(time.RFC3339Nano)
	case "needs_attention":
		doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "Retention could not be added.",
			"remaining": []any{map[string]any{"new_id": "cccccccc-cccc-4ccc-8ccc-000000000004", "name": "Retention", "what": "agent_folder"}}}
	}
	b2PutJSON(t, b2OperationPath(home, id), doc)
}

func b2SeedRetentionRecords(t *testing.T, api *restAPI, ws string) {
	t.Helper()
	week := 7 * 24 * time.Hour
	b2SeedOperation(t, api.homePath, b2RetentionDoneOld, ws, "done", week+time.Minute)
	b2SeedOperation(t, api.homePath, b2RetentionUndoneOld, ws, "undone", week+time.Minute)
	b2SeedOperation(t, api.homePath, b2RetentionBoundary, ws, "done", week-time.Minute)
	b2SeedOperation(t, api.homePath, b2RetentionAttention, ws, "needs_attention", 40*24*time.Hour)
	unreadable := b2OperationPath(api.homePath, b2RetentionUnreadble)
	require.NoError(t, os.MkdirAll(filepath.Dir(unreadable), 0o700))
	require.NoError(t, os.WriteFile(unreadable, []byte("{"), 0o600))
	old := time.Now().Add(-40 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(unreadable, old, old))
}

func b2RequireRetention(t *testing.T, api *restAPI) {
	t.Helper()
	for _, id := range []string{b2RetentionDoneOld, b2RetentionUndoneOld} {
		require.NoFileExists(t, b2OperationPath(api.homePath, id), "a done or undone record past its retention is deleted: %s", id)
		got := b2Request(t, api, http.MethodGet, "/api/v1/packages/imports/"+id, "")
		requirePackageStatus(t, got, http.StatusNotFound, "import_not_found")
	}
	for _, id := range []string{b2RetentionBoundary, b2RetentionAttention, b2RetentionUnreadble} {
		require.FileExists(t, b2OperationPath(api.homePath, id), "boundary, unresolved and unreadable records are never deleted: %s", id)
		got := b2Request(t, api, http.MethodGet, "/api/v1/packages/imports/"+id, "")
		require.Equal(t, http.StatusOK, got.Code, "lookup of a kept record; body=%s", got.Body)
	}
	require.Equal(t, "unreadable", b2Wire(t, api, b2RetentionUnreadble)["state"])
}

// B2-S-097 (r7, Q2 = B): done and undone records are kept 7 days after their
// last change. Unresolved and unreadable records are never deleted. The sweep
// runs at gateway start and before each apply.
func TestPackagesB2RetentionSweep(t *testing.T) {
	t.Run("at_gateway_start", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		ws := createWorkspaceViaAPI(t, api, "Retention", "")
		b2SeedRetentionRecords(t, api, ws)
		require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
		b2RequireRetention(t, api)
	})
	t.Run("before_each_apply", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		packageT5.Reload = func() (bool, error) { return true, nil }
		ws := createWorkspaceViaAPI(t, api, "Retention", "")
		b2SeedRetentionRecords(t, api, ws)
		prev := stageUpload(t, api, b2GatewayBundle(t, []string{"Solo"}, 1))
		got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		b2RequireRetention(t, api)
		require.Equal(t, "needs_attention", b2ReadOperation(t, api.homePath, b2RetentionAttention)["state"], "apply never settles another record")
		doc := b2ReadOperation(t, api.homePath, b2ApplyID)
		require.Equal(t, "done", doc["state"])
		updated, err := time.Parse(time.RFC3339Nano, b2String(t, doc, "updated_at"))
		require.NoError(t, err)
		retain, err := time.Parse(time.RFC3339Nano, b2String(t, doc, "retain_until"))
		require.NoError(t, err)
		require.Equal(t, 7*24*time.Hour, retain.Sub(updated), "retain_until is exactly the last change plus 7 days")
	})
}
