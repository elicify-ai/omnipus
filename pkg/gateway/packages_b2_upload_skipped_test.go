package gateway

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2-S-039 on the real upload and apply path (the omnpkg pack asserts the same
// bundle at the reader level: TestB2ManifestOwnedUnknownType). A format-2 bundle
// with an UNOWNED `memory` part: the part is listed under Skipped with a warning
// and the agent imports; with an owner the whole bundle is refused
// (D2_28_owned_memory in TestPackagesB2UploadD2Matrix).
//
// The spec does not name the warning's code or say which field carries the
// element, so the warning is required to be new (the same bundle without the part
// has fewer) and to name the part through its element_source_id, its items or its
// message; the unspecified carrier is test-disputes.md D26.
func TestPackagesB2UnownedUnknownTypeSkippedAndAgentImports(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Skipped", "")

	control := stageUpload(t, api, b2GatewayBundle(t, []string{"A"}, 2))
	require.Empty(t, control.SkippedElements, "control: a bundle of one agent skips nothing")

	prev := stageUpload(t, api, b2D2V2Memory("")(t, false))
	require.Len(t, prev.SkippedElements, 1, "B2-S-039: the unowned memory part is listed under Skipped")
	require.Equal(t, "memory", prev.SkippedElements[0].Type)
	require.Equal(t, "a", prev.SkippedElements[0].SourceId)
	require.Len(t, prev.WillAdd, 1, "the agent is still proposed")
	require.Equal(t, "agent", prev.WillAdd[0].Type)
	require.Equal(t, "a", prev.WillAdd[0].SourceId)
	require.Greater(t, len(prev.Warnings), len(control.Warnings), "B2-S-039: the skipped part carries a warning of its own")
	named := false
	for _, warning := range prev.Warnings {
		if warning.ElementSourceId != nil && *warning.ElementSourceId == "a" {
			named = true
		}
		if warning.Items != nil {
			for _, item := range *warning.Items {
				named = named || item == "a" || item == "memory"
			}
		}
		named = named || strings.Contains(warning.Message, "memory")
	}
	require.True(t, named, "a warning names the skipped part; warnings=%+v", prev.Warnings)

	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-039: the agent imports; body=%s", got.Body)
	res := decodeResult(t, got.Body)
	require.Len(t, res.Created, 1)
	require.Equal(t, "agent", res.Created[0].Type)
	require.Equal(t, "a", res.Created[0].SourceId)
	agents, skipped, err := agentstore.New(api.homePath).List()
	require.NoError(t, err)
	require.Empty(t, skipped, "not a damaged agent disguised as a skipped part")
	require.Len(t, agents, 1, "only the agent is created, never the memory part")
	require.Equal(t, res.Created[0].NewId, agents[0].ID)
}

// B2-S-034 and B2-S-044 also say what the extractor must NEVER do: no unlisted
// entry is ever created under payload/ (the test's file-creation hook records
// every create), and D2 row 17c is refused only after the whole stream was read
// (the stream counter reached the end). The refusal and the cleanup are asserted
// by TestPackagesB2UploadD2Matrix; the "never created" and "stream fully read"
// claims need the hook and the counter, which the release does not have. The same
// hook serves B2-S-038's exclusive-create test.
func TestPackagesB2ExtractCreationTrace(t *testing.T) {
	t.Fatal("BLOCKED: extraction file-creation hook (records every create under payload/) and stream-end counter not implemented — " +
		"required by B2-S-034 and B2-S-044 (no unlisted entry is ever created; row 17c is refused only after the whole stream was read); test-disputes.md D28")
}

// B2-S-031 on the apply path: the committed v2 golden fixture (D8 row 2, built by
// the B2 writer and never regenerated) imports into a workspace as Main, Worker
// and External worker with their kinds.
func TestPackagesB2GoldenV2Apply(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "omnpkg", "testdata", "golden", "v2-three-agents.omnpkg"))
	if os.IsNotExist(err) {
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
			if _, external := sub["executor"]; external {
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

// B2-S-012: the bundle the writer builds for three agents is format 2, scope
// agents, with three elements carrying ref, bytes and requires [], plus left_out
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
	require.EqualValues(t, 2, manifest["format_version"])
	require.Equal(t, "agents", manifest["scope"])
	elements, ok := manifest["elements"].([]any)
	require.True(t, ok)
	require.Len(t, elements, 3)
	for i, raw := range elements {
		el := raw.(map[string]any)
		require.Equal(t, "agent", el["type"])
		require.Equal(t, names[i], el["name"], "FR-006: elements are ordered by name, then source ID")
		require.Equal(t, "agent:"+el["source_id"].(string), el["ref"])
		require.Equal(t, []any{}, el["requires"], "requires is an empty list, not null")
		require.Greater(t, el["bytes"].(float64), float64(0))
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
