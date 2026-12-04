package gateway

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Snapshot only stores that prepare is forbidden to change, not staging (which
// legitimately changes on upload), temporary files or lock sidecars.
func b2StoreImage(t *testing.T, home string) map[string]string {
	t.Helper()
	image := map[string]string{}
	for _, root := range []string{"entities/agents", "agents", "workspaces", "entities/workspaces", "entities/delegation", "backups/.imports"} {
		path := filepath.Join(home, root)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, e fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if e.IsDir() || strings.HasSuffix(path, ".lock") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			image[path] = sha256hex(raw)
			return nil
		})
		require.NoError(t, err)
	}
	return image
}

func b2DelegationRecord(t *testing.T, home, ws, kind string) string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	if kind == "never_existed" {
		require.NoFileExists(t, path)
		return path
	}
	if kind == "last_row_removed" {
		unlock := workspace.LockID(ws)
		defer unlock()
		require.NoError(t, workspace.SaveDelegation(home, ws, []workspace.DelegationEdge{{FromAgent: "x", ToAgent: "y"}}))
		require.FileExists(t, path)
		require.NoError(t, workspace.SaveDelegation(home, ws, nil))
		require.NoFileExists(t, path)
		return path
	}
	rows := `{"from_agent":"x","to_agent":"y","modes":["direct"],"depth":5}`
	switch kind {
	case "invalid":
		rows += `,{"from_agent":"","to_agent":"z"}`
	case "duplicate":
		rows += `,{"from_agent":"x","to_agent":"y","modes":["task"],"depth":3}`
	case "unknown_field":
		rows = `{"from_agent":"x","to_agent":"y","modes":["direct"],"depth":5,"future_permission":"preserve"}`
	}
	raw := fmt.Sprintf(`{"workspace_id":%q,"delegation":[%s]}`, ws, rows)
	if kind == "malformed" {
		raw = "{"
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
	return path
}

// B2-S-137 reader integration, B2-S-077 prepare refusal. One-agent probes
// deliberately avoid the unchanged reader's multi-agent prerequisite failure.
func TestPackagesB2DelegationPrepare(t *testing.T) {
	for _, kind := range []string{"never_existed", "last_row_removed", "valid", "invalid", "duplicate", "unknown_field", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			packageT5.Reload = func() (bool, error) { return true, nil }
			ws := createWorkspaceViaAPI(t, api, "B2 graph", "")
			other := createWorkspaceViaAPI(t, api, "Unrelated empty graph", "")
			otherPath, err := workspace.DelegationStorePath(api.homePath, other)
			require.NoError(t, err)
			path := b2DelegationRecord(t, api.homePath, ws, kind)
			prev := stageUpload(t, api, b2GatewayBundle(t, []string{"Writer"}, 1))
			before := b2StoreImage(t, api.homePath)
			got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
			if kind == "never_existed" || kind == "last_row_removed" || kind == "valid" {
				require.Equal(t, http.StatusOK, got.Code, "absent is complete empty; body=%s", got.Body)
				res := decodeResult(t, got.Body)
				require.Len(t, res.Created, 1)
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				var graph map[string]any
				require.NoError(t, json.Unmarshal(raw, &graph))
				rows := graph["delegation"].([]any)
				want := 1
				if kind == "valid" {
					want++
				}
				require.Len(t, rows, want)
				own := 0
				for _, row := range rows {
					edge := row.(map[string]any)
					if edge["from_agent"] == res.Created[0].NewId && edge["to_agent"] == res.Created[0].NewId {
						own++
					}
				}
				require.Equal(t, 1, own, "one self-row, no invented graph edges")
			} else {
				requirePackageStatus(t, got, http.StatusConflict, "workspace_delegation_unreadable")
				require.Equal(t, before, b2StoreImage(t, api.homePath), "strict refusal makes no store write, foreign bytes intact")
				b2RequireStagingReady(t, api, prev.StagingId)
			}
			require.NoFileExists(t, otherPath, "B2-S-137: inventory/prepare never creates V's delegation file")
		})
	}
}

func TestPackagesB2DelegationTwoAgentPrepare(t *testing.T) {
	for _, kind := range []string{"valid", "invalid", "duplicate", "unknown_field"} {
		t.Run(kind, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			ws := createWorkspaceViaAPI(t, api, "B2 graph", "")
			b2DelegationRecord(t, api.homePath, ws, kind)
			prev := b2Stage(t, api, "First", "Second")
			before := b2StoreImage(t, api.homePath)
			got := callPackageApply(t, api, b2String(t, prev, "staging_id"), applyBody("new", ws))
			if kind == "valid" {
				require.Equal(t, http.StatusOK, got.Code, "B2-S-077 control; body=%s", got.Body)
				require.Len(t, decodeResult(t, got.Body).Created, 2)
			} else {
				requirePackageStatus(t, got, http.StatusConflict, "workspace_delegation_unreadable")
				require.Equal(t, before, b2StoreImage(t, api.homePath))
			}
		})
	}
}
