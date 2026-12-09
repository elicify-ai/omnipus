package omnpkg_test

// base_undo_receipts_test.go — the r7 base helpers every lane shares (epic
// #1094 landing 1): the ReceiptLog over a PrivateStore (I29, S8 W5), the one
// person-undo comparison CheckUndoParts (I38, U2f and its consequences T33)
// and the target_name rule (CA ruling, 3 Dec 2026).
//
// Oracle: spec-base.md r7 S4 (ReceiptLog), S8 W5 and U2f, never read off the
// implementation.

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestBaseReceiptLog(t *testing.T) {
	newRun := func() (*omnpkg.RunContext, *fakePrivate) {
		p := newFakePrivate(t)
		return &omnpkg.RunContext{Private: p}, p
	}

	t.Run("entries_are_opaque_and_round_trip", func(t *testing.T) {
		run, _ := newRun()
		log := run.Receipts(&omnpkg.JournalItem{Receipts: "skill-notes"})
		plan := []string{"a/b.md", "", "naïve key", `x"y`, "line\nbreak"}
		require.NoError(t, log.Plan(plan))
		got, err := log.Planned()
		require.NoError(t, err)
		require.Equal(t, plan, got)
		require.NoError(t, log.Done([]string{"a/b.md", ""}))
		done, err := log.Completed()
		require.NoError(t, err)
		require.Equal(t, []string{"a/b.md", ""}, done)
	})

	t.Run("plan_is_written_once", func(t *testing.T) {
		run, _ := newRun()
		log := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		require.NoError(t, log.Plan([]string{"p"}))
		require.Error(t, log.Plan([]string{"q"}), "the plan file is immutable")
		got, err := log.Planned()
		require.NoError(t, err)
		require.Equal(t, []string{"p"}, got)
	})

	t.Run("no_plan_is_nil", func(t *testing.T) {
		run, _ := newRun()
		got, err := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"}).Planned()
		require.NoError(t, err)
		require.Nil(t, got)
	})

	t.Run("done_chunks_hold_1_to_20", func(t *testing.T) {
		run, _ := newRun()
		log := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		require.Error(t, log.Done(nil), "an empty chunk")
		require.Error(t, log.Done(make([]string, 21)), "21 entries")
		require.NoError(t, log.Done(make([]string, 20)), "20 entries")
		require.NoError(t, log.Done(make([]string, 1)), "1 entry")
		done, err := log.Completed()
		require.NoError(t, err)
		require.Len(t, done, 21)
	})

	t.Run("chunks_come_back_in_order_past_nine_and_without_checkpoints", func(t *testing.T) {
		run, _ := newRun()
		log := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		var want []string
		for i := 1; i <= 12; i++ {
			e := fmt.Sprintf("e%02d", i)
			want = append(want, e)
			require.NoError(t, log.Done([]string{e}))
		}
		// A second reader (a restart: no checkpoint carried the chunks) finds
		// every chunk by listing the store.
		again := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		done, err := again.Completed()
		require.NoError(t, err)
		require.Equal(t, want, done)
	})

	t.Run("two_items_never_see_each_other", func(t *testing.T) {
		run, _ := newRun()
		a := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		b := run.Receipts(&omnpkg.JournalItem{Receipts: "m10"})
		require.NoError(t, a.Done([]string{"from-a"}))
		require.NoError(t, b.Done([]string{"from-b"}))
		got, err := a.Completed()
		require.NoError(t, err)
		require.Equal(t, []string{"from-a"}, got)
	})

	t.Run("damaged_chunk_is_reported_never_counted_as_done", func(t *testing.T) {
		run, p := newRun()
		log := run.Receipts(&omnpkg.JournalItem{Receipts: "m1"})
		require.NoError(t, log.Done([]string{"ok"}))
		names, err := p.List("m1")
		require.NoError(t, err)
		require.Len(t, names, 1)
		p.put(strings.Replace(names[0], "000001", "000002", 1), []byte(`["torn`))
		got, err := log.Completed()
		require.ErrorIs(t, err, omnpkg.ErrReceiptChunkDamaged)
		require.Equal(t, []string{"ok"}, got, "entries before the damaged chunk are still returned")
	})

	t.Run("refusals_are_errors", func(t *testing.T) {
		run, p := newRun()
		require.Error(t, run.Receipts(&omnpkg.JournalItem{}).Done([]string{"x"}), "an item with no receipt log name")
		require.Error(t, run.Receipts(&omnpkg.JournalItem{Receipts: "a/b"}).Done([]string{"x"}), "a nested name")
		require.Error(t, (&omnpkg.RunContext{}).Receipts(&omnpkg.JournalItem{Receipts: "m"}).Done([]string{"x"}), "no private store")
		p.CreateErr = errors.New("disk full")
		require.Error(t, run.Receipts(&omnpkg.JournalItem{Receipts: "m"}).Done([]string{"x"}), "the store refuses")
	})
}

func TestBaseCheckUndoParts(t *testing.T) {
	changed := func(t *testing.T, err error, part string) {
		t.Helper()
		require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
		var pc *omnpkg.PartChangedError
		require.ErrorAs(t, err, &pc)
		require.Equal(t, part, pc.Part, "the error names the part")
	}
	approved := omnpkg.UndoParts{"file:p": "hp", "file:q": "hq"}

	t.Run("unchanged_two_file_merge_removes_p_then_q", func(t *testing.T) {
		live := omnpkg.UndoParts{"file:p": "hp", "file:q": "hq"}
		require.NoError(t, omnpkg.CheckUndoParts(approved, nil, live, nil))
		marks := omnpkg.UndoMarks{"file:p": {omnpkg.UndoEndAbsent}}
		delete(live, "file:p") // p removed
		require.NoError(t, omnpkg.CheckUndoParts(approved, marks, live, nil), "p is marked and absent; q approved")
		marks["file:q"] = []string{omnpkg.UndoEndAbsent}
		delete(live, "file:q")
		require.NoError(t, omnpkg.CheckUndoParts(approved, marks, live, nil), "a restart after both continues")
	})

	t.Run("marked_part_not_yet_removed_is_accepted", func(t *testing.T) {
		marks := omnpkg.UndoMarks{"file:p": {omnpkg.UndoEndAbsent}}
		live := omnpkg.UndoParts{"file:p": "hp", "file:q": "hq"}
		require.NoError(t, omnpkg.CheckUndoParts(approved, marks, live, nil), "crash between mark and removal")
	})

	t.Run("outside_removal_before_the_mark_is_a_change", func(t *testing.T) {
		marks := omnpkg.UndoMarks{"file:p": {omnpkg.UndoEndAbsent}}
		live := omnpkg.UndoParts{} // p is our removal; q vanished without a mark
		changed(t, omnpkg.CheckUndoParts(approved, marks, live, nil), "file:q")
	})

	t.Run("outside_edit_of_an_unmarked_part_is_a_change", func(t *testing.T) {
		live := omnpkg.UndoParts{"file:p": "hp", "file:q": "edited"}
		changed(t, omnpkg.CheckUndoParts(approved, nil, live, nil), "file:q")
	})

	t.Run("marked_part_with_a_foreign_hash_is_a_change", func(t *testing.T) {
		marks := omnpkg.UndoMarks{"file:p": {"hb"}}
		live := omnpkg.UndoParts{"file:p": "hx", "file:q": "hq"}
		changed(t, omnpkg.CheckUndoParts(approved, marks, live, nil), "file:p")
	})

	t.Run("a_note_written_after_decide_makes_the_cleaner_refuse", func(t *testing.T) {
		room := omnpkg.UndoParts{"memory:w/a.md": "ha"}
		live := omnpkg.UndoParts{"memory:w/a.md": "ha", "memory:w/late.md": "hl"}
		changed(t, omnpkg.CheckUndoParts(room, nil, live, []string{"memory:w/"}), "memory:w/late.md")
	})

	t.Run("owner_accepts_marked_absences_of_its_children", func(t *testing.T) {
		owner := omnpkg.UndoParts{"memory:w/a.md": "ha", "ws:record": "hr"}
		marks := omnpkg.UndoMarks{"memory:w/a.md": {omnpkg.UndoEndAbsent}}
		live := omnpkg.UndoParts{"ws:record": "hr"}
		require.NoError(t, omnpkg.CheckUndoParts(owner, marks, live, nil))
	})

	t.Run("restore_chain_C_to_B_to_A", func(t *testing.T) {
		chain := omnpkg.UndoParts{"ws:instructions": "hC"}
		marks := omnpkg.UndoMarks{"ws:instructions": {"hB"}}
		require.NoError(t, omnpkg.CheckUndoParts(chain, marks, omnpkg.UndoParts{"ws:instructions": "hC"}, nil), "before the first restore")
		require.NoError(t, omnpkg.CheckUndoParts(chain, marks, omnpkg.UndoParts{"ws:instructions": "hB"}, nil), "after C to B")
		marks["ws:instructions"] = append(marks["ws:instructions"], "hA")
		require.NoError(t, omnpkg.CheckUndoParts(chain, marks, omnpkg.UndoParts{"ws:instructions": "hA"}, nil), "after B to A")
		changed(t, omnpkg.CheckUndoParts(chain, marks, omnpkg.UndoParts{"ws:instructions": "hZ"}, nil), "ws:instructions")
	})

	t.Run("scope_limits_the_comparison", func(t *testing.T) {
		live := omnpkg.UndoParts{"file:p": "hp", "file:q": "edited", "task:t9": "new"}
		require.NoError(t, omnpkg.CheckUndoParts(approved, nil, live, []string{"file:p"}), "exact part")
		changed(t, omnpkg.CheckUndoParts(approved, nil, live, []string{"file:"}), "file:q")
		changed(t, omnpkg.CheckUndoParts(approved, nil, live, []string{"task:"}), "task:t9")
		require.NoError(t, omnpkg.CheckUndoParts(approved, nil, live, []string{"fil"}), "a scope entry that does not end in / or : is exact")
	})

	t.Run("first_offending_part_in_sorted_order", func(t *testing.T) {
		live := omnpkg.UndoParts{"file:p": "x", "file:q": "y"}
		changed(t, omnpkg.CheckUndoParts(approved, nil, live, nil), "file:p")
	})
}

func TestBaseRowTargetName(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  omnpkg.ItemRow
		ok   bool
	}{
		{"replace_with_target_and_name", omnpkg.ItemRow{Ref: "skill:a", Action: omnpkg.RowActionReplace, TargetID: "a", TargetName: "A"}, true},
		{"replace_with_target_no_name", omnpkg.ItemRow{Ref: "skill:a", Action: omnpkg.RowActionReplace, TargetID: "a"}, false},
		{"merge_with_target_blank_name", omnpkg.ItemRow{Ref: "workspace:w", Action: omnpkg.RowActionMerge, TargetID: "w", TargetName: "  "}, false},
		{"merge_one_choice_no_name", omnpkg.ItemRow{Ref: "workspace:w", Action: omnpkg.RowActionMerge,
			TargetChoices: []omnpkg.ItemTargetChoice{{ID: "w", Name: "W"}}}, false},
		{"merge_one_choice_named", omnpkg.ItemRow{Ref: "workspace:w", Action: omnpkg.RowActionMerge,
			TargetChoices: []omnpkg.ItemTargetChoice{{ID: "w", Name: "W"}}, TargetName: "W"}, true},
		{"replace_two_choices_none_chosen", omnpkg.ItemRow{Ref: "skill:a", Action: omnpkg.RowActionReplace,
			TargetChoices: []omnpkg.ItemTargetChoice{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}}, true},
		{"replace_two_choices_one_chosen_no_name", omnpkg.ItemRow{Ref: "skill:a", Action: omnpkg.RowActionReplace, TargetID: "b",
			TargetChoices: []omnpkg.ItemTargetChoice{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}}, false},
		{"add_needs_no_target_name", omnpkg.ItemRow{Ref: "skill:a", Action: omnpkg.RowActionAdd, TargetID: "a"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := omnpkg.CheckRowTargetName(tc.row)
			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.row.Ref, "the error names the row")
		})
	}
}
