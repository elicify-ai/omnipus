package gateway

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/stretchr/testify/require"
)

// p12305TurnSessionKey mirrors pkg/agent/loop_inbound.go::agentSessionKey
// (unexported): a tool.auto_approved row records the turn's session key
// ("agent:<agent>:session:<transcript session id>"), never the bare session id.
func p12305TurnSessionKey(agentID, sid string) string {
	return "agent:" + agentID + ":session:" + sid
}

// p12305AnswerOutboundCardYes requires the approval card for the call to be
// raised, answers it with allow_once and waits for the turn to finish. Since
// #2305 part one section 2 set_channel_outbound always asks, in every mode.
func p12305AnswerOutboundCardYes(t *testing.T, f *wu6Fixture, events agent.EventSubscription, sid, callID string) {
	t.Helper()
	entry := q7FollowupPendingOrCompleted(t, f, events, sid, callID)
	require.NotNil(t, entry, "set_channel_outbound always asks: the card for call %s must be raised", callID)
	require.Equal(t, "set_channel_outbound", entry.ToolName)
	cq2Action(t, f, entry, "allow_once")
	q7WaitTurn(t, f, events, sid)
}

// #2305 package 1, set_channel_outbound. The tool description says:
// "expected_revision is optional: leave it out, the tool reads the current
// settings itself and shows the person the current and the new list on the
// approval card." When the card is answered with yes (Auto, God Mode in force
// or a stored Allow) leaving it out must still save, using the revision read
// from the current settings.
func TestP12305OutboundNoExpectedRevisionSavedRows(t *testing.T) {
	rows := []p12305OutboundSaveCase{
		{name: "Auto", global: "ask", own: "ask", auto: true},
		{name: "GodModeInForce", global: "ask", own: "ask", god: true},
		{name: "StoredAllow", global: "allow", own: ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f, sid := p12305OutboundSaveFixture(t, "mia", row)
			before := t14Read(t, f, "telegram")
			const callID = "p1-outbound-no-revision-saved"
			args := cq2Args("telegram", "agent_may_start", []string{"222"})
			_, sent := args["expected_revision"]
			require.False(t, sent, "instrument: the call omits the optional expected_revision field")
			f.provider.setDefaultScript(q7Script(callID, args))
			events := q7FollowupStartAs(t, f, sid, "mia")
			p12305AnswerOutboundCardYes(t, f, events, sid, callID)

			var result map[string]any
			require.NoError(t, json.Unmarshal([]byte(f.provider.lastToolResult()), &result),
				"instrument: the real set_channel_outbound writer was attempted")
			require.Equal(t, "saved", result["status"], "the tool reads the current settings and saves the change")
			require.Equal(t, map[string]any{
				"policy":  "agent_may_start",
				"targets": []any{"telegram:222"},
			}, result["outbound"], "the saved result names the stored setting")
			t13AssertOutbound(t, f, "telegram", "agent_may_start", []string{"telegram:222"})
			after := t14Read(t, f, "telegram")
			require.NotEqual(t, before.Revision, after.Revision, "the save changed the current settings")
			require.Equal(t, after.Revision, result["revision"],
				"the result carries the revision of the current settings")
			if row.auto {
				turnKey := p12305TurnSessionKey("mia", sid)
				var autoApproved []map[string]any
				requested, granted := 0, 0
				for _, record := range q7AuditRead(t, f, sid, "set_channel_outbound", false) {
					if record["event"] == audit.EventToolAutoApproved &&
						record["session_id"] == turnKey && record["tool"] == "set_channel_outbound" {
						autoApproved = append(autoApproved, record)
					}
					fields, _ := record["fields"].(map[string]any)
					if fields["tool_call_id"] != callID || fields["session_id"] != sid {
						continue
					}
					switch record["event"] {
					case audit.EventToolPolicyAskRequested:
						requested++
					case audit.EventToolPolicyAskGranted:
						granted++
					}
				}
				require.Empty(t, autoApproved,
					"the card-answered Auto call writes no tool.auto_approved row")
				require.Equal(t, 1, requested,
					"the answered card writes exactly one tool.policy.ask.requested row for this call")
				require.Equal(t, 1, granted,
					"the yes writes exactly one tool.policy.ask.granted row for this call")
			}
		})
	}
}

// Counter-row: an expected_revision the agent sends that is not the current one
// is refused as a conflict and nothing is saved. Under Auto there is no card.
func TestP12305OutboundNoExpectedRevisionWrongRevisionRefused(t *testing.T) {
	f, sid := p12305OutboundSaveFixture(t, "mia", p12305OutboundSaveCase{
		name: "Auto", global: "ask", own: "ask", auto: true,
	})
	before := t13Before(t, f)
	current := t14Read(t, f, "telegram").Revision
	const wrongRevision = "p1-outbound-wrong-revision"
	require.NotEqual(t, current, wrongRevision, "instrument: the sent revision really is not the current settings' revision")
	const callID = "p1-outbound-no-revision-wrong"
	args := q7Args("telegram", "agent_may_start", wrongRevision, []string{"222"})
	require.Equal(t, wrongRevision, args["expected_revision"], "instrument: the agent sent the wrong revision")
	f.provider.setDefaultScript(q7Script(callID, args))
	events := q7FollowupStartAs(t, f, sid, "mia")
	cq2NoCard(t, f, events, sid, callID)

	failure := cq2Failure(t, f.provider.lastToolResult(), "CONFLICT", "stale_revision")
	require.NotEmpty(t, failure["message"], "the refusal explains why nothing was saved")
	t13Unchanged(t, f, before)
}

// Counter-row: when the current settings cannot be read, leaving out
// expected_revision fails and nothing is saved, in every row; the preparation
// fails before a card is shown.
func TestP12305OutboundNoExpectedRevisionUnreadableSettingsFail(t *testing.T) {
	rows := []p12305OutboundSaveCase{
		{name: "Auto", global: "ask", own: "ask", auto: true},
		{name: "GodModeInForce", global: "ask", own: "ask", god: true},
		{name: "StoredAllow", global: "allow", own: ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f, sid := p12305OutboundSaveFixture(t, "mia", row)
			before := t13Before(t, f)
			backup := f.f1277.configPath + ".p1-no-revision-unavailable"
			require.NoError(t, os.Rename(f.f1277.configPath, backup),
				"instrument: the current settings are genuinely unreadable at their configured path")
			t.Cleanup(func() { require.NoError(t, os.Rename(backup, f.f1277.configPath)) })
			_, readErr := os.ReadFile(f.f1277.configPath)
			require.ErrorIs(t, readErr, os.ErrNotExist, "instrument: a real settings read fails before the call")

			const callID = "p1-outbound-no-revision-unreadable"
			args := cq2Args("telegram", "agent_may_start", []string{"222"})
			f.provider.setDefaultScript(q7Script(callID, args))
			events := q7FollowupStartAs(t, f, sid, "mia")
			cq2NoCard(t, f, events, sid, callID)

			failure := cq2Failure(t, f.provider.lastToolResult(), "CONFIG_SAVE_FAILED", "")
			require.Equal(t, "could not save; nothing was changed", failure["message"],
				"the current settings could not be read, so nothing was saved")
			cq2RefusedAudit(t, f, sid, "mia", callID, "telegram", "preview_failed")
			turnKey := p12305TurnSessionKey("mia", sid)
			for _, record := range q7AuditRead(t, f, sid, "set_channel_outbound", false) {
				if record["event"] == audit.EventToolAutoApproved &&
					record["session_id"] == turnKey && record["tool"] == "set_channel_outbound" {
					t.Fatal("a call refused while reading the current settings must not be recorded as Auto-approved")
				}
			}
			_, afterErr := os.ReadFile(f.f1277.configPath)
			require.ErrorIs(t, afterErr, os.ErrNotExist, "no writer recreated the unreadable config file")
			backupBytes, err := os.ReadFile(backup)
			require.NoError(t, err)
			require.Equal(t, before.disk, backupBytes, "the saved config bytes remain unchanged")
			require.Equal(t, before.live.Channels, f.al.GetConfig().Channels, "no live settings changed")
		})
	}
}
