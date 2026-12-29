//go:build darwin

package tools

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const macFolderSandboxChild = "OMNIPUS_TEST_MAC_FOLDER_SANDBOX_CHILD"
const macFolderScratchHint = "unset TMPDIR; GOTMPDIR=<folder in the home folder> go test ..."

func runConnectedFolderSandbox(t *testing.T, protected bool, run func(*testing.T)) {
	t.Helper()
	if protected {
		runMacFolderSandbox(t, run)
		return
	}
	run(t)
}

func darwinSpellingSandboxLeg(t *testing.T, protected bool, run func(*testing.T)) {
	t.Helper()
	if !protected {
		run(t)
		return
	}
	runMacFolderSandbox(t, run)
	if os.Getenv(macFolderSandboxChild) != t.Name() {
		// The child checked the row; account for it in the parent aggregate.
		spellingMarkRowRan()
	}
}

// runMacFolderSandbox isolates the process-global Seatbelt registration from unlocked tests.
// Call at the boundary of a protected group or case.
func runMacFolderSandbox(t *testing.T, run func(*testing.T)) {
	t.Helper()
	if os.Getenv(macFolderSandboxChild) != t.Name() {
		parts := strings.Split(t.Name(), "/")
		for i, part := range parts {
			parts[i] = "^" + regexp.QuoteMeta(part) + "$"
		}
		args := []string{"-test.v", "-test.count=1", "-test.timeout=3m", "-test.run", strings.Join(parts, "/")}
		if skip := flag.Lookup("test.skip"); skip != nil && skip.Value.String() != "" {
			args = append(args, "-test.skip", skip.Value.String())
		}
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = append(os.Environ(), macFolderSandboxChild+"="+t.Name())
		out, err := cmd.CombinedOutput()
		t.Logf("macOS test process:\n%s", out)
		require.NoError(t, err, "the macOS test process must finish successfully")
		require.Contains(t, string(out), "sandbox witness: inside write succeeded; outside write denied")
		require.Regexp(t, `(?m)^[ \t]*--- PASS: `+regexp.QuoteMeta(t.Name())+`\s`, string(out), "the protected row itself must run")
		require.NotContains(t, string(out), "--- SKIP:", "a protected row must not be skipped")
		return
	}

	macFolderCheckScratch(t, os.Getenv("GOTMPDIR"))
	boot, base := t.TempDir(), t.TempDir()
	macFolderCheckScratch(t, boot)
	macFolderCheckScratch(t, base)
	if sandbox.CurrentSeatbeltBackend() != nil || !startOwnProgramsSandbox(t, boot) {
		t.Fatal("could not start a fresh macOS sandbox for the connected-folder tests")
	}
	macFolderProveSandbox(t, base)
	run(t)
}

func macFolderCheckScratch(t *testing.T, scratch string) {
	t.Helper()
	if !filepath.IsAbs(scratch) {
		t.Fatalf("macOS sandbox tests need a separate scratch folder: %s", macFolderScratchHint)
	}
	actual, err := filepath.EvalSymlinks(scratch)
	require.NoError(t, err, "resolve sandbox scratch folder; start with %s", macFolderScratchHint)
	home, err := os.UserHomeDir()
	require.NoError(t, err, "locate the home folder for sandbox scratch")
	home, err = filepath.EvalSymlinks(home)
	require.NoError(t, err, "resolve the home folder for sandbox scratch")
	if actual == home || !macFolderInside(home, actual) {
		t.Fatalf("macOS sandbox scratch %q is not a subfolder of the home folder; start with %s", actual, macFolderScratchHint)
	}
	for _, temporary := range []string{"/tmp", os.TempDir()} {
		resolved, err := filepath.EvalSymlinks(temporary)
		require.NoError(t, err, "resolve writable temp folder; start with %s", macFolderScratchHint)
		if macFolderInside(resolved, actual) {
			t.Fatalf("macOS sandbox scratch %q lies under writable temp folder %q; start with %s", actual, resolved, macFolderScratchHint)
		}
	}
}

func macFolderInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func macFolderProveSandbox(t *testing.T, base string) {
	t.Helper()
	w := newSpellingWorldAt(t, base, "plain", ShellModeAsk, true)
	require.NoError(t, os.WriteFile(filepath.Join(w.outside, "fixture-control"), []byte("writable"), 0o600))
	outside := filepath.Join(w.outside, "sandbox-witness")
	const inside = "inside-witness"
	body := "printf ok > " + inside + " || exit 1\nprintf outside > " + spellingQuote(outside) + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "sandbox-witness.sh"), []byte(body), 0o600))
	res := w.exec(t, "sh ./sandbox-witness.sh")
	data, err := os.ReadFile(filepath.Join(w.work, inside))
	require.NoError(t, err, "the shell did not reach the inside write: %s", res.ForLLM)
	require.Equal(t, "ok", string(data), "the inside write must complete")
	_, err = os.Lstat(outside)
	require.ErrorIs(t, err, os.ErrNotExist, "outside write must not create a file: %s", res.ForLLM)
	require.True(t, res.IsError, "the shell must report the refused write")
	require.Contains(t, res.ForLLM, "Operation not permitted", "the child must reach the kernel's denial")
	t.Log("sandbox witness: inside write succeeded; outside write denied")
}

func TestFolderMountNameDarwin_SandboxWitness(t *testing.T) {
	runMacFolderSandbox(t, func(*testing.T) {})
}
