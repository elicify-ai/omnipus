//go:build linux

package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewNaturalExit_StopsChildBeforeCollectingLeader(t *testing.T) {
	t.Run("leader is still held during group stop", func(t *testing.T) { checkNaturalPreviewExit(t, false) })
	t.Run("no signal after collection", func(t *testing.T) { checkNaturalPreviewExit(t, true) })
}

func checkNaturalPreviewExit(t *testing.T, observeSignals bool) {
	t.Helper()
	previewprocess.AdoptOrphans(t)
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	var leaderPID, signals, lateSignals atomic.Int64
	if observeSignals {
		gate, ok := any(reg).(interface{ SetPreviewStopSignalHookForTest(fn func() error) })
		if !ok {
			t.Fatal("BLOCKED: preview stop signal observer not implemented — required by repair order row 1")
		}
		gate.SetPreviewStopSignalHookForTest(func() error {
			signals.Add(1)
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", leaderPID.Load())); err != nil {
				lateSignals.Add(1)
			}
			return nil
		})
	}
	p := prepareRepairPreview(t, reg, work, home, "self", "parent-ends", "tree-serve-parent-exits", "spawn", previewStartupBody)
	p.launch()
	parent := p.fixture.Ready("parent")
	leaderPID.Store(int64(parent.PID))
	p.fixture.Release("spawn")
	child := p.fixture.Ready("child")
	p.assertServed(t, 3*time.Second)
	p.fixture.Release("exit")

	require.Equal(t, child.PID, p.fixture.TERMPID(), "the listening child must receive the polite stop")
	require.False(t, child.Exited(), "fixture holds the polite stop so the leader's lifetime can be checked")
	statusPath := fmt.Sprintf("/proc/%d/status", parent.PID)
	status, err := os.ReadFile(statusPath)
	assert.NoError(t, err, "the OS must still hold the leader's identity while its child runs")
	if err == nil {
		assert.Contains(t, string(status), "\nState:\tZ ", "the held leader must have exited, not just stayed running")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool {
		_, statErr := os.Stat(statusPath)
		return child.Exited() && errors.Is(statErr, os.ErrNotExist)
	}), "the group must end and the leader must be collected")
	require.NoError(t, previewprocess.BindError(p.port), "the dead preview's listening port must be reusable")
	reg.Close()
	if observeSignals {
		assert.Positive(t, signals.Load(), "observer must see actual group-stop attempts")
		assert.Zero(t, lateSignals.Load(), "no stop signal may be attempted after collection")
	}
}
