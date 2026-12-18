package omnpkg_test

import (
	"context"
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

// CA173 addendum 4.2 explicitly permits a fault on the second done-chunk
// write to model the crash boundary: no final tail receipt can become durable.
// This is only the private filesystem edge; ReceiptLog and the file kind stay
// real. Every other operation uses the real exclusive-create DirStore.
// The separately retained parent probe has NO such fault.
type b8ReceiptChunkFaultStore struct {
	omnpkg.PrivateStore
	name     string
	fault    error
	attempts []string
}

func (s *b8ReceiptChunkFaultStore) Create(name string) (io.WriteCloser, error) {
	if name == s.name {
		s.attempts = append(s.attempts, name)
		return nil, s.fault
	}
	return s.PrivateStore.Create(name)
}

// CA173 addendum 4.2, base W5/P4/U1: RETURNING an error leaves the writer
// alive to flush all successful exclusive creates, unlike S-24a/c's crash.
// Expected counts come from 25 planned minus competitor 24 minus failed 25.
func TestB8Receipts_ReturnedErrorFlushesSuccessfulTailAndKeepsCompetitor(t *testing.T) {
	for _, identical := range []bool{false, true} {
		t.Run(fmt.Sprintf("identical_competitor_%v", identical), func(t *testing.T) {
			h := wiHost(t, "s1")
			h.RunCtx.Mode = "merge"
			h.RunCtx.Decisions = map[string]omnpkg.Decision{"workspace:" + wiSrc: {Action: "merge", TargetID: "s1"}}
			wiExisting(t, h.Home())
			for i := 1; i <= 10; i++ {
				wiPut(t, h.Home(), "s1", fmt.Sprintf("original-%02d.md", i), fmt.Sprintf("original %d", i))
			}
			private, err := omnpkg.OpenDirStore(filepath.Join(h.Home(), "b8-returned-error-private"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, private.Close()) })
			h.RunCtx.Private = private
			incoming := map[string]string{}
			for i := 1; i <= 25; i++ {
				incoming[fmt.Sprintf("n%02d.md", i)] = fmt.Sprintf("bundle %d", i)
			}
			el, payload := wiFilesElement(incoming)
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, payload, false)
			require.Equal(t, omnpkg.ItemActionMerge, it.Action)
			competitor := "outside person's different file"
			if identical {
				competitor = "bundle 24"
			}
			wiPut(t, h.Home(), "s1", "n24.md", competitor)
			fault := errors.New("b8 test: source read interrupted at note 25")
			calls := 0
			err = wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it,
				b8ReadFaultPayload{b6Payload: payload, path: wiPkg("n25.md"), fault: fault, calls: &calls})
			require.ErrorIs(t, err, fault)
			require.Equal(t, 1, calls, "instrument: late source-read edge reached exactly once")
			require.Equal(t, omnpkg.ItemStateApplying, it.State)
			done := wiDone(t, h, it)
			require.Len(t, done, 23, "W5: 20 full-chunk successes plus 3 end-of-step successes")
			for i := 1; i <= 25; i++ {
				require.Equal(t, i <= 23, wiDoneMentions(done, fmt.Sprintf("n%02d.md", i)),
					"W5/P4: exactly successful exclusive creates 1–23, never competitor 24 or failed read 25; note %d", i)
			}
			chunks, err := private.List(it.Receipts + ".done-")
			require.NoError(t, err)
			require.Equal(t, []string{it.Receipts + ".done-000001", it.Receipts + ".done-000002"}, chunks)
			// W5: 20 in the full chunk, then exactly the 3 successful tail
			// additions. Check boundaries, not only the combined membership.
			for n, size := range []int{20, 3} {
				r, openErr := private.Open(chunks[n])
				require.NoError(t, openErr)
				raw, readErr := io.ReadAll(r)
				require.NoError(t, readErr)
				require.NoError(t, r.Close())
				var entries []string
				require.NoError(t, json.Unmarshal(raw, &entries))
				require.Len(t, entries, size, "W5: exact chunk %d boundary", n+1)
				for i := 1; i <= 25; i++ {
					want := (n == 0 && i <= 20) || (n == 1 && i >= 21 && i <= 23)
					require.Equal(t, want, wiDoneMentions(entries, fmt.Sprintf("n%02d.md", i)), "chunk %d note %d", n+1, i)
				}
			}
			for i := 21; i <= 23; i++ {
				body, present := wiRead(t, h.Home(), "s1", fmt.Sprintf("n%02d.md", i))
				require.True(t, present)
				require.Equal(t, fmt.Sprintf("bundle %d", i), body)
			}
			wiPut(t, h.Home(), "s1", "n04.md", "outside edit of recorded addition")
			loop := wiUndoLoop(t, h, wiKind(t, omnpkg.ElementTypeWorkFiles), it)
			require.Empty(t, loop.Undo(context.Background(), undoAll))
			for i := 1; i <= 23; i++ {
				_, present := wiRead(t, h.Home(), "s1", fmt.Sprintf("n%02d.md", i))
				require.False(t, present, "U1: every recorded note is removed, including tail note %d", i)
			}
			body, present := wiRead(t, h.Home(), "s1", "n24.md")
			require.True(t, present, "P4: refused exclusive create remains the competitor's")
			require.Equal(t, competitor, body)
			_, present = wiRead(t, h.Home(), "s1", "n25.md")
			require.False(t, present, "failed source read never creates note 25")
			// CA173 addenda 5/6: planned at Plan, no durable done entry;
			// the kept competitor is named regardless of equal/different bytes.
			require.Equal(t, []string{"unverified_addition:workspace:src1/work/n24.md"}, loop.UnverifiedAdditions(),
				"CA173.5/P4: report exactly the kept unproven competitor, never recorded 1–23 or absent 25")
			for i := 1; i <= 10; i++ {
				body, present = wiRead(t, h.Home(), "s1", fmt.Sprintf("original-%02d.md", i))
				require.True(t, present)
				require.Equal(t, fmt.Sprintf("original %d", i), body)
			}
			require.FileExists(t, filepath.Join(h.Home(), "workspaces", "s1.json"))
			raw, err := os.ReadFile(filepath.Join(h.Home(), "workspaces", "s1", "work", "notes", "a.md"))
			require.NoError(t, err)
			require.Equal(t, []byte("mine"), raw)
		})
	}
}
