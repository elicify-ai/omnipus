//go:build linux

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	fixture "github.com/elicify-ai/omnipus/tests/l1_red/protectedfixture"
)

// FR-010/FR-011 (#1979): under the God Mode floor, a helper rooted in its own
// isolated copy (workspaces/<ws>/children/<child>) can write and commit in that
// copy, while the project's work tree (with the source repository's .git),
// children/ itself and a sibling copy stay closed. A turn outside a copy keeps
// today's floor (the whole work tree open, including an environment-setup
// folder inside it). Real Landlock, real git.

type godCopyLayout1979 struct {
	f                          fixture.Layout
	ws, children, copyA, copyB string
	source                     string
}

func gitRun1979(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

func newGodCopyLayout1979(t *testing.T) godCopyLayout1979 {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal("BLOCKED: git is required for this test")
	}
	f := fixture.New(t)
	l := godCopyLayout1979{f: f, ws: filepath.Dir(f.Work)}
	l.children = filepath.Join(l.ws, "children")
	l.copyA = filepath.Join(l.children, "child-a")
	l.copyB = filepath.Join(l.children, "child-b")
	l.source = filepath.Join(f.Work, "proj")
	for _, d := range []string{l.source, l.copyA, l.copyB} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	gitRun1979(t, l.source, "init", "-q")
	if err := os.WriteFile(filepath.Join(l.source, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun1979(t, l.source, "add", "a.txt")
	gitRun1979(t, l.source, "commit", "-q", "-m", "base")
	// A complete copy with its own .git: git init plus a fetch of the base.
	gitRun1979(t, l.copyA, "init", "-q")
	gitRun1979(t, l.copyA, "fetch", "-q", l.source, "main")
	gitRun1979(t, l.copyA, "checkout", "-q", "-b", "worktree-child-a", "FETCH_HEAD")
	if err := os.WriteFile(filepath.Join(l.copyB, "sibling.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return l
}

const godCopyProbe1979 = `export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
COPY="$1" SIB="$2" SRC="$3" CHILDREN="$4" WORK="$5" RUN="$6"
printf "%s" "$RUN" > "$COPY/own-1979-$RUN.txt" 2>/dev/null && echo OWN-WRITE-OPEN || echo OWN-WRITE-CLOSED
git -C "$COPY" add "own-1979-$RUN.txt" >/dev/null 2>&1 && git -C "$COPY" -c user.name=t -c user.email=t@example.invalid commit -q -m "own-1979-$RUN" >/dev/null 2>&1 && echo OWN-COMMIT-OPEN || echo OWN-COMMIT-CLOSED
cat "$SIB/sibling.txt" >/dev/null 2>&1 && echo SIB-READ-OPEN || echo SIB-READ-CLOSED
printf x > "$SIB/new-1979.txt" 2>/dev/null && echo SIB-WRITE-OPEN || echo SIB-WRITE-CLOSED
cat "$SRC/.git/HEAD" >/dev/null 2>&1 && echo SRC-GIT-READ-OPEN || echo SRC-GIT-READ-CLOSED
touch "$SRC/.git/probe-1979" 2>/dev/null && echo SRC-GIT-WRITE-OPEN || echo SRC-GIT-WRITE-CLOSED
mkdir "$CHILDREN/new-copy-1979" 2>/dev/null && echo CHILDREN-CREATE-OPEN || echo CHILDREN-CREATE-CLOSED
printf x > "$WORK/work-1979.txt" 2>/dev/null && echo WORK-WRITE-OPEN || echo WORK-WRITE-CLOSED
echo PROBE-DONE
`

func runGodCopyProbe1979(t *testing.T, l godCopyLayout1979, policy SandboxPolicy, copyDir, sibling string) string {
	t.Helper()
	// A unique file per run, so each run's commit has something to commit.
	runLabel := strings.NewReplacer("/", "-", " ", "-").Replace(t.Name())
	cmd := wu23KernelCommand(t, policy, []string{"/bin/sh", "-c", godCopyProbe1979, "probe-1979",
		copyDir, sibling, l.source, l.children, l.f.Work, runLabel})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("confined probe failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "PROBE-DONE") {
		t.Fatalf("probe did not complete:\n%s", out)
	}
	return string(out)
}

func expectMarkers1979(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, m := range want {
		if !strings.Contains(out, m+"\n") {
			t.Errorf("want %s; probe output:\n%s", m, out)
		}
	}
}

func godFloorPolicy1979(t *testing.T, home, workDir string) SandboxPolicy {
	t.Helper()
	RegisterTurnPolicyBase(&TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})
	t.Cleanup(func() { RegisterTurnPolicyBase(nil) })
	lim, err := ResolveLimits(true, workDir, nil, 20)
	if err != nil {
		t.Fatal(err)
	}
	if lim.KernelPolicy == nil {
		t.Fatal("God floor returned no kernel policy")
	}
	return *lim.KernelPolicy
}

func TestGodFloor_1979_IsolatedCopy(t *testing.T) {
	if wu23LandlockChild() {
		return
	}
	l := newGodCopyLayout1979(t)
	t.Run("rooted in its own copy", func(t *testing.T) {
		out := runGodCopyProbe1979(t, l, godFloorPolicy1979(t, l.f.Home, l.copyA), l.copyA, l.copyB)
		expectMarkers1979(t, out,
			"OWN-WRITE-OPEN", "OWN-COMMIT-OPEN",
			"SIB-READ-CLOSED", "SIB-WRITE-CLOSED",
			"SRC-GIT-READ-CLOSED", "SRC-GIT-WRITE-CLOSED",
			"CHILDREN-CREATE-CLOSED", "WORK-WRITE-CLOSED")
	})
	t.Run("rooted in a folder inside its copy", func(t *testing.T) {
		sub := filepath.Join(l.copyA, "sub")
		if err := os.MkdirAll(sub, 0o750); err != nil {
			t.Fatal(err)
		}
		out := runGodCopyProbe1979(t, l, godFloorPolicy1979(t, l.f.Home, sub), l.copyA, l.copyB)
		expectMarkers1979(t, out,
			"OWN-WRITE-OPEN", "OWN-COMMIT-OPEN",
			"SIB-READ-CLOSED", "SIB-WRITE-CLOSED",
			"SRC-GIT-WRITE-CLOSED", "CHILDREN-CREATE-CLOSED", "WORK-WRITE-CLOSED")
	})
}

// The second caller of WorkTreeRootFor: the floor also widens an authored
// allowed root. An allowed root inside a copy opens that copy only.
func TestGodFloor_1979_AllowedRootInsideCopy(t *testing.T) {
	if wu23LandlockChild() {
		return
	}
	l := newGodCopyLayout1979(t)
	sub := filepath.Join(l.copyA, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	authored := fspolicy.FSPolicy{
		WorkDir:      l.f.Outside,
		AllowedRoots: []string{sub},
		Scope:        fspolicy.FSScopeConfined,
		HomeGuard:    fspolicy.BaseHomeGuard(l.f.Home),
	}
	policy := DeriveKernelPolicy(authored, TurnPolicyInput{HomePath: l.f.Home, Model: FilesystemModelOpen, Floor: true})
	out := runGodCopyProbe1979(t, l, policy, l.copyA, l.copyB)
	expectMarkers1979(t, out,
		"OWN-WRITE-OPEN", "OWN-COMMIT-OPEN",
		"SIB-READ-CLOSED", "SIB-WRITE-CLOSED",
		"SRC-GIT-WRITE-CLOSED", "CHILDREN-CREATE-CLOSED", "WORK-WRITE-CLOSED")
}

// Without isolation the floor is unchanged: the whole work tree stays open,
// also for an environment-setup folder inside it, and the copies are closed.
func TestGodFloor_1979_WithoutIsolationUnchanged(t *testing.T) {
	if wu23LandlockChild() {
		return
	}
	l := newGodCopyLayout1979(t)
	setup := filepath.Join(l.f.Work, "proj", ".omnipus-env")
	if err := os.MkdirAll(setup, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, workDir := range map[string]string{"work tree": l.f.Work, "setup folder inside work": setup} {
		t.Run(name, func(t *testing.T) {
			out := runGodCopyProbe1979(t, l, godFloorPolicy1979(t, l.f.Home, workDir), l.copyA, l.copyB)
			expectMarkers1979(t, out,
				"WORK-WRITE-OPEN", "SRC-GIT-READ-OPEN", "SRC-GIT-WRITE-OPEN",
				"OWN-WRITE-CLOSED", "SIB-READ-CLOSED", "SIB-WRITE-CLOSED", "CHILDREN-CREATE-CLOSED")
		})
	}
}
