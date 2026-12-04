package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2-S-141 and the construction rule of B2-S-125): start-up removes no
// work and builds no live session store before the roster loads. The fixture
// REST API of the earlier test (TestPackagesB2StartupDefersWorkRemoval) already
// had a live agent loop, and with it a live session store, before the recovery
// ran, so a recovery that opened a store of its own could not be seen. These
// tests start from a bare data folder and run the real start-up (b2Boot); the
// agent loop, and with it the live store, is built only afterwards, for the
// Finish clean-up half.
//
// Observation: session.newUnifiedStore starts one (*UnifiedStore).runStatsFlusher
// goroutine per store, so a goroutine that was not running before the start-up
// and is running after it marks a store the start-up constructed and left open
// (b2NewFlushers). A store that is opened and closed again inside the start-up
// leaves no goroutine behind; only a production construction counter sees that,
// and it is requested in disputes D29. The deleted-work observation does not
// depend on it: a start-up that removed the chat fails the chat comparison.

// B2-S-141: "Given a record applying without commit (D4 point 7) in which agent 1
// has a chat of its own and agent 2 is unused, and the gateway stops / When the
// gateway starts; then the person selects Finish clean-up / Then the start: agent
// 2 removed (light path); agent 1 untouched (record, chat, team entry
// byte-identical), still_present agent_with_work; the record reads
// needs_attention; no session store was constructed before the roster (as
// B2-S-125) ... Finish clean-up: agent 1 removed with its work, record undone,
// the work-removed text and counts shown."
//
// The card text of the scenario is user-interface text; no Go test asserts it.
func TestPackagesB2BootDefersWorkRemovalWithoutSessionStore(t *testing.T) {
	home := b2BootHome(t, nil)
	f := b2BootSeedState(t, home, []string{"worker", "worker", "worker"}, 3, 2)
	id1, id2, id3 := f.itemID(0), f.itemID(1), f.itemID(2)
	addTeamMember(t, home, f.ws, id3) // D4 point 7: agent 3 joined, not renamed
	f.write(t)
	chat := b2SeedChat(t, home, id1) // agent 1 has a chat of its own
	chatDir := filepath.Join(home, "sessions", chat)
	chatBefore := b2ChatImage(t, chatDir)
	agent1Before := b2SurvivorImage(t, f, 0)
	ownRows := b2EdgesNaming(t, home, f.ws, id1, true)
	require.Len(t, ownRows, 1, "fixture: agent 1's own self-row")
	flushers := b2SessionFlushers(t)

	rc := b2Boot(t, home)

	require.Empty(t, b2NewFlushers(t, flushers), "start-up recovery left a live session store open before the roster loaded (DEL-10, DB2-21)")
	require.Equal(t, chatBefore, b2ChatImage(t, chatDir), "start-up must not remove or rewrite the chat attached to agent 1")
	require.Equal(t, agent1Before, b2SurvivorImage(t, f, 0), "agent 1's record, prompt, team entry and self-row are byte-identical")
	require.Equal(t, ownRows, b2EdgesNaming(t, home, f.ws, id1, true), "agent 1's delegation rows are untouched")
	b2RequireGone(t, f, 1) // agent 2: light path, removed
	b2RequireGone(t, f, 2) // agent 3: joined, never renamed, not added
	require.ElementsMatch(t, []string{b2BootExistingMember, id1}, workspaceTeam(t, home, f.ws), "W keeps its earlier member and agent 1")
	roster := b2RosterIDs(rc.cfg)
	require.Contains(t, roster, id1, "agent 1 stays, so the first roster holds it")
	require.NotContains(t, roster, id2)
	require.NotContains(t, roster, id3)
	got := f.read(t)
	require.Equal(t, "needs_attention", got["state"])
	require.Equal(t, []string{"still_present", "removed", "not_added"}, b2Outcomes(t, got))
	require.Len(t, b2RecoveryAudit(t, home), 1, "one package_recovery audit entry for the recovered import")

	// Finish clean-up runs in the live gateway, which has the live session store.
	b2StartLoop(t, rc)
	api := b2StartAPI(t, rc)
	undo, ok := b2Wire(t, api, f.id)["undo"].(map[string]any)
	require.True(t, ok, "the lookup carries the undo")
	require.Equal(t, []any{map[string]any{"new_id": id1, "name": f.items[0]["final_name"], "what": "agent_with_work"}}, undo["remaining"])
	finish := b2FinishCleanup(t, api, f.id)
	require.Equal(t, http.StatusOK, finish.Code, "Finish clean-up has the live session store; body=%s", finish.Body)
	op := b2JSON(t, finish.Body)
	require.Equal(t, "undone", op["state"])
	require.NoFileExists(t, filepath.Join(chatDir, "meta.json"), "agent 1's chat is deleted with it")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(home), id1+".json"))
	finishUndo, ok := op["undo"].(map[string]any)
	require.True(t, ok, "the answer carries the undo")
	work := b2RemovedWork(t, finishUndo, id1, "used")
	require.Equal(t, float64(1), b2WorkCount(t, work, "sessions_deleted"))
	require.Equal(t, "undone", f.read(t)["state"])
	require.Equal(t, []string{b2BootExistingMember}, workspaceTeam(t, home, f.ws), "W's team is as before the import")
}

// Instrument control of the guard above (passes on every revision): a start-up
// with nothing to recover builds no live session store before the roster and
// leaves W's records and an existing chat byte-identical. Without it a guard
// failure above could come from the boot itself and not from the recovery.
func TestPackagesB2BootWithoutRecordBuildsNoStoreAndRewritesNothing(t *testing.T) {
	home := b2BootHome(t, nil)
	f := b2BootSeedState(t, home, nil, 0, 0) // W with one earlier member and one foreign row; no record
	chat := b2SeedChat(t, home, b2OtherAgent)
	chatDir := filepath.Join(home, "sessions", chat)
	chatBefore := b2ChatImage(t, chatDir)
	wsPath := filepath.Join(home, "workspaces", f.ws+".json")
	dPath, err := workspace.DelegationStorePath(home, f.ws)
	require.NoError(t, err)
	beforeW, beforeD := fileBytes(t, wsPath), fileBytes(t, dPath)
	flushers := b2SessionFlushers(t)

	rc := b2Boot(t, home)

	require.Empty(t, b2NewFlushers(t, flushers), "control: the start-up itself builds no live session store before the roster")
	require.Equal(t, beforeW, fileBytes(t, wsPath), "control: the start-up does not rewrite W's workspace record")
	require.Equal(t, beforeD, fileBytes(t, dPath), "control: the start-up does not rewrite W's delegation record")
	require.Equal(t, chatBefore, b2ChatImage(t, chatDir), "control: the start-up does not touch an existing chat")
	require.Empty(t, b2RecoveryAudit(t, home), "control: nothing was recovered, so nothing is audited")
	require.NotEmpty(t, b2RosterIDs(rc.cfg), "control: the roster observation sees the seeded core agents")
}

// Instrument control of the byte comparisons of the real-start-up tests (passes on
// every revision, no operation record involved): on a settled install a start-up
// rewrites none of three published agents' stored records, prompts, team entries
// or self-rows, nor W's workspace and delegation records, and loads all three into
// the first roster. Without it a difference that
// TestPackagesB2BootRecoversBeforeRosterAtCommit or
// TestPackagesB2BootDefersWorkRemovalWithoutSessionStore reports could come from
// the start-up itself and not from the recovery (disputes D29).
func TestPackagesB2BootSettledStartLeavesAgentsAlone(t *testing.T) {
	home := b2BootHome(t, nil)
	f := b2BootSeedState(t, home, []string{"worker", "worker", "worker"}, 3, 3) // published agents, no operation record
	before := b2SurvivorImage(t, f, 0, 1, 2)
	wsPath := filepath.Join(home, "workspaces", f.ws+".json")
	dPath, err := workspace.DelegationStorePath(home, f.ws)
	require.NoError(t, err)
	beforeW, beforeD := fileBytes(t, wsPath), fileBytes(t, dPath)

	rc := b2Boot(t, home)

	require.Equal(t, before, b2SurvivorImage(t, f, 0, 1, 2), "control: a settled start-up rewrites no agent record, prompt, team entry or self-row")
	require.Equal(t, beforeW, fileBytes(t, wsPath), "control: the start-up does not rewrite W's workspace record")
	require.Equal(t, beforeD, fileBytes(t, dPath), "control: the start-up does not rewrite W's delegation record")
	require.Subset(t, b2RosterIDs(rc.cfg), b2ItemIDs(f), "control: the first roster holds all three agents, so the comparison covers agents the start-up loaded")
	require.Empty(t, b2RecoveryAudit(t, home), "control: nothing was recovered, so nothing is audited")
}

// Instrument control of the guard (passes on every revision): the observation
// does see a live session store being constructed. Building the agent loop opens
// the shared store, so b2NewFlushers must report it.
func TestPackagesB2BootInstrumentSeesLiveStoreConstruction(t *testing.T) {
	home := b2BootHome(t, nil)
	b2BootSeedState(t, home, nil, 0, 0)
	rc := b2Boot(t, home)
	before := b2SessionFlushers(t)

	b2StartLoop(t, rc)

	require.NotEmpty(t, b2NewFlushers(t, before), "control: building the agent loop opens the shared session store, and the goroutine observation sees it")
}
