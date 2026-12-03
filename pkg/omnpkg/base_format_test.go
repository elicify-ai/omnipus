package omnpkg_test

// BASE-T01 — format 3 and the v3 golden (spec-base.md r3 BASE-01, scenarios
// BASE-S-01/02/03, dataset DBASE-1). Oracles: S1 (the landing writes format 3
// — r3 I20: the constant is FormatVersionItems = 3, and BE2's one commit
// switches writer and reader together, so the writer/reader rows stay RED
// through the interface commit, where FormatVersion is still 2); readers
// accept 1, 2, 3; ≥ 4 → package_too_new; S2 (ref/owner/requires element
// fields); BASE-01 (every bundle this build writes has format_version 3; the
// v3 golden carries two agents with ref and requires: []).
//
// The landed v1/v2 golden import rows are TestB2GoldenV1Imports and
// TestB2GoldenV2Imports; this file adds the v3 row of the same outline.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// goldenV3SHA256 pins the committed fixture (BASE-01: "never regenerated").
// The fixture was generated once by a test-side builder (stdlib tar + zstd,
// never the engine), its digest pinned here; a mismatch is a loud
// regeneration alarm, not a silent re-golden.
const goldenV3SHA256 = "16f4c13d00cc40ab5432b56d13f2a4142ff6ce1ff559539d88576c2fc534a5d5"

// baseAgentPair is BASE-S-01's Writer and Editor with their source IDs.
func baseAgentPair(t *testing.T) (*fakeSource, []string) {
	t.Helper()
	src := newFakeSource()
	src.withAgent(t, testSourceID, baseRecord(testSourceID), []byte(testSoulBody), []byte(testAgentBody))
	rec2 := baseRecord(testSourceID2)
	rec2["name"] = "Editor"
	rec2["description"] = "Reviews and edits prose"
	src.withAgent(t, testSourceID2, rec2, []byte(testSoulBody), []byte(testAgentBody))
	return src, []string{testSourceID, testSourceID2}
}

// TestBaseWriterFormat3AndRefs — BASE-S-01: a two-agent export is format 3
// with refs. Expected values: literal 3, ref "agent:<source_id>", requires []
// (S1, S2, BASE-01).
func TestBaseWriterFormat3AndRefs(t *testing.T) {
	src, ids := baseAgentPair(t)
	var out bytes.Buffer
	err := omnpkg.Export(testCtx(t), src, omnpkg.Selection{AgentIDs: ids}, &out)
	require.NoError(t, err, "a two-agent export must succeed")

	decoded := decodePackagePlain(t, out.Bytes())
	require.Equal(t, omnpkg.ManifestEntry, decoded.Order[0], "manifest stays the first entry (B2 order)")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(decoded.Payload[omnpkg.ManifestEntry], &doc))
	require.Equal(t, float64(3), doc["format_version"], "BASE-01: this build writes format_version 3")
	require.Equal(t, "agents", doc["scope"])

	elements, ok := doc["elements"].([]any)
	require.True(t, ok)
	require.Len(t, elements, 2, "two agents exported")
	// B2 order: folded name, ID tie-break — Editor before Writer.
	wantByIndex := []struct {
		id, name string
	}{
		{testSourceID2, "Editor"},
		{testSourceID, testRecordName},
	}
	for i, el := range elements {
		row, ok := el.(map[string]any)
		require.True(t, ok)
		require.Equal(t, wantByIndex[i].id, row["source_id"], "element %d keeps B2 name order", i)
		require.Equal(t, "agent:"+wantByIndex[i].id, row["ref"], "BASE-02: ref is <type>:<source_id>")
		requires, present := row["requires"]
		require.True(t, present, "BASE-01: every element carries requires")
		require.Len(t, requires, 0, "BASE-01: a two-agent bundle has no cross-kind requirements")
	}
	_, err = omnpkg.Verify(bytes.NewReader(out.Bytes()))
	require.NoError(t, err, "S-01: the bundle must verify (importable)")
}

// TestBaseReadersAcceptFormats123 — BASE-S-02 outline (S1): readers accept
// 1, 2 and 3. The v1 and v2 rows are the landed golden tests; the v3 row is
// the committed golden of this landing.
func TestBaseReadersAcceptFormats123(t *testing.T) {
	_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, 1, 1)))
	require.NoError(t, err, "S1: format 1 stays readable")
	_, err = omnpkg.Verify(bytes.NewReader(b2Bundle(t, 3, 2)))
	require.NoError(t, err, "S1: format 2 stays readable")

	raw, err := os.ReadFile(filepath.Join("testdata", "golden", "v3-two-agents.omnpkg"))
	require.NoError(t, err)
	require.Equal(t, goldenV3SHA256, sha256hex(raw), "BASE-01: the v3 golden is immutable — never regenerate it")
	_, err = omnpkg.Verify(bytes.NewReader(raw))
	require.NoError(t, err, "S1/S-02: the v3 golden must verify")

	m, payload, err := omnpkg.ReadPackage(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, 3, m.FormatVersion, "literal 3: the golden is a format 3 bundle")
	require.Len(t, m.Elements, 2, "two agents")
	for i, wantID := range []string{testSourceID, testSourceID2} {
		el := m.Elements[i]
		require.Equal(t, wantID, el.SourceID)
		require.Equal(t, "agent:"+wantID, el.Ref, "S2: the golden's refs are <type>:<source_id>")
		require.Empty(t, el.Requires, "BASE-01: the golden carries requires: []")
		require.Equal(t, []byte(testSoulBody), payload[soulPath(wantID)], "the golden carries the source SOUL.md bytes")
		var record map[string]any
		require.NoError(t, json.Unmarshal(payload[recordPath(wantID)], &record))
		require.Equal(t, wantID, record["id"])
	}
	require.Equal(t, "Writer", mustRecordName(t, payload[recordPath(testSourceID)]), "Writer's name travels")
	require.Equal(t, "Editor", mustRecordName(t, payload[recordPath(testSourceID2)]), "Editor's name travels")
}

func mustRecordName(t *testing.T, raw []byte) string {
	t.Helper()
	var record map[string]any
	require.NoError(t, json.Unmarshal(raw, &record))
	name, ok := record["name"].(string)
	require.True(t, ok, "record carries a string name")
	return name
}

// TestBaseReaderRefusesFormat4 — BASE-S-03 (S1): a bundle with format_version
// 4 is refused 422 package_too_new.
func TestBaseReaderRefusesFormat4(t *testing.T) {
	_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, 1, 4)))
	require.Error(t, err, "format 4 must be refused")
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "package_too_new", pe.Code, "S-03: the refusal code is package_too_new")
}
