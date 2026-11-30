package gateway

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// Independent B2 fixture builder. Version 1 is intentional for apply tests:
// format acceptance must not mask the missing multi-agent apply behaviour.
func b2GatewayBundle(t *testing.T, names []string, version int) []byte {
	t.Helper()
	parts, doc := b2GatewayParts(t, names, version)
	return b2GatewayRender(t, parts, doc)
}

// b2GatewayRender writes the manifest document into the first part and
// returns the compressed bundle. A test changes parts or doc between
// b2GatewayParts and b2GatewayRender to build one hostile variant.
func b2GatewayRender(t *testing.T, parts []tarPart, doc map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	parts[0].body = raw
	return zstdTar(t, parts)
}

// b2GatewayParts is b2GatewayBundle without the last step: the tar parts
// (manifest first) and the manifest document, agents named b2-source-NN.
func b2GatewayParts(t *testing.T, names []string, version int) ([]tarPart, map[string]any) {
	t.Helper()
	ids := make([]string, len(names))
	for i := range names {
		ids[i] = fmt.Sprintf("b2-source-%02d", i)
	}
	return b2GatewayPartsFor(t, ids, names, version)
}

// b2GatewayPartsFor builds the parts and document for agents with the given
// source IDs (the D2 rows name the agent folder: `a`, `CONX`).
func b2GatewayPartsFor(t *testing.T, ids, names []string, version int) ([]tarPart, map[string]any) {
	t.Helper()
	require.Len(t, ids, len(names))
	parts := []tarPart{{name: "manifest.json"}}
	files := map[string]any{}
	elements := make([]map[string]any, 0, len(names))
	for i, name := range names {
		id := ids[i]
		record := mainRecord(id, name, "B2 test agent")
		rec, err := json.Marshal(record)
		require.NoError(t, err)
		paths := []string{agentRecordPath(id), agentSoulPath(id), agentMDPath(id)}
		bodies := [][]byte{rec, []byte("B2 prompt " + name + "\n"), []byte("B2 instructions " + name + "\n")}
		var size int
		for j, path := range paths {
			parts = append(parts, tarPart{name: path, body: bodies[j]})
			files[path] = map[string]any{"sha256": sha256hex(bodies[j]), "size": len(bodies[j])}
			size += len(bodies[j])
		}
		el := map[string]any{"type": "agent", "schema": 1, "source_id": id, "name": name, "files": paths}
		if version >= 2 {
			el["bytes"] = size
		}
		elements = append(elements, el)
	}
	scope := "custom"
	if version >= 2 {
		scope = "agents"
	}
	doc := map[string]any{"format": "omnpkg", "format_version": version, "scope": scope,
		"source_build": "v0.1.1-b2-test", "created_at": "2026-11-23T00:00:00Z",
		"includes_sessions": false, "elements": elements, "counts": map[string]int{"agent": len(names)}, "files": files}
	if version >= 2 {
		// FR-014: the writer's format 2 also carries left_out and selection.
		doc["left_out"] = []any{}
		doc["selection"] = map[string]any{"scope": "agents", "agent_ids": ids}
	}
	return parts, doc
}

func b2JSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "expected JSON, got %q", raw)
	return doc
}

// b2JournalPath is the extended S1a journal of staging id (B2A-15):
// backups/.staging/<staging_id>/journal.json. There is no operation record:
// the one journal is the only recovery record (founder 28 Nov, Q4).
func b2JournalPath(home, stagingID string) string {
	return filepath.Join(home, "backups", ".staging", stagingID, omnpkg.JournalName)
}

// b2JournalIDs is the ordered list of new agent IDs of a journal document
// (B2A-15: the journal is extended from one new_agent_id to an ordered list).
func b2JournalIDs(t *testing.T, doc map[string]any) []string {
	t.Helper()
	rows, ok := doc["new_agent_ids"].([]any)
	require.True(t, ok, "B2A-15: the journal lists the new agent IDs in order; doc=%v", doc)
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		id, ok := row.(string)
		require.True(t, ok, "B2A-15: the journal's list holds agent ID strings; doc=%v", doc)
		out = append(out, id)
	}
	return out
}

// b2ApplyBody is the apply request body: mode and the destination workspace.
// There is no client import_id and no plan digest (B8 defers the look-up; the
// trim drops plan_digest).
func b2ApplyBody(t *testing.T, ws string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"mode": "new", "workspace_id": ws})
	require.NoError(t, err)
	return string(raw)
}

func b2String(t *testing.T, doc map[string]any, key string) string {
	t.Helper()
	value, ok := doc[key].(string)
	require.True(t, ok, "required string %s in %#v", key, doc)
	return value
}

func b2RequireStagingReady(t *testing.T, api *restAPI, id string) {
	t.Helper()
	// BeginApply/AbortApply is the real staging state machine, not a field scan.
	require.NoError(t, api.packageRegistry().BeginApply(id), "staging should be ready")
	require.NoError(t, api.packageRegistry().AbortApply(id))
}
