package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/stretchr/testify/require"
)

type p12305OutboundSaveCase struct {
	name, global, own, grant string
	god, auto                bool
}

// Every §9 row that changes from a card or a refusal to a save makes an
// observable write. No baseline file or its remaining controls are replaced.
func TestP12305OutboundChatNoCardRowsPersist(t *testing.T) {
	ordinary := []p12305OutboundSaveCase{
		{"GodMode", "ask", "ask", "", true, false},
		{"Auto", "ask", "ask", "", false, true},
		{"InheritedGrantGodAndAuto", "ask", "ask", "inherited", true, true},
		{"StoredAllowStillAsksInGodMode", "allow", "allow", "", true, false},
	}
	omnipus := []p12305OutboundSaveCase{
		{"R02_GodMode", "ask", "", "", true, false},
		{"R03_storedAllow", "allow", "", "", false, false},
		{"R03_storedAllow_GodMode", "allow", "", "", true, false},
		{"R11_Auto", "ask", "", "", false, true},
		{"R14_inheritedGrant", "ask", "", "inherited", true, true},
	}
	formerDenials := []p12305OutboundSaveCase{
		{"R05", "deny", "", "", true, false},
		{"R07b", "deny", "ask", "exact", true, true},
		{"R08", "deny", "", "", true, false},
		{"R10", "deny", "", "", true, true},
		{"R12", "deny", "", "exact", true, false},
	}
	for _, group := range []struct {
		name, caller string
		cases        []p12305OutboundSaveCase
		repeat       bool
	}{
		{"ordinary_repeat", "mia", ordinary, true},
		{"omnipus_repeat", string(coreagent.IDOmnipus), omnipus, true},
		{"ordinary_former_denial", "mia", formerDenials, false},
		{"omnipus_former_denial", string(coreagent.IDOmnipus), formerDenials, false},
	} {
		for _, row := range group.cases {
			t.Run(group.name+"/"+row.name, func(t *testing.T) {
				f, sid := p12305OutboundSaveFixture(t, group.caller, row)
				p12305OutboundChatSave(t, f, sid, group.caller, row.grant, "p1-outbound-first", "222", false)
				if group.repeat {
					p12305OutboundChatSave(t, f, sid, group.caller, row.grant, "p1-outbound-repeat", "333", true)
				}
			})
		}
	}
}

func p12305OutboundSaveFixture(t *testing.T, caller string, row p12305OutboundSaveCase) (*wu6Fixture, string) {
	t.Helper()
	f := q7Fixture(t, "telegram", "telegram", "jim")
	if caller == string(coreagent.IDOmnipus) {
		q7FollowupContext(t, f)
		q7TurnPolicy(t, f, row.global, row.own, row.god, row.auto)
		return f, q7TurnSession(t, f)
	}
	sid := q7FollowupCaller(t, f, caller, row.god, row.auto)
	q7FollowupStoredPolicies(t, f, caller, row.global, row.own)
	return f, sid
}

func p12305SeedOutboundLegacyGrant(t *testing.T, f *wu6Fixture, sid, caller, grant string, args map[string]any) {
	t.Helper()
	if grant == "" {
		return
	}
	grants := f.al.ApprovalGrants()
	owner := sid
	if grant == "inherited" {
		owner = "p1-outbound-legacy-parent"
	}
	require.True(t, grants.Record(owner, caller, p12305Outbound, args), "instrument: old untimed entry is present, not minted by the card under test")
	if grant == "inherited" {
		grants.InheritFrom(owner, caller, sid, caller)
	}
	require.True(t, grants.IsAllowed(sid, caller, p12305Outbound, args), "instrument: a matching legacy allowance exists")
}

func p12305OutboundChatSave(t *testing.T, f *wu6Fixture, sid, caller, grant, callID, target string, repeat bool) {
	t.Helper()
	before := t14Read(t, f, "telegram")
	args := q7Args("telegram", "agent_may_start", before.Revision, []string{target})
	p12305SeedOutboundLegacyGrant(t, f, sid, caller, grant, args)
	if repeat {
		f.provider.appendDefaultScript(q7Script(callID, args))
	} else {
		f.provider.setDefaultScript(q7Script(callID, args))
	}
	var events agent.EventSubscription
	if caller == string(coreagent.IDOmnipus) {
		events = q7StartTurn(t, f, sid)
	} else {
		events = q7FollowupStartAs(t, f, sid, caller)
	}
	cq2NoCard(t, f, events, sid, callID)
	// The end event precedes the foreground cleanup. Do not start a repeat
	// until the previous turn has actually released the chat.
	require.Eventually(t, func() bool {
		_, _, _, active := f.al.ActiveForegroundTurnInfo(sid)
		return !active
	}, time.Second, time.Millisecond)
	p12305AssertOutboundSaved(t, f, before.Revision, target)
}

func p12305AssertOutboundSaved(t *testing.T, f *wu6Fixture, oldRevision, target string) {
	t.Helper()
	var result map[string]any
	require.NoError(t, json.Unmarshal([]byte(f.provider.lastToolResult()), &result), "instrument: the scripted real writer was attempted")
	require.Equal(t, "saved", result["status"])
	t13AssertOutbound(t, f, "telegram", "agent_may_start", []string{"telegram:" + target})
	require.NotEqual(t, oldRevision, t14Read(t, f, "telegram").Revision, "the save changed the revision")
}

func TestP12305OutboundUnattendedNoCardRowsPersist(t *testing.T) {
	for _, row := range []struct {
		caller, grant string
		god           bool
	}{
		{"mia", "exact", true},
		{string(coreagent.IDOmnipus), "exact", false},
		{string(coreagent.IDOmnipus), "inherited", false},
	} {
		for _, auto := range []bool{false, true} {
			mode := "both_off"
			if auto {
				mode = "suppressed_by_mode"
			}
			t.Run(row.caller+"/"+row.grant+"/"+mode, func(t *testing.T) {
				setup := p12305OutboundSaveCase{global: "ask", god: row.god && auto, auto: auto}
				if row.caller == "mia" {
					setup.own = "ask"
				}
				f, sid := p12305OutboundSaveFixture(t, row.caller, setup)
				before := t13Before(t, f)
				rev := t14Read(t, f, "telegram").Revision
				args := q7Args("telegram", "agent_may_start", rev, []string{"222"})
				p12305SeedOutboundLegacyGrant(t, f, sid, row.caller, row.grant, args)
				const callID = "p1-outbound-unattended"
				f.provider.setDefaultScript(q7Script(callID, args))
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, err := f.al.ProcessScheduled(ctx, row.caller, sid, "change posting policy", "webchat", callID)
				require.NoError(t, err, "not a task run waiting on a card")
				require.Empty(t, f.reg.pendingApprovals())
				require.Zero(t, cq2RequestCount(f, sid, callID))
				if auto {
					p12305AssertOutboundSaved(t, f, rev, "222")
				} else {
					require.Contains(t, f.provider.lastToolResult(), "denied", "instrument: the concrete call was refused")
					t13Unchanged(t, f, before)
				}
			})
		}
	}
}

// §1/S-125: a direct timed answer must not consume the real exact-action card.
func TestP12305OutboundTimedChoiceConflictsWithoutConsumingCard(t *testing.T) {
	for _, scope := range []string{"", "exact", "prefix"} {
		name := scope
		if name == "" {
			name = "omitted"
		}
		t.Run(name, func(t *testing.T) {
			api, reg := newTestRestAPIWithApprovalReg(t)
			args := q7Args("telegram", "reply_only", "p1-outbound-revision", []string{})
			caller := string(coreagent.IDOmnipus)
			const sid = "p1-outbound-session"
			entry, accepted := reg.requestApproval("p1-outbound-timed", p12305Outbound, args, caller, sid, "p1-outbound-turn")
			require.True(t, accepted, "instrument: a real request is pending")
			t.Cleanup(func() { reg.resolve(entry.ApprovalID, ApprovalActionCancel, false) })
			actions, durations := offeredActions(entry)
			require.Equal(t, []string{"allow_once", "deny", "cancel"}, actions)
			require.Empty(t, durations)
			grants := api.agentLoop.ApprovalGrants()
			assertNoGrant := func() {
				t.Helper()
				require.False(t, grants.IsAllowed(sid, caller, p12305Outbound, args))
				require.False(t, grants.IsAllowed(sid, caller, p12305Outbound, nil))
			}
			assertNoGrant()
			w := q7PostApproval(t, api, entry.ApprovalID, "allow_for", "1h", scope)
			require.Equal(t, http.StatusConflict, w.Code, "only the standard exact-action rejection is allowed: %s", w.Body.String())
			require.JSONEq(t, `{"error":"This choice is not available for this request."}`, w.Body.String())
			require.Same(t, entry, reg.get(entry.ApprovalID))
			require.Equal(t, ApprovalStatePending, entry.state)
			select {
			case outcome := <-entry.resultCh:
				t.Fatalf("timed refusal resolved the call: %+v", outcome)
			default:
			}
			assertNoGrant()
			once := postToolApproval(t, api, entry.ApprovalID, "allow_once")
			require.Equal(t, http.StatusOK, once.Code, "the same card still accepts Allow once")
			assertNoGrant()
		})
	}
}
