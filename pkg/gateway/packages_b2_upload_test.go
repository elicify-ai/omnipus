package gateway

import (
	"archive/tar"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func b2AppendTarPart(t *testing.T, raw []byte, part tarPart) []byte {
	t.Helper()
	dec, err := zstd.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	defer dec.Close()
	tr := tar.NewReader(dec)
	parts := []tarPart{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		parts = append(parts, tarPart{name: hdr.Name, body: body, typeflag: hdr.Typeflag, link: hdr.Linkname})
	}
	return zstdTar(t, append(parts, part))
}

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
