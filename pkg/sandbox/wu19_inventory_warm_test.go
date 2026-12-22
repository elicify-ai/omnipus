package sandbox

import (
	"go/parser"
	"go/token"
	"path"
	"strings"
	"testing"
)

// CHECK round-3 findings F1 and F2 (check-report-1.md), committed as
// regression tests: a warmed caller index must never hide a caller that
// arrives later — whether the inventory grows through addFile (F1) or through
// a fixture clone replacing a whole file (F2). Both tests warm the index with
// a scan of a safe constructor (a scrub root appended with an environment
// parameter and no caller — that scan must stay green), then introduce the
// late caller that passes os.Environ() and require the raw-provenance finding
// on the next scan. Modeled on the CHECK's scratch probes
// TestWU19_Check2178WarmAddFile / TestWU19_Check2178WarmClone.

const (
	// wu19WarmPkg is the package identity of the warm-index probe files.
	wu19WarmPkg = "github.com/elicify-ai/omnipus/pkg/q62warm"
	// wu19WarmSinkFile is the file wu19WarmSinkSource is added under; the
	// warm-clone test replaces exactly this file through wu19OfficeFixture.
	wu19WarmSinkFile = "pkg/q62warm/source.go"
)

// wu19WarmSinkSource holds one audited constructor: its environment is
// append(<scrub root>, <parameter>...), so a scan without callers is approved
// and warms the caller index; a scan after a caller passes os.Environ() must
// be rejected.
const wu19WarmSinkSource = `package q62warm

import (
	"os/exec"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

func wu19WarmSink(env []string) {
	cmd := exec.Command("never-executed")
	cmd.Env = append(sandbox.ScrubGatewayEnv(), env...)
	_ = cmd
}
`

// wu19WarmLateCallerSource adds the late caller as its own file: it passes
// os.Environ() straight into the sink, so the sink's environment provenance
// turns raw.
const wu19WarmLateCallerSource = `package q62warm

import "os"

func wu19WarmLateCaller() {
	wu19WarmSink(os.Environ())
}
`

// wu19WarmLateCallerFunc is the same late caller without a package header:
// the warm-clone test appends it to the replaced sink file, whose import
// block gains "os".
const wu19WarmLateCallerFunc = `func wu19WarmLateCaller() {
	wu19WarmSink(os.Environ())
}
`

func wu19WarmAddFile(t *testing.T, p *wu19Inventory, name, source string) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("warm instrument: parse %s: %v", name, err)
	}
	pkg := wu19WarmPkg
	if dir := path.Dir(name); dir != "." {
		pkg = "github.com/elicify-ai/omnipus/" + dir
	}
	p.addFile(name, pkg, file, fset, []byte(source))
}

// wu19WarmScanSafeControl asserts a scan stays green; the first call warms
// the caller index.
func wu19WarmScanSafeControl(t *testing.T, p *wu19Inventory) {
	t.Helper()
	sites, findings := p.scan()
	if sites != 1 || len(findings) != 0 {
		t.Fatalf("safe control must stay green: sites=%d findings=%v unresolved=%v; want sites=1 with no findings", sites, findings, p.unresolved)
	}
}

// wu19WarmAssertRawFinding requires the late raw caller to be rejected: the
// audit reports the sink as the single constructor site with a
// raw-provenance finding, and the raw os.Environ() dependency diagnostic is
// present.
func wu19WarmAssertRawFinding(t *testing.T, p *wu19Inventory) {
	t.Helper()
	sites, findings := p.scan()
	if sites != 1 || len(findings) != 1 {
		t.Fatalf("a late raw caller must be rejected, never hidden by a warmed cache: sites=%d findings=%v unresolved=%v; want sites=1 and one raw-provenance finding", sites, findings, p.unresolved)
	}
	if findings[0].symbol != wu19WarmPkg+".wu19WarmSink" || !strings.Contains(findings[0].reason, "command environment has raw/unresolved provenance") {
		t.Fatalf("wrong rejection: got=%v; want raw provenance at %s.wu19WarmSink", findings, wu19WarmPkg)
	}
	if !p.unresolved["raw os.Environ in "+wu19WarmPkg+".wu19WarmLateCaller"] {
		t.Fatalf("raw os.Environ dependency diagnostic missing: %v", p.unresolved)
	}
	t.Logf("raw constructor rejected: %s; raw dependency present", findings[0].reason)
}

// TestWU19_WarmAddFileFindsLateRawCaller (CHECK F1): a caller added to an
// inventory whose caller index is already warm must still be found — addFile
// invalidates the index.
func TestWU19_WarmAddFileFindsLateRawCaller(t *testing.T) {
	p := wu19NewInventory()
	wu19WarmAddFile(t, p, wu19WarmSinkFile, wu19WarmSinkSource)
	wu19WarmScanSafeControl(t, p) // warms the caller index
	wu19WarmAddFile(t, p, "pkg/q62warm/added.go", wu19WarmLateCallerSource)
	wu19WarmAssertRawFinding(t, p)
}

// TestWU19_WarmCloneFindsLateRawCaller (CHECK F2): a fixture clone that
// replaces a file with one containing a new raw caller must still be found,
// and the clone must not contaminate the safe base inventory.
func TestWU19_WarmCloneFindsLateRawCaller(t *testing.T) {
	p := wu19NewInventory()
	wu19WarmAddFile(t, p, wu19WarmSinkFile, wu19WarmSinkSource)
	wu19WarmScanSafeControl(t, p) // warms the base inventory's caller index
	replacement := strings.Replace(wu19WarmSinkSource, `"os/exec"`, "\"os\"\n\t\"os/exec\"", 1) + wu19WarmLateCallerFunc
	clone := wu19OfficeFixture(t, p, wu19WarmSinkFile, "", replacement)
	wu19WarmAssertRawFinding(t, clone)
	wu19WarmScanSafeControl(t, p) // the clone must not contaminate the safe base
}
