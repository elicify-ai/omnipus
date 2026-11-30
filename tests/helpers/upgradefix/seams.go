// Package upgradefix is the shared harness of the tests that run a real start of
// Omnipus in a child process, read a data folder as raw bytes and watch every
// atomic write (Skills & Tools redesign, issue 1963). It was written for the
// one-time upgrade tests; founder decision Q39 A (2026-11-30) removed that
// upgrade, and the package name stays so that its importers do not change. It
// holds four things:
//
//   - the native write seam (seams.go): bound in bindings.go to the real
//     production function; a seam left nil (a function that was removed or
//     renamed) fails a test loudly with "BLOCKED: native binding not
//     implemented ..." instead of failing to compile or passing on a stand-in;
//   - the data-folder fixture and the document helpers (fixture.go, checks.go);
//   - the raw on-disk observer (tree.go);
//   - the child-process start (child.go): every "start of Omnipus" in these
//     tests is a real child process that runs the real entry
//     (config.LoadConfig) with the write seam fileutil.SetWriteFaultForTest
//     counting every atomic write and stopping the process before the n-th one.
//
// Nothing here computes an expected product value: the helpers only read,
// compare and edit documents and logs, and the expected values stay in the
// tests, written from the spec.
package upgradefix

import (
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/nativebinding"
)

// SetWriteFaultOf is the seam variable. It must be assigned ONE direct named
// production function in bindings.go: nativebinding refuses a closure, a method
// value, a test function or a function of another module. Nil is the loud RED
// state.
//
// SetWriteFaultOf is fileutil.SetWriteFaultForTest (test table rows 72, 74 and 75).
var SetWriteFaultOf any

// SetWriteFault returns the bound write seam or fails BLOCKED. The seam makes
// fileutil.WriteFileAtomic call f first, before any temp file exists; an error
// from f fails that write with nothing created, and f may block or end the
// process (spec test table rows 72, 74 and 75).
func SetWriteFault(t testing.TB) func(f func(path string, data []byte) error) (restore func()) {
	t.Helper()
	nativebinding.Require(t, "pkg/fileutil", SetWriteFaultOf,
		"test table rows 72, 74 and 75: the write seam fileutil.SetWriteFaultForTest(f) (restore func()), consulted by WriteFileAtomic before the temp file is created")
	fn, ok := SetWriteFaultOf.(func(func(string, []byte) error) func())
	if !ok {
		t.Fatalf("BLOCKED: fileutil.SetWriteFaultForTest is bound with type %T, want func(func(path string, data []byte) error) func() — required by test table rows 72, 74 and 75", SetWriteFaultOf)
	}
	return fn
}
