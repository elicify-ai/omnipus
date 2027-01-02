package main

// Expected behaviour comes from the order for job 3 (Chief Architect, 2 January
// 2027, and his addendum of 11:18Z), never from the tool's own code.
//
// Every case runs the built tool against a throwaway repository with real git
// and go. Each test of that repository appends its name to a marker file, so
// "this test ran" is seen without asking the tool. Only the job runner
// ("heavy", or the slot runner) is a stand-in.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	toolBinary string
	goRootBin  string
)

func TestMain(m *testing.M) {
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "affected-tests-under-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	toolBinary = filepath.Join(dir, "affected-tests")
	build := exec.Command("go", "build", "-o", toolBinary, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, buildErr := build.CombinedOutput(); buildErr != nil {
		fmt.Fprintf(os.Stderr, "the tool does not build: %v\n%s", buildErr, out)
		return 1
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	goRootBin = filepath.Join(strings.TrimSpace(string(root)), "bin")
	return m.Run()
}

// repo is a throwaway repository on a work branch, with the release branch at
// its first commit.
type repo struct {
	t                         *testing.T
	dir, stubs, marks, jobLog string
}

const prologue = `package %s

import (
	"os"
	"testing"
)

func mark(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile(os.Getenv("MARKS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(t.Name() + "\n"); err != nil {
		t.Fatal(err)
	}
}
`

const libA = `package a

type Conf struct{ N int }

const Step = 1

var Limit = 3

func Add(a, b int) int { return a + b }

func Sub(a, b int) int { return a - b }
`

const testsA = `
func TestAdd(t *testing.T) {
	mark(t)
	if Add(1, 2) != 3 {
		t.Fatal("add")
	}
}

func TestSub(t *testing.T) {
	mark(t)
	if Sub(3, 2) != 1 {
		t.Fatal("sub")
	}
}

func TestConf(t *testing.T) {
	mark(t)
	_ = Conf{N: 1}
}

func TestStep(t *testing.T) {
	mark(t)
	_ = Step
}

func TestLimit(t *testing.T) {
	mark(t)
	_ = Limit
}

func TestNothingNamed(t *testing.T) {
	mark(t)
}
`

const libB = `package b

func Double(n int) int { return n * 2 }
`

const testsB = `
func TestDouble(t *testing.T) {
	mark(t)
	if Double(2) != 4 {
		t.Fatal("double")
	}
}
`

func newRepo(t *testing.T) *repo {
	t.Helper()
	root := t.TempDir()
	r := &repo{t: t, dir: filepath.Join(root, "repo"), stubs: filepath.Join(root, "stubs"),
		marks: filepath.Join(root, "marks"), jobLog: filepath.Join(root, "jobs")}
	r.mkdir(r.dir)
	r.mkdir(r.stubs)
	r.heavy(`exec "$@"`)
	r.write("go.mod", "module x.invalid/t\n\ngo 1.22\n")
	r.write("pkg/a/a.go", libA)
	r.write("pkg/a/a_test.go", fmt.Sprintf(prologue, "a")+testsA)
	r.write("pkg/b/b.go", libB)
	r.write("pkg/b/b_test.go", fmt.Sprintf(prologue, "b")+testsB)
	r.git("init", "-q", "-b", "work")
	r.commit("base")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	return r
}

func (r *repo) mkdir(dir string) {
	r.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) write(name, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(name))
	r.mkdir(filepath.Dir(full))
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// edit replaces text that must be there, so that no case silently changes nothing.
func (r *repo) edit(name, old, replacement string) {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.dir, filepath.FromSlash(name)))
	if err != nil {
		r.t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		r.t.Fatalf("%s holds no %q", name, old)
	}
	r.write(name, strings.Replace(string(data), old, replacement, 1))
}

// heavy installs the stand-in. It notes each call, then does what body says.
func (r *repo) heavy(body string) {
	r.t.Helper()
	script := "#!/bin/sh\necho call >> \"" + r.jobLog + "\"\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(r.stubs, "heavy"), []byte(script), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) env(extra ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		switch name {
		case "PATH", "OMNIPUS_SLOT_RUNNER", "GOFLAGS", "GOWORK", "MARKS":
		default:
			env = append(env, v)
		}
	}
	env = append(env, "GOWORK=off", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "MARKS="+r.marks)
	return append(env, extra...)
}

func (r *repo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir, cmd.Env = r.dir, r.env("PATH="+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *repo) commit(message string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", message)
}

// path has the go tool and git, and "heavy" only when withHeavy is true.
func (r *repo) path(withHeavy bool) string {
	path := goRootBin + ":/usr/bin:/bin"
	if withHeavy {
		path = r.stubs + ":" + path
	}
	return path
}

func (r *repo) execute(cmd *exec.Cmd, env []string) (int, string) {
	r.t.Helper()
	cmd.Dir, cmd.Env = r.dir, env
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		r.t.Fatalf("the tool did not start: %v", err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func (r *repo) tool(args ...string) (int, string) {
	r.t.Helper()
	return r.execute(exec.Command(toolBinary, args...), r.env("PATH="+r.path(true)))
}

func (r *repo) lines(file string) []string {
	r.t.Helper()
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Fields(string(data))
}

// ran lists the tests of the throwaway repository that really ran.
func (r *repo) ran() []string {
	got := r.lines(r.marks)
	slices.Sort(got)
	return got
}

// listed is the test names that "-print" shows, one indented name per line.
func listed(output string) []string {
	found := regexp.MustCompile(`(?m)^\s+(Test\w+)\s*$`).FindAllStringSubmatch(output, -1)
	names := make([]string, 0, len(found))
	for _, m := range found {
		names = append(names, m[1])
	}
	slices.Sort(names)
	return names
}

var passedWord = regexp.MustCompile(`(?i)\bpassed\b`)

func wantExit(t *testing.T, code, want int, output string) {
	t.Helper()
	if code != want {
		t.Fatalf("exit %d, want %d\n%s", code, want, output)
	}
}

func wantNames(t *testing.T, got []string, output string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tests %v, want %v\n%s", got, want, output)
	}
}

func wantText(t *testing.T, output, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(output) {
		t.Fatalf("the output does not match %q\n%s", pattern, output)
	}
}

// "If it finds none, it says so clearly and never reports that as passed; give
// this case its own exit code" (3).
func TestNothingFoundIsExit3AndNeverPassed(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*repo)
	}{
		{"nothing changed", func(*repo) {}},
		{"a file that is no code", func(r *repo) { r.write("notes.txt", "x\n") }},
		{"a new function no test names", func(r *repo) { r.write("pkg/a/new.go", "package a\n\nfunc Unnamed() {}\n") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			c.change(r)
			code, out := r.tool()
			wantExit(t, code, 3, out)
			wantText(t, out, `(?i)\bno tests?\b`)
			if passedWord.MatchString(out) {
				t.Fatalf("finding nothing is reported as passed\n%s", out)
			}
			wantNames(t, r.ran(), out)
		})
	}
}

// "Go: new and changed tests, plus tests in the same package that name a changed
// function, type, constant or variable."
func TestAChangedNamePicksTheTestsThatNameIt(t *testing.T) {
	for _, c := range []struct{ name, old, replacement, want string }{
		{"function", "return a + b", "return b + a", "TestAdd"},
		{"type", "struct{ N int }", "struct{ N, M int }", "TestConf"},
		{"constant", "const Step = 1", "const Step = 2", "TestStep"},
		{"variable", "var Limit = 3", "var Limit = 4", "TestLimit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.edit("pkg/a/a.go", c.old, c.replacement)
			code, out := r.tool()
			wantExit(t, code, 0, out)
			wantNames(t, r.ran(), out, c.want)
			// "It first says how many tests it picked, per package."
			wantText(t, out, `(?m)pkg/a\b.*\b1\b`)
		})
	}
}

// "New and changed tests" are picked, whether or not they name a changed thing.
func TestNewAndChangedTestsArePicked(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a_test.go", "func TestNothingNamed(t *testing.T) {\n\tmark(t)",
		"func TestNothingNamed(t *testing.T) {\n\tmark(t)\n\tt.Log(\"changed\")")
	r.write("pkg/b/new_test.go", "package b\n\nimport \"testing\"\n\nfunc TestFresh(t *testing.T) { mark(t) }\n")
	code, out := r.tool()
	wantExit(t, code, 0, out)
	wantNames(t, r.ran(), out, "TestNothingNamed", "TestFresh")
}

// "includes uncommitted and untracked changes"
func TestCommittedStagedUncommittedAndUntrackedChangesCount(t *testing.T) {
	change := func(r *repo) { r.edit("pkg/a/a.go", "return a + b", "return b + a") }
	for _, c := range []struct {
		name  string
		apply func(*repo)
		want  string
	}{
		{"committed", func(r *repo) { change(r); r.commit("change") }, "TestAdd"},
		{"staged", func(r *repo) { change(r); r.git("add", "-A") }, "TestAdd"},
		{"uncommitted", change, "TestAdd"},
		{"untracked", func(r *repo) {
			r.write("pkg/b/u_test.go", "package b\n\nimport \"testing\"\n\nfunc TestUntracked(t *testing.T) {}\n")
		}, "TestUntracked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			c.apply(r)
			code, out := r.tool("-print")
			wantExit(t, code, 0, out)
			wantNames(t, listed(out), out, c.want)
		})
	}
}

// "It compares with the release branch (merge base with origin/release/v0.1.1)":
// what landed on the release branch since the work branch left it is not mine.
func TestWhatTheReleaseBranchGotSinceIsNotMine(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "-q", "-b", "elsewhere")
	r.edit("pkg/b/b.go", "n * 2", "n + n")
	r.commit("somebody else's landing")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	r.git("checkout", "-q", "work")
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	r.commit("mine")
	code, out := r.tool("-print")
	wantExit(t, code, 0, out)
	wantNames(t, listed(out), out, "TestAdd")
}

// "Deleted symbols and renamed files count as changed."
func TestADeletedFunctionCountsAsChanged(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "func Sub(a, b int) int { return a - b }\n", "")
	code, out := r.tool("-print")
	wantExit(t, code, 0, out)
	wantNames(t, listed(out), out, "TestSub")
	// The test still names it, so the package no longer compiles: red.
	code, out = r.tool()
	wantExit(t, code, 1, out)
}

func TestARenamedFileCountsAsChanged(t *testing.T) {
	for _, c := range []struct {
		name   string
		commit bool
	}{{"committed", true}, {"staged only", false}} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.git("mv", "pkg/b/b.go", "pkg/b/moved.go")
			if c.commit {
				r.commit("rename")
			}
			code, out := r.tool()
			wantExit(t, code, 0, out)
			wantNames(t, r.ran(), out, "TestDouble")
		})
	}
}

// "All packages in one job, each with its own exit code; the whole is red if one
// is red." The red package comes first, so the other one must run after it.
func TestOneRedPackageIsRedAndTheOthersStillRun(t *testing.T) {
	for _, c := range []struct {
		name, broken string
		ran          []string
	}{
		{"a failing test", "return a", []string{"TestAdd", "TestDouble"}},
		{"does not compile", "return missing", []string{"TestDouble"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.edit("pkg/a/a.go", "return a + b", c.broken)
			r.edit("pkg/b/b.go", "n * 2", "n + n")
			code, out := r.tool()
			wantExit(t, code, 1, out)
			wantNames(t, r.ran(), out, c.ran...)
			wantText(t, out, `exit [1-9]\d* for \./pkg/a\b`)
			wantText(t, out, `exit 0 for \./pkg/b\b`)
			if calls := r.lines(r.jobLog); len(calls) != 1 {
				t.Fatalf("%d jobs for two packages, want one\n%s", len(calls), out)
			}
		})
	}
}

// Each package counts with its own exit code: a red one stays red even when the
// runner that carried the job says 0.
func TestARedPackageStaysRedWhenTheRunnerSaysZero(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return a")
	r.edit("pkg/b/b.go", "n * 2", "n + n")
	r.heavy("\"$@\"\nexit 0")
	code, out := r.tool()
	wantExit(t, code, 1, out)
	wantNames(t, r.ran(), out, "TestAdd", "TestDouble")
	if passedWord.MatchString(strings.ReplaceAll(out, "--- PASS", "")) {
		t.Fatalf("a red package is reported as passed\n%s", out)
	}
}

// Only skipped tests prove nothing.
func TestOnlySkippedTestsAreNotAPass(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a_test.go", "mark(t)\n\t_ = Limit", "t.Skip(\"not here\")\n\t_ = Limit")
	r.commit("the test skips")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	r.edit("pkg/a/a.go", "var Limit = 3", "var Limit = 4")
	code, out := r.tool()
	if code == 0 || passedWord.MatchString(out) {
		t.Fatalf("exit %d, only skipped tests are reported as a pass\n%s", code, out)
	}
}

// Chief Architect: the last line also says how many Go tests were skipped.
func TestTheLastLineCountsTheSkippedTests(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a_test.go", "mark(t)\n\t_ = Limit", "t.Skip(\"not here\")\n\t_ = Limit")
	r.commit("the test skips")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	r.edit("pkg/a/a.go", "var Limit = 3", "var Limit = 4")
	code, out := r.tool()
	wantExit(t, code, 0, out)
	wantNames(t, r.ran(), out, "TestAdd")
	wantText(t, finalLine(out), `^affected-tests: PASSED, 1 tests ran, 1 skipped\b`)
}

// "A way to only print and not run."
func TestPrintRunsNothing(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return a")
	code, out := r.tool("-print")
	wantExit(t, code, 0, out)
	wantNames(t, listed(out), out, "TestAdd")
	wantNames(t, r.ran(), out)
	if calls := r.lines(r.jobLog); len(calls) != 0 {
		t.Fatalf("-print started %d jobs\n%s", len(calls), out)
	}
}

// "Build tags goolm,stdjson."
func TestTheTestsAreBuiltWithBothTags(t *testing.T) {
	r := newRepo(t)
	r.write("pkg/b/tagged_test.go",
		"//go:build goolm && stdjson\n\npackage b\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) { mark(t) }\n")
	code, out := r.tool()
	wantExit(t, code, 0, out)
	wantNames(t, r.ran(), out, "TestTagged")
}

// "runs them through plain heavy (on the Mac ... through the slot runner)";
// without either it stops and runs nothing.
func TestWithoutHeavyAndWithoutASlotRunnerItStops(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	code, out := r.execute(exec.Command(toolBinary), r.env("PATH="+r.path(false)))
	// not 0 (a pass) and not 1 (a red test): there is no result.
	wantExit(t, code, 2, out)
	wantText(t, out, `OMNIPUS_SLOT_RUNNER`)
	wantNames(t, r.ran(), out)
}

func TestWithoutHeavyTheNamedSlotRunnerRunsTheJob(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	// It is called as: <script> <lane> <log file> <command...>.
	runner := filepath.Join(r.stubs, "slot.sh")
	script := "#!/bin/bash\necho call >> \"" + r.jobLog + "\"\nshift\nlog=$1\nshift\n\"$@\" > \"$log\" 2>&1\n"
	if err := os.WriteFile(runner, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out := r.execute(exec.Command(toolBinary), r.env("PATH="+r.path(false), "OMNIPUS_SLOT_RUNNER="+runner))
	wantExit(t, code, 0, out)
	wantNames(t, r.ran(), out, "TestAdd")
	if calls := r.lines(r.jobLog); len(calls) != 1 {
		t.Fatalf("%d calls of the slot runner, want one\n%s", len(calls), out)
	}
}

// Chief Architect, 11:18Z: no result is not "red". Exit 75 of the runner means
// that the command ran, but its result could not be brought back or confirmed.
// So even a job that reported green parts gives exit 2, "no result, run it again".
func TestExit75IsNoResultNotRed(t *testing.T) {
	for _, where := range []string{"pod", "mac"} {
		t.Run(where, func(t *testing.T) {
			r := newRepo(t)
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
			const body = "\"$@\"\nexit 75"
			var code int
			var out string
			if where == "pod" {
				r.heavy(body)
				code, out = r.tool()
			} else {
				code, out = r.slotRunner(body)
			}
			wantNames(t, r.ran(), out, "TestAdd")
			wantExit(t, code, 2, out)
			wantText(t, out, `(?i)no result, run it again`)
			if strings.Contains(out, "affected-tests: PASSED") || redWord.MatchString(out) {
				t.Fatalf("a result that could not be brought back or confirmed is given a verdict\n%s", out)
			}
		})
	}
}

// Any other runner that ends without the tests having run is never a pass.
func TestARunnerThatRanNothingIsNeverAPass(t *testing.T) {
	for _, body := range []string{"echo refused; exit 0", "echo refused; exit 9"} {
		t.Run(body, func(t *testing.T) {
			r := newRepo(t)
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
			r.heavy(body)
			code, out := r.tool()
			if code == 0 || passedWord.MatchString(out) {
				t.Fatalf("exit %d: nothing ran, and it is reported as a pass\n%s", code, out)
			}
		})
	}
}

// A job that ends badly after green tests is not green either.
func TestAFailingRunnerAfterGreenTestsIsNotAPass(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	r.heavy("\"$@\"\nexit 9")
	code, out := r.tool()
	wantExit(t, code, 1, out)
	wantNames(t, r.ran(), out, "TestAdd")
}

func TestAnUnknownBaseStops(t *testing.T) {
	r := newRepo(t)
	code, out := r.tool("-base", "no-such-branch")
	wantExit(t, code, 2, out)
	if passedWord.MatchString(out) {
		t.Fatalf("no comparison was made, yet passed\n%s", out)
	}
}

// "Say plainly in its help what it cannot see: effects on other packages only
// show up in the full run."
func TestTheHelpSaysWhatItCannotSee(t *testing.T) {
	r := newRepo(t)
	code, out := r.tool("-h")
	wantExit(t, code, 0, out)
	wantText(t, out, `(?is)cannot see.*other\s+(go\s+)?packages.*full\s+run`)
}

// The script people start keeps the tool's exit codes ("go run" would not).
func TestTheShellScriptKeepsTheExitCodes(t *testing.T) {
	r := newRepo(t)
	for _, name := range []string{"affected-tests.sh", "affectedtests/main.go", "affectedtests/pick.go",
		"affectedtests/run.go", "affectedtests/screens.go"} {
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		r.write("scripts/"+name, string(data))
	}
	r.commit("the tool")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	start := func() (int, string) {
		return r.execute(exec.Command("/bin/bash", "scripts/affected-tests.sh"), r.env("PATH="+r.path(true)))
	}
	code, out := start()
	wantExit(t, code, 3, out)
	r.heavy("exit 75")
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	code, out = start()
	wantExit(t, code, 2, out)
}

// Screens. Chief Architect, 11:18Z (option B): "only changed test files and
// tests that import a changed file directly, and the output says that tests
// further away only run in the full run."

const summaryOfAll = `printf ' Test Files  %s passed (%s)\n      Tests  %s passed (%s)\n' $# $# $# $#`

// screenRepo adds screen files to the release state, and stand-ins for vitest.
func screenRepo(t *testing.T) (*repo, string) {
	t.Helper()
	r := newRepo(t)
	r.write("src/lib/price.ts", "export const price = 1\n")
	r.write("src/lib/cart.ts", "import { price } from './price'\nexport const total = price\n")
	r.write("src/lib/price.test.ts", "import { price } from './price'\n")
	r.write("src/screens/shop.test.tsx", "import { price } from '@/lib/price'\n")
	r.write("src/lib/cart.test.ts", "import { total } from './cart'\n")
	r.write("src/lib/other.ts", "export const other = 1\n")
	r.write("src/lib/other.test.ts", "import { other } from './other'\n")
	r.write(".gitignore", "node_modules/\n")
	r.commit("screens")
	r.git("update-ref", "refs/remotes/origin/release/v0.1.1", "HEAD")
	r.write("node_modules/.bin/vitest", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.dir, "node_modules", ".bin", "vitest"), 0o755); err != nil {
		t.Fatal(err)
	}
	ran := r.marks + "-screens"
	r.vitest(ran, summaryOfAll)
	return r, ran
}

// vitest installs the stand-in for "npx vitest run <files>": it notes the files.
func (r *repo) vitest(ran, then string) {
	r.t.Helper()
	script := "#!/bin/sh\nshift 2\nprintf '%s\\n' \"$@\" >> \"" + ran + "\"\n" + then + "\n"
	if err := os.WriteFile(filepath.Join(r.stubs, "npx"), []byte(script), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) screensRan(file string) []string {
	got := r.lines(file)
	slices.Sort(got)
	return got
}

func TestOnlyDirectImportersOfAChangedScreenFileRun(t *testing.T) {
	r, ran := screenRepo(t)
	r.edit("src/lib/price.ts", "price = 1", "price = 2")
	code, out := r.tool()
	wantExit(t, code, 0, out)
	// cart.test.ts reaches price.ts only through cart.ts; other.test.ts not at all.
	wantNames(t, r.screensRan(ran), out, "src/lib/price.test.ts", "src/screens/shop.test.tsx")
	wantText(t, out, `(?i)further\s+away.*full\s+run`)
}

func TestAChangedScreenTestFileRunsItself(t *testing.T) {
	r, ran := screenRepo(t)
	r.edit("src/lib/other.test.ts", "'./other'", "'./other' // changed")
	r.write("src/lib/fresh.test.ts", "export {}\n") // untracked
	code, out := r.tool()
	wantExit(t, code, 0, out)
	wantNames(t, r.screensRan(ran), out, "src/lib/fresh.test.ts", "src/lib/other.test.ts")
}

// "Deleted symbols and renamed files count as changed."
func TestADeletedOrRenamedScreenFilePicksTheTestsThatStillNameIt(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{{"deleted", []string{"rm", "-q", "src/lib/price.ts"}}, {"renamed", []string{"mv", "src/lib/price.ts", "src/lib/cost.ts"}}} {
		t.Run(c.name, func(t *testing.T) {
			r, ran := screenRepo(t)
			r.git(c.args...)
			code, out := r.tool()
			wantExit(t, code, 0, out)
			wantNames(t, r.screensRan(ran), out, "src/lib/price.test.ts", "src/screens/shop.test.tsx")
		})
	}
}

func TestAScreenFileNoTestImportsIsNothingFound(t *testing.T) {
	r, ran := screenRepo(t)
	r.write("src/lib/lonely.ts", "export const lonely = 1\n")
	code, out := r.tool()
	wantExit(t, code, 3, out)
	wantNames(t, r.screensRan(ran), out)
	if passedWord.MatchString(out) {
		t.Fatalf("finding nothing is reported as passed\n%s", out)
	}
}

func TestARedScreenRunMakesTheWholeRedAndGoStillRuns(t *testing.T) {
	r, ran := screenRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	r.edit("src/lib/price.ts", "price = 1", "price = 2")
	r.vitest(ran, `printf ' Test Files  1 failed | 1 passed (2)\n      Tests  1 failed | 1 passed (2)\n'; exit 1`)
	code, out := r.tool()
	wantExit(t, code, 1, out)
	wantNames(t, r.ran(), out, "TestAdd")
	wantText(t, out, `exit 0 for \./pkg/a\b`)
	wantText(t, out, `exit 1 for screens`)
}

// Files that were picked and did not run are never a pass.
func TestScreenTestsThatDidNotRunAreNotAPass(t *testing.T) {
	for _, c := range []struct{ name, says string }{
		{"no test files found", `echo 'No test files found, exiting with code 0'`},
		{"fewer files than picked", `printf ' Test Files  1 passed (1)\n      Tests  3 passed (3)\n'`},
		{"says nothing", `:`},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, ran := screenRepo(t)
			r.edit("src/lib/price.ts", "price = 1", "price = 2")
			r.vitest(ran, c.says)
			code, out := r.tool()
			if code == 0 || strings.Contains(out, "affected-tests: PASSED") {
				t.Fatalf("exit %d: picked screen tests did not run, and it is a pass\n%s", code, out)
			}
		})
	}
}

// Code review F2: a picked screen test file, or one test in it, that was skipped
// is never PASSED.
func TestSkippedScreenTestsAreNeverPassed(t *testing.T) {
	for _, c := range []struct{ name, files, tests string }{
		{"one file skipped", "1 passed | 1 skipped (2)", "3 passed | 4 skipped (7)"},
		{"one test skipped", "2 passed (2)", "3 passed | 1 skipped (4)"},
		{"every test skipped", "2 skipped (2)", "4 skipped (4)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, ran := screenRepo(t)
			r.edit("src/lib/price.ts", "price = 1", "price = 2")
			r.vitest(ran, fmt.Sprintf(`printf ' Test Files  %s\n      Tests  %s\n'`, c.files, c.tests))
			code, out := r.tool()
			if code == 0 || strings.Contains(out, "affected-tests: PASSED") {
				t.Fatalf("exit %d: a skipped screen test is reported as a pass\n%s", code, out)
			}
		})
	}
}

var redWord = regexp.MustCompile(`\bRED\b`)

// slotRunner stands in for the Mac's slot runner: body's output is the job log.
func (r *repo) slotRunner(body string) (int, string) {
	r.t.Helper()
	runner := filepath.Join(r.stubs, "slot.sh")
	script := "#!/bin/bash\nshift\nlog=$1\nshift\n{ " + body + "; } > \"$log\" 2>&1\n"
	if err := os.WriteFile(runner, []byte(script), 0o755); err != nil {
		r.t.Fatal(err)
	}
	return r.execute(exec.Command(toolBinary), r.env("PATH="+r.path(false), "OMNIPUS_SLOT_RUNNER="+runner))
}

// Code review F3: a job that ended before any part reported gives "no result"
// and exit 2, on a pod and on the Mac, whatever the exit code of the runner.
func TestAJobThatReportedNothingIsNoResult(t *testing.T) {
	change := map[string]func(*testing.T) *repo{
		"go": func(t *testing.T) *repo {
			r := newRepo(t)
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
			return r
		},
		"screens": func(t *testing.T) *repo {
			r, _ := screenRepo(t)
			r.edit("src/lib/price.ts", "price = 1", "price = 2")
			return r
		},
	}
	for _, what := range []string{"go", "screens"} {
		for _, exit := range []int{0, 1, 2, 9, 75} {
			for _, where := range []string{"pod", "mac"} {
				t.Run(fmt.Sprintf("%s/%s/exit %d", what, where, exit), func(t *testing.T) {
					r := change[what](t)
					body := fmt.Sprintf("echo refused; exit %d", exit)
					var code int
					var out string
					if where == "pod" {
						r.heavy(body)
						code, out = r.tool()
					} else {
						code, out = r.slotRunner(body)
					}
					wantExit(t, code, 2, out)
					wantText(t, out, `(?i)\bno result\b`)
					if strings.Contains(out, "affected-tests: PASSED") || redWord.MatchString(out) {
						t.Fatalf("a job that reported nothing is given a verdict\n%s", out)
					}
				})
			}
		}
	}
}

// Code review F5: files nobody looked at are named. The exit code stays.
func TestFilesNobodyLookedAtAreNamed(t *testing.T) {
	r := newRepo(t)
	r.edit("pkg/a/a.go", "return a + b", "return b + a")
	r.write("notes.txt", "x\n")
	r.write("pkg/a/data.json", "{}\n")
	code, out := r.tool()
	wantExit(t, code, 0, out)
	wantText(t, out, `\bnotes\.txt\b`)
	wantText(t, out, `\bpkg/a/data\.json\b`)
}

var noTestWords = regexp.MustCompile(`(?i)\bno tests?\b|\bwithout (a )?tests?\b|\buntested\b|\bnot tested\b|\bnothing tested\b|\b0 tests\b`)

func finalLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	return lines[len(lines)-1]
}

// Code review F5: the final line says that a changed package or screen had no
// test. The exit code stays, and the line stays quiet when all had one.
func TestTheFinalLineSaysWhatHadNoTest(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*repo)
		says   bool
	}{
		{"a changed package without a test", func(r *repo) {
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
			r.write("pkg/c/c.go", "package c\n\nfunc Unnamed() {}\n")
		}, true},
		{"a changed screen file without a test", func(r *repo) {
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
			r.write("src/lib/lonely.ts", "export const lonely = 1\n")
		}, true},
		{"everything changed had a test", func(r *repo) {
			r.edit("pkg/a/a.go", "return a + b", "return b + a")
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			c.change(r)
			code, out := r.tool()
			wantExit(t, code, 0, out)
			last := finalLine(out)
			if !strings.HasPrefix(last, "affected-tests: PASSED") {
				t.Fatalf("the last line is not the verdict: %q\n%s", last, out)
			}
			if noTestWords.MatchString(last) != c.says {
				t.Fatalf("final line %q: says something had no test = %v, want %v", last, !c.says, c.says)
			}
		})
	}
}
