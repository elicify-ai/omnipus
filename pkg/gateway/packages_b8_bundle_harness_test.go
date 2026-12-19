package gateway

import (
	"encoding/json"
	"net/http"
	"sort"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// not-wire-format: local archive-construction input; ManifestElement is the
// engine's existing bundle schema. HTTP request/response types remain generated.
type b8BundleElement struct {
	Element omnpkg.ManifestElement
	Files   map[string][]byte
}

func b8ExtendedBundle(t *testing.T, ids, names []string, extra ...b8BundleElement) []byte {
	t.Helper()
	parts, doc := b2GatewayPartsFor(t, ids, names, 2)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok)
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	for _, addition := range extra {
		el := addition.Element
		paths := make([]string, 0, len(addition.Files))
		for path := range addition.Files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		size := 0
		for _, path := range paths {
			body := addition.Files[path]
			parts = append(parts, tarPart{name: path, body: body})
			files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
			size += len(body)
		}
		ref := el.Ref
		if ref == "" {
			ref = el.Type + ":" + el.SourceID
		}
		row := map[string]any{"ref": ref, "type": el.Type, "schema": 1, "source_id": el.SourceID, "name": el.Name, "files": paths, "bytes": size}
		if el.Owner != "" {
			row["owner"] = el.Owner
		}
		elements = append(elements, row)
		counts[el.Type]++
	}
	doc["elements"] = elements
	return b2GatewayRender(t, parts, doc)
}

func b8UploadBundle(t *testing.T, f *b8GatewayFixture, bundle []byte) gen.PackageImportPreview {
	t.Helper()
	got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
	require.Equal(t, http.StatusCreated, got.Code, "valid independently constructed bundle; body=%s", got.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &preview))
	require.NotEmpty(t, preview.StagingId)
	f.id = preview.StagingId
	return preview
}

func b8Preview(t *testing.T, got packageHTTP) gen.PackageImportPreview {
	t.Helper()
	require.Equal(t, http.StatusOK, got.Code, "real B8 replan must execute; body=%s", got.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &preview))
	return preview
}

func b8Row(t *testing.T, rows *[]gen.PackageItemRow, ref string) gen.PackageItemRow {
	t.Helper()
	require.NotNil(t, rows, "required item list")
	var selected []gen.PackageItemRow
	for _, row := range *rows {
		if row.Ref == ref {
			selected = append(selected, row)
		}
	}
	require.Len(t, selected, 1, "one row for independently chosen input ref %s", ref)
	return selected[0]
}

func b8WorkspaceElement(t *testing.T, id, name string, members []string) b8BundleElement {
	t.Helper()
	// The fixed test member list is encoded as input, never read from a plan.
	team, err := json.Marshal(members)
	require.NoError(t, err)
	base := "omnipus/workspaces/" + id + "/"
	return b8BundleElement{Element: omnpkg.ManifestElement{Type: "workspace", SourceID: id, Name: name}, Files: map[string][]byte{
		base + "workspace.json":  []byte(`{"name":` + packageJSONString(name) + `,"status":"active","core_team":` + string(team) + `,"builtin_members":[]}`),
		base + "AGENT.md":        []byte("imported instructions\n"),
		base + "delegation.json": []byte("[]"),
	}}
}

func b8WorkElement(owner string, files map[string][]byte) b8BundleElement {
	out := b8BundleElement{Element: omnpkg.ManifestElement{Type: "work_files", SourceID: owner + "/work", Owner: "workspace:" + owner, Name: "Work files"}, Files: map[string][]byte{}}
	for path, body := range files {
		out.Files["omnipus/workspaces/"+owner+"/work/"+path] = body
	}
	return out
}

// The containment/owner fixtures also include this owner's work_files.
// D6-3 / CA179: notes belong to that element; this helper is descriptor-only.
func b8KnowledgeElement(owner string) b8BundleElement {
	base := "omnipus/workspaces/" + owner + "/"
	return b8BundleElement{Element: omnpkg.ManifestElement{Type: "knowledge", SourceID: owner + "/kb", Owner: "workspace:" + owner, Name: "Knowledge"}, Files: map[string][]byte{
		base + "kb/1.json": []byte(`{"folder":"kb","markers":[".obsidian"]}`),
	}}
}
