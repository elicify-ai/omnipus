package gateway

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/email"
)

// CA row 1; §3/S-17, S-23: the same real Calendar fire, agent, policy
// and send_email arguments in both rows. Only the persisted task box varies.
func TestTaskBox_CalendarSameEmailAsksOnlyWhenChecked(t *testing.T) {
	const callID = "box-control-mail"
	const subject = "Same scheduled action"
	for _, checked := range []bool{true, false} {
		t.Run(fmt.Sprintf("checked=%t", checked), func(t *testing.T) {
			worker := l11263Script(taskMailCall2305(callID, subject), l11263Claim())
			h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: worker})
			id := h.createTask(t, "").Id
			patch := patchTask(t, h.api, id, fmt.Sprintf(`{%q:%t}`, askTaskField2305, checked))
			require.Equal(t, http.StatusOK, patch.Code, "persist task checkbox: %s", patch.Body.String())
			armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
			chat := h.awaitTaskRunSession(t, id)
			if checked {
				card := awaitTaskCard2305(t, h, worker, callID, "send_email")
				h.requireApprovalFrameTargets(t, card, chat, "checked Calendar task waits in its own run chat")
				requireRunAutoModifier2305(t, h, chat, false)
				require.Empty(t, mail.snapshot(), "checked task cannot send before Yes")
				answerTaskCard2305(t, h, card.ApprovalID, "allow_once", http.StatusOK)
				h.awaitTaskAnswered(t, id)
				h.requireOneApprovalEntryTotal(t)
			} else {
				h.awaitTask(t, id) // Also verifies no card was raised even transiently.
				requireRunAutoModifier2305(t, h, chat, true)
			}
			require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: subject, Body: "Spec mail fixture."}}, mail.snapshot(),
				"both paths must execute the identical email exactly once, not end silently")
		})
	}
}
