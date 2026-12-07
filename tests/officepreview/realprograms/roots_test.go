package realprograms

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// Q61/R1 is the oracle. These are real Roots calls in isolated processes,
// with real environment reads and a synthetic on-disk list. The parent
// verifies fatal/skip/run separately; an expected child skip is never a PASS
// claim for the product test, and no parent test is skipped.
func TestRoots(t *testing.T) {
	if os.Getenv("OMNIPUS_TEST_ROOTS_CHILD") == "1" {
		rootsChild(t)
		return
	}
	for _, row := range []rootsCase{
		{name: "requested_root_set_runs_without_reading_list", renderer: true, rendererSet: true, job: "Office preview real programs", unreadable: true, outcome: "run"},
		{name: "requested_root_with_spaces_is_returned_unchanged", renderer: true, rendererSet: true, rootDir: "renderer root with spaces", job: "Office preview real programs", unreadable: true, outcome: "run"},
		{name: "local_missing_renderer_is_fatal", renderer: true, outcome: "fatal", message: "BLOCKED: real renderer fixture unavailable; set OMNIPUS_TEST_RENDERER_ROOT — required by office-preview T-02"},
		{name: "listed_top_level_hands_nested_test_to_named_job", renderer: true, listed: true, job: "Office preview real programs", outcome: "skip", message: `belongs to job "Office preview real programs"`},
		{name: "unlisted_name_is_fatal_not_a_prefix_or_column_one_match", renderer: true, job: "Office preview real programs", outcome: "fatal", message: "is not listed"},
		{name: "unreadable_list_is_fatal", renderer: true, job: "Office preview real programs", unreadable: true, outcome: "fatal", message: "cannot read real-program test list"},
		{name: "not_requested_returns_empty_root", job: "Office preview real programs", unreadable: true, outcome: "run"},
	} {
		t.Run(row.name, func(t *testing.T) { runRootsCase(t, row) })
	}
}

type rootsCase struct {
	name                  string
	renderer, rendererSet bool
	listed, unreadable    bool
	job, outcome, message string
	rootDir               string
}

func runRootsCase(t *testing.T, row rootsCase) {
	t.Helper()
	root := t.TempDir()
	list := filepath.Join(root, "scripts", "office-preview-real", "real-tests.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(list), 0700))
	if row.unreadable {
		// A directory cannot be read as a file, also on elevated CI accounts.
		require.NoError(t, os.Mkdir(list, 0700))
	} else {
		contents := "# no partial or first-column matches\nTestRoots TestOther\npkg/example TestRootsLonger\n"
		if row.listed {
			contents += "pkg/example TestRoots\n"
		}
		require.NoError(t, os.WriteFile(list, []byte(contents), 0600))
	}
	rendererRoot := ""
	if row.rendererSet {
		dir := "renderer-root"
		if row.rootDir != "" {
			dir = row.rootDir
		}
		rendererRoot = filepath.Join(root, dir)
	}
	self, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(self, "-test.v", "-test.count=1", "-test.run=^"+regexp.QuoteMeta("TestRoots")+"$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"OMNIPUS_TEST_ROOTS_CHILD=1",
		"OMNIPUS_TEST_ROOTS_WANT_RENDERER="+strconv.FormatBool(row.renderer),
		"OMNIPUS_TEST_RENDERER_ROOT="+rendererRoot,
		"OMNIPUS_OFFICE_REAL_TESTS_JOB="+row.job)
	output, runErr := cmd.CombinedOutput()
	text := string(output)
	t.Logf("Roots child outcome=%s:\n%s", row.outcome, text)
	if row.outcome == "fatal" {
		var exit *exec.ExitError
		require.ErrorAs(t, runErr, &exit)
		require.Equal(t, 1, exit.ExitCode())
		require.Contains(t, text, "--- FAIL: TestRoots/nested/roots (")
		require.NotContains(t, text, "--- SKIP:")
		require.NotContains(t, text, "ROOTS_RETURNED")
	} else {
		require.NoError(t, runErr, "%s", text)
		if row.outcome == "skip" {
			require.Contains(t, text, "--- SKIP: TestRoots/nested/roots (")
			require.NotContains(t, text, "ROOTS_RETURNED")
		} else {
			require.Contains(t, text, "ROOTS_RETURNED")
			require.NotContains(t, text, "--- SKIP:")
		}
	}
	if row.message != "" {
		require.Contains(t, text, row.message)
	}
}

func rootsChild(t *testing.T) {
	t.Helper()
	renderer := os.Getenv("OMNIPUS_TEST_ROOTS_WANT_RENDERER") == "true"
	t.Run("nested/roots", func(t *testing.T) {
		rendererRoot := Roots(t, renderer)
		wantRenderer := ""
		if renderer {
			wantRenderer = os.Getenv("OMNIPUS_TEST_RENDERER_ROOT")
		}
		require.Equal(t, wantRenderer, rendererRoot)
		fmt.Println("ROOTS_RETURNED")
	})
}
