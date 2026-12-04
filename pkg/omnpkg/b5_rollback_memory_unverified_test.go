package omnpkg_test

// These probes separate missing registry wiring from the concrete kind's
// required KeepUnverified call. The test-only accessor changes no production
// API. The crash fixture is derived from B5-14 / B5-RM-03, not BE5's source.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestB5RollbackMemoryKindListsUnverified(t *testing.T) {
	var kind omnpkg.ItemKind
	for _, k := range omnpkg.Kinds() {
		if k.Info().Type == "agent_memory" {
			kind = k
		}
	}
	b5RollbackMemoryAssertions(t, kind)
}

func b5RollbackConcreteMemoryCrash(t *testing.T, policy string) (*b5RollbackDiskRun, string) {
	t.Helper()
	const identity = "b5-concrete-crash"
	const rel = "memories/.import-" + identity + "-1.tmp" // B5-14, planned name is intent, not ownership
	const finalPath = "omnipus/memory/agent/w/memories/n1.md"
	const finalBytes = "planned final bytes, never linked"
	f := &b5RollbackDiskRun{home: t.TempDir(), dir: t.TempDir(), kind: omnpkg.B5RollbackMemoryKindForTest()}
	require.Equal(t, "agent_memory", f.kind.Info().Type, "instrument: concrete probe is the real memory kind")
	it := omnpkg.JournalItem{Ref: "agent_memory:agent:w", Kind: "agent_memory", Target: "here-w", Owner: "agent:w",
		OwnerTarget: "here-w", Identity: identity, Receipts: "b5-crash-memory", Action: omnpkg.ItemActionMerge,
		State: omnpkg.ItemStateApplying, Phase: 20}
	f.j = omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, Mode: "merge", State: omnpkg.JournalRollingBack,
		UndoPolicy: policy, Items: []omnpkg.JournalItem{it}}
	require.NoError(t, omnpkg.WriteJournal(f.dir, f.j))
	b5RollbackOpen(t, f)
	t.Cleanup(func() { require.NoError(t, f.private.Close()) })
	// B5-14 defines the immutable {path,sha256,tmp} intent. There is NO
	// done receipt and no same-file final. This is a crash-state fixture,
	// deliberately not a claim that the concrete kind's Write ran.
	entry, err := json.Marshal(map[string]string{"path": finalPath, "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(finalBytes))), "tmp": rel})
	require.NoError(t, err)
	log := f.h.Run().Receipts(&it)
	require.NoError(t, log.Plan([]string{string(entry)}))
	done, err := log.Completed()
	require.NoError(t, err)
	require.Empty(t, done, "instrument: no durable creation proof exists")
	f.room = filepath.Join(f.home, "agents", "here-w", ".omnipus")
	require.NoError(t, os.MkdirAll(filepath.Join(f.room, "memories"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(f.room, filepath.FromSlash(rel)), []byte(b5RollbackBytes), 0o600))
	require.NoFileExists(t, filepath.Join(f.room, "memories", "n1.md"), "instrument: no final link can prove ownership")
	b5RollbackFile(t, f.room, rel, b5RollbackBytes)
	return f, rel
}

func TestB5RollbackConcreteMemoryKindListsUnverified(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			f, rel := b5RollbackConcreteMemoryCrash(t, policy)
			errs := b5RollbackUndo(t, f, false) // actual Undo/UndoPerson, persisted act intent
			b5RollbackFile(t, f.room, rel, b5RollbackBytes)
			b5RollbackNoCollector(t, f)
			if len(errs) != 0 || len(f.loop.UnverifiedAdditions()) == 0 {
				t.Fatalf("BLOCKED: concrete memory kind Undo has not implemented the required KeepUnverified listing — B5-R5-03 / B5-RM-03 / L-W / CA 78; undo_errors=%v listed=%v", errs, f.loop.UnverifiedAdditions())
			}
			b5RollbackListing(t, f, "agent_memory:agent:w", rel, omnpkg.ItemStateUndone)
			for start := 1; start <= 2; start++ {
				b5RollbackOpen(t, f)
				require.Empty(t, b5RollbackUndo(t, f, false), "uncertain file must not cause an incomplete undo on start %d", start)
				b5RollbackFile(t, f.room, rel, b5RollbackBytes)
				b5RollbackListing(t, f, "agent_memory:agent:w", rel, omnpkg.ItemStateUndone)
				b5RollbackNoCollector(t, f)
			}
		})
	}
}
