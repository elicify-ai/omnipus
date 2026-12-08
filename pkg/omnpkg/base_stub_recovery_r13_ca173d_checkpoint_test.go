package omnpkg

// CA173 addendum 4.1 + base P2/U2a/U2c/J2: a failed kept checkpoint stops
// person undo before the next item. Internal package permits identity checks
// against errStopUndo; no production export or duplicate stop sentinel.
import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ca173dCheckpointKind = "ca173d_checkpoint_store"

type ca173dCheckpointHost struct {
	Host // unused services fail loudly rather than fake successful behavior
	home string
	run  RunContext
}

func (h *ca173dCheckpointHost) Home() string     { return h.home }
func (h *ca173dCheckpointHost) Run() *RunContext { return &h.run }

func ca173dHash(raw []byte) string    { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func ca173dPart(target string) string { return "fixture:" + target }

type ca173dCheckpointStore struct {
	ItemKind // only the store's Info, Changed and Undo edges are supplied
	inverse  []JournalItem
	guarded  []bool
}

func (*ca173dCheckpointStore) Info() KindInfo {
	return KindInfo{Type: ca173dCheckpointKind, WritePhase: PhaseBeforeAgents}
}

func (*ca173dCheckpointStore) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	raw, err := os.ReadFile(filepath.Join(h.Home(), it.Target))
	if err != nil {
		return false, "", nil, err
	}
	return false, "", UndoParts{ca173dPart(it.Target): ca173dHash(raw)}, nil
}

// A real before-image restore at the store edge. No P2 or stop logic here:
// accidentally dispatching either item is visible in calls, bytes and marks.
func (k *ca173dCheckpointStore) Undo(_ context.Context, h Host, it JournalItem) error {
	k.inverse = append(k.inverse, it)
	guard := h.Run().Guard
	k.guarded = append(k.guarded, guard != nil)
	r, err := h.Run().Private.Open(it.Before)
	if err != nil {
		return err
	}
	defer r.Close()
	before, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if guard != nil {
		live, readErr := os.ReadFile(filepath.Join(h.Home(), it.Target))
		if readErr != nil {
			return readErr
		}
		part := ca173dPart(it.Target)
		if err := CheckUndoParts(guard.Approved, guard.Marks, UndoParts{part: ca173dHash(live)}, []string{part}); err != nil {
			return err
		}
		if err := guard.Mark(map[string]string{part: ca173dHash(before)}); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(h.Home(), it.Target), before, 0o600)
}

type ca173dCheckpointFixture struct {
	host         *ca173dCheckpointHost
	kind         *ca173dCheckpointStore
	loop         *ImportLoop
	journal      JournalFile
	initial      []JournalItem
	checkpoint   error
	failedWrites int
	saveCalls    int
	markCalls    int
}

func ca173dNewCheckpointFixture(t *testing.T, policy string) *ca173dCheckpointFixture {
	t.Helper()
	// Retained scratch, no cleanup/removal. Every run prints its evidence path.
	home, err := os.MkdirTemp("", "ca173d-kept-checkpoint-")
	require.NoError(t, err)
	t.Logf("retained checkpoint evidence: %s", home)
	private, err := OpenDirStore(filepath.Join(home, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, private.Close()) })
	f := &ca173dCheckpointFixture{
		host: &ca173dCheckpointHost{home: home, run: RunContext{UndoPolicy: policy, Private: private}},
		kind: &ca173dCheckpointStore{}, checkpoint: errors.New("ca173d: kept checkpoint disk fault"),
		journal: JournalFile{Version: JournalVersionItems, State: JournalRollingBack, UndoPolicy: policy, Mode: "merge"},
	}
	// J2: phase 30 is encountered first; the phase-10 item is LATER in undo
	// order despite its earlier plan index. Neither item is an owner.
	f.journal.Items = []JournalItem{
		{Kind: ca173dCheckpointKind, Ref: ca173dCheckpointKind + ":later", Target: "later", Phase: 10, Action: ItemActionReplace, State: ItemStateWritten, Before: "later.before"},
		{Kind: ca173dCheckpointKind, Ref: ca173dCheckpointKind + ":merge", Target: "merge", Phase: 30, Action: ItemActionMerge, State: ItemStateApplying, Before: "merge.before"},
	}
	for _, it := range f.journal.Items {
		w, createErr := private.Create(it.Before)
		require.NoError(t, createErr)
		_, writeErr := w.Write([]byte("before:" + it.Target))
		require.NoError(t, writeErr)
		require.NoError(t, w.Close())
		require.NoError(t, os.WriteFile(filepath.Join(home, it.Target), []byte("imported:"+it.Target), 0o600))
	}
	armed := false
	f.loop = NewImportLoop(f.host, []ItemKind{f.kind}, nil, f.journal.Items, func(items []JournalItem) error {
		f.saveCalls++
		if armed && f.failedWrites == 0 && items[1].State == ItemStateKept {
			f.failedWrites++ // fail ONLY this write: a wrong continuation can persist
			return f.checkpoint
		}
		next, readErr := ReadJournal(home)
		if readErr != nil {
			return readErr
		}
		next.Items = items
		return WriteJournal(home, next)
	})
	if policy == UndoPerson {
		require.Empty(t, f.loop.DecidePerson(context.Background()))
		for _, it := range f.loop.Items() {
			require.Equal(t, UndoParts{ca173dPart(it.Target): ca173dHash([]byte("imported:" + it.Target))}, it.Approved,
				"instrument: the real decide pass approves both unchanged stores; no keep hides the fault")
		}
	}
	f.initial = f.loop.Items()
	f.journal.Items = f.initial
	require.NoError(t, WriteJournal(home, f.journal), "W7: durable intent/decisions before act")
	f.loop.SetUndoMarks(nil, func(marks UndoMarks) error {
		f.markCalls++
		next, readErr := ReadJournal(home)
		if readErr != nil {
			return readErr
		}
		next.UndoMarks = marks
		return WriteJournal(home, next)
	})
	armed = true
	return f
}

func TestR13Recovery_CA173DPersonKeptCheckpointFailureStops(t *testing.T) {
	f := ca173dNewCheckpointFixture(t, UndoPerson)
	errs := f.loop.UndoPerson(context.Background())
	require.NotEmpty(t, errs, "instrument: the failed kept checkpoint must be reported")
	assert.Equal(t, "omnpkg: checkpoint kept "+f.initial[1].Ref+": "+f.checkpoint.Error(), errs[0].Error())
	assert.ErrorIs(t, errs[0], f.checkpoint)
	assert.ErrorIs(t, errors.Join(errs...), errStopUndo, "CA173d: person undo must propagate the actual stop sentinel")
	assert.Len(t, errs, 2, "checkpoint cause plus stop; no later inverse error")
	assert.Equal(t, 1, f.failedWrites)
	assert.Equal(t, 1, f.saveCalls, "CA173d: nothing checkpoints after the failed kept write")
	assert.Empty(t, f.kind.inverse, "CA173d/P2: neither the unprovable merge nor the later item is inversed")
	assert.Equal(t, 0, f.markCalls, "no later destructive mark is attempted")
	assert.Empty(t, f.loop.UndoMarks())
	want := append([]JournalItem(nil), f.initial...)
	want[1].State, want[1].KeptReason = ItemStateKept, UndoKeptUnverifiedItem
	assert.Equal(t, want, f.loop.Items(), "later item remains written, not undone")
	got, err := ReadJournal(f.host.Home())
	require.NoError(t, err)
	assert.Equal(t, f.journal, got, "failed kept write leaves the durable journal unchanged, including later item")
	for _, target := range []string{"merge", "later"} {
		raw, readErr := os.ReadFile(filepath.Join(f.host.Home(), target))
		require.NoError(t, readErr)
		assert.Equal(t, []byte("imported:"+target), raw, "neither item's before-image is restored")
	}
}

func TestR13Recovery_CA173DAutomaticKeptCheckpointFailureContinues(t *testing.T) {
	f := ca173dNewCheckpointFixture(t, UndoAutomatic)
	errs := f.loop.Undo(context.Background(), func(int) bool { return true })
	require.Len(t, errs, 1, "CA173d: automatic reports the checkpoint cause but does not stop")
	require.ErrorIs(t, errs[0], f.checkpoint)
	require.Equal(t, "omnpkg: checkpoint kept "+f.initial[1].Ref+": "+f.checkpoint.Error(), errs[0].Error())
	require.NotErrorIs(t, errors.Join(errs...), errStopUndo)
	require.Equal(t, 1, f.failedWrites)
	require.Equal(t, 2, f.saveCalls, "failed kept write followed by successful later-item checkpoint")
	require.Equal(t, []JournalItem{f.initial[0]}, f.kind.inverse, "instrument: same real inverse is reachable on automatic continuation")
	require.Equal(t, []bool{false}, f.kind.guarded)
	require.Equal(t, 0, f.markCalls)
	require.Empty(t, f.loop.UndoMarks())
	want := append([]JournalItem(nil), f.initial...)
	want[1].State, want[1].KeptReason = ItemStateKept, UndoKeptUnverifiedItem
	want[0].State = ItemStateUndone
	require.Equal(t, want, f.loop.Items())
	got, err := ReadJournal(f.host.Home())
	require.NoError(t, err)
	require.Equal(t, want, got.Items, "automatic continuation durably records only the proven inverse")
	for target, body := range map[string]string{"merge": "imported:merge", "later": "before:later"} {
		raw, readErr := os.ReadFile(filepath.Join(f.host.Home(), target))
		require.NoError(t, readErr)
		require.Equal(t, []byte(body), raw)
	}
}
