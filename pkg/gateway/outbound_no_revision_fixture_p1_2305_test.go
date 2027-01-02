package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

type p12305OutboundSaveCase struct {
	name, global, own, grant string
	god, auto                bool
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
