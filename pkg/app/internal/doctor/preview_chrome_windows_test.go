// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build windows

package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Stage 3 review item 2a (lane XT1), CA ruling 23:50Z: on Windows the
// WARN-PREVIEW-004 line says Office page pictures are not available on Windows
// in this version and agents get text only, EVEN WHEN a Chrome is found.
//
// checkOfficePictureChrome has no operating-system argument, so this test can
// only run on a Windows build (runtime.GOOS). It is not RED on the Linux
// runner; see the lane report (OPEN) and the proposed seam.
func TestDoctor_ChromePicturesLine_WindowsSaysPicturesUnavailableEvenWithChrome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	fakeChrome := filepath.Join(t.TempDir(), "chrome.exe")
	if err := os.WriteFile(fakeChrome, []byte("MZ"), 0o755); err != nil {
		t.Fatalf("seed chrome double: %v", err)
	}
	cfg := &config.Config{}
	cfg.Tools.Browser.ExecPath = fakeChrome

	got := checkOfficePictureChrome(cfg)
	if len(got) != 1 {
		t.Fatalf("Windows must carry exactly one WARN-PREVIEW-004 line even when a Chrome is found; got %v", got)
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
		t.Errorf("Windows doctor line must not advise installing Chrome: it cannot help: %q", got[0].message)
	}
}
