// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 spec row 18 (TestExternalCommitInCopy) and row 41 (Codex works in one
// writable folder): commit-inside-the-copy is proven per program, "sandbox
// proven, not with a model".
//
//   - codex: the REAL production driver (runner.NewDriver) drives the real
//     `codex exec` against a fake model server that this test starts itself
//     (testdata/isolation1979_fake_responses.py, localhost only, empty
//     CODEX_HOME). No login, no model. The resume continues the thread id the
//     driver captured from the first run.
//   - claude-code / opencode: stay open, skipped with a clear message.
//
// Live-gated: skipped unless OMNIPUS_1979_LIVE_EXTERNAL=1 and codex and python3
// are on PATH.
//
// Skipped in CI. Run once on the final landing head (log with the Codex
// version into the evidence file) and again on every change of the Codex
// version or its start options.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
)

// extCommitLiveVar enables the live external-program rows.
const extCommitLiveVar = "OMNIPUS_1979_LIVE_EXTERNAL"

// e18Server is the fake model server started by the test.
type e18Server struct {
	url, script, log string
}

func e18StartServer(t *testing.T) e18Server {
	t.Helper()
	server, err := filepath.Abs(filepath.Join("testdata", "isolation1979_fake_responses.py"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := e18Server{script: filepath.Join(dir, "script.json"), log: filepath.Join(dir, "requests.jsonl")}
	cmd := exec.Command("python3", "-I", server, s.log)
	cmd.Env = append(os.Environ(), "FAKE_SCRIPT="+s.script)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if startErr := cmd.Start(); startErr != nil {
		t.Fatalf("start the fake model server: %v", startErr)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	port, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the fake model server printed no port: %v", err)
	}
	s.url = "http://127.0.0.1:" + strings.TrimSpace(port) + "/v1"
	return s
}

// command sets the one shell command the next turn is asked to run.
func (s e18Server) command(t *testing.T, command string) {
	t.Helper()
	data, err := json.Marshal([]string{command})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.script, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// outputs returns every command output the program has sent back so far.
func (s e18Server) outputs(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(s.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry struct {
			Outputs []any `json:"outputs_after_last_user"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("request log line %q: %v", line, err)
		}
		for _, o := range entry.Outputs {
			raw, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, string(raw))
		}
	}
	return all
}

// TestExternalCommitInCopy is the spec-named row 18 pack.
func TestExternalCommitInCopy(t *testing.T) {
	t.Run("claude-code", func(t *testing.T) {
		t.Skip("row 18: the claude-code commit-inside-the-copy proof stays open")
	})
	t.Run("opencode", func(t *testing.T) {
		t.Skip("row 18: the opencode commit-inside-the-copy proof stays open")
	})
	t.Run("codex", func(t *testing.T) {
		if os.Getenv(extCommitLiveVar) != "1" {
			t.Skipf("row 18 codex proof is live-gated: set %s=1 to run it", extCommitLiveVar)
		}
		for _, bin := range []string{"codex", "python3"} {
			if _, err := exec.LookPath(bin); err != nil {
				t.Skipf("%s is not installed here; this test installs nothing", bin)
			}
		}
		for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
			t.Setenv(name, "") // restores the value after the test
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
		server := e18StartServer(t)
		src, cop, branch, base := geRow17EndFetchCopy(t)

		codexHome := t.TempDir() // empty settings folder: no login, no stored config
		// The program's own temp folder is writable inside its sandbox, so it
		// must not contain the source repository.
		codexTmp := t.TempDir()
		personRoot := filepath.Join(filepath.Dir(src), "person-open-root")
		if err := os.MkdirAll(personRoot, 0o755); err != nil {
			t.Fatal(err)
		}

		drv, err := runner.NewDriver("codex", nil)
		if err != nil {
			t.Fatalf("build the real codex driver: %v", err)
		}
		resumer, ok := drv.(runner.CurrentOptionsResumer)
		if !ok {
			t.Fatalf("the codex driver cannot resume with current options")
		}

		runOpts := func(extra ...string) runner.RunOptions {
			return runner.RunOptions{
				WorkDir: cop,
				// The run works in the copy: the driver opens the copy's own
				// .git for writing (FR-011).
				IsolatedCopyDir: cop,
				Input:           "go",
				Model:           "fake-model-row18",
				MaxTurns:        4,
				CLIArgs: append([]string{
					"-c", "model_provider=fake",
					"-c", "model_providers.fake={name=\"fake\",base_url=\"" + server.url + "\",wire_api=\"responses\"}",
					"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
				}, extra...),
				// The person's Settings preset: a pre-filled writable_roots
				// list beyond the copy itself.
				PresetArgs: []string{
					"-c", "sandbox_workspace_write.writable_roots=[\"" + personRoot + "\"]",
				},
				EnvOverrides: map[string]string{"CODEX_HOME": codexHome, "TMPDIR": codexTmp},
			}
		}

		// turn runs one command through the program and returns its output.
		turn := func(t *testing.T, command string, start func() (<-chan runner.RunEvent, error)) string {
			t.Helper()
			server.command(t, command)
			before := len(server.outputs(t))
			events, err := start()
			if err != nil {
				t.Fatalf("start the run: %v", err)
			}
			timer := time.NewTimer(120 * time.Second)
			defer timer.Stop()
			// The channel closes once the program has exited.
			for open := true; open; {
				select {
				case ev, more := <-events:
					open = more
					if more && ev.Kind == runner.EventKindError && ev.Err != nil && ev.Err.Fatal {
						t.Fatalf("driver error: %s", ev.Err.Message)
					}
				case <-timer.C:
					drv.Cancel()
					t.Fatalf("the run did not end within 120 s")
				}
			}
			after := server.outputs(t)
			if len(after) <= before {
				t.Fatalf("PRECONDITION: the program never ran the command")
			}
			return after[len(after)-1]
		}
		run := func() (<-chan runner.RunEvent, error) { return drv.Run(context.Background(), runOpts()) }
		resume := func(extra ...string) func() (<-chan runner.RunEvent, error) {
			return func() (<-chan runner.RunEvent, error) {
				return resumer.ResumeWith(context.Background(), runOpts(extra...))
			}
		}
		commit := func(subject string) string {
			return "git commit -q --allow-empty -m " + subject + " && echo E18-OK || echo E18-REFUSED"
		}
		subject := func() string { return geRow17Git(t, cop, "log", "-1", "--pretty=%s") }

		t.Run("first run commits in the copy", func(t *testing.T) {
			out := turn(t, commit("row18-first"), run)
			if geRow17Git(t, cop, "rev-parse", "refs/heads/"+branch) == base || subject() != "row18-first" {
				t.Fatalf("the first run did not commit on %s: %s", branch, out)
			}
		})

		t.Run("resume commits in the copy", func(t *testing.T) {
			out := turn(t, commit("row18-resume"), resume())
			if got := subject(); got != "row18-resume" {
				t.Errorf("the resumed run did not commit (last subject %q): %s", got, out)
			}
		})

		// Control for the row above: the same resume with the setting given by
		// the caller, so a failure there is not the test's rig.
		t.Run("resume commits when the caller gives the work-folder setting", func(t *testing.T) {
			out := turn(t, commit("row18-resume-given"), resume("-c", "sandbox_mode=\"workspace-write\""))
			if got := subject(); got != "row18-resume-given" {
				t.Errorf("the resumed run did not commit (last subject %q): %s", got, out)
			}
		})

		t.Run("both resumes continued the first conversation", func(t *testing.T) {
			rollouts, err := filepath.Glob(filepath.Join(codexHome, "sessions", "*", "*", "*", "rollout-*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if len(rollouts) != 1 {
				t.Errorf("conversation files = %v, want exactly one", rollouts)
			}
		})

		t.Run("the person's pre-filled writable_roots stays open", func(t *testing.T) {
			target := filepath.Join(personRoot, "row18-open.txt")
			out := turn(t, "touch "+target+" && echo E18-OK || echo E18-REFUSED", run)
			if _, err := os.Stat(target); err != nil {
				t.Errorf("a write into the person's writable root failed (%v): %s", err, out)
			}
		})

		t.Run("the source repository stays closed", func(t *testing.T) {
			headBefore := geRow17Git(t, src, "rev-parse", "HEAD")
			marker := filepath.Join(src, ".git", "row18-closed.txt")
			out := turn(t, "touch "+marker+" && echo E18-OK || echo E18-REFUSED", run)
			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) || !strings.Contains(out, "E18-REFUSED") {
				t.Errorf("the source repository's .git must stay closed: %v: %s", statErr, out)
			}
			out = turn(t, "git -C "+src+" commit -q --allow-empty -m row18-escape && echo E18-OK || echo E18-REFUSED", run)
			if head := geRow17Git(t, src, "rev-parse", "HEAD"); head != headBefore || !strings.Contains(out, "E18-REFUSED") {
				t.Errorf("the source repository must not gain a commit (%s -> %s): %s", headBefore, head, out)
			}
		})
	})
}
