package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func b8ProbeObservations(t *testing.T, home, target string) []b8ProbeObservation {
	t.Helper()
	f, err := os.Open(filepath.Join(home, "b8-probe", "observed-"+target))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	decoder := json.NewDecoder(f)
	var all []b8ProbeObservation
	for {
		var obs b8ProbeObservation
		err := decoder.Decode(&obs)
		if errors.Is(err, io.EOF) {
			return all
		}
		require.NoError(t, err, "unreadable observation cannot count as no call")
		all = append(all, obs)
	}
}

// B8T-26 / DB8-7 / S-21b: durable input journals with 0, 1 and n completed
// inverses. The real gateway boot path must resume BACKWARDS for both policies,
// even though every un-reversed fake-kind item answers Present=true.
func TestB8Recovery_ReverseIntentAndPersistedPolicy(t *testing.T) {
	for _, policy := range []string{"automatic", "person"} {
		for _, completed := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s_after_%d", policy, completed), func(t *testing.T) {
				api := packageAPI(t)
				_, input := b8SeedProbeJournal(t, api, omnpkg.JournalRollingBack, policy, completed)
				for i, it := range input.Items {
					raw := fileBytes(t, b8ProbePath(api.homePath, it.Target))
					if i < 3-completed {
						require.Equal(t, "imported", string(raw), "positive control: inverse still needed")
					} else {
						require.Equal(t, "before", string(raw))
					}
				}
				require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
				for i, it := range input.Items {
					require.Equal(t, "before", string(fileBytes(t, b8ProbePath(api.homePath, it.Target))), "reverse intent is never completed forwards")
					calls := b8ProbeObservations(t, api.homePath, it.Target)
					if i >= 3-completed {
						require.Empty(t, calls, "already undone items have no inverse call")
						continue
					}
					require.Len(t, calls, 1, "one real dispatch to the unknown kind")
					require.Equal(t, policy, calls[0].Policy, "persisted policy, never inferred from live presence")
					require.Equal(t, "rolling_back", calls[0].JournalState, "reverse intent durable BEFORE mutation")
					require.Equal(t, policy == "person", calls[0].GuardPresent)
					if policy == "person" {
						require.Equal(t, omnpkg.UndoParts{b8ProbePart(it.Target): sha256hex([]byte("imported"))}, calls[0].Approved, "original approved parts persisted, not recaptured")
						// Ruling 169 / U2d-f: omitempty decodes no marks as nil;
						// every independently expected nonempty set stays exact.
						var wantMarks omnpkg.UndoMarks
						for n := i + 1; n < 3; n++ {
							if wantMarks == nil {
								wantMarks = omnpkg.UndoMarks{}
							}
							wantMarks[b8ProbePart(fmt.Sprintf("w%d", n))] = []string{sha256hex([]byte("before"))}
						}
						require.Equal(t, wantMarks, calls[0].Marks, "higher-index own inverse marks survive into each next step")
					} else {
						require.Empty(t, calls[0].Marks, "automatic undo invents no person marks")
					}
				}
			})
		}
	}
}

// B8T-26 / U2d-f: the real inverse dispatcher is interrupted by the fake kind,
// not by a forged final outcome. A new gateway recovery call must accept its
// own durable progress; an unmarked outside edit remains kept.
func TestB8Recovery_RestartOwnProgressAndOutsideEdit(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(fmt.Sprintf("outside_%v", outside), func(t *testing.T) {
			api := packageAPI(t)
			dir, _ := b8SeedProbeJournal(t, api, omnpkg.JournalRollingBack, "person", 0)
			require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "b8-probe", "pause"), []byte("w1"), 0o600))
			require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
			first, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err, "interrupted reverse journal must survive")
			require.Equal(t, omnpkg.JournalRollbackIncomplete, first.State)
			require.Equal(t, "person", first.UndoPolicy)
			require.Equal(t, "before", string(fileBytes(t, b8ProbePath(api.homePath, "w2"))), "instrument: a real first inverse happened")
			require.Equal(t, "imported", string(fileBytes(t, b8ProbePath(api.homePath, "w1"))), "interrupted item not restored yet")
			require.Equal(t, []string{sha256hex([]byte("before"))}, first.UndoMarks[b8ProbePart("w2")])
			// Release the synthetic process-edge fault without deleting anything.
			require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "b8-probe", "pause"), nil, 0o600))
			if outside {
				require.NoError(t, os.WriteFile(b8ProbePath(api.homePath, "w1"), []byte("outside"), 0o600))
			}
			require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
			want := "before"
			if outside {
				want = "outside"
			}
			require.Equal(t, want, string(fileBytes(t, b8ProbePath(api.homePath, "w1"))), "own progress finishes, unmarked outside write does not")
			for _, target := range []string{"w0", "w2"} {
				require.Equal(t, "before", string(fileBytes(t, b8ProbePath(api.homePath, target))))
				require.Len(t, b8ProbeObservations(t, api.homePath, target), 1, "a finished inverse is never repeated")
			}
			calls := b8ProbeObservations(t, api.homePath, "w1")
			require.Len(t, calls, 2, "failed attempt plus recovery attempt, not a reread-only simulation")
			require.Equal(t, omnpkg.UndoParts{b8ProbePart("w1"): sha256hex([]byte("imported"))}, calls[1].Approved, "restart must not approve the outside edit")
		})
	}
}
