package omnpkg_test

// BASE-T02 — ref rules on format 3 (spec-base.md BASE-02, scenario
// BASE-S-04, dataset DBASE-1). Oracles: BASE-02's rule list and the S-04
// examples table; every defect row answers 422 manifest_mismatch with
// details.reason and details.element. Formats 1 and 2 are not checked
// (BASE-02 last sentence).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseV3Parts builds the parts and manifest document of a clean v3 two-agent
// bundle (manifest first, refs and requires on every element), returning them
// unrendered so a test extends or patches the document before rendering.
func baseV3Parts(t *testing.T) ([]tarEntry, map[string]any) {
	t.Helper()
	parts := []tarEntry{{Name: omnpkg.ManifestEntry}}
	files := map[string]any{}
	elements := make([]map[string]any, 0, 2)
	ids := []string{testSourceID, testSourceID2}
	for i, id := range ids {
		name := testRecordName
		if i == 1 {
			name = "Editor"
		}
		rec := baseRecord(id)
		rec["name"] = name
		record, err := json.Marshal(rec)
		require.NoError(t, err)
		owned := []string{recordPath(id), soulPath(id), instructionsPath(id)}
		bodies := [][]byte{record, []byte(testSoulBody), []byte(testAgentBody)}
		var size int64
		for j, path := range owned {
			parts = append(parts, tarEntry{Name: path, Body: bodies[j]})
			files[path] = map[string]any{"sha256": sha256hex(bodies[j]), "size": len(bodies[j])}
			size += int64(len(bodies[j]))
		}
		elements = append(elements, map[string]any{
			"type": "agent", "schema": 1, "source_id": id, "name": name,
			"files": owned, "bytes": size,
			"ref":      "agent:" + id, // BASE-02: ref = <type>:<source_id>
			"requires": []any{},       // BASE-01
		})
	}
	doc := map[string]any{"format": "omnpkg", "format_version": 3, "scope": "agents",
		"elements": elements, "counts": map[string]int{"agent": 2}, "files": files,
		"source_build": "v0.1.1-base-test", "created_at": "2026-12-03T00:00:00Z",
		"includes_sessions": false, "needs_secrets": []any{},
		"left_out":  []any{},
		"selection": map[string]any{"scope": "agents", "agent_ids": ids},
	}
	return parts, doc
}

// baseExtraElement appends one extra element row to a baseV3Parts document.
func baseExtraElement(doc map[string]any, el map[string]any) {
	doc["elements"] = append(doc["elements"].([]map[string]any), el)
	// Keep the counts true: the counts check (manifest_mismatch) is not what
	// these tests are about (CA ruling 33).
	if counts, ok := doc["counts"].(map[string]int); ok {
		if typ, ok := el["type"].(string); ok {
			counts[typ]++
		}
	}
}

func baseV3Bundle(t *testing.T, patch func(doc map[string]any)) []byte {
	t.Helper()
	parts, doc := baseV3Parts(t)
	if patch != nil {
		patch(doc)
	}
	return baseRender(t, parts, doc)
}

func baseRender(t *testing.T, parts []tarEntry, doc map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	parts[0].Body = raw
	return buildArchive(t, parts)
}

// baseWantManifestMismatch asserts one S-04 row: 422 manifest_mismatch with
// details.reason reason and a details.element naming the element.
func baseWantManifestMismatch(t *testing.T, err error, reason string, elementContains string) {
	t.Helper()
	require.Error(t, err, "expected %s, got success", reason)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "must return a typed package refusal")
	require.Equal(t, "manifest_mismatch", pe.Code, "BASE-02: ref rules answer manifest_mismatch")
	require.Equal(t, reason, pe.Detail["reason"], "details.reason")
	require.NotEmpty(t, pe.Detail["element"], "details.element names the element")
	if elementContains != "" {
		require.Contains(t, pe.Detail["element"], elementContains, "details.element")
	}
}

func TestBaseRefRules(t *testing.T) {
	t.Run("clean_v3_two_agents_accepted", func(t *testing.T) {
		_, err := omnpkg.Verify(bytes.NewReader(baseV3Bundle(t, nil)))
		require.NoError(t, err, "DBASE-1 row 1: the valid v3 two-agent bundle imports")
	})

	t.Run("ref_mismatch", func(t *testing.T) {
		// S-04 row 1: ref "agent:x" on an element whose source_id is "y".
		raw := baseV3Bundle(t, func(doc map[string]any) {
			el := doc["elements"].([]map[string]any)[0]
			el["ref"] = "agent:x"
		})
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		baseWantManifestMismatch(t, err, "ref_mismatch", testSourceID)
	})

	t.Run("duplicate_ref", func(t *testing.T) {
		// S-04 row 2: two elements with ref "agent:<id0>".
		raw := baseV3Bundle(t, func(doc map[string]any) {
			for _, el := range doc["elements"].([]map[string]any) {
				el["ref"] = "agent:" + testSourceID
			}
		})
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		baseWantManifestMismatch(t, err, "duplicate_ref", "")
	})

	t.Run("dangling_owner", func(t *testing.T) {
		// S-04 row 3: owner "agent:zzz" is not an element of the bundle. The
		// owned element's kind allows agent owners (basememory: agents).
		raw := baseV3Bundle(t, func(doc map[string]any) {
			baseExtraElement(doc, map[string]any{
				"type": "basememory", "schema": 1, "source_id": "m1", "name": "Memory",
				"files": []any{}, "ref": "basememory:m1", "requires": []any{},
				"owner": "agent:zzz",
			})
		})
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		baseWantManifestMismatch(t, err, "dangling_owner", "")
	})

	t.Run("dangling_requires", func(t *testing.T) {
		// S-04 row 4: requires ["skill:zzz"] is not in the bundle.
		raw := baseV3Bundle(t, func(doc map[string]any) {
			doc["elements"].([]map[string]any)[0]["requires"] = []any{"skill:zzz"}
		})
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		baseWantManifestMismatch(t, err, "dangling_requires", "")
	})

	t.Run("owner_not_allowed", func(t *testing.T) {
		// S-04 row 5: a test kind whose owners are gizmos carries owner
		// "workspace:w". The owner element exists in the bundle but its type
		// is not in the kind's OwnerTypes — owner_not_allowed, not dangling.
		raw := baseV3Bundle(t, func(doc map[string]any) {
			baseExtraElement(doc, map[string]any{
				"type": "workspace", "schema": 1, "source_id": "w", "name": "WS",
				"files": []any{}, "ref": "workspace:w", "requires": []any{},
			})
			baseExtraElement(doc, map[string]any{
				"type": "ownedthing", "schema": 1, "source_id": "o1", "name": "Owned",
				"files": []any{}, "ref": "ownedthing:o1", "requires": []any{},
				"owner": "workspace:w",
			})
		})
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		baseWantManifestMismatch(t, err, "owner_not_allowed", "")
	})

	t.Run("format_2_stray_ref_is_not_checked", func(t *testing.T) {
		// DBASE-1: a v2 bundle with stray refs that would break every ref
		// rule must still import — ref rules apply to format 3 only.
		parts, doc := b2ArchiveParts(t, 2, 2)
		for i, el := range doc["elements"].([]map[string]any) {
			el["ref"] = fmt.Sprintf("deliberately-wrong-%d", i)
		}
		raw := baseRender(t, parts, doc)
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		require.NoError(t, err, "BASE-02: formats 1 and 2 are not checked for refs")
	})

	t.Run("source_id_with_colon_splits_at_first_colon", func(t *testing.T) {
		// DBASE-1: a source id containing ":" — the ref splits at the FIRST
		// colon, so "gizmo:aa:bb" names source id "aa:bb" and is consistent.
		// A kind element is used because the agent layout rules tie file
		// paths to agent IDs, which cannot contain a colon.
		parts, doc := baseV3Parts(t)
		baseExtraElement(doc, map[string]any{
			"type": "gizmo", "schema": 1, "source_id": "aa:bb", "name": "Colon",
			"files":    []any{"omnipus/gizmos/aa-bb/main.txt"},
			"ref":      "gizmo:aa:bb",
			"requires": []any{},
		})
		doc["files"].(map[string]any)["omnipus/gizmos/aa-bb/main.txt"] =
			map[string]any{"sha256": sha256hex([]byte("gizmo body")), "size": len("gizmo body")}
		parts = append(parts, tarEntry{Name: "omnipus/gizmos/aa-bb/main.txt", Body: []byte("gizmo body")})
		raw := baseRender(t, parts, doc)
		m, _, err := omnpkg.ReadPackage(bytes.NewReader(raw))
		require.NoError(t, err, "a colon inside the source id is not a defect")
		var found bool
		for _, el := range m.Elements {
			if el.Type == "gizmo" {
				found = true
				require.Equal(t, "aa:bb", el.SourceID, "the id is everything after the first colon")
				require.Equal(t, "gizmo:aa:bb", el.Ref)
			}
		}
		require.True(t, found, "the gizmo element is present in the read manifest")
	})
}
