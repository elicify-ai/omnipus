package programs

import "testing"

// NewPackageCheckFixture exposes only the existing process-edge fixture to
// external S49 tests, keeping omnpkg out of programs' internal test imports.
func NewPackageCheckFixture(t *testing.T) (*Service, func(*testing.T, string, string) Connection) {
	t.Helper()
	f := newCheckFixture(t, map[string]checkChildCase{"tok_valid_12345": {Label: "octocat"}})
	return f.svc, f.await
}
