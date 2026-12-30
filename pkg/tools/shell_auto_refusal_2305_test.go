//go:build linux

package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const shellAutoChild2305 = "OMNIPUS_TEST_AUTO_SHELL_CHILD"
const shellAutoPersonContent2305 = "person's original content\n"

// Only the isolated subprocess runs the shell cases. It has no inherited
// credentials or shell startup settings. The locked leg uses the same real
// Linux sandbox startup as the other shell confinement tests.
func shellAutoRunModes2305(t *testing.T, modes []string, run func(*testing.T, bool)) {
	t.Helper()
	if mode := os.Getenv(shellAutoChild2305); mode != "" {
		require.Contains(t, modes, mode)
		locked := mode != "unlocked"
		require.Equal(t, locked, sandbox.CurrentLinuxBackend() != nil, "kernel backend in shell test child")
		t.Run(mode, func(t *testing.T) { run(t, locked) })
		return
	}
	for _, mode := range modes {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.count=1", "-test.run", "^"+t.Name()+"$")
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + t.TempDir(), "LANG=C", shellAutoChild2305 + "=" + mode}
		switch mode {
		case "locked":
			cmd.Env = append(cmd.Env, linkRuleSandboxedToolEnv+"=1")
		case "locked-with-proxy":
			cmd.Env = append(cmd.Env, "NET5_SANDBOXED_TOOL=1")
		}
		out, err := cmd.CombinedOutput()
		t.Logf("%s child output:\n%s", mode, out)
		require.Contains(t, string(out), "=== RUN   "+t.Name()+"/"+mode, "%s leg did not start: %v", mode, err)
		require.NotContains(t, string(out), "--- SKIP:")
		if err != nil {
			t.Errorf("%s child did not pass: %v", mode, err)
			continue
		}
		require.Contains(t, string(out), "--- PASS: "+t.Name()+"/"+mode+" ", "%s leg did not execute", mode)
	}
}

func shellAutoWorld2305(t *testing.T, locked bool) *cdelWorld {
	t.Helper()
	w := cdelNewWorld(t, locked, cdelOptions{mountName: cdelNamePlain})
	w.requester.recordGrant = false
	return w
}

func shellAutoWrite2305(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

func shellAutoContent2305(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)
	require.Equal(t, want, string(data), "content of %s", path)
}

// Cards and spawn are checked independently: a child exit is not an at-once refusal.
func shellAutoCall2305(t *testing.T, w *cdelWorld, command string, cards int, extra map[string]any) *ToolResult {
	t.Helper()
	before := w.requester.callCount()
	result := cdelRun(t, w, command, extra)
	require.Equal(t, cards, w.requester.callCount()-before, "card count for %q: %s", command, result.ForLLM)
	if cards != 0 {
		require.Equal(t, command, w.requester.lastArg["command"], "the card must belong to this call")
	}
	return result
}

func shellAutoRan2305(t *testing.T, result *ToolResult) {
	t.Helper()
	require.False(t, result.IsError, "command must run successfully: %s", result.ForLLM)
	require.NotNil(t, result.ExitCode, "the process did not start")
	require.Equal(t, 0, *result.ExitCode, "child exit code: %s", result.ForLLM)
}

func shellAutoStopped2305(t *testing.T, result *ToolResult, text string) {
	t.Helper()
	require.True(t, result.IsError, "command should have stopped before starting: %s", result.ForLLM)
	require.Nil(t, result.ExitCode, "the child started before the refusal: %s", result.ForLLM)
	require.Contains(t, result.ForLLM, text)
}

func shellAutoDeleteRefused2305(t *testing.T, w *cdelWorld, cmd string, locked bool) {
	t.Helper()
	res := shellAutoCall2305(t, w, cmd, 0, nil)
	shellAutoStopped2305(t, res, "Nothing was run.")
	require.True(t, strings.HasPrefix(res.ForLLM, "Connect the folder to the workspace"), "first tell the person how to connect the folder: %q", res.ForLLM)
	if locked {
		require.NotContains(t, res.ForLLM, "delete it with rm")
	} else {
		require.Contains(t, res.ForLLM, "rm and its full path")
		require.Contains(t, res.ForLLM, "rm -r for a folder")
	}
}

func shellAutoTimedGrant2305(t *testing.T, w *cdelWorld, path string) func() {
	t.Helper()
	wall := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var elapsed time.Duration
	security.SetApprovalGrantStoreClock(w.tool.approvalGrants, func() time.Time { return wall.Add(elapsed) }, func() time.Duration { return elapsed })
	grant := fspolicy.PathGrant{Path: path, Access: fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite}
	expires, recorded := w.tool.approvalGrants.RecordPathGrantFor(ToolAgentID(w.ctx), grant, time.Minute)
	require.True(t, recorded, "allowance must actually be recorded")
	require.Equal(t, wall.Add(time.Minute), expires)
	require.Equal(t, []fspolicy.PathGrant{grant}, w.tool.approvalGrants.PathGrantsFor(ToolTranscriptSessionID(w.ctx), ToolAgentID(w.ctx)))
	return func() {
		elapsed = time.Minute + time.Nanosecond
		require.Empty(t, w.tool.approvalGrants.PathGrantsFor(ToolTranscriptSessionID(w.ctx), ToolAgentID(w.ctx)), "allowance must have expired")
	}
}

func shellAutoShmFile2305(t *testing.T) string {
	t.Helper()
	file, err := os.CreateTemp("/dev/shm", "omnipus-auto-shell-*")
	require.NoError(t, err, "the Linux runner must provide writable /dev/shm for this test")
	path := file.Name()
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Errorf("clean up owned file %s: %v", path, err)
		}
	})
	_, err = file.WriteString(shellAutoPersonContent2305)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	return path
}

func TestShellAuto_KnownRefusalShowsNoCard(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked", "locked"}, func(t *testing.T, locked bool) {
		t.Run("outside delete programs", func(t *testing.T) { shellAutoOutsidePrograms2305(t, locked) })
		t.Run("missing target", func(t *testing.T) { shellAutoMissingDelete2305(t, locked) })
		t.Run("missing folder rules", func(t *testing.T) { shellAutoUnreadableRules2305(t, locked) })
		if !locked {
			t.Run("one audit entry per question answer and execution", shellAutoDeleteAudit2305)
		}
		if locked {
			t.Run("closed location and expiring allowance", shellAutoLockedDelete2305)
			t.Run("shared memory location", shellAutoShmDelete2305)
		}
	})
}

func shellAutoDeleteAudit2305(t *testing.T) {
	w := shellAutoWorld2305(t, false)
	dir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 1})
	require.NoError(t, err)
	w.tool.SetAuditLogger(logger)
	target := filepath.Join(t.TempDir(), "delete-me.txt")
	shellAutoWrite2305(t, target, shellAutoPersonContent2305)
	cmd := "rm " + cdelQuote(target)
	shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, 1, nil))
	cdelRequireAbsent(t, target)
	rows := readAuditRows(t, logger, dir)
	require.Len(t, rows, 3, "the log must record one question, one answer, and one real execution")
	require.Equal(t, []string{audit.EventShellPreflightEscalation, audit.EventShellApprovalDecision, audit.EventExec}, []string{rows[0].Event, rows[1].Event, rows[2].Event})
	for _, row := range rows {
		require.Equal(t, cmd, row.Command)
		require.Equal(t, "bash", row.Tool)
		require.Equal(t, ToolAgentID(w.ctx), row.AgentID)
		require.Equal(t, ToolTranscriptSessionID(w.ctx), row.SessionID)
	}
	require.Equal(t, audit.DecisionAllow, rows[1].Decision)
	require.Equal(t, audit.DecisionAllow, rows[2].Decision)
}

func shellAutoOutsidePrograms2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	outside := t.TempDir()
	file := filepath.Join(outside, "keep.tmp")
	second := filepath.Join(outside, "also.tmp")
	empty := filepath.Join(outside, "empty")
	shellAutoWrite2305(t, file, shellAutoPersonContent2305)
	shellAutoWrite2305(t, second, shellAutoPersonContent2305)
	require.NoError(t, os.Mkdir(empty, 0o700))
	noMatch := t.TempDir()
	t.Setenv("HOME", outside)
	parentFile := filepath.Join(filepath.Dir(w.work), "keep.tmp")
	shellAutoWrite2305(t, parentFile, shellAutoPersonContent2305)
	for _, cmd := range []string{
		"find " + cdelQuote(outside) + " -delete", "rmdir " + cdelQuote(empty),
		"unlink " + cdelQuote(file), "shred " + cdelQuote(file), "rm -f " + cdelQuote(outside) + "/*.tmp",
		"rm -f " + cdelQuote(noMatch) + "/*.tmp", "rm ~/keep.tmp", "rm ../keep.tmp",
	} {
		t.Run(cmd, func(t *testing.T) {
			result := shellAutoCall2305(t, w, cmd, 0, nil)
			if cmd == "rm ../keep.tmp" {
				shellAutoStopped2305(t, result, "path traversal detected")
			} else {
				shellAutoStopped2305(t, result, "outside")
			}
			if !strings.Contains(cmd, "~/") && !strings.Contains(cmd, "../") {
				require.True(t, strings.HasPrefix(result.ForLLM, "Connect the folder to the workspace"), "%s", result.ForLLM)
				require.Equal(t, !locked, strings.Contains(result.ForLLM, "rm and its full path"), "only the unlocked refusal offers rm")
			}
			shellAutoContent2305(t, file, shellAutoPersonContent2305)
			shellAutoContent2305(t, second, shellAutoPersonContent2305)
			shellAutoContent2305(t, parentFile, shellAutoPersonContent2305)
			cdelRequireEntriesEmpty(t, empty)
			cdelRequireEntriesEmpty(t, noMatch)
		})
	}
	if !locked {
		shellAutoRan2305(t, shellAutoCall2305(t, w, "rm "+cdelQuote(file), 1, nil))
		cdelRequireAbsent(t, file)
	}
	_, _, err := workspace.CreateMount(w.home, w.wsID, "after-refusal", outside)
	require.NoError(t, err)
	for _, cmd := range []string{"rmdir " + cdelQuote(empty), "shred " + cdelQuote(second), "unlink " + cdelQuote(second)} {
		shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, 0, nil))
		if strings.HasPrefix(cmd, "shred ") {
			data, err := os.ReadFile(second)
			require.NoError(t, err, "shred without removal leaves the file in place")
			require.NotEqual(t, shellAutoPersonContent2305, string(data), "shred should overwrite the content")
		}
	}
	cdelRequireAbsent(t, empty)
	cdelRequireAbsent(t, second)
	shellAutoRan2305(t, shellAutoCall2305(t, w, "find "+cdelQuote(outside)+" -type f -delete", 0, nil))
	cdelRequireAbsent(t, file)
	cdelRequireEntriesEmpty(t, outside)
}

func shellAutoMissingDelete2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	target := filepath.Join(t.TempDir(), "absent")
	cmd := "rm -f " + cdelQuote(target) + "; printf ran > marker"
	if !locked {
		w.requester.approve = false
		shellAutoStopped2305(t, shellAutoCall2305(t, w, cmd, 1, nil), "was not approved")
		cdelRequireAbsent(t, filepath.Join(w.work, "marker"))
		w.requester.approve = true
	}
	cards := 0
	if !locked {
		cards = 1
	}
	shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, cards, nil))
	shellAutoContent2305(t, filepath.Join(w.work, "marker"), "ran")
	cdelRequireAbsent(t, target)
}

func shellAutoLockedDelete2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	outside := t.TempDir()
	file := filepath.Join(outside, "one.txt")
	first := filepath.Join(outside, "first")
	second := filepath.Join(outside, "second")
	firstContent, secondContent := filepath.Join(first, "note.txt"), filepath.Join(second, "note.txt")
	for _, p := range []string{file, firstContent, secondContent} {
		shellAutoWrite2305(t, p, shellAutoPersonContent2305)
	}
	for _, cmd := range []string{
		"rm " + cdelQuote(file), "rm -rf build " + cdelQuote(first),
		"rm -f " + cdelQuote(file) + " " + cdelQuote(filepath.Join(outside, "missing")),
	} {
		shellAutoDeleteRefused2305(t, w, cmd, true)
		shellAutoContent2305(t, file, shellAutoPersonContent2305)
		shellAutoContent2305(t, firstContent, shellAutoPersonContent2305)
	}
	expire := shellAutoTimedGrant2305(t, w, first)
	cmd := "rm -rf " + cdelQuote(first)
	res := shellAutoCall2305(t, w, cmd, 0, nil)
	require.NotNil(t, res.ExitCode, "allowance must permit the child to run: %s", res.ForLLM)
	require.NotZero(t, *res.ExitCode, "lock does not allow removing the granted folder itself")
	cdelRequireEntriesEmpty(t, first)
	shellAutoDeleteRefused2305(t, w, "rm -rf "+cdelQuote(second), true)
	shellAutoContent2305(t, secondContent, shellAutoPersonContent2305)
	shellAutoWrite2305(t, firstContent, shellAutoPersonContent2305)
	expire()
	shellAutoDeleteRefused2305(t, w, cmd, true)
	shellAutoContent2305(t, firstContent, shellAutoPersonContent2305)
}

func shellAutoShmDelete2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	yes, no := shellAutoShmFile2305(t), shellAutoShmFile2305(t)
	shellAutoRan2305(t, shellAutoCall2305(t, w, "rm "+cdelQuote(yes), 1, nil))
	cdelRequireAbsent(t, yes)
	w.requester.approve = false
	shellAutoStopped2305(t, shellAutoCall2305(t, w, "rm "+cdelQuote(no), 1, nil), "was not approved")
	shellAutoContent2305(t, no, shellAutoPersonContent2305)
	w.requester.approve = true
	shellAutoRan2305(t, shellAutoCall2305(t, w, "rm -f "+cdelQuote(no)+" "+cdelQuote(yes), 1, nil))
	cdelRequireAbsent(t, no)
	cdelRequireAbsent(t, yes)
}

func shellAutoUnreadableRules2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	file := filepath.Join(w.work, "note.txt")
	shellAutoWrite2305(t, file, shellAutoPersonContent2305)
	badHome := filepath.Join(t.TempDir(), "self-link")
	require.NoError(t, os.Symlink(badHome, badHome))
	t.Setenv(config.EnvHome, badHome)
	_, err := ResolveTurnFSPolicy(w.ctx, w.work, true)
	require.ErrorContains(t, err, "resolve omnipus home", "the fixture must break real folder-policy resolution")
	if locked {
		shellAutoStopped2305(t, shellAutoCall2305(t, w, "echo hi", 0, nil), "resolve omnipus home")
		return
	}
	t.Run("absolute write stays refused", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "new.txt")
		shellAutoStopped2305(t, shellAutoCall2305(t, w, "echo hi > "+cdelQuote(outside), 0, nil), "resolve omnipus home")
		cdelRequireAbsent(t, outside)
	})
	for _, yes := range []bool{false, true} {
		t.Run(fmt.Sprintf("relative delete approved=%t", yes), func(t *testing.T) {
			shellAutoWrite2305(t, file, shellAutoPersonContent2305)
			w.requester.approve = yes
			if !yes {
				t.Cleanup(func() { shellAutoContent2305(t, file, shellAutoPersonContent2305) })
			}
			res := shellAutoCall2305(t, w, "rm note.txt", 1, nil)
			note, ok := w.requester.lastArg["note"].(string)
			require.True(t, ok, "delete card must have a note")
			require.True(t, strings.HasPrefix(note, "Omnipus can't read its folder rules right now."), "%s", note)
			if yes {
				shellAutoRan2305(t, res)
				cdelRequireAbsent(t, file)
			} else {
				shellAutoStopped2305(t, res, "was not approved")
			}
		})
	}
	t.Run("plain read still runs", func(t *testing.T) {
		shellAutoWrite2305(t, file, shellAutoPersonContent2305)
		res := shellAutoCall2305(t, w, "cat note.txt", 0, nil)
		shellAutoRan2305(t, res)
		require.Equal(t, strings.TrimSpace(shellAutoPersonContent2305), strings.TrimSpace(res.ForLLM))
	})
}
