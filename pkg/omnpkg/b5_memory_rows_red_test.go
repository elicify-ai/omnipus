package omnpkg_test

// C-4 RED: spec-b5-memory.md B5-01..09, B5-25/26, DB5-1 and T01/T02;
// CA rulings 55/62/83/85/86 override the old empty Catalog and "Memory" name.
// Expectations were derived before reading any memory-kind implementation.
// This pack does not claim the full platform/open-watcher coverage of T01.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b5RowsKind(t *testing.T) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf("agent_memory")
	if !ok {
		t.Fatal("BLOCKED: memory kind not implemented — required by B5-T01 and CA ruling 85")
	}
	return k
}

func b5RowsAgent(t *testing.T, h *fakeHost, id, name, home string) {
	t.Helper()
	ac := config.AgentConfig{ID: id, Name: name, Type: "custom", Home: home}
	h.Config.Agents.List = append(h.Config.Agents.List, ac)
	raw, err := json.Marshal(ac)
	require.NoError(t, err)
	h.Records[id] = raw
	if home == "" {
		home = filepath.Join(h.Home(), "agents", id)
	}
	h.HomeDirs[id] = home
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, agentstore.New(h.Home()).Create(id, &ac))
}

// The owner, host and on-disk records are real fixture inputs; only Host's
// application services are fake. No capture function or memory parser is replaced.
func b5RowsHost(t *testing.T, ownerType, id string) (*fakeHost, omnpkg.ElementRef, string) {
	t.Helper()
	h := newFakeHost(t)
	h.RunCtx.Op = omnpkg.RunOpReview
	t.Cleanup(func() { omnpkg.EndRunCaptures(h.RunCtx) })
	owner := omnpkg.ElementRef{Type: ownerType, ID: id}
	ownerRef := ownerType + ":" + id
	ownerHome := filepath.Join(h.Home(), "agents", id)
	var agents []string
	if ownerType == "agent" {
		b5RowsAgent(t, h, id, "Writer", "")
		agents = []string{id}
	} else {
		require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{
			ID: id, Name: "Acme", Status: "active", CoreTeam: []string{},
		}))
		ownerHome = filepath.Join(h.Home(), "workspaces", id)
		require.NoError(t, os.MkdirAll(ownerHome, 0o700))
	}
	h.RunCtx.Selection = &omnpkg.ResolvedSelection{
		AgentIDs: agents,
		Items: []omnpkg.ResolvedItem{
			{Ref: owner, Root: true},
			{Ref: omnpkg.ElementRef{Type: "agent_memory", ID: ownerRef}, Owner: ownerRef},
		},
	}
	return h, owner, filepath.Join(ownerHome, ".omnipus")
}

func b5RowsPut(t *testing.T, room, rel, raw string) {
	t.Helper()
	p := filepath.Join(room, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(raw), 0o600))
}

func b5RowsNote(id string) string {
	// B5 M1: literal front matter, not serialized by the code under test.
	return "---\nid: " + id + "\ntitle: A saved fact\ntype: fact\ntags: []\nconfidence: 0.123456\nstatus: active\nsupersedes: \"\"\nauthor: w1\nborn_in: session-source\n---\nCANARY_NOTE_BODY\n"
}

func b5RowsCollect(t *testing.T, h *fakeHost, owner omnpkg.ElementRef) omnpkg.KindCapture {
	t.Helper()
	ref := omnpkg.ElementRef{Type: "agent_memory", ID: owner.Type + ":" + owner.ID}
	got, err := b5RowsKind(t).Collect(context.Background(), h, []omnpkg.ElementRef{ref})
	if omnpkg.CodeOf(err) == omnpkg.CodeNotBuilt {
		t.Fatalf("BLOCKED: memory Collect not implemented — required by B5-T01/CA 85: %v", err)
	}
	require.NoError(t, err, "B5-T01: memory collection must succeed for this readable owner")
	return got
}

func b5RowsWantRow(t *testing.T, got omnpkg.KindCapture, owner omnpkg.ElementRef, notes, retros, summaries int) {
	t.Helper()
	require.Len(t, got.Rows, 1, "B5-06/CA 85: expected one owned memory review row, including empty rooms; rows absent")
	r := got.Rows[0]
	ownerRef := owner.Type + ":" + owner.ID
	name := "Agent memory"
	if owner.Type == "workspace" {
		name = "Shared memory"
	}
	assert.Equal(t, "agent_memory:"+ownerRef, r.Ref, "B5-01: owner-qualified memory ref")
	assert.Equal(t, ownerRef, r.Owner, "CA 55: memory is a child, not a root")
	assert.Equal(t, ownerRef, r.SourceID, "B5-07: owner-qualified source id")
	assert.Equal(t, "agent_memory", r.Kind)
	assert.Equal(t, "export", r.Action)
	assert.Equal(t, name, r.Name, "CA 83/85: server names memory by owner kind")
	assert.Equal(t, map[string]int{"notes": notes, "retrospectives": retros, "summaries": summaries}, r.Counts,
		"B5-06: all count keys, including zero parts, are present")
	assert.Equal(t, notes+retros+summaries, r.FileCount)
	assert.Empty(t, r.Files, "B5-06: memory row has counts, not a file list")
}

func b5RowsWantPayload(t *testing.T, got omnpkg.KindCapture, owner omnpkg.ElementRef, rels []string, raw map[string]string) {
	t.Helper()
	if len(rels) == 0 {
		require.Empty(t, got.Elements, "B5-07: empty or fully rejected room has no memory element")
		return
	}
	require.Len(t, got.Elements, 1, "B5-07: one nonempty memory element per owner")
	el := got.Elements[0]
	ownerRef := owner.Type + ":" + owner.ID
	assert.Equal(t, "agent_memory", el.Element.Type)
	assert.Equal(t, 1, el.Element.Schema)
	assert.Equal(t, ownerRef, el.Element.SourceID)
	assert.Equal(t, ownerRef, el.Element.Owner)
	assert.Equal(t, "agent_memory:"+ownerRef, el.Element.Ref)
	wantPaths := make([]string, 0, len(rels))
	for _, rel := range rels {
		wantPaths = append(wantPaths, "omnipus/memory/"+owner.Type+"/"+owner.ID+"/"+rel)
	}
	assert.Equal(t, wantPaths, el.Element.Files, "B5-07/D5-1: exact payload membership and order")
	require.Len(t, el.Files, len(rels))
	var total int64
	for i, f := range el.Files {
		assert.Equal(t, wantPaths[i], f.Path)
		r, err := f.Open()
		require.NoError(t, err)
		body, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		want := []byte(raw[rels[i]])
		assert.Equal(t, want, body, "B5-07: original bytes, not parsed/reserialized text: %s", rels[i])
		assert.Equal(t, int64(len(want)), f.Size)
		sum := sha256.Sum256(want)
		assert.Equal(t, hex.EncodeToString(sum[:]), f.SHA256)
		total += int64(len(want))
	}
	assert.Equal(t, total, el.Element.Bytes)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, total, got.Rows[0].Bytes)
}

func b5RowsWantLeftOut(t *testing.T, got omnpkg.KindCapture, owner omnpkg.ElementRef, reason string, paths []string) {
	t.Helper()
	require.Len(t, got.LeftOut, 1, "B5-05: one omission row per owner/reason")
	lo := got.LeftOut[0]
	assert.Equal(t, "agent_memory", lo.Type)
	assert.Equal(t, "agent_memory:"+owner.Type+":"+owner.ID, lo.Ref)
	assert.Equal(t, reason, lo.Reason)
	assert.Equal(t, paths, lo.Items, "B5-04/05: exact omitted paths or agent names, never note text")
	assert.NotContains(t, lo.Message, "CANARY_NOTE_BODY")
}

func b5RowsWantDisclosure(t *testing.T, got omnpkg.KindCapture, owner omnpkg.ElementRef) {
	t.Helper()
	require.Len(t, got.Disclosures, 1, "B5-09: memory disclosure even for retrospective/summary-only rooms")
	assert.Equal(t, "memory_copied", got.Disclosures[0].Code)
	assert.Equal(t, []string{"agent_memory:" + owner.Type + ":" + owner.ID}, got.Disclosures[0].Refs)
	assert.Equal(t, "Saved notes, retrospectives and summaries are copied exactly as they were written. If one holds a password or key, it goes with the bundle.", got.Disclosures[0].Message)
}

func TestB5MemoryRows_CatalogNamesEveryOwner(t *testing.T) {
	h, _, room := b5RowsHost(t, "agent", "w1")
	b5RowsPut(t, room, "memories/n1.md", b5RowsNote("n1"))
	b5RowsAgent(t, h, "empty", "Empty agent", "") // no memory room: still an owned row
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "ws9", Name: "Acme", Status: "active", CoreTeam: []string{}}))
	b5RowsPut(t, filepath.Join(h.Home(), "workspaces", "ws9", ".omnipus"), "memories/shared.md", b5RowsNote("shared"))
	items, err := b5RowsKind(t).Catalog(h)
	if omnpkg.CodeOf(err) == omnpkg.CodeNotBuilt {
		t.Fatalf("BLOCKED: memory Catalog not implemented — required by CA 83/85: %v", err)
	}
	require.NoError(t, err)
	got := map[string][3]string{}
	for _, item := range items {
		require.NotContains(t, got, item.Ref, "one memory child per owner")
		got[item.Ref] = [3]string{item.Kind, item.Owner, item.Name}
	}
	assert.Equal(t, map[string][3]string{
		"agent_memory:agent:w1":      {"agent_memory", "agent:w1", "Agent memory"},
		"agent_memory:agent:empty":   {"agent_memory", "agent:empty", "Agent memory"},
		"agent_memory:workspace:ws9": {"agent_memory", "workspace:ws9", "Shared memory"},
	}, got, "CA 83/85: catalog must expose the named memory child of every owner; rows absent")
}

func TestB5MemoryRows_OwnedOnlyWhenMemoryChosen(t *testing.T) {
	h := newFakeHost(t)
	for _, tc := range []struct {
		name, ownerType string
		types           []string
		want            []omnpkg.ElementRef
	}{
		{"agent", "agent", []string{"memory"}, []omnpkg.ElementRef{{Type: "agent_memory", ID: "agent:w1"}}},
		{"workspace", "workspace", []string{"memory"}, []omnpkg.ElementRef{{Type: "agent_memory", ID: "workspace:w1"}}},
		{"agent_without_memory", "agent", nil, nil},
		{"workspace_other_option", "workspace", []string{"files"}, nil},
		{"unsupported_owner", "skill", []string{"memory"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := b5RowsKind(t).Owned(h, omnpkg.ElementRef{Type: tc.ownerType, ID: "w1"}, tc.types)
			require.NoError(t, err, "B5-01: Owned")
			if tc.want == nil {
				assert.Empty(t, got, "B5-01: no unrelated owned refs")
			} else {
				assert.Equal(t, tc.want, got, "B5-01: Memory must add exactly the owner-qualified child; refs absent")
			}
		})
	}
}

func TestB5MemoryRows_CollectNotesThenRetrospectives(t *testing.T) {
	h, owner, room := b5RowsHost(t, "agent", "w1")
	raw := map[string]string{
		"memories/c.md": b5RowsNote("c"), "memories/a.md": b5RowsNote("a"), "memories/b.md": b5RowsNote("b"),
		"retros/2024-02-29/s_retro.md": "# Past retrospective\nCANARY_RETRO\n",
	}
	for rel, body := range raw {
		b5RowsPut(t, room, rel, body)
	}
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 3, 1, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/a.md", "memories/b.md", "memories/c.md", "retros/2024-02-29/s_retro.md"}, raw)
	assert.Empty(t, got.LeftOut)
	b5RowsWantDisclosure(t, got, owner)
}

func TestB5MemoryRows_PluralNotesAndSingleRetrospectiveDetail(t *testing.T) {
	// CA 100/B5-06, Screen text and B5-S-03: exact words before the size,
	// singular retrospective and no zero summaries. This small fixture uses
	// the existing unscaled "N B" format (B1 review contents; shared.formatBytes).
	h, owner, room := b5RowsHost(t, "agent", "w1")
	raw := map[string]string{
		"memories/a.md": b5RowsNote("a"), "memories/b.md": b5RowsNote("b"), "memories/c.md": b5RowsNote("c"),
		"retros/2024-02-29/s_retro.md": "# Past retrospective\nCANARY_RETRO\n",
	}
	var total int64
	for rel, body := range raw {
		b5RowsPut(t, room, rel, body)
		total += int64(len(body))
	}
	if total >= 1024 {
		t.Fatal("fixture must stay in the existing unscaled-byte display range")
	}
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 3, 1, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/a.md", "memories/b.md", "memories/c.md", "retros/2024-02-29/s_retro.md"}, raw)
	require.Len(t, got.Rows[0].Details, 1, "B5-06: one plain detail line")
	assert.Equal(t, fmt.Sprintf("3 saved notes, 1 retrospective (%d B)", total), got.Rows[0].Details[0],
		"CA 100/B5-S-03: exact plural notes, singular retrospective and existing size format")
	assert.NotContains(t, got.Rows[0].Details[0], "0 end-of-chat summaries", "Screen text: zero parts left out")
	assert.Empty(t, got.LeftOut)
	b5RowsWantDisclosure(t, got, owner)
}

func TestB5MemoryRows_OneNoteUsesSingularDetail(t *testing.T) {
	// DB5-1 #2 (line 628), Screen text (line 251): singular for one,
	// zero parts omitted. Display-size units/rounding are UNSPECIFIED;
	// b5RowsWantPayload separately checks the exact row/payload byte total.
	h, owner, room := b5RowsHost(t, "agent", "w1")
	body := b5RowsNote("n1")
	b5RowsPut(t, room, "memories/n1.md", body)
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 1, 0, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/n1.md"}, map[string]string{"memories/n1.md": body})
	require.Len(t, got.Rows[0].Details, 1, "B5-06: one plain detail line")
	assert.Regexp(t, `^1 saved note \([^()\r\n]+\)$`, got.Rows[0].Details[0],
		"DB5-1 #2/Screen text: singular saved note, no zero-count parts, display size present")
	assert.Empty(t, got.LeftOut)
	b5RowsWantDisclosure(t, got, owner)
}

func TestB5MemoryRows_MissingAgentRoomKeepsEmptyRow(t *testing.T) {
	h, owner, room := b5RowsHost(t, "agent", "w1")
	_, err := os.Lstat(room)
	require.ErrorIs(t, err, os.ErrNotExist, "DB5-1 #1 fixture: room must really be absent")
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 0, 0, 0)
	assert.Equal(t, []string{"No saved notes"}, got.Rows[0].Details)
	assert.Zero(t, got.Rows[0].Bytes)
	b5RowsWantPayload(t, got, owner, nil, nil)
	assert.Empty(t, got.LeftOut)
	assert.Empty(t, got.Disclosures, "B5-09: no payload, no memory disclosure")
	_, err = os.Lstat(room)
	assert.ErrorIs(t, err, os.ErrNotExist, "review never creates a missing memory room")
}

func TestB5MemoryRows_ZeroAgentWorkspaceExportsSharedNotes(t *testing.T) {
	h, owner, room := b5RowsHost(t, "workspace", "ws9")
	require.Empty(t, h.RunCtx.Selection.AgentIDs, "B5-26: genuinely zero agents")
	raw := map[string]string{"memories/n1.md": b5RowsNote("n1")}
	b5RowsPut(t, room, "memories/n1.md", raw["memories/n1.md"])
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 1, 0, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/n1.md"}, raw)
	assert.Empty(t, got.LeftOut)
	b5RowsWantDisclosure(t, got, owner)
}

func TestB5MemoryRows_WorkspaceSummariesOnlyForTravellingAgents(t *testing.T) {
	h, owner, room := b5RowsHost(t, "workspace", "ws9")
	b5RowsAgent(t, h, "w1", "Writer", "")
	b5RowsAgent(t, h, "w2", "Stays here", "")
	h.RunCtx.Selection.AgentIDs = []string{"w1"}
	h.RunCtx.Selection.Items = append(h.RunCtx.Selection.Items, omnpkg.ResolvedItem{Ref: omnpkg.ElementRef{Type: "agent", ID: "w1"}, Root: true})
	raw := map[string]string{
		"memories/a.md": b5RowsNote("a"), "memories/b.md": b5RowsNote("b"),
		"carry-forward/w1.md": "CANARY_SUMMARY_TRAVELS\n",
	}
	for rel, body := range raw {
		b5RowsPut(t, room, rel, body)
	}
	b5RowsPut(t, room, "carry-forward/w2.md", "CANARY_SUMMARY_STAYS\n")
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 2, 0, 1)
	b5RowsWantPayload(t, got, owner, []string{"memories/a.md", "memories/b.md", "carry-forward/w1.md"}, raw)
	b5RowsWantLeftOut(t, got, owner, "agent_not_in_bundle", []string{"Stays here"})
	b5RowsWantDisclosure(t, got, owner)
}

func TestB5MemoryRows_RetrospectiveAndSummaryOnlyStillDisclose(t *testing.T) {
	for _, ownerType := range []string{"agent", "workspace"} {
		t.Run(ownerType, func(t *testing.T) {
			h, owner, room := b5RowsHost(t, ownerType, "owner1")
			rel, retros, summaries := "retros/2024-02-29/s_retro.md", 1, 0
			if ownerType == "workspace" {
				b5RowsAgent(t, h, "w1", "Writer", "")
				h.RunCtx.Selection.AgentIDs = []string{"w1"}
				h.RunCtx.Selection.Items = append(h.RunCtx.Selection.Items, omnpkg.ResolvedItem{Ref: omnpkg.ElementRef{Type: "agent", ID: "w1"}})
				rel, retros, summaries = "carry-forward/w1.md", 0, 1
			}
			raw := map[string]string{rel: "# Saved context\n"}
			b5RowsPut(t, room, rel, raw[rel])
			got := b5RowsCollect(t, h, owner)
			b5RowsWantRow(t, got, owner, 0, retros, summaries)
			b5RowsWantPayload(t, got, owner, []string{rel}, raw)
			b5RowsWantDisclosure(t, got, owner)
		})
	}
}

func TestB5MemoryRows_CustomHostHomeIgnoresDefaultHomeDecoy(t *testing.T) {
	h, owner, defaultRoom := b5RowsHost(t, "agent", "w1")
	customHome := filepath.Join(h.Home(), "custom-home")
	h.HomeDirs["w1"] = customHome // DB5-1 #11: Host, not a fixed agents/<id> path
	b5RowsPut(t, defaultRoom, "memories/decoy.md", b5RowsNote("decoy"))
	raw := map[string]string{"memories/custom.md": b5RowsNote("custom")}
	b5RowsPut(t, filepath.Join(customHome, ".omnipus"), "memories/custom.md", raw["memories/custom.md"])
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 1, 0, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/custom.md"}, raw)
	assert.Empty(t, got.LeftOut, "default-home decoy is outside the chosen memory room, not an omission")
}

func TestB5MemoryRows_NoteFormatAndIDBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, id, body string
		accepted       bool
	}{
		{"one_character", "a", b5RowsNote("a"), true},
		{"below_max", strings.Repeat("a", 127), b5RowsNote(strings.Repeat("a", 127)), true},
		{"at_max", strings.Repeat("a", 128), b5RowsNote(strings.Repeat("a", 128)), true},
		{"over_max", strings.Repeat("a", 129), b5RowsNote(strings.Repeat("a", 129)), false},
		{"empty_id", "", b5RowsNote(""), false},
		{"space_in_name", "bad name", b5RowsNote("bad name"), false},
		{"id_mismatch", "a", b5RowsNote("other"), false},
		{"no_frontmatter", "a", "CANARY_NOTE_BODY\n", false},
		{"id_missing", "a", "---\ntitle: Has no id\n---\nCANARY_NOTE_BODY\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, owner, room := b5RowsHost(t, "agent", "w1")
			rel := "memories/" + tc.id + ".md"
			b5RowsPut(t, room, rel, tc.body)
			got := b5RowsCollect(t, h, owner)
			if tc.accepted {
				b5RowsWantRow(t, got, owner, 1, 0, 0)
				b5RowsWantPayload(t, got, owner, []string{rel}, map[string]string{rel: tc.body})
				assert.Empty(t, got.LeftOut)
			} else {
				b5RowsWantRow(t, got, owner, 0, 0, 0)
				b5RowsWantPayload(t, got, owner, nil, nil)
				b5RowsWantLeftOut(t, got, owner, "wrong_format", []string{rel})
			}
		})
	}
}

func TestB5MemoryRows_RetrospectiveDateAndNameBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, date, prefix string
		accepted, badDate  bool
	}{
		{"leap_day", "2024-02-29", "s", true, false},
		{"invalid_leap_day", "2025-02-29", "s", false, true},
		{"not_a_date", "latest", "s", false, true},
		{"prefix_below_max", "2024-02-29", strings.Repeat("s", 199), true, false},
		{"prefix_at_max", "2024-02-29", strings.Repeat("s", 200), true, false},
		{"prefix_over_max", "2024-02-29", strings.Repeat("s", 201), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, owner, room := b5RowsHost(t, "agent", "w1")
			rel := "retros/" + tc.date + "/" + tc.prefix + "_retro.md"
			b5RowsPut(t, room, rel, "# Retrospective\n")
			got := b5RowsCollect(t, h, owner)
			if tc.accepted {
				b5RowsWantRow(t, got, owner, 0, 1, 0)
				b5RowsWantPayload(t, got, owner, []string{rel}, map[string]string{rel: "# Retrospective\n"})
			} else {
				b5RowsWantRow(t, got, owner, 0, 0, 0)
				b5RowsWantPayload(t, got, owner, nil, nil)
				if tc.badDate {
					// CA 89(3)/DB5-1 #7: the note is refused, omitted and listed.
					// Folder versus file is UNSPECIFIED; pin no path form,
					// subtree, reason, metadata or exact cardinality in this branch.
					require.NotEmpty(t, got.LeftOut, "CA 89(3): rejected note is left out")
					listedItems := 0
					for _, lo := range got.LeftOut {
						listedItems += len(lo.Items)
					}
					assert.Greater(t, listedItems, 0, "CA 89(3): rejected note is listed")
				} else {
					b5RowsWantLeftOut(t, got, owner, "wrong_format", []string{rel})
				}
			}
		})
	}
}

func TestB5MemoryRows_FileCapBoundary(t *testing.T) {
	// B5-08: the shared cap table, not this implementation's answer, supplies
	// the limit. The spec supplies the inclusive boundary behaviour.
	const capBytes = omnpkg.CapMemoryFileBytes
	require.Equal(t, capBytes, b5RowsKind(t).Info().MaxFileBytes)
	for _, delta := range []int64{-1, 0, 1} {
		t.Run(fmt.Sprintf("cap%+d", delta), func(t *testing.T) {
			h, owner, room := b5RowsHost(t, "agent", "w1")
			base := b5RowsNote("n1")
			require.GreaterOrEqual(t, capBytes+delta, int64(len(base)))
			body := base + strings.Repeat("x", int(capBytes+delta)-len(base))
			b5RowsPut(t, room, "memories/n1.md", body)
			got := b5RowsCollect(t, h, owner)
			if delta <= 0 {
				b5RowsWantRow(t, got, owner, 1, 0, 0)
				b5RowsWantPayload(t, got, owner, []string{"memories/n1.md"}, map[string]string{"memories/n1.md": body})
				assert.Empty(t, got.LeftOut)
			} else {
				b5RowsWantRow(t, got, owner, 0, 0, 0)
				b5RowsWantPayload(t, got, owner, nil, nil)
				b5RowsWantLeftOut(t, got, owner, "too_large", []string{"memories/n1.md"})
			}
		})
	}
}

func TestB5MemoryRows_ControlAndSiblingFilesNeverTravel(t *testing.T) {
	h, owner, room := b5RowsHost(t, "agent", "w1")
	body := b5RowsNote("n1")
	b5RowsPut(t, room, "memories/n1.md", body) // positive payload control
	for _, rel := range []string{".index/canary.md", "counters.jsonl", "other.md", "memories/nested/n2.md"} {
		b5RowsPut(t, room, rel, "CANARY_PROHIBITED\n")
	}
	b5RowsPut(t, filepath.Dir(room), "notes.md", "CANARY_SIBLING\n")
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 1, 0, 0)
	b5RowsWantPayload(t, got, owner, []string{"memories/n1.md"}, map[string]string{"memories/n1.md": body})
	assert.Empty(t, got.LeftOut, "B5-03: prohibited paths are never listed either; this is not proof of no open")
}

func TestB5MemoryRows_RejectsLeafAndAncestorLinks(t *testing.T) {
	for _, where := range []string{"leaf", "memories_folder"} {
		t.Run(where, func(t *testing.T) {
			h, owner, room := b5RowsHost(t, "agent", "w1")
			outside := t.TempDir()
			b5RowsPut(t, outside, "credentials.json", "CANARY_CREDENTIAL_TARGET\n")
			rel := "memories/link.md"
			require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
			if where == "leaf" {
				ljSymlink(t, filepath.Join(outside, "credentials.json"), filepath.Join(room, filepath.FromSlash(rel)))
			} else {
				rel = "memories"
				require.NoError(t, os.Remove(filepath.Join(room, rel)))
				ljSymlink(t, outside, filepath.Join(room, rel))
			}
			got := b5RowsCollect(t, h, owner)
			b5RowsWantRow(t, got, owner, 0, 0, 0)
			b5RowsWantPayload(t, got, owner, nil, nil)
			b5RowsWantLeftOut(t, got, owner, "link", []string{rel})
		})
	}
}

func TestB5MemoryRows_RejectsLeafSwappedToOutsideOrControlLink(t *testing.T) {
	// DB5-1 #16/#23. The hook changes the real filesystem at the shared
	// capture edge. It does not replace the memory kind or no-follow reader.
	for _, target := range []string{"outside", "counters.jsonl", ".index/control.md"} {
		t.Run(target, func(t *testing.T) {
			h, owner, room := b5RowsHost(t, "agent", "w1")
			b5RowsPut(t, room, "memories/n1.md", b5RowsNote("n1"))
			dir, rel := room, target
			if target == "outside" {
				dir, rel = t.TempDir(), "credentials.json"
			}
			b5RowsPut(t, dir, rel, "CANARY_PROHIBITED_OPEN\n")
			calls := 0
			t.Cleanup(omnpkg.SetBeforeLeafOpenForTest(func(rel string) {
				if rel != "memories/n1.md" {
					return
				}
				calls++
				if calls == 1 {
					p := filepath.Join(room, "memories", "n1.md")
					require.NoError(t, os.Remove(p))
					ljSymlink(t, filepath.Join(dir, filepath.FromSlash(relTarget(target))), p)
				}
			}))
			got := b5RowsCollect(t, h, owner)
			b5RowsWantRow(t, got, owner, 0, 0, 0)
			assert.GreaterOrEqual(t, calls, 1, "B5-T01: kind must really use the shared rooted capture seam")
			b5RowsWantPayload(t, got, owner, nil, nil)
			b5RowsWantLeftOut(t, got, owner, "unreadable", []string{"memories/n1.md"})
			// Bytes/omission assertions do not prove the target was never opened;
			// the independent platform open-watcher remains a T01 requirement.
		})
	}
}

func relTarget(target string) string {
	if target == "outside" {
		return "credentials.json"
	}
	return target
}

func TestB5MemoryRows_RemovedAfterListingIsAbsentNotLeftOut(t *testing.T) {
	h, owner, room := b5RowsHost(t, "agent", "w1")
	b5RowsPut(t, room, "memories/n1.md", b5RowsNote("n1"))
	removed := false
	t.Cleanup(omnpkg.SetBeforeLeafOpenForTest(func(rel string) {
		if rel == "memories/n1.md" && !removed {
			removed = true
			require.NoError(t, os.Remove(filepath.Join(room, "memories", "n1.md")))
		}
	}))
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 0, 0, 0)
	assert.True(t, removed, "DB5-1 #18: deletion seam must actually fire")
	b5RowsWantPayload(t, got, owner, nil, nil)
	assert.Empty(t, got.LeftOut, "B5-25: a vanished file counts as never there, not unreadable")
}

func TestB5MemoryRows_OmissionListBoundAndDatedRetrosRemainDistinct(t *testing.T) {
	h, owner, room := b5RowsHost(t, "agent", "w1")
	paths := make([]string, 0, 60) // DB5-1 #20: 60 rejected, 50 listed, 10 more
	for i := 0; i < 60; i++ {
		rel := fmt.Sprintf("memories/n%02d.md", i)
		paths = append(paths, rel)
		b5RowsPut(t, room, rel, "CANARY_NOTE_BODY without front matter\n")
	}
	sort.Strings(paths)
	raw := map[string]string{
		"retros/2024-02-28/s_retro.md": "First day\n",
		"retros/2024-02-29/s_retro.md": "Second day\n",
	}
	for rel, body := range raw {
		b5RowsPut(t, room, rel, body)
	}
	got := b5RowsCollect(t, h, owner)
	b5RowsWantRow(t, got, owner, 0, 2, 0)
	b5RowsWantPayload(t, got, owner, []string{"retros/2024-02-28/s_retro.md", "retros/2024-02-29/s_retro.md"}, raw)
	require.Len(t, got.LeftOut, 1, "B5-05: one omission row per owner/reason")
	lo := got.LeftOut[0]
	assert.Equal(t, "agent_memory", lo.Type)
	assert.Equal(t, "agent_memory:"+owner.Type+":"+owner.ID, lo.Ref)
	assert.Equal(t, "wrong_format", lo.Reason)
	require.Len(t, lo.Items, 50, "DB5-1 #20: exactly 50 of the 60 rejected paths are listed")
	seen := make(map[string]bool, len(lo.Items))
	for _, item := range lo.Items {
		assert.Contains(t, paths, item, "B5-05: listed item must be one of the 60 rejected paths")
		assert.NotContains(t, seen, item, "B5-05: no duplicate listed paths")
		seen[item] = true
	}
	assert.NotContains(t, lo.Message, "CANARY_NOTE_BODY")
	assert.Contains(t, got.LeftOut[0].Message, "and 10 more", "B5-05: bounded names must not hide total omissions")
}
