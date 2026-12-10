package gateway

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const baseCatalogCancelledExecutorEnv = "OMNIPUS_T14_CANCELLED_EXECUTOR_PROBE"

// CHECK g2: exercise the real executor's ctx.Err()/command-error call site,
// not a direct call to its pure receipt verifier. testing.T.Context is canceled
// before cleanup begins, so no sleeps, timing race or injected executor is needed.
func TestBaseCatalogExecutorCancelledContext(t *testing.T) {
	if os.Getenv(baseCatalogCancelledExecutorEnv) == "1" {
		t.Cleanup(func() {
			require.ErrorIs(t, t.Context().Err(), context.Canceled, "instrument: the executor receives an already-cancelled real test context")
			t.Log("T14 cancelled-context probe: context cancellation verified")
			baseCatalogRunIsolated(t)
			t.Fatal("the already-cancelled executor returned without rejecting the child")
		})
		return
	}

	// A failed subprocess is the expected negative outcome. The ordinary parent
	// always executes it and checks the precise rejection, never just exit != 0.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBaseCatalogExecutorCancelledContext$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), baseCatalogCancelledExecutorEnv+"=1")
	out, err := cmd.CombinedOutput()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("T14 cancelled-executor probe output:\n%s", out)
		}
	})
	require.NoError(t, ctx.Err(), "the probe parent must not time out or be cancelled")
	require.ErrorContains(t, err, "exit status 1", "the real executor must reject the already-cancelled child command")
	require.Contains(t, string(out), "T14 cancelled-context probe: context cancellation verified")
	require.Contains(t, string(out), "T14 isolated child output:", "the real executor call site was reached")
	require.Contains(t, string(out), "T14 child deadline/cancellation: context canceled", "ctx.Err() must reach the verifier through the real executor")
	require.NotContains(t, string(out), "T14 child command failed:", "a command error alone cannot cover the context-error wiring")
	require.Contains(t, string(out), "--- FAIL: TestBaseCatalogExecutorCancelledContext ", "the selected negative probe actually ran and failed")
}
