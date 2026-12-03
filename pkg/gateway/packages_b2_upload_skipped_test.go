package gateway

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// B2-S-031 on the apply path: the committed v2 golden fixture (D8 row 2, built by
// the B2 writer and never regenerated) imports into a workspace as Main, Worker
// and External worker with their kinds.
func TestPackagesB2GoldenV2Apply(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "omnpkg", "testdata", "golden", "v2-three-agents.omnpkg"))
	if errors.Is(err, os.ErrNotExist) {
		t.Fatal("BLOCKED: B2-writer v2-three-agents golden not implemented — required by B2-S-031 / D8 row 2 (produced by the B2 writer, committed unchanged; this test reads it and never regenerates it)")
	}
	require.NoError(t, err)
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Golden", "")
	prev := stageUpload(t, api, raw)
	require.Len(t, prev.WillAdd, 3, "B2-S-031: the fixture holds three agents")
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-031; body=%s", got.Body)
	res := decodeResult(t, got.Body)
	require.Len(t, res.Created, 3)
	agents, skipped, err := agentstore.New(api.homePath).List()
	require.NoError(t, err)
	require.Empty(t, skipped)
	require.Len(t, agents, 3)
	kinds := make([]string, 0, 3)
	for _, agent := range agents {
		encoded, err := json.Marshal(agent)
		require.NoError(t, err)
		var record map[string]any
		require.NoError(t, json.Unmarshal(encoded, &record))
		kind := "main"
		if record["type"] == "worker" {
			kind = "worker"
		}
		if sub, ok := record["subagents"].(map[string]any); ok {
			// The external kind is executor.kind == "external-cli" (the create
			// path seeds a plain worker with kind "native"); any executor object
			// alone is not the external kind.
			if exec, isObj := sub["executor"].(map[string]any); isObj && exec["kind"] == "external-cli" {
				kind = "external_worker"
			}
		}
		kinds = append(kinds, kind)
	}
	require.ElementsMatch(t, []string{"main", "worker", "external_worker"}, kinds, "B2-S-031: added with their kinds")
}

// b2BundleManifest is the manifest of a bundle, read from its first tar entry.
func b2BundleManifest(t *testing.T, bundle []byte) map[string]any {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(b2DecodedTar(t, bundle)))
	hdr, err := tr.Next()
	require.NoError(t, err)
	require.Equal(t, "manifest.json", hdr.Name, "the manifest is the first entry")
	raw, err := io.ReadAll(tr)
	require.NoError(t, err)
	return b2JSON(t, raw)
}

// B2-S-012: the bundle the writer builds for three agents is format 3 since
// the base switch (was 2), scope agents, with three elements carrying bytes,
// ref and an empty requires (no owner), plus left_out
// and selection; Verify passes; and on a fresh install it imports three agents
// whose prompts are the source's bytes.
func TestPackagesB2BuiltBundleIsFormat2AndImports(t *testing.T) {
	source := packageAPI(t)
	names := []string{"Alpha", "Beta", "Gamma"}
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = createMainAgent(t, source, name, name+" prompt\n")
	}
	got := callPackageExport(t, source, `{"agent_ids":["`+strings.Join(ids, `","`)+`"]}`)
	require.Equal(t, http.StatusOK, got.Code, "B2-S-010/012: three agents export as one bundle; body=%.300s", got.Body)
	bundle := got.Body

	_, err := omnpkg.Verify(bytes.NewReader(bundle))
	require.NoError(t, err, "B2-S-012: verify passes")
	manifest := b2BundleManifest(t, bundle)
	// Re-pointed at BE2's format-3 switch (spec-base I20, BASE-01, Part 4):
	// the writer writes 3 with ref and requires on every element.
	require.EqualValues(t, 3, manifest["format_version"])
	require.Equal(t, "agents", manifest["scope"])
	elements, ok := manifest["elements"].([]any)
	require.True(t, ok)
	require.Len(t, elements, 3)
	for i, raw := range elements {
		el, isObj := raw.(map[string]any)
		require.True(t, isObj, "element %d is an object", i)
		require.Equal(t, "agent", el["type"])
		require.Equal(t, names[i], el["name"], "FR-006: elements are ordered by name, then source ID")
		require.Equal(t, "agent:"+ids[i], el["ref"], "BASE-02: ref is <type>:<source_id>")
		require.Equal(t, []any{}, el["requires"], "BASE-01: requires is present and empty for agents")
		size, isNum := el["bytes"].(float64)
		require.True(t, isNum, "element %d carries a numeric byte size", i)
		require.Greater(t, size, float64(0))
	}
	require.Contains(t, manifest, "left_out")
	selection, ok := manifest["selection"].(map[string]any)
	require.True(t, ok, "selection is recorded")
	require.Equal(t, "agents", selection["scope"])
	require.ElementsMatch(t, []any{ids[0], ids[1], ids[2]}, selection["agent_ids"], "the recorded selection is the three agents")

	fresh := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, fresh, "Fresh", "")
	prev := stageUpload(t, fresh, bundle)
	require.Len(t, prev.WillAdd, 3)
	applied := callPackageApply(t, fresh, prev.StagingId, applyBody("new", ws))
	require.Equal(t, http.StatusOK, applied.Code, "B2-S-012: import adds 3 agents; body=%s", applied.Body)
	res := decodeResult(t, applied.Body)
	require.Len(t, res.Created, 3)
	for i, created := range res.Created {
		require.Equal(t, names[i], created.Name)
		want, err := os.ReadFile(filepath.Join(source.homePath, "agents", ids[i], "SOUL.md"))
		require.NoError(t, err)
		require.Equal(t, want, fileBytes(t, filepath.Join(fresh.homePath, "agents", created.NewId, "SOUL.md")),
			"the imported prompt is the source's bytes")
	}
}

func b2DecodedTar(t *testing.T, bundle []byte) []byte {
	t.Helper()
	dec, err := zstd.NewReader(bytes.NewReader(bundle))
	require.NoError(t, err)
	defer dec.Close()
	raw, err := io.ReadAll(dec)
	require.NoError(t, err)
	return raw
}
