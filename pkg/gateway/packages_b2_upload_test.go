package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPackagesB2GoldenV1Apply(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Golden", "")
	raw, err := os.ReadFile(filepath.Join("..", "omnpkg", "testdata", "golden", "v1-one-agent.omnpkg"))
	require.NoError(t, err)
	prev := stageUpload(t, api, raw)
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-030 guard; body=%s", got.Body)
	res := decodeResult(t, got.Body)
	require.Len(t, res.Created, 1)
	require.Equal(t, "Writer", res.Created[0].Name)
	require.Contains(t, workspaceTeam(t, api.homePath, ws), res.Created[0].NewId)
}
