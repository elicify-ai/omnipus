//go:build goolm && stdjson

package pkgcmd

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const cliMemoryNotePath = "omnipus/memory/agent/mia/memories/observatory-limit.md"

func cliMemoryArchive(t *testing.T, size int, memoryName, agentName string) []byte {
	t.Helper()
	const header = "---\nid: observatory-limit\ntitle: Observatory limit\ntype: fact\ntags: []\nconfidence: 0\nstatus: active\nsupersedes: \"\"\n---\n\n"
	note := []byte(header + strings.Repeat("x", size-len(header)-1) + "\n")
	require.Len(t, note, size, "the fixture measures the whole serialized note")
	manifest := omnpkg.Manifest{
		Format: "omnpkg", FormatVersion: 4, Scope: "everything", SourceBuild: "v0.1.1-test",
		CreatedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), NeedsSecrets: []omnpkg.NeedsSecret{},
		Files: make(map[string]omnpkg.FileInfo), Counts: map[string]int{"agent_memory": 1},
		Elements: []omnpkg.ManifestElement{{
			Type: "agent_memory", Schema: 1, Ref: "agent_memory:agent:mia", SourceID: "agent:mia",
			Owner: "agent:mia", Name: memoryName, Files: []string{cliMemoryNotePath}, Bytes: int64(size),
		}},
	}
	entries := []tarEntry{{name: "manifest.json"}, {name: cliMemoryNotePath, data: note}}
	if agentName != "" {
		const prefix = "omnipus/agents/" + fixtureAgentID + "/"
		const recordPath, promptPath = prefix + "agent.json", prefix + "SOUL.md"
		record := mustJSON(t, map[string]string{"id": fixtureAgentID, "name": agentName, "type": "custom"})
		prompt := []byte("Answer in rhyme.\n")
		manifest.Elements = append(manifest.Elements, omnpkg.ManifestElement{
			Type: "agent", Schema: 1, Ref: "agent:" + fixtureAgentID, SourceID: fixtureAgentID,
			Name: agentName, Files: []string{recordPath, promptPath}, Bytes: int64(len(record) + len(prompt)),
		})
		manifest.Counts["agent"] = 1
		entries = append(entries, tarEntry{name: recordPath, data: record}, tarEntry{name: promptPath, data: prompt})
	}
	for _, entry := range entries[1:] {
		manifest.Files[entry.name] = omnpkg.FileInfo{SHA256: fmt.Sprintf("%x", sha256.Sum256(entry.data)), Size: int64(len(entry.data))}
	}
	entries[0].data = mustJSON(t, manifest)
	return tarZstd(t, entries, 0)
}

// FR-21: the offline command names the same single-note limit and file as upload.
func TestPkgCmd_VerifyNamesTheNoteOverOneMiB(t *testing.T) {
	const limit = 1_048_576
	for _, tc := range []struct {
		name string
		size int
	}{
		{"at_limit", limit}, {"one_byte_over", limit + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFixtureFile(t, t.TempDir(), "memory.omnpkg", cliMemoryArchive(t, tc.size, "Memory of Mia", ""))
			f, home := newFakeGateway(t), emptyHome(t)
			stdout, stderr, err := runCommand(t, packageCmd(f, Options{Home: home}), "", "package", "verify", path)
			requireOffline(t, f, home)
			if tc.size == limit {
				require.Equal(t, 0, exitCodeOf(t, err))
				require.Equal(t, "OK: 1 files verified\n", stdout)
				require.Empty(t, stderr)
				return
			}
			require.Equal(t, 1, exitCodeOf(t, err))
			require.Empty(t, stdout)
			require.Regexp(t, `(?i)FAILED:.*`+regexp.QuoteMeta("observatory-limit.md")+`.*`, stderr,
				"the refusal names the note, not just the bundle")
			require.Regexp(t, `(?i)\b1\s*mi?b\b`, stderr, "the refusal explains the limit for one note")
		})
	}
}

// #1094: inspect renders names supplied by a foreign file as readable single lines.
func TestPkgCmd_InspectStripsControlsFromMemoryAndAgentNames(t *testing.T) {
	const memory = "Memory of\nMia\a at the Observatory"
	const writer = "Cedar\rWriter\x7f at the Observatory"
	path := writeFixtureFile(t, t.TempDir(), "foreign.omnpkg", cliMemoryArchive(t, 512, memory, writer))
	f, home := newFakeGateway(t), emptyHome(t)
	stdout, stderr, err := runCommand(t, packageCmd(f, Options{Home: home}), "", "package", "inspect", path)
	require.Equal(t, 0, exitCodeOf(t, err), "stderr=%s", stderr)
	requireOffline(t, f, home)
	require.Empty(t, stderr)
	require.Regexp(t, `(?m)^  agent_memory "Memory of Mia at the Observatory" \(source ID agent:mia, 1 files\)$`, stdout)
	require.Regexp(t, `(?m)^  agent "Cedar Writer at the Observatory" \(source ID .*?, 2 files\)$`, stdout)
	for _, control := range []string{"\a", "\r", "\x7f", `\a`, `\r`, `\n`, `\x7f`} {
		require.NotContains(t, stdout, control, "do not print a raw or escaped control from the name")
	}
}
