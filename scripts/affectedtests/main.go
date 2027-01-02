// Command affectedtests finds the tests that a change affects and runs them in
// one job. Start it with scripts/affected-tests.sh; -h prints the full help.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	defaultBase = "origin/release/v0.1.1"
	buildTags   = "goolm,stdjson"

	exitPassed  = 0
	exitRed     = 1
	exitNoStart = 2
	exitNoTests = 3
)

const helpText = `affected-tests: find the tests a change affects, and run them in one job.

Usage: scripts/affected-tests.sh [-print] [-base <ref>]

  -print       only print what would run, run nothing
  -base <ref>  compare with the merge base of HEAD and this ref
               (default ` + defaultBase + `)

It looks at everything that differs from the merge base: commits, uncommitted
changes and untracked files. Deleted symbols and renamed files count as changed.

What it picks
  Go       new and changed tests, and the tests in the same package (folder)
           that name a changed function, method, type, constant or variable.
           A test whose helper in the test files changed counts as changed.
           Comments alone are no change. Build tags: ` + buildTags + `.
  Screens  changed vitest files, and vitest files that import or vi.mock a
           changed file under src, packages or tests directly: by relative
           path, by "@/", or through an index file that exports it. A test that
           still names a deleted or renamed file counts. It follows no chain:
           tests further away only run in the full run.
           A file that most tests import, like src/lib/api.ts, still means
           hundreds of test files; -print shows how many.

Where it runs
  1. "heavy", when it is on PATH (the pods).
  2. Otherwise the slot runner named by OMNIPUS_SLOT_RUNNER, the full path of a
     script that is called as: <script> <lane> <log file> <command...>.
  3. Neither: it stops. It never runs the tests outside a slot.

Exit codes
  0  every picked test ran, and none failed
  1  red: a test failed, a package did not compile, or a picked test did not run
  2  it could not do its work (git, a file that does not parse, no runner), or
     there is no result, run it again: the job ended before any part reported,
     or the runner could not bring back or confirm the result (its exit 75)
  3  no test was found, every one was skipped, or a picked screen test was
     skipped. This is NOT a pass.

What it cannot see
  - Effects on OTHER Go packages, and on screens that use the change through
    another file. They only show up in the full run.
  - Browser tests (*.spec.ts) and *.test.mjs files; run those by name.
  - Tests that reach the change without naming it, for example through another
    function of the package or an unchanged test helper.
  - Changes that no test can name: init functions, TestMain, and files that are
    neither Go nor screens (test data, templates, scripts, contracts).
  - Tests for another operating system or with other build tags; it lists them.
`

// errUsage stops the program after the flag package has printed the reason.
var errUsage = errors.New("usage")

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		if !errors.Is(err, errUsage) {
			fmt.Fprintf(os.Stderr, "affected-tests: STOP: %v\n", err)
		}
		code = exitNoStart
	}
	os.Exit(code)
}

func run(args []string) (int, error) {
	flags := flag.NewFlagSet("affected-tests", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), helpText) }
	onlyPrint := flags.Bool("print", false, "")
	base := flags.String("base", defaultBase, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitPassed, nil
		}
		return 0, errUsage
	}
	if flags.NArg() > 0 {
		return 0, fmt.Errorf("unexpected argument %q, see -h", flags.Arg(0))
	}

	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return 0, err
	}
	if err = os.Chdir(strings.TrimSuffix(top, "\n")); err != nil {
		return 0, err
	}
	p, err := makePlan(*base)
	if err != nil {
		return 0, err
	}
	p.print(*onlyPrint)
	if p.empty() {
		fmt.Println("affected-tests: NO TESTS FOUND. This is not a pass: nothing was tested.")
		return exitNoTests, nil
	}
	if *onlyPrint {
		return exitPassed, nil
	}
	return p.execute()
}

// change is one file that differs from the merge base.
type change struct {
	path    string // relative to the repository root, with slashes
	old     bool   // exists at the merge base
	current bool   // exists in the working tree
}

// goPick is what was picked in one Go package.
type goPick struct {
	dir      string   // "./pkg/x"
	tests    []string // sorted
	excluded []string // "TestX (file)": picked, but this build leaves the file out
}

type plan struct {
	baseRef, baseSHA string
	packages         []goPick
	screens          []string // changed screen files
	screenTests      []string // the vitest files to run for them, sorted
	untestedScreens  []string // changed screen files without such a test
	unnamed          []string // changes no test can name
	others           []string // changed files that are neither Go nor screens
}

func (p *plan) empty() bool { return p.testCount() == 0 && len(p.screenTests) == 0 }

func (p *plan) testCount() int {
	n := 0
	for _, g := range p.packages {
		n += len(g.tests)
	}
	return n
}

func makePlan(baseRef string) (*plan, error) {
	out, err := git("merge-base", baseRef, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("no merge base with %s (is it fetched?): %w", baseRef, err)
	}
	p := &plan{baseRef: baseRef, baseSHA: strings.TrimSpace(out)}
	changes, err := changedFiles(p.baseSHA)
	if err != nil {
		return nil, err
	}
	goDirs := map[string][]change{}
	for _, c := range changes {
		switch {
		case strings.HasSuffix(c.path, ".go") && inRootModule(path.Dir(c.path)):
			goDirs[path.Dir(c.path)] = append(goDirs[path.Dir(c.path)], c)
		case isScreenFile(c.path):
			p.screens = append(p.screens, c.path)
		default:
			p.others = append(p.others, c.path)
		}
	}
	if p.screenTests, p.untestedScreens, err = pickScreenTests(p.screens); err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(goDirs))
	for dir := range goDirs {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		pick, unnamed, err := pickGoTests(p.baseSHA, dir, goDirs[dir])
		if err != nil {
			return nil, err
		}
		p.packages = append(p.packages, pick)
		p.unnamed = append(p.unnamed, unnamed...)
	}
	return p, nil
}

// changedFiles lists what differs between the merge base and the working tree,
// untracked files included. A renamed file is a deleted and an added one.
func changedFiles(base string) ([]change, error) {
	out, err := git("diff", "-z", "--name-status", "--no-renames", base, "--")
	if err != nil {
		return nil, err
	}
	var changes []change
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if out == "" {
		fields = nil
	}
	if len(fields)%2 != 0 {
		return nil, fmt.Errorf("git diff gave an answer that cannot be read")
	}
	for i := 0; i < len(fields); i += 2 {
		changes = append(changes, change{path: fields[i+1], old: fields[i] != "A", current: fields[i] != "D"})
	}
	out, err = git("ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(out, "\x00") {
		if name == "" {
			continue
		}
		// "git rm --cached" leaves a file that is deleted and untracked at once.
		known := false
		for i := range changes {
			if changes[i].path == name {
				changes[i].current, known = true, true
			}
		}
		if !known {
			changes = append(changes, change{path: name, current: true})
		}
	}
	return changes, nil
}

// inRootModule is false for a folder the go tool ignores and for one that
// belongs to a nested module (its own go.mod).
func inRootModule(dir string) bool {
	if dir == "." {
		return true
	}
	for _, part := range strings.Split(dir, "/") {
		if part == "testdata" || part == "vendor" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return false
		}
	}
	for ; dir != "."; dir = path.Dir(dir) {
		if _, err := os.Stat(filepath.Join(filepath.FromSlash(dir), "go.mod")); err == nil {
			return false
		}
	}
	return true
}

func isScreenFile(name string) bool {
	top, _, _ := strings.Cut(name, "/")
	if top != "src" && top != "packages" && top != "tests" {
		return false
	}
	switch path.Ext(name) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".css", ".json", ".svg":
		return true
	}
	return false
}

func (p *plan) print(names bool) {
	fmt.Printf("affected-tests: compared with %s, merge base %.10s; uncommitted and untracked files count\n", p.baseRef, p.baseSHA)
	for _, g := range p.packages {
		fmt.Printf("  %s: %d tests", g.dir, len(g.tests))
		if len(g.tests) == 0 && len(g.excluded) == 0 {
			fmt.Print(" (changed, but no test of the package names what changed)")
		}
		fmt.Println()
		if names {
			for _, t := range g.tests {
				fmt.Printf("      %s\n", t)
			}
		}
		for _, t := range g.excluded {
			fmt.Printf("      not run here, other build tags or operating system: %s\n", t)
		}
	}
	if len(p.screens) > 0 {
		fmt.Printf("  screens: %d changed files, %d test files changed or import one directly\n", len(p.screens), len(p.screenTests))
		if names {
			for _, f := range p.screenTests {
				fmt.Printf("      %s\n", f)
			}
		}
		for _, f := range p.untestedScreens {
			fmt.Printf("      no test imports it directly: %s\n", f)
		}
		fmt.Println("      screen tests further away only run in the full run")
	}
	for _, u := range p.unnamed {
		fmt.Printf("  no test can name this change, only the full run covers it: %s\n", u)
	}
	for _, f := range p.others {
		fmt.Printf("  not looked at, neither Go nor screens: %s\n", f)
	}
	fmt.Printf("affected-tests: picked %d Go tests and %d screen test files.%s Effects on other packages and screens only show up in the full run.\n",
		p.testCount(), len(p.screenTests), p.untested())
}

// untested says for the last line which changes have no test in this run.
func (p *plan) untested() string {
	packages := 0
	for _, g := range p.packages {
		if len(g.tests) == 0 {
			packages++
		}
	}
	if packages+len(p.untestedScreens)+len(p.others) == 0 {
		return ""
	}
	return fmt.Sprintf(" NO TEST for %d changed Go packages, %d changed screen files and %d other changed files, named above.",
		packages, len(p.untestedScreens), len(p.others))
}

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
