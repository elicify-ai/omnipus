package omnpkg_test

import (
	"bytes"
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

// b2SameLengthAltered returns a copy of body with one byte changed. Length,
// and so the tar header size and the manifest's recorded size, stay the same:
// the only property that differs from the manifest is the SHA-256. A refusal of
// such an entry can come from the hash comparison alone (CHECK F3: a body of a
// different length is also refused by the size comparison, with the same code,
// so it cannot show that the hash is checked).
func b2SameLengthAltered(t *testing.T, body []byte) []byte {
	t.Helper()
	require.NotEmpty(t, body)
	altered := bytes.Clone(body)
	altered[0] ^= 0x01
	require.Len(t, altered, len(body), "same length: only the digest may differ")
	require.NotEqual(t, sha256hex(body), sha256hex(altered), "the altered bytes must hash differently")
	return altered
}

// b2RequireOnlyDigestDiffers asserts, on the rendered manifest document, that
// the entry's bytes match the manifest's recorded SIZE but not its recorded
// SHA-256, so a refusal of the entry can only be the hash check.
func b2RequireOnlyDigestDiffers(t *testing.T, doc map[string]any, entry tarEntry) {
	t.Helper()
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok, "manifest files map")
	info, ok := files[entry.Name].(map[string]any)
	require.True(t, ok, "manifest lists %s", entry.Name)
	require.Equal(t, len(entry.Body), info["size"], "size recorded in the manifest equals the entry's length")
	require.NotEqual(t, sha256hex(entry.Body), info["sha256"], "the manifest's digest is not the entry's digest")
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
