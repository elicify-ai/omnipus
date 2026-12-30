//go:build linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

// TestDevServerSecondStart_SameFolderOwnOutputUnderEnforcedLinuxProtection
// starts two development servers in the same folder under the real Linux
// kernel protection (Landlock and seccomp, applied the way the gateway boots:
// on an OS thread that is given back afterwards, so children rebuilt their
// rules at start). It pins the behaviour a person sees:
//   - each start reads back only its own output, and the program on the
//     other start cannot read outside the served folder;
//   - while one start holds the folder's log, nothing from another start
//     lands in it, and no new file name appears in the folder;
//   - the start that holds the folder's log gives it back at the end, so a
//     later start writes to the folder's log directly;
//   - after all starts end and close, no extra file and no claim is left.
//
// Specification source: docs/previews.md ("The error shows the output of
// this start only, also when two starts ran in the same folder") and the
// folder-log rule pinned by the other log tests in this package.
// The child process carries the real protection because Landlock and the
// seccomp filter affect the process; it is a fresh test binary, so nothing
// else in this package runs under them.
func TestDevServerSecondStart_SameFolderOwnOutputUnderEnforcedLinuxProtection(t *testing.T) {
	const childEnv = "OMNIPUS_2353_SECOND_START_CHILD"
	if os.Getenv(childEnv) == "1" {
		runSecondStartUnderEnforcedLinux(t)
		t.Logf("child checks done under Landlock ABI v%d", ProbeLandlockABI())
		return
	}
	if ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			ProbeLandlockABI())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("child failed to run: %v\n%s", err, out)
		}
		code = exitErr.ExitCode()
	}
	switch code {
	case 0:
		t.Logf("child passed under enforced Linux protection:\n%s", out)
	case 77:
		t.Fatalf("NOT RUN — the child reports the Linux protection is unavailable; the row is not judged:\n%s", out)
	default:
		t.Fatalf("child exited %d (0 expected):\n%s", code, out)
	}
}

func runSecondStartUnderEnforcedLinux(t *testing.T) {
	t.Helper()
	if ProbeLandlockABI() <= 0 {
		fmt.Fprintf(os.Stderr, "NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged\n", ProbeLandlockABI())
		os.Exit(77)
	}
	base := t.TempDir()
	work := filepath.Join(base, "work")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.Mkdir(work, 0o700))
	require.NoError(t, os.Mkdir(outside, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("outside the served folder"), 0o600))

	backend, name := SelectBackend()
	lb, ok := backend.(*LinuxBackend)
	if !ok {
		fmt.Fprintf(os.Stderr, "NOT RUN: backend %s is not the Linux kernel backend\n", name)
		os.Exit(77)
	}
	rw := AccessRead | AccessWrite
	rx := AccessRead | AccessExecute
	policy := SandboxPolicy{FilesystemRules: []PathRule{
		{Path: work, Access: rw},
		{Path: "/usr", Access: rx},
		{Path: "/bin", Access: rx},
		{Path: "/lib", Access: rx},
		{Path: "/lib64", Access: rx},
	}}
	seccompProg := BuildSeccompProgramWithMode(ModeEnforce)
	bootDone := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends after boot, like the gateway's
		bootErr := lb.ApplyWithMode(policy, ModeEnforce)
		if bootErr == nil {
			bootErr = seccompProg.Install()
		}
		bootDone <- bootErr
	}()
	if err := <-bootDone; err != nil {
		if errors.Is(err, ErrLandlockRulesetRejected) {
			fmt.Fprintf(os.Stderr, "NOT RUN: this kernel refused the Landlock ruleset: %v\n", err)
			os.Exit(77)
		}
		t.Fatalf("apply the enforced Linux protection: %v", err)
	}
	t.Logf("ran with Landlock ABI v%d and seccomp installed (backend %s)", ProbeLandlockABI(), name)

	const (
		firstWord  = "first-word"
		secondWord = "second-word"
		thirdWord  = "third-word"
		fourthWord = "fourth-word"
		fifthWord  = "fifth-word"
	)
	wantOutput := func(word string) string { return word + "\nCONFINED\n" }
	start := func(word string) (*DevServerChild, *BackgroundLog) {
		t.Helper()
		script := "printf '%s\\n' " + word + "; if cat " + filepath.Join(outside, "secret") + " 2>&-; then echo OPEN; else echo CONFINED; fi"
		child, childLog, err := StartDevServerChild([]string{"/bin/sh", "-c", script}, work, work, nil, 0, Limits{WorkspaceDir: work})
		require.NoError(t, err, "start the dev server for %s", word)
		t.Cleanup(func() {
			child.Collect()
			childLog.Close()
		})
		return child, childLog
	}
	finish := func(child *DevServerChild, what string) {
		t.Helper()
		select {
		case <-child.Ended():
		case <-time.After(previewprocess.SetupLimit):
			t.Fatalf("%s did not end within %s", what, previewprocess.SetupLimit)
		}
		child.Collect()
	}
	logPath := filepath.Join(work, backgroundLogName)
	folderLog := func() string {
		t.Helper()
		b, err := os.ReadFile(logPath)
		require.NoError(t, err)
		return string(b)
	}
	workEntries := func() []string {
		t.Helper()
		entries, err := os.ReadDir(work)
		require.NoError(t, err)
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		return names
	}
	tailOf := func(childLog *BackgroundLog, what string) string {
		t.Helper()
		out, ok := childLog.Tail(4096)
		require.True(t, ok, "%s output must be readable back", what)
		return string(out)
	}

	// First start: no other start holds the folder's log.
	first, firstLog := start(firstWord)
	finish(first, "first start")
	require.Equal(t, wantOutput(firstWord), tailOf(firstLog, "first start"), "first start reads back only its own output")
	require.Equal(t, wantOutput(firstWord), folderLog(), "the first start writes to the folder's log")
	require.Equal(t, []string{backgroundLogName}, workEntries(), "only the folder's log exists in the folder")

	// Second start in the same folder while the first still holds the log.
	second, secondLog := start(secondWord)
	finish(second, "second start")
	require.Equal(t, wantOutput(secondWord), tailOf(secondLog, "second start"), "second start reads back only its own output")
	require.Equal(t, wantOutput(firstWord), tailOf(firstLog, "first start"), "the second start's output stays out of the first start's read-back")
	require.Equal(t, wantOutput(firstWord), folderLog(), "nothing foreign lands in the folder's log while the first start holds it")
	require.Equal(t, []string{backgroundLogName}, workEntries(), "the second start adds no named file to the folder")

	// The second start ends first: its output waits while the claim stands.
	secondLog.Close()
	require.Equal(t, wantOutput(firstWord), folderLog(), "the second start's output still does not land in the claimed folder's log")

	// A third start while the first still holds the log.
	third, thirdLog := start(thirdWord)
	finish(third, "third start")
	require.Equal(t, wantOutput(thirdWord), tailOf(thirdLog, "third start"), "third start reads back only its own output")
	require.Equal(t, wantOutput(firstWord), folderLog(), "nothing foreign lands in the folder's log while the first start holds it")
	require.Equal(t, []string{backgroundLogName}, workEntries(), "the third start adds no named file to the folder")

	// The first start closes: the claim ends and the waiting output joins the log.
	firstLog.Close()
	require.Equal(t, wantOutput(firstWord)+wantOutput(secondWord), folderLog(), "ending the claim appends the waiting output after the holder's own output")

	// A fourth start now gets the folder's log directly, even while the third
	// start's own file is still open.
	fourth, fourthLog := start(fourthWord)
	finish(fourth, "fourth start")
	require.Equal(t, wantOutput(fourthWord), tailOf(fourthLog, "fourth start"), "fourth start reads back only its own output")
	require.Equal(t, wantOutput(firstWord)+wantOutput(secondWord)+wantOutput(fourthWord), folderLog(), "after the claim ends, a new start writes directly to the folder's log")
	require.Equal(t, []string{backgroundLogName}, workEntries(), "the fourth start adds no named file to the folder")

	// The third start closes while the fourth holds the claim: its output
	// waits for that claim, then joins the log.
	thirdLog.Close()
	require.Equal(t, wantOutput(firstWord)+wantOutput(secondWord)+wantOutput(fourthWord), folderLog(), "output closed while another start holds the claim waits")
	fourthLog.Close()
	require.Equal(t, wantOutput(firstWord)+wantOutput(secondWord)+wantOutput(fourthWord)+wantOutput(thirdWord), folderLog(), "ending the claim appends the waiting output at the end")

	// The claim is given back at the end: a later start writes directly to the
	// folder's log, and nothing is left over.
	require.Empty(t, childLogClaims.list, "every claim on the folder's log is given back")
	fifth, fifthLog := start(fifthWord)
	finish(fifth, "fifth start")
	require.Equal(t, wantOutput(fifthWord), tailOf(fifthLog, "fifth start"), "fifth start reads back only its own output")
	require.Equal(t,
		wantOutput(firstWord)+wantOutput(secondWord)+wantOutput(fourthWord)+wantOutput(thirdWord)+wantOutput(fifthWord),
		folderLog(), "after all closes a new start writes directly to the folder's log")
	fifthLog.Close()
	require.Equal(t, []string{backgroundLogName}, workEntries(), "no extra file is left in the folder")
	require.Empty(t, childLogClaims.list, "no claim is left behind")
}
