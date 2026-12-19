package omnpkg_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

// Brief8 item3, CA159 Q4/L-O: do not hand-seed the receipt. The observation
// occurs at the actual JoinTeam call; moving Plan below JoinTeam must fail it.
func TestB8AgentKind_PlansReceiptBeforeJoinAndKeepsUnverified(t *testing.T) {
	f := b8NewServiceFixture(t, "replace", omnpkg.UndoAutomatic, false)
	loop := f.loop()
	var atCall []string
	joinFailure := errors.New("test: failure after the real join, before done receipt")
	f.workspaces.beforeJoin = func(ws, id string) {
		require.Equal(t, b8ServiceWorkspace, ws)
		require.Equal(t, b8ServiceAgent, id)
		it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsJoined)
		var err error
		atCall, err = f.host.Run().Receipts(&it).Planned()
		require.NoError(t, err)
	}
	f.workspaces.afterJoinError = joinFailure
	require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending))
	err := loop.RunPhase(context.Background(), omnpkg.PhaseAgentsJoined)
	require.ErrorIs(t, err, joinFailure)
	require.Equal(t, []string{"team:" + b8ServiceWorkspace}, atCall, "L-O: actual immutable plan already durable at the service call")
	it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsJoined)
	done, err := f.host.Run().Receipts(&it).Completed()
	require.NoError(t, err)
	require.Empty(t, done, "no proof after simulated post-join crash")
	require.Equal(t, []string{b8ServiceAgent}, b8ServiceTeam(t, f), "positive control: the actual workspace join landed")
	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
	require.Equal(t, []string{"unverified_addition:agent:src1/team:" + b8ServiceWorkspace}, loop.UnverifiedAdditions())
	require.Equal(t, []string{b8ServiceAgent}, b8ServiceTeam(t, f), "no done proof: preserve possibly competing membership")
	require.Equal(t, 0, f.workspaces.leaves)
}

// Brief8 item4 / CA159 Q4: added is computed by the real locked helper.
// A plan entry is a candidate, not an ownership receipt; Completed stays empty.
func TestB8AgentKind_AlreadyMemberHasNoOwnedReceipt(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f := b8NewServiceFixture(t, mode, omnpkg.UndoAutomatic, true)
			loop := f.loop()
			require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending))
			require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsJoined))
			require.Equal(t, []bool{false}, f.workspaces.added, "same-lock helper reports no new membership")
			it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsJoined)
			require.Equal(t, omnpkg.ItemStateUnchanged, it.State)
			done, err := f.host.Run().Receipts(&it).Completed()
			require.NoError(t, err)
			require.Empty(t, done, "pre-existing membership is not owned")
			require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
			require.Empty(t, loop.UnverifiedAdditions(), "known no-op is not an unfinished join")
			require.Equal(t, []string{b8ServiceAgent}, b8ServiceTeam(t, f))
			require.Equal(t, 0, f.workspaces.leaves)
		})
	}
}

// The competitor removes membership AFTER approval, immediately BEFORE the
// real LeaveWorkspaceTeamChecked takes its lock. Check the exact kept reason,
// the mark, raw file and inode: the guarded inverse must perform no write.
func TestB8AgentKind_PersonUndoChecksLateRemovalUnderLock(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "untouched_leaves"
		if late {
			name = "late_removal_kept_without_write"
		}
		t.Run(name, func(t *testing.T) {
			f := b8NewServiceFixture(t, "replace", omnpkg.UndoPerson, false)
			loop := f.loop()
			require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending))
			require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsJoined))
			require.Equal(t, []bool{true}, f.workspaces.added)
			require.Empty(t, loop.TakeBaseline(context.Background()))
			require.Empty(t, loop.DecidePerson(context.Background()))
			path := filepath.Join(f.host.Home(), "workspaces", b8ServiceWorkspace+".json")
			var beforeLeave []byte
			var beforeInfo os.FileInfo
			if late {
				f.workspaces.beforeLeave = func() {
					res, err := systools.LeaveWorkspaceTeam(systools.WorkspaceMembershipOptions{Home: f.host.Home()}, b8ServiceWorkspace, b8ServiceAgent)
					require.NoError(t, err)
					require.True(t, res.MembershipRemoved, "instrument: competing removal occurred")
					beforeLeave, err = os.ReadFile(path)
					require.NoError(t, err)
					beforeInfo, err = os.Stat(path)
					require.NoError(t, err)
				}
			}
			var marks omnpkg.UndoMarks
			loop.SetUndoMarks(nil, func(m omnpkg.UndoMarks) error { marks = m; return nil })
			require.Empty(t, loop.UndoPerson(context.Background()))
			it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsJoined)
			part := "agent:" + b8ServiceAgent + "/team:" + b8ServiceWorkspace
			if !late {
				require.Equal(t, omnpkg.ItemStateUndone, it.State)
				require.Empty(t, b8ServiceTeam(t, f))
				require.Equal(t, []string{omnpkg.UndoEndAbsent}, marks[part], "same-lock approval is marked before removal")
				return
			}
			require.Equal(t, 1, f.workspaces.leaves, "instrument: inverse reached actual locked service")
			require.Equal(t, omnpkg.ItemStateKept, it.State)
			require.Equal(t, "changed_during_undo", it.KeptReason)
			require.Empty(t, marks[part], "mismatched approved membership must not be marked as our inverse")
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, beforeLeave, after, "guard refusal writes no workspace data")
			afterInfo, err := os.Stat(path)
			require.NoError(t, err)
			require.True(t, os.SameFile(beforeInfo, afterInfo), "guard refusal must not atomically republish even equal bytes")
			require.Equal(t, beforeInfo.ModTime(), afterInfo.ModTime())
		})
	}
}
