//go:build linux || darwin

package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): the guard's reading
// of core.worktree compared with git's on many generated settings files. Whatever
// a file holds, the guard must not allow a checkout that git would run in the
// record folder. The seed is fixed, so every run checks the same files.

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// randomSetting1979 returns text to append to a config file: half the time two
// parts of a name joined by a piece of unusual syntax, otherwise a mix of
// pieces of the config format.
func randomSetting1979(r *rand.Rand, record string) string {
	pick := func(from []string) string { return from[r.IntN(len(from))] }
	if r.IntN(2) == 0 {
		quote := pick([]string{"", "\""})
		middle := pick([]string{"", " ", "  ", "\t", "\r", "\r\r", "\\\n", "\"", "\\", "\\\\", "\\t", "\\n", "#", ";"})
		end := pick([]string{"\n", " \n", "\r\n", "\t# note\n", ""})
		return "[core]\n\tworktree = " + quote + "../a" + middle + "b" + quote + end
	}
	pieces := []string{
		"[core]", "[CORE]", "[core \"\"]", "[core \"x\"]", "[core.x]", "[x]", " ", "\t", "\n", "\n", "\n",
		"\r\n", "\r", "#", ";", "\"", "\\", "\\\n", "\\\"", "=", "worktree", "worktree = ", "worktree=",
		"Worktree =", "x = ", "../a", "b", "..", "/", "../../.git", record, "é", "\x00",
	}
	var b strings.Builder
	b.WriteString("[core]\n")
	for n := r.IntN(10) + 1; n > 0; n-- {
		b.WriteString(pick(pieces))
	}
	b.WriteString("\n")
	return b.String()
}

// randomSettings1979 compares count generated files.
func randomSettings1979(t *testing.T, seed uint64, count int) {
	t.Helper()
	f := newSettingFixture1979(t)
	record := filepath.Join(f.work, ".git")
	// What the generated values can name, from the project's git folder:
	// harmless folders, and links to the record under odd names.
	for _, folder := range []string{"ab", "sub"} {
		if err := os.Mkdir(filepath.Join(f.project, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a b", "a\tb", "a\rb", "a\nb"} {
		linkTo1979(t, record, filepath.Join(f.project, name))
	}
	config := filepath.Join(f.project, ".git", "config")
	original, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}

	r := rand.New(rand.NewPCG(seed, seed))
	allowed, reached, missed := 0, 0, 0
	var examples []string
	for range count {
		text := randomSetting1979(r, record)
		if err := os.WriteFile(config, append(append([]byte{}, original...), text...), 0o600); err != nil {
			t.Fatal(err)
		}
		d := f.guard.InspectExec(checkoutArgs1979("-C", f.project), f.work)
		if d.Allowed {
			allowed++
		}
		top, err := gitRaw1979(f.project, nil, "rev-parse", "--show-toplevel")
		if err != nil {
			continue // git rejects the file
		}
		resolved, err := filepath.EvalSymlinks(top)
		if err != nil || (resolved != record && !strings.HasPrefix(resolved, record+string(filepath.Separator))) {
			continue
		}
		reached++
		if d.Allowed {
			missed++
			if len(examples) < 5 {
				examples = append(examples, fmt.Sprintf("%q", text))
			}
		}
	}
	t.Logf("generated files %d: allowed %d; git's working tree in the record %d, of which allowed %d",
		count, allowed, reached, missed)
	if allowed == 0 || reached == 0 {
		t.Fatalf("instrument: the files must include allowed ones and ones git reads as the record (allowed %d, record %d)", allowed, reached)
	}
	if missed > 0 {
		t.Errorf("%d files were allowed while git's working tree is in the record, for example %s",
			missed, strings.Join(examples, " "))
	}
}

func TestGitGuard_1979_RandomSettings_NeverAllowTheRecord(t *testing.T) {
	randomSettings1979(t, 1979, 600)
}

// TestGitGuard_1979_RandomSettings_Long is a longer run of the same comparison,
// started with OMNIPUS_GITGUARD_LONG=1.
func TestGitGuard_1979_RandomSettings_Long(t *testing.T) {
	if os.Getenv("OMNIPUS_GITGUARD_LONG") == "" {
		t.Skip("long comparison: set OMNIPUS_GITGUARD_LONG=1 to run it")
	}
	randomSettings1979(t, 2979, 20000)
}
