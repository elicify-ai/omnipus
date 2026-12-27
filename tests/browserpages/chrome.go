package browserpages

// chrome.go — a real-Chrome requirement for the page checks and the parity
// drafts, plus a minimal chromedp runner.
//
// The spec's acceptance level is "real Chrome", and the spec's TDD plan says
// the job where these tests run treats a missing Chrome as a FAILURE. That is
// why this helper never skips: an environment without a usable Chrome fails
// the test with the reason, it does not silently green it. (The in-package
// skipIfNoBrowser of pkg/tools/browser is deliberately NOT reused for that
// reason.)

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// RequireChrome returns the path to a usable Chrome or FAILS the test —
// never skips. Resolution order: the explicit override the CI job sets
// (OMNIPUS_BROWSER_TEST_CHROME), $PATH names, the macOS .app locations, the
// program's managed install under ~/.omnipus/browser/chromium.
func RequireChrome(t *testing.T) string {
	t.Helper()
	if p, ok := os.LookupEnv("OMNIPUS_BROWSER_TEST_CHROME"); ok && p != "" {
		if usableChrome(p) {
			return p
		}
		t.Fatalf("browserpages: OMNIPUS_BROWSER_TEST_CHROME=%q does not run (--version failed); a missing Chrome is a failure here, not a skip", p)
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil && usableChrome(p) {
			return p
		}
	}
	if runtime.GOOS == "darwin" {
		for _, p := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		} {
			if usableChrome(p) {
				return p
			}
		}
	}
	if p := managedChrome(); p != "" && usableChrome(p) {
		return p
	}
	t.Fatalf("browserpages: no usable Chrome found (override with OMNIPUS_BROWSER_TEST_CHROME); " +
		"a missing Chrome is a failure here, not a skip")
	return ""
}

func usableChrome(path string) bool {
	if path == "" {
		return false
	}
	return exec.Command(path, "--version").Run() == nil
}

// managedChrome finds the program's own Chrome-for-Testing install
// (~/.omnipus/browser/chromium/<version>/chrome-<platform>/…).
func managedChrome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	platform := "linux64"
	switch runtime.GOOS {
	case "darwin":
		if runtime.GOARCH == "arm64" {
			platform = "mac-arm64"
		} else {
			platform = "mac-x64"
		}
	case "windows":
		platform = "win64"
	}
	root := filepath.Join(home, ".omnipus", "browser", "chromium")
	macBin := filepath.Join("Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")
	candidates := []string{}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates,
			filepath.Join(root, "*", "chrome-"+platform, macBin),
			filepath.Join(root, "*", "chrome-"+platform, "chrome"))
	} else {
		candidates = append(candidates,
			filepath.Join(root, "*", "chrome-"+platform, "chrome"))
	}
	for _, pattern := range candidates {
		matches, _ := filepath.Glob(pattern)
		if len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

// WithChrome runs fn with one headless Chrome allocated for it. The context
// ends when fn returns; each caller gets its own browser.
func WithChrome(t *testing.T, fn func(ctx context.Context)) {
	t.Helper()
	execPath := RequireChrome(t)
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(execPath),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	cctx, cancelTimeout := context.WithTimeout(ctx, 60*time.Second)
	defer cancelTimeout()
	if err := chromedp.Do(cctx); err != nil {
		t.Fatalf("browserpages: Chrome start failed: %v", err)
	}
	fn(cctx)
}
