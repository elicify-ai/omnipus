package omnpkg_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestB2ManifestVersionRules(t *testing.T) {
	t.Run("v2_three_agents_accepted", func(t *testing.T) {
		_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, 3, 2)))
		require.NoError(t, err, "B2-S-012/031: format 2, three elements")
	})
	t.Run("v1_custom_scope_maps_to_agents", func(t *testing.T) {
		m, _, err := omnpkg.ReadPackage(bytes.NewReader(b2Bundle(t, 1, 1)))
		require.NoError(t, err)
		require.Equal(t, "agents", m.Scope, "FR-016: legacy custom is read as agents")
	})
	t.Run("v3_is_too_new", func(t *testing.T) {
		_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, 1, 3)))
		b2WantError(t, err, "package_too_new", map[string]string{"format_version": "3"})
	})
	t.Run("frozen_B1_refuses_v2", func(t *testing.T) {
		// Frozen copy of the B1 version-check rule from reader.go::parseManifest
		// at 6786e083b. Deliberately literal 1, never the mutable FormatVersion.
		decoded := decodePackagePlain(t, b2Bundle(t, 3, 2))
		var m struct {
			Format  string `json:"format"`
			Version int    `json:"format_version"`
		}
		require.NoError(t, json.Unmarshal(decoded.Payload["manifest.json"], &m))
		require.Equal(t, "omnpkg", m.Format)
		require.Equal(t, 2, m.Version)
		code, version := b2FrozenB1VersionCheck(m.Format, m.Version)
		require.Equal(t, "package_too_new", code)
		require.Equal(t, 2, version)
		code, _ = b2FrozenB1VersionCheck("omnpkg", 1)
		require.Equal(t, "", code, "frozen B1 accepted-version control")
	})
}

// Frozen B1 reader.go::parseManifest version branch (6786e083b).
func b2FrozenB1VersionCheck(format string, version int) (string, int) {
	if format != "omnpkg" || version < 1 {
		return "not_a_package", version
	}
	if version > 1 {
		return "package_too_new", version
	}
	return "", version
}

func TestB2ManifestOwnedUnknownType(t *testing.T) {
	for _, owned := range []bool{true, false} {
		name := "owned_memory_refuses"
		if !owned {
			name = "unowned_memory_skipped"
		}
		t.Run(name, func(t *testing.T) {
			entries, doc := b2ArchiveParts(t, 1, 2)
			elements := doc["elements"].([]map[string]any)
			memory := map[string]any{"ref": "memory:b2-agent-00", "type": "memory", "source_id": "b2-agent-00", "name": "Memory", "schema": 1, "files": []string{}, "requires": []string{}}
			if owned {
				memory["owner"] = "agent:b2-agent-00"
			}
			doc["elements"] = append(elements, memory)
			doc["counts"] = map[string]int{"agent": 1, "memory": 1}
			m, payload, err := omnpkg.ReadPackage(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			if owned {
				b2WantError(t, err, "element_type_not_supported", map[string]string{"type": "memory"})
			} else {
				require.NoError(t, err, "B2-S-039: unowned future part is skippable")
				require.NoError(t, omnpkg.ValidateElements(m, payload))
				require.Len(t, m.Elements, 2, "keep the skipped element visible for the preview")
			}
		})
	}
}

func TestB2ManifestReferences(t *testing.T) {
	for _, name := range []string{"duplicate_ref", "dangling_owner", "mismatched_ref", "dangling_requires"} {
		t.Run(name, func(t *testing.T) {
			entries, doc := b2ArchiveParts(t, 1, 2)
			elements := doc["elements"].([]map[string]any)
			switch name {
			case "duplicate_ref":
				elements = append(elements, map[string]any{"type": "memory", "source_id": "other", "name": "future", "schema": 1, "ref": "agent:b2-agent-00", "files": []string{}})
				doc["counts"] = map[string]int{"agent": 1, "memory": 1}
			case "dangling_owner":
				elements[0]["owner"] = "agent:missing"
			case "mismatched_ref":
				elements[0]["ref"] = "agent:other"
			case "dangling_requires":
				elements[0]["requires"] = []string{"agent:missing"}
			}
			doc["elements"] = elements
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			b2WantError(t, err, "manifest_mismatch", nil)
		})
	}
}

func TestB2WriterFormatAndOrder(t *testing.T) {
	// FR-006/014: deliberately reversed input; A and a tie on folded name
	// and are ordered by ID, with Z last. The payload is checked independently.
	src := newFakeSource()
	for _, item := range []struct{ id, name string }{{"a", "alpha"}, {"b", "Alpha"}, {"z", "Zulu"}} {
		rec := baseRecord(item.id)
		rec["name"] = item.name
		src.withAgent(t, item.id, rec, []byte(testSoulBody), []byte(testAgentBody))
	}
	var out bytes.Buffer
	err := omnpkg.Export(testCtx(t), src, omnpkg.Selection{AgentIDs: []string{"z", "b", "a"}}, &out)
	require.NoError(t, err, "B2-S-012: writer accepts three agents")
	decoded := decodePackagePlain(t, out.Bytes())
	var doc map[string]any
	require.NoError(t, json.Unmarshal(decoded.Payload["manifest.json"], &doc))
	require.Equal(t, float64(2), doc["format_version"])
	require.Equal(t, "agents", doc["scope"])
	require.Equal(t, false, doc["includes_sessions"])
	require.Equal(t, map[string]any{"agent": float64(3)}, doc["counts"])
	require.Contains(t, doc, "left_out")
	require.Contains(t, doc, "selection")
	elements, ok := doc["elements"].([]any)
	require.True(t, ok)
	require.Len(t, elements, 3)
	wantOrder := []string{"manifest.json"}
	for i, id := range []string{"a", "b", "z"} {
		el, ok := elements[i].(map[string]any)
		require.True(t, ok)
		require.Equal(t, id, el["source_id"])
		require.Equal(t, "agent:"+id, el["ref"])
		require.Equal(t, []any{}, el["requires"])
		require.NotContains(t, el, "owner")
		require.Equal(t, float64(1), el["schema"])
		var size int
		for _, path := range []string{recordPath(id), soulPath(id), instructionsPath(id)} {
			wantOrder = append(wantOrder, path)
			size += len(decoded.Payload[path])
		}
		require.Equal(t, float64(size), el["bytes"])
	}
	require.Equal(t, wantOrder, decoded.Order)
	_, err = omnpkg.Verify(bytes.NewReader(out.Bytes()))
	require.NoError(t, err, "writer output must be importable")
}
