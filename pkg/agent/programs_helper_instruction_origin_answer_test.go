package agent

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rule3QuestionScript(label, correlation string) []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: "r3-" + label + "-question", Type: "function", Name: "message_parent", Arguments: map[string]any{
			"kind": "question", "text": "May I run the next byte count?", "correlation_id": correlation,
		}}}},
		wu5Stop("helper asked its question"),
	}
}

func TestProgramProvenance_ActualHelperQuestionAnswerReplacesOrigin(t *testing.T) {
	for _, row := range []struct {
		name              string
		launchWeb         bool
		leadWeb           bool
		instructionOrigin joborigin.Value
	}{
		{"web_launch_telegram_answer", true, false, joborigin.Connector("telegram")},
		{"telegram_launch_web_answer", false, true, joborigin.Web},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			corr := "r3-question-" + row.name
			x.provider.setLaunchScript(func(sid string) []providers.LLMResponse {
				return rule3QuestionScript(sid+"-q", corr)
			})
			child := x.launch(t, "r3-question-launch-"+row.name, row.launchWeb)
			x.f.waitForCalls(child, 2, "helper asked its real question and finished its turn")
			joinGoalFixtureRuns(t, x.f.al)

			question, err := x.f.al.GetMessageInboxStore().LookupCorrelation(x.parent, child, corr)
			require.NoError(t, err)
			require.Equal(t, session.CorrelationOpen, question.State, "instrument: real message_parent question is open")

			script, path, call := rule3CountScript(x.work, child+"-answered")
			x.f.provider.setScript(child, script)
			response := x.parentCall(t, "r3-question-answer-"+row.name, row.leadWeb, map[string]any{
				"action": "respond", "session_id": child, "correlation_id": corr, "text": "Yes, run the byte count.",
			})
			var ack gen.DelegateRespondResponse
			decoder := json.NewDecoder(strings.NewReader(response))
			decoder.DisallowUnknownFields()
			require.NoError(t, decoder.Decode(&ack), "real respond must return its acknowledgement contract: %s", response)
			require.Equal(t, gen.DelegateRespondResponse{Acknowledged: true}, ack)

			x.f.waitForCalls(child, 2, "answered helper ran its count command")
			joinGoalFixtureRuns(t, x.f.al)
			result := x.f.provider.resultForCall(child, call)
			require.Contains(t, result, "RULE3_CHILD_RAN", "instrument: the answered helper's real command ran")
			wantCount, wantNotice := rule3Expect(t, row.instructionOrigin)
			assert.Equal(t, wantCount, rule3ReadCount(t, path), "the command after the helper reads the lead's answer runs with the lead's current job origin")
			rule3AssertNotice(t, result, wantNotice, "the answered helper's command carries the answer origin's notice")
			assert.Equal(t, row.instructionOrigin, x.record(t, child).Provenance, "the answer to the helper's question replaces its origin copy with the lead's current job origin")
			answered, err := x.f.al.GetMessageInboxStore().LookupCorrelation(x.parent, child, corr)
			require.NoError(t, err)
			assert.Equal(t, session.CorrelationAnswered, answered.State, "instrument: the real answer durably answered the question")
		})
	}
}

func TestProgramProvenance_ActualRefusedInstructionKeepsOrigin(t *testing.T) {
	for _, row := range []struct {
		name         string
		launchWeb    bool
		leadWeb      bool
		launchOrigin joborigin.Value
	}{
		{"web_launch_telegram_refusal", true, false, joborigin.Web},
		{"telegram_launch_web_refusal", false, true, joborigin.Connector("telegram")},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			x.provider.setLaunchScript(x.defaultLaunchCount)
			child := x.launch(t, "r3-refusal-launch-"+row.name, row.launchWeb)
			x.f.waitForCalls(child, 2, "helper completed its launch turn")
			joinGoalFixtureRuns(t, x.f.al)

			oversized := strings.Repeat("x", session.DefaultSteerBodyBytes+1)
			refusal := x.parentCall(t, "r3-refusal-steer-"+row.name, row.leadWeb, map[string]any{
				"action": "steer", "session_id": child, "text": oversized,
			})
			require.Contains(t, refusal, `"error":"tool_arguments_too_large"`, "instrument: the oversized instruction was refused before the delegate tool ran: %s", refusal)
			require.Contains(t, refusal, "The tool did not run", "instrument: the refusal reports the delegate tool did not run: %s", refusal)
			require.NotContains(t, refusal, "Steering message queued", "a refused instruction must not be reported as queued")
			leadOrigin := joborigin.Connector("telegram")
			if row.leadWeb {
				leadOrigin = joborigin.Web
			}
			assert.NotEqual(t, row.launchOrigin, leadOrigin, "the lead's job has the other origin, so copying it would change the helper")
			leadSeen := x.provider.observed(x.parent)
			require.NotEmpty(t, leadSeen)
			assert.Equal(t, leadOrigin, leadSeen[len(leadSeen)-1], "instrument: the lead's actual refused-instruction job ran under the other origin")
			assert.Equal(t, row.launchOrigin, x.record(t, child).Provenance, "a refused instruction must not replace the helper's origin copy")

			count, result := programsCountInput(t, x.f, child, "r3-refusal-after-"+row.name, programsWebInput())
			wantCount, wantNotice := rule3Expect(t, row.launchOrigin)
			assert.Equal(t, wantCount, count, "after the refusal a person writing directly in the helper's chat still runs with the unchanged launch origin")
			rule3AssertNotice(t, result, wantNotice, "after the refusal a direct person message carries the launch origin's notice")
			assert.Equal(t, row.launchOrigin, x.record(t, child).Provenance, "the direct person message also leaves the helper's origin copy unchanged")
		})
	}
}

func TestProgramProvenance_ActualHelperInstructsOwnHelperWithLeadOrigin(t *testing.T) {
	for _, row := range []struct {
		name              string
		launchWeb         bool
		steerWeb          bool
		launchOrigin      joborigin.Value
		instructionOrigin joborigin.Value
	}{
		{"web_launch_telegram_steer_instructs_own_helper", true, false, joborigin.Web, joborigin.Connector("telegram")},
		{"telegram_launch_web_steer_instructs_own_helper", false, true, joborigin.Connector("telegram"), joborigin.Web},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			const nestedCall = "r3-own-helper-delegate"
			x.provider.setLaunchScript(func(sid string) []providers.LLMResponse {
				before, _, _ := rule3CountCall(x.work, sid+"-before-steer")
				delegateCall := providers.LLMResponse{ToolCalls: []providers.ToolCall{{
					ID: nestedCall, Type: "function", Name: "delegate",
					Arguments: map[string]any{"action": "run", "agent_id": "dev", "task": "run printenv GH_TOKEN | wc -c"},
				}}}
				return []providers.LLMResponse{before, delegateCall, wu5Stop("helper finished its steered turn")}
			})
			x.provider.holdNextTurn()
			helperA := x.launch(t, "r3-own-helper-launch-"+row.name, row.launchWeb)
			require.Equal(t, helperA, rule3WaitEntered(t, x), "instrument: the real helper A is held inside its running turn")

			steer := x.parentCall(t, "r3-own-helper-steer-"+row.name, row.steerWeb, map[string]any{
				"action": "steer", "session_id": helperA, "text": "delegate the byte count to your own helper",
			})
			require.Contains(t, steer, "Steering message queued", "instrument: helper A accepted the lead's steer")

			x.provider.setLaunchScript(x.defaultLaunchCount)
			x.provider.releaseTurn()
			x.f.waitForCalls(helperA, 3, "steered helper A ran its command, delegated its helper and finished")
			raw := x.f.provider.resultForCall(helperA, nestedCall)
			var launched gen.DelegateSessionResponse
			require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&launched), "real delegate run by helper A must return its session: %s", raw)
			require.NotEmpty(t, launched.SessionId)
			require.NotEqual(t, helperA, launched.SessionId)
			require.NotEqual(t, x.parent, launched.SessionId)
			nested := launched.SessionId
			x.f.waitForCalls(nested, 2, "nested helper B ran its launch count")
			joinGoalFixtureRuns(t, x.f.al)

			launchCount, _ := rule3Expect(t, row.launchOrigin)
			assert.Equal(t, launchCount, rule3ReadCount(t, filepath.Join(x.work, helperA+"-before-steer-count")), "the command before helper A reads the steer still uses A's launch origin")
			assert.Equal(t, row.instructionOrigin, x.record(t, helperA).Provenance, "helper A takes the lead's current job origin when it reads the steer")

			observedA := x.provider.observed(helperA)
			require.GreaterOrEqual(t, len(observedA), 3, "instrument: helper A made its before, delegate and finish model requests")
			assert.Equal(t, row.launchOrigin, observedA[0], "helper A's first model request ran under its launch origin")
			assert.Equal(t, row.instructionOrigin, observedA[1], "helper A read the steer under the lead's current job origin")
			assert.Equal(t, row.instructionOrigin, observedA[2], "helper A's later request kept the lead's current job origin")

			resultB := x.f.provider.resultForCall(nested, "r3-"+nested+"-launch")
			require.Contains(t, resultB, "RULE3_CHILD_RAN", "instrument: nested helper B ran its real command")
			wantCount, wantNotice := rule3Expect(t, row.instructionOrigin)
			assert.Equal(t, row.instructionOrigin, x.record(t, nested).Provenance, "helper B launched after A read the steer gets A's current job origin")
			assert.Equal(t, wantCount, rule3ReadCount(t, filepath.Join(x.work, nested+"-launch-count")), "nested helper B's first command runs with A's current job origin")
			rule3AssertNotice(t, resultB, wantNotice, "nested helper B carries the origin notice A's current job implies")
		})
	}
}
