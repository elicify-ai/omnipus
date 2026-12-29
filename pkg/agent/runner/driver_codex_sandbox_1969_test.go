package runner

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Spec section 2, T1 and T3.
func TestCodexSandboxArgumentsUseInstalledMode1969(t *testing.T) {
	switch mode := os.Getenv("OMNIPUS_TEST_CODEX_ARG_MODE"); mode {
	case "off":
		checkCodexSandboxArguments1969(t, "workspace-write")
	case "enforce":
		if err := sandbox.BuildSeccompProgramWithMode(sandbox.ModeEnforce).Install(); err != nil {
			t.Fatalf("install fixture filter: %v", err)
		}
		checkCodexSandboxArguments1969(t, "danger-full-access")
	case "":
		modes := []string{"off"}
		if runtime.GOOS == "linux" {
			modes = append(modes, "enforce")
		}
		for _, mode := range modes {
			t.Run(mode, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexSandboxArgumentsUseInstalledMode1969$", "-test.v")
				cmd.Env = append(os.Environ(), "OMNIPUS_TEST_CODEX_ARG_MODE="+mode)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s child: %v\n%s", mode, err, out)
				}
				t.Logf("%s child:\n%s", mode, out)
			})
		}
	default:
		t.Fatalf("invalid fixture mode %q", mode)
	}
}

func checkCodexSandboxArguments1969(t *testing.T, want string) {
	t.Helper()
	driver := NewCodexDriver(nil)
	for _, run := range []struct{ name, nativeID string }{{"first", ""}, {"resume", "thread-fixture"}} {
		opts := RunOptions{resumeNativeID: run.nativeID}
		t.Run("T1/"+run.name, func(t *testing.T) {
			argv := driver.buildArgs(opts)
			prefix := []string{"--ask-for-approval", "never", "exec"}
			if run.nativeID != "" {
				prefix = append(prefix, "resume", run.nativeID)
			}
			if len(argv) < len(prefix) || !slices.Equal(argv[:len(prefix)], prefix) {
				t.Errorf("launch prefix: got %q; want %q", argv, prefix)
			}
			var modes []string
			for i, token := range argv {
				switch {
				case token == "--sandbox" || strings.HasPrefix(token, "--sandbox="):
					if token == "--sandbox" && i+1 < len(argv) {
						modes = append(modes, token, argv[i+1])
					} else {
						modes = append(modes, token)
					}
				case (token == "-c" || token == "--config") && i+1 < len(argv) && strings.HasPrefix(argv[i+1], "sandbox_mode="):
					modes = append(modes, token, argv[i+1])
				}
			}
			expected := []string{"--sandbox", want}
			if run.nativeID != "" {
				expected = []string{"-c", `sandbox_mode="` + want + `"`}
			}
			if !slices.Equal(modes, expected) {
				t.Errorf("sandbox arguments: got %q; want %q", modes, expected)
			}
		})
		t.Run("T3/"+run.name, func(t *testing.T) {
			clean := opts
			clean.CLIArgs = []string{"-c", "fixture.agent=true"}
			clean.PresetArgs = []string{"-c", "fixture.preset=true"}
			supplied := clean
			supplied.CLIArgs = []string{
				"--sandbox", "danger-full-access", "--dangerously-bypass-approvals-and-sandbox",
				"--sandbox=danger-full-access", "-c", "fixture.agent=true",
			}
			got := driver.buildArgs(supplied)
			if expected := driver.buildArgs(clean); !slices.Equal(got, expected) {
				t.Errorf("agent disabling switches changed argv: got %q; want unchanged %q", got, expected)
			}
			suffix := []string{"-c", "fixture.agent=true", "-c", "fixture.preset=true", "-"}
			if len(got) < len(suffix) || !slices.Equal(got[len(got)-len(suffix):], suffix) {
				t.Errorf("agent and preset argument order: got %q; want suffix %q", got, suffix)
			}
		})
	}
}
