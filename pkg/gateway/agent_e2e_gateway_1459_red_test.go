package gateway

// RED test for epic #1459 lane C: the scripted end-to-end run through the
// gateway. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 test 38; FR-021 trace; US-1.1 + US-3.1. "Real model not required
// (tool calls scripted)": the turn's model responses are scripted, the agent
// calls get_agent then update_agent through the gateway.
//
// BLOCKED in RED: the repo has no scripted agent-turn harness at the gateway
// level (a fake OpenAI-compatible provider endpoint wired into a gateway
// restAPI + agent loop, with tool-call responses scripted). The t5 harness
// (packageAPI) starts a loop but provides no scripted model transport, and a
// real provider call is out of scope for unit tests. Lane A builds the harness
// (test infrastructure, not product routing) or the epic re-scopes test 38.
import "testing"

func TestE2E_OmnipusReadsJimThenChangesFallback(t *testing.T) {
	t.Fatal("BLOCKED: no scripted agent-turn harness at the gateway level (scripted model transport for a restAPI + agent loop) — required by spec section 9 test 38 / FR-021 trace")
}
