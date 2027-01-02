package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

type p12305DiscordLookupObservation struct {
	target  string
	policy  string
	targets []string
	err     error
}

// Discord does not use the Telegram handler; one lookup through the
// connector's ResolveOutboundTarget proves the check happened before the save.
func p12305DiscordNoRevisionFixture(t *testing.T, row p12305OutboundSaveCase) (*wu6Fixture, string) {
	t.Helper()
	f := q7Fixture(t, "discord", "discord", "jim")
	require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
		inst := cfg.Channels["discord"]
		inst.Enabled = true
		cfg.Channels["discord"] = inst
		return cfgfile.Save(f.f1277.configPath, cfg)
	}))
	sid := q7FollowupCaller(t, f, "mia", row.god, row.auto)
	q7FollowupStoredPolicies(t, f, "mia", row.global, row.own)
	return f, sid
}

// Row 1 (#2305 package 1): the card is answered with yes and no
// expected_revision is sent, all three cases, Discord target. The tool reads
// the current settings itself, checks the target once before saving, and
// returns the saved setting with the current settings' revision.
func TestP12305OutboundNoExpectedRevisionDiscordTargetCheckedAndSaved(t *testing.T) {
	rows := []p12305OutboundSaveCase{
		{name: "Auto", global: "ask", own: "ask", auto: true},
		{name: "GodModeInForce", global: "ask", own: "ask", god: true},
		{name: "StoredAllow", global: "allow", own: ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f, sid := p12305DiscordNoRevisionFixture(t, row)
			adapter := cq2DiscordEdge(f, true, "")
			var mu sync.Mutex
			var observations []p12305DiscordLookupObservation
			adapter.lookup = func(_ context.Context, canonical string) channels.OutboundTargetResult {
				cfg, err := f.al.GetConfig().Clone()
				obs := p12305DiscordLookupObservation{target: canonical, err: err}
				if err == nil && cfg != nil {
					if out := cfg.Channels["discord"].Outbound; out != nil {
						obs.policy = out.Policy
						obs.targets = append([]string{}, []string(out.Targets)...)
					}
				}
				mu.Lock()
				observations = append(observations, obs)
				mu.Unlock()
				return channels.OutboundTargetResult{}
			}
			before := t14Read(t, f, "discord")
			const callID = "p1-outbound-no-revision-discord-saved"
			args := cq2Args("discord", "agent_may_start", []string{"222"})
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
				"targets": []any{"discord:222"},
			}, result["outbound"], "the saved result names the stored setting")
			t13AssertOutbound(t, f, "discord", "agent_may_start", []string{"discord:222"})
			after := t14Read(t, f, "discord")
			require.NotEqual(t, before.Revision, after.Revision, "the save changed the current settings")
			require.Equal(t, after.Revision, result["revision"],
				"the result carries the revision of the current settings")
			require.Equal(t, []string{"discord:222"}, adapter.lookupSnapshot(),
				"the target was checked exactly once through the connector")
			mu.Lock()
			got := append([]p12305DiscordLookupObservation{}, observations...)
			mu.Unlock()
			require.Len(t, got, 1)
			require.NoError(t, got[0].err)
			require.Equal(t, "discord:222", got[0].target)
			require.Equal(t, "reply_only", got[0].policy,
				"the target check observed the old settings before the save")
			require.Empty(t, got[0].targets,
				"the target check observed the old empty target list before the save")
		})
	}
}

// Row 2 (#2305 package 1): the same three cases with a Discord target
// that is not a text channel. The preparation refuses before any card and
// nothing is saved; no Auto-approved audit row is written (row 7).
func TestP12305OutboundNoExpectedRevisionDiscordUnsupportedTargetRefused(t *testing.T) {
	rows := []p12305OutboundSaveCase{
		{name: "Auto", global: "ask", own: "ask", auto: true},
		{name: "GodModeInForce", global: "ask", own: "ask", god: true},
		{name: "StoredAllow", global: "allow", own: ""},
	}
	const postedReason = "this kind of Discord channel cannot receive a posted message; use a text channel, announcement channel or thread id"
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f, sid := p12305DiscordNoRevisionFixture(t, row)
			adapter := cq2DiscordEdge(f, true, "unsupported_channel_kind")
			before := t13Before(t, f)
			const callID = "p1-outbound-no-revision-discord-refused"
			args := cq2Args("discord", "agent_may_start", []string{"222"})
			_, sent := args["expected_revision"]
			require.False(t, sent, "instrument: the call omits the optional expected_revision field")
			f.provider.setDefaultScript(q7Script(callID, args))
			events := q7FollowupStartAs(t, f, sid, "mia")
			cq2NoCard(t, f, events, sid, callID)

			failure := cq2Failure(t, f.provider.lastToolResult(), "INVALID_TARGETS", "invalid_targets")
			require.Equal(t, "some entries are not valid targets; nothing was saved", failure["message"],
				"the refusal says nothing was saved")
			require.Equal(t, cq2JSON(t, []any{map[string]any{
				"code":   "unsupported_channel_kind",
				"index":  0,
				"reason": postedReason,
				"target": "222",
			}}), cq2JSON(t, failure["target_errors"]),
				"the refusal names the target kind and the fixed reason")
			cq2RefusedAudit(t, f, sid, "mia", callID, "discord", "invalid_targets")
			turnKey := p12305TurnSessionKey("mia", sid)
			for _, record := range q7AuditRead(t, f, sid, "set_channel_outbound", false) {
				if record["event"] == audit.EventToolAutoApproved &&
					record["session_id"] == turnKey && record["tool"] == "set_channel_outbound" {
					t.Fatal("a preparation that refuses must not leave a tool.auto_approved audit row")
				}
			}
			t13Unchanged(t, f, before)
			require.Equal(t, []string{"discord:222"}, adapter.lookupSnapshot(),
				"the target was checked once before the refusal")
		})
	}
}

// Row 5 (#2305 package 1): a card was shown for an Ask call, and a call reaches
// Execute without a revision number and without a pin. It is refused with
// today's text and nothing is saved.
func TestP12305OutboundCardShownDirectExecuteWithoutRevisionFailsClosed(t *testing.T) {
	f := q7Fixture(t, "telegram", "telegram", "jim")
	sid := cq2Caller(t, f, "mia", false, false)
	const callID = "p1-outbound-card-shown-direct"
	args := cq2Args("telegram", "agent_may_start", []string{"222"})
	events := cq2Start(t, f, sid, "mia", callID, args)
	entry := q7PendingOrFailOnTurnEnd(t, f, events, sid, callID)
	require.NotNil(t, entry, "instrument: the Ask call showed an approval card first")
	before := t13Before(t, f)

	failure := q7Error(t,
		q7ExecuteAs(t, f, "mia", cq2Args("telegram", "agent_may_start", []string{"222"})),
		"INVALID_INPUT")
	require.Equal(t, "no approved revision; nothing was saved", failure["message"],
		"execute must not read the current revision as a substitute for approval")
	t13Unchanged(t, f, before)

	cq2Action(t, f, entry, "deny")
	q7WaitTurn(t, f, events, sid)
	t13Unchanged(t, f, before)
}
