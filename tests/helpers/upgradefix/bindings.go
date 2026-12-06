package upgradefix

// Native binding of the write seam (seams.go). The variable gets ONE direct
// named production function: tests/helpers/nativebinding refuses a closure, a
// method value, a test function or a function of another module, so a stand-in
// can never make a start look real.
//
// The bindings of the conversion entries (skillperm.ConvertAgentRecords,
// config.ConvertConfigJSON, config.ConvertAgentRecordJSON) are gone with the
// start-up upgrade path (founder decision Q39 A, 2026-11-30, the greenfield
// rule): no test starts a conversion any more, so nothing here names a function
// the backend removes.
//
// This file lives in the test helper package, which only test binaries import;
// no production package imports it, so it adds no import cycle.

import (
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

func init() {
	SetWriteFaultOf = fileutil.SetWriteFaultForTest
}
