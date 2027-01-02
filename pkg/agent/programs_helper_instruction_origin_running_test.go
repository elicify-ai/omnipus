package agent

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgramProvenance_ActualRunningHelperInstructionReplacesOrigin(t *testing.T) {
	for _, row := range []struct {
		name              string
		launchWeb         bool
		steerWeb          bool
		launchOrigin      joborigin.Value
		instructionOrigin joborigin.Value
	}{
		{"web_launch_telegram_steer", true, false, joborigin.Web, joborigin.Connector("telegram")},
		{"telegram_launch_web_steer", false, true, joborigin.Connector("telegram"), joborigin.Web},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			x.provider.setLaunchScript(func(sid string) []providers.LLMResponse {
				before, _, _ := rule3CountCall(x.work, sid+"-before")
				after, _, _ := rule3CountCall(x.work, sid+"-after")
				return []providers.LLMResponse{before, after, wu5Stop("running helper finished")}
			})
			x.provider.holdNextTurn()

			child := x.launch(t, "r3-running-launch-"+row.name, row.launchWeb)
			require.Equal(t, child, rule3WaitEntered(t, x), "instrument: the real launched helper is held inside its running turn")

			steer := x.parentCall(t, "r3-running-steer-"+row.name, row.steerWeb, map[string]any{
				"action": "steer", "session_id": child, "text": "run printenv GH_TOKEN | wc -c",
			})
			require.Contains(t, steer, "Steering message queued", "instrument: the running helper's steer was accepted by the real delegate tool")
			x.provider.releaseTurn()
			x.f.waitForCalls(child, 3, "running helper read the steer and ran both count commands")
			joinGoalFixtureRuns(t, x.f.al)

			beforePath := filepath.Join(x.work, child+"-before-count")
			afterPath := filepath.Join(x.work, child+"-after-count")
			beforeResult := x.f.provider.resultForCall(child, "r3-"+child+"-before")
			afterResult := x.f.provider.resultForCall(child, "r3-"+child+"-after")
			require.Contains(t, beforeResult, "RULE3_CHILD_RAN", "instrument: the command before the steer really ran")
			require.Contains(t, afterResult, "RULE3_CHILD_RAN", "instrument: the command after the steer really ran")

			launchCount, launchNotice := rule3Expect(t, row.launchOrigin)
			instructionCount, instructionNotice := rule3Expect(t, row.instructionOrigin)
			assert.Equal(t, launchCount, rule3ReadCount(t, beforePath), "the command before the helper reads the steer still uses the launch copy")
			assert.Equal(t, instructionCount, rule3ReadCount(t, afterPath), "the first command after the helper reads the steer runs with the lead's current job origin")
			rule3AssertNotice(t, beforeResult, launchNotice, "the command before the steer carries the launch origin's notice")
			rule3AssertNotice(t, afterResult, instructionNotice, "the command after the steer carries the instruction origin's notice")
			assert.Equal(t, row.instructionOrigin, x.record(t, child).Provenance, "the lead's running-helper instruction replaces the helper's origin copy")
		})
	}
}

func (x *rule3Fixture) stopHeldHelper(t *testing.T, label string, launchWeb bool) string {
	t.Helper()
	x.provider.setLaunchScript(x.defaultLaunchCount)
	x.provider.holdNextTurn()
	child := x.launch(t, "r3-stop-launch-"+label, launchWeb)
	require.Equal(t, child, rule3WaitEntered(t, x), "instrument: the real helper is held inside its launch turn")
	stop := x.parentCall(t, "r3-stop-"+label, launchWeb, map[string]any{"action": "stop_all", "session_id": child})
	require.Equal(t, oneStopReply(child), stop, "the real stop_all action reached the one Stop path")
	awaitLandedStopped(t, x.f.al, child, "helper stopped before "+label)
	return child
}

func TestProgramProvenance_ActualStoppedHelperResumedWithTextTakesLeadOrigin(t *testing.T) {
	for _, row := range []struct {
		name              string
		launchWeb         bool
		leadWeb           bool
		launchOrigin      joborigin.Value
		instructionOrigin joborigin.Value
	}{
		{"web_launch_telegram_resume_text", true, false, joborigin.Web, joborigin.Connector("telegram")},
		{"telegram_launch_web_resume_text", false, true, joborigin.Connector("telegram"), joborigin.Web},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			child := x.stopHeldHelper(t, row.name, row.launchWeb)
			script, path, call := rule3CountScript(x.work, child+"-resumed-text")
			x.f.provider.setScript(child, script)

			resume := x.parentCall(t, "r3-resume-text-"+row.name, row.leadWeb, map[string]any{
				"action": "resume", "session_id": child, "text": "Run the byte count now.",
			})
			require.NotContains(t, resume, "delegate: resume:", "instrument: the real resume action was accepted: %s", resume)
			x.f.waitForCalls(child, 2, "resumed helper ran its count command")
			joinGoalFixtureRuns(t, x.f.al)

			result := x.f.provider.resultForCall(child, call)
			require.Contains(t, result, "RULE3_CHILD_RAN", "instrument: the resumed helper command really ran")
			wantCount, wantNotice := rule3Expect(t, row.instructionOrigin)
			assert.Equal(t, wantCount, rule3ReadCount(t, path), "the first command after the helper reads the resume text runs with the lead's current job origin")
			rule3AssertNotice(t, result, wantNotice, "the resumed helper's command carries the instruction origin's notice")
			assert.Equal(t, row.instructionOrigin, x.record(t, child).Provenance, "resume with text replaces the stopped helper's origin copy with the lead's current job origin")
		})
	}
}

func TestProgramProvenance_ActualStoppedHelperResumedWithoutTextKeepsLaunchOrigin(t *testing.T) {
	for _, row := range []struct {
		name         string
		launchWeb    bool
		leadWeb      bool
		launchOrigin joborigin.Value
	}{
		// The lead has the other origin, so a wrong implementation that copies
		// the lead's origin on a text-less resume would be caught here.
		{"web_launch_telegram_bare_resume", true, false, joborigin.Web},
		{"telegram_launch_web_bare_resume", false, true, joborigin.Connector("telegram")},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newRule3Fixture(t)
			child := x.stopHeldHelper(t, row.name, row.launchWeb)
			script, path, call := rule3CountScript(x.work, child+"-resumed-bare")
			x.f.provider.setScript(child, script)

			resume := x.parentCall(t, "r3-resume-bare-"+row.name, row.leadWeb, map[string]any{
				"action": "resume", "session_id": child,
			})
			require.NotContains(t, resume, "delegate: resume:", "instrument: the real bare resume action was accepted: %s", resume)
			leadOrigin := joborigin.Connector("telegram")
			if row.leadWeb {
				leadOrigin = joborigin.Web
			}
			assert.NotEqual(t, row.launchOrigin, leadOrigin, "the lead's job has the other origin, so copying it would change the helper")
			leadSeen := x.provider.observed(x.parent)
			require.NotEmpty(t, leadSeen)
			assert.Equal(t, leadOrigin, leadSeen[len(leadSeen)-1], "instrument: the lead's actual resume job ran under the other origin")
			x.f.waitForCalls(child, 2, "barely resumed helper ran its count command")
			joinGoalFixtureRuns(t, x.f.al)

			result := x.f.provider.resultForCall(child, call)
			require.Contains(t, result, "RULE3_CHILD_RAN", "instrument: the barely resumed helper command really ran")
			wantCount, wantNotice := rule3Expect(t, row.launchOrigin)
			assert.Equal(t, wantCount, rule3ReadCount(t, path), "a resume without text leaves the helper's launch origin copy unchanged")
			rule3AssertNotice(t, result, wantNotice, "a resume without text leaves the launch origin notice unchanged")
			assert.Equal(t, row.launchOrigin, x.record(t, child).Provenance, "a resume without text leaves the helper's stored origin copy unchanged")
		})
	}
}
