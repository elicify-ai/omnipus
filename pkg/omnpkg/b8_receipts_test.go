package omnpkg_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// Payload read is a process edge. The file writer, exclusive-create rule,
// real on-disk PrivateStore/ReceiptLog and reverse engine are not replaced.
// A source-read error alone permits W5's end flush. The S-24a/c crash row
// also faults the second done-chunk write before it can become durable
// (CA173 addendum 4.2), leaving three real creates unrecorded.
type b8ReadFaultPayload struct {
	b6Payload
	path  string
	fault error
	calls *int
}

func (p b8ReadFaultPayload) Open(path string) (io.ReadCloser, error) {
	if path == p.path {
		(*p.calls)++
		return nil, p.fault
	}
	return p.b6Payload.Open(path)
}

// B8T-11 / B8T-29 / D8-17 / S-24a,b,c. Existing owners keep all their
// original work. Only done-chunk proof owns a file, NEVER equal bytes.
func TestB8Receipts_ChunkBoundaryAndIdenticalCompetitor(t *testing.T) {
	for _, identical := range []bool{false, true} {
		t.Run(fmt.Sprintf("identical_competitor_%v", identical), func(t *testing.T) {
			h := wiHost(t, "s1")
			h.RunCtx.Mode = "merge"
			h.RunCtx.Decisions = map[string]omnpkg.Decision{"workspace:" + wiSrc: {Action: "merge", TargetID: "s1"}}
			wiExisting(t, h.Home())
			for i := 1; i <= 10; i++ {
				wiPut(t, h.Home(), "s1", fmt.Sprintf("original-%02d.md", i), fmt.Sprintf("original %d", i))
			}
			private, err := omnpkg.OpenDirStore(filepath.Join(h.Home(), "b8-private"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, private.Close()) })
			h.RunCtx.Private = private
			incoming := map[string]string{}
			for i := 1; i <= 25; i++ {
				incoming[fmt.Sprintf("n%02d.md", i)] = fmt.Sprintf("bundle %d", i)
			}
			el, payload := wiFilesElement(incoming)
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, payload, false)
			require.Equal(t, "merge", it.Action)
			competitor := "outside person's different file"
			if identical {
				competitor = "bundle 24"
			}
			// After the plan, before its exclusive create: equal bytes do not
			// make this competitor ours.
			wiPut(t, h.Home(), "s1", "n24.md", competitor)
			// CA173 addendum 4.2: model loss of the tail receipt at the
			// specifically allowed second-chunk boundary, not a returned
			// source error alone. No candidate or done entry is fabricated.
			crashStore := &b8ReceiptChunkFaultStore{
				PrivateStore: private, name: it.Receipts + ".done-000002",
				fault: errors.New("b8 test: second done chunk interrupted before publication"),
			}
			h.RunCtx.Private = crashStore
			fault := errors.New("b8 test: source read interrupted at note 25")
			calls := 0
			err = wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, b8ReadFaultPayload{b6Payload: payload, path: wiPkg("n25.md"), fault: fault, calls: &calls})
			require.ErrorIs(t, err, fault)
			require.Equal(t, 1, calls, "instrument: the intended late source-read edge was actually reached")
			require.Equal(t, []string{it.Receipts + ".done-000002"}, crashStore.attempts,
				"instrument: the end flush reached the unavailable second chunk exactly once")
			h.RunCtx.Private = private // next start: the ordinary store is available again
			require.Equal(t, omnpkg.ItemStateApplying, it.State, "no final marker before all planned additions settle")
			done := wiDone(t, h, it)
			for i := 1; i <= 25; i++ {
				require.Equal(t, i <= 20, wiDoneMentions(done, fmt.Sprintf("n%02d.md", i)), "W5: first 20 only, note %d", i)
			}
			chunks, err := private.List(it.Receipts + ".done-")
			require.NoError(t, err)
			require.Len(t, chunks, 1, "one successful immutable chunk of 20, no fictitious final chunk")
			for i := 21; i <= 23; i++ {
				body, present := wiRead(t, h.Home(), "s1", fmt.Sprintf("n%02d.md", i))
				require.True(t, present)
				require.Equal(t, fmt.Sprintf("bundle %d", i), body)
			}
			wiPut(t, h.Home(), "s1", "n04.md", "outside edit of recorded addition")
			loop := wiUndoLoop(t, h, wiKind(t, omnpkg.ElementTypeWorkFiles), it)
			require.Empty(t, loop.Undo(context.Background(), undoAll))
			for i := 1; i <= 20; i++ {
				_, present := wiRead(t, h.Home(), "s1", fmt.Sprintf("n%02d.md", i))
				require.False(t, present, "automatic undo removes owned note %d even after an edit", i)
			}
			for i := 21; i <= 23; i++ {
				body, present := wiRead(t, h.Home(), "s1", fmt.Sprintf("n%02d.md", i))
				require.True(t, present)
				require.Equal(t, fmt.Sprintf("bundle %d", i), body)
			}
			body, present := wiRead(t, h.Home(), "s1", "n24.md")
			require.True(t, present)
			require.Equal(t, competitor, body)
			_, present = wiRead(t, h.Home(), "s1", "n25.md")
			require.False(t, present, "the failed source read created nothing")
			want := []string{}
			for i := 21; i <= 24; i++ {
				want = append(want, fmt.Sprintf("unverified_addition:workspace:src1/work/n%02d.md", i))
			}
			require.Equal(t, want, loop.UnverifiedAdditions(), "CA123 owner names; no plan-only file silently discarded")
			for i := 1; i <= 10; i++ {
				body, present = wiRead(t, h.Home(), "s1", fmt.Sprintf("original-%02d.md", i))
				require.True(t, present)
				require.Equal(t, fmt.Sprintf("original %d", i), body)
			}
			require.FileExists(t, filepath.Join(h.Home(), "workspaces", "s1.json"), "existing owner is never cascade-deleted")
			_, err = os.Stat(filepath.Join(h.Home(), "workspaces", "s1", "work", "notes", "a.md"))
			require.NoError(t, err, "pre-existing nested work is not cleaned away")
		})
	}
}
