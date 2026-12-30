package omnpkg

// kind_memory_red_test.go — the B5 RED suite, export side (epic #1094, slice
// B5; spec-b5-memory.md B5-01…B5-11, B5-19, B5-25, B5-26, datasets DB5-1,
// DB5-2, DB5-3 rows 2/3/5, scenarios B5-S-01…S-11). Written from the spec
// against the 305def82d interface stubs: every test here must fail on
// 305def82d and pass only when BE2 builds the export half to the spec.
//
// Oracle: expected values below are derived from the spec (requirements and
// dataset rows cited in each test), never from the implementation. Platform
// seam tests (change during copy, leaf swap, FIFO) live in
// kind_memory_red_unix_test.go (linux || darwin): the no-follow leaf open and
// its injection hook exist only there.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
)

// ---------------------------------------------------------------------------
// fixtures

// b5Note renders a memory note the way the live writer leaves it (spec M1:
// front matter id, title, type, tags, confidence, status, supersedes, author,
// born_in, then the body).
func b5Note(id, title, author, bornIn, body string) string {
	return "---\n" +
		"id: " + id + "\n" +
		"title: " + title + "\n" +
		"type: fact\n" +
		"tags: []\n" +
		"confidence: 0.900000\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"author: " + author + "\n" +
		"born_in: " + bornIn + "\n" +
		"---\n\n" + body
}

// b5WriteFile writes raw to rel under room (the room's .omnipus folder).
func b5WriteFile(t *testing.T, room, rel, raw string) {
	t.Helper()
	p := filepath.Join(room, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(raw), 0o644))
}

// b5AgentRoom creates the default agent home and its empty room; returns the
// room path (<home>/.omnipus).
func b5AgentRoom(t *testing.T, home string) string {
	t.Helper()
	room := filepath.Join(home, ".omnipus")
	require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
	return room
}

// b5WorkspaceRoom creates the shared room of workspace id under home
// (spec M1b: $OMNIPUS_HOME/workspaces/<ws>/.omnipus with memories/ and
// carry-forward/); returns the room path.
func b5WorkspaceRoom(t *testing.T, home, id string) string {
	t.Helper()
	room := filepath.Join(home, "workspaces", id, ".omnipus")
	require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(room, "carry-forward"), 0o700))
	return room
}

// b5Payload is a map PayloadSource for Check (the DB5-2 bundle shape).
type b5Payload map[string][]byte

func (p b5Payload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(strings.NewReader(string(raw))), nil
}

func (p b5Payload) Size(path string) (int64, bool) {
	raw, ok := p[path]
	return int64(len(raw)), ok
}

func (p b5Payload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	return out
}

// b5Targets is a map TargetLookup.
type b5Targets map[string]string

func (b b5Targets) TargetOf(ref string) (string, bool) { id, ok := b[ref]; return id, ok }

// b5Host is the internal fake Host for the B5 tests: a temporary home, map
// agent records and home dirs, a real DirStore private folder and a recording
// Checkpoint.
type b5Host struct {
	home        string
	privateDir  string
	records     map[string][]byte
	homeDirs    map[string]string
	run         *RunContext
	checkpoints []JournalItem
}

var _ Host = (*b5Host)(nil)

func newB5Host(t *testing.T) *b5Host {
	t.Helper()
	privateDir := filepath.Join(t.TempDir(), "private")
	store, err := OpenDirStore(privateDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	h := &b5Host{
		home:       t.TempDir(),
		privateDir: privateDir,
		records:    map[string][]byte{},
		homeDirs:   map[string]string{},
	}
	h.run = &RunContext{Op: RunOpExport, Private: store, Targets: b5Targets{}}
	t.Cleanup(func() { EndRunCaptures(h.run) })
	return h
}

// b5Agent records agent id with name and its default home <home>/agents/<id>.
func (h *b5Host) b5Agent(t *testing.T, id, name string) {
	t.Helper()
	h.records[id] = []byte(`{"id":"` + id + `","name":"` + name + `"}`)
	h.homeDirs[id] = filepath.Join(h.home, "agents", id)
}

func (h *b5Host) Home() string       { return h.home }
func (h *b5Host) ConfigPath() string { return filepath.Join(h.home, "config.json") }
func (h *b5Host) Actor() string      { return "b5-test" }

func (h *b5Host) RunningConfig() *config.Config { return &config.Config{} }

func (h *b5Host) UpdateConfig(fn func(*config.Config) error) (WriteResult, error) {
	cfg := &config.Config{}
	if err := fn(cfg); err != nil {
		return WriteResult{Persistence: PersistenceNone}, err
	}
	return WriteResult{Persistence: PersistenceDone}, nil
}

func (h *b5Host) ReconcileMCP() error                  { return nil }
func (h *b5Host) CredentialNames() ([]string, error)   { return nil, nil }
func (h *b5Host) CredentialInUse(string) (bool, error) { return false, nil }

func (h *b5Host) DeleteCredentials([]string) (WriteResult, error) {
	return WriteResult{Persistence: PersistenceDone}, nil
}

func (h *b5Host) RemoveSkillGrants(string) (WriteResult, error) {
	return WriteResult{Persistence: PersistenceDone}, nil
}

func (h *b5Host) AgentRecord(id string) ([]byte, error) {
	raw, ok := h.records[id]
	if !ok {
		return nil, newErr(CodeAgentNotFound, "agent_id", id)
	}
	return raw, nil
}

func (h *b5Host) AgentHomeDir(id string) (string, error) {
	dir, ok := h.homeDirs[id]
	if !ok {
		return "", newErr(CodeAgentNotFound, "agent_id", id)
	}
	return dir, nil
}

func (h *b5Host) IsBuiltinSkill(string) bool  { return false }
func (h *b5Host) IsCoreAgent(string) bool     { return false }
func (h *b5Host) Workspaces() WorkspaceAccess { return nil }
func (h *b5Host) Agents() AgentAccess         { return nil }
func (h *b5Host) Run() *RunContext            { return h.run }

func (h *b5Host) Checkpoint(it *JournalItem) error {
	h.checkpoints = append(h.checkpoints, *it)
	return nil
}

// b5Selection returns a selection whose travelling agents are ids.
func b5Selection(ids ...string) *ResolvedSelection {
	items := make([]ResolvedItem, 0, len(ids))
	agentIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		items = append(items, ResolvedItem{Ref: ElementRef{Type: ElementTypeAgent, ID: id}})
		agentIDs = append(agentIDs, id)
	}
	return &ResolvedSelection{Items: items, AgentIDs: agentIDs}
}

// b5LeftOutOf returns the left-out row with reason reason (the kind emits one
// row per owner and reason, B5-05).
func b5LeftOutOf(t *testing.T, kc KindCapture, reason string) LeftOutItem {
	t.Helper()
	for _, lo := range kc.LeftOut {
		if lo.Reason == reason {
			return lo
		}
	}
	t.Fatalf("no left-out row with reason %q in %+v", reason, kc.LeftOut)
	return LeftOutItem{}
}

// b5CaptureBytes returns every captured byte of the element's files.
func b5CaptureBytes(t *testing.T, el BundleElement) string {
	t.Helper()
	var b strings.Builder
	for _, f := range el.Files {
		r, err := f.Open()
		require.NoError(t, err)
		raw, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		b.Write(raw)
	}
	return b.String()
}

// b5CountingPrivateStore observes every private-store operation, including a
// transient Create/Open/Remove before the run ends, not only the final List.
type b5CountingPrivateStore struct {
	PrivateStore
	mu      sync.Mutex
	creates []string
	opens   []string
	removes []string
}

type b5PrivateOps struct {
	creates []string
	opens   []string
	removes []string
}

func (s *b5CountingPrivateStore) Create(name string) (io.WriteCloser, error) {
	s.mu.Lock()
	s.creates = append(s.creates, name)
	s.mu.Unlock()
	return s.PrivateStore.Create(name)
}

func (s *b5CountingPrivateStore) Open(name string) (io.ReadCloser, error) {
	s.mu.Lock()
	s.opens = append(s.opens, name)
	s.mu.Unlock()
	return s.PrivateStore.Open(name)
}

func (s *b5CountingPrivateStore) Remove(name string) error {
	s.mu.Lock()
	s.removes = append(s.removes, name)
	s.mu.Unlock()
	return s.PrivateStore.Remove(name)
}

func (s *b5CountingPrivateStore) snapshot() b5PrivateOps {
	s.mu.Lock()
	defer s.mu.Unlock()
	return b5PrivateOps{
		creates: append([]string(nil), s.creates...),
		opens:   append([]string(nil), s.opens...),
		removes: append([]string(nil), s.removes...),
	}
}

// ---------------------------------------------------------------------------
// B5-01 Owned

// B5-01: with memory in types, an agent or workspace owner gets the owned ref
// agent_memory:<owner ref>; without memory, nothing; a non-owner gets no ref.
func TestB5OwnedAddsMemoryRefForAgentAndWorkspace(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)

	got, err := k.Owned(h, ElementRef{Type: ElementTypeAgent, ID: "w1"}, []string{IncludeMemory})
	require.NoError(t, err, "B5-01: memory in types adds the owned ref for an agent")
	require.Equal(t, []ElementRef{{Type: ElementTypeAgentMemory, ID: "agent:w1"}}, got)

	got, err = k.Owned(h, ElementRef{Type: ElementTypeWorkspace, ID: "ws9"}, []string{IncludeMemory})
	require.NoError(t, err, "B5-01: memory in types adds the owned ref for a workspace (CA Q-B6-2 A)")
	require.Equal(t, []ElementRef{{Type: ElementTypeAgentMemory, ID: "workspace:ws9"}}, got)

	got, err = k.Owned(h, ElementRef{Type: ElementTypeAgent, ID: "w1"}, []string{IncludeKnowledge})
	require.NoError(t, err, "B5-01: without memory no memory element is built")
	require.Empty(t, got)

	got, err = k.Owned(h, ElementRef{Type: ElementTypeAgent, ID: "w1"}, nil)
	require.NoError(t, err)
	require.Empty(t, got)

	got, err = k.Owned(h, ElementRef{Type: ElementTypeSkill, ID: "s1"}, []string{IncludeMemory})
	require.NoError(t, err, "B5-01: the Owned row names no error for a non-owner type; the sibling kinds answer nil, nil (kind_work_files.go::Owned)")
	require.Empty(t, got, "B5-01: memory is owned by agent and workspace only; a skill gets no memory ref")
}

// ---------------------------------------------------------------------------
// B5-03 / B5-06: what is collected

// DB5-1 row 1: a room that does not exist is an empty room — the review row
// says "No saved notes", no element, no disclosure (edge case "Memory ticked,
// owner has no room").
func TestB5CollectRoomlessOwnerIsNoSavedNotes(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-06: an owner without a room is reviewed, not refused")
	require.Empty(t, kc.Elements, "B5-07: no element for a roomless owner")
	require.Empty(t, kc.Disclosures, "B5-09: absent with zero files")
	require.Empty(t, kc.LeftOut)
	require.Len(t, kc.Rows, 1, "B5-06: present for every chosen owner")
	row := kc.Rows[0]
	require.Equal(t, "agent_memory:agent:w1", row.Ref)
	require.Equal(t, ElementTypeAgentMemory, row.Kind)
	require.Equal(t, "Memory", row.KindLabel, "B5-06: name Memory")
	require.Equal(t, RowActionExport, row.Action)
	require.Equal(t, "agent:w1", row.Owner)
	require.Equal(t, "Memory", row.Name)
	require.Equal(t, map[string]int{"notes": 0, "retrospectives": 0, "summaries": 0},
		row.Counts, "B5-06: counts carry all three parts, zero present")
	require.Equal(t, []string{"No saved notes"}, row.Details, "screen text: all zero")
	require.Equal(t, int64(0), row.Bytes)
	require.Equal(t, 0, row.FileCount)
}

// DB5-1 row 3 / B5-S-03: three notes and one retrospective travel in order
// notes by name, then retrospectives by path, byte for byte, with the review
// row and the memory_copied disclosure.
func TestB5CollectNotesThenRetrospectivesInOrder(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	// written on disk in a shuffled order: the bundle order comes from the
	// names, not from the listing.
	b5WriteFile(t, room, "memories/n3.md", b5Note("n3", "Three", "w1", "s3", "body three"))
	b5WriteFile(t, room, "memories/n1.md", b5Note("n1", "One", "w1", "s1", "body one"))
	b5WriteFile(t, room, "memories/n2.md", b5Note("n2", "Two", "w1", "s2", "body two [[n1]]"))
	b5WriteFile(t, room, "retros/2026-11-30/s1_retro.md", "# Retro\n\nRetrospective text.\n")
	b5WriteFile(t, room, "counters.jsonl", "CANARY_COUNTERS\n")
	b5WriteFile(t, room, ".index/bleve/store", "CANARY_INDEX\n")

	owner := ElementRef{Type: ElementTypeAgent, ID: "w1"}
	prefix := memoryOwnerDir(owner)
	wantFiles := []string{
		prefix + "memories/n1.md",
		prefix + "memories/n2.md",
		prefix + "memories/n3.md",
		prefix + "retros/2026-11-30/s1_retro.md",
	}
	var wantTotal int64
	for _, p := range wantFiles {
		rel := strings.TrimPrefix(p, prefix)
		st, err := os.Stat(filepath.Join(room, filepath.FromSlash(rel)))
		require.NoError(t, err)
		wantTotal += st.Size()
	}

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(owner)})
	require.NoError(t, err, "B5-S-03: the review of Writer with Memory succeeds")
	require.Len(t, kc.Elements, 1, "B5-07: one element per owner with at least one file")
	el := kc.Elements[0].Element
	require.Equal(t, ElementTypeAgentMemory, el.Type)
	require.Equal(t, 1, el.Schema)
	require.Equal(t, "agent:w1", el.SourceID, "B5-07: source_id is the owner ref")
	require.Equal(t, "agent_memory:agent:w1", el.Ref, "B5-07: ref is agent_memory:<source_id>")
	require.Equal(t, "agent:w1", el.Owner, "B5-07: owner is the owner ref")
	require.Equal(t, "Writer", el.Name, "B5-07: name is the owner's name")
	require.Equal(t, wantFiles, el.Files, "B5-07: notes by name, then retrospectives by path (D5-1 layout)")
	require.Equal(t, wantTotal, el.Bytes, "B5-07: bytes is the sum of the files")

	capturedPaths := make([]string, 0, len(kc.Elements[0].Files))
	for _, f := range kc.Elements[0].Files {
		capturedPaths = append(capturedPaths, f.Path)
	}
	require.Len(t, kc.Elements[0].Files, len(wantFiles), "B5-07: no absent or duplicate capture may bypass the byte checks")
	require.ElementsMatch(t, wantFiles, capturedPaths, "B5-07: captured paths equal manifest paths exactly")
	for _, f := range kc.Elements[0].Files {
		rel := strings.TrimPrefix(f.Path, prefix)
		src, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
		require.NoError(t, err)
		r, err := f.Open()
		require.NoError(t, err)
		raw, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		require.Equal(t, string(src), string(raw), "B5-S-03: %s copied byte for byte", f.Path)
		require.Equal(t, int64(len(src)), f.Size, "BundleFile.Size matches the captured bytes")
		require.Equal(t, b5SHA(string(raw)), f.SHA256, "BASE-07: SHA-256 independently hashes captured bytes, not a 64-character placeholder")
		require.Contains(t, []int64{0o644, 0o755}, f.Mode, "BASE-07: bundle modes are restricted to 0644/0755")
	}

	row := kc.Rows[0]
	require.Equal(t, map[string]int{"notes": 3, "retrospectives": 1, "summaries": 0}, row.Counts)
	require.Equal(t, 4, row.FileCount)
	require.Equal(t, wantTotal, row.Bytes)
	require.Len(t, row.Details, 1, "B5-06: details is one plain line")
	require.Contains(t, row.Details[0], "3 saved notes", "screen text: review row detail")
	require.Contains(t, row.Details[0], "1 retrospective", "screen text: singular for 1")
	require.NotContains(t, row.Details[0], "summaries",
		"screen text: zero parts are left out of the sentence (the counts map still carries summaries: 0)")

	require.Len(t, kc.Disclosures, 1, "B5-09: one disclosure when memory travels")
	require.Equal(t, "memory_copied", kc.Disclosures[0].Code)
	require.Equal(t, []string{"agent_memory:agent:w1"}, kc.Disclosures[0].Refs,
		"B5-09: refs are the memory refs with at least one file")

	require.Empty(t, kc.LeftOut, "nothing is rejected in a clean room")
}

// DB5-1 row 12 / B5-09: retrospective-only and summary-only rooms still
// disclose (also retrospective-only or summary-only).
func TestB5CollectPartialRoomStillDiscloses(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	agentRoom := b5AgentRoom(t, h.homeDirs["w1"])
	b5WriteFile(t, agentRoom, "retros/2026-01-05/r1_retro.md", "# Retro\n")
	b5WriteFile(t, agentRoom, "counters.jsonl", "x\n")

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 1, "the retrospective travels alone")
	require.Len(t, kc.Disclosures, 1, "B5-09: retrospective-only still discloses")
	require.Equal(t, map[string]int{"notes": 0, "retrospectives": 1, "summaries": 0}, kc.Rows[0].Counts)

	h2 := newB5Host(t)
	h2.b5Agent(t, "w1", "Writer")
	h2.run.Selection = b5Selection("w1") // B5-26: a summary travels only with its agent.
	wsRoom := b5WorkspaceRoom(t, h2.home, "studio")
	b5WriteFile(t, wsRoom, "carry-forward/w1.md", "End-of-chat summary of Writer.\n")
	kc2, err := k.Collect(context.Background(), h2, []ElementRef{memoryRef(ElementRef{Type: ElementTypeWorkspace, ID: "studio"})})
	require.NoError(t, err)
	require.Len(t, kc2.Elements, 1)
	require.Len(t, kc2.Elements[0].Files, 1, "the summary travels alone")
	require.Len(t, kc2.Disclosures, 1, "B5-09: summary-only still discloses")
}

// ---------------------------------------------------------------------------
// B5-04: rejected memory files

// DB5-1 row 4 / B5-08: a note exactly at the per-file cap travels; one byte
// more is left out too_large and never blocks the export (founder Q2 A).
func TestB5CollectFileCapBoundary(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])

	exact := b5Note("exact", "At the cap", "w1", "s1", "")
	exact += strings.Repeat("x", int(CapMemoryFileBytes)-len(exact))
	require.Len(t, exact, int(CapMemoryFileBytes), "fixture: exactly the cap")
	b5WriteFile(t, room, "memories/exact.md", exact)

	over := b5Note("big", "Over the cap", "w1", "s2", "")
	over += strings.Repeat("x", int(CapMemoryFileBytes)-len(over)+1)
	b5WriteFile(t, room, "memories/big.md", over)

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-04: one oversize note never blocks the export")
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 1, "only the at-cap note travels")
	require.Contains(t, kc.Elements[0].Files[0].Path, "memories/exact.md")

	lo := b5LeftOutOf(t, kc, "too_large")
	require.Equal(t, "agent_memory:agent:w1", lo.Ref, "B5-05: one row per owner and reason")
	require.Equal(t, ElementTypeAgentMemory, lo.Type)
	require.Equal(t, []string{"memories/big.md"}, lo.Items, "listed by room-relative path, never by content")
	require.NotContains(t, lo.Message, "Over the cap", "no note text ever travels in a row")
}

// DB5-1 rows 5 and 6 / B5-04: name and format rejections are listed
// wrong_format by room-relative path; the rule order is name before read.
func TestB5CollectNoteNameAndFormatRejections(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])

	b5WriteFile(t, room, "memories/keep.md", b5Note("keep", "Keep", "w1", "s1", "b")) // the one good note
	b5WriteFile(t, room, "memories/nofm.md", "no front matter at all\n")
	b5WriteFile(t, room, "memories/mismatch.md", b5Note("other", "Mismatched id", "w1", "s2", "b"))
	b5WriteFile(t, room, "memories/with space.md", b5Note("with space", "Space", "w1", "s3", "b"))
	b5WriteFile(t, room, "memories/-lead.md", b5Note("-lead", "Leading dash", "w1", "s4", "b"))

	id128 := "a" + strings.Repeat("b", 127)
	id129 := id128 + "c"
	b5WriteFile(t, room, "memories/a.md", b5Note("a", "One char", "w1", "s5", "b"))
	b5WriteFile(t, room, "memories/"+id128+".md", b5Note(id128, "128", "w1", "s6", "b"))
	b5WriteFile(t, room, "memories/"+id129+".md", b5Note(id129, "129", "w1", "s7", "b"))

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-04: rejected notes never block the export")
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 3, "keep.md and the 1- and 128-character ids travel (DB5-1 row 6)")
	paths := make([]string, 0, len(kc.Elements[0].Files))
	for _, f := range kc.Elements[0].Files {
		paths = append(paths, strings.TrimPrefix(f.Path, memoryOwnerDir(ElementRef{Type: ElementTypeAgent, ID: "w1"})))
	}
	require.ElementsMatch(t, []string{
		"memories/keep.md", "memories/a.md",
		"memories/" + id128 + ".md",
	}, paths, "B5-04/DB5-1 row 6: ids of 1 and 128 characters travel")

	lo := b5LeftOutOf(t, kc, "wrong_format")
	require.ElementsMatch(t, []string{
		"memories/nofm.md", "memories/mismatch.md",
		"memories/with space.md", "memories/-lead.md",
		"memories/" + id129 + ".md",
	}, lo.Items, "B5-04/DB5-1 row 6: an id of 129 characters is rejected, listed by room-relative path")
	require.Equal(t, "agent_memory:agent:w1", lo.Ref)
}

// DB5-1 rows 7 and 8 / B5-04: retrospective folders are calendar dates and
// retro names allow 200 characters before _retro.md, not 201.
func TestB5CollectRetroDateAndNameBoundaries(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])

	b5WriteFile(t, room, "retros/2024-02-29/leap_retro.md", "# Leap day retro\n") // a real calendar date
	b5WriteFile(t, room, "retros/2025-02-29/bad_retro.md", "# Not a leap year\n")
	b5WriteFile(t, room, "retros/latest/s_retro.md", "# Not a date\n")

	name200 := "s" + strings.Repeat("x", 199)
	name201 := name200 + "y"
	b5WriteFile(t, room, "retros/2026-03-01/"+name200+"_retro.md", "# 200 characters travel\n")
	b5WriteFile(t, room, "retros/2026-03-01/"+name201+"_retro.md", "# 201 do not\n")

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1)
	rel := make([]string, 0, len(kc.Elements[0].Files))
	for _, f := range kc.Elements[0].Files {
		rel = append(rel, strings.TrimPrefix(f.Path, memoryOwnerDir(ElementRef{Type: ElementTypeAgent, ID: "w1"})))
	}
	require.Equal(t, []string{
		"retros/2024-02-29/leap_retro.md",
		"retros/2026-03-01/" + name200 + "_retro.md",
	}, rel, "B5-04: 2024-02-29 and the 200-character name travel")

	lo := b5LeftOutOf(t, kc, "wrong_format")
	require.ElementsMatch(t, []string{
		"retros/2025-02-29/bad_retro.md",
		"retros/latest/s_retro.md",
		"retros/2026-03-01/" + name201 + "_retro.md",
	}, lo.Items, "B5-04: an invalid date folder and a 201-character name are wrong_format, listed by path")
}

// DB5-1 row 20 / B5-05: a left-out row carries at most 50 items and the
// message gives the total when over 50; two same-name retros in different
// (invalid) date folders are distinct paths in the same row.
func TestB5CollectLeftOutItemsBoundedAtFifty(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])

	b5WriteFile(t, room, "memories/good.md", b5Note("good", "Good", "w1", "s1", "b"))
	// 60 candidates that really fail B5-04 (wrong_format). The two s_retro.md
	// sit in invalid date folders that sort first, so the 50-item cap still
	// shows both paths (DB5-1 row 20: same name, distinct paths). The other
	// 58 are over the 200-character retro-name limit, in a later invalid day.
	stem201 := "r" + strings.Repeat("x", 200) // 201 characters before _retro.md
	rejected := map[string]bool{
		"retros/2026-13-01/s_retro.md": true,
		"retros/2026-13-02/s_retro.md": true,
	}
	b5WriteFile(t, room, "retros/2026-13-01/s_retro.md", "# bad month\n")
	b5WriteFile(t, room, "retros/2026-13-02/s_retro.md", "# bad month again\n")
	for i := 0; i < 58; i++ {
		rel := "retros/2026-14-01/" + stem201 + strconv.Itoa(i) + "_retro.md"
		rejected[rel] = true
		b5WriteFile(t, room, rel, "# over the pattern limit\n")
	}

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1, "the good note still travels: a rejected file never blocks the export")
	lo := b5LeftOutOf(t, kc, "wrong_format")
	require.Len(t, lo.Items, 50, "B5-05: at most 50 items per row")
	require.Contains(t, lo.Message, "and 10 more",
		"B5-05/DB5-1 row 20: the message gives the total (60 rejected: 50 listed and 10 more)")
	seen := map[string]bool{}
	for _, it := range lo.Items {
		seen[it] = true
		require.True(t, rejected[it], "listed by room-relative path among the rejected candidates: %s", it)
	}
	require.Len(t, seen, 50, "the listed paths are distinct (no name collapsing)")
	require.Contains(t, lo.Items, "retros/2026-13-01/s_retro.md",
		"DB5-1 row 20: the two s_retro.md in different days stay distinct paths")
	require.Contains(t, lo.Items, "retros/2026-13-02/s_retro.md",
		"DB5-1 row 20: the second day's s_retro.md is listed too, not collapsed to the name")
}

// ---------------------------------------------------------------------------
// B5-03 / B5-19: what is never memory

// DB5-1 row 10 / B5-S-05: .index/, counters.jsonl, other names and sub-folders
// of memories/ never travel, are never listed and are never opened (canaries).
func TestB5CollectNeverMemoryEntries(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	b5WriteFile(t, room, "memories/n1.md", b5Note("n1", "One", "w1", "s1", "body CANARY_NOTE_BODY"))
	b5WriteFile(t, room, ".index/bleve/store", "CANARY_INDEX")
	b5WriteFile(t, room, "counters.jsonl", "CANARY_COUNTERS")
	b5WriteFile(t, room, "memories/sub/x.md", "CANARY_SUB")
	b5WriteFile(t, room, "memories/notes.txt", "CANARY_TXT")
	b5WriteFile(t, room, "stray.md", "CANARY_SIBLING")

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 1, "B5-03: only the note travels")
	payload := b5CaptureBytes(t, kc.Elements[0])
	for _, canary := range []string{"CANARY_INDEX", "CANARY_COUNTERS", "CANARY_SUB", "CANARY_TXT", "CANARY_SIBLING"} {
		require.NotContains(t, payload, canary, "B5-03/B5-19: %s was never opened", canary)
	}
	require.Contains(t, payload, "CANARY_NOTE_BODY",
		"DB5-3 row 1: positive control — the travelling note's body does reach the payload, so this capture can see a leak")
	require.Empty(t, kc.LeftOut, "B5-03: never memory is never listed, silently documented")
	require.Equal(t, map[string]int{"notes": 1, "retrospectives": 0, "summaries": 0}, kc.Rows[0].Counts)
}

// DB5-1 row 9 / B5-S-06: a leaf link is listed link by room-relative path and
// its target is never opened (B5-19: credentials behind a room link).
func TestB5CollectLeafLinkListedNeverOpened(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	b5WriteFile(t, room, "memories/good1.md", b5Note("good1", "One", "w1", "s1", "b"))
	b5WriteFile(t, room, "memories/good2.md", b5Note("good2", "Two", "w1", "s2", "b"))
	cred := filepath.Join(h.home, "credentials.json")
	require.NoError(t, os.WriteFile(cred, []byte("CANARY_CRED_VAULT"), 0o600))
	require.NoError(t, os.Symlink(cred, filepath.Join(room, "memories", "link.md")))

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-04: one damaged note never blocks the export (founder Q2 A)")
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 2, "the two good notes travel")

	lo := b5LeftOutOf(t, kc, "link")
	require.Equal(t, []string{"memories/link.md"}, lo.Items, "listed by room-relative path")
	require.Equal(t, "Links in the memory of Writer are not included: memories/link.md.",
		lo.Message, "screen text: left out link")
	require.NotContains(t, b5CaptureBytes(t, kc.Elements[0]), "CANARY_CRED_VAULT",
		"B5-19: the link target is never opened")
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 0, "summaries": 0}, kc.Rows[0].Counts,
		"B5-S-06: the row counts the good notes")
}

// DB5-1 row 15 / B5-S-31 static form: the room itself or a memory folder that
// is a link is listed link and nothing under it is read.
func TestB5CollectLinkedRoomOrFolderIsListedLink(t *testing.T) {
	k := memoryKind{}

	t.Run("the room .omnipus is a link", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		home := h.homeDirs["w1"]
		other := b5AgentRoom(t, filepath.Join(h.home, "elsewhere")) // another room
		b5WriteFile(t, other, "memories/secret.md", b5Note("secret", "Secret", "w1", "s9", "CANARY_OTHER_ROOM"))
		require.NoError(t, os.MkdirAll(home, 0o755))
		require.NoError(t, os.Symlink(other, filepath.Join(home, ".omnipus")))

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err, "B5-02: a link room is a listed rejection, not a refusal")
		require.Empty(t, kc.Elements, "B5-02: nothing of the owner is read, so nothing of the other room travels")
		lo := b5LeftOutOf(t, kc, "link")
		require.Equal(t, []string{".omnipus"}, lo.Items, "B5-02: the row names .omnipus")
	})

	t.Run("the memories folder is a link", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		outside := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.md"), []byte("CANARY_OUTSIDE"), 0o644))
		require.NoError(t, os.Remove(filepath.Join(room, "memories")))
		require.NoError(t, os.Symlink(outside, filepath.Join(room, "memories")))

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err)
		require.Empty(t, kc.Elements, "B5-02: a link folder is not read")
		lo := b5LeftOutOf(t, kc, "link")
		require.Equal(t, []string{"memories"}, lo.Items, "listed with its room-relative path")
	})
}

// DB5-1 row 19 / B5-S-08: a room folder that exists but cannot be listed
// refuses the export — an apparently successful empty export is not allowed.
func TestB5CollectUnreadableNotesFolderRefuses(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	require.NoError(t, os.Chmod(filepath.Join(room, "memories"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(room, "memories"), 0o755) })

	_, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.Error(t, err, "B5-25: leaving a file out is allowed, an empty export of an unreadable room is not")
	require.Equal(t, CodeMemoryNotExportable, CodeOf(err), "B5-25: 422 memory_not_exportable, got %v", err)
	var pe *PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, MemoryReasonFolderUnreadable, pe.Detail["reason"], "details.reason: folder_unreadable")
	require.Equal(t, "agent:w1", pe.Detail["owner"], "details.owner is the owner ref")
}

// ---------------------------------------------------------------------------
// B5-26: workspace owner

// DB5-1 row 21 / B5-S-10: a workspace's shared notes travel, summaries only
// for agents that travel; a summary of another agent is listed
// agent_not_in_bundle by agent name.
func TestB5CollectWorkspaceSharedRoom(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	h.run.Selection = b5Selection("w1") // Old does not travel

	wsRoom := b5WorkspaceRoom(t, h.home, "studio")
	b5WriteFile(t, wsRoom, "memories/s1.md", b5Note("s1", "Shared one", "w1", "", "shared one"))
	b5WriteFile(t, wsRoom, "memories/s2.md", b5Note("s2", "Shared two", "w1", "", "shared two"))
	b5WriteFile(t, wsRoom, "carry-forward/w1.md", "End-of-chat summary of Writer.\nCANARY_SUMMARY\n")
	b5WriteFile(t, wsRoom, "carry-forward/old.md", "Summary of Old.\n")

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeWorkspace, ID: "studio"})})
	require.NoError(t, err, "B5-26: a chosen workspace's shared room travels")
	require.Len(t, kc.Elements, 1)
	el := kc.Elements[0].Element
	require.Equal(t, "workspace:studio", el.SourceID)
	require.Equal(t, "agent_memory:workspace:studio", el.Ref)
	require.Equal(t, "workspace:studio", el.Owner)
	prefix := memoryOwnerDir(ElementRef{Type: ElementTypeWorkspace, ID: "studio"})
	require.Equal(t, []string{
		prefix + "memories/s1.md",
		prefix + "memories/s2.md",
		prefix + "carry-forward/w1.md",
	}, el.Files, "B5-07: notes by name, then summaries by name; no retrospectives in a workspace element")

	lo := b5LeftOutOf(t, kc, "agent_not_in_bundle")
	require.Equal(t, []string{"old"}, lo.Items, "B5-04: listed by agent name, not by file")
	require.NotContains(t, b5CaptureBytes(t, kc.Elements[0]), "Summary of Old",
		"B5-26: the non-travelling agent's summary never travels")

	require.Len(t, kc.Disclosures, 1)
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 0, "summaries": 1}, kc.Rows[0].Counts)
}

// B5-26: an agent export without its workspace carries no workspace memory.
func TestB5CollectAgentOwnerReadsOnlyItsOwnRoom(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	h.run.Selection = b5Selection("w1")

	agentRoom := b5AgentRoom(t, h.homeDirs["w1"])
	b5WriteFile(t, agentRoom, "memories/private.md", b5Note("private", "Private", "w1", "s1", "private"))
	wsRoom := b5WorkspaceRoom(t, h.home, "studio")
	b5WriteFile(t, wsRoom, "memories/shared.md", b5Note("shared", "Shared", "w1", "", "shared"))

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 1, "only the agent's private room is read")
	require.Contains(t, kc.Elements[0].Files[0].Path, "memories/private.md")
}

// ---------------------------------------------------------------------------
// B5-10 / B5-11: the reader rules (Check), dataset DB5-2

// b5MemoryElement builds a memory element over payload files.
func b5MemoryElement(p b5Payload, owner ElementRef, files map[string]string) ManifestElement {
	el := ManifestElement{
		Type:     ElementTypeAgentMemory,
		Schema:   1,
		Ref:      refText(memoryRef(owner)),
		SourceID: refText(owner),
		Owner:    refText(owner),
		Name:     "Memory",
	}
	prefix := memoryOwnerDir(owner)
	for rel, body := range files {
		path := prefix + rel
		p[path] = []byte(body)
		el.Files = append(el.Files, path)
		el.Bytes += int64(len(body))
	}
	return el
}

// B5-S-11 / DB5-2: the memory Check rules. The base's dangling-owner,
// owner-not-allowed and duplicate-ref refusals are the base reader's (BE1);
// these tests pin the memory kind's own rules on top of them.
func TestB5CheckRules(t *testing.T) {
	k := memoryKind{}
	owner := ElementRef{Type: ElementTypeAgent, ID: "a"}
	other := ElementRef{Type: ElementTypeAgent, ID: "b"}
	good := b5Note("n1", "One", "a", "s1", "body")
	m := &Manifest{Elements: []ManifestElement{
		{Type: ElementTypeAgent, Ref: "agent:a", SourceID: "a", Schema: 1},
		{Type: ElementTypeAgent, Ref: "agent:b", SourceID: "b", Schema: 1},
	}}

	t.Run("valid agent element", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": good})
		require.NoError(t, k.Check(el, m, p), "B5-10/B5-11: a well-formed memory element passes")
	})

	t.Run("valid workspace element with a summary of a travelling agent", func(t *testing.T) {
		p := b5Payload{}
		ws := ElementRef{Type: ElementTypeWorkspace, ID: "studio"}
		wm := &Manifest{Elements: []ManifestElement{
			{Type: ElementTypeWorkspace, Ref: "workspace:studio", SourceID: "studio", Schema: 1},
			{Type: ElementTypeAgent, Ref: "agent:w1", SourceID: "w1", Schema: 1},
		}}
		el := b5MemoryElement(p, ws, map[string]string{
			"memories/s1.md":      b5Note("s1", "Shared", "w1", "", "shared"),
			"carry-forward/w1.md": "End-of-chat summary.\n",
		})
		require.NoError(t, k.Check(el, wm, p), "B5-10: summaries are valid for a workspace element")
	})

	t.Run("schema 2 is too new", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": good})
		el.Schema = 2
		require.Equal(t, CodeElementSchemaTooNew, CodeOf(k.Check(el, m, p)), "B5-10")
	})

	t.Run("source_id must equal owner", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": good})
		el.SourceID = "agent:b" // owner stays agent:a; both agents are in the bundle
		err := k.Check(el, m, p)
		require.Equal(t, CodeManifestMismatch, CodeOf(err), "B5-10, got %v", err)
		var pe *PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, ManifestReasonOwnerMismatch, pe.Detail["reason"], "R-B5-3: reason owner_mismatch")
	})

	t.Run("a file of another owner's folder is unsafe", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": good})
		otherPath := memoryOwnerDir(other) + "memories/x.md"
		p[otherPath] = []byte("x")
		el.Files = append(el.Files, otherPath)
		err := k.Check(el, m, p)
		require.Equal(t, CodeUnsafePath, CodeOf(err), "B5-S-11, got %v", err)
		var pe *PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, otherPath, pe.Detail["file"], "details.file")
	})

	t.Run("retrospectives are agents only", func(t *testing.T) {
		p := b5Payload{}
		ws := ElementRef{Type: ElementTypeWorkspace, ID: "studio"}
		wm := &Manifest{Elements: []ManifestElement{
			{Type: ElementTypeWorkspace, Ref: "workspace:studio", SourceID: "studio", Schema: 1},
		}}
		el := b5MemoryElement(p, ws, map[string]string{
			"retros/2026-01-01/r_retro.md": "# retro\n",
		})
		require.Equal(t, CodeUnsafePath, CodeOf(k.Check(el, wm, p)), "B5-S-11: a retros/ file in a workspace element")
	})

	t.Run("carry-forward is workspaces only", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{
			"carry-forward/w1.md": "summary\n",
		})
		require.Equal(t, CodeUnsafePath, CodeOf(k.Check(el, m, p)), "B5-10: summaries are not in an agent element")
	})

	t.Run("outside the memory layout", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": good})
		deep := memoryOwnerDir(owner) + "memories/sub/deep.md"
		p[deep] = []byte("x")
		el.Files = append(el.Files, deep)
		require.Equal(t, CodeUnsafePath, CodeOf(k.Check(el, m, p)),
			"B5-10: sub-folders of memories/ are not in the D5-1 layout")
	})

	t.Run("note names per B5-04", func(t *testing.T) {
		for _, name := range []string{"-lead.md", "with space.md", "CON.md", "a:b.md"} {
			p := b5Payload{}
			el := b5MemoryElement(p, owner, map[string]string{"memories/" + name: good})
			err := k.Check(el, m, p)
			require.Equal(t, CodeInvalidElement, CodeOf(err), "B5-11: %s, got %v", name, err)
			var pe *PackageError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, ElementTypeAgentMemory, pe.Detail["element_type"], "details.element_type")
			require.Equal(t, "agent_memory:agent:a", pe.Detail["element"], "details.element is the memory ref")
			require.NotEmpty(t, pe.Detail["file"], "details.file")
		}
	})

	t.Run("note id rules", func(t *testing.T) {
		for _, tc := range []struct{ name, id string }{
			{"traversal", "../x"},
			{"slash", "a/b"},
			{"empty", ""},
			{"too long", strings.Repeat("a", 129)},
		} {
			p := b5Payload{}
			el := b5MemoryElement(p, owner, map[string]string{"memories/bad.md": b5Note(tc.id, "Bad", "a", "s1", "b")})
			require.Equal(t, CodeInvalidElement, CodeOf(k.Check(el, m, p)),
				"B5-11: note id %s (%s) is invalid_element", tc.id, tc.name)
		}
	})

	t.Run("note id must equal its file name", func(t *testing.T) {
		p := b5Payload{}
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": b5Note("other", "Other", "a", "s1", "b")})
		require.Equal(t, CodeInvalidElement, CodeOf(k.Check(el, m, p)), "B5-11: the parsed id must equal the file name")
	})

	t.Run("summary for an agent not in the bundle", func(t *testing.T) {
		p := b5Payload{}
		ws := ElementRef{Type: ElementTypeWorkspace, ID: "studio"}
		wm := &Manifest{Elements: []ManifestElement{
			{Type: ElementTypeWorkspace, Ref: "workspace:studio", SourceID: "studio", Schema: 1},
			{Type: ElementTypeAgent, Ref: "agent:a", SourceID: "a", Schema: 1},
			{Type: ElementTypeAgent, Ref: "agent:b", SourceID: "b", Schema: 1},
		}}
		el := b5MemoryElement(p, ws, map[string]string{"carry-forward/z.md": "Summary of Z.\n"})
		err := k.Check(el, wm, p)
		require.Equal(t, CodeInvalidElement, CodeOf(err), "B5-S-11: valid workspace layout; only agent z is missing")
		var pe *PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "agent_memory:workspace:studio", pe.Detail["element"])
		require.Equal(t, memoryOwnerDir(ws)+"carry-forward/z.md", pe.Detail["file"])
	})

	t.Run("file over the memory cap", func(t *testing.T) {
		p := b5Payload{}
		big := strings.Repeat("x", int(CapMemoryFileBytes)+1)
		el := b5MemoryElement(p, owner, map[string]string{"memories/big.md": big})
		require.Equal(t, CodePackageTooLarge, CodeOf(k.Check(el, m, p)),
			"B5-11: cap+1 is package_too_large, limit per BE2's table")
	})

	t.Run("malformed confidence still parses", func(t *testing.T) {
		logPath := b5LogCapture(t)
		p := b5Payload{}
		odd := strings.Replace(good, "confidence: 0.900000", "confidence: CANARY_CONF", 1)
		el := b5MemoryElement(p, owner, map[string]string{"memories/n1.md": odd})
		require.NoError(t, k.Check(el, m, p), "edge case: malformed confidence travels; the live parser accepts it")
		raw, err := os.ReadFile(logPath)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "CANARY_CONF", "B5-19: Check never logs malformed values or scanner errors")
	})
}

// b5LogCapture tests its instrument before trusting an empty log. File logging
// is process-wide; no B5 test is parallel. The two paths prevent the deliberate
// control canary from contaminating the behavior-under-test capture.
func b5LogCapture(t *testing.T) string {
	t.Helper()
	control := filepath.Join(t.TempDir(), "control.log")
	capture := filepath.Join(t.TempDir(), "behavior.log")
	oldLevel := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	// Close the sink before TempDir cleanup, including on Windows.
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(oldLevel) })
	require.NoError(t, logger.EnableFileLogging(control))
	logger.WarnCF("b5-positive-control", "test instrument", map[string]any{"value": "CANARY_CONF"})
	raw, err := os.ReadFile(control)
	require.NoError(t, err)
	require.Contains(t, string(raw), "CANARY_CONF", "DB5-3 row 7: same log capture can detect a value leak")
	logger.DisableFileLogging()
	require.NoError(t, logger.EnableFileLogging(capture))
	return capture
}

// B5-19 specifies an in-process issue, not a wire format. Pin its entire
// field set and values without adding serialization tags to production code.
func b5RequireIssueShape(t *testing.T, issues []memrooms.ParseIssue) {
	t.Helper()
	typ := reflect.TypeOf(memrooms.ParseIssue{})
	names := make([]string, 0, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		names = append(names, typ.Field(i).Name+" "+typ.Field(i).Type.String())
	}
	require.Equal(t, []string{"Key string", "Reason string"}, names, "no field can carry a value or raw error")
	require.Equal(t, []memrooms.ParseIssue{{Key: "confidence", Reason: "not_a_number"}}, issues)
}

// B5-11/B5-19/B5-T11: parser failures expose only keys and fixed reasons;
// a working positive-control sink must stay silent on every quiet-parser path.
func TestB5QuietParserContract(t *testing.T) {
	t.Run("malformed confidence is accepted with value-free issue", func(t *testing.T) {
		logPath := b5LogCapture(t)
		raw := strings.Replace(b5Note("n1", "One", "w", "s1", "CANARY_NOTE_BODY"),
			"confidence: 0.900000", "confidence: CANARY_CONF", 1)
		got, issues, err := memrooms.ParseMemoryFileQuiet([]byte(raw))
		require.NoError(t, err, "B5-04: malformed confidence still travels")
		require.Equal(t, memrooms.MemoryFile{Frontmatter: memrooms.MemoryFrontmatter{
			ID: "n1", Title: "One", Type: memrooms.MemoryTypeFact, Tags: []string{},
			Confidence: 0, Status: memrooms.MemoryStatusActive, Author: "w", BornIn: "s1",
		}, Body: "CANARY_NOTE_BODY"}, got)
		require.Equal(t, []memrooms.ParseIssue{{Key: "confidence", Reason: "not_a_number"}}, issues)
		b5RequireIssueShape(t, issues)
		logged, readErr := os.ReadFile(logPath)
		require.NoError(t, readErr)
		require.Empty(t, logged, "the quiet parser emits no log, not even a sanitized warning")
	})

	t.Run("scanner error is value-free and quiet", func(t *testing.T) {
		logPath := b5LogCapture(t)
		// The pinned bufio.Scanner documentation sets MaxScanTokenSize to
		// 64 KiB; the unbounded line below is one byte over that limit.
		raw := "---\nid: n1\nconfidence: CANARY_CONF\n" + strings.Repeat("x", bufio.MaxScanTokenSize+1) + "\n---\nCANARY_NOTE_BODY"
		got, issues, err := memrooms.ParseMemoryFileQuiet([]byte(raw))
		require.ErrorIs(t, err, memrooms.ErrMemoryLineTooLong)
		require.EqualError(t, err, "memrooms: memory file front matter line too long")
		require.Equal(t, memrooms.MemoryFile{}, got, "failed parse returns no partial memory")
		b5RequireIssueShape(t, issues)
		require.NotContains(t, err.Error(), "CANARY_CONF")
		require.NotContains(t, err.Error(), "bufio.Scanner", "no scanner error text leaks out")
		logged, readErr := os.ReadFile(logPath)
		require.NoError(t, readErr)
		require.Empty(t, logged, "scanner failure must not log either content or raw error")
	})

	for _, raw := range []string{"CANARY_CONF", "---\nid: CANARY_CONF\n"} {
		t.Run("missing delimiter "+strconv.Itoa(len(raw)), func(t *testing.T) {
			logPath := b5LogCapture(t)
			got, issues, err := memrooms.ParseMemoryFileQuiet([]byte(raw))
			require.ErrorIs(t, err, memrooms.ErrMemoryNoFrontMatter)
			require.Equal(t, memrooms.MemoryFile{}, got)
			require.Empty(t, issues)
			logged, readErr := os.ReadFile(logPath)
			require.NoError(t, readErr)
			require.Empty(t, logged)
		})
	}
}

// #1094 FR-16/FR-22 and the capture contract (spec-large-files-jobs.md
// DLJ-3): a wrong-format note is rejected before it is captured, so it uses
// neither the 8 MiB in-memory capture budget nor the run's private store.
func TestB5CollectWrongFormatNoteUsesNoCaptureBudgetOrPrivateStore(t *testing.T) {
	const capBytes = int(CapMemoryFileBytes)
	atCap := func(id string, n int) string {
		base := b5Note(id, "Fill "+strconv.Itoa(n), "w1", "s"+strconv.Itoa(n), "")
		pad := capBytes - len(base)
		require.GreaterOrEqual(t, pad, 0, "fixture: the note header fits under the cap")
		raw := base + strings.Repeat("x\n", pad/2) + strings.Repeat("x", pad%2)
		require.Len(t, raw, capBytes, "fixture: one at-cap valid note")
		return raw
	}

	t.Run("rejected note uses no capture or private store", func(t *testing.T) {
		k := memoryKind{}
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		var wantUsed int64
		wantPaths := make([]string, 0, 8)
		for i := 1; i <= 7; i++ {
			id := "fill-" + strconv.Itoa(i)
			raw := atCap(id, i)
			b5WriteFile(t, room, "memories/"+id+".md", raw)
			wantUsed += int64(len(raw))
			wantPaths = append(wantPaths, "omnipus/memory/agent/w1/memories/"+id+".md")
		}
		b5WriteFile(t, room, "memories/malformed.md", "no front matter at all\n")
		const nextID = "z-next"
		nextRaw := atCap(nextID, 8)
		b5WriteFile(t, room, "memories/"+nextID+".md", nextRaw)
		wantUsed += int64(len(nextRaw))
		wantPaths = append(wantPaths, "omnipus/memory/agent/w1/memories/"+nextID+".md")

		counted := &b5CountingPrivateStore{PrivateStore: h.run.Private}
		h.run.Private = counted
		malformedOpens := 0
		restoreOpen := SetBeforeLeafOpenForTest(func(rel string) {
			if rel == "memories/malformed.md" {
				malformedOpens++
			}
		})
		t.Cleanup(restoreOpen)

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err, "B5-04: a wrong-format note never blocks the export")
		bad := b5LeftOutOf(t, kc, "wrong_format")
		require.Equal(t, []string{"memories/malformed.md"}, bad.Items, "the malformed note is listed by room-relative path")
		require.Equal(t, 1, malformedOpens, "B5-25: the unchanged malformed note is read once, never reopened")
		require.Len(t, kc.Elements, 1)
		gotPaths := make([]string, 0, len(kc.Elements[0].Files))
		for _, f := range kc.Elements[0].Files {
			gotPaths = append(gotPaths, f.Path)
		}
		require.Equal(t, wantPaths, gotPaths, "the seven fill notes and the note after the malformed one travel")
		run, err := captureRunFor(h.run)
		require.NoError(t, err)
		require.Equal(t, wantUsed, run.memUsed(), "the malformed note must not consume the capture memory budget")
		ops := counted.snapshot()
		require.Empty(t, ops.creates, "the malformed note must not create any private-store capture, even transiently")
		require.Empty(t, ops.opens, "the malformed note must not reopen any private-store capture, even transiently")
		require.Empty(t, ops.removes, "the malformed note must not leave or remove a private-store capture")
		names, err := h.run.Private.List("")
		require.NoError(t, err)
		require.Empty(t, names, "the malformed note must not create a private-store capture")
	})

	t.Run("positive control observes a valid spill", func(t *testing.T) {
		k := memoryKind{}
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		wantPaths := make([]string, 0, 9)
		wantRaw := make(map[string]string, 9)
		for i := 1; i <= 9; i++ {
			id := "spill-" + strconv.Itoa(i)
			raw := atCap(id, i)
			b5WriteFile(t, room, "memories/"+id+".md", raw)
			path := "omnipus/memory/agent/w1/memories/" + id + ".md"
			wantPaths = append(wantPaths, path)
			wantRaw[path] = raw
		}

		counted := &b5CountingPrivateStore{PrivateStore: h.run.Private}
		h.run.Private = counted

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err)
		require.Len(t, kc.Elements, 1)
		gotPaths := make([]string, 0, len(kc.Elements[0].Files))
		for _, f := range kc.Elements[0].Files {
			gotPaths = append(gotPaths, f.Path)
		}
		require.Equal(t, wantPaths, gotPaths, "all nine valid at-cap notes travel")
		run, err := captureRunFor(h.run)
		require.NoError(t, err)
		require.Equal(t, int64(8*capBytes), run.memUsed(), "the in-memory budget holds eight at-cap notes")
		names, err := h.run.Private.List("")
		require.NoError(t, err)
		require.Equal(t, []string{"capture-1"}, names, "the ninth valid note spills to the private store")
		ops := counted.snapshot()
		require.Equal(t, []string{"capture-1"}, ops.creates, "positive control: the counting store observes the real spill Create")
		require.Empty(t, ops.opens, "the spilled capture has not been opened yet")
		require.Empty(t, ops.removes, "the valid spill is not removed")

		for _, f := range kc.Elements[0].Files {
			r, openErr := f.Open()
			require.NoError(t, openErr)
			raw, readErr := io.ReadAll(r)
			require.NoError(t, readErr)
			require.NoError(t, r.Close())
			require.Equal(t, wantRaw[f.Path], string(raw), "captured bytes of %s", f.Path)
		}
		ops = counted.snapshot()
		require.Equal(t, []string{"capture-1"}, ops.opens, "positive control: the counting store observes the real spill Open")
		names, err = h.run.Private.List("")
		require.NoError(t, err)
		require.Equal(t, []string{"capture-1"}, names)
	})
}

// #1094 FR-22 row 28: unreadable built-in memory is left out by name with the
// real reason and does not stop the backup; healthy memory in the same
// collection still travels.
func TestB5CollectUnreadableBuiltInMemoryIsLeftOutAndHealthyMemoryTravels(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "mia", "Mia")
	h.b5Agent(t, "w1", "Writer")
	miaRoom := filepath.Join(h.homeDirs["mia"], ".omnipus")
	require.NoError(t, os.MkdirAll(miaRoom, 0o755))
	const obstructing = "Synthetic file obstructing the built-in memory folder.\n"
	b5WriteFile(t, miaRoom, "memories", obstructing)
	_, err := os.ReadDir(filepath.Join(miaRoom, "memories"))
	require.Error(t, err, "fixture: the built-in memory folder cannot be listed even as root")

	writerRoom := b5AgentRoom(t, h.homeDirs["w1"])
	healthy := b5Note("keep", "Keep", "w1", "s1", "Healthy note body.\n")
	b5WriteFile(t, writerRoom, "memories/keep.md", healthy)

	kc, err := k.Collect(context.Background(), h, []ElementRef{
		memoryRef(ElementRef{Type: ElementTypeAgent, ID: "mia"}),
		memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"}),
	})
	require.NoError(t, err, "FR-22: unreadable built-in memory must not stop the backup")
	var unreadable *LeftOutItem
	for i := range kc.LeftOut {
		if kc.LeftOut[i].Ref == "agent_memory:agent:mia" {
			unreadable = &kc.LeftOut[i]
		}
	}
	require.NotNil(t, unreadable, "the unreadable built-in memory must be left out explicitly")
	require.Equal(t, ElementTypeAgentMemory, unreadable.Type)
	require.Equal(t, "agent:mia", unreadable.SourceID)
	require.Equal(t, CheckUnreadable, unreadable.Reason)
	require.Equal(t, []string{"Memory of Mia"}, unreadable.Items)
	require.Regexp(t, `(?i)\b(read\w*|list\w*|access\w*)\b`, unreadable.Message)
	require.NotContains(t, unreadable.Message, obstructing)

	require.Len(t, kc.Elements, 1, "healthy writer memory still travels")
	el := kc.Elements[0]
	require.Equal(t, "agent_memory:agent:w1", el.Element.Ref)
	require.Equal(t, "agent:w1", el.Element.Owner)
	require.Len(t, el.Files, 1)
	require.Contains(t, el.Files[0].Path, "memories/keep.md")
	require.Equal(t, healthy, b5CaptureBytes(t, el))
}

// B5-19 / DB5-3: this internal companion checks actual capture metadata and
// quiet Check. TestB5HMemorySideChannels owns the whole-engine Linux open
// watchers; gateway TestB5GatewayMemorySideChannels owns real HTTP/audit/undo.
// Payload absence is deliberately NOT used as a claim about file opens.
func TestB5CompleteSideChannelAndOpenWatcher(t *testing.T) {
	logPath := b5LogCapture(t)
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	note := strings.Replace(b5Note("n1", "CANARY_NOTE_TITLE", "w1", "s1", "CANARY_NOTE_BODY"),
		"confidence: 0.900000", "confidence: CANARY_CONF", 1)
	b5WriteFile(t, room, "memories/n1.md", note)
	b5WriteFile(t, room, "retros/2026-12-05/day_retro.md", "CANARY_RETRO\n")
	k := memoryKind{}
	capture, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err)
	require.Len(t, capture.Elements, 1)
	require.Len(t, capture.Rows, 1)
	require.Equal(t, map[string]int{"notes": 1, "retrospectives": 1, "summaries": 0}, capture.Rows[0].Counts)
	require.Equal(t, 2, capture.Rows[0].FileCount)
	require.Len(t, capture.Disclosures, 1)
	require.Equal(t, "memory_copied", capture.Disclosures[0].Code)
	require.Equal(t, []string{"agent_memory:agent:w1"}, capture.Disclosures[0].Refs)
	payload := b5Payload{}
	for _, file := range capture.Elements[0].Files {
		r, openErr := file.Open()
		require.NoError(t, openErr)
		body, readErr := io.ReadAll(r)
		require.NoError(t, readErr)
		require.NoError(t, r.Close())
		payload[file.Path] = body
	}
	manifest := &Manifest{Elements: []ManifestElement{
		{Type: ElementTypeAgent, Ref: "agent:w1", SourceID: "w1", Schema: 1}, capture.Elements[0].Element,
	}}
	require.NoError(t, k.Check(capture.Elements[0].Element, manifest, payload), "real Check accepts malformed confidence quietly")
	metadata, err := json.Marshal([]any{capture.Rows, capture.Disclosures, capture.LeftOut, capture.NeedsSecret, manifest})
	require.NoError(t, err)
	for _, canary := range []string{"CANARY_NOTE_TITLE", "CANARY_NOTE_BODY", "CANARY_CONF", "CANARY_RETRO"} {
		require.Contains(t, b5CaptureBytes(t, capture.Elements[0]), canary, "disclosed payload must really carry every canary")
		require.NotContains(t, string(metadata), canary, "no free text in real metadata")
		require.NotContains(t, string(fileBytesB5(t, logPath)), canary, "no free text in native logs")
		control, marshalErr := json.Marshal(map[string]string{"accidental_value": canary})
		require.NoError(t, marshalErr)
		require.Contains(t, string(control), canary, "same byte scanner detects a deliberate leak")
	}
}

func fileBytesB5(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}
