package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-28 / F2: the real generic plan and phase/undo engines, on the real
// gateway Host, dispatch a newly registered kind in BOTH modes. Only that
// extension's own store is fake; no agent/skill/workspace claim is made here.
func TestB8GenericKind_ReplaceMergeAndUndo(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, policy := range []string{"automatic", "person"} {
			t.Run(mode+"_"+policy, func(t *testing.T) {
				api := packageAPI(t)
				dir := filepath.Join(api.homePath, "b8-generic-journal")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, private.Close()) })
				require.NoError(t, os.MkdirAll(filepath.Dir(b8ProbePath(api.homePath, "w0")), 0o700))
				require.NoError(t, os.WriteFile(b8ProbePath(api.homePath, "w0"), []byte("before"), 0o600))
				h := api.newPackageHost("alice", &omnpkg.RunContext{Mode: mode, Private: private})
				plan, err := omnpkg.PlanKinds(packageCtx(t), h, nil, []omnpkg.ManifestElement{{Type: b8ProbeType, SourceID: "w0", Name: "Future widget"}}, nil, false)
				require.NoError(t, err)
				require.Len(t, plan.Items, 1, "new type is not silently discarded")
				require.Equal(t, mode, plan.Items[0].Action)
				require.Equal(t, "w0", plan.Items[0].Target)
				journal := omnpkg.JournalFile{Version: 2, StagingID: "b8-generic", State: omnpkg.JournalStarted, Mode: mode, Items: plan.Items}
				var checkpoints []omnpkg.JournalFile
				persist := func(items []omnpkg.JournalItem) error {
					journal.Items = items
					if writeErr := omnpkg.WriteJournal(dir, journal); writeErr != nil {
						return writeErr
					}
					// Snapshot by value, including maps, rather than retaining aliases.
					body, marshalErr := json.Marshal(journal)
					if marshalErr != nil {
						return marshalErr
					}
					var saved omnpkg.JournalFile
					if unmarshalErr := json.Unmarshal(body, &saved); unmarshalErr != nil {
						return unmarshalErr
					}
					checkpoints = append(checkpoints, saved)
					return nil
				}
				loop := omnpkg.NewImportLoop(h, nil, nil, plan.Items, persist)
				h.checkpoint = func() error { return persist(loop.Items()) }
				require.NoError(t, loop.RunPhase(packageCtx(t), 10))
				require.Equal(t, "imported", string(fileBytes(t, b8ProbePath(api.homePath, "w0"))), "real generic Write call changed the extension store")
				require.NotEmpty(t, checkpoints)
				require.Equal(t, omnpkg.ItemStateApplying, checkpoints[0].Items[0].State, "write-ahead belongs to the real engine")
				items := loop.Items()
				require.Equal(t, omnpkg.ItemStatePublished, items[0].State)
				require.Equal(t, sha256hex([]byte("imported")), items[0].WrittenFingerprint)
				require.Equal(t, "before", string(fileBytes(t, filepath.Join(dir, "private", items[0].Before))))
				h.Run().UndoPolicy = policy
				journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, policy
				if policy == "person" {
					require.Empty(t, loop.DecidePerson(packageCtx(t)))
				}
				require.NoError(t, persist(loop.Items()))
				loop.SetUndoMarks(nil, func(marks omnpkg.UndoMarks) error {
					journal.UndoMarks = marks
					return omnpkg.WriteJournal(dir, journal)
				})
				if policy == "person" {
					require.Empty(t, loop.UndoPerson(packageCtx(t)))
				} else {
					require.Empty(t, loop.Undo(packageCtx(t), func(int) bool { return true }))
				}
				require.Equal(t, "before", string(fileBytes(t, b8ProbePath(api.homePath, "w0"))))
				require.Equal(t, omnpkg.ItemStateUndone, loop.Items()[0].State)
				saved, err := omnpkg.ReadJournal(dir)
				require.NoError(t, err)
				require.Equal(t, omnpkg.ItemStateUndone, saved.Items[0].State, "inverse outcome durable, not only an in-memory call")
			})
		}
	}
}
