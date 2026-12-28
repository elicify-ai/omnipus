//go:build s1seams

// Package imagefixture supplies the loopback address adapter for #2310 tests.
package imagefixture

import "github.com/elicify-ai/omnipus/pkg/testseam"

// WithAddress installs and restores the test-only address hook. No credentials
// are accepted by the hook or by this adapter.
func WithAddress(t interface{ Cleanup(cleanup func()) }, address func(provider, original string) string) {
	t.Cleanup(testseam.SetImageAddress(address))
}
