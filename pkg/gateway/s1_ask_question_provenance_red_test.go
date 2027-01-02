package gateway

// #1960 / S1 #1991, Chief Architect ruling 2026-11-29, addendum 12:18Z item 4B
// (decisions/2026-11-29-ca-s1-secret-resume-provenance.md): the question-card
// resume dispatcher stamps bus.UnresolvedProvenance() ("The answer set records
// no provenance of the asking turn"), so the resumed turn loses the asking
// turn's origin. Ruling: store the asking turn's origins on the pending set
// (provenanceOrigins) at creation and stamp them back on resume
// (storedProvenance); a missing or empty stored value stays unresolved. The
// stored field is server-side only — no new key on any wire/Card/openapi type.
//
// These rows drive the PRODUCTION askUserResumeDispatcher.DispatchResume at
// the publish seam (the same shape TestAskUserResumeDispatcher_PublishesToBus
// uses): a real bus, the real dispatcher, no loop. The asking-turn capture and
// the loop-side chain are the pkg/agent pack
// (programs_helper_question_resume_provenance_red_test.go).
//
// The stored field is askuser.PendingSet.ProvenanceOrigins ([]string, json
// "provenance_origins" — the file's own tag style: routing_session_key,
// transcript_session_id, origin_label). Sets are planted through that JSON key
// (a serialized set is the durable form the registry persists and reloads), so
// these rows compile — and fail for their stated reason — before the field
// exists; if the implementation spells the key differently the rows stay red
// at their stated assert with "got unresolved, want web".
import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// s1AskPlantedSet answers the fixture set like a human and plants the stored
// origins under the durable JSON key, the way a set created from that origin
// persists.
func s1AskPlantedSet(t *testing.T, origins []string) *askuser.PendingSet {
	t.Helper()
	set := askSetFixture()
	set.Status = askuser.StatusAnswered
	set.Answers = []askuser.Answer{
		{Header: "Scope", QuestionText: "Which emails?", Selected: []string{"Only unanswered"}},
	}
	return s1AskPlantOrigins(t, set, origins)
}

// s1AskPlantOrigins injects provenance_origins into set's persisted form and
// reads it back (today the unknown key is silently ignored by unmarshal —
// which is exactly the gap under test).
func s1AskPlantOrigins(t *testing.T, set *askuser.PendingSet, origins []string) *askuser.PendingSet {
	t.Helper()
	raw, err := json.Marshal(set)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	m["provenance_origins"] = origins
	planted, err := json.Marshal(m)
	require.NoError(t, err)
	var out askuser.PendingSet
	require.NoError(t, json.Unmarshal(planted, &out))
	return &out
}

func s1AskDispatchResume(t *testing.T, set *askuser.PendingSet) bus.InboundMessage {
	t.Helper()
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	disp := &askUserResumeDispatcher{msgBus: mb}
	text, err := askuser.ResumeMessage(set)
	require.NoError(t, err)
	require.NoError(t, disp.DispatchResume(set, text))
	select {
	case got := <-mb.InboundChan():
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("BLOCKED: the resume dispatch never published to the bus — required by the §0.2 resume contract")
		return bus.InboundMessage{}
	}
}

// A set created from a web turn keeps the asking turn's origin: DispatchResume
// publishes it as the resume message's provenance.
// Fails today for the stated reason: the dispatcher stamps
// UnresolvedProvenance, so the resume carries no origin at all.
func TestS1AskQuestionProvenance_ResumePublishesStoredWebOrigin(t *testing.T) {
	set := s1AskPlantedSet(t, []string{"web"})
	got := s1AskDispatchResume(t, set)
	require.Equal(t, bus.NewProvenance(bus.OriginWeb), got.Provenance,
		"the resume publishes the asking turn's stored web origin, not unresolved")
	require.Equal(t, "webchat", got.Channel, "instrument: the resume still routes on the SPA channel")
	require.Equal(t, "session_owner_1", got.SessionID, "instrument: the resume still reaches the owner session")
}

// Fail closed: a set with no stored origin (written before the field) and a
// set with an empty stored value both stay unresolved. Passes today and must
// keep passing — the ruling widens nothing.
func TestS1AskQuestionProvenance_ResumeWithoutStoredOriginStaysUnresolved(t *testing.T) {
	for _, row := range []struct {
		name string
		set  *askuser.PendingSet
	}{
		{"missing_field", askSetFixture()},
		{"empty_value", s1AskPlantOrigins(t, askSetFixture(), []string{})},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := s1AskDispatchResume(t, row.set)
			require.True(t, got.Provenance.IsUnresolved(),
				"a missing or empty stored origin fails closed")
		})
	}
}

// The stored origin is durable with the set: a registry restarted over the
// same store reloads it (RearmSession) and the resumed turn still carries it.
// Fails today for the stated reason: nothing persists the origin, so the
// reloaded set dispatches unresolved.
func TestS1AskQuestionProvenance_PersistedSetKeepsOriginAcrossRestart(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	closeStoreAtCleanup(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	set := askSetFixture()
	set.TranscriptSessionID = meta.ID
	set.Status = askuser.StatusPending
	planted := s1AskPlantOrigins(t, set, []string{"web"})

	reg1 := askuser.NewRegistry(store, nil, askuser.Options{})
	t.Cleanup(reg1.Quiesce)
	require.NoError(t, reg1.CreatePending(planted))

	// A restart: a new registry over the same durable state.
	reg2 := askuser.NewRegistry(store, nil, askuser.Options{})
	t.Cleanup(reg2.Quiesce)
	require.NoError(t, reg2.RearmSession(meta.ID))
	reloaded, ok := reg2.PendingForSession(meta.ID)
	require.True(t, ok, "instrument: the reloaded registry serves the pending set")

	got := s1AskDispatchResume(t, reloaded)
	require.Equal(t, bus.NewProvenance(bus.OriginWeb), got.Provenance,
		"the persisted origin survives the restart and the resumed turn keeps it")
}

// The stored origin is one server-side field: it is not on the card wire
// type, not in the serialized card and not in the contract. The instrument
// first proves the planted set actually carries the key in its durable form,
// so its absence from the card below is meaningful.
func TestS1AskQuestionProvenance_StoredOriginIsServerSideOnly(t *testing.T) {
	set := s1AskPlantedSet(t, []string{"web"})
	durable, err := json.Marshal(set)
	require.NoError(t, err)
	require.Contains(t, string(durable), `"provenance_origins":["web"]`,
		"BLOCKED: the planted key must round-trip on the set's own JSON — if the durable form spells it differently, this pack's key must move with it")

	card := toAskUserCard(set, 30*time.Minute)
	raw, err := json.Marshal(card)
	require.NoError(t, err)
	var wire map[string]any
	require.NoError(t, json.Unmarshal(raw, &wire))
	for key := range wire {
		require.NotContains(t, strings.ToLower(key), "provenance", "card wire key %q", key)
	}
	cardType := reflect.TypeFor[generated.AskUserQuestionCard]()
	for i := 0; i < cardType.NumField(); i++ {
		require.NotContains(t, strings.ToLower(cardType.Field(i).Name), "provenance",
			"generated card field %s", cardType.Field(i).Name)
	}
	spec, err := os.ReadFile(filepath.Join("..", "..", "contracts", "openapi.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, strings.ToLower(string(spec)), "provenance_origins", "no contract change")
}
