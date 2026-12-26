package tools

// task_create_foreign_refusal_red_test.go — RED test for hands-on row TL-02b,
// negative case (#2084 hands-on re-run on 15402c5d4;
// omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md).
//
// SEEN IN HANDS-ON (tester + validator reports, handson-rerun-15402c5d4/):
// asked for "a weekly task in TL-Second", the create_task refusal came back as
// "Tasks for agents in another workspace start only when their team picks them
// up there: create it without a trigger, or ask the assignee (or a person) to
// add the schedule after pickup. Nothing was created." — it names the reason,
// but it then proposes two workarounds, and the agent went on to repeat the
// error and open a workaround questionnaire. The row asks for "a short refusal
// that names the reason"; the brief for this test pins it as short and FINAL:
// it names the reason and does not invite a workaround.
//
// The refusal sentence itself is now settled by the CA ruling's 23:45Z
// addendum (2026-12-05-ca-2084-task-autopickup.md, option B — drop the
// who-may-schedule clause): "A task for another workspace can't have a
// schedule. Nothing was created." (backend constant
// foreignScheduledCreateRefusalText, a16da3385). The quote above stays as the
// historical round-1 observation, not the expected text; the exact-text pins
// live in t8_foreign_activation_test.go and the two TaskToolUI fixtures.
//
// ORACLES (never the implementation):
//  - Row TL-02b, negative: "Pass when: a short refusal that names the reason
//    (schedule plus other workspace) and no task is created."
//  - The brief: the tool's refusal "is short and final: it names the reason
//    and does not invite a workaround".
//  - Nothing created: the row's "no task is created" — the store is the
//    oracle, as in the parity tests.
//
// The "names the reason" half asserts CONCEPTS, not wording: the refusal must
// reference the schedule/trigger restriction AND the other-workspace
// restriction, because that is the reason the row names. The exact wording is
// the fix's choice (the row says to note it for the small-findings list).
//
// The "does not invite a workaround" half is operationalized as: the refusal
// text contains no alternative-action invitation. The marker list below is a
// judgment call, stated openly: each marker is a generic English cue that
// proposes a different course of action ("instead", "alternatively",
// "you can/could", "consider", "workaround", and the "ask the <someone> to
// <do it>" form). None is copied from the current refusal text; the property,
// not the markers, is the oracle.
//
// Unit under test: the real create_task against a real task.Store and real
// workspace records (the parity fixtures) — no mocks.
//
// RED on 15402c5d4: the refusal carries two workaround invitations ("create it
// without a trigger", "ask the assignee (or a person) to add the schedule
// after pickup"), so the no-invitation assertion fails. The reason-naming and
// nothing-created assertions pass at this head; they keep the test honest once
// the text is fixed.
//
// Mutations this suite must die under (deferred to CHECK): re-adding a
// workaround clause; dropping the workspace half of the reason; creating the
// task before refusing.
//
// NOTE for the fix round: pkg/tools/t8_foreign_activation_test.go pins the
// CURRENT refusal text verbatim ("18.2 foreign scheduled create"). Changing
// the text turns that equality assertion red — test-side reconciliation for
// the refusal-text change belongs to this feature's test owner.

import (
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// alternativeInvitationMarkers: generic English cues that a text is proposing
// a different course of action. Judgment call, stated: see header.
var alternativeInvitationMarkers = []string{
	"instead",
	"alternativ", // alternative / alternatively / alternatives
	"you can",
	"you could",
	"consider ",
	"or ask",
	"ask the",
	"workaround",
}

func containsAny(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func TestCreateTask_ForeignScheduledRefusal_NamesReasonWithoutWorkaround(t *testing.T) {
	// Two real workspaces, the caller a member of ws-a only (the parity
	// fixture pattern of t8_foreign_activation_test.go).
	home := t.TempDir()
	for _, w := range []workspace.Workspace{
		{ID: "ws-a", Name: "A", Status: "active", CoreTeam: []string{"agent-a"}},
		{ID: "ws-b", Name: "B", Status: "active", CoreTeam: []string{"agent-b"}},
	} {
		require.NoError(t, workspace.SaveRecord(home, w))
	}
	store, _ := parityStorePair(t)
	tool := parityCreateTool(store)
	tool.SetHome(home)

	// The row's request: "a weekly task in TL-Second" — a recurring (weekly)
	// trigger on a create for another workspace.
	args := map[string]any{
		"title":        "TL-02 weekly foreign",
		"prompt":       "receiver-local work",
		"agent_id":     "agent-b",
		"workspace_id": "ws-b",
		"criteria":     validCriteriaArg(),
		"dod":          validDoDArg(),
		"trigger": triggerArg("recurring", map[string]any{
			"rrule":      "FREQ=WEEKLY;BYDAY=MO",
			"dtstart_ms": time.Now().Add(7 * 24 * time.Hour).UnixMilli(),
			"tz":         "UTC",
		}),
	}

	res := tool.Execute(parityCtx("agent-a"), args)

	// It is a refusal (the row's premise), naming the reason: the schedule
	// plus the other workspace.
	require.True(t, res.IsError, "a scheduled create for another workspace is refused (row TL-02b negative): %s", res.ForLLM)
	assert.True(t,
		containsAny(res.ForLLM, []string{"trigger", "schedule", "recurr", "weekly"}),
		"the refusal must name the schedule half of the reason (row: \"schedule plus other workspace\"): %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "workspace",
		"the refusal must name the other-workspace half of the reason (row: \"schedule plus other workspace\"): %s", res.ForLLM)

	// Short and final: it invites no workaround (the brief; the hands-on
	// refusal proposed two, and the agent turned them into a questionnaire).
	assert.False(t,
		containsAny(res.ForLLM, alternativeInvitationMarkers),
		"the refusal must be final — it must not invite a workaround (the hands-on refusal proposed \"create it without a trigger\" and \"ask the assignee … to add the schedule after pickup\", and the agent opened a workaround questionnaire): %s",
		res.ForLLM)

	// And nothing is created (the row).
	assert.Nil(t, parityFindTaskByTitle(t, store, "TL-02 weekly foreign"),
		"a refused create stores nothing (row: \"no task is created\")")
}
