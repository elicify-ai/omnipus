package omnpkg

// Tests for #1094 (docs/internal/specs/export-memory-and-full-backup-spec.md,
// FR-21 and FR-19), with the FR-21 wording of the #1094 ruling on notes with an
// odd header: "If that would change or lose anything in the header, the note is
// written without author and origin and otherwise unchanged. If that isn't
// possible either, the file is refused and names the note." Ordinary headers
// keep every line byte for byte, changing only the author mark. No header line
// is ever lost without a word.
//
// All expectations come from the spec, exercised through the real memory import
// path (Plan -> ImportLoop.RunPhase -> Undo / Result) rather than calling the
// internal header helpers directly.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const memoryHeaderExistingMia1094 = "---\n" +
	"id: existing-mia\n" +
	"title: Existing Mia note — już zapisana\n" +
	"type: fact\n" +
	"tags: []\n" +
	"confidence: 0.7500\n" +
	"status: active\n" +
	"supersedes: \"\"\n" +
	"author: mia\n" +
	"born_in: \"\"\n" +
	"---\n\n" +
	"Pre-existing Mia memory body must stay byte for byte unchanged.\n"

const memoryHeaderExistingJim1094 = "---\n" +
	"id: existing-jim\n" +
	"title: Existing Jim note\n" +
	"type: fact\n" +
	"tags: []\n" +
	"confidence: 0.8000\n" +
	"status: active\n" +
	"supersedes: \"\"\n" +
	"author: jim\n" +
	"born_in: \"\"\n" +
	"---\n\n" +
	"Pre-existing Jim memory body.\n"

const memoryHeaderValidSibling1094 = "---\n" +
	"id: 00-valid\n" +
	"title: Valid sibling note before the refused note\n" +
	"type: fact\n" +
	"tags: []\n" +
	"confidence: 0.9000\n" +
	"status: active\n" +
	"supersedes: \"\"\n" +
	"author: mia\n" +
	"born_in: \"\"\n" +
	"---\n\n" +
	"An ordinary sibling note in the same import.\n"

const memoryHeaderValidJim1094 = "---\n" +
	"id: jim-new\n" +
	"title: Valid note on an earlier memory element\n" +
	"type: fact\n" +
	"tags: []\n" +
	"confidence: 0.9000\n" +
	"status: active\n" +
	"supersedes: \"\"\n" +
	"author: jim\n" +
	"born_in: \"\"\n" +
	"---\n\n" +
	"An ordinary note of another agent's memory.\n"

type memoryHeaderOddCase1094 struct {
	name       string
	badFile    string
	badNote    string
	bodyCanary string
}

var memoryHeaderOddCases1094 = []memoryHeaderOddCase1094{
	{
		name:    "confidence_would_round",
		badFile: "01-confidence.md",
		badNote: "---\n" +
			"id: 01-confidence\n" +
			"title: Confidence precision\n" +
			"type: fact\n" +
			"tags: []\n" +
			"confidence: 0.123456\n" +
			"status: active\n" +
			"supersedes: \"\"\n" +
			" author: x\n" +
			"born_in: \"\"\n" +
			"---\n\n" +
			"CANARY_CONF_1094 body text.\n",
		bodyCanary: "CANARY_CONF_1094",
	},
	{
		name:    "unknown_header_line",
		badFile: "02-unknown-key.md",
		badNote: "---\n" +
			"id: 02-unknown-key\n" +
			"title: Unknown header line\n" +
			"type: fact\n" +
			"tags: []\n" +
			"confidence: 0.9000\n" +
			"status: active\n" +
			"supersedes: \"\"\n" +
			" author: x\n" +
			"born_in: \"\"\n" +
			"mood: calm\n" +
			"---\n\n" +
			"CANARY_UNKNOWN_1094 body text.\n",
		bodyCanary: "CANARY_UNKNOWN_1094",
	},
	{
		name:    "duplicate_field_two_titles",
		badFile: "03-duplicate-title.md",
		badNote: "---\n" +
			"id: 03-duplicate-title\n" +
			"title: First title\n" +
			"title: Second title\n" +
			"type: fact\n" +
			"tags: []\n" +
			"confidence: 0.9000\n" +
			"status: active\n" +
			"supersedes: \"\"\n" +
			" author: x\n" +
			"born_in: \"\"\n" +
			"---\n\n" +
			"CANARY_DUP_1094 body text.\n",
		bodyCanary: "CANARY_DUP_1094",
	},
	{
		name:    "tag_after_blank_line",
		badFile: "04-tag-after-blank.md",
		badNote: "---\n" +
			"id: 04-tag-after-blank\n" +
			"title: Tag after blank line\n" +
			"type: fact\n" +
			"tags:\n" +
			"  - alpha\n" +
			"\n" +
			"  - beta\n" +
			"confidence: 0.9000\n" +
			"status: active\n" +
			"supersedes: \"\"\n" +
			" author: x\n" +
			"born_in: \"\"\n" +
			"---\n\n" +
			"CANARY_TAG_BLANK_1094 body text.\n",
		bodyCanary: "CANARY_TAG_BLANK_1094",
	},
}

// memoryHeaderCoreHost adapts *b5Host so built-in agents (FR-16 to FR-21) are
// recognized by IsCoreAgent while keeping the real Plan, ImportLoop, ReceiptLog
// and memoryKind write/undo/result paths untouched.
type memoryHeaderCoreHost struct {
	*b5Host
	core map[string]bool
}

func (h *memoryHeaderCoreHost) IsCoreAgent(id string) bool { return h.core[id] }

func newMemoryHeaderCoreHost(t *testing.T, ids ...string) (*memoryHeaderCoreHost, map[string]string) {
	t.Helper()
	decisions := make(map[string]Decision, len(ids))
	core := make(map[string]bool, len(ids))
	for _, id := range ids {
		decisions[ElementTypeAgent+":"+id] = Decision{Action: ItemActionMerge, TargetID: id}
		core[id] = true
	}
	// Built-in agents never travel as agent elements in a full backup (FR-16),
	// so Targets carries no agent:<id> mapping and non-empty authors become
	// "imported" (FR-21).
	base := b5ImportHost(t, ItemActionMerge, decisions, b5Targets{}, UndoAutomatic)
	rooms := make(map[string]string, len(ids))
	for _, id := range ids {
		rooms[id] = b5AgentRoom(t, b5AgentHome(base, id))
	}
	return &memoryHeaderCoreHost{b5Host: base, core: core}, rooms
}

// runMemoryHeaderImportPath executes the real memory import path: Plan, then
// ImportLoop.RunPhase (Write + Publish), and automatic Undo if RunPhase fails.
func runMemoryHeaderImportPath(t *testing.T, h Host, els []ManifestElement, payload b5Payload) ([]JournalItem, *ImportLoop, error) {
	t.Helper()
	ctx := context.Background()
	k := memoryKind{}
	kp, err := k.Plan(ctx, h, els, payload, false)
	if err != nil {
		return nil, nil, err
	}
	var saved []JournalItem
	loop := NewImportLoop(h, []ItemKind{k}, payload, kp.Items, func(items []JournalItem) error {
		saved = append([]JournalItem(nil), items...)
		return nil
	})
	if err := loop.RunPhase(ctx, k.Info().WritePhase); err != nil {
		undoErrs := loop.Undo(ctx, func(int) bool { return true })
		require.Empty(t, undoErrs, "automatic undo after a refused memory note must leave no undo error")
		require.Empty(t, loop.UnverifiedAdditions(), "a refused header must leave no unverified temporary")
		return loop.Items(), loop, err
	}
	return loop.Items(), loop, nil
}

func requireExactMemoryFiles(t *testing.T, room string, wantRels []string) {
	t.Helper()
	require.Equal(t, wantRels, b5RoomRel(t, room), "exact regular files in memory room")
	entries, err := os.ReadDir(filepath.Join(room, memoryNotesDir))
	require.NoError(t, err, "read memories directory")
	gotNames := make([]string, 0, len(entries))
	for _, e := range entries {
		gotNames = append(gotNames, e.Name())
	}
	wantNames := make([]string, 0, len(wantRels))
	for _, rel := range wantRels {
		wantNames = append(wantNames, filepath.Base(rel))
	}
	require.Equal(t, wantNames, gotNames, "exact entries in memories/ (no temporary or stray folder)")
}

func assertAcceptedMemoryControl1094(t *testing.T, file, input, want string) {
	t.Helper()
	h, rooms := newMemoryHeaderCoreHost(t, "mia")
	b5WriteFile(t, rooms["mia"], "memories/existing-mia.md", memoryHeaderExistingMia1094)

	el, payload := b5BundleMemoryElement(
		ElementRef{Type: ElementTypeAgent, ID: "mia"},
		map[string]string{"memories/" + file: input},
		nil,
	)

	items, _, err := runMemoryHeaderImportPath(t, h, []ManifestElement{el}, payload)
	require.NoError(t, err, "FR-21 control: %s must be accepted", file)
	require.Len(t, items, 1)
	require.Equal(t, ItemStatePublished, items[0].State)

	row, warns, rerr := memoryKind{}.Result(context.Background(), h, items[0])
	require.NoError(t, rerr)
	require.Empty(t, warns)
	require.Equal(t, 1, row.FileCount)
	require.Equal(t, 1, row.Counts["notes"])

	requireExactMemoryFiles(t, rooms["mia"], []string{
		"memories/" + file,
		"memories/existing-mia.md",
	})

	got, err := os.ReadFile(filepath.Join(rooms["mia"], "memories", file))
	require.NoError(t, err)
	require.Equal(t, sha256.Sum256([]byte(want)), sha256.Sum256(got), "imported note sha256 must match exact spec-derived bytes")
	require.Equal(t, want, string(got), "nothing but the author line may change")

	gotExisting, err := os.ReadFile(filepath.Join(rooms["mia"], "memories", "existing-mia.md"))
	require.NoError(t, err)
	require.Equal(t, memoryHeaderExistingMia1094, string(gotExisting), "pre-existing note must stay byte for byte unchanged")
}

// memoryHeaderWithoutOrigin1094 is note without its author and born_in lines,
// every other byte kept.
func memoryHeaderWithoutOrigin1094(t *testing.T, note string) string {
	t.Helper()
	const origin = " author: x\nborn_in: \"\"\n"
	require.Equal(t, 1, strings.Count(note, origin), "the note carries its origin lines once")
	return strings.Replace(note, origin, "", 1)
}

// memoryHeaderImported1094 is an ordinary sibling note after import: only its
// author changes, to "imported".
func memoryHeaderImported1094(t *testing.T, note, author string) string {
	t.Helper()
	line := "\nauthor: " + author + "\n"
	require.Equal(t, 1, strings.Count(note, line), "the sibling names its author once")
	return strings.Replace(note, line, "\nauthor: imported\n", 1)
}

func requireMemoryNote1094(t *testing.T, room, rel, want, why string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
	require.NoError(t, err, rel)
	require.Equal(t, want, string(got), why)
}

// memoryHeaderTwoAgents1094 imports one bundle with an ordinary note for jim,
// and an ordinary note plus badRel for mia, into rooms that already hold a note.
func memoryHeaderTwoAgents1094(t *testing.T, badRel, badNote string) (map[string]string, []JournalItem, error) {
	t.Helper()
	h, rooms := newMemoryHeaderCoreHost(t, "jim", "mia")
	b5WriteFile(t, rooms["jim"], "memories/existing-jim.md", memoryHeaderExistingJim1094)
	b5WriteFile(t, rooms["mia"], "memories/existing-mia.md", memoryHeaderExistingMia1094)

	// Combine both memory elements into one payload, as one bundle carries.
	combined := b5Payload{}
	elJim, pJim := b5BundleMemoryElement(
		ElementRef{Type: ElementTypeAgent, ID: "jim"},
		map[string]string{"memories/jim-new.md": memoryHeaderValidJim1094},
		nil,
	)
	elMia, pMia := b5BundleMemoryElement(
		ElementRef{Type: ElementTypeAgent, ID: "mia"},
		map[string]string{
			"memories/00-valid.md": memoryHeaderValidSibling1094,
			badRel:                 badNote,
		},
		nil,
	)
	for k, v := range pJim {
		combined[k] = v
	}
	for k, v := range pMia {
		combined[k] = v
	}

	items, _, err := runMemoryHeaderImportPath(t, h, []ManifestElement{elJim, elMia}, combined)
	return rooms, items, err
}

// FR-21 (#1094): each note has an indented " author: x" line that prevents
// in-place author marking, plus a header detail that a new header would round,
// drop or overwrite. Every case is taken in without author and origin, every
// other byte unchanged.
func TestMemoryImportTakesInAnOddHeaderWithoutAuthor1094(t *testing.T) {
	for _, tc := range memoryHeaderOddCases1094 {
		t.Run(tc.name, func(t *testing.T) {
			badRel := "memories/" + tc.badFile
			rooms, items, err := memoryHeaderTwoAgents1094(t, badRel, tc.badNote)
			require.NoError(t, err, "FR-21: note %s is taken in without its author line", badRel)
			require.Len(t, items, 2)
			for _, it := range items {
				require.Equal(t, ItemStatePublished, it.State)
			}

			requireExactMemoryFiles(t, rooms["mia"], []string{"memories/00-valid.md", badRel, "memories/existing-mia.md"})
			requireExactMemoryFiles(t, rooms["jim"], []string{"memories/existing-jim.md", "memories/jim-new.md"})

			requireMemoryNote1094(t, rooms["mia"], badRel, memoryHeaderWithoutOrigin1094(t, tc.badNote),
				"FR-21: only the author and origin lines may go; no other header line is lost or changed")
			requireMemoryNote1094(t, rooms["mia"], "memories/00-valid.md",
				memoryHeaderImported1094(t, memoryHeaderValidSibling1094, "mia"), "the ordinary sibling")
			requireMemoryNote1094(t, rooms["jim"], "memories/jim-new.md",
				memoryHeaderImported1094(t, memoryHeaderValidJim1094, "jim"), "the other agent's ordinary note")
			requireMemoryNote1094(t, rooms["mia"], "memories/existing-mia.md", memoryHeaderExistingMia1094, "pre-existing Mia note")
			requireMemoryNote1094(t, rooms["jim"], "memories/existing-jim.md", memoryHeaderExistingJim1094, "pre-existing Jim note")
		})
	}
}

// memoryHeaderNoWayNote1094 has an author line between two tags. The app reads
// one tag. A new header would lose the line "- beta"; taking only the author
// line out would turn it into a second tag. Neither keeps the header, so FR-21
// refuses the note.
func memoryHeaderNoWayNote1094(id, canary string) string {
	return "---\n" +
		"id: " + id + "\n" +
		"title: No way to keep this header\n" +
		"type: fact\n" +
		"tags:\n" +
		"  - alpha\n" +
		" author: x\n" +
		"  - beta\n" +
		"confidence: 0.9000\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"born_in: \"\"\n" +
		"---\n\n" +
		canary + " body text.\n"
}

// FR-21 (#1094): "If that isn't possible either, the file is refused and names
// the note." Nothing of the import is left behind.
func TestMemoryImportRefusesAHeaderItCannotKeep1094(t *testing.T) {
	const badRel = "memories/05-no-way.md"
	rooms, _, err := memoryHeaderTwoAgents1094(t, badRel, memoryHeaderNoWayNote1094("05-no-way", "CANARY_NO_WAY_1094"))
	require.Error(t, err, "FR-21: no header line is lost or changed without a word")
	require.Contains(t, err.Error(), badRel, "FR-21: the refusal names the note")
	require.NotContains(t, err.Error(), "CANARY_NO_WAY_1094", "FR-3/B5-19: the refusal does not carry note text")

	requireExactMemoryFiles(t, rooms["mia"], []string{"memories/existing-mia.md"})
	requireExactMemoryFiles(t, rooms["jim"], []string{"memories/existing-jim.md"})
	requireMemoryNote1094(t, rooms["mia"], "memories/existing-mia.md", memoryHeaderExistingMia1094, "pre-existing Mia note")
	requireMemoryNote1094(t, rooms["jim"], "memories/existing-jim.md", memoryHeaderExistingJim1094, "pre-existing Jim note")
}

// FR-21 (#1094) control: an ordinary top-level header can carry the "imported"
// mark in place, so confidence: 0.123456 and an unknown header line survive
// byte for byte and only author changes to "imported".
func TestMemoryImportAcceptsOrdinaryHeaderWithPrecisionAndUnknownLine1094(t *testing.T) {
	const input = "---\n" +
		"id: control-precision-unknown\n" +
		"title: Ordinary header with precision and unknown line\n" +
		"type: fact\n" +
		"tags:\n" +
		"  - research\n" +
		"confidence: 0.123456\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"author: mia\n" +
		"born_in: \"\"\n" +
		"mood: calm\n" +
		"---\n\n" +
		"Control body kept byte for byte.\n"
	const want = "---\n" +
		"id: control-precision-unknown\n" +
		"title: Ordinary header with precision and unknown line\n" +
		"type: fact\n" +
		"tags:\n" +
		"  - research\n" +
		"confidence: 0.123456\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"author: imported\n" +
		"born_in: \"\"\n" +
		"mood: calm\n" +
		"---\n\n" +
		"Control body kept byte for byte.\n"

	assertAcceptedMemoryControl1094(t, "control-precision-unknown.md", input, want)
}

// FR-21 (#1094) control: an ordinary note as Omnipus writes it, with Windows
// CRLF line endings and non-English UTF-8 text in title and body — nothing but
// the author changes.
func TestMemoryImportAcceptsOrdinaryWindowsCRLFNonEnglishNote1094(t *testing.T) {
	const input = "---\r\n" +
		"id: crlf-non-english\r\n" +
		"title: Zażółć gęślą jaźń — 日本語のメモ\r\n" +
		"type: fact\r\n" +
		"tags:\r\n" +
		"  - pamięć\r\n" +
		"  - メモ\r\n" +
		"confidence: 0.8500\r\n" +
		"status: active\r\n" +
		"supersedes: \"\"\r\n" +
		"author: mia\r\n" +
		"born_in: \"\"\r\n" +
		"---\r\n" +
		"\r\n" +
		"Pierwsza linia: zażółć gęślą jaźń.\r\n" +
		"二行目の本文 — Überprüfung ohne Änderungen.\r\n"
	const want = "---\r\n" +
		"id: crlf-non-english\r\n" +
		"title: Zażółć gęślą jaźń — 日本語のメモ\r\n" +
		"type: fact\r\n" +
		"tags:\r\n" +
		"  - pamięć\r\n" +
		"  - メモ\r\n" +
		"confidence: 0.8500\r\n" +
		"status: active\r\n" +
		"supersedes: \"\"\r\n" +
		"author: imported\r\n" +
		"born_in: \"\"\r\n" +
		"---\r\n" +
		"\r\n" +
		"Pierwsza linia: zażółć gęślą jaźń.\r\n" +
		"二行目の本文 — Überprüfung ohne Änderungen.\r\n"

	assertAcceptedMemoryControl1094(t, "crlf-non-english.md", input, want)
}
