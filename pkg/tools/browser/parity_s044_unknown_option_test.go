package browser

// parity_s044_unknown_option_test.go — S-044.2 (FR-044, error): a click that
// names an option the call does not have (`colour: red`) is refused with
// M-65, naming `colour`, exactly where an agent's call is refused — through
// the registry (the one call path, parityExec).
//
// Oracle: the spec's row ("click with `colour: red` → Refused with M-65,
// naming `colour`") and the message table — M-65 is `there is no option or
// value "<name>". Possible: <list>.` — plus A27: "M-65 when the call itself
// names an unknown option or setting (S-044.2, S-012.6)". S-044.1's rows are in
// parity_s044_fail_fast_test.go.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParity_S044_2_ClickUnknownOption_M65 — the option never reaches the
// tool: the registry refuses the call before anything runs, so no click
// arrives and the page is untouched.
func TestParity_S044_2_ClickUnknownOption_M65(t *testing.T) {
	skipIfNoBrowser(t)
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "body", "colour": "red"})
	require.True(t, res.IsError, "the unknown option is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `there is no option or value "colour"`,
		"M-65 names the option; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Possible:",
		"M-65 lists what is possible; got: %s", res.ForLLM)
}
