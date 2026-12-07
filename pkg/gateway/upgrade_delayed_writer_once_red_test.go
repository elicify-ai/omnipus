package gateway

import (
	"encoding/json"
	"net/http"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// Test 72, group Q (Q-ONCE). Spec: NM-01 (line 412: a writer hands in only its
// own change and it is applied once, inside the lock) and line 437 (the pairing
// writer is split so that only the disk read, the channel-order check and the
// change run inside UpdateConfigFile; the preview and order locks run before
// it). Founder-answered Q-ONCE (team-lead, 2026-11-29, "A with adjustment"): a
// create over REST on a gateway WITH a channel manager answers 201 and leaves
// exactly one record, and the update twin answers 200 and gives one new stored
// revision.
//
// The fixture is q7PolicyFixture: the real mux, the real bearer middleware, a
// real channel manager and the real reload loop. A gateway without a channel
// manager (the nsBoot harness of the no-state tests) never reaches the ordered
// pairing writer, which is why the rows below need this fixture.
//
// The update rows save Mia's memory_enabled flag. Mia is a built-in agent, so
// name, description, figure, role, color and soul are protected on her
// (pkg/agentmutation/policy.go::ordinaryProtected) and a save of one of those is
// refused before any writer runs; memory_enabled is editable and has nothing to
// do with the tool or skill rules, so the rows isolate the once-per-write rule.
//
// Observed: the HTTP answer of the real route, and the agent records on disk
// through agentstore (List, ReadState), never through the answer alone.
//
// CHECK targets (listed, not run by the author): (1) a writer whose change runs
// in the preview and again in the commit (the shipped BE-21-3 shape) turns the
// create row (500) and the update row (409) red; (2) a writer that ignores the
// revision precondition turns the control row red (200 instead of 409); (3) a
// create that publishes the agent to the live registry twice or not at all turns
// the registry assertion of the create row red.

func dwOnceGroup(t *testing.T) {
	t.Run("create_over_rest_answers_201_and_leaves_exactly_one_record", dwOnceCreate)
	t.Run("update_over_rest_answers_200_and_one_new_stored_revision", dwOnceUpdate)
	t.Run("control_stale_revision_is_refused_409_and_saves_nothing", dwOnceStaleControl)
}

// dwJSON marshals a request body; a marshal error fails the test (never a
// hand-quoted string).
func dwJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

// dwRecordIDs lists the agent record ids on disk. It also asserts the instrument:
// the inventory sees every record (no skipped one), so "exactly one new record"
// cannot be satisfied by a record the listing silently skipped.
func dwRecordIDs(t *testing.T, store *agentstore.Store) []string {
	t.Helper()
	agents, skipped, err := store.List()
	require.NoError(t, err)
	require.Empty(t, skipped, "instrument: the agent inventory sees every record")
	ids := make([]string, 0, len(agents))
	for i := range agents {
		ids = append(ids, agents[i].ID)
	}
	sort.Strings(ids)
	return ids
}

// dwNewIDs returns the ids in after that are not in before.
func dwNewIDs(before, after []string) []string {
	seen := make(map[string]bool, len(before))
	for _, id := range before {
		seen[id] = true
	}
	var added []string
	for _, id := range after {
		if !seen[id] {
			added = append(added, id)
		}
	}
	return added
}

func dwOnceCreate(t *testing.T) {
	f := q7PolicyFixture(t)
	// Production registers the exact collection route in addition to rest.go's
	// slash subtree (see TestQ7FollowupS4_RegisteredCreateRefusesAllowButAcceptsAskAndDeny).
	f.mux.Handle("/api/v1/agents", f.api.withAuth(f.api.HandleAgents))
	store := agentstore.New(f.f1277.home)
	before := dwRecordIDs(t, store)
	require.Contains(t, before, "mia", "instrument: the fixture holds Mia's record")

	body := dwJSON(t, map[string]any{"type": "Main", "name": "Once create probe", "soul": "A test colleague."})
	rec := t14Request(t, f.wu6Fixture, http.MethodPost, "/api/v1/agents", body, true)

	assert.Equal(t, http.StatusCreated, rec.Code,
		"NM-01 / line 437: one create answers 201 on a gateway with a channel manager; the writer's change is applied once, inside the lock, so the answer is never a storage failure for the record it just stored: %s",
		rec.Body.String())

	added := dwNewIDs(before, dwRecordIDs(t, store))
	assert.Len(t, added, 1, "exactly one new agent record on disk after one create (new ids: %v)", added)

	if rec.Code != http.StatusCreated {
		return // the answer carries no agent: the assertions below need it
	}
	created := decodeAgentResp(t, rec.Body.Bytes())
	require.NotEmpty(t, created.Id, "the 201 body names the created agent")
	assert.Equal(t, []string{created.Id}, added, "the one new record is the one the answer names")
	_, registered := f.al.GetRegistry().GetAgent(created.Id)
	assert.True(t, registered, "the created agent is in the live registry when the 201 is answered")
}

func dwOnceUpdate(t *testing.T) {
	f := q7PolicyFixture(t)
	store := agentstore.New(f.f1277.home)
	start, err := store.ReadState("mia")
	require.NoError(t, err)
	require.NotEmpty(t, start.Revision, "instrument: the stored record has a revision to save against")
	require.Nil(t, start.Agent.MemoryEnabled, "instrument: the fixture record starts without a stored memory_enabled")

	body := dwJSON(t, map[string]any{"revision": start.Revision, "memory_enabled": false})
	rec := t14Request(t, f.wu6Fixture, http.MethodPut, "/api/v1/agents/mia", body, true)

	assert.Equal(t, http.StatusOK, rec.Code,
		"NM-01 / line 437: one save with the current revision answers 200 on a gateway with a channel manager; a 409 here means the writer's change ran a second time against the revision its first run produced: %s",
		rec.Body.String())

	saved, err := store.ReadState("mia")
	require.NoError(t, err)
	require.NotNil(t, saved.Agent.MemoryEnabled, "the one change of the save is stored")
	assert.False(t, *saved.Agent.MemoryEnabled, "the stored memory_enabled is the requested false")
	assert.NotEqual(t, start.Revision, saved.Revision, "one save gives a new stored revision")

	if rec.Code != http.StatusOK {
		return // no answered revision to chain from
	}
	answered := decodeAgentResp(t, rec.Body.Bytes())
	assert.Equal(t, saved.Revision, answered.Revision,
		"the answered revision is the one the store holds after the save, so the client's next save can use it")

	// The chained second save uses the revision the first answer carried.
	next := dwJSON(t, map[string]any{"revision": answered.Revision, "memory_enabled": true})
	rec2 := t14Request(t, f.wu6Fixture, http.MethodPut, "/api/v1/agents/mia", next, true)
	assert.Equal(t, http.StatusOK, rec2.Code, "a second save with the answered revision answers 200: %s", rec2.Body.String())
	final, err := store.ReadState("mia")
	require.NoError(t, err)
	require.NotNil(t, final.Agent.MemoryEnabled, "the second save's change is stored")
	assert.True(t, *final.Agent.MemoryEnabled, "the stored memory_enabled is the second save's true")
	assert.NotEqual(t, saved.Revision, final.Revision, "the second save gives yet another stored revision")
}

// dwOnceStaleControl is the instrument for the 409 above: a well-formed but
// stale revision is refused with 409 "conflict" and nothing is written by the
// refused request, so a 409 on a current revision is a real finding and not a
// route that always answers 409.
func dwOnceStaleControl(t *testing.T) {
	f := q7PolicyFixture(t)
	store := agentstore.New(f.f1277.home)
	start, err := store.ReadState("mia")
	require.NoError(t, err)

	// Another writer saves in between: the revision the request carries is stale.
	_, err = store.Update("mia", func(a *config.AgentConfig) error {
		off := false
		a.MemoryEnabled = &off
		return nil
	})
	require.NoError(t, err)
	moved, err := store.ReadState("mia")
	require.NoError(t, err)
	require.NotEqual(t, start.Revision, moved.Revision, "instrument: the in-between write moved the revision")

	body := dwJSON(t, map[string]any{"revision": start.Revision, "memory_enabled": true})
	rec := t14Request(t, f.wu6Fixture, http.MethodPut, "/api/v1/agents/mia", body, true)

	assert.Equal(t, http.StatusConflict, rec.Code, "a stale revision is refused with 409: %s", rec.Body.String())
	assert.JSONEq(t, `{"error":"conflict","code":"conflict"}`, rec.Body.String(), "the refusal is the conflict answer")
	after, err := store.ReadState("mia")
	require.NoError(t, err)
	require.NotNil(t, after.Agent.MemoryEnabled)
	assert.False(t, *after.Agent.MemoryEnabled, "the refused save changed nothing: the in-between false is still stored")
	assert.Equal(t, moved.Revision, after.Revision, "the refused save left the revision alone")
}
