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

// b2RequireSameManifestRefusal asserts the two readers that must agree on a
// manifest-level row: the full reading mode (Verify) and the manifest-only mode
// (Inspect) refuse with the same code and details (B2-S-043: D2 rows 23 and
// 26-31 are manifest-level, so Inspect gives the same refusal).
func b2RequireSameManifestRefusal(t *testing.T, raw []byte, code string, details map[string]string) {
	t.Helper()
	_, err := omnpkg.Verify(bytes.NewReader(raw))
	b2WantError(t, err, code, details)
	_, err = omnpkg.Inspect(bytes.NewReader(raw))
	b2WantError(t, err, code, details)
}

// b2MemoryBundle is a format-2 bundle of one agent plus one `memory` element
// that has the agent's source ID (D2 row 28: `memory:A`), owned by owner when
// owner is not empty.
func b2MemoryBundle(t *testing.T, owner string) []byte {
	t.Helper()
	entries, doc := b2ArchiveParts(t, 1, 2)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	memory := b2UnknownPart("memory", "b2-agent-00", "memory:b2-agent-00")
	if owner != "" {
		memory["owner"] = owner
	}
	doc["elements"] = append(elements, memory)
	doc["counts"] = map[string]int{"agent": 1, "memory": 1}
	return b2RenderArchive(t, entries, doc)
}

// b2UnknownPart is a format-2 element of a type this install does not import.
func b2UnknownPart(typ, source, ref string) map[string]any {
	return map[string]any{"type": typ, "source_id": source, "name": "future " + source, "schema": 1,
		"ref": ref, "files": []string{}, "requires": []string{}, "bytes": 0}
}

// b2RelationshipBundle is a format-2 bundle of two agents (so each has a valid
// sibling) after mutate has changed its manifest document.
func b2RelationshipBundle(t *testing.T, mutate func(elements []map[string]any, doc map[string]any) []map[string]any) []byte {
	t.Helper()
	entries, doc := b2ArchiveParts(t, 2, 2)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	doc["elements"] = mutate(elements, doc)
	return b2RenderArchive(t, entries, doc)
}

// b2AssertWriterPayload compares what the writer put in the bundle for one
// agent with what the source held: SOUL.md and AGENT.md are the source's bytes,
// the record keeps the source's name, and the manifest's per-file table and the
// element's byte total agree with the bytes of the entries and with the sizes
// of the SOURCE files (not with a size read back from the writer's own output).
func b2AssertWriterPayload(t *testing.T, doc map[string]any, payload map[string][]byte, id, name string, el map[string]any) {
	t.Helper()
	require.Equal(t, []byte(testSoulBody), payload[soulPath(id)], "SOUL.md carries the source bytes (%s)", id)
	require.Equal(t, []byte(testAgentBody), payload[instructionsPath(id)], "AGENT.md carries the source bytes (%s)", id)
	var rec map[string]any
	require.NoError(t, json.Unmarshal(payload[recordPath(id)], &rec))
	require.Equal(t, name, rec["name"], "the exported record keeps the source name (%s)", id)

	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	row := func(path string) map[string]any {
		r, ok := files[path].(map[string]any)
		require.True(t, ok, "manifest lists %s", path)
		return r
	}
	require.Equal(t, map[string]any{"sha256": sha256hex([]byte(testSoulBody)), "size": float64(len(testSoulBody))},
		row(soulPath(id)), "manifest row of SOUL.md is derived from the source bytes")
	require.Equal(t, map[string]any{"sha256": sha256hex([]byte(testAgentBody)), "size": float64(len(testAgentBody))},
		row(instructionsPath(id)), "manifest row of AGENT.md is derived from the source bytes")
	record := row(recordPath(id))
	require.Equal(t, sha256hex(payload[recordPath(id)]), record["sha256"], "record row hashes the record entry")
	require.Equal(t, float64(len(payload[recordPath(id)])), record["size"], "record row sizes the record entry")
	require.Equal(t, record["size"].(float64)+float64(len(testSoulBody))+float64(len(testAgentBody)), el["bytes"],
		"element bytes = record + SOUL.md + AGENT.md (the two prompt files sized from the source)")
}

func TestB2WriterFormatAndOrder(t *testing.T) {
	// FR-006/014: deliberately reversed input; A and a tie on folded name
	// and are ordered by ID, with Z last. The payload is checked independently.
	items := []struct{ id, name string }{{"a", "alpha"}, {"b", "Alpha"}, {"z", "Zulu"}}
	src := newFakeSource()
	for _, item := range items {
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
		for _, path := range []string{recordPath(id), soulPath(id), instructionsPath(id)} {
			wantOrder = append(wantOrder, path)
		}
		name := map[string]string{"a": "alpha", "b": "Alpha", "z": "Zulu"}[id]
		b2AssertWriterPayload(t, doc, decoded.Payload, id, name, el)
	}
	require.Equal(t, wantOrder, decoded.Order)
	require.Len(t, decoded.Order, 10, "manifest plus three files of each of the three agents, nothing else")
	_, err = omnpkg.Verify(bytes.NewReader(out.Bytes()))
	require.NoError(t, err, "writer output must be importable")
	_, err = omnpkg.Inspect(bytes.NewReader(out.Bytes()))
	require.NoError(t, err, "writer output must be inspectable")
}
