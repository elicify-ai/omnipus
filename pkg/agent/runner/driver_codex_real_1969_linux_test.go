package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Spec section 6, T7: a real Codex workspace commit, fresh and resumed.
func TestRealCodexCommitsOnFirstAndResume1969(t *testing.T) {
	const childMode = "OMNIPUS_TEST_CODEX_REAL_MODE"
	child := os.Getenv(childMode)
	if child == "" {
		findCodexFixtureBinary1969(t)
	}
	for _, mode := range []sandbox.Mode{sandbox.ModeOff, sandbox.ModePermissive, sandbox.ModeEnforce} {
		if child != "" {
			if child == string(mode) {
				if mode != sandbox.ModeOff {
					if err := sandbox.BuildSeccompProgramWithMode(mode).Install(); err != nil {
						t.Fatalf("install %s fixture filter: %v", mode, err)
					}
				}
				assertRealCodexCommits1969(t)
				return
			}
			continue
		}
		t.Run(string(mode), func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRealCodexCommitsOnFirstAndResume1969$", "-test.v")
			cmd.Env = append(os.Environ(), childMode+"="+string(mode))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s child: %v\n%s", mode, err, out)
			}
			// A skipped child exits zero, but Codex was found at preflight.
			for _, line := range strings.Split(string(out), "\n") {
				if strings.HasPrefix(strings.TrimLeft(line, " \t"), "--- SKIP: ") {
					t.Fatalf("%s child skipped after Codex preflight:\n%s", mode, out)
				}
			}
			t.Logf("%s child:\n%s", mode, out)
		})
	}
	if child != "" {
		t.Fatalf("invalid fixture mode %q", child)
	}
}

func assertRealCodexCommits1969(t *testing.T) {
	t.Helper()
	root := codexFixtureDirectory1969(t)
	source, workspace := filepath.Join(root, "source"), filepath.Join(root, "workspace")
	mustGit1979(t, root, "init", "-q", "-b", "main", source)
	mustGit1979(t, source, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "base")
	base := mustGit1979(t, source, "rev-parse", "HEAD")
	branch := gitevidence.ChildCopyBranch("codex-sandbox-fixture")
	if err := gitevidence.CreateChildCopy(t.Context(), source, workspace, branch, base); err != nil {
		t.Fatalf("prepare workspace copy: %v", err)
	}
	standin, driver, opts := newCodexFixture1969(t, workspace)
	opts.IsolatedCopyDir, opts.IsolatedCopySourceRepo = workspace, source
	ctx := t.Context()

	t.Run("first", func(t *testing.T) {
		assertCodexCommit1969(t, standin, workspace, "first", base, func() (<-chan RunEvent, error) {
			return driver.Run(ctx, opts)
		})
	})
	firstTip := mustGit1979(t, workspace, "rev-parse", "HEAD")
	firstThread := driver.nativeID
	t.Run("resume", func(t *testing.T) {
		if firstThread == "" {
			t.Fatal("first run didn't announce a native thread to resume")
		}
		opts.Input = "Run the next fixture command."
		assertCodexCommit1969(t, standin, workspace, "resume", firstTip, func() (<-chan RunEvent, error) {
			return driver.ResumeWith(ctx, opts)
		})
		if driver.nativeID != firstThread {
			t.Errorf("resume selected thread %q; want original thread %q", driver.nativeID, firstThread)
		}
		assertCodexFile1969(t, filepath.Join(workspace, "first.txt"), "first\n")
	})
	if tip := mustGit1979(t, source, "rev-parse", "HEAD"); tip != base {
		t.Errorf("source HEAD changed to %s; want %s", tip, base)
	}
}

func assertCodexCommit1969(t *testing.T, standin *fakeModel1979, workspace, step, parent string, start func() (<-chan RunEvent, error)) {
	t.Helper()
	name, contents, subject := step+".txt", step+"\n", "fixture-"+step
	command := fmt.Sprintf("printf '%%s\\n' %s > %s && git add -- %s && git -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -m %s",
		shellQuote1979(step), shellQuote1979(name), shellQuote1979(name), shellQuote1979(subject))
	runCodexFixture1969(t, standin, command, start)
	assertCodexFile1969(t, filepath.Join(workspace, name), contents)
	if got := mustGit1979(t, workspace, "log", "-1", "--format=%s%n%P"); got != subject+"\n"+parent {
		t.Errorf("workspace commit: got %q; want subject %q with parent %s", got, subject, parent)
	}
	if got, err := git1979Commit(t, workspace, "show", "HEAD:"+name); err != nil || got != step {
		t.Errorf("committed %s: got %q (%v); want %q", name, got, err, step)
	}
}
