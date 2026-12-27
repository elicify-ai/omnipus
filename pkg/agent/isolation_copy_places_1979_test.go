// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979, #1050 (delegation-isolated-workspace-spec.md, User Story 7): a
// helper's installs go into places of its own, kept under the data folder and
// keyed by its copy's work folder (installed programs and document cache), and
// those places are removed with the copy.
//
//   - A clean removal of the copy removes its places.
//   - A copy that stays keeps its places.
//   - A sibling helper's places stay.
//   - When the places cannot be removed because an install still runs, the
//     hand-back is the same as after a clean removal, the helper's result
//     reaches the parent and one log line says what happened.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	places1979RemovedWait = 5 * time.Second
	places1979Busy        = "installation target is busy"
)

// places1979 is one copy's own places, with a file in each.
type places1979 struct {
	key     string
	program string // a file standing for an installed program
	page    string // a file in the document cache
}

// places1979Make creates the places of copyDir and checks that both are listed.
func places1979Make(t *testing.T, home, copyDir string) places1979 {
	t.Helper()
	if err := environmentsetup.EnsureBaseFolders(home); err != nil {
		t.Fatalf("setup: base folders: %v", err)
	}
	key, err := environmentsetup.WorkdirKey(home, copyDir)
	if err != nil {
		t.Fatalf("setup: key of the copy: %v", err)
	}
	dirs, err := environmentsetup.WorkdirPlaces(home, copyDir)
	if err != nil {
		t.Fatalf("setup: places of the copy: %v", err)
	}
	cache, err := environmentsetup.EnsureDocumentCache(home, copyDir)
	if err != nil {
		t.Fatalf("setup: document cache: %v", err)
	}
	p := places1979{
		key:     key,
		program: filepath.Join(dirs.Env, "bin", "places1979-tool"),
		page:    filepath.Join(cache, "places1979-page"),
	}
	for _, file := range []string{p.program, p.page} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("places1979"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if left := p.listed(t, home); len(left) != 2 {
		t.Fatalf("instrument: places listed after setup = %v; want the installed programs and the document cache", left)
	}
	return p
}

// listed returns those of the two places that still exist.
func (p places1979) listed(t *testing.T, home string) []string {
	t.Helper()
	left, err := environmentsetup.RemainingWorkdirPlaces(home, p.key)
	if err != nil {
		t.Fatalf("list the places of %s: %v", p.key, err)
	}
	return left
}

func (p places1979) wantRemoved(t *testing.T, home, whose string) {
	t.Helper()
	w1hWaitFor(t, places1979RemovedWait, "the places are removed", func() bool { return len(p.listed(t, home)) == 0 })
	if left := p.listed(t, home); len(left) != 0 {
		t.Errorf("%s: places left behind after the copy was removed: %v", whose, left)
	}
}

func (p places1979) wantKept(t *testing.T, home, whose string) {
	t.Helper()
	if left := p.listed(t, home); len(left) != 2 {
		t.Errorf("%s: places listed = %v; want the installed programs and the document cache", whose, left)
	}
	for _, file := range []string{p.program, p.page} {
		if _, err := os.Lstat(file); err != nil {
			t.Errorf("%s: %s is gone: %v", whose, file, err)
		}
	}
}

func places1979WantGone(t *testing.T, copyDir string) {
	t.Helper()
	if _, err := os.Lstat(copyDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy folder %s is left behind (%v)", copyDir, err)
	}
}

func places1979WantThere(t *testing.T, copyDir string) {
	t.Helper()
	if _, err := os.Lstat(copyDir); err != nil {
		t.Errorf("the copy folder %s is gone: %v", copyDir, err)
	}
}

// places1979Home is a fresh data folder with the project work/proj.
func places1979Home(t *testing.T) (string, string) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	return home, wsDir
}

// places1979Copy makes a bound copy of work/proj for childID, with its places.
func places1979Copy(t *testing.T, home, wsDir, childID string) (session.IsolationCopy, places1979) {
	t.Helper()
	proj := filepath.Join(wsDir, "work", "proj")
	base := iso1979Git(t, proj, "rev-parse", "HEAD")
	copyDir := isolationCopyDir(home, "ws-1", childID)
	branch := gitevidence.ChildCopyBranch(childID)
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
		t.Fatalf("setup: create the copy: %v", err)
	}
	at := time.Now()
	c := session.IsolationCopy{
		Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
		BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-places1979", At: at},
	}
	return c, places1979Make(t, home, copyDir)
}

// places1979CountRemovals counts the calls of the places removal.
func places1979CountRemovals(t *testing.T) *atomic.Int32 {
	t.Helper()
	calls := new(atomic.Int32)
	orig := isolationRemoveCopyPlaces
	isolationRemoveCopyPlaces = func(home, key string) error {
		calls.Add(1)
		return orig(home, key)
	}
	t.Cleanup(func() { isolationRemoveCopyPlaces = orig })
	return calls
}

// places1979HoldInstall starts an install into copyDir's places and leaves it
// running until the test ends.
func places1979HoldInstall(t *testing.T, home, copyDir string) {
	t.Helper()
	target, err := environmentsetup.BeginInstall(home, copyDir, environmentsetup.ScopeWorkspace)
	if err != nil {
		t.Fatalf("setup: start an install: %v", err)
	}
	t.Cleanup(func() { _ = target.Abort() })
	_, err = environmentsetup.BeginInstall(home, copyDir, environmentsetup.ScopeWorkspace)
	if !errors.Is(err, environmentsetup.ErrInstallRunning) {
		t.Fatalf("instrument: a second install = %v; want it refused as already running", err)
	}
}

// places1979Log records INFO and above in a file and returns its reader.
func places1979Log(t *testing.T) func() string {
	t.Helper()
	const marker = "places1979 log capture marker"
	path := filepath.Join(t.TempDir(), "log.jsonl")
	level := logger.GetLevel()
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("instrument: log file: %v", err)
	}
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })
	logger.SetLevel(logger.INFO)
	logger.InfoCF("test", marker, nil)
	return func() string {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), marker) {
			t.Fatalf("instrument: the log capture recorded nothing: %v", err)
		}
		return string(data)
	}
}

// places1979WantOneBusyLine wants exactly one log line about the removal that a
// running install refused.
func places1979WantOneBusyLine(t *testing.T, log func() string) {
	t.Helper()
	count := func() int {
		n := 0
		for _, line := range strings.Split(log(), "\n") {
			if strings.Contains(line, places1979Busy) {
				n++
			}
		}
		return n
	}
	w1hWaitFor(t, places1979RemovedWait, "the log line is written", func() bool { return count() > 0 })
	if n := count(); n != 1 {
		t.Errorf("log lines saying that the places could not be removed = %d; want one", n)
	}
}

// places1979AwaitRemovedNotice waits until the parent is told that the copy was
// removed.
func places1979AwaitRemovedNotice(t *testing.T, f *geRow17Fixture) {
	t.Helper()
	efWait(t, "the parent is told that the copy was removed", 20*time.Second, func() bool {
		return strings.Contains(efInboxText(t, f.al, f.steerer), efRemovedClaim)
	})
}

func TestIsolationCopyPlaces1979_CleanEndRemovesThem(t *testing.T) {
	t.Run("removal step", func(t *testing.T) {
		home, wsDir := places1979Home(t)
		c, places := places1979Copy(t, home, wsDir, "session-places-clean")
		calls := places1979CountRemovals(t)

		res := settleIsolationCopyGuarded(context.Background(), c, wsDir, nil)

		if !res.removed {
			t.Fatalf("control: an unchanged copy is removed; got %+v", res)
		}
		places1979WantGone(t, c.Path)
		places.wantRemoved(t, home, "the helper")
		if calls.Load() == 0 {
			t.Errorf("the places removal was never called")
		}
	})

	t.Run("at the helper's run end", func(t *testing.T) {
		f := geRow17Loop(t)
		r := efStart(t, f, "")
		places := places1979Make(t, f.home, r.copyDir)

		r.finish(t)

		places1979AwaitRemovedNotice(t, f)
		places1979WantGone(t, r.copyDir)
		places.wantRemoved(t, f.home, "the helper")
	})
}

func TestIsolationCopyPlaces1979_KeptCopyKeepsThem(t *testing.T) {
	t.Run("changed copy is handed over", func(t *testing.T) {
		home, wsDir := places1979Home(t)
		c, places := places1979Copy(t, home, wsDir, "session-places-changed")
		if err := os.WriteFile(filepath.Join(c.Path, "new-places1979.txt"), []byte("work"), 0o644); err != nil {
			t.Fatal(err)
		}
		calls := places1979CountRemovals(t)

		res := settleIsolationCopyGuarded(context.Background(), c, wsDir, nil)

		if res.removed || res.changed == nil || !*res.changed {
			t.Fatalf("control: a changed copy is handed over and stays; got %+v", res)
		}
		places1979WantThere(t, c.Path)
		places.wantKept(t, home, "the helper")
		if n := calls.Load(); n != 0 {
			t.Errorf("the places removal was called %d times for a copy that stays", n)
		}
	})

	t.Run("removal withheld", func(t *testing.T) {
		home, wsDir := places1979Home(t)
		c, places := places1979Copy(t, home, wsDir, "session-places-withheld")
		calls := places1979CountRemovals(t)

		res := settleIsolationCopyGuarded(context.Background(), c, wsDir, func() bool { return false })

		if res.removed || !res.withheld {
			t.Fatalf("control: the removal is withheld; got %+v", res)
		}
		places1979WantThere(t, c.Path)
		places.wantKept(t, home, "the helper")
		if n := calls.Load(); n != 0 {
			t.Errorf("the places removal was called %d times for a copy that stays", n)
		}
	})

	t.Run("at the helper's run end", func(t *testing.T) {
		calls := places1979CountRemovals(t)
		f := geRow17Loop(t)
		r := efStart(t, f, "")
		places := places1979Make(t, f.home, r.copyDir)
		if err := os.WriteFile(filepath.Join(r.copyDir, "new-places1979.txt"), []byte("work"), 0o644); err != nil {
			t.Fatal(err)
		}

		if inbox := r.finish(t); strings.Contains(inbox, efRemovedClaim) {
			t.Errorf("control: a changed copy stays, but the parent is told it was removed: %s", inbox)
		}

		places1979WantThere(t, r.copyDir)
		places.wantKept(t, f.home, "the helper")
		if n := calls.Load(); n != 0 {
			t.Errorf("the places removal was called %d times for a copy that stays", n)
		}
	})
}

// The sibling's session id starts with the helper's: a removal that matches by
// name prefix, or that takes the whole workspace, would lose its places.
func TestIsolationCopyPlaces1979_SiblingPlacesStay(t *testing.T) {
	home, wsDir := places1979Home(t)
	c, places := places1979Copy(t, home, wsDir, "session-places-1")
	sibling, siblingPlaces := places1979Copy(t, home, wsDir, "session-places-10")

	res := settleIsolationCopyGuarded(context.Background(), c, wsDir, nil)

	if !res.removed {
		t.Fatalf("control: the helper's unchanged copy is removed; got %+v", res)
	}
	places.wantRemoved(t, home, "the helper")
	places1979WantThere(t, sibling.Path)
	siblingPlaces.wantKept(t, home, "the sibling")
}

func TestIsolationCopyPlaces1979_FailedRemovalRefusesNothing(t *testing.T) {
	t.Run("same hand-back as a clean removal", func(t *testing.T) {
		home, wsDir := places1979Home(t)
		clean, _ := places1979Copy(t, home, wsDir, "session-places-free")
		busy, places := places1979Copy(t, home, wsDir, "session-places-busy")
		places1979HoldInstall(t, home, busy.Path)
		want := settleIsolationCopyGuarded(context.Background(), clean, wsDir, nil)
		if !want.removed {
			t.Fatalf("control: an unchanged copy is removed; got %+v", want)
		}
		log := places1979Log(t)

		got := settleIsolationCopyGuarded(context.Background(), busy, wsDir, nil)

		if !reflect.DeepEqual(got, want) {
			t.Errorf("result with an install still running = %+v; want the same as a clean removal %+v", got, want)
		}
		if g, w := isolationEndLine("helper", busy, got), isolationEndLine("helper", clean, want); g != w {
			t.Errorf("hand-back sentence with an install still running = %q; want %q", g, w)
		}
		places1979WantGone(t, busy.Path)
		if _, err := os.Lstat(places.program); err != nil {
			t.Errorf("control: the installed programs stay while the install runs: %v", err)
		}
		places1979WantOneBusyLine(t, log)
	})

	t.Run("at the helper's run end", func(t *testing.T) {
		f := geRow17Loop(t)
		r := efStart(t, f, "")
		places := places1979Make(t, f.home, r.copyDir)
		places1979HoldInstall(t, f.home, r.copyDir)
		log := places1979Log(t)

		// The run completes and the helper's answer reaches the parent.
		r.finish(t)

		places1979AwaitRemovedNotice(t, f)
		places1979WantGone(t, r.copyDir)
		if _, err := os.Lstat(places.program); err != nil {
			t.Errorf("control: the installed programs stay while the install runs: %v", err)
		}
		places1979WantOneBusyLine(t, log)
	})
}
