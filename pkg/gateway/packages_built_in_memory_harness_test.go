package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const (
	builtInMiaID       = string(coreagent.IDMia)
	builtInJimID       = string(coreagent.IDJim)
	builtInMiaRef      = "agent_memory:agent:" + builtInMiaID
	builtInJimRef      = "agent_memory:agent:" + builtInJimID
	builtInImportRoute = "/api/v1/packages/import"
)

var (
	builtInFirst    = exportMemoryFact{"built-in-first", "Cedarwatch: the first lantern is on the wall.\n"}
	builtInSecond   = exportMemoryFact{"built-in-second", "Cedarwatch: the second lantern is by the door.\n"}
	builtInExisting = exportMemoryFact{"locally-written", "Cedarwatch: this note was already here.\n"}
)

// FR-16/19: real shipped identity/config drives the fixture, independent of
// the new package-eligibility predicate. Persist the same records the running
// config lists; this HTTP fixture deliberately does not boot a whole gateway.
func builtInSeededRoster(t *testing.T) []config.AgentConfig {
	t.Helper()
	cfg := config.DefaultConfig()
	coreagent.SeedConfig(cfg)
	require.NotEmpty(t, cfg.Agents.List, "fresh-install core seeder must furnish fixtures")
	return cfg.Agents.List
}

func builtInRoom(s exportMemoryServer, id string) memrooms.Room {
	return memrooms.ResolveAgentPrivateRoom(filepath.Join(s.api.homePath, "agents", id))
}

func builtInSeedAgent(t *testing.T, s exportMemoryServer, id string, notes ...exportMemoryFact) {
	t.Helper()
	for _, a := range builtInSeededRoster(t) {
		if a.ID == id {
			seedListedAgent(t, s.api, a)
			for _, note := range notes {
				seedExportMemoryNote(t, builtInRoom(s, id), id, note)
			}
			return
		}
	}
	t.Fatalf("BLOCKED: shipped fixture agent %q not seeded — required by #1094 FR-16", id)
}

func builtInRoomBytes(t *testing.T, room memrooms.Room) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(room.MemoriesDir)
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			b, err := os.ReadFile(filepath.Join(room.MemoriesDir, entry.Name()))
			require.NoError(t, err)
			out[entry.Name()] = string(b)
		}
	}
	return out
}

func builtInRequireNotes(t *testing.T, room memrooms.Room, notes ...exportMemoryFact) {
	t.Helper()
	want := map[string]string{}
	for _, note := range notes {
		want[note.id+".md"] = note.body
	}
	got := map[string]string{}
	for name, raw := range builtInRoomBytes(t, room) {
		note, issues, err := memrooms.ParseMemoryFileQuiet([]byte(raw))
		require.NoError(t, err, "read persisted note %q", name)
		require.Empty(t, issues, "persisted note %q must be valid", name)
		got[name] = note.Body
	}
	require.Equal(t, want, got, "exact note names and bodies in %s", room.MemoriesDir)
}

// Fixtures for import-only rows do not call the writer under test. They use
// the format supplied by FR-17, canonical owned-file paths and honest hashes.
func builtInMemoryElement(id, name string, notes ...exportMemoryFact) b8BundleElement {
	owner := "agent:" + id
	el := b8BundleElement{Element: omnpkg.ManifestElement{
		Type: "agent_memory", Schema: 1, Ref: "agent_memory:" + owner,
		SourceID: owner, Owner: owner, Name: name,
	}, Files: map[string][]byte{}}
	for _, note := range notes {
		el.Files[exportMemoryArchiveNote("agent", id, note)] = []byte("---\nid: " + note.id + "\ntitle: Backup fixture\ntype: fact\ntags: []\nconfidence: 0\nstatus: active\nsupersedes: \"\"\nauthor: original-author\nborn_in: \"\"\n---\n\n" + note.body)
	}
	return el
}

func builtInOwnAgentElement(t *testing.T, id, name string) b8BundleElement {
	t.Helper()
	return b8BundleElement{Element: omnpkg.ManifestElement{
		Type: "agent", Schema: 1, SourceID: id, Ref: "agent:" + id, Name: name,
	}, Files: map[string][]byte{
		agentRecordPath(id): b8JSON(t, mainRecord(id, name, "Backup fixture")),
		agentSoulPath(id):   []byte("Answer in rhyme.\n"),
	}}
}

func builtInBundle(t *testing.T, version int, inputs ...b8BundleElement) []byte {
	t.Helper()
	m := omnpkg.Manifest{
		Format: omnpkg.FormatName, FormatVersion: version, Scope: "everything",
		SourceBuild: "v0.1.1-test", CreatedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC),
		Files: map[string]omnpkg.FileInfo{}, Counts: map[string]int{},
	}
	parts := []tarPart{{name: omnpkg.ManifestEntry}}
	for _, input := range inputs {
		el := input.Element
		if el.Ref == "" {
			el.Ref = el.Type + ":" + el.SourceID
		}
		if el.Schema == 0 {
			el.Schema = 1
		}
		for name := range input.Files {
			el.Files = append(el.Files, name)
		}
		sort.Strings(el.Files)
		for _, name := range el.Files {
			body := input.Files[name]
			require.NotContains(t, m.Files, name, "fixture's archive entries must be distinct")
			el.Bytes += int64(len(body))
			m.Files[name] = omnpkg.FileInfo{SHA256: sha256hex(body), Size: int64(len(body))}
			parts = append(parts, tarPart{name: name, body: body})
		}
		m.Counts[el.Type]++
		m.Elements = append(m.Elements, el)
	}
	parts[0].body = b8JSON(t, m)
	return zstdTar(t, parts)
}

func builtInInspectDownload(t *testing.T, archive []byte) (omnpkg.Manifest, map[string][]byte) {
	t.Helper()
	doc, files := decodePackageBytes(t, archive)
	var m omnpkg.Manifest
	require.NoError(t, json.Unmarshal(b8JSON(t, doc), &m), "read the real download's manifest without reusing its validator")
	return m, files
}

func builtInPostUpload(t *testing.T, s exportMemoryServer, archive []byte) packageHTTP {
	t.Helper()
	return s.call(t, http.MethodPost, builtInImportRoute, "application/octet-stream", archive)
}

func builtInUpload(t *testing.T, s exportMemoryServer, archive []byte) gen.PackageImportPreview {
	t.Helper()
	got := builtInPostUpload(t, s, archive)
	require.Equal(t, http.StatusCreated, got.Code, "stage these exact backup bytes; body=%s", got.Body)
	var p gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &p))
	require.NotEmpty(t, p.StagingId)
	if p.Mode != nil {
		require.Equal(t, "new", string(*p.Mode), "upload previews Add as new")
	}
	return p
}

func builtInReplan(t *testing.T, s exportMemoryServer, id, mode string) gen.PackageImportPreview {
	t.Helper()
	got := s.call(t, http.MethodPost, builtInImportRoute+"/"+id+"/preview", "application/json",
		b8JSON(t, gen.PackageImportPlanRequest{Mode: gen.PackageImportPlanRequestMode(mode)}))
	p := b8Preview(t, got)
	require.Equal(t, id, p.StagingId)
	require.NotNil(t, p.Mode)
	require.Equal(t, mode, string(*p.Mode))
	require.NotNil(t, p.PlanDigest, "the apply must use the exact preview's digest")
	require.NotEmpty(t, *p.PlanDigest)
	return p
}

func builtInPostApply(t *testing.T, s exportMemoryServer, p gen.PackageImportPreview, mode string, workspaceID *string) packageHTTP {
	t.Helper()
	r := gen.PackageImportApplyRequest{Mode: gen.PackageImportApplyRequestMode(mode), WorkspaceId: workspaceID, PlanDigest: p.PlanDigest}
	return s.call(t, http.MethodPost, builtInImportRoute+"/"+p.StagingId+"/apply", "application/json", b8JSON(t, r))
}

func builtInApply(t *testing.T, s exportMemoryServer, p gen.PackageImportPreview, mode string, workspaceID *string) gen.PackageImportResult {
	t.Helper()
	got := builtInPostApply(t, s, p, mode, workspaceID)
	require.Equal(t, http.StatusOK, got.Code, "apply the staged backup in %s; body=%s", mode, got.Body)
	var r gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &r))
	require.Equal(t, mode, string(r.Mode))
	return r
}

func builtInUndo(t *testing.T, s exportMemoryServer, id string) gen.PackageImportUndoResult {
	t.Helper()
	got := s.call(t, http.MethodPost, builtInImportRoute+"/"+id+"/undo", "application/json", nil)
	require.Equal(t, http.StatusOK, got.Code, "undo exactly this import; body=%s", got.Body)
	var r gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(got.Body, &r))
	require.Equal(t, id, r.StagingId)
	return r
}

func builtInState(t *testing.T, s exportMemoryServer, id string) gen.PackageImportState {
	t.Helper()
	got := s.call(t, http.MethodGet, builtInImportRoute+"/"+id, "", nil)
	require.Equal(t, http.StatusOK, got.Code, "read the actual staging state; body=%s", got.Body)
	var r gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &r))
	return r
}

func builtInPreviewLines(p gen.PackageImportPreview) []string {
	var lines []string
	for _, w := range p.Warnings {
		lines = append(lines, exportMemoryLeftOutText(w.Message, w.Items))
	}
	if p.Disclosures != nil {
		for _, d := range *p.Disclosures {
			lines = append(lines, exportMemoryLeftOutText(d.Message, d.Items))
		}
	}
	return append(lines, builtInDetailLines(p.Items)...)
}

func builtInResultLines(r gen.PackageImportResult) []string {
	var lines []string
	for _, w := range r.Warnings {
		lines = append(lines, exportMemoryLeftOutText(w.Message, w.Items))
	}
	return append(lines, builtInDetailLines(r.Items)...)
}

func builtInDetailLines(items *[]gen.PackageItemRow) []string {
	var lines []string
	if items != nil {
		for _, row := range *items {
			if row.Details != nil {
				for _, detail := range *row.Details {
					lines = append(lines, row.Name+": "+detail)
				}
			}
		}
	}
	return lines
}

func builtInRequireLine(t *testing.T, lines []string, expectation string, patterns ...*regexp.Regexp) {
	t.Helper()
	for _, line := range lines {
		matches := true
		for _, pattern := range patterns {
			matches = matches && pattern.MatchString(line)
		}
		if matches {
			return
		}
	}
	t.Fatalf("%s; no single user-facing line matched %v in %q", expectation, patterns, lines)
}
