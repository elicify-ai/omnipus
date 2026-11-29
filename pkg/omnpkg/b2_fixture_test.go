package omnpkg_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// b2ArchiveParts is an independent fixture builder. Literal versions and
// relationship values come from B2 r6 FR-014/016/017, not FormatVersion.
func b2ArchiveParts(t *testing.T, count, version int) ([]tarEntry, map[string]any) {
	t.Helper()
	entries := []tarEntry{{Name: "manifest.json"}}
	elements := make([]map[string]any, 0, count)
	files := map[string]any{}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("b2-agent-%02d", i)
		ids = append(ids, id)
		rec := baseRecord(id)
		rec["name"] = fmt.Sprintf("Agent %02d", i)
		record, err := json.Marshal(rec)
		require.NoError(t, err)
		owned := []string{recordPath(id), soulPath(id), instructionsPath(id)}
		bodies := [][]byte{record, []byte(testSoulBody), []byte(testAgentBody)}
		var size int64
		for j, path := range owned {
			entries = append(entries, tarEntry{Name: path, Body: bodies[j]})
			files[path] = map[string]any{"sha256": sha256hex(bodies[j]), "size": len(bodies[j])}
			size += int64(len(bodies[j]))
		}
		el := map[string]any{"type": "agent", "schema": 1, "source_id": id, "name": rec["name"], "files": owned}
		if version >= 2 {
			el["ref"], el["bytes"], el["requires"] = "agent:"+id, size, []string{}
		}
		elements = append(elements, el)
	}
	scope := "custom"
	if version >= 2 {
		scope = "agents"
	}
	doc := map[string]any{"format": "omnpkg", "format_version": version, "scope": scope,
		"elements": elements, "counts": map[string]int{"agent": count}, "files": files,
		"source_build": "v0.1.1-b2-fixture", "created_at": "2026-11-23T00:00:00Z",
		"includes_sessions": false, "needs_secrets": []any{}}
	if version >= 2 {
		doc["left_out"] = []any{}
		doc["selection"] = map[string]any{"scope": "agents", "agent_ids": ids}
	}
	return entries, doc
}

func b2RenderArchive(t *testing.T, entries []tarEntry, doc map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	entries[0].Body = raw
	return buildArchive(t, entries)
}

func b2Bundle(t *testing.T, count, version int) []byte {
	t.Helper()
	entries, doc := b2ArchiveParts(t, count, version)
	return b2RenderArchive(t, entries, doc)
}

func b2WantError(t *testing.T, err error, code string, details map[string]string) {
	t.Helper()
	require.Error(t, err, "B2 r6: expected %s, got success", code)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "must return a typed package refusal")
	require.Equal(t, code, pe.Code)
	for key, value := range details {
		require.Equal(t, value, pe.Detail[key], "details.%s", key)
	}
}
