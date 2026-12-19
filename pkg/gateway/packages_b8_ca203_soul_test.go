package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// not-wire-format: local fixture; actual answers use generated carriers.
type ca203AbsentFixture struct {
	x                              *ca197UndoFixture
	record, soul, instructions     string
	soulBefore, instructionsBefore []byte
	approvedSoul, approvedAgentMD  string
	ownMarks                       omnpkg.UndoMarks
}

func ca203PrepareMarkedAbsent(t *testing.T) *ca203AbsentFixture {
	t.Helper()
	x := ca197PrepareUndo(t)
	dir := filepath.Join(x.f.api.homePath, "agents", x.id)
	f := &ca203AbsentFixture{x: x,
		record:       filepath.Join(agentstore.New(x.f.api.homePath).Dir(), x.id+".json"),
		soul:         filepath.Join(dir, omnpkg.AgentSoulName),
		instructions: filepath.Join(dir, omnpkg.AgentInstructionsNm),
		ownMarks:     omnpkg.UndoMarks{packageAgentPart(x.id, "revision"): {omnpkg.UndoEndAbsent}}}
	require.FileExists(t, f.soul, "control: SOUL is an actual imported file")
	require.FileExists(t, f.instructions, "control: AGENT is an actual imported file")
	f.soulBefore, f.instructionsBefore = fileBytes(t, f.soul), fileBytes(t, f.instructions)
	require.NotEmpty(t, f.soulBefore)
	require.NotEmpty(t, f.instructionsBefore)
	f.approvedSoul = x.u.agents[0].approved[packageAgentPart(x.id, omnpkg.AgentSoulName)]
	f.approvedAgentMD = x.u.agents[0].approved[packageAgentPart(x.id, omnpkg.AgentInstructionsNm)]
	// U2f own progress, not an outside deletion: persist the real guard's mark
	// before moving the record to a retained non-record name. Files stay live.
	require.NoError(t, x.u.loop.Guard(x.u.agents[0].approved).Mark(map[string]string{
		packageAgentPart(x.id, "revision"): omnpkg.UndoEndAbsent,
	}))
	marked, err := omnpkg.ReadJournal(x.u.dir)
	require.NoError(t, err)
	require.Equal(t, f.ownMarks, marked.UndoMarks, "only the real record-absence intent exists before the partial state")
	ca198AbsentRecord(t, x)
	require.Equal(t, f.soulBefore, fileBytes(t, f.soul), "record loss leaves approved SOUL bytes intact")
	require.Equal(t, f.instructionsBefore, fileBytes(t, f.instructions))
	require.DirExists(t, filepath.Join(x.sessions.BaseDir(), x.sid))
	return f
}

func ca203RequireFileApproval(t *testing.T, f *ca203AbsentFixture) {
	t.Helper()
	// Independent hashes of the fixture's imported bytes, not hashes copied
	// from the live post-undo output. U2f/B8R-08d give each file its own part.
	require.Equal(t, sha256hex(f.soulBefore), f.approvedSoul, "CA203: SOUL has its own approved file hash")
	require.Equal(t, sha256hex(f.instructionsBefore), f.approvedAgentMD, "CA203: AGENT has its own approved file hash")
}

// CA203 item2 / U2d,U2f: a crash after record removal must not strand SOUL.
// Real live act/answer and real boot recovery must finish all approved parts,
// not call an absent record alone a completed agent undo.
func TestCA203AgentUndo_MarkedAbsentRecordRemovesApprovedSoul(t *testing.T) {
	for _, entry := range []string{"live", "recovery"} {
		t.Run(entry, func(t *testing.T) {
			f := ca203PrepareMarkedAbsent(t)
			x := f.x
			answer, final := ca198RunEntry(t, x, entry)
			require.NoFileExists(t, f.soul, "CA203: marked absent record must not strand the approved SOUL")
			require.NoFileExists(t, f.instructions, "approved AGENT is removed in the same agent undo")
			require.NoFileExists(t, f.record)
			require.NoDirExists(t, filepath.Join(x.sessions.BaseDir(), x.sid), "agent is undone only when no approved part remains")
			require.Equal(t, omnpkg.JournalRolledBack, final.State)
			// Exactly the four fixture parts: one record, SOUL, AGENT and one
			// sole-agent session. The record's mark was persisted before entry.
			wantMarks := omnpkg.UndoMarks{
				packageAgentPart(x.id, "revision"):                 {omnpkg.UndoEndAbsent},
				packageAgentPart(x.id, omnpkg.AgentSoulName):       {omnpkg.UndoEndAbsent},
				packageAgentPart(x.id, omnpkg.AgentInstructionsNm): {omnpkg.UndoEndAbsent},
				packageAgentPart(x.id, "session:"+x.sid):           {omnpkg.UndoEndAbsent},
			}
			require.Equal(t, wantMarks, final.UndoMarks, "completion retains own progress and marks every removed approved part")
			if answer != nil {
				require.Empty(t, answer.KeptItems)
				require.Len(t, answer.RemovedItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.RemovedItems[0].Ref)
				require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
				require.NotNil(t, answer.RemovedItems[0].NewId)
				require.Equal(t, x.id, *answer.RemovedItems[0].NewId)
			}
			ca203RequireFileApproval(t, f)
		})
	}
}

// CA203 item2: SOUL with different bytes is a changed part even with no record.
// The previous own record mark is not permission to delete this edit or claim
// that the entire agent was undone.
func TestCA203AgentUndo_MarkedAbsentRecordKeepsEditedSoul(t *testing.T) {
	for _, entry := range []string{"live", "recovery"} {
		t.Run(entry, func(t *testing.T) {
			f := ca203PrepareMarkedAbsent(t)
			x := f.x
			person := []byte("Person's SOUL edited after the undo decision; preserve these exact bytes.\n")
			require.NotEqual(t, f.soulBefore, person, "control: this is a real change, not the approved bytes")
			require.NoError(t, os.WriteFile(f.soul, person, 0o600))
			before, err := omnpkg.ReadJournal(x.u.dir)
			require.NoError(t, err)
			require.Equal(t, f.ownMarks, before.UndoMarks, "outside edit grants no new absence marks")
			answer, final := ca198RunEntry(t, x, entry)
			require.Len(t, final.Items, 1, "CA203: changed SOUL keeps the agent, not a completed removal")
			require.Equal(t, "agent:"+specSourceID, final.Items[0].Ref)
			require.Equal(t, x.id, final.Items[0].Target)
			require.Equal(t, omnpkg.ItemStateKept, final.Items[0].State)
			require.Equal(t, "changed_during_undo", final.Items[0].KeptReason)
			require.Equal(t, omnpkg.JournalRolledBack, final.State)
			require.FileExists(t, f.soul, "edited SOUL survives the actual undo entry")
			require.Equal(t, person, fileBytes(t, f.soul), "person's exact SOUL bytes are retained")
			require.Equal(t, f.instructionsBefore, fileBytes(t, f.instructions), "refused check removes no other agent file")
			require.NoFileExists(t, f.record, "never recreate a record already removed by own progress")
			require.DirExists(t, filepath.Join(x.sessions.BaseDir(), x.sid), "refused check preserves the remaining session")
			require.Equal(t, f.ownMarks, final.UndoMarks, "no false SOUL/AGENT/session deletion claim; only earlier own record progress")
			if answer != nil {
				require.Empty(t, answer.RemovedItems, "no false claim that this undo completed the agent removal")
				require.Len(t, answer.KeptItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.KeptItems[0].Ref)
				require.Equal(t, "changed_during_undo", string(answer.KeptItems[0].Reason))
				require.NotNil(t, answer.KeptItems[0].TargetId)
				require.Equal(t, x.id, *answer.KeptItems[0].TargetId)
			}
			ca203RequireFileApproval(t, f)
		})
	}
}
