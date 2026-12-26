//go:build darwin

package tools

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	fixture "github.com/elicify-ai/omnipus/tests/l1_red/protectedfixture"
)

func wu23R1Quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func wu23R1BashSuccess(t *testing.T, result *ToolResult, want string) {
	t.Helper()
	if result.IsError || result.ExitCode == nil || *result.ExitCode != 0 || result.ForLLM != want {
		t.Fatalf("real next bash command: output=%q exit=%v error=%t want=%q / exit 0", result.ForLLM, result.ExitCode, result.IsError, want)
	}
}

func wu23R1WorkspaceInstallRun(t *testing.T, god bool) {
	t.Helper()
	if wu23R1Isolated(t) {
		return
	}
	f := wu23R1Fixture(t)
	bash := wu23R1Exec(t, f, god)
	ctx := wu23Context(f)
	t.Run("real_bash_workspace_control", func(t *testing.T) {
		wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "printf 'WORKSPACE_CONTROL=ok\\n'"), "WORKSPACE_CONTROL=ok\n")
	})
	// Omit scope on purpose: the DEFAULT workspace path is the required case.
	command := `set -eu
mkdir -p "$OMNIPUS_ENV_PREFIX/bin"
printf '#!/bin/sh\nprintf "WORKSPACE_PROGRAM=ok\\n"\n' > "$OMNIPUS_ENV_PREFIX/bin/wu23-r1-workspace"
chmod 700 "$OMNIPUS_ENV_PREFIX/bin/wu23-r1-workspace"`
	setup, id, completion := wu23R1Install(t, f, god, command, "")
	if completion.IsError {
		t.Fatalf("default workspace install must succeed under god=%t: %s", god, completion.ForLLM)
	}
	// The install prefix moved out of the working folder: it is keyed by the
	// work folder's real path relative to the data folder.
	prefix := filepath.Join(f.Home, "toolchains", "environment", "local", "workspaces", "alpha", "work", "env")
	path := filepath.Join(prefix, "bin", "wu23-r1-workspace")
	data, err := os.ReadFile(path)
	wantProgram := "#!/bin/sh\nprintf \"WORKSPACE_PROGRAM=ok\\n\"\n"
	if err != nil || string(data) != wantProgram {
		t.Fatalf("default workspace install location/bytes=%q want=%q err=%v", data, wantProgram, err)
	}
	poll, pollResult := pollAction(t, setup, ctx, id)
	if pollResult.IsError || poll.Status != "done" || poll.ExitCode != 0 {
		t.Fatalf("real setup did not publish truthful completion: %+v %s", poll, pollResult.ForLLM)
	}
	read := setup.Execute(ctx, map[string]any{"action": "read", "session_id": id})
	if read.IsError || !strings.Contains(read.ForLLM, prefix) {
		t.Fatalf("default scope must remain workspace in real session output: %s", read.ForLLM)
	}
	// Bare program name, not a manually supplied PATH or direct Derive input.
	wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "wu23-r1-workspace"), "WORKSPACE_PROGRAM=ok\n")
}

func wu23R1SharedInstallRun(t *testing.T, god bool) {
	t.Helper()
	if wu23R1Isolated(t) {
		return
	}
	f := wu23R1Fixture(t)
	wu23R1UnlockPublished(t, f.Home)
	bash := wu23R1Exec(t, f, god)
	ctx := wu23Context(f)
	t.Run("real_bash_workspace_control", func(t *testing.T) {
		wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "printf 'WORKSPACE_CONTROL=ok\\n'"), "WORKSPACE_CONTROL=ok\n")
	})
	command := `set -eu
mkdir -p "$OMNIPUS_ENV_PREFIX/bin"
cat > "$OMNIPUS_ENV_PREFIX/bin/wu23-r1-installed-shared" <<'PROGRAM'
#!/bin/sh
if [ "${1-}" = --probe-write ]; then
  if { printf bad > "$0"; } 2>/dev/null; then printf 'SHARED_WRITE=allowed\n'; else printf 'SHARED_WRITE=denied\n'; fi
  exit 0
fi
printf 'SHARED_PROGRAM=ok\n'
PROGRAM
chmod 700 "$OMNIPUS_ENV_PREFIX/bin/wu23-r1-installed-shared"`
	setup, id, completion := wu23R1Install(t, f, god, command, "shared")
	if completion.IsError {
		t.Fatalf("real shared install must succeed under god=%t: %s", god, completion.ForLLM)
	}
	rt, err := environmentsetup.RuntimeEnvPaths(f.Home, f.Work)
	if err != nil || len(rt.Shared) != 1 {
		t.Fatalf("completed shared install not published/discovered: %+v err=%v", rt.Shared, err)
	}
	poll, pollResult := pollAction(t, setup, ctx, id)
	if pollResult.IsError || poll.Status != "done" || poll.ExitCode != 0 {
		t.Fatalf("real shared publication not truthful: %+v %s", poll, pollResult.ForLLM)
	}
	program := filepath.Join(rt.Shared[0].Dir, "bin", "wu23-r1-installed-shared")
	wu23R1OwnerWritable(t, program)
	wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "wu23-r1-installed-shared"), "SHARED_PROGRAM=ok\n")
	// The installed real child probes its own $0, so neither an ordinary
	// permission deny nor a command-text refusal can false-green the kernel.
	wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "wu23-r1-installed-shared --probe-write"), "SHARED_WRITE=denied\n")
}

func wu23R1DocumentToolsRun(t *testing.T, god bool) {
	t.Helper()
	if wu23R1Isolated(t) {
		return
	}
	f := wu23R1Fixture(t)
	layout := wu23R1DocumentLayout(t, f)
	// r15 §11: execute the shipped inspector from its one registry folder.
	// Persist a real matching grant; the runtime prefix is not a second copy
	// or an alternative source of permission to read/execute the package.
	registryRoot := filepath.Join(f.Home, "skills")
	if _, err := skills.SyncBuiltins(registryRoot, nil); err != nil {
		t.Fatal(err)
	}
	// The generic protected-path fixture seeds a non-JSON actor placeholder.
	// Replace only that exact test sentinel before creating the real record;
	// Create must still reject a pre-existing actual agent, not overwrite one.
	actorRecord := filepath.Join(f.Home, "entities", "agents", "self.json")
	placeholder, placeholderErr := os.ReadFile(actorRecord)
	if placeholderErr != nil || string(placeholder) != fixture.Sentinel {
		t.Fatalf("expected only the protected-fixture actor sentinel before grant setup: %v", placeholderErr)
	}
	if removeErr := os.Remove(actorRecord); removeErr != nil {
		t.Fatal(removeErr)
	}
	store := agentstore.New(f.Home)
	agentCfg := config.AgentConfig{ID: "self", Home: f.AgentHome, Skills: []string{"elicify-office"}, Tools: &config.AgentToolsCfg{}}
	agentCfg.Tools.Builtin.Policies = map[string]config.ToolPolicy{"bash": config.ToolPolicyAllow, "edit_skill": config.ToolPolicyDeny}
	if err := store.Create(agentCfg.ID, &agentCfg); err != nil {
		t.Fatal(err)
	}
	persisted, err := store.Get(agentCfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := os.ReadFile(filepath.Join(registryRoot, "elicify-office", ".omnipus-identity"))
	if err != nil || strings.TrimSpace(string(stamp)) == "" || persisted.SkillGrants["elicify-office"] != strings.TrimSpace(string(stamp)) {
		t.Fatalf("document inspector needs a real bound registry grant: err=%v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Sandbox.ToolPolicies["bash"] = string(config.ToolPolicyAllow)
	cfg.Agents.List = []config.AgentConfig{*persisted}
	if saveErr := cfgfile.Save(filepath.Join(f.Home, "config.json"), cfg); saveErr != nil {
		t.Fatal(saveErr)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("BLOCKED: real Python interpreter unavailable — the document-tool execution rows need it: %v", err)
	}
	// A real launcher delegates to the actual interpreter. It never prints a
	// fabricated document result; the bundled ZIP/XML inspector does the work.
	// Keep the cache write/read probe in this real child, before exec, so the
	// instructed script invocation needs no inline Python or runpy wrapper.
	cacheProbe := `import os; cache=os.environ["XDG_CACHE_HOME"]; open(os.path.join(cache,"document-cache.txt"),"w").write("document-cache"); assert open(os.path.join(cache,"document-cache.txt")).read()=="document-cache"`
	managedPython := filepath.Join(layout.Bin, "python")
	fixture.Write(t, managedPython, "#!/bin/sh\nprintf 'managed-prefix\\n' > \"$XDG_CACHE_HOME/managed-launcher.txt\" || exit 90\n"+
		wu23R1Quote(python)+" -I -c "+wu23R1Quote(cacheProbe)+" || exit 91\nexec "+wu23R1Quote(python)+" \"$@\"\n")
	wu23R1OwnerWritable(t, managedPython)
	// #1652: the instructed python3 name must reach this same managed launcher,
	// not the host PATH. Provision its alias only inside the test fixture.
	if err := os.Symlink("python", filepath.Join(layout.Bin, "python3")); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(f.Work, "input.docx")
	original := wu23R1DocumentArtifact(t, input)
	inspector := filepath.Join(registryRoot, "elicify-office", "scripts", "inspect_docx.py")
	want := map[string]any{"paragraphs": float64(2), "tables": float64(1), "revision_marks": float64(0), "field_instructions": float64(0), "external_relationships": []any{}, "media_parts": []any{}}
	t.Run("real_unsandboxed_inspector_control", func(t *testing.T) {
		cmd := exec.Command(python, "-I", inspector, input)
		cmd.Env = append(sandbox.ScrubGatewayEnv(), "HOME="+f.Outside)
		out, runErr := cmd.CombinedOutput()
		if runErr != nil || !reflect.DeepEqual(wu23R1DocumentJSON(t, string(out)), want) {
			t.Fatalf("real inspector fixture/oracle control failed: err=%v output=%s", runErr, out)
		}
	})
	bash := wu23R1Exec(t, f, god)
	bash.SetDocumentRuntime(layout)
	ctx := wu23Context(f)
	t.Run("real_bash_workspace_control", func(t *testing.T) {
		wu23R1BashSuccess(t, wu23R1Bash(t, bash, ctx, "printf 'WORKSPACE_CONTROL=ok\\n'"), "WORKSPACE_CONTROL=ok\n")
	})
	// The helper is reached from the actual document environment, not a host
	// PATH fallback or fake interpreter. The input is a literal Word package.
	command := "python3 " + inspector + " " + input
	t.Logf("document tool invocation: %s", command)
	result := wu23R1Bash(t, bash, ctx, command)
	if result.IsError || result.ExitCode == nil || *result.ExitCode != 0 {
		t.Fatalf("real managed document tool must execute under god=%t: %s", god, result.ForLLM)
	}
	if got := wu23R1DocumentJSON(t, result.ForLLM); !reflect.DeepEqual(got, want) {
		t.Errorf("bundled document inspector actual=%#v want=%#v from literal XML", got, want)
	}
	// The keyed document cache: <data>/cache/documents/workspaces/<id>/work —
	// the cache no longer lives inside the working folder.
	movedCache := filepath.Join(f.Home, "cache", "documents", "workspaces", "alpha", "work")
	launcher, launcherErr := os.ReadFile(filepath.Join(movedCache, "managed-launcher.txt"))
	if launcherErr != nil || string(launcher) != "managed-prefix\n" {
		t.Errorf("document command fell through to a host interpreter instead of executing managed prefix: bytes=%q err=%v", launcher, launcherErr)
	}
	cache := filepath.Join(movedCache, "document-cache.txt")
	data, readErr := os.ReadFile(cache)
	if readErr != nil || string(data) != "document-cache" {
		t.Errorf("real document cache write=%q err=%v", data, readErr)
	}
	data, readErr = os.ReadFile(input)
	if readErr != nil || !bytes.Equal(data, original) {
		t.Errorf("read-only document tool changed source package: err=%v", readErr)
	}
}

func TestWU23R1_WorkspaceInstallThenBash_Normal_Seatbelt(t *testing.T) {
	wu23R1WorkspaceInstallRun(t, false)
}
func TestWU23R1_WorkspaceInstallThenBash_God_Seatbelt(t *testing.T) {
	wu23R1WorkspaceInstallRun(t, true)
}
func TestWU23R1_SharedInstallThenBash_Normal_Seatbelt(t *testing.T) { wu23R1SharedInstallRun(t, false) }
func TestWU23R1_SharedInstallThenBash_God_Seatbelt(t *testing.T)    { wu23R1SharedInstallRun(t, true) }
func TestWU23R1_DocumentToolsRun_Normal_Seatbelt(t *testing.T)      { wu23R1DocumentToolsRun(t, false) }
func TestWU23R1_DocumentToolsRun_God_Seatbelt(t *testing.T)         { wu23R1DocumentToolsRun(t, true) }
