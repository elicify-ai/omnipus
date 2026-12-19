package omnpkg_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2-S-030 / D8. This fixture was emitted once by the B1 writer at
// 6786e083b56872f441cf4f9a09cebbf8ec07d5fd, before any B2 change. Never regenerate it.
// Its expected fields are the B1 fixture input, not observed reader output.
func TestB2GoldenV1Imports(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden", "v1-one-agent.omnpkg"))
	require.NoError(t, err)
	require.Equal(t, "6c44fddb829f89e0ede50e0893f42add8992636ffe49ff19b16684e732738cd8", sha256hex(raw), "immutable B1 fixture")
	report, err := omnpkg.Verify(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, []string{instructionsPath(testSourceID), soulPath(testSourceID), recordPath(testSourceID)}, report.FilesVerified)
	m, payload, err := omnpkg.ReadPackage(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, 1, m.FormatVersion)
	require.Len(t, m.Elements, 1)
	require.Equal(t, testSourceID, m.Elements[0].SourceID)
	require.Equal(t, "Writer", m.Elements[0].Name)
	require.Equal(t, []byte(testSoulBody), payload[soulPath(testSourceID)])
	require.Equal(t, []byte(testAgentBody), payload[instructionsPath(testSourceID)])
	var record map[string]any
	require.NoError(t, json.Unmarshal(payload[recordPath(testSourceID)], &record))
	require.Equal(t, "custom", record["type"])
	require.Equal(t, testSourceID, record["id"])
}

func TestB2GoldenV2Imports(t *testing.T) {
	// B2-S-031: a hand-built archive is NOT a B2-writer golden. Keep the
	// dependency loud until the actual writer can produce the immutable file.
	raw, err := os.ReadFile(filepath.Join("testdata", "golden", "v2-three-agents.omnpkg"))
	if errors.Is(err, os.ErrNotExist) {
		t.Fatal("BLOCKED: B2-writer v2-three-agents golden not implemented — required by B2-S-031 / D8 row 2")
	}
	require.NoError(t, err)
	_, err = omnpkg.Verify(bytes.NewReader(raw))
	require.NoError(t, err, "B2-S-031: the committed v2 fixture must verify")
	m, payload, err := omnpkg.ReadPackage(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, 2, m.FormatVersion)
	require.Len(t, m.Elements, 3)
	kinds := make([]string, 0, 3)
	for _, el := range m.Elements {
		var record map[string]any
		require.NoError(t, json.Unmarshal(payload[recordPath(el.SourceID)], &record))
		kind := "main"
		if record["type"] == "worker" {
			kind = "worker"
		}
		if sub, ok := record["subagents"].(map[string]any); ok {
			// The external kind is executor.kind == "external-cli"; a bare
			// executor object is not the external kind (a plain worker carries
			// kind "native").
			if exec, isObj := sub["executor"].(map[string]any); isObj && exec["kind"] == "external-cli" {
				kind = "external_worker"
			}
		}
		kinds = append(kinds, kind)
	}
	require.ElementsMatch(t, []string{"main", "worker", "external_worker"}, kinds)
}
