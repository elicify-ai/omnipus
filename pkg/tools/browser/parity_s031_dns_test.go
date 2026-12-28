package browser

// parity_s031_dns_test.go — FR-031 (#1033 fault 6) "honest reasons",
// scenario S-031.1.
//
// Spec oracle (FR-031): "A host name that does not exist MUST be reported as
// that (M-49), and a refused address as refused (M-50). Neither is ever
// reported as the other."
//
// M-49: `the address <host> does not exist (name not found).`
//
// RED note: today the failure surfaces as the library's raw connection
// error; the test demands the spec's words, so it fails today on the
// message, not on the failure itself.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S031_1_NoSuchHostSaidSo: navigating to a host whose name does
// not exist is refused with M-49 within 6 s, naming the host — and is never
// dressed up as a refusal by the address protection (M-50).
func TestParity_S031_1_NoSuchHostSaidSo(t *testing.T) {
	parityPages(t) // started for symmetry with the other parity tests
	registry, _ := parityRegistry(t)

	start := time.Now()
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": "http://no-such-host.invalid/"})
	elapsed := time.Since(start)

	wantRefusal(t, res, "browser_navigate",
		"the address no-such-host.invalid does not exist",
		"(name not found)")

	// "Neither is ever reported as the other": M-50's words must not appear.
	require.NotContains(t, res.ForLLM, "refused",
		"a name-not-found must never be reported as refused; got: %s", res.ForLLM)

	require.LessOrEqual(t, elapsed, 6*time.Second,
		"M-49 must come within 6 s (spec S-031.1); took %s", elapsed)
}
