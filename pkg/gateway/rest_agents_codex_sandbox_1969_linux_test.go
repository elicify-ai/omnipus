package gateway

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Spec section 2, T6: defaults and preview match the driver's actual arguments.
func TestCodexDefaultsAndPreviewMatchInstalledMode1969(t *testing.T) {
	const childMode = "OMNIPUS_TEST_CODEX_GATEWAY_MODE"
	for _, tc := range []struct {
		mode sandbox.Mode
		want string
	}{
		{sandbox.ModeOff, "workspace-write"},
		{sandbox.ModePermissive, "workspace-write"},
		{sandbox.ModeEnforce, "danger-full-access"},
	} {
		if mode := os.Getenv(childMode); mode != "" {
			if mode == string(tc.mode) {
				if tc.mode != sandbox.ModeOff {
					require.NoError(t, sandbox.BuildSeccompProgramWithMode(tc.mode).Install(), "install fixture filter")
				}
				assertCodexDefaultsAndPreview1969(t, tc.want)
				return
			}
			continue
		}
		t.Run(string(tc.mode), func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexDefaultsAndPreviewMatchInstalledMode1969$", "-test.v")
			cmd.Env = append(os.Environ(), childMode+"="+string(tc.mode))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s child: %v\n%s", tc.mode, err, out)
			}
			t.Logf("%s child:\n%s", tc.mode, out)
		})
	}
	if mode := os.Getenv(childMode); mode != "" {
		t.Fatalf("invalid fixture mode %q", mode)
	}
}

func assertCodexDefaultsAndPreview1969(t *testing.T, want string) {
	t.Helper()
	api := executorDefaultsTestAPI(t)
	t11bSavedProgram(t, api, "codex")

	status, defaults := getExecutorDefaults(t, api)
	require.Equal(t, http.StatusOK, status, "defaults status")
	entry := findExecutorDefaultsEntry(t, defaults, gen.ExternalCliToolCodex)
	var defaultMode []string
	for _, flag := range entry.AutoAppliedFlags {
		if flag == "--sandbox" || strings.HasPrefix(flag, "--sandbox ") || strings.HasPrefix(flag, "--sandbox=") {
			defaultMode = append(defaultMode, flag)
		}
	}
	assert.Equal(t, []string{"--sandbox " + want}, defaultMode, "defaults sandbox setting")

	status, preview := postExecutorPreview(t, api, gen.ExecutorCommandPreviewRequest{Cli: gen.ExternalCliToolCodex})
	require.Equal(t, http.StatusOK, status, "preview status")
	actual := runner.BuildCodexArgs(runner.RunOptions{})
	assert.Equal(t, actual, preview.Argv, "preview must match real argv")
	var argvMode []string
	for i, token := range preview.Argv {
		if token == "--sandbox" && i+1 < len(preview.Argv) {
			argvMode = append(argvMode, token+" "+preview.Argv[i+1])
		} else if token == "--sandbox" || strings.HasPrefix(token, "--sandbox=") {
			argvMode = append(argvMode, token)
		}
	}
	assert.Equal(t, []string{"--sandbox " + want}, argvMode, "preview sandbox setting")
	assert.Equal(t, defaultMode, argvMode, "defaults must match the sandbox flags in real argv")
}
