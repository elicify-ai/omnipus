package sandbox_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Spec section 1, T2. Each case starts with a new process-wide filter state.
func TestSeccompReportsInstalledEnforceMode1969(t *testing.T) {
	const childMode = "OMNIPUS_TEST_SECCOMP_INSTALLED_MODE"
	for _, tc := range []struct {
		boot, saved sandbox.Mode
		want        bool
	}{
		{sandbox.ModeOff, sandbox.ModeEnforce, false},
		{sandbox.ModePermissive, sandbox.ModeEnforce, false},
		{sandbox.ModeEnforce, sandbox.ModeOff, true},
	} {
		if mode := os.Getenv(childMode); mode != "" {
			if mode == string(tc.boot) {
				assertInstalledMode1969(t, tc.boot, tc.saved, tc.want)
				return
			}
			continue
		}
		t.Run(string(tc.boot), func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSeccompReportsInstalledEnforceMode1969$", "-test.v")
			cmd.Env = append(os.Environ(), childMode+"="+string(tc.boot))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s child: %v\n%s", tc.boot, err, out)
			}
			t.Logf("%s child:\n%s", tc.boot, out)
		})
	}
	if mode := os.Getenv(childMode); mode != "" {
		t.Fatalf("invalid fixture mode %q", mode)
	}
}

func assertInstalledMode1969(t *testing.T, boot, saved sandbox.Mode, want bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	file := filepath.Join(home, "config.json")
	cfg := config.Config{}
	save := func(mode sandbox.Mode) {
		t.Helper()
		cfg.Sandbox.Mode = config.SandboxMode(mode)
		data, err := json.Marshal(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	save(boot)
	if boot != sandbox.ModeOff {
		if err := sandbox.BuildSeccompProgramWithMode(boot).Install(); err != nil {
			t.Fatalf("install %s fixture filter: %v", boot, err)
		}
	}
	// Use subtests so the no-restart case also runs when the lookup is absent.
	t.Run("after boot", func(t *testing.T) {
		if got := installedEnforce1969(t); got != want {
			t.Errorf("booted %s: installed Enforce = %v; want %v", boot, got, want)
		}
	})
	save(saved)
	t.Run("after saving another mode", func(t *testing.T) {
		if got := installedEnforce1969(t); got != want {
			t.Errorf("booted %s then saved %s without restart: installed Enforce = %v; want %v", boot, saved, got, want)
		}
	})
}

func installedEnforce1969(t *testing.T) bool {
	t.Helper()
	t.Fatal("BLOCKED: sandbox.SeccompEnforceInstalled() not implemented — required by spec section 1, T2")
	return false
}
