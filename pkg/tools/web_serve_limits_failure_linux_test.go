//go:build linux

package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_PostLaunchLimitsFailureEndsGroupAndCollectsLeader(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	p := prepareRepairPreview(t, reg, work, home, "self", "limits-refused", "tree-serve", "spawn", previewStartupBody)
	gate, ok := any(p.tool).(interface{ SetPreviewPostStartLimitsHookForTest(fn func() error) })
	if !ok {
		t.Fatal("BLOCKED: preview post-launch limits failure gate not implemented — required by repair order row 10")
	}
	const reason = "the fixture process limit was refused"
	atLimits, reject := make(chan struct{}), make(chan struct{})
	rejectLimits := sync.OnceFunc(func() { close(reject) })
	defer rejectLimits()
	gate.SetPreviewPostStartLimitsHookForTest(func() error {
		close(atLimits)
		<-reject
		return errors.New(reason)
	})
	p.launch()
	awaitPreviewEvent(t, atLimits, previewprocess.SetupLimit, "the real launch must reach the limits call")
	parent := p.fixture.Ready("parent")
	t.Cleanup(func() {
		// If this assertion caught an unreaped leader, collect it after the
		// product's result was examined, by the fixture's exact handle.
		if !parent.Exited() {
			if err := parent.Signal(unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
				t.Errorf("clean up fixture leader: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), previewprocess.SetupLimit)
			defer cancel()
			if err := previewprocess.Until(ctx, parent.Exited); err != nil {
				t.Errorf("fixture leader did not end: %v", err)
			}
		}
		if err := parent.CollectExited(); err != nil {
			t.Errorf("collect fixture leader: %v", err)
		}
	})
	p.fixture.Release("spawn")
	child := p.fixture.Ready("child")
	pgid, err := unix.Getpgid(child.PID)
	require.NoError(t, err)
	require.Equal(t, parent.PID, pgid, "control: the listener belongs to the started group")
	previewprocess.RequireListening(t, p.port, previewStartupBody)
	rejectLimits()

	result := p.await(t, 3*previewprocess.SetupLimit+time.Second)
	require.True(t, result.IsError)
	require.Contains(t, result.ForLLM, reason, "the tool must report the limits failure")
	require.NotContains(t, result.ForLLM, "/preview/")
	require.True(t, parent.Exited(), "leader must have ended before the failure reply")
	_, statErr := os.Stat(fmt.Sprintf("/proc/%d", parent.PID))
	require.ErrorIs(t, statErr, os.ErrNotExist, "leader must have been collected before the failure reply")
	require.True(t, child.Exited(), "the listener child must also have ended before the failure reply")
	require.NoError(t, previewprocess.BindError(p.port))
}
