package omnpkg

// kind_memory_import_red_test.go — the B5 RED suite, import side (epic #1094,
// slice B5; spec-b5-memory.md B5-13…B5-18, B5-27, B5-28, B5-RM-01…04, datasets
// DB5-4 rows and DB5-5 rows that are kind-reachable, scenarios B5-S-13…S-33).
// Written from the spec against the 305def82d interface stubs: every test here
// must fail on 305def82d and pass only when BE5 builds the import half.
//
// Oracle: expected values are derived from the spec (requirement ids cited per
// test), never from the implementation. Loop-level behaviour (the 500 answers,
// the DB5-4 recovery matrix through the real decision, publication seams) is
// the base loop's and is covered by the gateway batch, not here.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// import fixtures

// b5ImportHost turns the fake host into an apply run (h.Run() carries Mode,
// Decisions, Targets and the undo policy, base S4 I1).
func b5ImportHost(t *testing.T, mode string, decisions map[string]Decision, targets b5Targets, policy string) *b5Host {
	t.Helper()
	h := newB5Host(t)
	h.run.Op = RunOpApply
	h.run.Mode = mode
	h.run.Decisions = decisions
	h.run.Targets = targets
	h.run.UndoPolicy = policy
	// B5-14: Merge/Replace refer to an existing agent, whose record and
	// Host.AgentHomeDir mapping must both exist. A disk folder alone is not
	// an installed agent. Added agents deliberately have no published record.
	for ref, d := range decisions {
		if strings.HasPrefix(ref, "agent:") && (d.Action == ItemActionMerge || d.Action == ItemActionReplace) {
			target := d.TargetID
			if target == "" {
				var ok bool
				target, ok = targets.TargetOf(ref)
				require.True(t, ok, "existing agent %s has a resolved target", ref)
			}
			require.NotEmpty(t, target, "existing agent target")
			h.b5Agent(t, target, "Existing "+target)
			_, err := h.AgentRecord(target)
			require.NoError(t, err, "F12: the existing target record is registered")
			home, err := h.AgentHomeDir(target)
			require.NoError(t, err, "F12: the existing target home resolves through Host")
			require.Equal(t, h.homeDirs[target], home)
		}
	}
	return h
}

// b5BundleMemoryElement builds a memory element of owner over note bodies and
// extras (retrospectives, summaries); it returns the element and payload.
func b5BundleMemoryElement(owner ElementRef, notes, extras map[string]string) (ManifestElement, b5Payload) {
	p := b5Payload{}
	el := b5MemoryElement(p, owner, notes)
	prefix := memoryOwnerDir(owner)
	for rel, body := range extras {
		path := prefix + rel
		p[path] = []byte(body)
		el.Files = append(el.Files, path)
		el.Bytes += int64(len(body))
	}
	return el, p
}

// b5TmpName is the planned temporary name of file n (spec B5-14:
// .import-<Identity>-<n>.tmp, never ending in .md).
func b5TmpName(it JournalItem, n int) string {
	return ".import-" + it.Identity + "-" + strconv.Itoa(n) + ".tmp"
}

// b5TargetRoom resolves an existing target's registered home, or the allocated
// default home of an added agent (B5-14). The fake's AgentHomeDir still fails
// for unregistered records; this fixture helper does not change Host behaviour.
func b5TargetRoom(h *b5Host, ownerTarget string) string {
	return filepath.Join(b5AgentHome(h, ownerTarget), ".omnipus")
}

func b5AgentHome(h *b5Host, ownerTarget string) string {
	if home, ok := h.homeDirs[ownerTarget]; ok {
		return home
	}
	return filepath.Join(h.home, "agents", ownerTarget)
}

// b5PlanMemory runs Plan for one memory element and returns the plan, the
// journal item and the receipt log (the W1 chain).
func b5PlanMemory(t *testing.T, h *b5Host, el ManifestElement, p b5Payload, preview bool) (KindPlan, JournalItem, ReceiptLog) {
	t.Helper()
	k := memoryKind{}
	kp, err := k.Plan(context.Background(), h, []ManifestElement{el}, p, preview)
	require.NoError(t, err, "B5-13: Plan plans the memory element")
	require.Len(t, kp.Items, 1, "one journal item per memory element")
	it := kp.Items[0]
	return kp, it, h.Run().Receipts(&it)
}

// b5RoomRel lists the room-relative paths of all regular files under room,
// recursively.
func b5RoomRel(t *testing.T, room string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(room, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(room, p)
		if rerr != nil {
			return rerr
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	require.NoError(t, err)
	return out
}

func b5SHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// b5ImportedNote renders a plain b5Note note as B5-15 leaves it on the target
// install: author set to the new or target agent id and born_in cleared to the
// quoted empty form (born_in: ""), every other byte (title, type, tags,
// confidence, status, supersedes, body) as the source. Only for notes whose
// front matter is the plain b5Note shape; notes with extra keys or CRLF
// endings build their expected bytes per case.
func b5ImportedNote(id, title, newAuthor, body string) string {
	return b5Note(id, title, newAuthor, `""`, body)
}

// b5ResultReporter is the optional result-reporter interface of CA ruling 67
// (decisions/2026-12-03-ca-1094-b3-b5-rulings.md #67): Result is read-only,
// reads only the item's own write evidence (receipts and journal fields), and
// is called once per journal item after the commit point. Reuse the production
// interface so the test helper checks its canonical method set.
type b5ResultReporter = ResultReporter

// b5ResultOf calls the memory kind's result reporter and returns the result
// row and its warnings.
func b5ResultOf(t *testing.T, k memoryKind, h *b5Host, it JournalItem) (ItemRow, []Warning) {
	t.Helper()
	rr, ok := any(k).(b5ResultReporter)
	if !ok {
		t.Fatalf("BLOCKED: the memory kind does not implement the ruling-67 result reporter Result(ctx, Host, JournalItem) (ItemRow, []Warning, error) — required by B5-17 and B5-RM-02 (the result warning memory_kept_yours); not built on this commit")
	}
	row, warns, err := rr.Result(context.Background(), h, it)
	require.NoError(t, err, "B5-17: the result reporter reads the item's own write evidence")
	return row, warns
}

// b5RequirePart asserts exactly one footprint part named
// memory:<owner>/<rel> whose hash is want. <owner> is not pinned: B5-28
// writes memory:<owner>/<room-relative path> and does not say whether
// <owner> is the bundle ref or the target ref.
func b5RequirePart(t *testing.T, parts UndoParts, rel, want string) {
	t.Helper()
	var got string
	n := 0
	for name, hash := range parts {
		if strings.HasPrefix(name, "memory:") && strings.HasSuffix(name, "/"+rel) {
			got = hash
			n++
		}
	}
	require.Equal(t, 1, n, "B5-28: one part memory:<owner>/%s, got %v", rel, parts)
	require.Equal(t, want, got, "B5-28: %s hashes the file in the room", rel)
}

// b5WarningOf returns the warning with code code, failing when it is absent.
func b5WarningOf(t *testing.T, warns []Warning, code string) Warning {
	t.Helper()
	for _, w := range warns {
		if w.Code == code {
			return w
		}
	}
	t.Fatalf("no warning with code %q in %+v", code, warns)
	return Warning{}
}

// b5MemoryLoop uses the real ImportLoop collector and persists every checkpoint
// through JSON, so a fresh loop reads the same evidence as a restarted process.
func b5MemoryLoop(t *testing.T, h *b5Host, items []JournalItem) *ImportLoop {
	t.Helper()
	return NewImportLoop(h, []ItemKind{memoryKind{}}, nil, items, func(saved []JournalItem) error {
		raw, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(h.home, "authorM-undo-items.json"), raw, 0o600)
	})
}

// Ruling 123 also covers slash-form owned child refs. The ordinary B5 Plan
// currently emits agent_memory:agent:w (no slash); this explicit journal fixture
// exercises the ruling's child form without changing that canonical coverage.
func TestB5MemoryChildUnverifiedUsesOwnerForm(t *testing.T) {
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"},
		map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}, nil)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.Ref, it.State = "agent_memory:w/memory", ItemStateApplying
	room := b5TargetRoom(h, "new-w")
	require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
	tmp, final := b5CrashState(t, h, it, 1, room, "unproven temporary", false)
	loop := b5MemoryLoop(t, h, []JournalItem{it})
	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
	require.Equal(t, []string{"unverified_addition:agent:w/memory/memories/" + b5TmpName(it, 1)}, loop.UnverifiedAdditions(),
		"ruling 123: the ref before the first slash is the owner, followed by the child's local folder")
	raw, err := os.ReadFile(tmp)
	require.NoError(t, err)
	require.Equal(t, "unproven temporary", string(raw))
	_, err = os.Stat(final)
	require.True(t, errors.Is(err, fs.ErrNotExist), "the final name never existed")
}

// ---------------------------------------------------------------------------
// B5-13 / B5-RM-01: Plan rows and the file key

// B5-13: one preview row per memory element; action add when the owner is
// added and merge when the owner is replaced or merged; the row carries the
// owner, so it never counts for the several-items notice.
func TestB5PlanRowsFollowOwnerAction(t *testing.T) {
	notes := map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "s1", "body")}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)

	t.Run("owner added", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		kp, _, _ := b5PlanMemory(t, h, el, p, true)
		require.Len(t, kp.Rows, 1, "B5-13: one row per memory element")
		row := kp.Rows[0]
		require.Equal(t, "agent_memory:agent:w", row.Ref)
		require.Equal(t, RowActionAdd, row.Action, "B5-RM-01: owner add means memory add")
		require.Equal(t, "agent:w", row.Owner, "B5-13: the row carries its owner")
		require.Equal(t, 1, row.FileCount)
	})

	t.Run("owner merged", func(t *testing.T) {
		h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}}, b5Targets{"agent:w": "here-w"}, UndoAutomatic)
		kp, it, _ := b5PlanMemory(t, h, el, p, true)
		require.Equal(t, RowActionMerge, kp.Rows[0].Action, "B5-RM-01: owner merge means memory merge")
		require.Equal(t, ItemActionMerge, it.Action, "the journal item follows the owner")
	})

	t.Run("merge counts added versus kept", func(t *testing.T) {
		h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}}, b5Targets{"agent:w": "here-w"}, UndoAutomatic)
		room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
		personNote := b5Note("n1", "Person One", "here-w", "", "person bytes")
		b5WriteFile(t, room, "memories/n1.md", personNote)
		b5WriteFile(t, room, "memories/n9.md", b5Note("n9", "Person Nine", "here-w", "", "person bytes"))
		// F9: prove the note is at the intended target BEFORE Plan. Passing an
		// already-resolved room to b5AgentRoom would add a second .omnipus.
		seeded, err := os.ReadFile(filepath.Join(b5TargetRoom(h, "here-w"), "memories", "n1.md"))
		require.NoError(t, err, "F9: the kept note exists at the target, not a nested room")
		require.Equal(t, personNote, string(seeded))

		kp, _, _ := b5PlanMemory(t, h, el, p, true)
		row := kp.Rows[0]
		require.Equal(t, 1, row.FileCount, "B5-RM-01: the file key is the room-relative path after renaming")
		require.Equal(t, []string{"Will be added: nothing. Kept as they are here: 1."}, row.Details,
			"B5-S-21 (nothing added) + screen text preview tense: zero parts omitted, one kept key")
	})
}

// ---------------------------------------------------------------------------
// B5-14 (W1) / B5-RM-02: the receipt plan and temporary names

// B5-14: prepare writes the immutable plan of {path, sha256, tmp}; temporary
// names are .import-<Identity>-<n>.tmp and never end in .md; the item carries
// the minted Identity and pre-minted Fingerprint; Plan writes nothing.
func TestB5PlanReceiptsAndTemporaryNames(t *testing.T) {
	notes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "two"),
	}
	retros := map[string]string{"retros/2026-01-31/r1_retro.md": "# Retro\n"}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, retros)

	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, log := b5PlanMemory(t, h, el, p, false)

	require.NotEmpty(t, it.Identity, "B5-14: the item carries its minted Identity marker")
	require.Len(t, it.Fingerprint, 64, "B5-27: Fingerprint is the pre-minted SHA-256 of the planned {path, sha256} list")

	planned, err := log.Planned()
	require.NoError(t, err, "B5-14: the receipt plan is written at prepare (W1)")
	require.Len(t, planned, 3, "one planned entry per file: 2 notes and 1 retrospective")
	prefix := memoryOwnerDir(ElementRef{Type: ElementTypeAgent, ID: "w"})
	for i, want := range []string{prefix + "memories/n1.md", prefix + "memories/n2.md", prefix + "retros/2026-01-31/r1_retro.md"} {
		found := false
		for _, e := range planned {
			if strings.Contains(e, want) {
				found = true
				require.Contains(t, e, b5SHA(string(p[want])), "the plan carries the file's SHA-256: %s", e)
			}
		}
		require.True(t, found, "planned entry for %s (entry %d of %v)", want, i, planned)
	}
	for _, e := range planned {
		require.Contains(t, e, ".import-"+it.Identity+"-", "temporary names carry the item's Identity: %s", e)
		require.Contains(t, e, ".tmp", "temporary names end in .tmp: %s", e)
		require.NotContains(t, e, ".md.tmp", "never a .md temporary: %s", e)
	}

	// The plan is written, nothing else: the target room does not exist yet.
	_, statErr := os.Stat(b5TargetRoom(h, "new-w"))
	require.True(t, errors.Is(statErr, fs.ErrNotExist), "B5-13: Plan writes nothing")

	// B5-14/B5-RM-02: the plan file is immutable. A second Plan is either
	// refused (PrivateStore.Create fails when that receipt name exists) or
	// mints a different item. Either is spec-correct. What must hold is that
	// the first plan's entries are unchanged. This check always runs; it is
	// not wrapped in "if the second Plan succeeded".
	k2 := memoryKind{}
	_, _ = k2.Plan(context.Background(), h, []ManifestElement{el}, p, false)
	again, perr := log.Planned()
	require.NoError(t, perr, "the original plan stays readable after a second Plan")
	require.Equal(t, planned, again, "B5-14/B5-RM-02: the plan file is immutable (the original entries, unchanged)")
}

// ---------------------------------------------------------------------------
// B5-14 / B5-15: Write — layout, rewrite, modes

// B5-S-13 / B5-S-15 / edge cases: memory arrives with the agent; only the
// author and born_in lines change; every other byte is kept; the rewritten
// note must still parse to the same id.
func TestB5WriteRewritesAuthorLinesOnly(t *testing.T) {
	plain := b5Note("n1", "One", "w", "sess-1", "body one\n")
	withExtra := "---\n" +
		"id: n2\n" +
		"title: Two\n" +
		"type: fact\n" +
		"tags: [w, mia]\n" + // author-looking values inside the tags list never change
		"confidence: 0.123456\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"author: other\n" +
		"born_in: sess-2\n" +
		"pinned: yes\n" + // unknown key, kept
		"---\n\nbody two" // no final newline, kept
	crlf := strings.ReplaceAll(b5Note("n3", "Three", "w", "sess-3", "body three\r\n"), "\n", "\r\n")
	emptyAuthor := b5Note("n4", "Four", "", "sess-4", "body four\n")
	notes := map[string]string{
		"memories/n1.md": plain,
		"memories/n2.md": withExtra,
		"memories/n3.md": crlf,
		"memories/n4.md": emptyAuthor,
	}
	retros := map[string]string{"retros/2026-02-01/r1_retro.md": "# Retro unchanged bytes\n"}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, retros)

	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "new-w" // the loop fills it before Write (base S8)
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p), "B5-14: the memory step writes")

	room := b5TargetRoom(h, "new-w")
	for _, id := range []string{"n1", "n2", "n3", "n4"} {
		raw, err := os.ReadFile(filepath.Join(room, "memories", id+".md"))
		require.NoError(t, err, "B5-S-13: %s arrives with the agent", id)
		got := string(raw)
		switch id {
		case "n1":
			require.Equal(t, b5ImportedNote("n1", "One", "new-w", "body one\n"), got,
				"B5-15: author w is the bundle agent w, rewritten to its new ID, and born_in cleared to the quoted empty form; every other byte kept")
		case "n2":
			want := withExtra
			want = strings.Replace(want, "author: other", "author: imported", 1)
			want = strings.Replace(want, "born_in: sess-2", `born_in: ""`, 1)
			require.Equal(t, want, got,
				"B5-15: another non-empty author becomes imported; tags, unknown key, confidence digits and the missing final newline are kept")
		case "n3":
			want := strings.Replace(crlf, "author: w\r", "author: new-w\r", 1)
			want = strings.Replace(want, "born_in: sess-3\r", "born_in: \"\"\r", 1)
			require.Equal(t, want, got, "B5-15: each changed line keeps its line ending (CRLF kept)")
		case "n4":
			want := strings.Replace(emptyAuthor, "born_in: sess-4", `born_in: ""`, 1)
			require.Equal(t, want, got, "B5-S-15: an empty author stays empty")
		}
	}

	retro, err := os.ReadFile(filepath.Join(room, "retros", "2026-02-01", "r1_retro.md"))
	require.NoError(t, err)
	require.Equal(t, "# Retro unchanged bytes\n", string(retro), "B5-15: retrospectives are unchanged")

	require.Equal(t, ItemStateWritten, it.State, "B5-14: the item is checkpointed written at the end")
	require.Len(t, it.WrittenFingerprint, 64, "B5-27/B5-C5: WrittenFingerprint computed after the last chunk")

	// folders 0700, files 0600 (B5-14).
	fi, err := os.Stat(filepath.Join(room, "memories"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), fi.Mode().Perm(), "B5-14: folders are 0700")
	fi, err = os.Stat(filepath.Join(room, "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "B5-14: files are 0600 (exclusive create)")

	// No temporary file survives a finished write (B5-14: a tmp is removed
	// after the chunk that covers its path exists).
	for _, rel := range b5RoomRel(t, room) {
		require.NotContains(t, rel, ".import-", "no temporary remains: %s", rel)
	}
}

// B5-15: summaries are renamed to carry-forward/<new or target agent id>.md
// with their content unchanged; retrospectives are unchanged (B5-S-19).
func TestB5WriteWorkspaceRoomAndSummaryRenames(t *testing.T) {
	notes := map[string]string{"memories/s1.md": b5Note("s1", "Shared", "w", "", "shared one")}
	extras := map[string]string{"carry-forward/w.md": "End-of-chat summary.\n"}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeWorkspace, ID: "studio"}, notes, extras)

	h := b5ImportHost(t, "new", map[string]Decision{"workspace:studio": {Action: ItemActionAdd}},
		b5Targets{"workspace:studio": "studio-new", "agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "studio-new"
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))

	room := filepath.Join(h.home, "workspaces", "studio-new", ".omnipus")
	raw, err := os.ReadFile(filepath.Join(room, "memories", "s1.md"))
	require.NoError(t, err, "B5-S-19: the workspace memory arrives hidden before the record")
	require.Equal(t, b5ImportedNote("s1", "Shared", "new-w", "shared one"), string(raw),
		"B5-15: workspace note bytes, author w mapped to its new agent id and born_in cleared (the quoted empty form)")
	summary, err := os.ReadFile(filepath.Join(room, "carry-forward", "new-w.md"))
	require.NoError(t, err, "B5-15: the summary is renamed to the new agent id")
	require.Equal(t, "End-of-chat summary.\n", string(summary), "B5-15: summary content unchanged")
	_, err = os.Stat(filepath.Join(room, "carry-forward", "w.md"))
	require.True(t, errors.Is(err, fs.ErrNotExist), "the source-named summary file does not remain")
}

// B5-RM-02 / B5-S-21: Merge only adds what is missing; a present file key is
// never written, never compared and listed as kept (warning memory_kept_yours,
// paths only, at most 50).
func TestB5WriteMergeAddsOnlyMissing(t *testing.T) {
	bundleNotes := map[string]string{}
	for i := 1; i <= 12; i++ {
		id := "n" + strconv.Itoa(i)
		bundleNotes["memories/"+id+".md"] = b5Note(id, id, "w", "s"+id, "bundle bytes of "+id)
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)

	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	// The person's own ten notes, kept byte for byte: the fixture stores the
	// whole note (B5-S-21 "byte for byte as before"), not only the body.
	personNotes := map[string]string{}
	for i := 1; i <= 10; i++ {
		id := "n" + strconv.Itoa(i)
		note := b5Note(id, id, "here-w", "", "PERSON bytes of "+id+" — kept as they are here")
		personNotes["memories/"+id+".md"] = note
		b5WriteFile(t, person, "memories/"+id+".md", note)
	}

	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p), "B5-S-21: the merge runs")

	room := b5TargetRoom(h, "here-w")
	for id, want := range personNotes {
		raw, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(id)))
		require.NoError(t, err)
		require.Equal(t, want, string(raw), "B5-S-21: %s is byte for byte as before (the whole note, not only its body)", id)
	}
	for i := 11; i <= 12; i++ {
		raw, err := os.ReadFile(filepath.Join(room, "memories", "n"+strconv.Itoa(i)+".md"))
		require.NoError(t, err)
		require.Contains(t, string(raw), "bundle bytes of n"+strconv.Itoa(i), "n%d arrives from the bundle", i)
	}

	require.Equal(t, ItemStateWritten, it.State, "files were added")

	// B5-RM-02 and CA ruling 67: the kept list is a result warning from the
	// Result reporter, read from the import's own write evidence after the
	// step — the pre-write plan cannot carry it (KindPlan is returned by
	// value before Write runs).
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, 10, row.Counts["kept_yours"],
		"ruling 67: the result row's count key kept_yours, the name work files already use")
	require.Contains(t, strings.Join(row.Details, "\n"), "Added: 2 saved notes",
		"B5-S-21: the result row counts the files written")
	require.Contains(t, strings.Join(row.Details, "\n"), "Kept as they were here: 10",
		"B5-S-21: the result row says kept as they were here")
	w := b5WarningOf(t, warns, "memory_kept_yours")
	require.LessOrEqual(t, len(w.Items), 50, "B5-RM-02: at most 50 paths")
	require.Len(t, w.Items, 10, "B5-RM-02: the ten present files are listed as kept")
	expectedKept := make([]string, 0, 10)
	for i := 1; i <= 10; i++ {
		expectedKept = append(expectedKept, "memories/n"+strconv.Itoa(i)+".md")
	}
	require.ElementsMatch(t, expectedKept, w.Items, "B5-RM-02: exact distinct kept paths, no addition in the kept list")

	// Every added path is receipted; nothing else.
	log := h.Run().Receipts(&it)
	done, err := log.Completed()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"memories/n11.md", "memories/n12.md"}, done,
		"B5-RM-02: exact distinct done paths; no person file can substitute for an addition")

	// Ruling 67: Result is an evidence reader, never a new observation of the
	// live room. Remove one added and one kept file, then add an unrelated file.
	require.NoError(t, os.Remove(filepath.Join(room, "memories", "n11.md")))
	require.NoError(t, os.Remove(filepath.Join(room, "memories", "n1.md")))
	b5WriteFile(t, room, "memories/late.md", b5Note("late", "Late", "here-w", "", "CANARY_LATE_BODY"))
	afterRow, afterWarnings := b5ResultOf(t, k, h, it)
	require.Equal(t, row, afterRow, "ruling 67: result is unchanged by later live files")
	require.Equal(t, warns, afterWarnings, "ruling 67: kept paths come from write evidence, not the live room")
}

// B5-RM-02: a merge whose every planned file key is present adds nothing and
// the item is unchanged (complete, never owned).
func TestB5WriteMergeAllPresentIsUnchanged(t *testing.T) {
	bundleNotes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "bundle bytes"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	b5WriteFile(t, person, "memories/n1.md", b5Note("n1", "Person One", "here-w", "", "PERSON bytes"))

	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))

	raw, err := os.ReadFile(filepath.Join(b5TargetRoom(h, "here-w"), "memories", "n1.md"))
	require.NoError(t, err)
	require.Contains(t, string(raw), "PERSON bytes", "B5-RM-02: the present file is never written, never compared")
	require.Equal(t, ItemStateUnchanged, it.State, "B5-14: nothing was added, the item is unchanged")

	// B5-RM-02 / ruling 67: the kept listing is a result warning, not a
	// pre-write plan warning.
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, 1, row.Counts["kept_yours"], "ruling 67: the kept count on the result row")
	require.Contains(t, strings.Join(row.Details, "\n"), "Kept as they were here: 1",
		"B5-RM-01/screen text: the kept count in the result details")
	w := b5WarningOf(t, warns, "memory_kept_yours")
	require.Equal(t, []string{"memories/n1.md"}, w.Items)

	log := h.Run().Receipts(&it)
	done, err := log.Completed()
	require.NoError(t, err)
	require.Empty(t, done, "a name that fails with exists is never recorded")

	present, err := k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.True(t, present, "B5-27: state unchanged and the owner exists is Present")
}

// B5-S-22: a file an agent creates at the same path between preview and write
// wins (Root.Link fails); it is not recorded and is listed the same way.
func TestB5WriteCompetitorWinsTheLink(t *testing.T) {
	bundleNotes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "bundle bytes"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "bundle bytes two"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))

	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"
	// another writer creates memories/n1.md between the plan and the step
	b5WriteFile(t, person, "memories/n1.md", b5Note("n1", "Agent One", "here-w", "", "the agent's own bytes"))

	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p), "B5-RM-02: the link failure is not an error")

	raw, err := os.ReadFile(filepath.Join(person, "memories", "n1.md"))
	require.NoError(t, err)
	require.Contains(t, string(raw), "the agent's own bytes", "B5-S-22: the file written during the import wins")
	require.Equal(t, ItemStateWritten, it.State, "n2 was added")

	log := h.Run().Receipts(&it)
	done, err := log.Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"memories/n2.md"}, done, "B5-RM-02: the genuine addition is recorded exactly once, never the competitor n1")

	// B5-S-22 / B5-RM-02 / CA ruling 67: the kept listing comes from the
	// Result reporter, read from the import's own write evidence after the
	// step. The pre-write plan cannot carry it: the competing file did not
	// exist when Plan returned (KindPlan is a value), and Write is not given
	// it — a warning found in kp.Warnings here would be unfalsifiable.
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, 1, row.Counts["kept_yours"], "B5-S-22: the competitor's n1 is kept, n2 added")
	w := b5WarningOf(t, warns, "memory_kept_yours")
	require.Equal(t, []string{"memories/n1.md"}, w.Items,
		"B5-RM-02: only the competitor is kept, with its exact room-relative path")
	for _, rel := range b5RoomRel(t, person) {
		require.NotContains(t, rel, ".import-", "the temporary file of the failed link is removed")
	}
}

// ---------------------------------------------------------------------------
// B5-14: receipt chunks and the refused exclusive create

// B5-14: done chunks are written after the links succeeded and hold at most
// 20 paths; more files mean more chunks; every temporary is removed after its
// covering chunk exists.
func TestB5WriteReceiptChunksOfTwenty(t *testing.T) {
	bundleNotes := map[string]string{}
	for i := 1; i <= 25; i++ {
		id := "n" + strconv.Itoa(i)
		bundleNotes["memories/"+id+".md"] = b5Note(id, id, "w", "", "body")
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	kp, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "new-w"
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))

	log := h.Run().Receipts(&it)
	done, err := log.Completed()
	require.NoError(t, err)
	require.Len(t, done, 25, "every added path is receipted")

	// At most MaxReceiptChunkEntries (20) paths per chunk (B5-14; the base
	// ReceiptLog's constant is the oracle, as with the per-file cap): 25
	// entries must fill one chunk exactly and leave 5 for the second. List is
	// sorted (host.go), so chunks[0] is the first chunk.
	store := h.run.Private
	chunks, err := store.List(it.Receipts + ".done-")
	require.NoError(t, err)
	require.Len(t, chunks, 2, "B5-14: 25 files need 2 chunks of at most %d", MaxReceiptChunkEntries)
	first, ferr := os.ReadFile(filepath.Join(h.privateDir, chunks[0]))
	require.NoError(t, ferr)
	var firstChunk []string
	require.NoError(t, json.Unmarshal(first, &firstChunk), "a done chunk is a JSON array of paths (base ReceiptLog)")
	require.Len(t, firstChunk, MaxReceiptChunkEntries, "the first chunk is exactly full: at most %d paths per chunk", MaxReceiptChunkEntries)
	second, serr := os.ReadFile(filepath.Join(h.privateDir, chunks[1]))
	require.NoError(t, serr)
	var secondChunk []string
	require.NoError(t, json.Unmarshal(second, &secondChunk))
	require.Len(t, secondChunk, 5, "the remainder lands in the second chunk")

	room := b5TargetRoom(h, "new-w")
	require.Len(t, b5RoomRel(t, room), 25, "all 25 notes written")
	for _, rel := range b5RoomRel(t, room) {
		require.NotContains(t, rel, ".import-", "temporaries are removed after their chunk exists")
	}
	require.NotEmpty(t, kp.Items[0].Receipts, "the item names its receipt log")
}

// B5-14 / B5-RM-03 / B5-S-24 row 5 / DB5-5 rows 8 and 10: a refused exclusive
// create is made durable first, then the step fails; the occupied name is
// never removed, live or by any undo.
func TestB5WriteRefusedCreateIsDurableAndNeverRemoved(t *testing.T) {
	bundleNotes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "", "two"),
		"memories/n3.md": b5Note("n3", "Three", "w", "", "three"),
	}

	t.Run("nothing was added yet: the item is refused", func(t *testing.T) {
		el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, log := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NotEmpty(t, it.Identity, "the Identity is minted before Write")

		// Another writer's file already holds the planned temporary name
		// of file 1.
		room := b5TargetRoom(h, "new-w")
		competitor := filepath.Join(room, "memories", b5TmpName(it, 1))
		require.NoError(t, os.MkdirAll(filepath.Dir(competitor), 0o700))
		competitorBytes := "ANOTHER WRITER'S FILE"
		require.NoError(t, os.WriteFile(competitor, []byte(competitorBytes), 0o644))

		k := memoryKind{}
		err := k.Write(context.Background(), h, &it, p)
		require.Error(t, err, "B5-14: a refused create is a step failure")

		planned, perr := log.Planned()
		require.NoError(t, perr)
		require.Len(t, planned, 3, "the plan names every path before any create")
		done, cerr := log.Completed()
		require.NoError(t, cerr)
		refused := "refused:" + b5TmpName(it, 1)
		require.Contains(t, done, refused, "B5-14: the refusal chunk entry refused:<tmp name>")
		for _, e := range done {
			if e != refused {
				require.NotContains(t, e, b5TmpName(it, 1), "the refused name is never receipted as a path")
			}
		}
		require.Equal(t, ItemStateRefused, it.State, "B5-14: the item is refused when nothing was added")

		raw, rerr := os.ReadFile(competitor)
		require.NoError(t, rerr)
		require.Equal(t, competitorBytes, string(raw), "the occupied name is untouched")
		for _, rel := range b5RoomRel(t, room) {
			require.False(t, strings.HasSuffix(rel, ".md"),
				"no final .md name was created by the refused step: %s", rel)
		}

		present, perr := k.Present(context.Background(), h, it)
		require.NoError(t, perr)
		require.False(t, present, "B5-27: a refused item is never Present")

		// The undo removes nothing (nothing is owned) and never removes the
		// refused name; three runs change nothing (DB5-5 row 8).
		for i := 0; i < 3; i++ {
			loop := b5MemoryLoop(t, h, []JournalItem{it})
			require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }), "undo of a refused step is not an error (run %d)", i+1)
			raw, rerr = os.ReadFile(competitor)
			require.NoError(t, rerr)
			require.Equal(t, competitorBytes, string(raw), "run %d: the competing file survives every start", i+1)
			require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 1)}, loop.UnverifiedAdditions(),
				"B5-14: even a refused item lists the occupied name through the real loop")
			it = loop.Items()[0]
		}
	})

	t.Run("after earlier additions: the item stays applying, they keep their receipts", func(t *testing.T) {
		el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, log := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"

		room := b5TargetRoom(h, "new-w")
		competitor := filepath.Join(room, "memories", b5TmpName(it, 3))
		require.NoError(t, os.MkdirAll(filepath.Dir(competitor), 0o700))
		competitorBytes := "ANOTHER WRITER'S FILE"
		require.NoError(t, os.WriteFile(competitor, []byte(competitorBytes), 0o644))

		k := memoryKind{}
		err := k.Write(context.Background(), h, &it, p)
		require.Error(t, err, "the refusal at file 3 is a step failure")

		done, cerr := log.Completed()
		require.NoError(t, cerr)
		require.Contains(t, done, "memories/n1.md", "B5-14: earlier additions keep their receipts")
		require.Contains(t, done, "memories/n2.md")
		require.Contains(t, done, "refused:"+b5TmpName(it, 3), "then one chunk with the refusal")
		require.Equal(t, ItemStateApplying, it.State,
			"B5-14: the item is not checkpointed refused when a done chunk exists; it stays applying")

		raw1, e1 := os.ReadFile(filepath.Join(room, "memories", "n1.md"))
		require.NoError(t, e1)
		require.Equal(t, b5ImportedNote("n1", "One", "new-w", "one"), string(raw1),
			"the linked addition exists and is the rewritten note (B5-15: author mapped, born_in cleared)")
		for _, rel := range b5RoomRel(t, room) {
			require.NotContains(t, rel, "n3.md", "no final name for n3: %s", rel)
		}

		// The undo removes the receipted additions and never the competitor
		// (its name is excluded by the refused entry, DB5-5 row 8).
		loop := b5MemoryLoop(t, h, []JournalItem{it})
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
		require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 3)}, loop.UnverifiedAdditions(),
			"B5-RM-03: the refused name is listed, not an incomplete undo")
		for _, gone := range []string{"memories/n1.md", "memories/n2.md"} {
			_, gerr := os.Stat(filepath.Join(room, filepath.FromSlash(gone)))
			require.True(t, errors.Is(gerr, fs.ErrNotExist), "%s removed by the undo", gone)
		}
		raw3, e3 := os.ReadFile(competitor)
		require.NoError(t, e3)
		require.Equal(t, competitorBytes, string(raw3), "the competing file survives the undo")
	})
}

// ---------------------------------------------------------------------------
// B5-RM-03: undo by evidence, not by name (DB5-5)

// b5CrashState simulates the on-disk and receipt state after a stop: it
// plants the identity-named temporary of file n with content and, when
// linked, hard-links the final name to it (the only way a final name and the
// temporary are the same file is this import's own Root.Link, B5-RM-03).
func b5CrashState(t *testing.T, h *b5Host, it JournalItem, n int, room string, content string, linked bool) (tmpPath, finalPath string) {
	t.Helper()
	rel := "memories/n" + strconv.Itoa(n) + ".md"
	tmpPath = filepath.Join(room, "memories", b5TmpName(it, n))
	finalPath = filepath.Join(room, filepath.FromSlash(rel))
	require.NoError(t, os.WriteFile(tmpPath, []byte(content), 0o600))
	if linked {
		require.NoError(t, os.Link(tmpPath, finalPath))
	}
	return tmpPath, finalPath
}

// DB5-5 rows 1–5 and 9: every boundary of undo-by-evidence.
func TestB5UndoByEvidence(t *testing.T) {
	notes := map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	k := memoryKind{}

	t.Run("a done entry removes the file even if edited since (automatic)", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		final := filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md")

		// an agent edits the note after the import wrote it
		require.NoError(t, os.WriteFile(final, []byte("EDITED BY THE AGENT"), 0o600))
		require.NoError(t, k.Undo(context.Background(), h, it), "CA ruling 1: automatic undo removes owned files even if edited")
		_, err := os.Stat(final)
		require.True(t, errors.Is(err, fs.ErrNotExist), "the receipted addition is removed")
	})

	t.Run("crash after the link, before the chunk: same file removes both", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		room := b5TargetRoom(h, "new-w")
		require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
		tmp, final := b5CrashState(t, h, it, 1, room, b5Note("n1", "One", "w", "", "one"), true)

		require.NoError(t, k.Undo(context.Background(), h, it),
			"B5-RM-03: os.SameFile(final, tmp) proves this import linked it")
		for _, p := range []string{tmp, final} {
			_, err := os.Stat(p)
			require.True(t, errors.Is(err, fs.ErrNotExist), "%s removed", p)
		}
	})

	t.Run("crash during the temporary write: the temporary is kept and listed (L-W)", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		room := b5TargetRoom(h, "new-w")
		require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
		tmp, final := b5CrashState(t, h, it, 1, room, "half-written temporary", false)

		it.State = ItemStateApplying // crash during Write, after its applying checkpoint (W2)
		loop := b5MemoryLoop(t, h, []JournalItem{it})
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }),
			"B5-RM-03: nothing proves this import created the temporary, so it is kept (L-W), not an incomplete undo")
		require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 1)}, loop.UnverifiedAdditions(),
			"B5-RM-03: the uncertain temporary is listed by its exact path")
		raw, err := os.ReadFile(tmp)
		require.NoError(t, err, "the temporary file is kept and listed unverified_addition")
		require.Equal(t, "half-written temporary", string(raw))
		_, err = os.Stat(final)
		require.True(t, errors.Is(err, fs.ErrNotExist), "the final name never existed")
	})

	t.Run("another writer made the final name: nothing is removed", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		room := b5TargetRoom(h, "new-w")
		require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
		tmp, final := b5CrashState(t, h, it, 1, room, "our temporary", false)
		competitorBytes := "ANOTHER WRITER'S BYTES"
		require.NoError(t, os.WriteFile(final, []byte(competitorBytes), 0o644))

		it.State = ItemStateApplying // crash before the done chunk (W2)
		loop := b5MemoryLoop(t, h, []JournalItem{it})
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }),
			"B5-RM-03: the temporary is not the same file as the final name")
		require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 1)}, loop.UnverifiedAdditions(),
			"B5-RM-03: only the uncertain temporary is listed; the competitor final stays")
		rawTmp, err := os.ReadFile(tmp)
		require.NoError(t, err)
		require.Equal(t, "our temporary", string(rawTmp), "the temporary is kept and listed")
		rawFinal, err := os.ReadFile(final)
		require.NoError(t, err)
		require.Equal(t, competitorBytes, string(rawFinal), "equal bytes never prove ownership; the competitor stays")
	})

	t.Run("temporary gone, no done entry: nothing to prove, nothing removed", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		room := b5TargetRoom(h, "new-w")
		require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
		final := filepath.Join(room, "memories", "n1.md")
		require.NoError(t, os.WriteFile(final, []byte("SOMEBODY ELSE'S"), 0o644))

		require.NoError(t, k.Undo(context.Background(), h, it),
			"B5-RM-03: a file at the final path without evidence is somebody else's")
		raw, err := os.ReadFile(final)
		require.NoError(t, err)
		require.Equal(t, "SOMEBODY ELSE'S", string(raw))
	})

	t.Run("an unreadable done chunk keeps every path (never a complete undo)", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		final := filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md")

		// corrupt the receipt store: a damaged chunk
		chunks, lerr := h.run.Private.List(it.Receipts + ".done-")
		require.NoError(t, lerr)
		require.NotEmpty(t, chunks)
		require.NoError(t, os.WriteFile(filepath.Join(h.privateDir, chunks[0]), []byte("{not json"), 0o600))

		err := k.Undo(context.Background(), h, it)
		require.Error(t, err, "B5-RM-03: an unreadable chunk makes the undo incomplete, never complete")
		require.ErrorIs(t, err, ErrReceiptChunkDamaged, "the damaged chunk is named, got %v", err)
		_, serr := os.Stat(final)
		require.NoError(t, serr, "every path of the item stays")
	})

	t.Run("a foreign identity temporary is never swept", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		foreign := filepath.Join(b5TargetRoom(h, "new-w"), "memories", ".import-OTHERITEM-1.tmp")
		require.NoError(t, os.WriteFile(foreign, []byte("not ours"), 0o600))

		require.NoError(t, k.Undo(context.Background(), h, it),
			"B5-RM-03: never sweep .import-* names that do not carry this item's Identity")
		_, err := os.Stat(foreign)
		require.NoError(t, err, "the other item's temporary survives")
	})

	t.Run("undo is idempotent and checkpoints undone", func(t *testing.T) {
		h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		before := len(h.checkpoints)

		require.NoError(t, k.Undo(context.Background(), h, it))
		require.NoError(t, k.Undo(context.Background(), h, it), "B5-18: undo is idempotent")
		final := filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md")
		_, err := os.Stat(final)
		require.True(t, errors.Is(err, fs.ErrNotExist))
		require.NotEmpty(t, h.checkpoints[before:], "the undo checkpoints (W6)")
		require.Equal(t, ItemStateUndone, h.checkpoints[len(h.checkpoints)-1].State,
			"B5-RM-03: the undo checkpoints undone, persisted through Host.Checkpoint")
	})
}

// B5-S-23: undo of a merge removes only what the import added; the person's
// own notes stay.
func TestB5UndoMergeRemovesOnlyReceiptedAdditions(t *testing.T) {
	bundleNotes := map[string]string{}
	for i := 1; i <= 12; i++ {
		id := "n" + strconv.Itoa(i)
		bundleNotes["memories/"+id+".md"] = b5Note(id, id, "w", "", "bundle bytes of "+id)
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundleNotes, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	for i := 1; i <= 10; i++ {
		b5WriteFile(t, person, "memories/n"+strconv.Itoa(i)+".md", b5Note("n"+strconv.Itoa(i), "x", "here-w", "", "PERSON"))
	}

	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))

	// an agent edits n12 after the merge wrote it (automatic undo still removes it)
	require.NoError(t, os.WriteFile(filepath.Join(person, "memories", "n12.md"), []byte("EDITED"), 0o600))

	require.NoError(t, k.Undo(context.Background(), h, it))
	for i := 1; i <= 10; i++ {
		raw, err := os.ReadFile(filepath.Join(person, "memories", "n"+strconv.Itoa(i)+".md"))
		require.NoError(t, err)
		require.Equal(t, b5Note("n"+strconv.Itoa(i), "x", "here-w", "", "PERSON"), string(raw),
			"B5-S-23: n%d is byte for byte as before", i)
	}
	for _, gone := range []string{"n11.md", "n12.md"} {
		_, err := os.Stat(filepath.Join(person, "memories", gone))
		require.True(t, errors.Is(err, fs.ErrNotExist), "%s removed (done entry, CA ruling 1)", gone)
	}
}

// ---------------------------------------------------------------------------
// B5-27: Present

// B5-27: Present is state written with every done path in place; an applying
// item is never Present, so an interrupted merge is never read as finished.
func TestB5PresentStates(t *testing.T) {
	notes := map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "new-w"
	k := memoryKind{}

	present, err := k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, present, "B5-27: planned is never Present")

	require.NoError(t, k.Write(context.Background(), h, &it, p))
	present, err = k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.True(t, present, "B5-27: written with every done path in place")

	// one done path goes missing
	require.NoError(t, os.Remove(filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md")))
	present, err = k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, present, "B5-27: every done path must exist")

	// an interrupted merge: applying with the file on disk is still not Present
	it.State = ItemStateApplying
	require.NoError(t, os.WriteFile(filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md"), []byte(b5Note("n1", "One", "w", "", "one")), 0o600))
	present, err = k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, present, "B5-S-27: an item still applying is never Present")
}

// ---------------------------------------------------------------------------
// B5-18: CleanOwned

// B5-18(a) / B5-S-25: CleanOwned removes the whole .omnipus room of an owner
// the import created, with or without a memory element; a missing room is
// already removed.
func TestB5CleanOwnedRemovesWholeRoom(t *testing.T) {
	k := memoryKind{}

	t.Run("a room with notes is emptied entirely", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{}, UndoAutomatic)
		home := filepath.Join(h.home, "agents", "new-w")
		require.NoError(t, os.MkdirAll(filepath.Join(home, "non-room-folder"), 0o755))
		room := b5AgentRoom(t, home)
		b5WriteFile(t, room, "memories/late.md", b5Note("late", "Late", "new-w", "", "written after publication"))
		b5WriteFile(t, room, "retros/2026-03-05/x_retro.md", "# retro\n")
		b5WriteFile(t, room, "counters.jsonl", "x\n")

		cleaner, ok := any(k).(OwnedCleaner)
		require.True(t, ok, "the memory kind implements OwnedCleaner (B5-18, base I7)")
		require.NoError(t, cleaner.CleanOwned(context.Background(), h, ElementRef{Type: ElementTypeAgent, ID: "new-w"}, "new-w", nil))

		_, err := os.Stat(room)
		require.True(t, errors.Is(err, fs.ErrNotExist), "B5-18: the whole .omnipus room is removed, including what the agent wrote since")
		_, err = os.Stat(filepath.Join(home, "non-room-folder"))
		require.NoError(t, err, "only the room is removed, not the owner home")
	})

	t.Run("a missing room is already removed", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{}, UndoAutomatic)
		cleaner, ok := any(k).(OwnedCleaner)
		require.True(t, ok)
		require.NoError(t, cleaner.CleanOwned(context.Background(), h, ElementRef{Type: ElementTypeAgent, ID: "new-w"}, "new-w", nil),
			"B5-18: a missing room counts as removed")
	})

	t.Run("under person undo a late note refuses the cleaner", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{}, UndoPerson)
		home := filepath.Join(h.home, "agents", "new-w")
		room := b5AgentRoom(t, home)
		b5WriteFile(t, room, "memories/n1.md", b5Note("n1", "One", "new-w", "", "approved"))

		// Guard-only fixture (F13), not a claim about a real decide pass:
		// the caller supplies already-approved parts, independently hashed.
		// There is deliberately no Changed call on a fabricated bare item and
		// no baseline recomputed at undo time (inherited U2g).
		parts := UndoParts{"memory:agent:new-w/memories/n1.md": b5SHA(b5Note("n1", "One", "new-w", "", "approved"))}
		b5WriteFile(t, room, "memories/s9.md", b5Note("s9", "Late note", "new-w", "", "written after the decide pass"))

		markCalls := 0
		guard := &UndoGuard{Approved: parts, Marks: UndoMarks{}, Mark: func(map[string]string) error { markCalls++; return nil }}
		cleaner, ok := any(k).(OwnedCleaner)
		require.True(t, ok)
		err := cleaner.CleanOwned(context.Background(), h, ElementRef{Type: ElementTypeAgent, ID: "new-w"}, "new-w", guard)
		require.ErrorIs(t, err, ErrChangedSinceApproval, "B5-28(b): the guard refuses before the first removal")
		require.Zero(t, markCalls, "B5-28: failed check comes before Mark and removal")
		_, serr := os.Stat(filepath.Join(room, "memories", "s9.md"))
		require.NoError(t, serr, "nothing was removed")
		_, serr = os.Stat(filepath.Join(room, "memories", "n1.md"))
		require.NoError(t, serr, "the approved note is intact")
	})
}

// ---------------------------------------------------------------------------
// B5-28: ChangeChecker — parts, scope, guard

// B5-28: one footprint serves Changed, WrittenFingerprint and the guard; parts
// are memory:<owner>/<file> with SHA-256; .index/ and counters.jsonl are
// excluded; the scope of an add is the whole memory tree, of a merge only the
// done paths.
func TestB5ChangedFootprint(t *testing.T) {
	k := memoryKind{}
	notes := map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}
	retros := map[string]string{"retros/2026-03-01/r1_retro.md": "# retro\n"}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, retros)

	t.Run("an unchanged room is not changed and the parts are the files", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it2, _ := b5PlanMemory(t, h, el, p, false)
		it2.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it2, p))

		changed, reason, parts, err := k.Changed(context.Background(), h, it2)
		require.NoError(t, err)
		require.False(t, changed, "B5-28(a): the decide pass approves an unchanged room")
		require.Empty(t, reason)
		require.Len(t, parts, 2, "one part per file: the note and the retrospective")
		// B5-28 names a part memory:<owner>/<room-relative path>. <owner> is
		// the owner ref; the spec does not say whether that ref is the bundle
		// source or the target id, so the owner segment is not pinned to one
		// spelling. The hash is the file in the room (the rewritten note,
		// B5-15), never the bundle bytes.
		b5RequirePart(t, parts, "memories/n1.md", b5SHA(b5ImportedNote("n1", "One", "new-w", "one")))
		b5RequirePart(t, parts, "retros/2026-03-01/r1_retro.md", b5SHA("# retro\n"))
		require.Len(t, it2.WrittenFingerprint, 64, "WrittenFingerprint computed after the last chunk")
	})

	t.Run("a note added after the write is a change", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it2, _ := b5PlanMemory(t, h, el, p, false)
		it2.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it2, p))
		room := b5TargetRoom(h, "new-w")

		// the agent writes a new note (edited since the import)
		b5WriteFile(t, room, "memories/n9.md", b5Note("n9", "New", "new-w", "", "fresh"))
		changed, _, _, err := k.Changed(context.Background(), h, it2)
		require.NoError(t, err)
		require.True(t, changed, "B5-28(a): a note added after the write is a change")
	})

	// B5-28: .index/ and counters.jsonl are derived and excluded from the
	// parts. Isolated on a fresh room whose ONLY extra files are the derived
	// ones — on the import's own room the added note would still dominate.
	t.Run("derived files alone are not a change", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it2, _ := b5PlanMemory(t, h, el, p, false)
		it2.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it2, p))
		room := b5TargetRoom(h, "new-w")

		b5WriteFile(t, room, ".index/cache", "derived bytes")
		b5WriteFile(t, room, "counters.jsonl", "derived counts")
		changed, _, parts, err := k.Changed(context.Background(), h, it2)
		require.NoError(t, err)
		require.False(t, changed, "B5-28: derived files alone are not a change")
		require.Len(t, parts, 2, "B5-28: .index/ and counters.jsonl are excluded from the parts")
	})

	t.Run("an unreadable room is a change (the item is kept)", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		_, it2, _ := b5PlanMemory(t, h, el, p, false)
		it2.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it2, p))
		require.NoError(t, os.Chmod(filepath.Join(b5TargetRoom(h, "new-w"), "memories"), 0o000))
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(b5TargetRoom(h, "new-w"), "memories"), 0o755) })

		changed, _, _, err := k.Changed(context.Background(), h, it2)
		require.NoError(t, err, "B5-28(a): a check error is kept, not a failure")
		require.True(t, changed, "the room cannot be read, so it is changed (kept)")
	})

	t.Run("a merge is scoped to its done paths", func(t *testing.T) {
		bundle := map[string]string{
			"memories/n1.md": b5Note("n1", "One", "w", "", "bundle"),
			"memories/n2.md": b5Note("n2", "Two", "w", "", "bundle"),
		}
		el2, p2 := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundle, nil)
		h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
			b5Targets{"agent:w": "here-w"}, UndoPerson)
		person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
		b5WriteFile(t, person, "memories/n1.md", b5Note("n1", "One", "here-w", "", "PERSON"))

		_, it2, _ := b5PlanMemory(t, h, el2, p2, false)
		it2.OwnerTarget = "here-w"
		it2.Action = ItemActionMerge
		require.NoError(t, k.Write(context.Background(), h, &it2, p2))

		// the person's untouched file is outside the merge's scope
		b5WriteFile(t, person, "memories/n5.md", b5Note("n5", "Five", "here-w", "", "person's own"))
		changed, _, _, err := k.Changed(context.Background(), h, it2)
		require.NoError(t, err)
		require.False(t, changed, "B5-28: a merge's footprint covers only the files of its done chunks")
	})
}

// B5-28(b) / B5-S-32b: under person undo the guard checks, marks and removes
// in one hold; a difference returns ErrChangedSinceApproval with nothing
// removed; the undo's own removals are marks, never edits.
func TestB5GuardChecksMarksThenRemoves(t *testing.T) {
	k := memoryKind{}
	notes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "", "two"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)

	t.Run("an unchanged room removes with marks", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoPerson)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		room := b5TargetRoom(h, "new-w")

		_, _, approved, err := k.Changed(context.Background(), h, it)
		require.NoError(t, err, "the decide pass")
		markedEnds := map[string]string{}
		markCalls := 0
		guard := &UndoGuard{Approved: approved, Marks: UndoMarks{}, Mark: func(ends map[string]string) error {
			markCalls++
			for part, end := range ends {
				require.Contains(t, approved, part, "only approved parts may be marked")
				var rel string
				for _, candidate := range []string{"memories/n1.md", "memories/n2.md"} {
					if strings.HasSuffix(part, "/"+candidate) {
						rel = candidate
					}
				}
				require.NotEmpty(t, rel, "Mark names one of the two expected files")
				raw, readErr := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
				require.NoError(t, readErr, "U2a: %s is still LIVE inside Mark, before its removal", part)
				require.Equal(t, approved[part], b5SHA(string(raw)), "U2a: Mark observes the approved bytes")
				require.NotContains(t, markedEnds, part, "each part marked once")
				markedEnds[part] = end
			}
			return nil
		}}
		h.run.Guard = guard

		require.NoError(t, k.Undo(context.Background(), h, it), "B5-28(b): unchanged parts pass the guard")
		for _, name := range []string{"n1.md", "n2.md"} {
			_, err = os.Stat(filepath.Join(room, "memories", name))
			require.True(t, errors.Is(err, fs.ErrNotExist), "U2a: %s removed only after Mark", name)
		}
		require.Positive(t, markCalls, "the Mark seam was reached")
		require.Len(t, markedEnds, len(approved), "B5-28(b): every approved part was marked before removal")
		for part, end := range markedEnds {
			require.Equal(t, UndoEndAbsent, end, "a removal marks end state absent: %s", part)
		}
	})

	t.Run("a note edited after the decide pass refuses with nothing removed", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoPerson)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		room := b5TargetRoom(h, "new-w")

		_, _, approved, err := k.Changed(context.Background(), h, it)
		require.NoError(t, err)
		// the edit at the seam, after the decisions are persisted
		require.NoError(t, os.WriteFile(filepath.Join(room, "memories", "n2.md"), []byte(b5Note("n2", "Two", "w", "", "EDITED")), 0o600))

		guard := &UndoGuard{Approved: approved, Marks: UndoMarks{}, Mark: func(map[string]string) error { return nil }}
		h.run.Guard = guard
		err = k.Undo(context.Background(), h, it)
		require.ErrorIs(t, err, ErrChangedSinceApproval, "B5-S-32b: the removal returns ErrChangedSinceApproval, got %v", err)
		_, serr := os.Stat(filepath.Join(room, "memories", "n2.md"))
		require.NoError(t, serr, "nothing was removed")
		_, serr = os.Stat(filepath.Join(room, "memories", "n1.md"))
		require.NoError(t, serr, "nothing was removed at all")
		var pce *PartChangedError
		require.ErrorAs(t, err, &pce)
		require.Contains(t, pce.Part, "memories/n2.md", "the guard names the part")
	})

	t.Run("the undo's own marks are its progress, not an edit", func(t *testing.T) {
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoPerson)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		it.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		room := b5TargetRoom(h, "new-w")

		_, _, approved, err := k.Changed(context.Background(), h, it)
		require.NoError(t, err)

		// a stopped undo: n1 was removed and marked; a restart continues
		require.NoError(t, os.Remove(filepath.Join(room, "memories", "n1.md")))
		marks := UndoMarks{}
		for part := range approved {
			if strings.Contains(part, "memories/n1.md") {
				marks[part] = []string{UndoEndAbsent}
			}
		}
		guard := &UndoGuard{Approved: approved, Marks: marks, Mark: func(map[string]string) error { return nil }}
		h.run.Guard = guard

		require.NoError(t, k.Undo(context.Background(), h, it),
			"B5-28(c): a marked absence is this undo's own progress")
		_, err = os.Stat(filepath.Join(room, "memories", "n2.md"))
		require.True(t, errors.Is(err, fs.ErrNotExist), "the rest is removed and the undo completes")

		// the same state with n1 removed but UNMARKED is an outside removal
		h2 := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoPerson)
		_, it2, _ := b5PlanMemory(t, h2, el, p, false)
		it2.OwnerTarget = "new-w"
		require.NoError(t, k.Write(context.Background(), h2, &it2, p))
		room2 := b5TargetRoom(h2, "new-w")
		_, _, approved2, aerr := k.Changed(context.Background(), h2, it2)
		require.NoError(t, aerr)
		require.NoError(t, os.Remove(filepath.Join(room2, "memories", "n1.md"))) // no mark
		guard2 := &UndoGuard{Approved: approved2, Marks: UndoMarks{}, Mark: func(map[string]string) error { return nil }}
		h2.run.Guard = guard2
		err = k.Undo(context.Background(), h2, it2)
		require.ErrorIs(t, err, ErrChangedSinceApproval, "B5-S-32b: an unmarked absence is an outside edit, got %v", err)
		_, serr := os.Stat(filepath.Join(room2, "memories", "n2.md"))
		require.NoError(t, serr, "nothing more is removed; the item and its owner are kept")
	})
}

// F12 / B5-14: an existing agent can have a non-default home. A decoy at
// agents/<id> must neither receive additions nor have its bytes changed.
func TestB5MergeUsesRegisteredCustomHome(t *testing.T) {
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}}, b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	h.homeDirs["here-w"] = filepath.Join(h.home, "custom-homes", "writer")
	resolved, err := h.AgentHomeDir("here-w")
	require.NoError(t, err)
	require.Equal(t, h.homeDirs["here-w"], resolved)
	room := b5AgentRoom(t, resolved)
	decoy := b5AgentRoom(t, filepath.Join(h.home, "agents", "here-w"))
	person := b5Note("n1", "Person", "here-w", "", "CUSTOM person bytes")
	trap := b5Note("n1", "Decoy", "here-w", "", "DEFAULT trap bytes")
	b5WriteFile(t, room, "memories/n1.md", person)
	b5WriteFile(t, decoy, "memories/n1.md", trap)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
		"memories/n1.md": b5Note("n1", "Bundle", "w", "", "different"),
		"memories/n2.md": b5Note("n2", "Two", "w", "", "new"),
	}, nil)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p), "B5-14: resolve the installed home, never a fixed default")
	for rel, want := range map[string]string{"memories/n1.md": person, "memories/n2.md": b5ImportedNote("n2", "Two", "here-w", "new")} {
		raw, readErr := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
		require.NoError(t, readErr)
		require.Equal(t, want, string(raw))
	}
	raw, err := os.ReadFile(filepath.Join(decoy, "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, trap, string(raw), "the stray default home is untouched")
	_, err = os.Stat(filepath.Join(decoy, "memories", "n2.md"))
	require.True(t, errors.Is(err, fs.ErrNotExist), "no addition at the fixed default path")
}

// B5-27/28: do not invent the unspecified sorted-line encoding. Require hex,
// repeatability, input sensitivity, and independently verified per-file parts.
func TestB5FingerprintsDeterministicAndSensitive(t *testing.T) {
	planned, written := make([]string, 0, 3), make([]string, 0, 3) // three fixed body cases below.
	for _, body := range []string{"aaaa", "aaaa", "bbbb"} {        // same-size edit: size-only fingerprints fail.
		h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
		el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
			"memories/n1.md": b5Note("n1", "One", "w", "s1", body),
		}, nil)
		_, it, _ := b5PlanMemory(t, h, el, p, false)
		k := memoryKind{}
		require.Regexp(t, "^[0-9a-f]{64}$", it.Fingerprint, "B5-27: SHA-256, not just length")
		planned = append(planned, it.Fingerprint)
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		require.Regexp(t, "^[0-9a-f]{64}$", it.WrittenFingerprint)
		written = append(written, it.WrittenFingerprint)
		changed, _, parts, err := k.Changed(context.Background(), h, it)
		require.NoError(t, err)
		require.False(t, changed, "the footprint agrees with the just-written evidence")
		require.Len(t, parts, 1)
		b5RequirePart(t, parts, "memories/n1.md", b5SHA(b5ImportedNote("n1", "One", "new-w", body)))
	}
	require.Equal(t, planned[0], planned[1], "same planned paths and bytes -> same Fingerprint, despite fresh identity")
	require.NotEqual(t, planned[0], planned[2], "changed file bytes -> different plan fingerprint")
	require.Equal(t, written[0], written[1], "same verified parts -> same WrittenFingerprint")
	require.NotEqual(t, written[0], written[2], "different verified part hash -> different WrittenFingerprint")
}

// B5-RM-01/02 and CA ruling 67: Replace follows exactly the memory Merge
// rule; work-file overwrites in ruling 66 do not extend to memory.
func TestB5ReplacePreservesPersonBytes(t *testing.T) {
	h := b5ImportHost(t, "replace", map[string]Decision{"agent:w": {Action: ItemActionReplace, TargetID: "here-w"}}, b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	person := b5Note("n1", "Person", "here-w", "person-session", "PERSON replacement must not touch these bytes")
	b5WriteFile(t, room, "memories/n1.md", person)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
		"memories/n1.md": b5Note("n1", "Bundle", "w", "s1", "different bundle bytes"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "added"),
	}, nil)
	kp, it, log := b5PlanMemory(t, h, el, p, false)
	require.Len(t, kp.Rows, 1)
	require.Equal(t, RowActionMerge, kp.Rows[0].Action, "owner Replace -> memory Merge preview")
	require.Equal(t, ItemActionMerge, it.Action, "owner Replace -> memory Merge journal")
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	raw, err := os.ReadFile(filepath.Join(room, "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, person, string(raw), "Replace keeps the WHOLE person note byte for byte")
	raw, err = os.ReadFile(filepath.Join(room, "memories", "n2.md"))
	require.NoError(t, err)
	require.Equal(t, b5ImportedNote("n2", "Two", "here-w", "added"), string(raw))
	done, err := log.Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"memories/n2.md"}, done)
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, RowActionMerge, row.Action)
	require.Equal(t, "agent:w", row.Owner)
	require.Equal(t, 1, row.Counts["kept_yours"])
	require.Equal(t, []string{"memories/n1.md"}, b5WarningOf(t, warns, "memory_kept_yours").Items)
}

// B5-S-21 (4 Dec amendment) pins the all-zero sentence; ruling 67 caps the
// path list, not the kept_yours count. This supplements, not replaces, n=1.
func TestB5MergeSixtyKeptResult(t *testing.T) {
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}}, b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	notes := map[string]string{}
	for i := 1; i <= 60; i++ {
		id := "n" + strconv.Itoa(i)
		notes["memories/"+id+".md"] = b5Note(id, id, "w", "", "bundle")
		b5WriteFile(t, room, "memories/"+id+".md", b5Note(id, id, "here-w", "", "person"))
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	_, it, log := b5PlanMemory(t, h, el, p, false)
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	require.Equal(t, ItemStateUnchanged, it.State)
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, 60, row.Counts["kept_yours"])
	require.Equal(t, []string{"Added: nothing. Kept as they were here: 60."}, row.Details, "B5-S-21: exact zero-parts sentence")
	w := b5WarningOf(t, warns, "memory_kept_yours")
	require.NotEmpty(t, w.Items, "B5-RM-02: kept paths are listed")
	require.LessOrEqual(t, len(w.Items), 50, "ruling 67: at most 50 paths, with 60 kept")
	seen := map[string]bool{}
	for _, rel := range w.Items {
		require.Contains(t, notes, rel, "only actual kept paths")
		require.False(t, seen[rel], "distinct kept path %s", rel)
		seen[rel] = true
	}
	done, err := log.Completed()
	require.NoError(t, err)
	require.Empty(t, done)
}

// U2a / B5-28: a failed mark must leave every live file intact.
func TestB5GuardMarkFailureRemovesNothing(t *testing.T) {
	h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoPerson)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "", "two"),
	}, nil)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	changed, _, approved, err := k.Changed(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, changed)
	require.Len(t, approved, 2)
	markFailure := errors.New("test: persisted Mark write failed")
	calls := 0
	h.run.Guard = &UndoGuard{Approved: approved, Marks: UndoMarks{}, Mark: func(map[string]string) error {
		calls++
		return markFailure
	}}
	err = k.Undo(context.Background(), h, it)
	require.ErrorIs(t, err, markFailure, "U2a: failed Mark is returned, never ignored")
	require.Equal(t, 1, calls, "stop at the failed Mark")
	for name, want := range map[string]string{"n1": "one", "n2": "two"} {
		raw, err := os.ReadFile(filepath.Join(b5TargetRoom(h, "new-w"), "memories", name+".md"))
		require.NoError(t, err, "no file removed after a failed Mark")
		title := "One"
		if name == "n2" {
			title = "Two"
		}
		require.Equal(t, b5ImportedNote(name, title, "new-w", want), string(raw))
	}
}

// U2/U2g and B5-28: the real decide/act loop must not invent a missing
// owner baseline from the live memory it is about to remove.
func TestB5PersonUndoMissingBaselineKeepsOwner(t *testing.T) {
	h := b5ImportHost(t, "new", nil, b5Targets{"workspace:studio": "new-studio"}, UndoPerson)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeWorkspace, ID: "studio"},
		map[string]string{"memories/n1.md": b5Note("n1", "One", "writer", "", "keep this note")}, nil)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))
	owner := JournalItem{Ref: "workspace:studio", Kind: ElementTypeWorkspace, Target: "new-studio",
		Action: ItemActionAdd, State: ItemStateWritten, Phase: PhaseWorkspace}
	loop := NewImportLoop(h, []ItemKind{workspaceKind{}, memoryKind{}}, p, []JournalItem{owner, it}, func(items []JournalItem) error {
		return WriteJournal(h.home, JournalFile{State: JournalRollingBack, Version: JournalVersionItems, UndoPolicy: UndoPerson, Items: items})
	})
	note := filepath.Join(h.home, "workspaces", "new-studio", ".omnipus", "memories", "n1.md")
	before, err := os.ReadFile(note)
	require.NoError(t, err)
	require.Empty(t, loop.DecidePerson(context.Background()))
	for _, kept := range loop.Items() {
		require.Equal(t, ItemStateKept, kept.State, "B5-28: missing owner baseline keeps both owner and memory")
		require.Equal(t, UndoKeptFinalStateMissing, kept.KeptReason, "U2g: final_state_not_recorded")
		require.Nil(t, kept.Baseline, "never synthesize a baseline at undo time")
		require.Nil(t, kept.Approved, "no destructive call is approved")
	}
	require.Empty(t, loop.UndoPerson(context.Background()))
	after, err := os.ReadFile(note)
	require.NoError(t, err)
	require.Equal(t, before, after, "the shared note and its owner folder survive")
}

// B5-RM-03 / DB5-5 1,9: the real collector persists the uncertain name,
// and two new loops read it from disk rather than sharing the old loop state.
func TestB5RollbackListsUnverifiedAdditionAndRestarts(t *testing.T) {
	h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"},
		map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}, nil)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.State = ItemStateApplying
	room := b5TargetRoom(h, "new-w")
	require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
	tmp, final := b5CrashState(t, h, it, 1, room, "uncertain temporary bytes", false)
	items := []JournalItem{it}
	want := []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 1)}
	for start := 0; start < 3; start++ {
		loop := b5MemoryLoop(t, h, items)
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }), "pass %d: not incomplete", start)
		require.Equal(t, want, loop.UnverifiedAdditions(), "pass %d: exact path-only listing", start)
		raw, err := os.ReadFile(tmp)
		require.NoError(t, err)
		require.Equal(t, "uncertain temporary bytes", string(raw), "pass %d: kept, never deleted", start)
		_, err = os.Stat(final)
		require.True(t, errors.Is(err, fs.ErrNotExist))
		journal, err := os.ReadFile(filepath.Join(h.home, "authorM-undo-items.json"))
		require.NoError(t, err)
		require.NotContains(t, string(journal), "uncertain temporary bytes", "B5-19: no payload in the journal")
		require.NoError(t, json.Unmarshal(journal, &items))
		require.Len(t, items, 1)
		require.Equal(t, ItemStateUndone, items[0].State)
		require.Equal(t, []string{"memories/" + b5TmpName(it, 1)}, items[0].Unverified)
	}
}

// Rulings 66/67: Replace is add-only for memory, never an overwrite. The
// generated wire conversion and real Undo row are covered in the gateway test
// TestB5MemoryRowsNeverAdvertiseOverwritesOnWire, not a copied converter here.
func TestB5ReplaceWireRowNeverAdvertisesOverwrites(t *testing.T) {
	h := b5ImportHost(t, "replace", map[string]Decision{"agent:w": {Action: ItemActionReplace, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"},
		map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "bundle one"),
			"memories/n2.md": b5Note("n2", "Two", "w", "", "bundle two")}, nil)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	b5WriteFile(t, room, "memories/n1.md", "person's existing bytes")
	kp, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))
	row, _ := b5ResultOf(t, memoryKind{}, h, it)
	for _, r := range []ItemRow{kp.Rows[0], row} {
		require.Equal(t, ItemActionMerge, r.Action)
		require.Empty(t, r.Overwrites)
		require.Zero(t, r.OverwriteCount, "ruling 67: memory never advertises overwritten files")
	}
	raw, err := os.ReadFile(filepath.Join(room, "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, "person's existing bytes", string(raw))
}

// b5CountReceiptReads observes only the private-storage I/O edge. It neither
// replaces the kind's Result nor the loop's warning/rollback decision.
type b5CountReceiptReads struct {
	PrivateStore
	plans map[string]int
}

func (s *b5CountReceiptReads) Open(name string) (io.ReadCloser, error) {
	if strings.HasSuffix(name, ".plan") {
		s.plans[name]++
	}
	return s.PrivateStore.Open(name)
}

// Ruling 67: the real memory Result fails on damaged evidence after the
// durable commit; ImportLoop reports a safe warning once and never undoes it.
func TestB5ResultPostCommitFailureIsWarning(t *testing.T) {
	h := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"},
		map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "one")}, nil)
	kp, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))
	require.NoError(t, WriteJournal(h.home, JournalFile{State: JournalDone, Version: JournalVersionItems, Items: []JournalItem{it}}))
	committed, err := ReadJournal(h.home)
	require.NoError(t, err)
	require.Equal(t, JournalDone, committed.State, "real durable commit precedes result reporting")
	require.NoError(t, os.WriteFile(filepath.Join(h.privateDir, it.Receipts+".plan"), []byte("CANARY_DAMAGED_RESULT"), 0o600))
	reads := &b5CountReceiptReads{PrivateStore: h.run.Private, plans: map[string]int{}}
	h.run.Private = reads
	loop := b5MemoryLoop(t, h, committed.Items)
	rows, warnings, causes := loop.Results(context.Background(), kp.Rows)
	require.Equal(t, map[string]int{it.Receipts + ".plan": 1}, reads.plans, "one real Result read per journal item")
	require.Len(t, causes, 1, "the read error is not silently discarded")
	require.Equal(t, []Warning{{Code: WarnResultUnavailable, Ref: it.Ref, Items: []string{it.Target},
		Message: "The import is complete, but this item's result could not be read; the list shows the plan."}}, warnings)
	require.Equal(t, []ItemRow{ResultRow(kp.Rows[0], it)}, rows, "the fallback is the preview in result form")
	require.NotContains(t, warnings[0].Message, "CANARY_DAMAGED_RESULT", "no raw storage error in the result; full warning shape pinned above")
	require.Equal(t, committed.Items, loop.Items(), "a result failure never changes item states")
	stillCommitted, err := ReadJournal(h.home)
	require.NoError(t, err)
	require.Equal(t, committed, stillCommitted, "no rollback or journal mutation")
	raw, err := os.ReadFile(filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, b5ImportedNote("n1", "One", "new-w", "one"), string(raw), "the committed addition survives")
}
