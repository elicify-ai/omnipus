// Package upgradefix is the shared harness of the one-time upgrade tests
// (Skills & Tools redesign, final spec rev 13b, C-19 "each file converts
// itself, nothing marks the upgrade"; issue 1963). It holds four things:
//
//   - the native seams the spec names (seams.go): nil until the backend wires
//     them in bindings.go, so a test that needs one fails loudly with
//     "BLOCKED: native binding not implemented ..." instead of failing to
//     compile or passing on a stand-in;
//   - the literal S-110 data folder (fixture.go), written by hand from the
//     spec's Dataset D13 and never produced by production code;
//   - the raw on-disk observer (tree.go);
//   - the child-process start (child.go): every "start of Omnipus" in the
//     upgrade tests is a real child process that runs the real entries
//     (skillperm.ConvertAgentRecords, then config.LoadConfig) with the write
//     seam fileutil.SetWriteFaultForTest counting every atomic write and
//     stopping the process before the n-th one.
//
// Nothing here computes an expected product value: the checks (checks.go) only
// look for the shapes the spec forbids or requires, and the expected values
// stay in the tests, written from the spec.
package upgradefix

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/tests/helpers/nativebinding"
)

// The seam variables. Each must be assigned ONE direct named production
// function in bindings.go (written by the backend when the function exists):
// nativebinding refuses a closure, a method value, a test function or a
// function of another module. Nil is the loud RED state.
var (
	// ConvertAgentRecordsOf is skillperm.ConvertAgentRecords (C-19 step A).
	ConvertAgentRecordsOf any
	// SetWriteFaultOf is fileutil.SetWriteFaultForTest (test table row 49).
	SetWriteFaultOf any
	// ConvertConfigJSONOf is config.ConvertConfigJSON (C-19 step B, the pure
	// entry; test table row 69). Its signature uses spec types that do not
	// exist yet, so pure.go reaches it by reflection.
	ConvertConfigJSONOf any
	// ConvertAgentRecordJSONOf is config.ConvertAgentRecordJSON (C-19 step A,
	// the pure entry; test table row 69).
	ConvertAgentRecordJSONOf any
)

// ConvertAgentRecords returns the bound step-A entry or fails BLOCKED.
func ConvertAgentRecords(t testing.TB) func(home string, store *agentstore.Store) ([]string, error) {
	t.Helper()
	nativebinding.Require(t, "pkg/skillperm", ConvertAgentRecordsOf,
		"C-19 step A: the real agent-record conversion entry skillperm.ConvertAgentRecords(home, store) (test table row 49)")
	fn, ok := ConvertAgentRecordsOf.(func(string, *agentstore.Store) ([]string, error))
	if !ok {
		t.Fatalf("BLOCKED: skillperm.ConvertAgentRecords is bound with type %T, want func(string, *agentstore.Store) ([]string, error) — required by C-19 step A (test table row 49)", ConvertAgentRecordsOf)
	}
	return fn
}

// SetWriteFault returns the bound write seam or fails BLOCKED. The seam makes
// fileutil.WriteFileAtomic call f first, before any temp file exists; an error
// from f fails that write with nothing created, and f may block or end the
// process (spec test table row 49).
func SetWriteFault(t testing.TB) func(f func(path string, data []byte) error) (restore func()) {
	t.Helper()
	nativebinding.Require(t, "pkg/fileutil", SetWriteFaultOf,
		"test table row 49: the write seam fileutil.SetWriteFaultForTest(f) (restore func()), consulted by WriteFileAtomic before the temp file is created")
	fn, ok := SetWriteFaultOf.(func(func(string, []byte) error) func())
	if !ok {
		t.Fatalf("BLOCKED: fileutil.SetWriteFaultForTest is bound with type %T, want func(func(path string, data []byte) error) func() — required by test table row 49", SetWriteFaultOf)
	}
	return fn
}

// RequireStartSeams fails BLOCKED unless both seams a start needs are wired.
// Every test that runs a start calls it first, in the parent, so the missing
// seam is reported before any child process exists.
func RequireStartSeams(t testing.TB) {
	t.Helper()
	SetWriteFault(t)
	ConvertAgentRecords(t)
}
