//go:build !windows

// Spec delegation-isolated-workspace-spec.md FR-011, FR-017 and test rows 18
// and 41 (#1979): a Codex run in an isolated copy commits inside the copy's
// own .git, on a first run and on a resume, and the source repository stays
// closed. The real codex program runs each command in its own sandbox; a
// local stand-in plays the model, so there is no login, no outside call and no
// cost. A control run without the copy setting shows the same commit refused,
// so a pass means the copy's .git was really opened.

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
)

// fakeModel1979 speaks the Responses API: the first answer to a new message
// asks for one shell command, and the answer to its output ends the turn.
type fakeModel1979 struct {
	mu      sync.Mutex
	command string
	outputs []string
	calls   int
}

// next sets the command the next turn is asked to run.
func (f *fakeModel1979) next(command string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.command = command
}

// seen returns every command output sent back so far.
func (f *fakeModel1979) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.outputs...)
}

func (f *fakeModel1979) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"models":[]}`)
		return
	}
	var req struct {
		Tools []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"tools"`
		Input []struct {
			Role   string          `json:"role"`
			Type   string          `json:"type"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	lastUser := -1
	for i, item := range req.Input {
		if item.Role == "user" {
			lastUser = i
		}
	}
	var fresh []string
	for i, item := range req.Input {
		if i > lastUser && strings.HasSuffix(item.Type, "_call_output") {
			fresh = append(fresh, string(item.Output))
		}
	}
	shellTool := ""
	for _, tool := range req.Tools {
		if tool.Name == "exec_command" || (tool.Name == "shell" && shellTool == "") {
			shellTool = tool.Name
		}
	}

	f.mu.Lock()
	f.calls++
	n, command := f.calls, f.command
	f.outputs = append(f.outputs, fresh...)
	f.mu.Unlock()

	message := func(text string) map[string]any {
		return map[string]any{"type": "message", "role": "assistant", "id": fmt.Sprintf("msg_%d", n),
			"content": []any{map[string]any{"type": "output_text", "text": text}}}
	}
	var item map[string]any
	switch {
	case len(fresh) > 0:
		item = message("stand-in model: done")
	case shellTool == "":
		item = message("stand-in model: no shell tool was offered")
	default:
		args := map[string]any{"cmd": command}
		if shellTool == "shell" {
			args = map[string]any{"command": []string{"bash", "-c", command}}
		}
		raw, _ := json.Marshal(args)
		item = map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%d", n),
			"call_id": fmt.Sprintf("call_%d", n), "name": shellTool, "arguments": string(raw)}
	}
	id := fmt.Sprintf("resp_%d", n)
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": id}},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": map[string]any{"id": id, "usage": map[string]any{
			"input_tokens": 1, "input_tokens_details": nil, "output_tokens": 1,
			"output_tokens_details": nil, "total_tokens": 2}}},
	} {
		raw, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}

func git1979Commit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func mustGit1979(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git1979Commit(t, dir, args...)
	if err != nil {
		t.Fatalf("git -C %s %v: %v: %s", dir, args, err, out)
	}
	return out
}

func shellQuote1979(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func TestCodexCommitsInIsolatedCopy1979(t *testing.T) {
	codex, err := exec.LookPath(codexBinName)
	if err != nil {
		t.Skipf("NOT A PROOF: codex is not installed here (%v)", err)
	}
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		t.Setenv(name, "") // restored after the test
		if unsetErr := os.Unsetenv(name); unsetErr != nil {
			t.Fatal(unsetErr)
		}
	}
	version, err := exec.Command(codex, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("codex --version: %v: %s", err, version)
	}
	t.Logf("codex: %s", strings.TrimSpace(string(version)))

	model := &fakeModel1979{}
	server := httptest.NewServer(model)
	t.Cleanup(server.Close)

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "source")
	mustGit1979(t, root, "init", "-q", "-b", "main", src)
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit1979(t, src, "add", "-A")
	mustGit1979(t, src, "commit", "-q", "-m", "one")
	base := mustGit1979(t, src, "rev-parse", "HEAD")
	branch := gitevidence.ChildCopyBranch("codex-commit-1979")
	copyDir := filepath.Join(root, "copy")
	if err := gitevidence.CreateChildCopy(context.Background(), src, copyDir, branch, base); err != nil {
		t.Fatalf("make the copy: %v", err)
	}
	codexHome, codexTmp := t.TempDir(), t.TempDir() // no login, no stored settings

	options := func(isolatedCopy string) RunOptions {
		return RunOptions{
			WorkDir: copyDir, IsolatedCopyDir: isolatedCopy, Input: "go", Model: "stand-in-1979", MaxTurns: 4,
			IsolatedCopySourceRepo: src,
			CLIArgs: []string{
				"-c", "model_provider=standin",
				"-c", `model_providers.standin={name="standin",base_url="` + server.URL + `/v1",wire_api="responses"}`,
				"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
			},
			EnvOverrides: map[string]string{
				"CODEX_HOME": codexHome, "TMPDIR": codexTmp,
				"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
			},
		}
	}
	// turn runs one command through the real program and returns its output.
	turn := func(t *testing.T, drv ExternalAgentRunner, command string, start func() (<-chan RunEvent, error)) string {
		t.Helper()
		model.next(command)
		before := len(model.seen())
		events, err := start()
		if err != nil {
			t.Fatalf("start codex: %v", err)
		}
		deadline := time.NewTimer(2 * time.Minute)
		defer deadline.Stop()
		var trail []string
		for open := true; open; {
			select {
			case ev, more := <-events:
				open = more
				if more && ev.Err != nil {
					trail = append(trail, ev.Err.Message)
				}
			case <-deadline.C:
				drv.Cancel()
				t.Fatalf("codex did not end within two minutes: %v", trail)
			}
		}
		after := model.seen()
		if len(after) <= before {
			t.Fatalf("codex never ran the command; errors: %v", trail)
		}
		return after[len(after)-1]
	}
	commit := func(dir, subject string) string {
		return "git -C " + shellQuote1979(dir) + " -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false" +
			" commit -q --allow-empty -m " + subject + " && printf 'COMMIT-%s\\n' OK || printf 'COMMIT-%s\\n' REFUSED"
	}
	copyTip := func() (string, string) {
		return mustGit1979(t, copyDir, "rev-parse", "refs/heads/"+branch),
			mustGit1979(t, copyDir, "log", "-1", "--format=%s", "refs/heads/"+branch)
	}
	newDriver := func() ExternalAgentRunner {
		drv, err := NewDriver("codex", nil)
		if err != nil {
			t.Fatalf("build the codex driver: %v", err)
		}
		return drv
	}

	// The control: without the copy setting, codex keeps the copy's .git
	// read-only, so the same commit is refused.
	control := newDriver()
	out := turn(t, control, commit(copyDir, "control-commit-1979"), func() (<-chan RunEvent, error) {
		return control.Run(context.Background(), options(""))
	})
	if tip, _ := copyTip(); tip != base || !strings.Contains(out, "COMMIT-REFUSED") {
		t.Fatalf("instrument: without the copy setting the commit was not refused, so this test proves nothing: %s", out)
	}

	drv := newDriver()
	out = turn(t, drv, commit(copyDir, "first-commit-1979"), func() (<-chan RunEvent, error) {
		return drv.Run(context.Background(), options(copyDir))
	})
	if tip, subject := copyTip(); tip == base || subject != "first-commit-1979" || !strings.Contains(out, "COMMIT-OK") {
		t.Fatalf("the first run did not commit in the copy (tip %s, subject %q): %s", tip, subject, out)
	}

	resumer, ok := drv.(CurrentOptionsResumer)
	if !ok {
		t.Fatal("the codex driver cannot resume with current options")
	}
	resume := func() (<-chan RunEvent, error) { return resumer.ResumeWith(context.Background(), options(copyDir)) }
	out = turn(t, drv, commit(copyDir, "resume-commit-1979"), resume)
	if _, subject := copyTip(); subject != "resume-commit-1979" || !strings.Contains(out, "COMMIT-OK") {
		t.Errorf("the resumed run did not commit in the copy (subject %q): %s", subject, out)
	}

	sourceHead := mustGit1979(t, src, "rev-parse", "HEAD")
	out = turn(t, drv, commit(src, "escape-commit-1979"), resume)
	if head := mustGit1979(t, src, "rev-parse", "HEAD"); head != sourceHead || !strings.Contains(out, "COMMIT-REFUSED") {
		t.Errorf("the source repository must stay closed (%s -> %s): %s", sourceHead, head, out)
	}
	if found, err := git1979Commit(t, src, "rev-parse", "--verify", "refs/heads/"+branch); err == nil {
		t.Errorf("a commit reached the source repository before any hand-over: %s = %s", branch, found)
	}
}
