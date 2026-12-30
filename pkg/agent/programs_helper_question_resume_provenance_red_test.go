package agent

// #1960 / S1 #1991, Chief Architect ruling 2026-11-29, addendum 12:18Z item 4B
// and addendum 12:28Z (decisions/2026-11-29-ca-s1-secret-resume-provenance.md):
// a turn that resumes after a question card is stamped
// bus.UnresolvedProvenance() (pkg/gateway/ws_ask_user.go DispatchResume: "The
// answer set records no provenance of the asking turn"). A delegate launched
// from that resumed turn therefore stamps its helper with an empty lineage
// (steeredLaunchProvenance), and the helper's very first command is withheld.
//
// Ruling: store the asking turn's origin on the question set
// (provenanceOrigins, the stored form storedProvenance reads) at creation,
// and stamp it back on the resume. A missing or empty stored value stays
// unresolved (fail closed). The stored field is server-side only.
//
// RED: the ask turn, the pending set, the submit/resume dispatch into the real
// bus, the resumed turn and the real delegate launch are all production code;
// only the model is scripted. The one edge pkg/agent cannot drive is the
// gateway's own DispatchResume — this file's resume dispatcher reproduces its
// publish contract (same message shape; Provenance = the stored form of the
// set's stored origins) so the loop side is end-to-end; the real
// DispatchResume is pinned by the pkg/gateway pack
// (s1_ask_question_provenance_red_test.go).
//
// The stored field is named askuser.PendingSet.ProvenanceOrigins []string
// (json "provenance_origins", the file's own tag style: routing_session_key,
// transcript_session_id, origin_label). The tests that must name it use a
// reflection bridge so a missing field fails loudly ("BLOCKED: ...") instead
// of breaking the build.
import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const s1AskQuestionFieldName = "ProvenanceOrigins"

// s1QuestionStoredOrigins reads askuser.PendingSet.ProvenanceOrigins; a
// missing or wrongly typed field is a loud failure, never a skip.
func s1QuestionStoredOrigins(t testing.TB, set *askuser.PendingSet) []string {
	t.Helper()
	if set == nil {
		t.Fatal("instrument: no pending set to read")
	}
	field := reflect.ValueOf(set).Elem().FieldByName(s1AskQuestionFieldName)
	if !field.IsValid() {
		t.Fatal("BLOCKED: askuser.PendingSet.ProvenanceOrigins []string not implemented — required by the Chief Architect 2026-11-29 item-4B ruling (the question set stores the asking turn's origin and the resume stamps it back)")
	}
	require.Equal(t, reflect.TypeFor[[]string](), field.Type(), "the stored origin is the []string form storedProvenance reads")
	origins, ok := field.Interface().([]string)
	require.True(t, ok)
	return origins
}

// s1QuestionClearStoredOrigins returns set with the stored origins cleared
// (a set written before the field, or a value that failed to store).
func s1QuestionClearStoredOrigins(t testing.TB, set *askuser.PendingSet) *askuser.PendingSet {
	t.Helper()
	_ = s1QuestionStoredOrigins(t, set) // fails loudly while the field does not exist
	field := reflect.ValueOf(set).Elem().FieldByName(s1AskQuestionFieldName)
	field.Set(reflect.Zero(field.Type()))
	return set
}

// programsAskResumeDispatcher publishes the §0.2 resume message the way the
// production gateway dispatcher does, with the stored provenance stamped back
// (the real DispatchResume's read side; see the file comment).
type programsAskResumeDispatcher struct {
	t      testing.TB
	msgBus *bus.MessageBus
}

func (d *programsAskResumeDispatcher) DispatchResume(set *askuser.PendingSet, resumeText string) error {
	origins := s1QuestionStoredOrigins(d.t, set)
	msg := bus.InboundMessage{
		Channel:       set.Channel,
		ChatID:        set.ChatID,
		SessionID:     set.TranscriptSessionID,
		Content:       resumeText,
		UserInitiated: true, // a human submitted the answer
		Sender:        bus.SenderInfo{CanonicalID: "webchat_user"},
		GatewayUserID: set.Owner,
		Provenance:    storedProvenance(origins),
	}
	if set.AgentID != "" {
		msg.Metadata = map[string]string{"agent_id": set.AgentID}
	}
	return d.msgBus.PublishInbound(context.Background(), msg)
}

// programsAskResumeTake takes the §0.2 resume message the dispatcher
// published, for the test to drive through the real processMessage path.
func programsAskResumeTake(t testing.TB, f *wu5Fixture, parent string) bus.InboundMessage {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case msg := <-f.bus.InboundChan():
			if msg.Channel == "webchat" && msg.SessionID == parent && strings.HasPrefix(msg.Content, "Answers to your questions (card_id=") {
				return msg
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("BLOCKED: no question-resume message was published for %s — required by the ask-user resume contract (§0.2)", parent)
	return bus.InboundMessage{}
}

// programsAskResumeFixture is the delegated-helper fixture with the ask-user
// tool admitted at boot (its policy map is snapshotted at loop construction —
// a post-construction mutation reads as a mid-turn policy change and denies
// the call) plus the real ask-user registry wired the way the gateway wires
// it (session store as the meta store, this file's dispatcher on the resume
// seam).
func programsAskResumeFixture(t *testing.T) (*wu5Fixture, string, string, *askuser.Registry, *programsOriginProvider) {
	t.Helper()
	stubMemory(t, false, true) // Control only the host-memory signal, not admission.
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delegate"] = "allow"
		cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
		cfg.Sandbox.ToolPolicies[tools.AskUserQuestionToolName] = "allow"
		cfg.Performance = config.DefaultConfig().Performance
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
	})
	programsWireMessaging(t, f)
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al))
	require.NoError(t, workspace.SaveRecord(f.home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"dev", "mia"}}))
	require.NoError(t, workspace.SaveDelegation(f.home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "dev"}}))
	parent := f.mainSession("sales", "dev")
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	inst, ok := f.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	inst.Provider = &programsHelperProvider{wu5ScriptedProvider: f.provider, parent: parent, work: work}
	disp := &programsAskResumeDispatcher{t: t, msgBus: f.bus}
	reg := askuser.NewRegistry(f.al.GetSessionStore(), disp, askuser.Options{})
	f.al.SetAskUserRegistry(reg)
	recorder := programsRecordOrigins(t, f, "dev")
	return f, parent, work, reg, recorder
}

// programsAskQuestion parks a real web turn of parent on a real question
// card through the real ask_user_question tool, and returns the pending set.
func programsAskQuestion(t *testing.T, f *wu5Fixture, reg *askuser.Registry, parent string) *askuser.PendingSet {
	t.Helper()
	f.provider.setScript(parent, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: "s1b-ask", Type: "function", Name: tools.AskUserQuestionToolName,
			Arguments: map[string]any{"questions": []any{map[string]any{
				"header":      "Scope",
				"question":    "Which emails should I process?",
				"options":     []any{map[string]any{"label": "Only unanswered"}, map[string]any{"label": "All"}},
				"recommended": "Only unanswered",
			}}}}}},
	})
	input := programsWebInput()
	input.SessionID, input.ChatID = parent, parent
	_, _, err := f.al.processMessage(context.Background(), input)
	require.NoError(t, err)
	f.waitForCalls(parent, 1, "the web turn parked on its question card")
	set, ok := reg.PendingForSession(parent)
	require.True(t, ok, "instrument: the real ask turn created its pending set")
	return set
}

// Row B1, end to end on the real loop: a web turn asks a question, the person
// answers, the resumed turn keeps the asking turn's origin, delegates a
// helper through the real delegate tool, and that helper's lifecycle row 1
// says ["web"] and its first bash command gets the token.
//
// Fails today at the reflection bridge: the set records no provenance of the
// asking turn, so there is nothing to stamp back.
func TestProgramsHelperQuestionResumeProvenance_WebAskResumeDelegatesHelperWithWebLineage(t *testing.T) {
	f, parent, work, reg, recorder := programsAskResumeFixture(t)

	set := programsAskQuestion(t, f, reg, parent)
	asking := recorder.observed(parent)
	require.NotEmpty(t, asking, "instrument: the asking turn reached the model boundary")
	require.Equal(t, []string{"web"}, provenanceOrigins(asking[0]), "instrument: the asking turn ran under the web origin")

	origins := s1QuestionStoredOrigins(t, set)
	require.Equal(t, []string{"web"}, origins, "the set stored the asking turn's origin")

	require.NoError(t, reg.Submit(set.CardID, parent, wu5Owner, []askuser.SubmittedAnswer{
		{Header: "Scope", Selected: []string{"Only unanswered"}},
	}))
	resume := programsAskResumeTake(t, f, parent)
	require.Equal(t, joborigin.Web, resume.Provenance,
		"the resume turn keeps the asking turn's origin, not unresolved")

	child := programsDelegateFromInput(t, f, parent, "s1b-delegate", resume)
	rec, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.Equal(t, []string{"web"}, rec.Provenance,
		"the helper launched from the resumed turn carries the asking turn's origin in its lifecycle row 1")

	raw, err := os.ReadFile(filepath.Join(work, child+"-count"))
	require.NoError(t, err)
	require.Equal(t, "16", strings.TrimSpace(string(raw)), "the helper's first bash command gets the program token")
	result := f.provider.resultForCall(child, "program-helper-count")
	require.Contains(t, result, "PROGRAM_HELPER_CHILD_RAN", "instrument: the helper's real command ran")
	require.NotContains(t, result, programsUnresolvedNotice, "the helper is not withheld as unconfirmed")
}

// Control row B2 (fail closed): a set whose stored origins are missing keeps
// the resume unresolved, the helper without lineage, and the token withheld
// with the unresolved notice. The cleared set is dispatched the way the
// registry dispatches a resolved one (dispatchResume hands the resume
// dispatcher a cloned set; the registry path's own fail-closed behaviour is
// pinned by the pkg/gateway pack), and the resumed turn's whole delegate
// chain stays real. Must keep passing after the fix; fails today at the
// bridge, because the field to clear does not exist yet.
func TestProgramsHelperQuestionResumeProvenance_MissingStoredOriginStaysUnresolved(t *testing.T) {
	f, parent, work, reg, _ := programsAskResumeFixture(t)

	set := s1QuestionClearStoredOrigins(t, programsAskQuestion(t, f, reg, parent))
	resumeText, err := askuser.ResumeMessage(set)
	require.NoError(t, err)
	disp := &programsAskResumeDispatcher{t: t, msgBus: f.bus}
	require.NoError(t, disp.DispatchResume(set, resumeText))
	resume := programsAskResumeTake(t, f, parent)
	require.True(t, resume.Provenance.IsUnresolved(), "a missing stored value stays unresolved (fail closed)")

	child := programsDelegateFromInput(t, f, parent, "s1b-delegate-control", resume)
	rec, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.Empty(t, rec.Provenance, "no origin, no lineage for the helper")

	raw, err := os.ReadFile(filepath.Join(work, child+"-count"))
	require.NoError(t, err)
	require.Equal(t, "0", strings.TrimSpace(string(raw)), "fail closed: the helper's first command gets no token")
	result := f.provider.resultForCall(child, "program-helper-count")
	require.Contains(t, result, "PROGRAM_HELPER_CHILD_RAN", "instrument: the helper's real command ran")
	require.Contains(t, result, programsUnresolvedNotice, "withheld with the unresolved notice, never a permissive fallback")
}
