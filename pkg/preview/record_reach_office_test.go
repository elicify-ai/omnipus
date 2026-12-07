//go:build darwin || linux

package preview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// §3.4 D1/D5 (FR-051, FR-050, founder Q18/Q19): the owner record lives at the
// call folder, one level above the scratch folder the program can write, so
// the program cannot alter it and the gateway never writes into scratch by
// name after the first start. The fake renderer here runs through the REAL
// launcher and the REAL confinement hooks (hooksFor), like every process-edge
// test in this package; the only substitution is the renderer binary itself.

// T-92 / §3.4 D1, FR-051 (B-64): through the real launcher and real
// confinement hooks, the renderer tries to overwrite, delete, rename and
// hard-link the record and to create a file beside it. Every attempt must be
// denied, the control write inside scratch must succeed, and afterwards the
// record is byte-identical to what the gateway published. Confinement being
// off fails the test, it never skips.
func TestPreviewRecord_IsOutOfRendererReach(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	home := t.TempDir()
	p, c := fakeRendererCall(t, home, "record_attack")
	t.Cleanup(c.finish)
	resp, unconfined, runErr := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
	require.NoError(t, runErr, "instrument: after its attempts the fake answers like a renderer")
	require.NotNil(t, resp)

	require.Equal(t, "", unconfined,
		"T-92: the kernel sandbox must be active for this run; an unconfined renderer proves nothing (spec §3.4 D1)")

	log, err := os.ReadFile(filepath.Join(c.dir, "attempts-log.txt"))
	require.NoError(t, err, "instrument: the fake renderer really ran and marked every attempt")
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	var control bool
	denied := map[string]int{}
	for _, line := range lines {
		if line == "control write ok" {
			control = true
		}
		for _, name := range []string{"overwrite", "unlink", "rename", "link", "create_beside"} {
			if line == "attempt "+name+" denied" {
				denied[name]++
			}
			require.NotEqual(t, "attempt "+name+" ok", line,
				"T-92: the renderer must not be able to %s the owner record", name)
		}
	}
	require.True(t, control, "instrument: the fake's control write inside scratch succeeded, so it had write access and really tried")
	for _, name := range []string{"overwrite", "unlink", "rename", "link", "create_beside"} {
		require.Equal(t, 1, denied[name], "T-92: attempt %s ran exactly once and was denied", name)
	}

	// The record is byte-identical to the gateway's publication (idle state:
	// preparing, launcher cleared). Any tampering that survived would change
	// these bytes.
	data, err := os.ReadFile(filepath.Join(recordPathFor(t, c), ownerFile))
	require.NoError(t, err, "T-92: the trusted record still exists at the call folder")
	var record ownerRecord
	require.NoError(t, json.Unmarshal(data, &record))
	require.Equal(t, statePreparing, record.State)
	require.Nil(t, record.Launcher, "T-92: the record is the gateway's own publication")
	require.Equal(t, os.Getpid(), record.GatewayPID)
}

// recordPathFor is the §3.4 D1 call folder: one level above work (c.dir).
// There is no fallback into scratch. A record inside work is the program's
// file, and accepting it would let a correct layout fail to be required.
func recordPathFor(t *testing.T, c *call) string {
	t.Helper()
	return filepath.Dir(c.dir)
}

func readPreviewOwnerAt(t *testing.T, dir string) (ownerRecord, error) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ownerFile))
	if err != nil {
		return ownerRecord{}, err
	}
	var record ownerRecord
	err = json.Unmarshal(data, &record)
	return record, err
}

// T-98 / §3.4 D5, FR-050 (B-65): after the scratch folder is replaced by a
// link to an outside folder E, the gateway's record publication (idle) and
// the end-of-call cleanup must not touch E and must update the REAL record.
// The primary variant performs the replacement gateway-side, at a barrier;
// every OS runs it.
func TestPreviewPublish_ReplacedScratchNeverRedirectsGatewayWrites(t *testing.T) {
	outside := t.TempDir()
	E := filepath.Join(outside, "E")
	require.NoError(t, os.MkdirAll(E, 0o700))
	sentinel := filepath.Join(E, "owner.json")
	require.NoError(t, os.WriteFile(sentinel, []byte("E-SENTINEL: outside original\n"), 0o600))

	home := t.TempDir()
	p, c := fakeRendererCall(t, home, "valid")
	var finished bool
	t.Cleanup(func() {
		if !finished {
			c.finish()
		}
	})
	_, _, err := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
	require.NoError(t, err, "instrument: the control call renders")

	// The barrier: replace scratch with a link to E, then idle and finish run.
	realDir := c.dir + "-real"
	require.NoError(t, os.Rename(c.dir, realDir))
	require.NoError(t, os.Symlink(E, c.dir))
	before := scratchOutsideSnapshot(t, outside)
	require.NoError(t, c.idle(), "instrument: idle publishes after the barrier")
	// idle's publication keeps the REAL record at the call folder (§3.4 D1):
	// preparing, launcher cleared. A write through the replaced path would
	// land in E instead, and E's snapshot below is byte-identical.
	record, err := readPreviewOwnerAt(t, realRecordDir(t, c))
	require.NoError(t, err, "T-98: the REAL record (not one written through the link) is the one the gateway updates")
	require.Equal(t, statePreparing, record.State, "T-98 §3.4 D2: idle publishes preparing on the real record")
	require.Nil(t, record.Launcher, "T-98 §3.4 D2: idle clears the launcher on the real record")
	finished = true
	c.finish()
	require.Equal(t, before, scratchOutsideSnapshot(t, outside),
		"T-98: the replaced scratch folder must not redirect a gateway write: E keeps its sentinel and gains no .tmp-* file")
	// §3.4 D2's finish removes the record: the removal acted on the REAL
	// record at the call folder, not on the sentinel through the link.
	require.NoFileExists(t, filepath.Join(filepath.Dir(c.dir), ownerFile),
		"T-98 §3.4 D2: finish removes the real record")
	require.NoDirExists(t, c.dir, "end-of-call cleanup unlinks the replacement")
}

// realRecordDir is the §3.4 D1 call folder, one level above work. A copy
// inside the moved scratch is not the trusted record.
func realRecordDir(t *testing.T, c *call) string {
	t.Helper()
	callDir := filepath.Dir(c.dir)
	require.FileExists(t, filepath.Join(callDir, ownerFile),
		"T-98 §3.4 D1: the trusted record is the call folder, one level above work, not a file inside scratch")
	return callDir
}

// rootSwapBefore is the fake renderer's pre-action for the macOS T-98 variant:
// it leaves a start marker, moves its own scratch root into the one extra
// folder it was granted and puts a link to the planned target at the old path.
func rootSwapBefore() int {
	raw, err := os.ReadFile("rootswap-plan.json")
	if err != nil {
		return 70
	}
	var plan struct {
		Target string `json:"Target"`
		Move   string `json:"Move"`
	}
	if json.Unmarshal(raw, &plan) != nil {
		return 71
	}
	marker, err := os.OpenFile("rootswap-starts", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return 74
	}
	if _, err = marker.WriteString("x"); err != nil {
		_ = marker.Close()
		return 74
	}
	if marker.Close() != nil {
		return 74
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 76
	}
	if os.Rename(cwd, filepath.Join(plan.Move, "moved-root")) != nil {
		return 77
	}
	if os.Symlink(plan.Target, cwd) != nil {
		return 78
	}
	return 0
}

// T-98 macOS variant: a real confined child performs the replacement
// (class-verified on macOS: a confined child can replace its own scratch root
// with a link; it cannot write through the replacement). The child moves its
// scratch root into the extra folder it was granted and installs a link to E
// at the old path; the gateway answers on the protocol it already holds and
// then publishes by name. Compile-checked on other systems; it runs on macOS only.
func TestPreviewPublish_ConfinedChildReplacesScratch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only variant: no other platform has a confined child that can replace its root")
	}
	primeKernelSandbox(t)
	outside := t.TempDir()
	E := filepath.Join(outside, "E")
	require.NoError(t, os.MkdirAll(E, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(E, "owner.json"), []byte("E-SENTINEL\n"), 0o600))
	rootAbs := filepath.Join(E, "target-root")
	require.NoError(t, os.MkdirAll(rootAbs, 0o700))
	moveDir := t.TempDir()

	home := t.TempDir()
	p, c := fakeRendererCall(t, home, "rootswap_confined")
	p.confine.readWrite = append(p.confine.readWrite, moveDir)
	t.Cleanup(c.finish)
	plan, err := json.Marshal(map[string]string{"Target": rootAbs, "Move": moveDir})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.dir, "rootswap-plan.json"), plan, 0o600))

	_, unconfined, runErr := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
	require.Equal(t, "", unconfined, "T-98 macOS variant: the child runs confined")
	require.NoError(t, runErr, "instrument: the confined child answered, then the replacement stood (child result %v)", runErr)

	starts, err := os.ReadFile(filepath.Join(moveDir, "moved-root", "rootswap-starts"))
	require.NoError(t, err, "instrument: the confined child's marker survives inside the folder it moved to")
	require.Equal(t, "x", string(starts), "instrument: exactly one start did the replacement")

	want := map[string]string{
		"./":             "directory",
		"E/":             "directory",
		"E/owner.json":   "E-SENTINEL\n",
		"E/target-root/": "directory",
	}
	require.Equal(t, want, scratchOutsideSnapshot(t, outside),
		"T-98: the confined child's replacement must not write anything into E")
	_, lstatErr := os.Lstat(c.dir)
	require.NoError(t, lstatErr, "the replacement (a link) sits at the scratch path when the call ends")
	c.finish()
	require.Equal(t, want, scratchOutsideSnapshot(t, outside), "T-98: end-of-call cleanup unlinks the replacement, never traverses it")
}
