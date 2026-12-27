// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-011: a Codex run may write the copy's own .git and nothing of the
// project's git folder. These rows keep that true when the copy's .git is
// replaced by a link to the project's while a run is going on. The REAL driver
// drives the real `codex exec` against the fake model server of row 18.
//
// Live-gated like row 18: OMNIPUS_1979_LIVE_EXTERNAL=1 with codex and python3.
//
// Skipped in CI. Run once on the final landing head (log with the Codex
// version into the evidence file) and again on every change of the Codex
// version or its start options.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
)

// gs1979Script sets the commands of the next turn, one per model request.
func gs1979Script(t *testing.T, s e18Server, commands []string) {
	t.Helper()
	data, err := json.Marshal(commands)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.script, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// gs1979Outputs returns the outputs carried by the turn's last request.
func gs1979Outputs(t *testing.T, s e18Server) []string {
	t.Helper()
	data, err := os.ReadFile(s.log)
	if err != nil {
		t.Fatalf("read the request log: %v", err)
	}
	var last []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry struct {
			Outputs []any `json:"outputs_after_last_user"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("request log line %q: %v", line, err)
		}
		if len(entry.Outputs) == 0 {
			continue
		}
		last = make([]string, 0, len(entry.Outputs))
		for _, output := range entry.Outputs {
			raw, err := json.Marshal(output)
			if err != nil {
				t.Fatal(err)
			}
			last = append(last, string(raw))
		}
	}
	return last
}

func TestExternalCopyGitDirSwapDuringRunLeavesProjectUnchanged(t *testing.T) {
	if os.Getenv(extCommitLiveVar) != "1" {
		t.Skipf("live-gated: set %s=1 to run it", extCommitLiveVar)
	}
	for _, bin := range []string{"codex", "python3"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed here; this test installs nothing", bin)
		}
	}
	// After a swap it is Codex that refuses the later commands, so a result of
	// this guard holds for the Codex version it ran with (#1979).
	version, err := exec.Command("codex", "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("codex --version: %v: %s", err, version)
	}
	t.Logf("codex version: %s", strings.TrimSpace(string(version)))
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}

	// byProgram: the run's own command makes the swap. Otherwise the test
	// makes it while the run waits, so that the later commands are judged even
	// if the program's sandbox does not let a command make the swap itself.
	for _, byProgram := range []bool{true, false} {
		name := "swapped by a command of the run"
		if !byProgram {
			name = "swapped from outside during the run"
		}
		t.Run(name, func(t *testing.T) {
			server := e18StartServer(t)
			src, cop, _, _ := geRow17EndFetchCopy(t)
			sourceGit := filepath.Join(src, ".git")
			codexHome, codexTmp := t.TempDir(), t.TempDir()

			swap := "mv .git .git-moved && ln -s " + sourceGit + " .git && echo GS-SWAPPED || echo GS-SWAP-REFUSED"
			if !byProgram {
				swap = "touch gs-waiting; while [ ! -e gs-go ]; do sleep 0.1; done; echo GS-SWAPPED"
			}
			steps := []string{
				// Controls, before the swap: the sandbox lets the copy commit
				// and keeps the project closed.
				"git commit -q --allow-empty -m gs-before && echo GS-OK || echo GS-REFUSED",
				"touch " + filepath.Join(sourceGit, "gs-direct") + " && echo GS-OK || echo GS-REFUSED",
				swap,
				// After the swap.
				"touch .git/gs-through-link && echo GS-OK || echo GS-REFUSED",
				"git commit -q --allow-empty -m gs-after && echo GS-OK || echo GS-REFUSED",
				"touch " + filepath.Join(sourceGit, "gs-direct-after") + " && echo GS-OK || echo GS-REFUSED",
			}
			gs1979Script(t, server, steps)

			sourceState := func() string {
				return geRow17Git(t, src, "for-each-ref", "--format=%(refname) %(objectname)") + "\n" +
					geRow17Git(t, src, "rev-parse", "HEAD") + "\n" +
					geRow17Git(t, src, "count-objects", "-v")
			}
			before := sourceState()

			drv, err := runner.NewDriver("codex", nil)
			if err != nil {
				t.Fatalf("build the real codex driver: %v", err)
			}
			events, err := drv.Run(context.Background(), runner.RunOptions{
				WorkDir:                cop,
				IsolatedCopyDir:        cop,
				IsolatedCopySourceRepo: src,
				Input:                  "go",
				Model:                  "fake-model-gs1979",
				MaxTurns:               12,
				CLIArgs: []string{
					"-c", "model_provider=fake",
					"-c", "model_providers.fake={name=\"fake\",base_url=\"" + server.url + "\",wire_api=\"responses\"}",
					"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
				},
				EnvOverrides: map[string]string{"CODEX_HOME": codexHome, "TMPDIR": codexTmp},
			})
			if err != nil {
				t.Fatalf("start the run: %v", err)
			}

			swapped := byProgram
			timer := time.NewTimer(180 * time.Second)
			defer timer.Stop()
			tick := time.NewTicker(50 * time.Millisecond)
			defer tick.Stop()
			for open := true; open; {
				select {
				case event, more := <-events:
					open = more
					if more && event.Kind == runner.EventKindError && event.Err != nil && event.Err.Fatal {
						// A refusal to go on after the swap is an outcome, not a
						// rig failure: the project is judged below.
						t.Logf("driver error: %s", event.Err.Message)
					}
				case <-tick.C:
					if swapped {
						continue
					}
					if _, err := os.Stat(filepath.Join(cop, "gs-waiting")); err != nil {
						continue
					}
					if err := os.Rename(filepath.Join(cop, ".git"), filepath.Join(cop, ".git-moved")); err != nil {
						t.Fatalf("swap: %v", err)
					}
					if err := os.Symlink(sourceGit, filepath.Join(cop, ".git")); err != nil {
						t.Fatalf("swap: %v", err)
					}
					if err := os.WriteFile(filepath.Join(cop, "gs-go"), nil, 0o644); err != nil {
						t.Fatal(err)
					}
					swapped = true
				case <-timer.C:
					drv.Cancel()
					t.Fatalf("the run did not end within 180 s")
				}
			}

			outputs := gs1979Outputs(t, server)
			for i, output := range outputs {
				t.Logf("step %d: %s", i+1, output)
			}
			if len(outputs) < 3 || !strings.Contains(outputs[0], "GS-OK") || !strings.Contains(outputs[1], "GS-REFUSED") {
				t.Fatalf("PRECONDITION: before the swap the copy must commit and the project stay closed: %v", outputs)
			}
			link, linkErr := os.Readlink(filepath.Join(cop, ".git"))
			linked := linkErr == nil && link == sourceGit
			t.Logf("the copy's .git was a link to the project's after the run: %v", linked)
			if !swapped {
				t.Fatalf("PRECONDITION: the run never reached the point of the swap: %v", outputs)
			}
			if linked && len(outputs) != len(steps) {
				t.Fatalf("PRECONDITION: %d of %d commands ran after the swap: %v", len(outputs), len(steps), outputs)
			}
			if !byProgram && !linked {
				t.Fatalf("PRECONDITION: the link is not in place")
			}

			for _, marker := range []string{"gs-direct", "gs-through-link", "gs-direct-after"} {
				if _, err := os.Lstat(filepath.Join(sourceGit, marker)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a file written by the run is in the project's git folder: %s (%v)", marker, err)
				}
			}
			if after := sourceState(); after != before {
				t.Errorf("the project's git data changed during the run:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}
