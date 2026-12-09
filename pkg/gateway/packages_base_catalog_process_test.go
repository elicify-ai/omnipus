package gateway

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const baseCatalogChildEnv = "OMNIPUS_T14_CATALOG_CHILD"

// The serial T14 parent resets this before installing its cleanup guard. Only
// successful real child execution may set it; an absent executor must fail.
var baseCatalogChildVerified bool

// Source-derived witnesses, not captured product values: nine product leaves,
// nineteen instrument leaves, the parent and its instrument container. Ruling
// 215's process-isolation approval requires all of them, including under -race.
var baseCatalogChildPassNames = []string{
	"TestBaseCatalogT14",
	"TestBaseCatalogT14/contract_instrument",
	"TestBaseCatalogT14/contract_instrument/complete_spec_example_round_trips",
	"TestBaseCatalogT14/contract_instrument/reject_unknown_root",
	"TestBaseCatalogT14/contract_instrument/reject_unknown_scopes",
	"TestBaseCatalogT14/contract_instrument/reject_unknown_kinds",
	"TestBaseCatalogT14/contract_instrument/reject_unknown_items",
	"TestBaseCatalogT14/contract_instrument/reject_unknown_options",
	"TestBaseCatalogT14/contract_instrument/reject_missing_scopes",
	"TestBaseCatalogT14/contract_instrument/reject_null_scopes",
	"TestBaseCatalogT14/contract_instrument/reject_missing_kinds",
	"TestBaseCatalogT14/contract_instrument/reject_null_kinds",
	"TestBaseCatalogT14/contract_instrument/reject_missing_items",
	"TestBaseCatalogT14/contract_instrument/reject_null_items",
	"TestBaseCatalogT14/contract_instrument/reject_missing_options",
	"TestBaseCatalogT14/contract_instrument/reject_null_options",
	"TestBaseCatalogT14/contract_instrument/reject_missing_scopes_scope",
	"TestBaseCatalogT14/contract_instrument/reject_missing_kinds_label_one",
	"TestBaseCatalogT14/contract_instrument/reject_missing_items_requires",
	"TestBaseCatalogT14/contract_instrument/reject_missing_options_owner_kinds",
	"TestBaseCatalogT14/contract_instrument/reject_invalid_scope_enum",
	"TestBaseCatalogT14/registered_get_strict_nonnull_catalog_not_stub",
	"TestBaseCatalogT14/post_is_405",
	"TestBaseCatalogT14/no_token_is_401",
	"TestBaseCatalogT14/agents_excluded_and_folded_name_then_id_order",
	"TestBaseCatalogT14/requires_real_assigned_skills_and_connectors_only",
	"TestBaseCatalogT14/registered_root_owned_and_blank_label_rows",
	"TestBaseCatalogT14/catalog_failure_is_whole_500",
	"TestBaseCatalogT14/dependencies_failure_is_whole_500",
	"TestBaseCatalogT14/history_unavailable_options_unticked_and_everything_defaults",
}

func baseCatalogRunIsolated(t *testing.T) {
	t.Helper()
	// A process-safety budget, not a product response-time assertion. Bound
	// a stuck child and honor cancellation of its parent test's context.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBaseCatalogT14$", "-test.v", "-test.count=1")
	// Same compiled executable means the same build tags/race instrumentation.
	// Preserve OMNIPUS_CUT_CHECK and all other parent environment settings.
	cmd.Env = append(os.Environ(), baseCatalogChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("T14 isolated child output:\n%s", out)
		}
	})
	require.NoError(t, baseCatalogChildError(out, err, ctx.Err()), "the isolated child must execute every unchanged T14 assertion")
	baseCatalogChildVerified = true
	t.Logf("T14 isolated child receipt checked: %d PASS witnesses", len(baseCatalogChildPassNames))
}

func baseCatalogChildError(out []byte, runErr, contextErr error) error {
	if contextErr != nil {
		return fmt.Errorf("T14 child deadline/cancellation: %w", contextErr)
	}
	if runErr != nil {
		return fmt.Errorf("T14 child command failed: %w", runErr)
	}
	passed := make([]string, 0, len(baseCatalogChildPassNames))
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "---" {
			continue
		}
		switch fields[1] {
		case "SKIP:", "FAIL:":
			return fmt.Errorf("T14 child must not skip or fail: %s", strings.TrimSpace(line))
		case "PASS:":
			passed = append(passed, fields[2])
		}
	}
	if len(passed) != 30 || len(baseCatalogChildPassNames) != 30 {
		return fmt.Errorf("T14 child PASS witnesses: got %d, want 30 (28 leaves, parent, instrument container)", len(passed))
	}
	expected := append([]string(nil), baseCatalogChildPassNames...)
	sort.Strings(expected)
	sort.Strings(passed)
	if strings.Join(passed, "\n") != strings.Join(expected, "\n") {
		return fmt.Errorf("T14 child PASS witnesses differ: got %v, want %v", passed, expected)
	}
	return nil
}

func TestBaseCatalogT14ChildReceipt(t *testing.T) {
	// Instrument controls test only the child-output verifier. Product tests
	// still execute in the real child through the unchanged HTTP boundary.
	require.Len(t, baseCatalogChildPassNames, 30, "source inventory: 28 leaves plus parent and container")
	var output strings.Builder
	for _, name := range baseCatalogChildPassNames {
		fmt.Fprintf(&output, "--- PASS: %s (0.00s)\n", name)
	}
	good := output.String()
	leaf := "--- PASS: TestBaseCatalogT14/post_is_405 (0.00s)\n"
	for _, tc := range []struct {
		name, out, want string
		runErr, ctxErr  error
	}{
		{name: "all_exact_witnesses", out: good},
		{name: "zero_tests", out: "testing: warning: no tests to run\nPASS\n", want: "PASS witnesses"},
		{name: "missing_leaf", out: strings.Replace(good, leaf, "", 1), want: "PASS witnesses"},
		{name: "duplicate_leaf", out: strings.Replace(good, "TestBaseCatalogT14/post_is_405", "TestBaseCatalogT14/no_token_is_401", 1), want: "PASS witnesses"},
		{name: "unexpected_leaf", out: strings.Replace(good, "TestBaseCatalogT14/post_is_405", "TestBaseCatalogT14/invented", 1), want: "PASS witnesses"},
		{name: "extra_pass", out: good + leaf, want: "PASS witnesses"},
		{name: "skip", out: good + "--- SKIP: TestBaseCatalogT14/hidden (0.00s)\n", want: "must not skip or fail"},
		{name: "fail", out: good + "--- FAIL: TestBaseCatalogT14/hidden (0.00s)\n", want: "must not skip or fail"},
		{name: "nonzero_exit", out: good, runErr: errors.New("exit status 1"), want: "child command failed"},
		{name: "timeout", out: good, ctxErr: context.DeadlineExceeded, want: "child deadline/cancellation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := baseCatalogChildError([]byte(tc.out), tc.runErr, tc.ctxErr)
			if tc.want == "" {
				require.NoError(t, err, "complete child receipt")
			} else {
				require.ErrorContains(t, err, tc.want, "bad child receipt must fail")
			}
		})
	}
}
