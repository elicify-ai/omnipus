package omnpkg

// CA ruling 125, conditions 1, 2 and 5, plus its 18:45Z addendum: every
// journal write after recording agent baselines keeps them, including undo
// and recovery writes. D8-14 keeps the journal, not a separate baseline file.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJournalAgentBaselinesSurviveLaterWrites(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ids       []string
		baselines []AgentBaseline
		wantJSON  string
	}{
		{
			name: "recorded_baselines",
			ids:  []string{"imported-alpha", "imported-beta"},
			baselines: []AgentBaseline{
				{NewID: "imported-alpha", SourceID: "source-alpha", Name: "Alpha", Parts: UndoParts{
					"record":  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					"SOUL.md": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				}},
				{NewID: "imported-beta", SourceID: "source-beta", Name: "Beta", Parts: UndoParts{
					"record": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
				}},
			},
			// Independent literal oracle: complete ordered array, all identity
			// fields and every hash part; never marshalled from the input struct.
			wantJSON: `[
				{"new_id":"imported-alpha","source_id":"source-alpha","name":"Alpha","parts":{
					"record":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					"SOUL.md":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
				{"new_id":"imported-beta","source_id":"source-beta","name":"Beta","parts":{
					"record":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}}
			]`,
		},
		{name: "without_agents_nil_baselines"},
		{name: "without_agents_empty_baselines", baselines: []AgentBaseline{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			j := JournalFile{
				State: JournalDone, Version: JournalVersionItems, Mode: "new",
				AgentIDs: tc.ids, AgentBaselines: tc.baselines,
				// A skill-only import is the no-agent case; the populated case
				// is mixed, so the baseline rule is not agents-only.
				Items: []JournalItem{{Ref: "skill:notes", Kind: "skill", Target: "notes",
					Action: ItemActionAdd, State: ItemStatePublished}},
			}
			assertDisk := func(t *testing.T, wantState JournalState, wantMarks UndoMarks) {
				t.Helper()
				raw, err := os.ReadFile(filepath.Join(dir, JournalName))
				require.NoError(t, err, "read the actual journal bytes")
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(raw, &fields), "decode the on-disk object")
				baselineJSON, present := fields["agent_baselines"]
				if tc.wantJSON == "" {
					require.False(t, present, "omitempty: no-agent journal must not carry agent_baselines, even null or []")
				} else {
					require.True(t, present, "ruling 125: recorded baselines must remain in the journal")
					require.JSONEq(t, tc.wantJSON, string(baselineJSON), "ruling 125: exact baseline content after %s write", wantState)
				}
				var disk JournalFile
				require.NoError(t, json.Unmarshal(raw, &disk))
				require.Equal(t, wantState, disk.State, "the later state write must actually reach disk")
				require.Equal(t, wantMarks, disk.UndoMarks, "the later undo marks must actually reach disk")
			}
			require.NoError(t, WriteJournal(dir, j), "record the baseline before later writes")
			assertDisk(t, JournalDone, nil)

			for _, step := range []struct {
				name  string
				state JournalState
				marks UndoMarks
			}{
				{name: "rolling_back", state: JournalRollingBack},
				{name: "undo_marks", state: JournalRollingBack, marks: UndoMarks{"record": {UndoEndAbsent}}},
				{name: "recovery_incomplete", state: JournalRollbackIncomplete, marks: UndoMarks{"record": {UndoEndAbsent}}},
			} {
				t.Run(step.name, func(t *testing.T) {
					// Reopen before each update: the original in-memory struct
					// is not the source of the later baseline or its oracle.
					persisted, err := ReadJournal(dir)
					require.NoError(t, err)
					persisted.State, persisted.UndoMarks = step.state, step.marks
					require.NoError(t, WriteJournal(dir, persisted), "write the later undo/recovery checkpoint")
					assertDisk(t, step.state, step.marks)
				})
			}
		})
	}
}
