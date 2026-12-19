package agent

// #1960 / S1 #1991, Chief Architect ruling 2026-11-29 (decisions/
// 2026-11-29-ca-s1-secret-resume-provenance.md), option C: a program token
// card keeps the provenance of the turn that raised it, and the continuation
// after submit resumes with it (live dispatch and post-restart dispatch).
//
// RED: today dispatchSecretResume stamps bus.UnresolvedProvenance(), so the
// first resumed command never gets the program token.
//
// The server-side field is secretrequest.Record.RaisedFromOrigin ([]string,
// the stored form storedProvenance reads). The tests that must name it use a
// reflection bridge so a missing field fails loudly instead of breaking the
// build (same pattern as pkg/sandbox/s1_proxy_port_test.go).
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/stretchr/testify/require"
)

const (
	s1ResumeToken       = "tok_valid_12345" // the fixture's connected GitHub token, 15 bytes + newline = 16
	s1ResumeFieldName   = "RaisedFromOrigin"
	s1ResumeAskCall     = "s1-resume-ask"
	s1ResumeCommandCall = "s1-resume-count"
)

func s1ResumeConfigure(cfg *config.Config) {
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"
	cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
}

// s1ResumeRaisedFrom reads secretrequest.Record.RaisedFromOrigin; a missing or
// wrongly typed field is a loud failure, never a skip.
func s1ResumeRaisedFrom(t *testing.T, rec secretrequest.Record) []string {
	t.Helper()
	field := reflect.ValueOf(rec).FieldByName(s1ResumeFieldName)
	if !field.IsValid() {
		t.Fatal("BLOCKED: secretrequest.Record.RaisedFromOrigin []string not implemented — required by the Chief Architect 2026-11-29 ruling (card request keeps the origin of the turn that raised it)")
	}
	require.Equal(t, reflect.TypeFor[[]string](), field.Type(), "the stored origin is the []string form storedProvenance reads")
	origins, ok := field.Interface().([]string)
	require.True(t, ok)
	return origins
}

// s1ResumeClearRaisedFrom returns rec with the field cleared (a planted or
// legacy record without it).
func s1ResumeClearRaisedFrom(t *testing.T, rec secretrequest.Record) secretrequest.Record {
	t.Helper()
	_ = s1ResumeRaisedFrom(t, rec) // fails loudly while the field does not exist
	field := reflect.ValueOf(&rec).Elem().FieldByName(s1ResumeFieldName)
	field.Set(reflect.Zero(field.Type()))
	return rec
}

// s1ResumeRaise drives a real turn on the root session with the given input,
// scripted to call request_secret(program=github), then (after the card is
// submitted) one bash command that counts the program token bytes. It returns
// the submitted record and the live continuation wake, not yet processed.
func s1ResumeRaise(t *testing.T, f *wu5Fixture, sid string, input bus.InboundMessage) (secretrequest.Record, bus.InboundMessage) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(f.home, "workspaces", "sales", "work"), 0o700))
	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'RESUME_CHILD_RAN'", s1ResumeCountPath(f))
	f.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: s1ResumeAskCall, Type: "function", Name: "request_secret",
			Arguments: map[string]any{"purpose": "connect GitHub", "program": "github"}}}},
		wu5BashCall(s1ResumeCommandCall, command),
		wu5Stop("resume probe completed"),
	})
	input.SessionID, input.ChatID = sid, sid
	_, _, err := f.al.processMessage(context.Background(), input)
	require.NoError(t, err)
	f.waitForCalls(sid, 1, "request_secret raised the program card")
	var pending *gen.SessionStateSecretRequest
	for _, card := range f.al.SecretRequests().Snapshot(wu5Owner, sid) {
		if card.State == "pending" {
			pending = &card
			break
		}
	}
	require.NotNil(t, pending, "instrument: a pending program card exists (the raise leg works before the fix)")
	submitted := f.submitPrivate(cardToRecord(f, *pending), s1ResumeToken)
	require.Equal(t, "submitted", submitted.Card.State)
	return submitted, f.takeWake(submitted.Card.RequestId)
}

func s1ResumeCountPath(f *wu5Fixture) string {
	return filepath.Join(f.home, "workspaces", "sales", "work", "resume-count")
}

// s1ResumeRunWake processes the continuation and returns the token byte count
// the first resumed command saw plus that command's result text.
func s1ResumeRunWake(t *testing.T, f *wu5Fixture, sid string, wake bus.InboundMessage) (string, string) {
	t.Helper()
	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err)
	f.waitForCalls(sid, 3, "the resumed turn ran its first command")
	result := f.provider.resultForCall(sid, s1ResumeCommandCall)
	require.Contains(t, result, "RESUME_CHILD_RAN", "a tool denial is not proof the child got no token")
	raw, err := os.ReadFile(s1ResumeCountPath(f))
	require.NoError(t, err)
	return strings.TrimSpace(string(raw)), result
}

func s1ResumeWebInput() bus.InboundMessage {
	return bus.InboundMessage{Channel: "webchat", Content: "connect GitHub", Provenance: bus.NewProvenance(bus.OriginWeb)}
}

// A turn carried by the web chat whose work came from the telegram
// connection (no channel person on the turn, so request_secret admits it).
func s1ResumeTelegramWorkInput() bus.InboundMessage {
	return bus.InboundMessage{Channel: "webchat", Content: "connect GitHub", Provenance: bus.NewProvenance(bus.ConnectorOrigin("telegram"))}
}

// Test (a): raised from web chat -> the continuation is web provenance and the
// first resumed command gets the program token. Fails today: the wake is
// UnresolvedProvenance, so the program is withheld ("could not be confirmed").
func TestS1ResumeProvenance_WebChatCardResumesWithWebProvenanceAndToken(t *testing.T) {
	f := newProgramsTurnFixtureFor(t, s1ResumeConfigure)
	programsWireMessaging(t, f)
	sid := f.mainSession("sales", "dev")
	_, wake := s1ResumeRaise(t, f, sid, s1ResumeWebInput())

	count, result := s1ResumeRunWake(t, f, sid, wake)
	require.Equal(t, bus.NewProvenance(bus.OriginWeb), wake.Provenance,
		"the continuation inbound message carries the web-chat provenance of the turn that raised the card, not unresolved")
	require.NotContains(t, result, programsUnresolvedNotice, "the web-chat card is not withheld as unconfirmed")
	require.Equal(t, "16", count, "the first resumed bash command gets the program token the person just saved")
}

// Test (b): raised by work from the telegram connection (programs switch off)
// -> still withheld, with that connection's notice, never the web-chat rule
// (web chat programs are ON in this fixture, so widening would give the token).
// Fails today for the stated reason: the notice is the unresolved one.
func TestS1ResumeProvenance_ConnectionWorkCardStaysWithheldWithConnectionNotice(t *testing.T) {
	f := newProgramsTurnFixtureFor(t, s1ResumeConfigure)
	programsWireMessaging(t, f)
	sid := f.mainSession("sales", "dev")
	_, wake := s1ResumeRaise(t, f, sid, s1ResumeTelegramWorkInput())

	count, result := s1ResumeRunWake(t, f, sid, wake)
	require.Equal(t, bus.NewProvenance(bus.ConnectorOrigin("telegram")), wake.Provenance,
		"the continuation keeps the telegram origin of the turn that raised the card")
	require.Equal(t, "0", count, "no widening: submitting the card in the web app does not turn telegram work into web work")
	require.Contains(t, result, programsTelegramNotice, "withheld with the origin's own notice")
	require.NotContains(t, result, programsUnresolvedNotice)
}

// Test (c): a record without the field (planted/legacy) -> unresolved, with
// the "could not be confirmed" notice. The record is a real web-raised one
// with the field cleared, dispatched through the real dispatchSecretResume.
// Fails today (loudly) because the field does not exist to clear.
func TestS1ResumeProvenance_RecordWithoutFieldStaysUnresolved(t *testing.T) {
	f := newProgramsTurnFixtureFor(t, s1ResumeConfigure)
	programsWireMessaging(t, f)
	sid := f.mainSession("sales", "dev")
	submitted, _ := s1ResumeRaise(t, f, sid, s1ResumeWebInput())
	planted := s1ResumeClearRaisedFrom(t, submitted)
	require.NoError(t, f.al.dispatchSecretResume(planted))
	wake := f.takeWake(submitted.Card.RequestId)

	require.True(t, wake.Provenance.IsUnresolved(), "a missing field fails closed")
	count, result := s1ResumeRunWake(t, f, sid, wake)
	require.Equal(t, "0", count)
	require.Contains(t, result, programsUnresolvedNotice)
}

// The stored field survives a registry save/load, and the post-restart
// re-dispatch (Recover + RetryResumes -> dispatchSecretResume) resumes with it.
func TestS1ResumeProvenance_StoredFieldSurvivesRestartAndRedispatchKeepsIt(t *testing.T) {
	for _, row := range []struct {
		name   string
		input  bus.InboundMessage
		stored []string
		want   string
	}{
		{"web", s1ResumeWebInput(), []string{"web"}, "16"},
		{"telegram", s1ResumeTelegramWorkInput(), []string{"connector:telegram"}, "0"},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newProgramsTurnFixtureFor(t, s1ResumeConfigure)
			programsWireMessaging(t, f)
			sid := f.mainSession("sales", "dev")
			submitted, _ := s1ResumeRaise(t, f, sid, row.input) // the live wake is lost, as in a crash

			require.Equal(t, row.stored, s1ResumeRaisedFrom(t, submitted), "the card request recorded the origin of the turn that raised it")
			f.al.secretRequests.mu.Lock()
			f.al.secretRequests.registry = nil // a restart: new registry, same disk
			f.al.secretRequests.mu.Unlock()
			reg := f.al.SecretRequests()
			require.NoError(t, reg.Recover())
			loaded, err := reg.Get(submitted.Card.RequestId, submitted.Owner)
			require.NoError(t, err)
			require.Equal(t, row.stored, s1ResumeRaisedFrom(t, loaded), "the field is persisted with the record and read back after restart")

			require.NoError(t, reg.RetryResumes())
			wake := f.takeWake(submitted.Card.RequestId)
			require.Equal(t, row.stored, provenanceOrigins(wake.Provenance), "the post-restart dispatch resumes with the stored origin")
			count, _ := s1ResumeRunWake(t, f, sid, wake)
			require.Equal(t, row.want, count)
		})
	}
}

// The origin is one server-side field: it is not on the Card wire type, not
// in the serialized card and not in the contract (no contract change).
func TestS1ResumeProvenance_FieldIsNotOnTheCardWireType(t *testing.T) {
	f := newProgramsTurnFixtureFor(t, s1ResumeConfigure)
	programsWireMessaging(t, f)
	sid := f.mainSession("sales", "dev")
	submitted, _ := s1ResumeRaise(t, f, sid, s1ResumeWebInput())
	require.Equal(t, []string{"web"}, s1ResumeRaisedFrom(t, submitted), "instrument: the field exists and is set, so its absence from the card below is meaningful")

	raw, err := json.Marshal(submitted.Card)
	require.NoError(t, err)
	var wire map[string]any
	require.NoError(t, json.Unmarshal(raw, &wire))
	for key := range wire {
		lower := strings.ToLower(key)
		require.NotContains(t, lower, "provenance", "card wire key %q", key)
		require.NotContains(t, lower, "raised_from", "card wire key %q", key)
	}
	cardType := reflect.TypeOf(submitted.Card)
	for i := 0; i < cardType.NumField(); i++ {
		require.NotContains(t, strings.ToLower(cardType.Field(i).Name), "raisedfrom", "generated Card field %s", cardType.Field(i).Name)
	}
	spec, err := os.ReadFile(filepath.Join("..", "..", "contracts", "openapi.yaml"))
	require.NoError(t, err)
	require.NotContains(t, strings.ToLower(string(spec)), "raised_from", "no contract change")
}
