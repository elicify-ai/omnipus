//go:build goolm && stdjson

package gateway

// RED for UAT-2 finding F1 (tester REPORT-2.md F1, validator REPORT-2.md
// STEP 2 CONFIRMED; PM+CA decision 2026-12-05-night-2051-sort-fix-before-landing.md).
//
// Oracle (spec, never the implementation):
// - Q1 ruling (skills-tools-redesign-spec.md line 3447): "cancel stays in the
//   action enum and is listed in a card's offered_actions whenever the card
//   shows Cancel (C-24, C-26 point 9)."
// - S-119: a tool card's frame carries offered_actions including cancel.
// - C-24 offered-actions rule: the server accepts only the offered answers;
//   an unoffered action → 409 "This choice is not available for this
//   request.", nothing stored.
// - C-26 "Unchanged": Cancel where a card has it today. The shipped UI shows
//   Cancel on skill permission and skill trust cards (tester screenshots
//   ST04-08, ST10-03), so those cards' offered_actions must include cancel —
//   and POST cancel must end the wait: 2xx, the pending approval gone on
//   re-read, the waiting call released not-loaded — exactly as on a bash
//   card (control screenshots CANCEL-01/02: bash card cancel → 200).
//
// Defect on d01796612: skillCardOffers never offers cancel, so POST cancel
// on a skill card answers 409 and the agent keeps waiting.
//
// Harness: the pack's native skill harness (only the model is scripted; the
// Skill resolution, registry, approver and handler are real), the same one
// skill_approval_actions_red_test.go uses. GREEN and mutation/proof-of-
// failability beyond the red run defer to CHECK.
import (
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkillCardCancelOfferedAndEndsWait(t *testing.T) {
	t.Run("skill permission card offers Cancel and POST cancel ends the wait", func(t *testing.T) {
		// Trust Allow, permission Ask: the C-12 row 2 permission card, the
		// card the tester drove on Deep Research (ST-04).
		h := newNativeSkillHarness(t, "allow", "ask")
		run := h.begin(t)
		entry := h.pending(t, run)
		require.Equal(t, "Skill", entry.ToolName)

		actions, durations := offeredActions(entry)
		require.Contains(t, actions, string(gen.ToolApprovalActionRequestActionCancel),
			"spec line 3447 + S-119: the card shows Cancel (tester ST-04), so offered_actions must list cancel; got %v", actions)
		require.Equal(t, []string{"1h", "3h", "1d"}, durations,
			"the permission card still offers its time choices")

		w := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"cancel"}`)
		require.Equal(t, http.StatusOK, w.Code,
			"POST cancel must end the wait like on any other card (bash control CANCEL-01/02: 200); got %d %s", w.Code, w.Body.String())
		assert.Empty(t, h.reg.pendingApprovals(), "the pending approval is gone on re-read (tester F1: the agent kept waiting)")
		assert.NotContains(t, w.Body.String(), notOfferedText)
		// Nothing may be stored: a re-read of the cancelled card answers 404
		// unknown id (the same rule the stale-card leg of S-109 drives), and
		// the skill's trust stays unapproved. h.finish(run, false) is the
		// allowance leg: the waiting call ended refused, so no allowance
		// released it either.
		w2 := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"cancel"}`)
		require.Equal(t, http.StatusNotFound, w2.Code,
			"a cancelled card is gone: the re-read answers 404 unknown id; got %d %s", w2.Code, w2.Body.String())
		assertFreshSkillTrust(t, h.api.homePath, "notes-helper", false)
		h.finish(t, run, false) // cancelled: the skill never loads
	})

	t.Run("skill trust card offers Cancel and POST cancel ends the wait", func(t *testing.T) {
		// Trust Ask, permission Allow: the C-12 row 3 trust card (ST-10,
		// PomoClaw "This skill is unverified" with Cancel).
		h := newNativeSkillHarness(t, "ask", "allow")
		run := h.begin(t)
		entry := h.pending(t, run)
		require.Equal(t, "Skill", entry.ToolName)

		actions, durations := offeredActions(entry)
		require.Contains(t, actions, string(gen.ToolApprovalActionRequestActionCancel),
			"spec line 3447: the trust card shows Cancel (tester ST-10), so offered_actions must list cancel; got %v", actions)
		require.Empty(t, durations, "a trust card offers no time choice")

		w := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"cancel"}`)
		require.Equal(t, http.StatusOK, w.Code,
			"POST cancel on the trust card must end the wait; got %d %s", w.Code, w.Body.String())
		assert.Empty(t, h.reg.pendingApprovals(), "the pending approval is gone on re-read")
		// Cancel stores nothing: the card is gone (404 on re-read) and no
		// trust approval is recorded (h.finish(run, false) again covers the
		// allowance leg — the call ended refused, not released).
		w2 := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"cancel"}`)
		require.Equal(t, http.StatusNotFound, w2.Code,
			"a cancelled trust card is gone: the re-read answers 404 unknown id; got %d %s", w2.Code, w2.Body.String())
		assertFreshSkillTrust(t, h.api.homePath, "notes-helper", false)
		h.finish(t, run, false)
	})

	t.Run("control: an ordinary tool card answers cancel", func(t *testing.T) {
		// The instrument control (tester CANCEL-01/02): a bash-class card's
		// Cancel works today — this proves the drive can observe a working
		// cancel end to end, so the two skill-card failures above are the
		// defect, not the harness.
		h := newNativeSkillHarness(t, "allow", "allow")
		inst, ok := h.api.agentLoop.GetRegistry().GetAgent("test-agent")
		require.True(t, ok)
		_, ok = inst.Tools.Get("delete_task")
		require.True(t, ok, "control uses the actual builtin")
		ceiling := make(map[string]config.ToolPolicy)
		for name, value := range h.api.agentLoop.GetConfig().Sandbox.ToolPolicies {
			ceiling[name] = config.ToolPolicy(value)
		}
		ceiling["delete_task"] = "ask"
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: ceiling})
		h.script.tool, h.script.args = "delete_task", map[string]any{"task_id": "not-deleted"}

		run := h.begin(t)
		entry := h.pending(t, run)
		require.Equal(t, "delete_task", entry.ToolName)

		w := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"cancel"}`)
		require.Equal(t, http.StatusOK, w.Code, "control: cancel on an ordinary card ends the wait; got %d %s", w.Code, w.Body.String())
		assert.Empty(t, h.reg.pendingApprovals())
		h.finish(t, run, false)
	})
}
