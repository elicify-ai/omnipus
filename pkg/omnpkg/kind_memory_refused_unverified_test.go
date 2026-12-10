package omnpkg

// Ruling 131 / B5-14 / DB5-5 row 8. Expected entry text comes from the
// neighbouring Undo oracle TestB5RollbackListsUnverifiedAdditionAndRestarts,
// not from memoryRefuse. Canonical memory refs have no slash, so that oracle
// lists agent_memory:agent:w/<room-relative path> (ruling 123).

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const b5R131CompetingBytes = "ANOTHER WRITER'S REFUSED TEMPORARY"

// b5R131JournalHost injects a failure only at the journal persistence edge.
// Plan, Write, refusal receipts, Undo and KeepUnverified are all production
// code. A stop before the refused checkpoint leaves the real journal's last
// applying checkpoint, just as a crash at that boundary would.
type b5R131JournalHost struct {
	*b5Host
	stopBeforeRefused error
}

func (h *b5R131JournalHost) Checkpoint(it *JournalItem) error {
	if it.State == ItemStateRefused && h.stopBeforeRefused != nil {
		return h.stopBeforeRefused
	}
	if err := WriteJournal(h.home, JournalFile{
		State: JournalStarted, Version: JournalVersionItems, Mode: h.run.Mode,
		UndoPolicy: UndoAutomatic, Items: []JournalItem{*it},
	}); err != nil {
		return err
	}
	return h.b5Host.Checkpoint(it)
}

func b5R131RefusalFixture(t *testing.T, count, refusedNumber int) (*b5R131JournalHost, JournalItem, b5Payload) {
	t.Helper()
	notes := map[string]string{}
	for n := 1; n <= count; n++ {
		id := "n" + strconv.Itoa(n)
		notes["memories/"+id+".md"] = b5Note(id, id, "w", "", "bundle "+id)
	}
	el, payload := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, notes, nil)
	base := b5ImportHost(t, "new", nil, b5Targets{"agent:w": "new-w"}, UndoAutomatic)
	_, it, _ := b5PlanMemory(t, base, el, payload, false)
	require.NotEmpty(t, it.Identity, "B5-14: the temporary name carries the pre-minted identity")
	room := b5TargetRoom(base, "new-w")
	b5WriteFile(t, room, "memories/"+b5TmpName(it, refusedNumber), b5R131CompetingBytes)
	return &b5R131JournalHost{b5Host: base}, it, payload
}

func b5R131SavedItem(t *testing.T, h *b5Host) JournalItem {
	t.Helper()
	journal, err := ReadJournal(h.home)
	require.NoError(t, err, "read the durable checkpoint, never the volatile Write item")
	require.Len(t, journal.Items, 1, "one memory item in this journal")
	return journal.Items[0]
}

func b5R131RequireListedOnce(t *testing.T, loop *ImportLoop, original JournalItem, n int) {
	t.Helper()
	rel := "memories/" + b5TmpName(original, n)
	require.Equal(t, []string{"unverified_addition:agent_memory:agent:w/" + rel}, loop.UnverifiedAdditions(),
		"ruling 131: exactly one entry, in the existing Undo oracle's owner form")
	items := loop.Items()
	require.Len(t, items, 1)
	require.Equal(t, []string{rel}, items[0].Unverified,
		"ruling 131: the journal itself has exactly one room-relative name, not merely a deduplicated answer")
}

// Reuse authorM's real-loop/JSON-checkpoint helper. Each start deserializes
// its on-disk items anew; no restart uses the preceding loop's item slice.
func b5R131ThreeStarts(t *testing.T, h *b5Host, saved JournalItem, n int, wantState string) {
	t.Helper()
	seed := b5MemoryLoop(t, h, []JournalItem{saved})
	require.NoError(t, seed.save(), "seed authorM's recovery checkpoint from the durable journal")
	checkpoint := filepath.Join(h.home, "authorM-undo-items.json")
	for start := 1; start <= 3; start++ { // DB5-5 row 8 requires three starts.
		raw, err := os.ReadFile(checkpoint)
		require.NoError(t, err, "start %d: reopen the checkpoint", start)
		var items []JournalItem
		require.NoError(t, json.Unmarshal(raw, &items))
		require.Len(t, items, 1)
		h.run.Op = RunOpRecover
		loop := b5MemoryLoop(t, h, items)
		if wantState == ItemStateRefused {
			b5R131RequireListedOnce(t, loop, saved, n)
		}
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }),
			"start %d: an unverified addition does not make Undo incomplete", start)
		b5R131RequireListedOnce(t, loop, saved, n)
		require.Equal(t, wantState, loop.Items()[0].State, "start %d: durable refusal or completed Undo", start)
		room := b5TargetRoom(h, "new-w")
		rel := "memories/" + b5TmpName(saved, n)
		kept, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
		require.NoError(t, err, "start %d: the competing file survives", start)
		require.Equal(t, b5R131CompetingBytes, string(kept), "start %d: competing bytes unchanged", start)
		require.Equal(t, []string{rel}, b5RoomRel(t, room), "start %d: only the competing temporary remains", start)
		raw, err = os.ReadFile(checkpoint)
		require.NoError(t, err)
		require.NotContains(t, string(raw), b5R131CompetingBytes, "B5-19: no payload in the journal")
		var persisted []JournalItem
		require.NoError(t, json.Unmarshal(raw, &persisted))
		require.Equal(t, loop.Items(), persisted, "start %d: exact listing and state persisted for the next start", start)
	}
}

func TestB5R131RefusedFirstCreateListsOnceLiveAndThreeStarts(t *testing.T) {
	h, it, payload := b5R131RefusalFixture(t, 1, 1)
	err := (memoryKind{}).Write(context.Background(), h, &it, payload)
	require.ErrorIs(t, err, errMemoryRefused, "B5-14: an occupied first temporary is a step failure")
	require.Equal(t, ItemStateRefused, it.State, "ruling 131: nothing added means refused")
	live := b5MemoryLoop(t, h.b5Host, []JournalItem{it})
	b5R131RequireListedOnce(t, live, it, 1)
	saved := b5R131SavedItem(t, h.b5Host)
	require.Equal(t, it, saved, "the refused state and listing share the same checkpoint")
	done, err := h.Run().Receipts(&saved).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"refused:" + b5TmpName(it, 1)}, done, "no added path is receipted")
	kept, err := os.ReadFile(filepath.Join(b5TargetRoom(h.b5Host, "new-w"), "memories", b5TmpName(it, 1)))
	require.NoError(t, err)
	require.Equal(t, b5R131CompetingBytes, string(kept), "the refused create does not change competing bytes live")
	b5R131ThreeStarts(t, h.b5Host, saved, 1, ItemStateRefused)
}

func TestB5R131CrashAfterRefusalChunkListsOnceOnRecovery(t *testing.T) {
	h, it, payload := b5R131RefusalFixture(t, 1, 1)
	stopped := errors.New("test: stop before refused checkpoint persistence")
	h.stopBeforeRefused = stopped
	err := (memoryKind{}).Write(context.Background(), h, &it, payload)
	require.ErrorIs(t, err, stopped, "the stop is at the persistence boundary, after the chunk")
	saved := b5R131SavedItem(t, h.b5Host)
	require.Equal(t, ItemStateApplying, saved.State, "ruling 131: a crash cannot persist the refused checkpoint")
	require.Empty(t, saved.Unverified, "the volatile direct listing did not reach the journal")
	require.Len(t, h.checkpoints, 1, "only the applying checkpoint reached storage")
	done, err := h.Run().Receipts(&saved).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"refused:" + b5TmpName(saved, 1)}, done,
		"the refusal chunk is durable even though the next checkpoint never persisted")
	b5R131ThreeStarts(t, h.b5Host, saved, 1, ItemStateUndone)
}

func TestB5R131ApplyingListsOnlyThroughUndoCollector(t *testing.T) {
	h, it, payload := b5R131RefusalFixture(t, 2, 2)
	err := (memoryKind{}).Write(context.Background(), h, &it, payload)
	require.ErrorIs(t, err, errMemoryRefused)
	require.Equal(t, ItemStateApplying, it.State, "ruling 131 condition 1: the earlier addition keeps the item applying")
	require.Empty(t, it.Unverified, "Write is not a second listing writer when Undo will run")
	saved := b5R131SavedItem(t, h.b5Host)
	require.Equal(t, it, saved)
	done, err := h.Run().Receipts(&saved).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"memories/n1.md", "refused:" + b5TmpName(it, 2)}, done,
		"B5-14: the earlier addition's chunk precedes the refusal chunk")
	added, err := os.ReadFile(filepath.Join(b5TargetRoom(h.b5Host, "new-w"), "memories", "n1.md"))
	require.NoError(t, err, "the applying case actually added a file before the refusal")
	require.Equal(t, b5ImportedNote("n1", "n1", "new-w", "bundle n1"), string(added))
	require.Empty(t, b5MemoryLoop(t, h.b5Host, []JournalItem{saved}).UnverifiedAdditions(),
		"the name is not listed before the real Undo collector runs")
	require.ErrorIs(t, h.Run().KeepUnverified("memories/"+b5TmpName(it, 2)), ErrNoUndoCollector,
		"the real collector is unavailable outside Undo, not replaced by a test lister")
	b5R131ThreeStarts(t, h.b5Host, saved, 2, ItemStateUndone)
}

// Ruling 123 permits valid owned slash refs. An empty local folder is the
// ambiguous slash-ref case that must fail, including through real Write.
func TestB5R131RefusedCreateRejectsSlashRefWithoutListing(t *testing.T) {
	h, it, payload := b5R131RefusalFixture(t, 1, 1)
	it.Ref = "agent_memory:agent:w/"
	err := (memoryKind{}).Write(context.Background(), h, &it, payload)
	require.ErrorIs(t, err, ErrUnverifiedRefHasSlash, "ruling 131 condition 2: invalid owner form fails visibly")
	require.NotEqual(t, ErrUnverifiedRefHasSlash, err, "the sentinel is wrapped with item and temporary context")
	require.Contains(t, err.Error(), "list refused name memories/"+b5TmpName(it, 1))
	require.Contains(t, err.Error(), "has an empty local folder")
	b5R131RequireNoRefusedListing(t, h, it)
}

// Exercise the unsafe-path guard through the production receipt reader and
// exclusive create, not a fake memoryRefuse. A new immutable receipt plan
// models a damaged disk input; the original plan is never overwritten.
func TestB5R131RefusedCreateRejectsUnsafeTemporaryWithoutListing(t *testing.T) {
	h, it, payload := b5R131RefusalFixture(t, 1, 1)
	entries, err := h.Run().Receipts(&it).Planned()
	require.NoError(t, err)
	require.Len(t, entries, 1)
	fields := strings.Split(entries[0], "\t")
	require.Len(t, fields, 5, "the real plan has package, two hashes, temporary and final path")
	unsafeTmp := "memories/../memories/" + b5TmpName(it, 1)
	fields[3] = unsafeTmp
	it.Receipts += "-unsafe"
	require.NoError(t, h.Run().Receipts(&it).Plan([]string{strings.Join(fields, "\t")}),
		"real ReceiptLog stores the damaged-input fixture without mocking the parser")
	err = (memoryKind{}).Write(context.Background(), h, &it, payload)
	require.ErrorIs(t, err, ErrUnsafeUnverifiedPath, "ruling 131: a dot-segment temporary is never journaled")
	require.NotEqual(t, ErrUnsafeUnverifiedPath, err, "the sentinel is wrapped with the unsafe path")
	require.Contains(t, err.Error(), strconv.Quote(unsafeTmp))
	b5R131RequireNoRefusedListing(t, h, it)
}

func b5R131RequireNoRefusedListing(t *testing.T, h *b5R131JournalHost, it JournalItem) {
	t.Helper()
	require.Equal(t, ItemStateApplying, it.State, "validation fails before setting refused")
	require.Empty(t, it.Unverified, "no volatile unverified entry on validation failure")
	saved := b5R131SavedItem(t, h.b5Host)
	require.Equal(t, ItemStateApplying, saved.State, "no refused journal checkpoint on validation failure")
	require.Empty(t, saved.Unverified, "no journal unverified entry on validation failure")
	require.Len(t, h.checkpoints, 1, "only the prior applying checkpoint is allowed")
	require.Empty(t, b5MemoryLoop(t, h.b5Host, []JournalItem{saved}).UnverifiedAdditions())
	done, err := h.Run().Receipts(&saved).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"refused:" + b5TmpName(it, 1)}, done,
		"the real exclusive-create refusal was reached before listing validation failed")
	kept, err := os.ReadFile(filepath.Join(b5TargetRoom(h.b5Host, "new-w"), "memories", b5TmpName(it, 1)))
	require.NoError(t, err)
	require.Equal(t, b5R131CompetingBytes, string(kept), "validation errors do not change the competing file")
}
