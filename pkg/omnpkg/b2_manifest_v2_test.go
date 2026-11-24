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

// B2-S-039 / D2 row 28. The owned part refuses the whole bundle; the same part
// without an owner is skipped, listed for the preview, and the agent stays
// importable. (The preview's Skipped list and warning, and the import of the
// agent, are asserted on the real upload and apply path in the gateway pack:
// packages_b2_upload_test.go::TestPackagesB2UnownedUnknownTypeSkippedAndAgentImports.)
func TestB2ManifestOwnedUnknownType(t *testing.T) {
	t.Run("owned_memory_refuses", func(t *testing.T) {
		raw := b2MemoryBundle(t, "agent:b2-agent-00")
		b2RequireSameManifestRefusal(t, raw, "element_type_not_supported", map[string]string{"type": "memory"})
		_, _, err := omnpkg.ReadPackage(bytes.NewReader(raw))
		b2WantError(t, err, "element_type_not_supported", map[string]string{"type": "memory"})
	})
	t.Run("unowned_memory_skipped", func(t *testing.T) {
		raw := b2MemoryBundle(t, "")
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		require.NoError(t, err, "B2-S-039: an unowned future part is skippable (Verify)")
		_, err = omnpkg.Inspect(bytes.NewReader(raw))
		require.NoError(t, err, "B2-S-039: an unowned future part is skippable (Inspect)")
		m, payload, err := omnpkg.ReadPackage(bytes.NewReader(raw))
		require.NoError(t, err, "B2-S-039: an unowned future part is skippable")
		require.NoError(t, omnpkg.ValidateElements(m, payload))
		skipped := omnpkg.SkippedElements(m)
		require.Len(t, skipped, 1, "exactly the memory element is listed as skipped")
		require.Equal(t, "memory", skipped[0].Type)
		require.Equal(t, "b2-agent-00", skipped[0].SourceID)
		require.Equal(t, "future b2-agent-00", skipped[0].Name)
		agents := 0
		for _, el := range m.Elements {
			if el.Type == omnpkg.ElementTypeAgent {
				agents++
			}
		}
		require.Equal(t, 1, agents, "the agent stays in the bundle and is imported")
	})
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

// D2 rows 29-31 and the reference rule (FR-017). Every case has a control that
// differs from the refused bundle by exactly the one value the rule names, and
// each refused fixture violates ONLY that rule:
//
//   - duplicate_ref: a duplicate ref normally also breaks ref == type:source_id
//     (the second element's ref would not be its own) or the landed unique
//     element-identity rule (the two elements would be the same one). Two
//     elements whose types and source IDs differ only in where the colon falls
//     (`x` + `y:z` and `x:y` + `z`) are different elements, each with a ref that
//     equals its own type:source_id, and share the ref `x:y:z`. Only the
//     duplicate rule can refuse that bundle (CHECK F5: the first fixture broke
//     two rules, so removing the duplicate check left the test green).
//   - the others change one field of one element of an otherwise valid bundle.
func TestB2ManifestReferences(t *testing.T) {
	type refCase struct {
		name string
		// control is the valid bundle, refused is the one-rule violation.
		control, refused func(elements []map[string]any, doc map[string]any) []map[string]any
	}
	withCounts := func(doc map[string]any, extra map[string]int) {
		counts := map[string]int{"agent": 2}
		for k, v := range extra {
			counts[k] = v
		}
		doc["counts"] = counts
	}
	for _, tc := range []refCase{
		{
			name: "duplicate_ref",
			control: func(e []map[string]any, doc map[string]any) []map[string]any {
				withCounts(doc, map[string]int{"x": 1, "x:y": 1})
				return append(e, b2UnknownPart("x", "y:z", "x:y:z"), b2UnknownPart("x:y", "w", "x:y:w"))
			},
			refused: func(e []map[string]any, doc map[string]any) []map[string]any {
				withCounts(doc, map[string]int{"x": 1, "x:y": 1})
				return append(e, b2UnknownPart("x", "y:z", "x:y:z"), b2UnknownPart("x:y", "z", "x:y:z"))
			},
		},
		{
			// The first pack's fixture, kept: it breaks two rules at once and must
			// still be refused; its control is the same element with its own ref.
			name: "duplicate_ref_also_inconsistent",
			control: func(e []map[string]any, doc map[string]any) []map[string]any {
				withCounts(doc, map[string]int{"memory": 1})
				return append(e, b2UnknownPart("memory", "other", "memory:other"))
			},
			refused: func(e []map[string]any, doc map[string]any) []map[string]any {
				withCounts(doc, map[string]int{"memory": 1})
				return append(e, b2UnknownPart("memory", "other", "agent:b2-agent-00"))
			},
		},
		{
			name: "mismatched_ref",
			control: func(e []map[string]any, _ map[string]any) []map[string]any {
				return e
			},
			refused: func(e []map[string]any, _ map[string]any) []map[string]any {
				e[0]["ref"] = "agent:other" // D2 row 31: not agent:<its own source ID>
				return e
			},
		},
		{
			name: "dangling_requires",
			control: func(e []map[string]any, _ map[string]any) []map[string]any {
				e[1]["requires"] = []string{"agent:b2-agent-00"} // names a ref in the manifest
				return e
			},
			refused: func(e []map[string]any, _ map[string]any) []map[string]any {
				e[1]["requires"] = []string{"agent:missing"}
				return e
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("control_accepted", func(t *testing.T) {
				raw := b2RelationshipBundle(t, tc.control)
				_, err := omnpkg.Verify(bytes.NewReader(raw))
				require.NoError(t, err, "D2 accepted control: %s", tc.name)
				_, err = omnpkg.Inspect(bytes.NewReader(raw))
				require.NoError(t, err, "D2 accepted control: %s", tc.name)
			})
			t.Run("refused", func(t *testing.T) {
				b2RequireSameManifestRefusal(t, b2RelationshipBundle(t, tc.refused), "manifest_mismatch", nil)
			})
		})
	}

	// The first pack's dangling owner on an agent element, kept unchanged.
	t.Run("dangling_owner_on_agent", func(t *testing.T) {
		raw := b2RelationshipBundle(t, func(e []map[string]any, _ map[string]any) []map[string]any {
			e[0]["owner"] = "agent:missing"
			return e
		})
		b2RequireSameManifestRefusal(t, raw, "manifest_mismatch", nil)
	})

	// D2 row 30 (r3), a precedence control: the owned part's owner is absent, so
	// the reference check refuses it BEFORE the element type is considered; with
	// the owner present the same bundle is refused by row 28's rule instead,
	// which proves the reference check passed there and is what refused here.
	t.Run("dangling_owner_on_owned_part", func(t *testing.T) {
		t.Run("owner_present_is_the_type_refusal", func(t *testing.T) {
			b2RequireSameManifestRefusal(t, b2MemoryBundle(t, "agent:b2-agent-00"),
				"element_type_not_supported", map[string]string{"type": "memory"})
		})
		t.Run("owner_absent_is_manifest_mismatch", func(t *testing.T) {
			b2RequireSameManifestRefusal(t, b2MemoryBundle(t, "agent:Z"), "manifest_mismatch", nil)
		})
	})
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
