//go:build linux || darwin

package runner

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func codexFixtureDirectory1969(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func findCodexFixtureBinary1969(t *testing.T) string {
	t.Helper()
	override := os.Getenv("OMNIPUS_TEST_CODEX")
	binary := override
	if binary == "" {
		binary = codexBinName
	}
	binary, err := exec.LookPath(binary)
	if err != nil {
		if override != "" {
			t.Fatalf("fixture requires a real Codex program (on PATH or OMNIPUS_TEST_CODEX): %v", err)
		}
		t.Skipf("NOT A PROOF: codex is not installed here (%v)", err)
	}
	return binary
}

func newCodexFixture1969(t *testing.T, workspace string) (*fakeModel1979, *CodexDriver, RunOptions) {
	t.Helper()
	binary := findCodexFixtureBinary1969(t)
	standin := &fakeModel1979{}
	server := httptest.NewServer(standin)
	t.Cleanup(server.Close)
	home, tmp := codexFixtureDirectory1969(t), codexFixtureDirectory1969(t)
	configuration := fmt.Sprintf(`model_provider = "fixture"
model = %q
web_search = "disabled"

[model_providers.fixture]
name = "Fixture"
base_url = %q
wire_api = "responses"
requires_openai_auth = false

[sandbox_workspace_write]
exclude_tmpdir_env_var = true
exclude_slash_tmp = true
`, t.Name(), server.URL+"/v1")
	if writeErr := os.WriteFile(filepath.Join(home, "config.toml"), []byte(configuration), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + home, "TMPDIR=" + tmp,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
	}
	version := exec.CommandContext(t.Context(), binary, "--version")
	version.Env = env
	out, err := version.CombinedOutput()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), "codex-cli ") {
		t.Fatalf("codex --version: %v: %s", err, out)
	}
	t.Logf("codex --version: %s", strings.TrimSpace(string(out)))

	driver := NewCodexDriver(nil)
	return standin, driver, RunOptions{
		CLIPath: binary, WorkDir: workspace, Input: "Run the fixture command.",
		Env: env, MaxTurns: 4, TimeoutSeconds: 30,
	}
}

func runCodexFixture1969(t *testing.T, standin *fakeModel1979, command string, start func() (<-chan RunEvent, error)) {
	t.Helper()
	standin.next(command)
	before := len(standin.seen())
	events, err := start()
	if err != nil {
		t.Fatalf("start Codex: %v", err)
	}
	var stream []RunEvent
	for event := range events {
		stream = append(stream, event)
	}
	var messages []string
	for _, event := range stream {
		if event.Err != nil {
			messages = append(messages, event.Err.Message)
		}
	}
	results := standin.seen()[before:]
	if len(results) != 1 {
		t.Errorf("stand-in saw %d command results; want 1; received %q; driver errors %q", len(results), results, messages)
	}
	if got, want := codexTerminals1969(stream), []codexTerminal1969{{kind: EventKindEnd}}; !slices.Equal(got, want) {
		t.Errorf("terminal events: got %+v; want %+v; command results %q; driver errors %q", got, want, results, messages)
	}
	t.Logf("command results: %q", results)
}

func assertCodexFile1969(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("%s: got %q (%v); want on-disk contents %q", filepath.Base(path), got, err, want)
	}
}
