package systools_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	workspacepkg "github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Spec revision 7, DB2-35 and B2-S-140: an agent the import added and that was
// changed, used or could not be checked is removed WITH its work, reusing the
// normal delete's own steps in the same cleanup-first, record-last order, with
// the workspace step replaced by a strict one that never rewrites a delegation
// record it could not read completely.
//
// b2RemoveImportedAgentWithWork is this pack's view of
// sysagent/tools::RemoveImportedAgentWithWork(id, item), run on the live session
// store of deps (it never opens one; DEL-10). failStep is "" or "tasks": the
// seam that makes the task step fail (B2-S-140 variant). The outcome carries what
// the spec says the seam log and the report show. The function does not exist on
// the unchanged release, so the port is nil there and every production row fails
// loudly with "BLOCKED". The bind file (test-disputes.md D31) assigns it and maps
// the implementer's item and result onto these carriers.
type b2WorkItem struct {
	Revision   string            // items[].revision: the revision recorded when the agent was published
	OwnedFiles map[string]string // items[].owned_files: soul_sha256 and agent_md_sha256 of the bytes the import wrote
}

type b2WorkOutcome struct {
	Steps        []string // the seam log's step names, in order: sessions, tasks, workspaces, summaries, delete_state
	Calls        []string // every function name the seam log recorded
	StillPresent []string // "agent" when the record was kept (record-last)
	LeftInPlace  []string // "files" and "delegation_not_edited"
	Err          error
}

var b2RemoveImportedAgentWithWork func(t *testing.T, deps *systools.Deps, id string, item b2WorkItem, failStep string) b2WorkOutcome

const (
	b2WorkV        = "b2-v"
	b2WorkAssigned = "01JZ00000000000000000AS01"
	b2WorkCreated  = "01JZ00000000000000000CR01"
	// V's delegation record holds a row naming the agent and, beside it, a row
	// another person owns that carries a field this code does not know: the
	// record cannot be read completely, so removing the agent with its work must
	// leave the file untouched (DB2-29, DB2-35).
	b2WorkVRecord = `{"workspace_id":"b2-v","delegation":[{"from_agent":"x","to_agent":"b2-agent"},{"from_agent":"a","to_agent":"b","unknown":"must survive"}]}`
	// The bytes the import wrote, as the spec's owned_files hashes name them
	// (DB2-25); the person later edits AGENT.md and adds notes.txt.
	b2WorkSoul      = "imported soul"
	b2WorkAgentMD   = "as imported"
	b2WorkEditedMD  = "edited by a person"
	b2WorkNotesBody = "user data"
)

func b2Sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// b2ReadOrNil returns a file's bytes, or nil when it does not exist.
func b2ReadOrNil(t *testing.T, path ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path...))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	return raw
}

// b2WorkFixture is B2-S-140's world: an import-added agent that then got a chat
// of its own (with an upload), a chat shared with agent x, a task assigned to it
// and one it merely created, membership of two workspaces, delegation edges in
// both (V's record cannot be read completely), a summary file in V, and a
// person's notes.txt and an edited AGENT.md in its folder.
type b2WorkFixture struct {
	deps       *systools.Deps
	home       string
	published  string // revision right after the import published the agent
	current    string // revision now: AGENT.md was edited, so it differs
	ownChat    string
	sharedChat string
	wBefore    []string // W's delegation elements before the removal
	before     map[string][]byte
}

func (fx *b2WorkFixture) item() b2WorkItem {
	return b2WorkItem{
		Revision:   fx.published,
		OwnedFiles: map[string]string{"soul_sha256": b2Sha(b2WorkSoul), "agent_md_sha256": b2Sha(b2WorkAgentMD)},
	}
}

func (fx *b2WorkFixture) summaries() string {
	return filepath.Join(fx.home, memrooms.WorkspacesDirName, b2WorkV, memrooms.OmnipusRoomDir, "carry-forward")
}

func b2WriteTask(t *testing.T, home, id string, extra map[string]any) {
	t.Helper()
	body := map[string]any{
		"id": id, "title": "Task " + id, "status": "inbox", "workspace_id": "some-ws",
		"created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-01T00:00:00Z",
	}
	for key, value := range extra {
		body[key] = value
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "tasks", id+".json"), raw, 0o600))
}

func b2WorkFixtureBuild(t *testing.T) *b2WorkFixture {
	t.Helper()
	deps, home := newTestDepsWithHome(t)
	require.NoError(t, agentstore.New(home).Create(b2ID, &config.AgentConfig{ID: b2ID, Name: "B2 Agent"}))
	fx := &b2WorkFixture{deps: deps, home: home, before: map[string][]byte{}}

	// The import's own files, then the revision the import recorded for them.
	// The revision covers the record, SOUL.md and AGENT.md, so it is taken only
	// after those files exist and again after the person edits AGENT.md.
	folder := filepath.Join(home, "agents", b2ID)
	require.NoError(t, os.MkdirAll(folder, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "SOUL.md"), []byte(b2WorkSoul), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "AGENT.md"), []byte(b2WorkAgentMD), 0o600))
	fx.published = currentAgentRevision(t, deps, b2ID)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "AGENT.md"), []byte(b2WorkEditedMD), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "notes.txt"), []byte(b2WorkNotesBody), 0o600))
	fx.current = currentAgentRevision(t, deps, b2ID)

	store := liveSessionStore(deps)
	own, err := store.NewSession(session.SessionTypeChat, "webchat", b2ID)
	require.NoError(t, err)
	fx.ownChat = own.ID
	require.NoError(t, os.MkdirAll(filepath.Join(home, "uploads", own.ID), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "uploads", own.ID, "file.txt"), []byte("hello"), 0o600))
	shared, err := store.NewSession(session.SessionTypeChat, "webchat", "x")
	require.NoError(t, err)
	fx.sharedChat = shared.ID
	sharedMeta := filepath.Join(home, "sessions", shared.ID, "meta.json")
	raw, err := os.ReadFile(sharedMeta)
	require.NoError(t, err)
	var identity map[string]any
	require.NoError(t, json.Unmarshal(raw, &identity))
	identity["agent_ids"] = []string{"x", b2ID} // joined by writing the identity file, as the delete tests do
	raw, err = json.Marshal(identity)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(sharedMeta, raw, 0o600))
	store.EvictSessionMeta(shared.ID) // drop the cached copy so the store reloads the two-agent record

	b2WriteTask(t, home, b2WorkAssigned, map[string]any{"agent_id": b2ID})
	b2WriteTask(t, home, b2WorkCreated, map[string]any{"created_by_agent_id": b2ID})

	redSeedWorkspace(t, home, b2Ws, workspacepkg.Workspace{ID: b2Ws, CoreTeam: []string{"x", b2ID}})
	b2SaveDelegation(t, home, b2Ws, []workspacepkg.DelegationEdge{{FromAgent: b2ID, ToAgent: "y"}, {FromAgent: "x", ToAgent: "z"}})
	fx.wBefore = b2DelegationElements(t, home, b2Ws)
	redSeedWorkspace(t, home, b2WorkV, workspacepkg.Workspace{ID: b2WorkV, CoreTeam: []string{"x", b2ID}})
	vPath := b2DelegationPath(t, home, b2WorkV)
	require.NoError(t, os.MkdirAll(filepath.Dir(vPath), 0o700))
	require.NoError(t, os.WriteFile(vPath, []byte(b2WorkVRecord), 0o600))
	require.NoError(t, os.MkdirAll(fx.summaries(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(fx.summaries(), b2ID+".md"), []byte("summary of the agent"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(fx.summaries(), "x.md"), []byte("summary of x"), 0o600))

	fx.before["shared_meta"] = b2ReadOrNil(t, home, "sessions", shared.ID, "meta.json")
	fx.before["created_task"] = b2ReadOrNil(t, home, "tasks", b2WorkCreated+".json")
	fx.before["v_delegation"] = b2ReadOrNil(t, vPath)
	fx.before["x_summary"] = b2ReadOrNil(t, fx.summaries(), "x.md")
	fx.before["notes"] = b2ReadOrNil(t, folder, "notes.txt")
	fx.before["agent_md"] = b2ReadOrNil(t, folder, "AGENT.md")
	fx.before["record"] = b2ReadOrNil(t, agentstore.RecordsDir(home), b2ID+".json")
	return fx
}

// b2WorkFailures names every B2-S-140 postcondition that does not hold. The
// production rows demand none; the fixture controls use the same list to prove
// the fixture and this checker can see what they claim to see.
func b2WorkFailures(t *testing.T, fx *b2WorkFixture) []string {
	t.Helper()
	var failed []string
	check := func(name string, ok bool) {
		if !ok {
			failed = append(failed, name)
		}
	}
	home := fx.home
	check("own_chat_deleted", b2ReadOrNil(t, home, "sessions", fx.ownChat, "meta.json") == nil)
	check("own_upload_deleted", b2ReadOrNil(t, home, "uploads", fx.ownChat, "file.txt") == nil)
	check("shared_chat_untouched", bytes.Equal(b2ReadOrNil(t, home, "sessions", fx.sharedChat, "meta.json"), fx.before["shared_meta"]))

	var task map[string]any
	assigned := b2ReadOrNil(t, home, "tasks", b2WorkAssigned+".json")
	unassigned := assigned != nil && json.Unmarshal(assigned, &task) == nil
	if unassigned {
		agent, _ := task["agent_id"].(string)
		unassigned = agent == "" && task["title"] == "Task "+b2WorkAssigned
	}
	check("task_unassigned", unassigned)
	check("created_task_untouched", bytes.Equal(b2ReadOrNil(t, home, "tasks", b2WorkCreated+".json"), fx.before["created_task"]))

	check("core_team_clean",
		slices.Equal(redLoadWorkspace(t, home, b2Ws).CoreTeam, []string{"x"}) &&
			slices.Equal(redLoadWorkspace(t, home, b2WorkV).CoreTeam, []string{"x"}))
	// In W only the edge naming the agent goes; every other element stays as it was.
	check("w_edges_cleaned", slices.Equal(b2DelegationElements(t, home, b2Ws), []string{fx.wBefore[1]}))
	check("v_delegation_untouched", bytes.Equal(b2DelegationBytes(t, home, b2WorkV), fx.before["v_delegation"]))

	check("v_summary_deleted", b2ReadOrNil(t, fx.summaries(), b2ID+".md") == nil &&
		bytes.Equal(b2ReadOrNil(t, fx.summaries(), "x.md"), fx.before["x_summary"]))
	check("files_kept", bytes.Equal(b2ReadOrNil(t, home, "agents", b2ID, "notes.txt"), fx.before["notes"]) &&
		bytes.Equal(b2ReadOrNil(t, home, "agents", b2ID, "AGENT.md"), fx.before["agent_md"]))
	check("soul_removed", b2ReadOrNil(t, home, "agents", b2ID, "SOUL.md") == nil)
	check("record_removed", b2ReadOrNil(t, agentstore.RecordsDir(home), b2ID+".json") == nil)
	return failed
}

// Fixture controls: they pass on the unchanged release. They prove (1) the
// fixture really holds every piece of work B2-S-140 names, (2) the checker is not
// vacuous (an untouched fixture fails exactly the checks that need a change and
// passes the ones that need none), and (3) the checker can see the failure the
// row exists to catch: the normal agent delete, run on this fixture, satisfies
// every postcondition except the untouched, incompletely read record of V (the
// spec's RED proof: "a build reusing the whole RunAgentDeleteCascade fails the V
// byte-identity assertion").
func TestB2RemoveWithWorkFixtures(t *testing.T) {
	t.Run("fixture_holds_the_work", func(t *testing.T) {
		fx := b2WorkFixtureBuild(t)
		home := fx.home
		require.NotEqual(t, fx.published, fx.current, "the agent was changed after publication, so its revision moved")
		require.Equal(t, fx.current, currentAgentRevision(t, fx.deps, b2ID))
		require.NotEmpty(t, fx.before["record"])
		require.ElementsMatch(t, [][]string{{b2ID}, {"x", b2ID}}, b2SessionAgentIDs(t, filepath.Join(home, "sessions")),
			"one chat of its own and one shared with x, both visible on disk")
		require.Equal(t, "hello", string(b2ReadOrNil(t, home, "uploads", fx.ownChat, "file.txt")))

		var assigned, created map[string]any
		require.NoError(t, json.Unmarshal(b2ReadOrNil(t, home, "tasks", b2WorkAssigned+".json"), &assigned))
		require.NoError(t, json.Unmarshal(b2ReadOrNil(t, home, "tasks", b2WorkCreated+".json"), &created))
		require.Equal(t, b2ID, assigned["agent_id"], "one task is assigned to the agent")
		require.Equal(t, b2ID, created["created_by_agent_id"], "one task was merely created by it")
		require.NotContains(t, created, "agent_id", "and is assigned to nobody")

		require.Equal(t, []string{"x", b2ID}, redLoadWorkspace(t, home, b2Ws).CoreTeam)
		require.Equal(t, []string{"x", b2ID}, redLoadWorkspace(t, home, b2WorkV).CoreTeam)
		require.Equal(t, []string{b2Marshal(t, workspacepkg.DelegationEdge{FromAgent: b2ID, ToAgent: "y"}), b2Marshal(t, workspacepkg.DelegationEdge{FromAgent: "x", ToAgent: "z"})}, fx.wBefore,
			"W holds the edge agent -> y and one element that does not name the agent")

		var record struct {
			Delegation []map[string]any `json:"delegation"`
		}
		require.NoError(t, json.Unmarshal(fx.before["v_delegation"], &record), "V's record is valid JSON")
		require.Equal(t, "b2-agent", record.Delegation[0]["to_agent"], "V holds the edge x -> agent")
		require.Equal(t, "must survive", record.Delegation[1]["unknown"], "and a row with a field the loader does not know, so the record cannot be read completely")

		require.Equal(t, "summary of the agent", string(b2ReadOrNil(t, fx.summaries(), b2ID+".md")))
		require.Equal(t, b2Sha(b2WorkSoul), b2Sha(string(b2ReadOrNil(t, home, "agents", b2ID, "SOUL.md"))), "SOUL.md is byte-identical to what the import wrote")
		require.Equal(t, b2WorkNotesBody, string(fx.before["notes"]))
		require.Equal(t, b2WorkEditedMD, string(fx.before["agent_md"]))
		require.NotEqual(t, b2Sha(b2WorkAgentMD), b2Sha(string(fx.before["agent_md"])), "AGENT.md is not what the import wrote, so it must be kept")
		require.Equal(t, b2Sha(b2WorkAgentMD), fx.item().OwnedFiles["agent_md_sha256"])
	})

	t.Run("checker_is_not_vacuous", func(t *testing.T) {
		fx := b2WorkFixtureBuild(t)
		require.Equal(t,
			[]string{"own_chat_deleted", "own_upload_deleted", "task_unassigned", "core_team_clean", "w_edges_cleaned", "v_summary_deleted", "soul_removed", "record_removed"},
			b2WorkFailures(t, fx), "an untouched fixture fails exactly the checks that need a change, and passes the four that need none")
	})

	t.Run("normal_delete_fails_only_the_v_byte_identity", func(t *testing.T) {
		fx := b2WorkFixtureBuild(t)
		res := systools.RunAgentDeleteCascade(fx.home, b2ID, fx.current, fx.deps.DeleteSessionStore(), nil)
		require.NoError(t, res.DeletionErr)
		require.False(t, res.CleanupFailed)
		require.Empty(t, res.Warnings)
		require.Equal(t, []string{"v_delegation_untouched"}, b2WorkFailures(t, fx),
			"the whole normal cascade rewrites V's incompletely read record: the instrument sees the R4-CRIT-002 class")
	})
}

// B2-S-140 (RED for Q1 B), DB2-35: the removal with work, its order, the rows it
// must never touch, and record-last on a failing step.
func TestB2RemoveImportedAgentWithWorkRequired(t *testing.T) {
	for _, kind := range []string{"full_work_and_foreign_data", "task_step_failure_record_last"} {
		t.Run(kind, func(t *testing.T) {
			if b2RemoveImportedAgentWithWork == nil {
				t.Fatalf("BLOCKED: RemoveImportedAgentWithWork(id, item) and its step log / task-step fault seam not implemented (or its port b2RemoveImportedAgentWithWork is not bound) — required by r7 B2-S-140 DB2-35; %s expects sessions -> tasks -> workspaces -> summaries -> DeleteState, shared chats, foreign home files and the incomplete delegation record byte-identical, record-last on every failure", kind)
			}
			fx := b2WorkFixtureBuild(t)
			wantOrder := []string{"sessions", "tasks", "workspaces", "summaries", "delete_state"}

			if kind == "full_work_and_foreign_data" {
				out := b2RemoveImportedAgentWithWork(t, fx.deps, b2ID, fx.item(), "")
				require.NoError(t, out.Err)
				require.Empty(t, out.StillPresent, "nothing of the agent is left behind")
				require.Empty(t, b2WorkFailures(t, fx), "own chat and upload gone; shared chat, created task and foreign files untouched; task unassigned; teams and W's edge cleaned; V's incompletely read record byte-identical; V's summary gone; record and SOUL.md gone")
				require.Equal(t, wantOrder, out.Steps, "the seam log shows the normal delete's order, with the workspace step in its place")
				for _, name := range []string{"cascadeCleanAgentWorkspaceReferences", "leaveWorkspaceLocked", "LoadDelegation"} {
					require.NotContains(t, out.Calls, name, "the unsafe step is not reused (R4-CRIT-002)")
				}
				require.Contains(t, out.LeftInPlace, "files", "notes.txt and the edited AGENT.md are reported as left in place")
				require.Contains(t, out.LeftInPlace, "delegation_not_edited", "V's incompletely read record is reported as not edited")
				return
			}

			out := b2RemoveImportedAgentWithWork(t, fx.deps, b2ID, fx.item(), "tasks")
			require.Contains(t, out.StillPresent, "agent", "a failed step keeps the agent: still_present, naming agent")
			require.NotContains(t, out.Steps, "delete_state", "no DeleteState call after a failed step (record last)")
			require.Equal(t, fx.before["record"], b2ReadOrNil(t, agentstore.RecordsDir(fx.home), b2ID+".json"), "the record is still there, byte-identical")
			require.Equal(t, fx.current, currentAgentRevision(t, fx.deps, b2ID), "and its revision is unchanged")

			retry := b2RemoveImportedAgentWithWork(t, fx.deps, b2ID, fx.item(), "")
			require.NoError(t, retry.Err, "Finish clean-up completes the removal")
			require.Empty(t, retry.StillPresent)
			require.Empty(t, b2WorkFailures(t, fx), "after the retry every postcondition of the full removal holds")
			require.Equal(t, wantOrder, retry.Steps, "and the retry's seam log shows the same order")
		})
	}
}
