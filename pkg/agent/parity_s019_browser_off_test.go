package agent

// parity_s019_browser_off_test.go — S-019.2's missing half.
//
// Spec S-019.2: the browser is running; it is switched off in the settings.
// It closes; no Chrome process is left.
// TestRegisterSharedTools_HotReload_BrowserSwitchedOff_ClosesIt checks only
// that a stand-in manager reports it has stopped. This file starts a real
// Chrome in a profile that belongs to the test, switches the browser off the
// same way (tools.browser.enabled false, then reload), and checks that no
// process of that Chrome is left. A process is "that Chrome" only when its
// command line contains this test's profile folder. Nothing is killed, and
// no other Chrome is counted.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
)

// TestParity_S019_2_BrowserSwitchedOff_NoChromeProcessLeft — a real Chrome,
// then the browser switched off in the settings. Afterwards no process whose
// command line contains this test's profile folder is left (spec S-019.2).
func TestParity_S019_2_BrowserSwitchedOff_NoChromeProcessLeft(t *testing.T) {
	// The pool launches one profile per workspace, as a sibling of the
	// configured directory: <Dir(ProfileDir)>/ws-<workspace id>. The configured
	// directory itself is never on the command line. Nesting it under this
	// test's own root makes that sibling this test's profile, not a folder
	// shared with every other temp directory.
	root, err := os.MkdirTemp("", "omnipus-s019-2-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	configured := filepath.Join(root, "configured")
	require.NoError(t, os.MkdirAll(configured, 0o755))
	launched := filepath.Join(root, "ws-"+testHarnessWorkspaceMembershipID)

	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.Enabled = true
	cfg.Tools.Browser.Headless = true
	cfg.Tools.Browser.CDPURL = ""
	cfg.Tools.Browser.ExecPath = parityS022ChromePath(t)
	cfg.Tools.Browser.ProfileDir = configured

	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(func() {
		if closeErr := releaseSharedSessionStore(al.GetSessionStore()); closeErr != nil {
			t.Errorf("close shared session store: %v", closeErr)
		}
	})
	agent := al.GetRegistry().primaryChatAgentForTest()
	require.NotNil(t, agent, "test setup: the loop has an agent")
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), agent.ID, "")
	require.Equal(t, BrowserResolveOK, outcome, "test setup: the browser is offered")
	require.NotNil(t, mgr)
	_, sessErr := mgr.Session(mgr.OperatorSessionID())
	require.NoError(t, sessErr, "test setup: a real Chrome starts for this profile")

	own := chromeCommandsWithProfile(t, launched)
	require.NotEmpty(t, own,
		"test setup: a process of this test's Chrome is visible (profile %s), or the check could not see a leftover",
		launched)

	cfg.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg),
		"switching the browser off in the settings")
	require.False(t, mgr.Started(), "S-019.2: the browser reports it has closed")

	deadline := time.Now().Add(3 * time.Second)
	left := chromeCommandsWithProfile(t, launched)
	for len(left) > 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		left = chromeCommandsWithProfile(t, launched)
	}
	require.Empty(t, left,
		"S-019.2: after the browser is switched off, no process of this Chrome is left (profile %s); still running: %d",
		launched, len(left))
}

// chromeCommandsWithProfile returns the command lines of processes whose
// command contains profile. It never signals a process. A line that does not
// contain this profile is ignored, so another person's Chrome is not counted.
// The wide process listing is used so a long command line is not cut before
// the profile. A symlinked path prefix is matched in both forms, because the
// command line may carry either.
func chromeCommandsWithProfile(t *testing.T, profile string) []string {
	t.Helper()
	needles := profileNeedles(profile)
	out, err := exec.Command("ps", "axww", "-o", "command=").Output()
	require.NoError(t, err, "ps")
	var own []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		for _, needle := range needles {
			if strings.Contains(line, needle) {
				own = append(own, line)
				break
			}
		}
	}
	return own
}

// profileNeedles is profile plus the forms a command line may write for the
// same directory: the absolute path, the symlink-resolved path, and the
// /var and /private/var spellings of each other.
func profileNeedles(profile string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	add(profile)
	if abs, err := filepath.Abs(profile); err == nil {
		add(abs)
		switch {
		case strings.HasPrefix(abs, "/var/"):
			add("/private" + abs)
		case strings.HasPrefix(abs, "/private/var/"):
			add(strings.TrimPrefix(abs, "/private"))
		}
	}
	if resolved, err := filepath.EvalSymlinks(profile); err == nil {
		add(resolved)
	}
	return out
}
