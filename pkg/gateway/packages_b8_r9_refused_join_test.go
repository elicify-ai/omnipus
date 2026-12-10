package gateway

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA165 Q4 / CA164 condition 2: the real agent kind must refuse the changed
// phase30 link before joining. This is the gateway's actual planner/Host/loop,
// not an HTTP-envelope claim. The byte-backed source is the archive input edge;
// no kind, membership call, revision comparison or inverse is replaced.
func TestB8R9AgentKind_ChainRefusedJoinIsNotListedInUndo(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, "before import\n"))
	beforeAgent, err := agentstore.New(f.api.homePath).ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	beforeTeam := b8LoadTeam(t, f.api.homePath, f.ws)
	require.Empty(t, beforeTeam, "control: Writer has not already joined")
	bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "r9-destination", "B8 destination", []string{}))
	b8UploadBundle(t, f, bundle)
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "replace", string(b8Row(t, preview.Items, "agent:"+specSourceID).Action))
	require.Equal(t, "replace", string(b8Row(t, preview.Items, "workspace:r9-destination").Action))
	manifest, files, err := omnpkg.ReadPackage(bytesReader(bundle))
	require.NoError(t, err)
	source := authorMMemoryPayload(files)
	dir, err := f.api.packageRegistry().Dir(f.id)
	require.NoError(t, err)
	k, err := f.api.planKindsWith(packageCtx(t), "b8-first-person", omnpkg.RunOpApply, "replace", dir, nil, manifest, source, false)
	require.NoError(t, err)
	t.Cleanup(k.close)
	k.setDestination(f.ws)
	journal := omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
		StagingID: f.id, WorkspaceID: f.ws, Mode: "replace", UndoPolicy: omnpkg.UndoAutomatic}
	persist := func() error {
		journal.Items = k.items()
		return omnpkg.WriteJournal(dir, journal)
	}
	k.start(source, nil, persist)
	require.NoError(t, persist())
	for _, phase := range []int{packagePhaseBeforeAgents, packagePhasePending, packagePhaseWorkspace} {
		require.NoError(t, k.runPhase(packageCtx(t), phase))
	}
	var phase30 []omnpkg.JournalItem
	for _, item := range k.items() {
		if item.Kind == omnpkg.ElementTypeWorkspace && item.Phase == omnpkg.PhaseWorkspace {
			phase30 = append(phase30, item)
		}
	}
	require.Len(t, phase30, 1, "control: real phase30 completed before the edit")
	require.Equal(t, omnpkg.ItemStatePublished, phase30[0].State, "workspace phase30 publishes its real write")
	require.NotEmpty(t, phase30[0].WrittenFingerprint)
	require.Equal(t, "imported instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	unlock := workspace.LockID(f.ws)
	editErr := workspace.WriteInstructions(f.api.homePath, f.ws, "outside edit after phase30\n")
	unlock()
	require.NoError(t, editErr)
	beforeJoin, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.NotEqual(t, phase30[0].WrittenFingerprint, beforeJoin.Combined, "instrument: the outside edit actually breaks the prior link")
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws))

	joinErr := k.runPhase(packageCtx(t), packagePhaseJoin)
	var refusal *omnpkg.PackageError
	require.ErrorAs(t, joinErr, &refusal, "CA165 Q4: the agent-kind join, not phase60, must refuse the changed link")
	require.Equal(t, omnpkg.CodeTargetChanged, refusal.Code)
	require.Equal(t, map[string]string{"target": f.ws, "reason": "team_changed"}, refusal.Detail)
	failed, ok := k.loop.Failed()
	require.True(t, ok)
	require.Equal(t, "agent:"+specSourceID, failed.Ref)
	require.Equal(t, omnpkg.PhaseAgentsJoined, failed.Phase)
	require.Equal(t, omnpkg.ItemStateRefused, failed.State, "known no-write refusal must not remain applying")
	saved, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	var savedJoin []omnpkg.JournalItem
	for _, item := range saved.Items {
		if item.Ref == failed.Ref && item.Phase == failed.Phase {
			savedJoin = append(savedJoin, item)
		}
	}
	require.Equal(t, []omnpkg.JournalItem{failed}, savedJoin, "refused state is durable, not only an in-memory classification")
	afterJoin, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.Equal(t, beforeJoin, afterJoin, "no membership, self-edge or instruction write before refusal")

	// Isolate the phase40 item for the actual Undo-list builder: phase20 of
	// this SAME agent legitimately has a restore row in a whole-import Undo.
	// Testing only the shared ref there would confuse that restore with the
	// forbidden phantom join row. No test-owned inverse loop is used.
	refusedLoop := omnpkg.NewImportLoop(k.host, nil, source, []omnpkg.JournalItem{failed}, func([]omnpkg.JournalItem) error { return nil })
	require.Empty(t, refusedLoop.Undo(packageCtx(t), func(int) bool { return true }))
	require.Equal(t, []omnpkg.JournalItem{failed}, refusedLoop.Items(), "Undo skips, never settles or lists a refused join")
	require.Empty(t, refusedLoop.UnverifiedAdditions(), "no phantom team addition leftover")
	require.Empty(t, omnpkg.RecoveryLeftovers(refusedLoop.Items()))
	u := packageUndoRun{loop: refusedLoop}
	removed, kept := u.rows()
	require.Empty(t, removed, "the refused phase40 item is not listed as removed/restored")
	require.Empty(t, kept, "the refused phase40 item is not listed as kept/unverified")
	afterUndoJoin, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.Equal(t, beforeJoin, afterUndoJoin, "the skipped inverse must not leave a team it never joined")

	require.Empty(t, k.undo(packageCtx(t), func(int) bool { return true }), "the real remaining phases still roll back")
	require.Empty(t, k.unverified(), "whole-import Undo has no phantom refused-join leftover either")
	afterAgent, err := agentstore.New(f.api.homePath).ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	require.Equal(t, beforeAgent, afterAgent)
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws))
	require.Equal(t, "before import\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
}

// CA164 condition 3 / CA165 Q2 / CA167: independently drive the exact-team
// person inverse in the same destination scenario as (f). CA167 separately
// authorizes (f)'s unchanged final-phase oracle; its shared helper stays intact.
func TestB8R9WorkspaceChain_DestinationPersonUndoRestoresExactPriorTeam(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, "destination before\n"))
	seedListedAgent(t, f.api, config.AgentConfig{ID: b8SecondLive, Name: "Unrelated local member", Type: config.AgentTypeCustom})
	addTeamMember(t, f.api.homePath, f.ws, b8SecondLive)
	beforeTeam := b8LoadTeam(t, f.api.homePath, f.ws)
	require.Equal(t, []string{b8SecondLive}, beforeTeam, "nonempty exact-team inverse control")
	beforeAgent, err := agentstore.New(f.api.homePath).ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "r9-person-dest", "B8 destination", []string{})))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	owner := b8Row(t, preview.Items, "workspace:r9-person-dest")
	require.Equal(t, "replace", string(owner.Action))
	require.NotNil(t, owner.TargetId)
	require.Equal(t, f.ws, *owner.TargetId, "the destination really is the bundle-replaced workspace")
	writer := b8Row(t, preview.Items, "agent:"+specSourceID)
	require.Equal(t, "replace", string(writer.Action))
	require.NotNil(t, writer.TargetId)
	require.Equal(t, b8LiveAgentID, *writer.TargetId)
	applied := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, 200, applied.Code, "actual Apply, not a seeded completed journal; body=%s", applied.Body)
	require.Empty(t, decodeApplyResult(t, applied).Created)
	require.ElementsMatch(t, []string{b8SecondLive, b8LiveAgentID}, b8LoadTeam(t, f.api.homePath, f.ws), "CA165 existing plus joined Writer before the inverse")
	b8ChainPersonUndo(t, f)
	require.Equal(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws), "person Undo restores the EXACT prior team, no Writer, dropped old member or duplicate")
	require.Equal(t, "destination before\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	afterAgent, err := agentstore.New(f.api.homePath).ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	require.Equal(t, beforeAgent, afterAgent, "person inverse restores exact original raw agent bytes and file presence too")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), b8LiveAgentID+".json"))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), b8SecondLive+".json"))
	require.FileExists(t, filepath.Join(f.api.homePath, "workspaces", f.ws+".json"))
}

// CA167: the empty listed team is a checked no-op, not a phase60 write.
// Keep the other rows' shared written-state helper unchanged. TargetRevision
// is the durable carrier of the real agent join's returned link (the gateway
// records it, then ImportLoop passes it before the workspace's final Write).
func b8R9AssertUnchangedDestinationChainComplete(t *testing.T, f *b8GatewayFixture, ref string) {
	t.Helper()
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalDone, journal.State)
	var first, join, last []omnpkg.JournalItem
	for _, item := range journal.Items {
		switch {
		case item.Ref == ref && item.Phase == omnpkg.PhaseWorkspace:
			first = append(first, item)
		case item.Ref == "agent:"+specSourceID && item.Phase == omnpkg.PhaseAgentsJoined:
			join = append(join, item)
		case item.Ref == ref && item.Phase == omnpkg.PhaseLast:
			last = append(last, item)
		}
	}
	require.Len(t, first, 1, "exactly the destination's phase30 link")
	require.Len(t, join, 1, "exactly the existing Writer's real phase40 join")
	require.Len(t, last, 1, "exactly the destination's final chain check")
	require.Equal(t, f.ws, first[0].Target)
	require.Equal(t, omnpkg.ItemStatePublished, first[0].State)
	require.NotEmpty(t, first[0].WrittenFingerprint)
	require.Equal(t, b8LiveAgentID, join[0].Target)
	require.Equal(t, omnpkg.ItemStatePublished, join[0].State, "base S9 phase40: the completed join is published")
	require.Equal(t, f.ws, last[0].Target)
	require.Equal(t, omnpkg.ItemStateUnchanged, last[0].State, "CA167: no listed addition, but phase60 still checks the chain")
	require.NotEmpty(t, last[0].TargetRevision, "the returned join link must be passed to phase60")
	require.NotEmpty(t, last[0].WrittenFingerprint, "a no-op still records the checked revision")
	require.NotEqual(t, first[0].WrittenFingerprint, last[0].TargetRevision, "Writer really advanced the phase30 link, not an empty or stale chain")
	require.Equal(t, last[0].TargetRevision, last[0].WrittenFingerprint, "CA167: the final fingerprint equals the agent-kind join's returned chain link")
	actual, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.Equal(t, actual.Combined, last[0].WrittenFingerprint, "the durable checked fingerprint describes the actual final workspace")
}
