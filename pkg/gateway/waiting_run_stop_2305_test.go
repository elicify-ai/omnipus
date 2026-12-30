package gateway

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A Stop settles the task's card and notification, and a late Yes cannot run its step.
func TestWaitingRun_Stop(t *testing.T) {
	for _, tc := range []struct {
		name              string
		forgetImmediately bool
		wantLateStatus    int
	}{
		{name: "retained-card", wantLateStatus: http.StatusGone},
		{name: "after-retention", forgetImmediately: true, wantLateStatus: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := l11263Script(l11263Write(), l11263Claim())
			f := newPlacementMainStopFixture(t, newPlacementStopHeldModel(), worker, nil)
			if tc.forgetImmediately {
				f.h.reg.mu.Lock()
				f.h.reg.terminalRetention = 0
				f.h.reg.mu.Unlock()
			}
			taskID, run := f.startTask(t)
			card := f.readWriteCard(t, worker, run, run)
			key := "approval:" + card.ApprovalId
			placementNotification(t, f.h, notifications.TypeApprovalRequested, key, run, placementWorkspace)
			f.attach(t, run)
			f.stop(t, run, "stop-waiting-run", nil, true)
			f.readResolution(t, card, "denied_cancel")
			f.afterStop(t)
			placementAnswer(t, f.h, card.ApprovalId, "allow_once", tc.wantLateStatus)
			require.Eventually(t, func() bool {
				rows, err := f.h.ws.notifStore.ListForUser("mia")
				if err != nil {
					return false
				}
				for _, n := range rows {
					if n.Type == notifications.TypeApprovalRequested && n.CoalesceKey == key {
						return n.ResolvedAtMs > 0
					}
				}
				return false
			}, placementMainStopWait, 10*time.Millisecond, "Stop must handle the notification for the same card")
			require.Eventually(t, func() bool {
				runs, err := f.h.api.taskStore.ListRuns(taskID)
				return err == nil && len(runs) == 1 && !runs[0].IsOpen() && runs[0].Status == task.StatusFailed && runs[0].SessionID == run
			}, placementMainStopWait, 10*time.Millisecond, "the stopped run must close without a second run")
			_, err := os.Stat(filepath.Join(f.h.workDir, l11263File))
			require.ErrorIs(t, err, fs.ErrNotExist, "the late Yes may not write the file")
		})
	}
}
