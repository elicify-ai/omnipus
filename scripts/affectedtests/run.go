package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// jobScript runs inside the one job. Its arguments are: the build tags, then a
// package and a -run pattern for each package, then "--", then the vitest files.
// Each part prints its own exit code; the job is red when one of them is.
// A build runner never gets node_modules, so the job installs them there.
const jobScript = `
tags="$1"
shift
red=0
part() {
  echo "affected-tests: exit $2 for $1"
  [ "$2" -eq 0 ] || red=1
}
while [ "$1" != "--" ]; do
  echo "affected-tests: testing $1"
  CGO_ENABLED=0 go test -v -count=1 -p 1 -timeout 30m -tags "$tags" -run "$2" "$1"
  part "$1" "$?"
  shift 2
done
shift
if [ "$#" -gt 0 ]; then
  echo "affected-tests: testing screens"
  if [ -x node_modules/.bin/vitest ] || npm ci; then
    npx vitest run "$@"
    part screens "$?"
  else
    part screens 1
  fi
fi
exit "$red"
`

// runnerCommand puts the job into a slot. readLog is true when the runner
// writes the output into the log file itself instead of printing it.
func runnerCommand(logFile string, job []string) (cmd *exec.Cmd, readLog bool, err error) {
	if heavy, lookErr := exec.LookPath("heavy"); lookErr == nil {
		return exec.Command(heavy, job...), false, nil
	}
	script := os.Getenv("OMNIPUS_SLOT_RUNNER")
	if script == "" {
		return nil, false, errors.New("there is no \"heavy\" on PATH and OMNIPUS_SLOT_RUNNER is not set. " +
			"Set it to the full path of this machine's slot runner script, or use -print to only see the tests")
	}
	if _, statErr := os.Stat(script); statErr != nil {
		return nil, false, fmt.Errorf("OMNIPUS_SLOT_RUNNER: %w", statErr)
	}
	return exec.Command("bash", append([]string{script, "affected-tests", logFile}, job...)...), true, nil
}

// incomplete is the exit code of a runner that could not bring back or confirm
// the result of a job. The job itself only ends with 0 or 1.
const incomplete = 75

// execute runs the plan in one job and judges the result from what really ran.
func (p *plan) execute() (int, error) {
	job := []string{"bash", "-c", jobScript, "affected-tests", buildTags}
	for _, g := range p.packages {
		if len(g.tests) > 0 {
			job = append(job, g.dir, "^("+strings.Join(g.tests, "|")+")$")
		}
	}
	job = append(append(job, "--"), p.screenTests...)

	logDir, err := os.MkdirTemp("", "affected-tests-")
	if err != nil {
		return 0, err
	}
	logFile := filepath.Join(logDir, "job.log")
	cmd, readLog, err := runnerCommand(logFile, job)
	if err != nil {
		return 0, err
	}
	fmt.Printf("affected-tests: starting one job with %s; log: %s\n", filepath.Base(cmd.Path), logFile)

	var output bytes.Buffer
	if readLog {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	} else {
		file, createErr := os.Create(logFile)
		if createErr != nil {
			return 0, createErr
		}
		defer file.Close()
		// One writer for both streams: exec then copies them in one goroutine.
		all := io.MultiWriter(os.Stdout, file, &output)
		cmd.Stdout, cmd.Stderr = all, all
	}
	runErr := cmd.Run()
	var exit *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exit) {
		return 0, fmt.Errorf("the job could not be started: %w", runErr)
	}
	if readLog {
		text, readErr := os.ReadFile(logFile)
		if readErr != nil {
			return 0, fmt.Errorf("no result, run it again: the job ended with exit %d, and its log cannot be read: %w", cmd.ProcessState.ExitCode(), readErr)
		}
		output.Write(text)
		os.Stdout.Write(text)
	}
	code := cmd.ProcessState.ExitCode()
	if code == incomplete {
		return 0, fmt.Errorf("no result, run it again: the runner could not bring back or confirm the result (exit %d)", code)
	}
	if !partEnd.MatchString(output.String()) {
		return 0, fmt.Errorf("no result, run it again: the job ended with exit %d before any part reported", code)
	}
	return p.judge(output.String(), code), nil
}

var (
	partEnd    = regexp.MustCompile(`(?m)^affected-tests: exit (\d+) for (.+?)\r?$`)
	testStart  = regexp.MustCompile(`(?m)=== RUN   ([^\s/]+)\r?$`)
	testSkip   = regexp.MustCompile(`(?m)^--- SKIP: ([^\s/]+) `)
	colour     = regexp.MustCompile("\x1b\\[[0-9;]*m")
	vitestSum  = regexp.MustCompile(`(?m)^\s*Tests\s+(.*\S)\s*$`)
	vitestPass = regexp.MustCompile(`(\d+) passed`)
	vitestSkip = regexp.MustCompile(`\d+ (?:skipped|todo)`)
	// "Test Files  1 failed | 2 passed (3)": the last number is all of them.
	vitestFiles = regexp.MustCompile(`(?m)^\s*Test Files\s.*\((\d+)\)\s*$`)
)

// judge prints one line per part and returns the exit code of the whole. Green
// needs more than exit codes: every picked test must have started.
func (p *plan) judge(output string, jobExit int) int {
	output = colour.ReplaceAllString(output, "")
	parts := map[string]int{}    // exit code of each part
	texts := map[string]string{} // what each part printed
	from := 0
	for _, m := range partEnd.FindAllStringSubmatchIndex(output, -1) {
		name := output[m[4]:m[5]]
		code, err := strconv.Atoi(output[m[2]:m[3]])
		if err != nil {
			code = exitRed
		}
		parts[name], texts[name] = code, output[from:m[0]]
		from = m[1]
	}

	fmt.Println("affected-tests: RESULT")
	red, skippedScreens, reallyRan, skippedGo := false, false, 0, 0
	for _, g := range p.packages {
		if len(g.tests) == 0 {
			fmt.Printf("  %s: 0 tests, nothing tested\n", g.dir)
			continue
		}
		code, ended := parts[g.dir]
		if !ended {
			fmt.Printf("  %s: RED, the job ended before this package\n", g.dir)
			red = true
			continue
		}
		started := names(testStart, texts[g.dir])
		skipped := names(testSkip, texts[g.dir])
		var absent []string
		for _, t := range g.tests {
			if !started[t] {
				absent = append(absent, t)
			}
		}
		word := "ok"
		if code != 0 || len(absent) > 0 {
			word, red = "RED", true
		}
		fmt.Printf("  %s: %s, exit %d, %d picked, %d ran, %d skipped\n",
			g.dir, word, code, len(g.tests), len(started)-len(skipped), len(skipped))
		if len(absent) > 0 {
			fmt.Printf("      picked but never started: %s\n", strings.Join(absent, ", "))
		}
		reallyRan += len(started) - len(skipped)
		skippedGo += len(skipped)
	}
	if len(p.screenTests) > 0 {
		code, ended := parts["screens"]
		text := texts["screens"]
		sum := vitestSum.FindStringSubmatch(text)
		files := 0
		if n := vitestFiles.FindStringSubmatch(text); n != nil {
			files, _ = strconv.Atoi(n[1]) // only digits match
		}
		switch {
		case !ended:
			fmt.Println("  screens: RED, the job ended before the screens")
			red = true
		case code != 0 || sum == nil:
			fmt.Printf("  screens: RED, exit %d\n", code)
			red = true
		case files < len(p.screenTests):
			fmt.Printf("  screens: RED, %d test files picked, but only %d ran\n", len(p.screenTests), files)
			red = true
		default:
			// A file that was skipped whole has its tests in this line too.
			word := "ok"
			if vitestSkip.MatchString(sum[1]) {
				word, skippedScreens = "NOT COMPLETE", true
			}
			fmt.Printf("  screens: %s, exit 0, %d test files, tests: %s\n", word, files, sum[1])
			if n := vitestPass.FindStringSubmatch(sum[1]); n != nil {
				count, _ := strconv.Atoi(n[1]) // only digits match
				reallyRan += count
			}
		}
	}
	// A job can fail although every part was fine, for example in the runner.
	if jobExit != 0 && !red {
		fmt.Printf("  the job itself ended with exit %d\n", jobExit)
		red = true
	}
	switch {
	case red:
		fmt.Println("affected-tests: RED")
		return exitRed
	case reallyRan == 0:
		fmt.Println("affected-tests: NO TEST RAN. This is not a pass: nothing was tested.")
		return exitNoTests
	case skippedScreens:
		fmt.Println("affected-tests: NOT COMPLETE, picked screen tests were skipped. This is not a pass.")
		return exitNoTests
	}
	fmt.Printf("affected-tests: PASSED, %d tests ran, %d skipped.%s Effects on other packages and screens only show up in the full run.\n", reallyRan, skippedGo, p.untested())
	return exitPassed
}

// names returns the distinct first groups of all matches.
func names(re *regexp.Regexp, text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		out[m[1]] = true
	}
	return out
}
