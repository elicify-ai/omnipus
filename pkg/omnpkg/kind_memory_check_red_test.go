package omnpkg_test

// Oracle: /workspace/logs/1094/spec-b5-memory.md B5-04, D5-1, B5-10,
// B5-11, B5-19, B5-25; /workspace/logs/1094/spec-large-files-jobs.md
// DLJ-3/DLJ-8/Caps; /workspace/logs/1094/spec-base.md 2.4/BASE-02;
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// rulings 98 and 101. Expectations were recorded before reading kind_memory.go
// in /workspace/logs/1094/b5-tests-fix/authorMem-check-plan.md.
// All Check calls use the real registered kind. Only Host services and payload
// input are test doubles; parsing, validation, rooted reads and capture are real.
// No parallel tests: the filesystem hook and the logger are process-wide edges.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const b5CheckOracle = "/workspace/logs/1094/spec-b5-memory.md"

func b5CheckKind(t *testing.T) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf("agent_memory")
	if !ok {
		t.Fatal("BLOCKED: registered memory kind not implemented — required by B5-10/B5-11")
	}
	return k
}

// Literal note input follows M1/B5-04, not the production serializer.
func b5CheckNote(id string) string {
	return "---\nid: " + id + "\ntitle: Saved fact\ntype: fact\ntags: []\nconfidence: 0.5\nstatus: active\nauthor: w1\nborn_in: source-session\n---\nSaved note body.\n"
}

type b5CheckInput struct {
	el omnpkg.ManifestElement
	m  *omnpkg.Manifest
	p  memPayload
}

func b5CheckElement(typ, id string) omnpkg.ManifestElement {
	return omnpkg.ManifestElement{Type: typ, Schema: 1, SourceID: id, Ref: typ + ":" + id, Name: id, Files: []string{}}
}

func b5CheckFixture(ownerType string, files map[string]string) b5CheckInput {
	id := "w1"
	if ownerType == "workspace" {
		id = "ws9"
	}
	owner := ownerType + ":" + id
	el := omnpkg.ManifestElement{Type: "agent_memory", Schema: 1, SourceID: owner,
		Owner: owner, Ref: "agent_memory:" + owner, Name: "Memory", Files: []string{}}
	p := memPayload{}
	fileInfo := map[string]omnpkg.FileInfo{}
	for rel, body := range files {
		name := "omnipus/memory/" + ownerType + "/" + id + "/" + rel
		p[name] = []byte(body)
		el.Files = append(el.Files, name)
		el.Bytes += int64(len(body))
		fileInfo[name] = omnpkg.FileInfo{SHA256: sha256hex([]byte(body)), Size: int64(len(body))}
	}
	sort.Strings(el.Files)
	return b5CheckInput{el: el, p: p, m: &omnpkg.Manifest{
		Format: "omnpkg", FormatVersion: 3, Scope: "agents",
		Elements: []omnpkg.ManifestElement{b5CheckElement(ownerType, id), el},
		Counts:   map[string]int{ownerType: 1, "agent_memory": 1}, Files: fileInfo,
	}}
}

func b5CheckRefusal(t *testing.T, err error, code string, details map[string]string) *omnpkg.PackageError {
	t.Helper()
	if omnpkg.CodeOf(err) == "not_built" {
		t.Fatalf("BLOCKED: memory validation not implemented — required by B5-10/B5-11/B5-25: %v", err)
	}
	require.Error(t, err, "oracle requires %s, got success", code)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "oracle requires a typed package refusal, got %v", err)
	assert.Equal(t, code, pe.Code, "exact oracle error code; refusal: %v", err)
	for key, want := range details {
		assert.Equal(t, want, pe.Detail[key], "oracle details.%s; all details: %v", key, pe.Detail)
	}
	return pe
}

func b5CheckInvalid(t *testing.T, f b5CheckInput, file string) {
	t.Helper()
	b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "invalid_element", map[string]string{
		"element_type": "agent_memory", "element": f.el.Ref, "file": file,
	})
}

// Oracle: B5-10/B5-11, D5-1. Positive controls for every allowed owner/part.
func TestB5MemoryCheck_AcceptsSchemaOneAndEachAllowedLayout(t *testing.T) {
	for _, tc := range []struct{ name, owner, rel, raw string }{
		{"agent_note", "agent", "memories/n1.md", b5CheckNote("n1")},
		{"workspace_note", "workspace", "memories/n1.md", b5CheckNote("n1")},
		{"agent_retrospective", "agent", "retros/2024-02-29/s1_retro.md", "Retrospective body.\n"},
		{"workspace_summary", "workspace", "carry-forward/w1.md", "Summary body.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-10/B5-11 D5-1")
			f := b5CheckFixture(tc.owner, map[string]string{tc.rel: tc.raw})
			if tc.owner == "workspace" {
				f.m.Elements = append(f.m.Elements, b5CheckElement("agent", "w1"))
				f.m.Counts["agent"] = 1
			}
			require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "schema 1 and this D5-1 part are permitted")
		})
	}
}

// Oracle: B5-10, B5-S-11. No invented schema-0 rule or schema-error details.
func TestB5MemoryCheck_RejectsSchemaTwo(t *testing.T) {
	t.Log("Oracle:", b5CheckOracle, "B5-10 B5-S-11")
	f := b5CheckFixture("agent", map[string]string{"memories/n1.md": b5CheckNote("n1")})
	f.el.Schema = 2 // first schema newer than the specified maximum of 1
	f.m.Elements[1] = f.el
	b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "element_schema_too_new", nil)
}

// Oracle: B5-10, DB5-2 #2. Both owners exist; only the identity binding is wrong.
func TestB5MemoryCheck_SourceIDMustEqualOwner(t *testing.T) {
	t.Log("Oracle:", b5CheckOracle, "B5-10 DB5-2 #2")
	f := b5CheckFixture("agent", map[string]string{"memories/n1.md": b5CheckNote("n1")})
	f.m.Elements = append(f.m.Elements, b5CheckElement("agent", "w2"))
	f.el.Owner = "agent:w2"
	f.m.Elements[1] = f.el
	pe := b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "manifest_mismatch", map[string]string{"reason": "owner_mismatch"})
	// B5-10 requires the field but, unlike B5-11, does not fix its encoding.
	assert.Contains(t, pe.Detail, "element", "B5-10 requires details.element; exact representation is OPEN")
}

// Oracle: B5-10. This is direct kind Check, not BASE-02's dangling_owner layer.
func TestB5MemoryCheck_OwnerMustBeAnElementOfTheBundle(t *testing.T) {
	for _, ownerType := range []string{"agent", "workspace"} {
		t.Run(ownerType, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-10")
			f := b5CheckFixture(ownerType, map[string]string{"memories/n1.md": b5CheckNote("n1")})
			f.m.Elements = []omnpkg.ManifestElement{f.el}
			pe := b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "manifest_mismatch", map[string]string{"reason": "owner_mismatch"})
			assert.Contains(t, pe.Detail, "element", "B5-10 requires details.element")
		})
	}
}

// Oracle: B5-10. Existing skill owner, matching source_id; only owner type is wrong.
func TestB5MemoryCheck_OwnerMustBeAgentOrWorkspace(t *testing.T) {
	t.Log("Oracle:", b5CheckOracle, "B5-10")
	f := b5CheckFixture("agent", map[string]string{"memories/n1.md": b5CheckNote("n1")})
	f.el.SourceID, f.el.Owner, f.el.Ref = "skill:w1", "skill:w1", "agent_memory:skill:w1"
	f.m.Elements = []omnpkg.ManifestElement{b5CheckElement("skill", "w1"), f.el}
	pe := b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "manifest_mismatch", map[string]string{"reason": "owner_mismatch"})
	assert.Contains(t, pe.Detail, "element", "B5-10 requires details.element")
}

// Oracle: B5-10's at-most-one rule and BASE-02's duplicate_ref code.
func TestB5MemoryCheck_RejectsTwoMemoryElementsForOneOwner(t *testing.T) {
	for _, ownerType := range []string{"agent", "workspace"} {
		t.Run(ownerType, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-10; /workspace/logs/1094/spec-base.md BASE-02")
			f := b5CheckFixture(ownerType, map[string]string{"memories/n1.md": b5CheckNote("n1")})
			// Use distinct file lists so duplicate ownership of a file is not the defect.
			other := f.el
			other.Files = []string{"omnipus/memory/" + ownerType + "/" + strings.TrimPrefix(f.el.Owner, ownerType+":") + "/memories/n2.md"}
			f.p[other.Files[0]] = []byte(b5CheckNote("n2"))
			other.Bytes = int64(len(f.p[other.Files[0]]))
			f.m.Files[other.Files[0]] = omnpkg.FileInfo{SHA256: sha256hex(f.p[other.Files[0]]), Size: other.Bytes}
			f.m.Counts["agent_memory"] = 2
			f.m.Elements = append(f.m.Elements, other)
			b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "manifest_mismatch", map[string]string{"reason": "duplicate_ref"})
		})
	}
}

// Oracle: B5-10, D5-1. Leaf names/content are otherwise valid.
func TestB5MemoryCheck_FilesMustStayInsideTheirOwnersMemoryLayout(t *testing.T) {
	for _, file := range []string{
		"omnipus/memory/agent/w2/memories/n1.md",
		"omnipus/memory/workspace/w1/memories/n1.md",
		"omnipus/agents/w1/memories/n1.md",
		"omnipus/memory/skill/w1/memories/n1.md",
		"omnipus/memory/agent/w1/memories/nested/n1.md",
		"omnipus/memory/agent/w1/retros/s1_retro.md",
		"omnipus/memory/agent/w1/other/n1.md",
	} {
		t.Run(file, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-10 D5-1")
			f := b5CheckFixture("agent", nil)
			f.el.Files = []string{file}
			f.p[file] = []byte(b5CheckNote("n1"))
			f.el.Bytes = int64(len(f.p[file]))
			f.m.Files[file] = omnpkg.FileInfo{SHA256: sha256hex(f.p[file]), Size: f.el.Bytes}
			f.m.Elements[1] = f.el
			b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "unsafe_path", map[string]string{
				"file": file, "reason": "outside the memory layout",
			})
		})
	}
}

// Oracle: B5-10, D5-1. The retrospective name/date are valid, only owner type is wrong.
func TestB5MemoryCheck_RetrospectivesAreOnlyForAgents(t *testing.T) {
	t.Log("Oracle:", b5CheckOracle, "B5-10 D5-1")
	f := b5CheckFixture("workspace", map[string]string{"retros/2024-02-29/s1_retro.md": "Retrospective.\n"})
	b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "unsafe_path", map[string]string{
		"file": f.el.Files[0], "reason": "outside the memory layout",
	})
}

// Oracle: B5-10, D5-1. The summary agent is present, only owner type is wrong.
func TestB5MemoryCheck_SummariesAreOnlyForWorkspaces(t *testing.T) {
	t.Log("Oracle:", b5CheckOracle, "B5-10 D5-1")
	f := b5CheckFixture("agent", map[string]string{"carry-forward/w1.md": "Summary.\n"})
	b5CheckRefusal(t, b5CheckKind(t).Check(f.el, f.m, f.p), "unsafe_path", map[string]string{
		"file": f.el.Files[0], "reason": "outside the memory layout",
	})
}

// Oracle: B5-04/B5-11, DB5-1 #6. Grammar and 1/128-character ID boundaries.
func TestB5MemoryCheck_NoteNamesFollowTheSpecifiedPattern(t *testing.T) {
	rows := make([]struct {
		name, filename, id string
		valid              bool
	}, 0, 12)
	rows = append(rows, []struct {
		name, filename, id string
		valid              bool
	}{
		{"empty_id", ".md", "", false},
		{"one_character", "a.md", "a", true},
		{"two_characters", "a0.md", "a0", true},
		{"digit_first_and_allowed_punctuation", "0a_B-9.md", "0a_B-9", true},
		{"invalid_first_character", "-n1.md", "-n1", false},
		{"space", "n 1.md", "n 1", false},
		{"dot_in_id", "n.1.md", "n.1", false},
		{"non_ascii", "nñ.md", "nñ", false},
		{"wrong_suffix", "n1.txt", "n1", false},
	}...)
	for _, n := range []int{127, 128, 129} { // max-1, max, max+1 from B5-04
		id := strings.Repeat("a", n)
		rows = append(rows, struct {
			name, filename, id string
			valid              bool
		}{fmt.Sprintf("id_length_%d", n), id + ".md", id, n <= 128})
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-04/B5-11 DB5-1 #6")
			f := b5CheckFixture("agent", map[string]string{"memories/" + tc.filename: b5CheckNote(tc.id)})
			if tc.valid {
				require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "the specified note-name class must be accepted")
			} else {
				b5CheckInvalid(t, f, f.el.Files[0])
			}
		})
	}
}

// Oracle: B5-04/B5-11, DB5-1 #8: stem length 1..200 before _retro.md.
func TestB5MemoryCheck_RetrospectiveNamesFollowTheSpecifiedPattern(t *testing.T) {
	rows := make([]struct {
		name, filename string
		valid          bool
	}, 0, 10)
	rows = append(rows, []struct {
		name, filename string
		valid          bool
	}{
		{"empty_stem", "_retro.md", false},
		{"one_character", "a_retro.md", true},
		{"two_characters", "a0_retro.md", true},
		{"allowed_punctuation", "0a.B_-9_retro.md", true},
		{"invalid_first_character", "-a_retro.md", false},
		{"space", "a b_retro.md", false},
		{"wrong_suffix", "a.md", false},
	}...)
	for _, n := range []int{199, 200, 201} { // max-1, max, max+1 from B5-04
		rows = append(rows, struct {
			name, filename string
			valid          bool
		}{fmt.Sprintf("stem_length_%d", n), strings.Repeat("a", n) + "_retro.md", n <= 200})
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-04/B5-11 DB5-1 #8")
			f := b5CheckFixture("agent", map[string]string{"retros/2024-02-29/" + tc.filename: "Retrospective.\n"})
			if tc.valid {
				require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "the specified retrospective-name class must be accepted")
			} else {
				b5CheckInvalid(t, f, f.el.Files[0])
			}
		})
	}
}

// Oracle: B5-04/B5-11, DB5-1 #7: a retrospective folder is a calendar date.
func TestB5MemoryCheck_RetrospectiveFoldersMustBeCalendarDates(t *testing.T) {
	for _, tc := range []struct {
		date  string
		valid bool
	}{
		{"2024-02-29", true}, {"2025-02-28", true},
		{"2025-02-29", false}, {"2026-13-01", false}, {"latest", false},
	} {
		t.Run(tc.date, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-04/B5-11 DB5-1 #7")
			f := b5CheckFixture("agent", map[string]string{"retros/" + tc.date + "/s1_retro.md": "Retrospective.\n"})
			if tc.valid {
				require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "real calendar date")
			} else {
				b5CheckInvalid(t, f, f.el.Files[0])
			}
		})
	}
}

// Oracle: B5-11, B5-04, DB5-2 #7: the note must parse and id must equal basename.
func TestB5MemoryCheck_NotesMustParseAndMatchTheirFileID(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"no_frontmatter", "Saved note without front matter.\n"},
		{"missing_closing_fence", "---\nid: n1\nSaved body.\n"},
		{"missing_id", "---\ntitle: Saved fact\n---\nBody.\n"},
		{"empty_id", b5CheckNote("\"\"")},
		{"different_id", b5CheckNote("n2")},
		{"slash_in_id", b5CheckNote("../n1")},
		{"dotdot_id", b5CheckNote("..")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-04/B5-11 DB5-2 #7")
			f := b5CheckFixture("agent", map[string]string{"memories/n1.md": tc.raw})
			b5CheckInvalid(t, f, "omnipus/memory/agent/w1/memories/n1.md")
		})
	}
}

// Oracle: B5-11. An element with the same id but the wrong type is not an agent.
func TestB5MemoryCheck_SummaryMustNameAnAgentElementInTheBundle(t *testing.T) {
	for _, tc := range []struct {
		name, elementType string
		valid             bool
	}{
		{"travelling_agent", "agent", true},
		{"agent_absent", "", false},
		{"workspace_with_same_id_is_not_an_agent", "workspace", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-11")
			f := b5CheckFixture("workspace", map[string]string{"carry-forward/w1.md": "Summary.\n"})
			if tc.elementType != "" {
				f.m.Elements = append(f.m.Elements, b5CheckElement(tc.elementType, "w1"))
			}
			if tc.valid {
				require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "the summary's agent travels")
			} else {
				b5CheckInvalid(t, f, "omnipus/memory/workspace/ws9/carry-forward/w1.md")
			}
		})
	}
}

// Oracle: B5-11, B5-S-11 and DB5-2 #7 explicitly require invalid_element for CON.md.
func TestB5MemoryCheck_RejectsReservedSafePackageNames(t *testing.T) {
	for _, tc := range []struct{ owner, rel, raw string }{
		{"agent", "memories/CON.md", b5CheckNote("CON")},
		{"workspace", "carry-forward/CON.md", "Summary.\n"},
	} {
		t.Run(tc.owner, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-11 B5-S-11 DB5-2 #7; D5-1 SafePackagePath")
			f := b5CheckFixture(tc.owner, map[string]string{tc.rel: tc.raw})
			f.m.Elements = append(f.m.Elements, b5CheckElement("agent", "CON"))
			b5CheckInvalid(t, f, f.el.Files[0])
		})
	}
}

// Oracle: B5-11/B5-19, DB5-2 #9, CA 101: bad confidence stays accepted,
// but Check must use the non-logging parser, including on an invalid note.
func TestB5MemoryCheck_ParserNeverLogsOnAcceptedOrRejectedNotes(t *testing.T) {
	const canary = "B5_CHECK_PRIVATE_CONFIDENCE_CANARY"
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{"bad_confidence_is_valid", strings.Replace(b5CheckNote("n1"), "confidence: 0.5", "confidence: "+canary, 1), true},
		{"bad_confidence_and_missing_id", "---\nconfidence: " + canary + "\ntitle: Private title\n---\nPrivate body.\n", false},
		{"missing_frontmatter_fence", "confidence: " + canary + "\nPrivate body.\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-11/B5-19 DB5-2 #9; CA 101")
			logPath := filepath.Join(t.TempDir(), "parser.jsonl")
			oldLevel := logger.GetLevel()
			logger.SetLevel(logger.DEBUG)
			t.Cleanup(func() { logger.SetLevel(oldLevel) })
			require.NoError(t, logger.EnableFileLogging(logPath))
			t.Cleanup(logger.DisableFileLogging)
			// Planted-leak positive control: neither the sink nor a scrubber hides it.
			logger.WarnCF("memrooms", "B5 planted recorder control", map[string]any{"value": canary})
			before, err := os.ReadFile(logPath)
			require.NoError(t, err)
			require.Contains(t, string(before), canary, "the log instrument must see a planted raw-value leak")
			require.Contains(t, string(before), `"component":"memrooms"`, "the parser component is observable")

			f := b5CheckFixture("agent", map[string]string{"memories/n1.md": tc.raw})
			if tc.valid {
				require.NoError(t, b5CheckKind(t).Check(f.el, f.m, f.p), "bad confidence remains accepted under CA 101")
			} else {
				b5CheckInvalid(t, f, f.el.Files[0])
			}
			after, err := os.ReadFile(logPath)
			require.NoError(t, err)
			require.True(t, bytes.HasPrefix(after, before), "the planted control must remain in the recorder")
			delta := after[len(before):]
			assert.NotContains(t, string(delta), canary, "note value must never enter logs during Check")
			decoder := json.NewDecoder(bytes.NewReader(delta))
			parserRecords := []map[string]any{}
			for decoder.More() {
				var record map[string]any
				require.NoError(t, decoder.Decode(&record), "each captured log record must be inspected")
				if record["component"] == "memrooms" {
					parserRecords = append(parserRecords, record)
				}
			}
			assert.Equal(t, []map[string]any{}, parserRecords, "quiet parsing emits no records, not even value-free warnings")
		})
	}
}

// Independent tar fixture: the real reader, not Check, owns the per-file cap.
func b5CheckCapArchive(t *testing.T, size int) ([]byte, omnpkg.ManifestElement, memPayload) {
	t.Helper()
	entries, doc := b2ArchiveParts(t, 1, 3)
	els, ok := doc["elements"].([]map[string]any)
	require.True(t, ok, "test fixture element shape")
	els[0]["ref"], els[0]["requires"] = "agent:b2-agent-00", []any{}
	file := "omnipus/memory/agent/b2-agent-00/retros/2024-02-29/s1_retro.md"
	body := bytes.Repeat([]byte("r"), size)
	el := omnpkg.ManifestElement{Type: "agent_memory", Schema: 1, SourceID: "agent:b2-agent-00", Owner: "agent:b2-agent-00",
		Ref: "agent_memory:agent:b2-agent-00", Name: "Memory", Files: []string{file}, Bytes: int64(size)}
	els = append(els, map[string]any{"type": "agent_memory", "schema": 1, "source_id": el.SourceID,
		"owner": el.Owner, "ref": el.Ref, "name": "Memory", "files": []string{file}, "bytes": size, "requires": []any{}})
	doc["elements"], doc["counts"] = els, map[string]int{"agent": 1, "agent_memory": 1}
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok, "test fixture file metadata shape")
	files[file] = map[string]any{"sha256": sha256hex(body), "size": size}
	entries = append(entries, tarEntry{Name: file, Body: body})
	return b2RenderArchive(t, entries, doc), el, memPayload{file: body}
}

// Oracle: B5-11, DLJ-8/Caps and base 2.4. Memory cap is 1 MiB, not inferred from code.
func TestB5MemoryCheck_ReaderEnforcesTheMemoryFileCap(t *testing.T) {
	const capBytes = 1 << 20 // spec-large-files-jobs.md Caps: memory 1 MiB
	for _, size := range []int{0, 1, 2, capBytes - 1, capBytes, capBytes + 1} {
		t.Run(fmt.Sprintf("bytes_%d", size), func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-11; /workspace/logs/1094/spec-large-files-jobs.md DLJ-8/Caps; /workspace/logs/1094/spec-base.md 2.4")
			raw, el, payload := b5CheckCapArchive(t, size)
			report, err := omnpkg.ExtractPackage(context.Background(), bytes.NewReader(raw), omnpkg.ExtractOptions{})
			if size > capBytes {
				b5CheckRefusal(t, err, "package_too_large", map[string]string{
					"limit": "file", "type": "agent_memory", "limit_bytes": strconv.Itoa(capBytes),
				})
			} else {
				require.NoError(t, err, "memory file at or below its cap must pass the reader")
				require.NotNil(t, report, "successful reader result")
				require.NoError(t, b5CheckKind(t).Check(el, report.Manifest, payload), "a permitted retrospective has no front-matter requirement")
			}
		})
	}
}

// Change a real file at the existing rooted-read edge, after Lstat and before
// open on each attempt. This deterministically makes the copy attempt unstable;
// it does not replace ReadStableIn or rely on racing a background writer.
// The seam covers instability between inspection/open, not a mid-consume torn read.
func b5CheckChangingCapture(t *testing.T, ownerType, rel string, changes int, sameSize bool) (omnpkg.KindCapture, int, string, error) {
	t.Helper()
	h, owner, room := b5RowsHost(t, ownerType, "w1")
	if ownerType == "workspace" {
		// B5-26: a summary is a candidate only when its agent travels too.
		b5RowsAgent(t, h, "w1", "Writer", "")
		h.RunCtx.Selection.AgentIDs = []string{"w1"}
		h.RunCtx.Selection.Items = append(h.RunCtx.Selection.Items, omnpkg.ResolvedItem{
			Ref: omnpkg.ElementRef{Type: "agent", ID: "w1"}, Root: true,
		})
	}
	before, after := "Version A.\n", "Version B changed.\n"
	if strings.HasPrefix(rel, "memories/") {
		before, after = b5CheckNote("n1"), b5CheckNote("n1")+"New line.\n"
	}
	if sameSize {
		after = strings.Replace(before, "A", "B", 1)
	}
	b5RowsPut(t, room, rel, before)
	file := filepath.Join(room, filepath.FromSlash(rel))
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) // fixed, not wall-clock timing
	require.NoError(t, os.Chtimes(file, t0, t0))
	calls := 0
	t.Cleanup(omnpkg.SetBeforeLeafOpenForTest(func(name string) {
		if name != rel {
			return
		}
		calls++
		if calls <= changes {
			require.NoError(t, os.WriteFile(file, []byte(after), 0o600))
			// Distinct fixed times make a same-size edit observable on every attempt.
			mtime := t0.Add(time.Duration(calls) * time.Minute)
			require.NoError(t, os.Chtimes(file, mtime, mtime))
		}
	}))
	ref := omnpkg.ElementRef{Type: "agent_memory", ID: owner.Type + ":" + owner.ID}
	got, err := b5CheckKind(t).Collect(context.Background(), h, []omnpkg.ElementRef{ref})
	return got, calls, after, err
}

// Oracle: B5-25/B5-G04/DB5-1 #18: one change retries once and captures new bytes.
func TestB5MemoryCapture_OneChangeRetriesAndCopiesTheStableVersion(t *testing.T) {
	for _, tc := range []struct{ name, owner, rel string }{
		{"note", "agent", "memories/n1.md"},
		{"retrospective", "agent", "retros/2024-02-29/s1_retro.md"},
		{"summary", "workspace", "carry-forward/w1.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-25 B5-G04 DB5-1 #18")
			got, attempts, want, err := b5CheckChangingCapture(t, tc.owner, tc.rel, 1, false)
			require.NoError(t, err, "one unstable attempt must be retried, not refused or omitted")
			assert.Equal(t, 2, attempts, "one initial attempt and one retry, not an unbounded loop")
			require.Len(t, got.Elements, 1, "a once-changing file still travels")
			require.Len(t, got.Elements[0].Files, 1, "the stable version must be captured")
			file := got.Elements[0].Files[0]
			assert.Equal(t, "omnipus/memory/"+tc.owner+"/w1/"+tc.rel, file.Path, "D5-1 source path")
			r, openErr := file.Open()
			require.NoError(t, openErr)
			body, readErr := io.ReadAll(r)
			closeErr := r.Close()
			require.NoError(t, readErr)
			require.NoError(t, closeErr)
			assert.Equal(t, []byte(want), body, "capture must contain the stable retry's bytes")
			assert.Empty(t, got.LeftOut, "B5-25: a successful retry is not a rejected file")
		})
	}
}

// Oracle: B5-25/B5-G04/DB5-1 #18: a second change refuses the whole capture by name.
func TestB5MemoryCapture_SecondChangeRefusesExportAndNamesTheFile(t *testing.T) {
	for _, tc := range []struct {
		name, owner, rel string
		sameSize         bool
	}{
		{"note", "agent", "memories/n1.md", false},
		{"retrospective", "agent", "retros/2024-02-29/s1_retro.md", false},
		{"summary", "workspace", "carry-forward/w1.md", false},
		{"timestamp_only", "agent", "retros/2024-02-29/s1_retro.md", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("Oracle:", b5CheckOracle, "B5-25 B5-G04 DB5-1 #18")
			_, attempts, _, err := b5CheckChangingCapture(t, tc.owner, tc.rel, 2, tc.sameSize)
			b5CheckRefusal(t, err, "memory_not_exportable", map[string]string{
				"owner": tc.owner + ":w1", "file": tc.rel, "reason": "changed_while_reading",
			})
			assert.Equal(t, 2, attempts, "exactly one retry; a second instability must refuse, never silently omit")
		})
	}
}

// Oracle: B5-04/M1 and DLJ-8/Caps. Size is literal input, not a production cap.
func b5CheckSizedMemory(t *testing.T, rel string, size int) string {
	t.Helper()
	base := "Retrospective body.\n"
	if strings.HasPrefix(rel, "memories/") {
		base = b5CheckNote("n1")
	}
	require.GreaterOrEqual(t, size, len(base), "sized fixture must retain the complete valid body prefix")
	padding := size - len(base)
	line := "Padding body.\n"
	return base + strings.Repeat(line, padding/len(line)) + strings.Repeat("x", padding%len(line))
}

// Row A oracle: B5-11; spec-large-files-jobs.md DLJ-8/Caps, memory 1 MiB.
// Direct Check must enforce the cap even when no upload reader has run.
func TestB5MemoryCheck_DirectPayloadEnforcesTheMemoryFileCap(t *testing.T) {
	const capBytes = 1 << 20 // DLJ-8 Caps table: memory 1 MiB = 1048576 bytes.
	for _, part := range []struct{ name, rel string }{
		{"note", "memories/n1.md"},
		{"retrospective", "retros/2024-02-29/s1_retro.md"},
	} {
		for _, size := range []int{capBytes, capBytes + 1} {
			t.Run(fmt.Sprintf("%s/bytes_%d", part.name, size), func(t *testing.T) {
				t.Log("Oracle:", b5CheckOracle, "B5-11; /workspace/logs/1094/spec-large-files-jobs.md DLJ-8/Caps; lead Row A")
				f := b5CheckFixture("agent", map[string]string{part.rel: b5CheckSizedMemory(t, part.rel, size)})
				require.Len(t, f.el.Files, 1, "one memory file must reach Check directly")
				file := f.el.Files[0]
				require.Len(t, f.p[file], size, "input payload must actually reach the specified byte boundary")
				err := b5CheckKind(t).Check(f.el, f.m, f.p)
				if size == capBytes {
					require.NoError(t, err, "direct Check must accept a valid memory file at the inclusive 1 MiB cap")
				} else {
					b5CheckRefusal(t, err, "invalid_element", map[string]string{
						"element_type": "agent_memory", "file": file,
					})
				}
			})
		}
	}
}

// Row B oracle: DLJ-8/Caps, B5-11 and B5-25; B5-05 left-out row shape.
// Listing-time and read-time oversize files must not discard a valid sibling.
func TestB5MemoryCapture_OversizeFilesAreLeftOutAndSmallFilesTravel(t *testing.T) {
	const capBytes = 1 << 20 // DLJ-8 Caps table: memory 1 MiB = 1048576 bytes.
	for _, part := range []struct{ name, rel string }{
		{"note", "memories/n1.md"},
		{"retrospective", "retros/2024-02-29/s1_retro.md"},
	} {
		for _, tc := range []struct {
			name        string
			size        int
			grow        bool
			wantLeftOut bool
		}{
			{"at_cap", capBytes, false, false},
			{"over_cap", capBytes + 1, false, true},
			{"grows_after_listing", capBytes, true, true},
		} {
			t.Run(part.name+"/"+tc.name, func(t *testing.T) {
				t.Log("Oracle:", b5CheckOracle, "B5-05/B5-11/B5-25; /workspace/logs/1094/spec-large-files-jobs.md DLJ-8/Caps; lead Row B")
				h, owner, room := b5RowsHost(t, "agent", "w1")
				const smallRel = "memories/kept.md"
				small := b5CheckNote("kept")
				large := b5CheckSizedMemory(t, part.rel, tc.size)
				b5RowsPut(t, room, smallRel, small)
				b5RowsPut(t, room, part.rel, large)
				path := filepath.Join(room, filepath.FromSlash(part.rel))
				before, err := os.Stat(path)
				require.NoError(t, err)
				require.Equal(t, int64(tc.size), before.Size(), "candidate must start at the specified listing size")
				grew := false
				if tc.grow {
					t.Cleanup(omnpkg.SetBeforeLeafOpenForTest(func(rel string) {
						if rel != part.rel || grew {
							return
						}
						require.NoError(t, os.WriteFile(path, []byte(large+"x"), 0o600), "grow the real candidate once before open")
						grew = true
					}))
				}
				got := b5RowsCollect(t, h, owner)
				if tc.grow {
					require.True(t, grew, "growth case must reach the real listing/open seam")
					after, statErr := os.Stat(path)
					require.NoError(t, statErr)
					require.Equal(t, int64(capBytes+1), after.Size(), "growth must actually cross the 1 MiB cap")
				}
				if tc.wantLeftOut {
					b5RowsWantPayload(t, got, owner, []string{smallRel}, map[string]string{smallRel: small})
					b5RowsWantLeftOut(t, got, owner, "too_large", []string{part.rel})
				} else {
					b5RowsWantPayload(t, got, owner, []string{smallRel, part.rel}, map[string]string{smallRel: small, part.rel: large})
					assert.Empty(t, got.LeftOut, "a valid file exactly at the cap is not omitted")
				}
			})
		}
	}
}
