package browser

// Unit tests for the locator contract (spec §10 order 8). No browser: every
// assertion here is about the rules a locator is judged by BEFORE any CDP call
// is issued, which is precisely the property the spec's dataset demands
// ("a validation error naming the field; no CDP call issued").

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/require"
)

func TestLocator_ConflictNamesBothFields(t *testing.T) {
	cases := []struct {
		name     string
		loc      Locator
		mustName []string
	}{
		{
			name:     "css and role",
			loc:      Locator{Selector: "button.confirm", Role: "button"},
			mustName: []string{"selector", "role"},
		},
		{
			name:     "text and name",
			loc:      Locator{Text: "Submit", Name: "Submit"},
			mustName: []string{"text", "name"},
		},
		{
			name:     "css and text and role and name",
			loc:      Locator{Selector: "div", Text: "Go", Role: "button", Name: "Go"},
			mustName: []string{"selector", "text", "role", "name"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateLocator("browser_click", tc.loc)
			if err == nil {
				t.Fatalf("two locator kinds must conflict, got no error for %+v", tc.loc)
			}
			var conflict *ErrLocatorConflict
			if !errors.As(err, &conflict) {
				t.Fatalf("want *ErrLocatorConflict, got %T: %v", err, err)
			}
			for _, f := range tc.mustName {
				if !strings.Contains(conflict.Error(), f) {
					t.Errorf("the conflict error must NAME every populated field; %q is missing from %q", f, conflict.Error())
				}
			}
			// It must never pick a winner: no wording that implies one of
			// the two was used.
			for _, banned := range []string{"ignored", "takes precedence", "using selector", "using role"} {
				if strings.Contains(strings.ToLower(conflict.Error()), banned) {
					t.Errorf("a conflict must never imply a winner; error says %q", conflict.Error())
				}
			}
		})
	}
}

// TestLocator_PerToolMatrix_Table asserts spec §3's per-tool matrix ROW BY
// ROW. The matrix is the whole justification for the Locator struct, so it is
// checked directly rather than inferred from a tool passing.
func TestLocator_PerToolMatrix_Table(t *testing.T) {
	// The shared check accepts every locator kind (FR-015). The tool table
	// gives browser_press_key L (including text), and browser_type L2: type's
	// text is the payload, so it still needs a field named another way.
	rows := []string{
		"browser_click", "browser_get_text", "browser_wait", "browser_hover",
		"browser_select_option", "browser_upload_file", "browser_type", "browser_press_key",
	}
	kinds := []Locator{
		{Selector: "#a"},
		{Text: "Submit"},
		{Role: "button", Name: "Submit"},
	}
	for _, tool := range rows {
		t.Run(tool, func(t *testing.T) {
			for _, kind := range kinds {
				if _, err := validateLocator(tool, kind); err != nil {
					t.Errorf("%s: the shared check must accept %v; got %v", tool, kind, err)
				}
			}
		})
	}

	t.Run("type text is a payload beside its selector", func(t *testing.T) {
		loc, err := parseLocatorArgs("browser_type", map[string]any{"text": "hello", "selector": "#field"}, false)
		require.NoError(t, err)
		require.Equal(t, Locator{Selector: "#field"}, loc,
			"the payload must not be treated as a second locator")
	})
	t.Run("press_key accepts text as its locator", func(t *testing.T) {
		loc, err := parseLocatorArgs("browser_press_key", map[string]any{"text": "Submit", "key": "Enter"}, true)
		require.NoError(t, err)
		require.Equal(t, Locator{Text: "Submit"}, loc,
			"the separate key payload must not consume the text locator")
	})
	t.Run("type without a field is refused by the tool before browser access", func(t *testing.T) {
		// No resolver: a missing-field call must be rejected at the tool's
		// entry, without ever resolving a browser or typing into a field.
		res := (&TypeTool{}).Execute(context.Background(), map[string]any{"text": "hello"})
		require.NotNil(t, res)
		require.True(t, res.IsError, "M-73 must be a refusal; got: %s", res.ForLLM)
		require.Equal(t, "browser_type: text is what gets typed. Name the field with selector, or role with name. Nothing was typed.", res.ForLLM)
	})
}

func TestLocator_NoLocatorIsAnError(t *testing.T) {
	if _, err := validateLocator("browser_click", Locator{}); err == nil {
		t.Fatal("an empty locator must be rejected, not treated as 'match anything'")
	}
}

func TestLocator_IndexValidatedBeforeAnyCDPCall(t *testing.T) {
	neg := -1
	zero := 0

	if _, err := validateLocator("browser_click", Locator{Role: "button", Name: "Go", Index: &neg}); err == nil {
		t.Error("index -1 must be rejected")
	} else if !strings.Contains(err.Error(), "index") {
		t.Errorf("the error must name the field; got %q", err.Error())
	}

	// FR-015 (spec line 270): "`index` MUST then pick one, for every kind of
	// locator." A CSS locator with an index is legal — the old refusal is the
	// opposite of the spec.
	if _, err := validateLocator("browser_click", Locator{Selector: "button", Index: &zero}); err != nil {
		t.Errorf("index 0 with a CSS selector is legal (FR-015); got %v", err)
	}

	if _, err := validateLocator("browser_click", Locator{Role: "button", Name: "Go", Index: &zero}); err != nil {
		t.Errorf("index 0 with role+name is legal; got %v", err)
	}
}

// findElements must reject an invalid locator without touching CDP. A
// cancelled turn stands in for "there is no browser here": if the search tried
// to talk to one, this would fail with a context error instead of the
// validation error. Moved from resolveTarget to the new search; the expected value is unchanged.
func TestFindElements_ValidationHappensBeforeCDP(t *testing.T) {
	mgr, err := NewBrowserManager(BrowserConfig{}, security.NewSSRFChecker(nil))
	require.NoError(t, err)

	turn, cancel := context.WithCancel(context.Background())
	cancel()
	c, stop := startTabCall(mgr, turn, context.Background(), time.Second)
	defer stop()

	_, done, err := findElements(c, "browser_click", Locator{Selector: "#a", Role: "button"}, lookToAct, time.Second)
	done()
	var conflict *ErrLocatorConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("want a locator conflict before any CDP work, got %T: %v", err, err)
	}
}

func TestDisplayRoleName_RendersRoleAndName(t *testing.T) {
	got := displayRoleName(Locator{Role: "button", Name: "Submit"})
	if got != `role=button name="Submit"` {
		t.Errorf("displayRoleName = %q, want %q", got, `role=button name="Submit"`)
	}
}

// TestDescribeFirstCandidates_NamesAtMostThree is gone: it pinned the OLD
// "at most three named matches" answer of describeFirstCandidates, a function
// the new search removed. The spec now says otherwise and is the oracle
// (browser-agent-parity-spec.md line 270, FR-015: "a tool that acts on one
// element MUST refuse when more than one visible element matches, do nothing,
// and list the matches (M-29): number, role, name, nearby text, embedded page;
// at most 10, then the count."). Its replacement, against a real page, is
// TestMultiMatch_NamesAtMostTen in target_e2e_test.go.

// readSourceForTest reads a source file relative to this package directory.
// Used by the handful of assertions whose subject is a wiring fact that cannot
// be observed at runtime from inside this package.
func readSourceForTest(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(rel)
	if err != nil {
		t.Fatalf("reading %s: %v", rel, err)
	}
	return string(b)
}
