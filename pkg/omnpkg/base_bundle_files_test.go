package omnpkg_test

// BASE-T05 — streaming bundle files (spec-base.md BASE-07, S6, scenario
// BASE-S-01). Oracles: S6's exact shapes (BundleElement, BundleFile with
// Path/Mode/Size/Open, PayloadSource), BASE-07 (writeBundle takes
// []BundleElement; modes 0644 / 0755 from executable; each file opened only
// while written; an agent-only bundle's entries equal B2's except the
// BASE-01/02 manifest fields).

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// baseDecodeWithModes decodes a package test-side and records each entry's
// tar mode, so the executable rule is checked against the stored archive —
// never against the engine's own report.
func baseDecodeWithModes(t *testing.T, pkg []byte) (decodedPackage, map[string]int64) {
	t.Helper()
	zr, err := zstd.NewReader(bytes.NewReader(pkg))
	require.NoError(t, err)
	defer zr.Close()
	tr := tar.NewReader(zr)
	dec := decodedPackage{Payload: map[string][]byte{}}
	modes := map[string]int64{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "tar decode of the export output")
		dec.Order = append(dec.Order, hdr.Name)
		modes[hdr.Name] = hdr.Mode
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		dec.Payload[hdr.Name] = body
	}
	return dec, modes
}

const baseGizmoBody = "gizmo payload written while open\n"

// baseExportGizmos exports a pick selection whose roots are gizmos.
func baseExportGizmos(t *testing.T, ids ...string) []byte {
	t.Helper()
	src := newFakeSource()
	roots := make([]omnpkg.ElementRef, 0, len(ids))
	for _, id := range ids {
		baseGizmo.install(id, "Gizmo "+id, baseGizmoBody)
		roots = append(roots, baseRef("gizmo", id))
	}
	var out bytes.Buffer
	err := omnpkg.Export(testCtx(t), src, omnpkg.Selection{Scope: "pick", Roots: roots}, &out)
	require.NoError(t, err, "a gizmo export must succeed")
	return out.Bytes()
}

func TestBaseStreamingWriter(t *testing.T) {
	resetBaseKinds(t)

	t.Run("kind_files_are_written_with_content_ref_and_mode_0644", func(t *testing.T) {
		pkg := baseExportGizmos(t, "g1", "g2")
		dec, modes := baseDecodeWithModes(t, pkg)
		require.Equal(t, omnpkg.ManifestEntry, dec.Order[0], "manifest stays the first entry")
		require.Len(t, dec.Order, 3, "manifest plus one file per gizmo, nothing else")
		require.Equal(t, baseGizmoBody, string(dec.Payload["omnipus/gizmos/g1/main.txt"]),
			"the bundle carries the kind's streamed bytes")
		require.Equal(t, baseGizmoBody, string(dec.Payload["omnipus/gizmos/g2/main.txt"]))
		require.Equal(t, int64(0o644), modes["omnipus/gizmos/g1/main.txt"],
			"BASE-07: a non-executable kind file is stored 0644")

		// every file was opened exactly once — the writer never pre-opens or
		// re-opens (S6: opens each file only while writing it)
		require.Len(t, baseGizmo.eventsOf("open:g1"), 1, "S6: exactly one Open per file")
		require.Len(t, baseGizmo.eventsOf("open:g2"), 1, "S6: exactly one Open per file")
	})

	t.Run("executable_files_are_stored_0755", func(t *testing.T) {
		baseGizmo.executable["gx"] = true
		pkg := baseExportGizmos(t, "gx")
		_, modes := baseDecodeWithModes(t, pkg)
		require.Equal(t, int64(0o755), modes["omnipus/gizmos/gx/main.txt"],
			"BASE-07: executable is stored 0755")
	})

	t.Run("open_failure_aborts_the_export", func(t *testing.T) {
		baseGizmo.failOpen = "gb"
		src := newFakeSource()
		var out bytes.Buffer
		err := omnpkg.Export(testCtx(t), src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:gb"),
		}, &out)
		require.Error(t, err, "BASE-07: a stream that cannot be opened aborts the export — never a silent empty file")
	})

	t.Run("agent_only_bundle_entries_equal_b2_except_manifest_fields", func(t *testing.T) {
		// BASE-07 last sentence. B2's entry order is manifest first, then
		// record, SOUL.md, AGENT.md per agent in bundle order.
		src := newFakeSource()
		src.withAgent(t, testSourceID, baseRecord(testSourceID), []byte(testSoulBody), []byte(testAgentBody))
		var out bytes.Buffer
		err := omnpkg.Export(testCtx(t), src, omnpkg.Selection{AgentIDs: []string{testSourceID}}, &out)
		require.NoError(t, err)
		dec, modes := baseDecodeWithModes(t, out.Bytes())
		require.Equal(t, []string{
			omnpkg.ManifestEntry,
			recordPath(testSourceID), soulPath(testSourceID), instructionsPath(testSourceID),
		}, dec.Order, "the agent-only entry set equals B2's")
		for _, name := range dec.Order {
			require.Equal(t, int64(0o644), modes[name], "agent files stay non-executable (B2)")
		}
	})
}
