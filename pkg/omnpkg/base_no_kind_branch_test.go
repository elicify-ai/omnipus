package omnpkg_test

// BASE-T23 — no kind name in the loops (spec-base.md BASE-04, scenario
// BASE-S-06 "no file outside the test file names 'gizmo'", BASE DONE gate).
// Oracle: BASE-04's cut check — the engine loops and the gateway/CLI never
// carry a kind-specific branch; kind constants live only in kinds.go.
//
// The test is a source scan with a positive control (a planted "skill"
// branch in a temp copy must be found), so a silent pass is impossible
// (reporting-results rule: check the instrument).

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseLoopFiles is BASE-04's cut-check file set, relative to the repo root.
var baseLoopFiles = []string{
	"pkg/omnpkg/export.go",
	"pkg/omnpkg/plan.go",
	"pkg/omnpkg/elements.go",
	"pkg/omnpkg/recovery.go",
	"pkg/omnpkg/selection.go",
	"pkg/omnpkg/reader.go",
	"pkg/omnpkg/manifest_checks.go",
}

// baseKindLiterals is the quoted kind-name set BASE-04's check greps for.
var baseKindLiterals = []string{
	`"skill"`, `"connector"`, `"agent_memory"`, `"workspace"`, `"work_files"`, `"knowledge"`,
}

// baseScanKindLiterals reports file:line of every line carrying a quoted kind
// literal. It is the instrument the positive control proves.
func baseScanKindLiterals(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			t.Fatalf("BLOCKED: %s not implemented — required by BASE-04's cut check (spec-base.md)", path)
		}
		t.Fatalf("reading %s: %v", path, err)
	}
	var hits []string
	patterns := make([]*regexp.Regexp, 0, len(baseKindLiterals))
	for _, lit := range baseKindLiterals {
		patterns = append(patterns, regexp.MustCompile(regexp.QuoteMeta(lit)))
	}
	for i, line := range strings.Split(string(raw), "\n") {
		for _, p := range patterns {
			if p.MatchString(line) {
				hits = append(hits, filepath.Base(path)+":"+strconv.Itoa(i+1))
			}
		}
	}
	return hits
}

// TestBaseNoKindBranch scans the loop files. A hit is a kind-specific branch
// the F2 rule forbids (the engine, gateway and CLI loop over Kinds()).
func TestBaseNoKindBranch(t *testing.T) {
	repoRoot := ".." // this test file lives in pkg/omnpkg
	var findings []string
	for _, rel := range baseLoopFiles {
		findings = append(findings, baseScanKindLiterals(t, filepath.Join(repoRoot, rel))...)
	}
	require.Empty(t, findings,
		"BASE-04: no kind name in the loop files (constants live only in kinds.go); found %v", findings)
}

// TestBaseNoKindBranchGateway scans the gateway package routes and the CLI
// package the same way (BASE-04's cut check names both trees).
func TestBaseNoKindBranchGateway(t *testing.T) {
	repoRoot := "../.."
	gwHits, err := filepath.Glob(filepath.Join(repoRoot, "pkg", "gateway", "rest_packages*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, gwHits, "the gateway package routes must exist")
	var findings []string
	for _, path := range gwHits {
		findings = append(findings, baseScanKindLiterals(t, path)...)
	}
	cmdHits, err := filepath.Glob(filepath.Join(repoRoot, "pkg", "app", "internal", "pkgcmd", "*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, cmdHits, "the CLI package must exist")
	for _, path := range cmdHits {
		findings = append(findings, baseScanKindLiterals(t, path)...)
	}
	require.Empty(t, findings,
		"BASE-04: no kind name in the gateway routes or the CLI; found %v", findings)
}

// TestBaseKindConstantsLiveOnlyInKindsGo proves the instrument both ways:
// (a) kinds.go carries the kind constants (the scan must see them there), and
// (b) a planted "skill" branch in a temp copy is found.
func TestBaseKindConstantsLiveOnlyInKindsGo(t *testing.T) {
	// (a) positive control on the real file: kinds.go must exist and carry
	// kind names — otherwise the loop-file scan above could pass vacuously.
	kindsGo := filepath.Join("..", "pkg", "omnpkg", "kinds.go")
	hits := baseScanKindLiterals(t, kindsGo)
	require.NotEmpty(t, hits, "kinds.go is the only home of the kind constants; the scan must see them there")

	// (b) positive control on a planted branch: copy a loop file into a temp
	// folder, plant a "skill" branch, and prove the scan finds it.
	dir := t.TempDir()
	plant := filepath.Join(dir, "planted.go")
	placed := `package x

func f(kind string) bool {
	if kind == "skill" {
		return true
	}
	return false
}
`
	require.NoError(t, os.WriteFile(plant, []byte(placed), 0o600))
	planted := baseScanKindLiterals(t, plant)
	require.Len(t, planted, 1, "the planted \"skill\" branch must be found — the instrument works")
}
