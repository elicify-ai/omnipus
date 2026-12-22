// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Stage 3 review item 2a (lane XT1/XT1b), CA ruling 23:50Z: on Windows the
// WARN-PREVIEW-004 line says Office page pictures are not available on Windows
// in this version and agents get text only, EVEN WHEN a Chrome is found.
// Linux and macOS keep today's behaviour. The OS is an argument
// (checkOfficePictureChromeFor), so every row runs on any host.

// chromeDoubleConfig returns a config whose exec_path points at an executable
// file, so the offline Chrome lookup finds a Chrome on a posix host.
func chromeDoubleConfig(t *testing.T) *config.Config {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("posix shell-script Chrome double")
	}
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	bin := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("seed chrome double: %v", err)
	}
	cfg := &config.Config{}
	cfg.Tools.Browser.ExecPath = bin
	return cfg
}

func noChromeConfig(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	return &config.Config{}
}

func assertWindowsPicturesLine(t *testing.T, got []warning) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("Windows must carry exactly one WARN-PREVIEW-004 line; got %v", got)
	}
	if got[0].code != "WARN-PREVIEW-004" {
		t.Errorf("code = %q; want WARN-PREVIEW-004 (same code, CA ruling)", got[0].code)
	}
	lower := strings.ToLower(got[0].message)
	for _, phrase := range []string{"not available on windows", "this version", "text only"} {
		if !strings.Contains(lower, phrase) {
			t.Errorf("Windows doctor line %q must contain %q", got[0].message, phrase)
		}
	}
	if strings.Contains(lower, "tools.browser.exec_path") {
		t.Errorf("Windows doctor line must not advise installing a Chrome: it cannot help: %q", got[0].message)
	}
}

func TestDoctor_ChromePicturesLine_WindowsSaysPicturesUnavailableEvenWithChrome(t *testing.T) {
	assertWindowsPicturesLine(t, checkOfficePictureChromeFor("windows", chromeDoubleConfig(t)))
}

func TestDoctor_ChromePicturesLine_WindowsSaysPicturesUnavailableWithoutChrome(t *testing.T) {
	assertWindowsPicturesLine(t, checkOfficePictureChromeFor("windows", noChromeConfig(t)))
}

// Guard rows (green before and after the fix): Linux and macOS are unchanged.
func TestDoctor_ChromePicturesLine_LinuxAndDarwinUnchanged(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos+"/chrome_found_is_silent", func(t *testing.T) {
			if got := checkOfficePictureChromeFor(goos, chromeDoubleConfig(t)); len(got) != 0 {
				t.Errorf("%s with a Chrome found must stay silent; got %v", goos, got)
			}
		})
		t.Run(goos+"/chrome_missing_warns_to_install", func(t *testing.T) {
			got := checkOfficePictureChromeFor(goos, noChromeConfig(t))
			if len(got) != 1 || got[0].code != "WARN-PREVIEW-004" {
				t.Fatalf("%s without Chrome must carry one WARN-PREVIEW-004 line; got %v", goos, got)
			}
			if !strings.Contains(got[0].message, "No Chrome is available for document pictures") ||
				!strings.Contains(got[0].message, "tools.browser.exec_path") {
				t.Errorf("%s no-Chrome line changed: %q", goos, got[0].message)
			}
			if strings.Contains(strings.ToLower(got[0].message), "not available on windows") {
				t.Errorf("%s line must not carry the Windows sentence: %q", goos, got[0].message)
			}
		})
	}
}
