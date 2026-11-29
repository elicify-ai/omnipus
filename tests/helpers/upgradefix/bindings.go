package upgradefix

// Native bindings of the four upgrade seams (seams.go), now that the backend's
// upgrade round has put the real functions in the tree (Skills & Tools #1963,
// C-19, test table rows 49 and 69). Each variable gets ONE direct named
// production function: tests/helpers/nativebinding refuses a closure, a method
// value, a test function or a function of another module, so a stand-in can
// never make a start or a conversion look real.
//
// This file lives in the test helper package, which only test binaries import
// (the pkg/config external tests and the pkg/gateway test 68 file); no
// production package imports it, so it adds no import cycle.

import (
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/skillperm"
)

func init() {
	ConvertAgentRecordsOf = skillperm.ConvertAgentRecords
	SetWriteFaultOf = fileutil.SetWriteFaultForTest
	ConvertConfigJSONOf = config.ConvertConfigJSON
	ConvertAgentRecordJSONOf = config.ConvertAgentRecordJSON
}
