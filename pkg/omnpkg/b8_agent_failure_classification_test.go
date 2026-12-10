package omnpkg_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type b8FailAgentWrite struct {
	*b8ServiceAgents
	result agentstore.MutationResult
	err    error
	calls  int
}

func (a *b8FailAgentWrite) MutateStateWithAgentMD(string, string, func(*config.AgentConfig) error, *string, *string) (agentstore.MutationResult, error) {
	a.calls++
	return a.result, a.err
}
func (a *b8FailAgentWrite) AddAssignments(string, string, map[string]string, []string) (agentstore.MutationResult, error) {
	a.calls++
	return a.result, a.err
}

// Brief8 item2 / CA159 E2-E3 (7 Dec 10:16Z), D8-6: typed refusal is not
// interchangeable with a store failure. RunPhase is the real failed import;
// the caller then drives the same automatic inverse used by recovery.
func TestB8AgentKind_StoreFailuresRemainApplyingAndAutoUndo(t *testing.T) {
	plain := errors.New("test store: assignments could not be persisted")
	cases := []struct {
		name     string
		err      error
		state    string
		conflict bool
	}{
		{"plain_error_none", plain, omnpkg.ItemStateApplying, false},
		{"wrapped_revision_conflict", errors.Join(errors.New("compare"), agentstore.ErrRevisionConflict), omnpkg.ItemStateRefused, true},
		{"none_nil", nil, omnpkg.ItemStateRefused, true},
	}
	for _, mode := range []string{"replace", "merge"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				f := b8NewServiceFixture(t, mode, omnpkg.UndoAutomatic, false)
				fail := &b8FailAgentWrite{b8ServiceAgents: f.agents, result: agentstore.MutationResult{PersistenceStatus: agentstore.PersistenceNone}, err: tc.err}
				f.host.agent = fail
				loop := f.loop()
				err := loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending)
				require.Error(t, err, "the import must fail, not report a no-op success")
				require.Equal(t, 1, fail.calls, "control: the intended Replace/AddAssignments call was reached")
				it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsPending)
				require.Equal(t, tc.state, it.State)
				var pe *omnpkg.PackageError
				isConflict := errors.As(err, &pe) && pe.Code == omnpkg.CodeTargetChanged
				require.Equal(t, tc.conflict, isConflict, "only typed refused compare becomes target_changed: %v", err)
				if tc.conflict {
					require.Equal(t, map[string]string{"target": b8ServiceAgent, "reason": "target_changed"}, pe.Detail)
				} else {
					require.ErrorIs(t, err, plain, "plain error remains in the chain")
					b8AssertApplyingBeforeAndInverse(t, f, loop)
				}
				after, readErr := f.agents.store.ReadRaw(b8ServiceAgent)
				require.NoError(t, readErr)
				require.Equal(t, f.before, after, "a refused/unproven save must not overwrite live bytes during inverse")
			})
		}
	}
}

func b8AssertApplyingBeforeAndInverse(t *testing.T, f *b8ServiceFixture, loop *omnpkg.ImportLoop) {
	t.Helper()
	it := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsPending)
	require.Equal(t, omnpkg.ItemStateApplying, it.State)
	require.NotEmpty(t, it.Before, "E3 retains the pre-call before-image")
	r, err := f.host.Run().Private.Open(it.Before)
	require.NoError(t, err)
	// Decode the private image with explicit JSON tags, then compare every raw
	// file/presence flag and revision. Do not suppress musttag on store types.
	type imageFile struct {
		Present bool   `json:"Present"`
		Bytes   []byte `json:"Bytes"`
	}
	var image struct {
		Entity   imageFile `json:"Entity"`
		Soul     imageFile `json:"Soul"`
		AgentMD  imageFile `json:"AgentMD"`
		Revision string    `json:"Revision"`
	}
	decodeErr := json.NewDecoder(r).Decode(&image)
	closeErr := r.Close()
	require.NoError(t, errors.Join(decodeErr, closeErr))
	got := agentstore.RawState{
		Entity:   agentstore.RawFile{Present: image.Entity.Present, Bytes: image.Entity.Bytes},
		Soul:     agentstore.RawFile{Present: image.Soul.Present, Bytes: image.Soul.Bytes},
		AgentMD:  agentstore.RawFile{Present: image.AgentMD.Present, Bytes: image.AgentMD.Bytes},
		Revision: image.Revision,
	}
	require.Equal(t, f.before, got, "actual saved before-image, not merely a nonempty filename")
	failed, ok := loop.Failed()
	require.True(t, ok)
	require.Equal(t, "agent:src1", failed.Ref)
	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }), "real automatic undo runs after import failure")
	undone := b8ServicePhase(t, loop.Items(), omnpkg.PhaseAgentsPending)
	require.Equal(t, omnpkg.ItemStateKept, undone.State, "inverse must not restore an unproven applying write")
	require.Equal(t, omnpkg.UndoKeptUnverifiedItem, undone.KeptReason, "state transition proves real agent Undo was driven")
	require.Contains(t, omnpkg.RecoveryLeftovers(loop.Items()), "unverified_item:agent:src1")
	require.Equal(t, 0, f.agents.restoreCalls, "no ownership proof means no raw restore")
}

// A real BindGrants failure, not a fake AddAssignments error: the skill exists
// but its generation stamp is a directory. The OS read error is the independent
// expected cause. This reaches the binder through real MapAgentForImport.
func TestB8AgentKind_MergeBindGrantsFailureRemainsApplying(t *testing.T) {
	f := b8NewServiceFixture(t, "merge", omnpkg.UndoAutomatic, false)
	stamp := filepath.Join(f.host.Home(), "skills", b8ServiceSkill, ".omnipus-identity")
	require.NoError(t, os.Mkdir(stamp, 0o700))
	_, readErr := os.ReadFile(stamp)
	var cause *os.PathError
	require.ErrorAs(t, readErr, &cause, "instrument: the OS refuses reading a directory as the stamp")
	spy := &b8FailAgentWrite{b8ServiceAgents: f.agents, err: errors.New("AddAssignments must not run after BindGrants fails")}
	f.host.agent = spy
	loop := f.loop()
	err := loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending)
	require.Error(t, err)
	require.ErrorIs(t, err, cause.Err, "BindGrants preserves the OS failure in its error chain")
	require.Contains(t, err.Error(), "bind skill \"b8-grant\"")
	var pe *omnpkg.PackageError
	require.False(t, errors.As(err, &pe) && pe.Code == omnpkg.CodeTargetChanged, "not a stale-target refusal")
	require.Equal(t, 0, spy.calls, "failure is the real binder, before AddAssignments")
	b8AssertApplyingBeforeAndInverse(t, f, loop)
	after, err := f.agents.store.ReadRaw(b8ServiceAgent)
	require.NoError(t, err)
	require.Equal(t, f.before, after)
}
