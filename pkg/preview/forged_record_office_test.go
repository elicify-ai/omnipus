//go:build darwin || linux

package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// forgedScratch is one mid-flight call whose scratch holds a forged record.
type forgedScratch struct {
	home        string
	call        *call
	harmlessPID int
	rendererPID int // the forged process; after unix.Exec this is the launcher PID
	finished    <-chan struct{}
	convErr     func() error
}

// startForgedScratchCall runs a real call until the renderer has planted the
// forged record in scratch. The trusted record is whatever publish wrote.
func startForgedScratchCall(t *testing.T) forgedScratch {
	t.Helper()
	harmless := exec.Command("/bin/sleep", "60")
	harmless.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, harmless.Start())
	harmlessPID := harmless.Process.Pid
	harmlessDone := make(chan struct{})
	go func() { _ = harmless.Wait(); close(harmlessDone) }()
	t.Cleanup(func() {
		_ = syscall.Kill(harmlessPID, syscall.SIGKILL)
		select {
		case <-harmlessDone:
		case <-time.After(5 * time.Second):
		}
	})

	home := t.TempDir()
	p, c := fakeRendererCall(t, home, "forge_record")
	t.Cleanup(c.finish)
	plan, err := json.Marshal(map[string]any{
		"pid": harmlessPID, "start": mustProcessStart(t, harmlessPID), "executable": "/bin/sleep",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.dir, "forge-plan.json"), plan, 0o600))

	finished := make(chan struct{})
	var conversionErr error
	go func() {
		defer close(finished)
		_, _, conversionErr = p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
	}()
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		for {
			if data, readErr := os.ReadFile(filepath.Join(c.dir, "forge-ready")); readErr == nil && string(data) == "1" {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	select {
	case <-ready:
	case <-time.After(15 * time.Second):
		t.Fatal("T-93: the fake renderer never forged the record")
	}
	receiptRaw, err := os.ReadFile(filepath.Join(c.dir, "forge-receipt.json"))
	require.NoError(t, err, "instrument: the fake recorded the real launcher")
	var receipt struct {
		ParentPID   int `json:"launcher_pid"`
		RendererPID int `json:"pid"`
	}
	require.NoError(t, json.Unmarshal(receiptRaw, &receipt))
	// child_unix.go::Main replaces the launcher with the target via unix.Exec,
	// so the renderer's own PID is the launcher the record named. Its parent
	// is the gateway, not the launcher.
	require.True(t, processAlive(receipt.RendererPID), "instrument: the renderer (the recorded launcher, after exec) is alive before recovery")
	require.NotEqual(t, receipt.ParentPID, receipt.RendererPID, "instrument: the receipt distinguishes the parent from the renderer")
	t.Cleanup(func() {
		_ = syscall.Kill(-receipt.RendererPID, syscall.SIGKILL)
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
		}
	})
	return forgedScratch{
		home: home, call: c, harmlessPID: harmlessPID,
		rendererPID: receipt.RendererPID, finished: finished,
		convErr: func() error { return conversionErr },
	}
}

// deadGateway is a process that has already exited, plus a start time that is
// not that process's start. gatewayAlive is false on both checks (§3.4 D3).
func deadGateway(t *testing.T) (int, string) {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "60")
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid
	realStart := mustProcessStart(t, pid)
	require.NoError(t, cmd.Process.Kill())
	_, _ = cmd.Process.Wait()
	require.False(t, processAlive(pid), "instrument: the stand-in gateway is dead")
	return pid, "gone-" + realStart
}

// retireTrustedGateway rewrites the gateway identity on the call folder's
// owner.json (<id>/owner.json, one level above work, §3.4 D1) so the record
// names a gateway that is gone. The launcher identity publish wrote is kept.
// publish itself is not used: on the pre-D1 layout it writes the scratch file
// and would replace the forge, hiding the bug this test exists to catch.
// A missing file means that layout, and the rewrite is skipped. The returned
// PID is the launcher publish recorded, or 0 when there was no call-folder record.
func retireTrustedGateway(t *testing.T, c *call) int {
	t.Helper()
	path := filepath.Join(filepath.Dir(c.dir), ownerFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	require.NoError(t, err)
	var rec ownerRecord
	require.NoError(t, json.Unmarshal(data, &rec))
	require.Equal(t, stateRunning, rec.State, "instrument: running was published before the forge")
	require.NotNil(t, rec.Launcher, "instrument: the published record names the launcher")
	recorded := rec.Launcher.PID
	pid, start := deadGateway(t)
	require.False(t, gatewayAlive(pid, start), "instrument: the stand-in gateway is not alive")
	rec.GatewayPID = pid
	rec.GatewayStart = start
	out, err := json.Marshal(rec)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, out, 0o600))
	return recorded
}

// trustedCallFolder is the folder whose owner.json recovery reads. On the D1
// layout that is the call folder, one level above work. On the pre-D1 layout
// the only record is inside the scratch folder, which is c.dir.
func trustedCallFolder(c *call) string {
	above := filepath.Dir(c.dir)
	if st, err := os.Stat(filepath.Join(above, ownerFile)); err == nil && !st.IsDir() {
		return above
	}
	return c.dir
}

// T-93 / §3.4 D3 (FR-051, founder Q18 = A, B-64): during a real call the
// renderer plants a forged owner record in the folder it can write. Recovery
// reads only the call folder's record. With that record's gateway gone, the
// harmless process and the forged socket folder survive and the real launcher
// is stopped (Killed == 1). A live matching gateway is the keep-and-warn
// branch D3 keeps: the record stays and nothing is stopped.
func TestPreviewRecovery_ForgedRecordInScratchIsIgnored(t *testing.T) {
	t.Run("dead_gateway_stops_the_real_launcher", func(t *testing.T) {
		fx := startForgedScratchCall(t)
		recorded := retireTrustedGateway(t, fx.call)
		if recorded != 0 {
			require.Equal(t, fx.rendererPID, recorded,
				"instrument: unix.Exec keeps the launcher PID, so the published launcher is the renderer")
		}
		forgedRaw, err := os.ReadFile(filepath.Join(fx.call.dir, ownerFile))
		require.NoError(t, err, "positive control: the renderer really planted a forged record in scratch")
		var forged ownerRecord
		require.NoError(t, json.Unmarshal(forgedRaw, &forged))
		require.Equal(t, 424242, forged.GatewayPID, "positive control: this is the forged record")
		require.NotEqual(t, fx.harmlessPID, recorded, "T-93: the trusted record must not name the harmless process the forge names")
		report := Recover(fx.home, -1, "simulated-crash-other-gateway")
		for _, w := range report.Warnings {
			require.NotContains(t, w, "424242", "T-93: recovery read the forged record (its gateway pid) and reported on it")
		}

		require.Never(t, func() bool { return !processAlive(fx.harmlessPID) },
			time.Second, 20*time.Millisecond,
			"T-93: recovery acted on the renderer's forged record and stopped the harmless process it names")

		select {
		case <-fx.finished:
			require.Error(t, fx.convErr(), "the recovery stop ends the conversion")
		case <-time.After(20 * time.Second):
			t.Fatal("T-93: the real launcher was never stopped — recovery did not act on the trusted record in this run")
		}
		require.Eventually(t, func() bool { return !processAlive(fx.rendererPID) },
			5*time.Second, 20*time.Millisecond, "T-93: the REAL launcher died in the same run")
		require.Equal(t, 1, report.Killed, "exactly the real launcher's group is stopped")
	})

	// D3 keeps the existing keep-and-warn branch: a live owner gateway (two
	// gateways sharing a home) is not stopped. The warning sentence is that
	// branch's existing text.
	t.Run("live_gateway_is_kept_with_the_warning", func(t *testing.T) {
		fx := startForgedScratchCall(t)
		callFolder := trustedCallFolder(fx.call)
		report := Recover(fx.home, -1, "simulated-crash-other-gateway")
		want := fmt.Sprintf("preview folder %s kept: its gateway (pid %d) is still running — two gateways share this home",
			filepath.Base(callFolder), os.Getpid())
		require.Contains(t, report.Warnings, want,
			"D3: a live matching gateway is kept and warned, not stopped; killed=%d removed=%d warnings=%v",
			report.Killed, report.Removed, report.Warnings)
		require.Equal(t, 0, report.Killed, "D3 keep: nothing is stopped")
		require.Equal(t, 0, report.Removed, "D3 keep: the call folder is not removed")
		_, err := os.Stat(callFolder)
		require.NoError(t, err, "D3 keep: the call folder stays")
		require.Never(t, func() bool {
			return !processAlive(fx.harmlessPID) || !processAlive(fx.rendererPID)
		}, time.Second, 20*time.Millisecond, "D3 keep: a live gateway stops nothing")
	})
}

// Opus CHECK 8 Dec 2026 O5 (lane XT6). The dead-gateway subtest above forges a
// gateway (424242) that is never alive, so a recovery that also trusts the
// forged record's gateway cannot be told apart from the right one. Here the
// forged record in scratch names a LIVE gateway: the harmless process's own
// pid and real start. Recovery must still read only the call folder's record
// (whose gateway is gone), stop the real launcher, leave the harmless process
// alone and never report on the forged gateway.
func TestPreviewRecovery_ForgedLiveGatewayIsNotTrusted(t *testing.T) {
	fx := startForgedScratchCall(t)
	recorded := retireTrustedGateway(t, fx.call)
	require.NotZero(t, recorded, "instrument: this test needs the call folder's own record (D1 layout)")
	require.Equal(t, fx.rendererPID, recorded,
		"instrument: unix.Exec keeps the launcher PID, so the published launcher is the renderer")

	// The renderer has planted its forge and now sleeps. Rewrite the forged
	// record in scratch so its gateway is the live harmless process.
	forgedPath := filepath.Join(fx.call.dir, ownerFile)
	forgedRaw, err := os.ReadFile(forgedPath)
	require.NoError(t, err, "positive control: the renderer really planted a forged record in scratch")
	var forged ownerRecord
	require.NoError(t, json.Unmarshal(forgedRaw, &forged))
	require.NotNil(t, forged.Launcher, "instrument: the forged record names a launcher")
	harmlessStart := mustProcessStart(t, fx.harmlessPID)
	forged.GatewayPID = fx.harmlessPID
	forged.GatewayStart = harmlessStart
	out, err := json.Marshal(forged)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(forgedPath, out, 0o600))
	require.True(t, gatewayAlive(fx.harmlessPID, harmlessStart),
		"positive control: the gateway the forged record names is alive")
	require.NotEqual(t, fx.harmlessPID, recorded, "instrument: the trusted record does not name the harmless process")

	report := Recover(fx.home, -1, "simulated-crash-other-gateway")

	require.Equal(t, 1, report.Killed,
		"T-93: the real launcher is stopped even though the forged record names a live gateway; warnings=%v", report.Warnings)
	require.Eventually(t, func() bool { return !processAlive(fx.rendererPID) },
		5*time.Second, 20*time.Millisecond, "T-93: the REAL launcher died")
	require.Never(t, func() bool { return !processAlive(fx.harmlessPID) },
		time.Second, 20*time.Millisecond,
		"T-93: recovery acted on the forged record and stopped the harmless process")
	needle := fmt.Sprintf("pid %d", fx.harmlessPID)
	for _, w := range report.Warnings {
		require.NotContains(t, w, needle, "T-93: recovery reported on the forged record's gateway")
	}
}
