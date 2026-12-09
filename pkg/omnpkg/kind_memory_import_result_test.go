// Tests of the memory import half written by its developer (B5): the
// ruling-67 Result row, the B5-15 byte rewrite edge cases, Replace as
// add-only (B5-RM-01) and DB5-5 row 11. Expected values come from
// spec-b5-memory.md (rows cited in each message) and CA ruling 67.

package omnpkg

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// memResultOf runs Result and returns its row and the memory_kept_yours
// warning (nil when absent).
func memResultOf(t *testing.T, h *b5Host, it JournalItem) (ItemRow, *Warning) {
	t.Helper()
	row, warns, err := memoryKind{}.Result(context.Background(), h, it)
	require.NoError(t, err, "ruling 67: Result reads the write evidence")
	var kept *Warning
	for i := range warns {
		require.Equal(t, WarnMemoryKeptYours, warns[i].Code, "memory reports only memory_kept_yours")
		kept = &warns[i]
	}
	return row, kept
}

// B5-S-21: merge of n1..n12 onto a room holding n1..n10. The result row says
// "Added: 2 saved notes. Kept as they were here: 10." and lists the ten.
func TestMemoryImportResultMergeCounts(t *testing.T) {
	bundle := map[string]string{}
	for i := 1; i <= 12; i++ {
		id := "n" + strconv.Itoa(i)
		bundle["memories/"+id+".md"] = b5Note(id, id, "w", "s", "bundle "+id)
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundle, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	for i := 1; i <= 10; i++ {
		id := "n" + strconv.Itoa(i)
		b5WriteFile(t, person, "memories/"+id+".md", b5Note(id, id, "here-w", "", "person "+id))
	}
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))

	row, kept := memResultOf(t, h, it)
	require.Equal(t, ItemActionMerge, row.Action, "B5-17: result action merge")
	require.Equal(t, []string{"Added: 2 saved notes. Kept as they were here: 10."}, row.Details, "B5-S-21 result text")
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 0, "summaries": 0, "kept_yours": 10}, row.Counts,
		"B5-17: counts of files written; ruling 67: kept_yours")
	require.Equal(t, 2, row.FileCount)
	require.Equal(t, "here-w", row.TargetID)
	require.NotNil(t, kept, "B5-RM-02: the kept files are listed")
	require.Len(t, kept.Items, 10)
	require.Contains(t, kept.Items, "memories/n1.md")
	require.NotContains(t, kept.Items, "memories/n11.md", "an added file is not kept")
}

// B5-S-22 / ruling 67 (the CHECK F5 case): a file created after the plan
// wins the link; Result, read after Write, lists it although the plan could
// not.
func TestMemoryImportResultListsCompetitor(t *testing.T) {
	bundle := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "bundle one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "bundle two"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundle, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	kp, it, _ := b5PlanMemory(t, h, el, p, false)
	require.Empty(t, kp.Warnings, "nothing is present at plan time")
	b5WriteFile(t, person, "memories/n1.md", "the agent's own bytes")
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))

	row, kept := memResultOf(t, h, it)
	require.NotNil(t, kept)
	require.Equal(t, []string{"memories/n1.md"}, kept.Items, "B5-S-22: the competitor's file is listed")
	require.Equal(t, 1, row.Counts["notes"])
	require.Equal(t, 1, row.Counts["kept_yours"])
	require.Equal(t, []string{"Added: 1 saved note. Kept as they were here: 1."}, row.Details, "singular for 1")
}

// B5-17: an added owner; zero parts left out of the sentence, counts keep
// every part; no kept key, no warning.
func TestMemoryImportResultAdd(t *testing.T) {
	notes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "two"),
	}
	extras := map[string]string{"retros/2026-01-02/s1_retro.md": "retro"}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, extras)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))

	row, kept := memResultOf(t, h, it)
	require.Nil(t, kept)
	require.Equal(t, ItemActionAdd, row.Action)
	require.Equal(t, []string{"Added: 2 saved notes, 1 retrospective."}, row.Details, "Screen text: zero parts left out")
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 1, "summaries": 0}, row.Counts)
	require.Equal(t, 3, row.FileCount)
}

// Ruling 66/67: the kept list carries at most 50 paths and says how many more.
func TestMemoryImportResultKeptCappedAtFifty(t *testing.T) {
	bundle := map[string]string{}
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	for i := 1; i <= 60; i++ {
		id := "n" + strconv.Itoa(i)
		bundle["memories/"+id+".md"] = b5Note(id, id, "w", "", "bundle")
		b5WriteFile(t, person, "memories/"+id+".md", "person")
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundle, nil)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))
	require.Equal(t, ItemStateUnchanged, it.State)

	row, kept := memResultOf(t, h, it)
	require.Equal(t, 60, row.Counts["kept_yours"])
	require.Equal(t, 0, row.FileCount)
	require.Equal(t, []string{"Added: nothing. Kept as they were here: 60."}, row.Details)
	require.NotNil(t, kept)
	require.Len(t, kept.Items, 50, "at most 50 paths")
	require.Contains(t, kept.Message, "and 10 more")
}

// B5-RM-01 / ruling 67: owner Replace makes the memory item a merge; a
// present note is never overwritten.
func TestMemoryImportReplaceIsAddOnly(t *testing.T) {
	bundle := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "bundle one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "bundle two"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, bundle, nil)
	h := b5ImportHost(t, "replace", map[string]Decision{"agent:w": {Action: ItemActionReplace, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	person := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	personN1 := b5Note("n1", "Mine", "here-w", "", "person bytes")
	b5WriteFile(t, person, "memories/n1.md", personN1)

	kp, it, _ := b5PlanMemory(t, h, el, p, false)
	require.Equal(t, ItemActionMerge, it.Action, "B5-RM-01: Replace of the owner is a memory merge")
	require.Equal(t, ItemActionMerge, kp.Rows[0].Action)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))

	raw, err := os.ReadFile(filepath.Join(person, "memories", "n1.md"))
	require.NoError(t, err)
	require.Equal(t, personN1, string(raw), "B5-RM-01: never overwritten")
	row, kept := memResultOf(t, h, it)
	require.Equal(t, ItemActionMerge, row.Action)
	require.NotNil(t, kept)
	require.Equal(t, []string{"memories/n1.md"}, kept.Items)
}

// B5-15: only author and born_in lines change, each keeping its ending;
// born_in is always written as born_in: "" (also when already empty).
func TestMemoryImportRewriteEdgeCases(t *testing.T) {
	targets := b5Targets{"agent:w": "new-w"}
	cases := []struct {
		name, in, want, id string
	}{
		{
			"CRLF, unknown key, no final newline",
			"---\r\nid: a\r\nauthor: w\r\nborn_in: s1\r\nodd: 0.7000\r\n---\r\nbody",
			"---\r\nid: a\r\nauthor: new-w\r\nborn_in: \"\"\r\nodd: 0.7000\r\n---\r\nbody", "a",
		},
		{
			"unknown author becomes imported; empty born_in gets the spec form",
			"---\nid: b\nauthor: stranger\nborn_in:\n---\n",
			"---\nid: b\nauthor: imported\nborn_in: \"\"\n---\n", "b",
		},
		{
			"born_in already the spec form is byte-equal",
			"---\nid: c\nauthor: \"w\"\nborn_in: \"\"\n---\nx\n",
			"---\nid: c\nauthor: new-w\nborn_in: \"\"\n---\nx\n", "c",
		},
		{
			"tags list items and body lines are kept",
			"---\nid: d\ntags:\n  - author: w\n  - born_in: s\nauthor: w\n---\nauthor: w\nborn_in: s\n",
			"---\nid: d\ntags:\n  - author: w\n  - born_in: s\nauthor: new-w\n---\nauthor: w\nborn_in: s\n", "d",
		},
		{
			"empty author stays",
			"---\nid: e\nauthor:\n---\n",
			"---\nid: e\nauthor:\n---\n", "e",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, id, err := memoryRewriteNote([]byte(c.in), targets)
			require.NoError(t, err)
			require.Equal(t, c.want, string(out))
			require.Equal(t, c.id, id)
		})
	}
	for _, bad := range []string{"no front matter\n", "---\nid: x\n"} {
		_, _, err := memoryRewriteNote([]byte(bad), targets)
		require.Error(t, err, "%q", bad)
	}
}

// B5-15 through Write: an empty born_in in the bundle arrives as born_in: "".
func TestMemoryImportWriteClearsBornIn(t *testing.T) {
	notes := map[string]string{"memories/n1.md": b5Note("n1", "One", "w", "", "body")}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, p))
	raw, err := os.ReadFile(filepath.Join(b5TargetRoom(h, "new-w"), "memories", "n1.md"))
	require.NoError(t, err)
	// B5-15: only the author and born_in lines change; every other byte of the
	// bundle note (here: no final newline after the body) is kept.
	require.Equal(t, b5Note("n1", "One", "new-w", `""`, "body"), string(raw))
}

// DB5-5 row 11: a refusal of temporary k; names numbered above k (planted by
// someone else, even a same-file pair with a final name) are never removed;
// the receipted names below k are.
func TestMemoryImportUndoKeepsNamesAboveRefusal(t *testing.T) {
	notes := map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "", "one"),
		"memories/n2.md": b5Note("n2", "Two", "w", "", "two"),
		"memories/n3.md": b5Note("n3", "Three", "w", "", "three"),
	}
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	h := b5ImportHost(t, "new", map[string]Decision{"agent:w": {Action: ItemActionAdd}}, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	room := b5TargetRoom(h, "new-w")
	mem := filepath.Join(room, "memories")
	require.NoError(t, os.MkdirAll(mem, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(mem, b5TmpName(it, 2)), []byte("theirs 2"), 0o600))

	k := memoryKind{}
	require.Error(t, k.Write(context.Background(), h, &it, p), "refusal at 2")
	// planted after the refusal: temporary 3 and a final name that is the
	// same file
	tmp3 := filepath.Join(mem, b5TmpName(it, 3))
	require.NoError(t, os.WriteFile(tmp3, []byte("theirs 3"), 0o600))
	require.NoError(t, os.Link(tmp3, filepath.Join(mem, "n3.md")))

	loop := b5MemoryLoop(t, h, []JournalItem{it})
	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
	require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/memories/" + b5TmpName(it, 2)}, loop.UnverifiedAdditions(),
		"B5-RM-03: the refused name is listed; higher names were never attempted")
	_, err := os.Stat(filepath.Join(mem, "n1.md"))
	require.True(t, errors.Is(err, fs.ErrNotExist), "the receipted n1 is removed")
	for _, keep := range []string{b5TmpName(it, 2), b5TmpName(it, 3), "n3.md"} {
		_, err := os.Stat(filepath.Join(mem, keep))
		require.NoError(t, err, "DB5-5 row 11: %s is never removed", keep)
	}
}
