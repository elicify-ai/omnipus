package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

const versionQuestionLogText = "did not answer the version question in time"

// answerVersionAfter lets a version question take delay(program) on the
// simulated clock of a synctest bubble and counts the questions.
func answerVersionAfter(t *testing.T, delay func(program string) time.Duration) *int {
	t.Helper()
	asked := 0
	previous := answerVersionQuestion
	answerVersionQuestion = func(ctx context.Context, program string) (string, error) {
		asked++
		select {
		case <-time.After(delay(program)):
			return "Google Chrome for Testing 151.0.7922.77\n", nil
		case <-ctx.Done():
			// On the simulated clock the limit of the whole search can end at the
			// same instant. Let everything due now run before the answer.
			synctest.Wait()
			return "", ctx.Err()
		}
	}
	t.Cleanup(func() { answerVersionQuestion = previous })
	return &asked
}

// startForUserAgent runs one real browser start up to the launch and returns
// the User-Agent switch Chrome would have been started with ("" for none).
func startForUserAgent(t *testing.T, ctx context.Context, cfg BrowserConfig) (userAgent string, launched bool) {
	t.Helper()
	m := &BrowserManager{cfg: cfg}
	flight := newStartupCohort()
	leave, ok := flight.join(ctx)
	require.True(t, ok)
	defer leave()
	m.runLocalStartup(flight, cfg, func(_ context.Context, _ string, launch pipeLaunchConfig) (*pipeLaunchResult, error) {
		launched = true
		for _, arg := range launch.args {
			if value, found := strings.CutPrefix(arg, "--user-agent="); found {
				userAgent = value
			}
		}
		return nil, errors.New("the test ends the start here")
	})
	return userAgent, launched
}

func versionQuestionLog(t *testing.T) func() int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "browser.log")
	require.NoError(t, logger.EnableFileLogging(path))
	t.Cleanup(logger.DisableFileLogging)
	return func() int {
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		return strings.Count(string(content), versionQuestionLogText)
	}
}

// A Chrome that starts for the first time may need far longer than a few
// seconds to answer. Wherever it comes from, the start waits for the answer.
func TestVersionQuestion_LateFirstAnswerIsUsed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are found through the POSIX executable bit")
	}
	for _, source := range []string{"exec_path", "packaged", "trusted PATH"} {
		t.Run(source, func(t *testing.T) {
			cfg := newExecPathTestConfig(t, t.TempDir())
			cfg.Headless = true
			withPackageChromeRoot(t, filepath.Join(t.TempDir(), "none"))
			t.Setenv("PATH", t.TempDir())
			t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "")
			var chrome string
			switch source {
			case "exec_path":
				chrome = fakeChromeBinary(t)
				cfg.ExecPath = chrome
			case "packaged":
				root := t.TempDir()
				chrome, _ = seedPackageChrome(t, root, true)
				withPackageChromeRoot(t, root)
			case "trusted PATH":
				bin := t.TempDir()
				chrome = filepath.Join(bin, "google-chrome")
				writeExecutable(t, chrome, "#!/bin/sh\nexit 0\n")
				t.Setenv("PATH", bin)
				cfg.TrustPathChrome = true
			}
			t.Cleanup(func() { chromeMajorCache.Delete(chrome) })
			logged := versionQuestionLog(t)
			synctest.Test(t, func(t *testing.T) {
				delay := 25 * time.Second
				answerVersionAfter(t, func(string) time.Duration { return delay })
				userAgent, launched := startForUserAgent(t, t.Context(), cfg)
				require.True(t, launched)
				require.Contains(t, userAgent, "Chrome/151.0.0.0")
			})
			require.Zero(t, logged())
		})
	}
}

// Programs on PATH that hang share one limit. After it the managed Chrome is
// used, as after any other PATH candidate that does not work.
func TestVersionQuestion_HangingPATHCandidatesDoNotAddUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are found through the POSIX executable bit")
	}
	root := t.TempDir()
	cfg := newExecPathTestConfig(t, root)
	cfg.TrustPathChrome = true
	withPackageChromeRoot(t, filepath.Join(root, "none"))
	bin := t.TempDir()
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium"} {
		writeExecutable(t, filepath.Join(bin, name), "#!/bin/sh\nexit 0\n")
	}
	t.Setenv("PATH", bin)
	t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "")
	platform, noManaged := cftPlatform()
	var managed string
	if noManaged == nil {
		managed = seedManagedBinary(t, installRootFor(cfg), platform)
	}
	synctest.Test(t, func(t *testing.T) {
		asked := answerVersionAfter(t, func(program string) time.Duration {
			if filepath.Dir(program) == bin {
				return time.Hour
			}
			return time.Second
		})
		begin := time.Now()
		got, err := (&execPathCaches{}).resolve(t.Context(), cfg)
		if noManaged != nil {
			// Linux on arm64 has no managed Chrome: the search ends there, after the same limit.
			require.EqualError(t, err, noManaged.Error())
			require.Equal(t, 90*time.Second, time.Since(begin))
			require.Equal(t, 1, *asked, "nothing more is started from PATH once the limit is used up")
			return
		}
		require.NoError(t, err)
		require.Equal(t, managed, got)
		require.Equal(t, 91*time.Second, time.Since(begin))
		require.Equal(t, 2, *asked, "nothing more is started from PATH once the limit is used up")
	})
}

// No answer within the limit starts Chrome without the override, says so once
// and is not remembered: the next start asks again.
func TestVersionQuestion_TimeLimitIsLoggedAndNotRemembered(t *testing.T) {
	cfg := newExecPathTestConfig(t, t.TempDir())
	cfg.Headless = true
	cfg.ExecPath = fakeChromeBinary(t)
	t.Cleanup(func() { chromeMajorCache.Delete(cfg.ExecPath) })
	logged := versionQuestionLog(t)
	synctest.Test(t, func(t *testing.T) {
		delay := time.Hour
		asked := answerVersionAfter(t, func(string) time.Duration { return delay })
		begin := time.Now()
		userAgent, launched := startForUserAgent(t, t.Context(), cfg)
		require.True(t, launched, "an unknown version never stops the start")
		require.Empty(t, userAgent)
		require.Equal(t, 90*time.Second, time.Since(begin))
		require.Equal(t, 1, logged())

		delay = time.Second
		userAgent, _ = startForUserAgent(t, t.Context(), cfg)
		require.Contains(t, userAgent, "Chrome/151.0.0.0")
		require.Equal(t, 2, *asked)

		_, _ = startForUserAgent(t, t.Context(), cfg)
		require.Equal(t, 2, *asked, "a known version is remembered")
	})
	require.Equal(t, 1, logged())
}

// Stopping ends the wait at once, launches nothing and leaves no verdict.
func TestVersionQuestion_StopEndsTheWait(t *testing.T) {
	cfg := newExecPathTestConfig(t, t.TempDir())
	cfg.Headless = true
	cfg.ExecPath = fakeChromeBinary(t)
	t.Cleanup(func() { chromeMajorCache.Delete(cfg.ExecPath) })
	logged := versionQuestionLog(t)
	synctest.Test(t, func(t *testing.T) {
		delay := time.Hour
		answerVersionAfter(t, func(string) time.Duration { return delay })
		ctx, stop := context.WithCancel(t.Context())
		time.AfterFunc(3*time.Second, stop)
		begin := time.Now()
		_, launched := startForUserAgent(t, ctx, cfg)
		require.False(t, launched)
		require.Equal(t, 3*time.Second, time.Since(begin))

		delay = time.Second
		userAgent, _ := startForUserAgent(t, t.Context(), cfg)
		require.Contains(t, userAgent, "Chrome/151.0.0.0")
	})
	require.Zero(t, logged())
}

// The same with a real process whose child keeps the output open.
func TestVersionQuestion_StopEndsARealProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stand-in")
	}
	chrome := filepath.Join(t.TempDir(), "chrome")
	writeExecutable(t, chrome, "#!/bin/sh\nsleep 20 &\n: > \"$0.asked\"\nwait\necho 'Chrome 151.0.0.0'\n")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	answer := make(chan string, 1)
	go func() { answer <- chromeMajorVersion(ctx, chrome) }()
	require.Eventually(t, func() bool { _, err := os.Stat(chrome + ".asked"); return err == nil }, 15*time.Second, 10*time.Millisecond)
	stop()
	select {
	case major := <-answer:
		require.Empty(t, major)
	case <-time.After(8 * time.Second):
		t.Fatal("the stopped question still waits for the child of the stopped script")
	}
	_, remembered := chromeMajorCache.Load(chrome)
	require.False(t, remembered)
}

// A Chrome that really is broken is not waited for, and the start says why.
func TestVersionQuestion_BrokenChromeIsStillReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stand-in")
	}
	logged := versionQuestionLog(t)
	cfg := newExecPathTestConfig(t, t.TempDir())
	cfg.Headless = true
	cfg.ExecPath = filepath.Join(t.TempDir(), "chrome")
	writeExecutable(t, cfg.ExecPath, "#!/bin/sh\necho asked >> \"$0.asked\"\nexit 3\n")
	t.Cleanup(func() { chromeMajorCache.Delete(cfg.ExecPath) })
	begin := time.Now()
	for range 2 {
		m := &BrowserManager{cfg: cfg}
		m.mu.Lock()
		err := m.ensureStartedContext(context.Background())
		m.mu.Unlock()
		require.ErrorContains(t, err, "failed to launch managed Chrome")
		require.ErrorContains(t, err, "exit status 3")
	}
	require.Less(t, time.Since(begin), 30*time.Second, "a broken Chrome is never waited out")
	require.Zero(t, logged(), "a broken Chrome is not a slow one")
	asked, err := os.ReadFile(cfg.ExecPath + ".asked")
	require.NoError(t, err)
	require.Equal(t, 3, strings.Count(string(asked), "asked"), "one version question, then one launch per start")
}
