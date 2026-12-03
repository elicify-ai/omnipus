package omnpkg

// base_left_out_registry_internal_test.go — CA rulings 43 (c) and 44: the
// bundle-wide "not exported" rows of the owned types come from the kind
// registry, never from kind names in plan.go (F2). Per include option: a
// registered owned kind left unticked gives one row with its own type and a
// generic text; ticked gives none; no registered kind gives one generic row
// whose type comes from the one fixed table (memory -> agent_memory, files
// -> work_files, knowledge -> knowledge). Session and team rows are
// unchanged.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type leftOutRow struct{ typ, reason, msg string }

func bundleWideRows(rows []LeftOutItem) []leftOutRow {
	var out []leftOutRow
	for _, r := range rows {
		if r.SourceID == "" {
			out = append(out, leftOutRow{r.Type, r.Reason, r.Message})
		}
	}
	return out
}

func TestBaseLeftOutFromRegistry(t *testing.T) {
	session := leftOutRow{LeftOutTypeSession, LeftOutReasonTypeNotExport, "This agent's chats are not included."}
	team := leftOutRow{LeftOutTypeTeam, LeftOutReasonNotCarried, "Team membership and delegation lines are not included. On import the agent joins the workspace you choose, with no delegation lines."}
	memKind := efKind{info: KindInfo{Type: ElementTypeAgentMemory, Order: OrderAgentMemory, OwnerTypes: []string{ElementTypeAgent},
		IncludeOption: IncludeMemory, LabelMany: "Agent memory"}}
	plan := func(t *testing.T, sel Selection, kinds ...ItemKind) []leftOutRow {
		t.Helper()
		_, src := efWorld(t, 10)
		withOnlyKinds(t, kinds...)
		p, err := BuildExportPlan(src, sel, time.Unix(1_700_000_000, 0))
		require.NoError(t, err)
		return bundleWideRows(p.LeftOut)
	}
	one := Selection{AgentIDs: []string{"a"}}

	t.Run("no_registered_owned_kind_one_generic_row_per_option", func(t *testing.T) {
		require.Equal(t, []leftOutRow{
			{"agent_memory", LeftOutReasonTypeNotExport, "Not included in this export: Memory."},
			session,
			{"work_files", LeftOutReasonTypeNotExport, "Not included in this export: Workspace files."},
			{"knowledge", LeftOutReasonTypeNotExport, "Not included in this export: Knowledge."},
			team,
		}, plan(t, one))
	})

	t.Run("registered_kind_unticked_row_with_its_type_and_label", func(t *testing.T) {
		rows := plan(t, one, memKind)
		require.Equal(t, leftOutRow{ElementTypeAgentMemory, LeftOutReasonTypeNotExport, "Not included in this export: Agent memory."}, rows[0])
		require.Len(t, rows, 5)
	})

	t.Run("each_registered_owned_kind_of_the_option_gives_its_own_row", func(t *testing.T) {
		wsMem := efKind{info: KindInfo{Type: ElementTypeWorkspaceMemory, Order: OrderAgentMemory + 1, OwnerTypes: []string{ElementTypeWorkspace},
			IncludeOption: IncludeMemory, LabelMany: "Shared notes"}}
		rows := plan(t, one, memKind, wsMem)
		require.Equal(t, []leftOutRow{
			{ElementTypeAgentMemory, LeftOutReasonTypeNotExport, "Not included in this export: Agent memory."},
			{ElementTypeWorkspaceMemory, LeftOutReasonTypeNotExport, "Not included in this export: Shared notes."},
		}, rows[:2], "the kind's own type, not the table's, for each registered kind")
	})

	t.Run("a_root_kind_with_the_option_does_not_count", func(t *testing.T) {
		root := efKind{info: KindInfo{Type: ElementTypeSkill, Order: OrderSkill, IncludeOption: IncludeMemory, LabelMany: "Skills"}}
		rows := plan(t, one, root)
		require.Equal(t, leftOutRow{"agent_memory", LeftOutReasonTypeNotExport, "Not included in this export: Memory."}, rows[0])
		require.Len(t, rows, 5)
	})

	t.Run("registered_kind_ticked_no_row", func(t *testing.T) {
		sel := one
		sel.Types, sel.TypesGiven = []string{IncludeMemory}, true
		rows := plan(t, sel, memKind)
		require.Equal(t, []leftOutRow{
			session,
			{"work_files", LeftOutReasonTypeNotExport, "Not included in this export: Workspace files."},
			{"knowledge", LeftOutReasonTypeNotExport, "Not included in this export: Knowledge."},
			team,
		}, rows)
	})
}
