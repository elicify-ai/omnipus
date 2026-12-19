// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

// RED tests — Office preview redesign #2054, lane B backend, STAGE 3 (spec
// part R3): every piece of LibreOffice leaves the product. This is the
// repo's T3.1 ("Compile + vet: no KindOffice/officeConversion/ConvertOffice
// references remain; sweep for soffice|libreoffice in code returns only
// history docs") as a committed Go test — the Chief Architect ruled against a
// new scripts/check-*.sh guard (ruling Q10), so the guard lives in the tree's
// own test convention (pkg/config/rename_guard_test.go,
// pkg/tools/retired_tools_gate_red_test.go shapes).
//
// RED expectation (baseline f5fa94e1d): the LibreOffice converter is fully
// present — every sweep below finds its subjects and fails on the baseline.
// The assertions go green exactly when stage 3's deletions land; per the
// parallel map they "count only after the stage-2 gate passes".
//
// Traces to: R3.1 (converter removed from pkg/preview), R3.2 (component trust
// layer), R3.3 (converter-only sandbox rules), R3.4 (route + contract
// operation + codes, no alias), R3.5 (MaxInputConverted), R3.6 (office
// manifest tool + filterMacSpellChecker), R3.7/R3.8 (packaging, installer,
// workflows), R3.12 (root constraint text), T3.1.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// stage3GoneSymbols are the converter-side identifiers stage 3 deletes. The
// list is the spec's own (R3.1–R3.6): shared pdfium/renderer machinery is
// deliberately absent. socketDir is excluded on purpose — confine.go keeps
// the field, only the macOS converter assignment goes (R3.3).
var stage3GoneSymbols = []string{
	// R3.1 — pkg/preview converter
	"ConvertOffice",
	"classifyConvertFailure",
	"officeConversion",
	"profileSettings",
	"officeStartHooks",
	"reseedOfficeProfile",
	"readConvertedPDF",
	"officeRestartExit",
	"officeHelpers",
	// maxOfficeRuns is banned by name only: stage 3 renames it to
	// maxOfficeRenders (stage-3 plan §3a service.go row and §7.2, ruling
	// Q8 — one Office render at a time survives on the Chrome path). The
	// successor name maxOfficeRenders deliberately stays OFF this list;
	// adding it would make the sanctioned rename unlandable and the slot
	// unspeakable.
	"maxOfficeRuns",
	"officeComponent",
	"officeProblem",
	"registrationIdentity",
	"officeAfterStartText",
	"officeOutsideOwnText",
	"officeAccessRefusedText",
	"OfficeNotSetUpMessage",
	"officePDFCache",
	// R3.2 — component trust layer and commands
	"KindOffice",
	"SupportedOfficeSeries",
	"officeLayout",
	"PackagedOfficeOptions",
	"packagedOfficeApp",
	"RegisterOffice",
	"WARN-PREVIEW-002",
	// R3.3 — converter-only confinement
	"officeFontFolders",
	"makeSocketDir",
	// R3.4 — route
	"handleLibraryOfficePDF",
	"GetLibraryOfficePdf",
	"fetchLibraryOfficePdf",
	// R3.5 — protocol constant
	"MaxInputConverted",
	// R3.6 — build tool and the macOS spell-checker filter
	"filterMacSpellChecker",
	"office-manifest",
}

// stage3GoneContractMarkers are the wire-surface strings R3.4 deletes with no
// alias (operation, error-code prefix) in every contract copy.
var stage3GoneContractMarkers = []string{
	"getLibraryOfficePdf",
	"office_preview_",
}

// stage3WordSweepRoots are the production surfaces whose LibreOffice/soffice
// mentions must be gone after stage 3. Docs are out of scope here (R3.11 is
// its own requirement; history docs keep their mentions by design — T3.1's
// "returns only history docs"). Skill wording is out of scope (R2.11,
// prometheus-prompt-engineer's lane). The root CLAUDE.md/AGENTS.md pair is in
// scope: R3.12 rewrites the ADR-090 amendment, the only place they name it.
var stage3WordSweepRoots = []string{
	"pkg",
	"cmd",
	"tests",
	"scripts",
	"docker",
	".github",
	".goreleaser.yaml",
	"CLAUDE.md",
	"AGENTS.md",
}

// stage3WordSweepSkip are path suffixes excluded from the word sweep: test
// files go with the code they test (inventory C.4), Markdown under docs/ and
// the embedded skill text are other lanes' surfaces, and the generated
// package mirrors contracts/ which the contract sweep already covers.
var stage3WordSweepSkip = []string{
	"_test.go",
	"testdata",
}

// repoRootFromWorkdir walks up from the working directory to the directory
// holding go.mod (tests may start in any package directory).
func repoRootFromWorkdir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			t.Fatal("repository root (go.mod) not found")
		}
	}
}

// goFilesUnder walks root and returns every non-test .go file, relative to
// repoRoot, sorted (retired-tools-gate shape).
//
// Instrument note (stage-3 plan §5): the testdata exclusion must return
// filepath.SkipDir, not SkipAll. SkipAll ends the WHOLE walk, so a single
// testdata folder early in the tree (pkg/api holds one) silently cut every
// package after it — the sweep reported 10 matching lines while the real
// converter footprint is 167 lines in 26 files. SkipDir skips only that
// folder and continues with its siblings.
func goFilesUnder(t *testing.T, repoRoot, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(repoRoot, root), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	sort.Strings(files)
	return files
}

func TestStage3_ConverterSymbolsRemovedFromProductionGo(t *testing.T) {
	root := repoRootFromWorkdir(t)
	// One entry per matching LINE (any banned symbol on it), file:line
	// first — the same unit the stage-3 plan measures with rg, so the red
	// list here and the plan's counts can be checked against each other.
	type hit struct{ where, symbol string }
	var hits []hit
	for _, dir := range []string{"pkg", "cmd", "tests"} {
		for _, file := range goFilesUnder(t, root, dir) {
			data, err := os.ReadFile(filepath.Join(root, file))
			if err != nil {
				t.Fatalf("read %s: %v", file, err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				for _, symbol := range stage3GoneSymbols {
					if strings.Contains(line, symbol) {
						hits = append(hits, hit{fmt.Sprintf("%s:%d", file, i+1), symbol})
						break
					}
				}
			}
		}
	}
	if len(hits) > 0 {
		sort.Slice(hits, func(i, j int) bool { return hits[i].where+hits[i].symbol < hits[j].where+hits[j].symbol })
		listed := make([]string, 0, len(hits))
		for _, h := range hits {
			listed = append(listed, h.where+" :: "+h.symbol)
		}
		t.Fatalf("stage 3 is not landed: %d LibreOffice-converter matching lines remain in production Go (R3.1–R3.6; every entry must be deleted with the converter, never behind a flag):\n%s",
			len(hits), strings.Join(listed, "\n"))
	}
}

func TestStage3_OfficePdfRouteGoneFromContracts(t *testing.T) {
	root := repoRootFromWorkdir(t)
	copies := []string{
		filepath.Join(root, "contracts", "openapi.yaml"),
		filepath.Join(root, "contracts", "components", "schemas", "ErrorResponse.yaml"),
		filepath.Join(root, "pkg", "gateway", "inboundschemas", "ErrorResponse.yaml"),
	}
	for _, path := range copies {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("BLOCKED: %s not readable (%v) — required by R3.4's contract sweep", path, err)
		}
		rel := relTo(root, path)
		for _, marker := range stage3GoneContractMarkers {
			if strings.Contains(string(data), marker) {
				t.Fatalf("%s still carries %q — the office-pdf route is deleted with no alias, contract-first, one atomic commit (R3.4)", rel, marker)
			}
		}
	}
}

// relTo renders path relative to root for messages; an unexpected error
// names the paths instead of hiding them.
func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

func TestStage3_NoLibreOfficeWordsInProductionSurfaces(t *testing.T) {
	root := repoRootFromWorkdir(t)
	wordRe := regexp.MustCompile(`(?i:libreoffice|(?:\b|_)soffice)|Soffice`)
	type hit struct{ file, line string }
	var hits []hit

	scan := func(rel string) {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return // surface already deleted by stage 3 — that is success
		}
		for _, line := range strings.Split(string(data), "\n") {
			if wordRe.MatchString(line) {
				hits = append(hits, hit{rel, strings.TrimSpace(line)})
			}
		}
	}

	var walk func(rel string)
	walk = func(rel string) {
		abs := filepath.Join(root, rel)
		info, err := os.Stat(abs)
		if err != nil {
			return
		}
		if info.IsDir() {
			entries, err := os.ReadDir(abs)
			if err != nil {
				return
			}
			for _, e := range entries {
				name := e.Name()
				if skipped(name) {
					continue
				}
				walk(filepath.Join(rel, name))
			}
			return
		}
		if isWordSweepSurface(rel) {
			scan(rel)
		}
	}
	for _, rootRel := range stage3WordSweepRoots {
		if _, err := os.Stat(filepath.Join(root, rootRel)); err != nil {
			t.Fatalf("word-sweep root %q does not exist (%v): every listed root must exist, otherwise the sweep silently checks nothing there", rootRel, err)
		}
		walk(rootRel)
	}

	if len(hits) > 0 {
		sort.Slice(hits, func(i, j int) bool { return hits[i].file < hits[j].file })
		listed := make([]string, 0, minInt(41, len(hits)))
		for i, h := range hits {
			if i >= 40 {
				listed = append(listed, "… and "+itoaStage3(len(hits)-40)+" more")
				break
			}
			listed = append(listed, h.file+": "+h.line)
		}
		t.Fatalf("stage 3 is not landed: LibreOffice/soffice still named in %d production surface line(s) (T3.1: only history docs may keep the words):\n%s",
			len(hits), strings.Join(listed, "\n"))
	}
}

func skipped(name string) bool {
	for _, s := range stage3WordSweepSkip {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}

// isWordSweepSurface selects the file kinds that carry production facts:
// Go, shell, env/pins lists, workflow YAML, Dockerfiles, the goreleaser
// config, and the two root constraint files. Plain Markdown elsewhere and
// test files are excluded (see stage3WordSweepSkip / stage3WordSweepRoots).
func isWordSweepSurface(rel string) bool {
	base := filepath.Base(rel)
	switch {
	case strings.HasSuffix(base, ".go"), strings.HasSuffix(base, ".sh"),
		strings.HasSuffix(base, ".env"), strings.HasSuffix(base, ".txt"),
		strings.HasSuffix(base, ".yml"), strings.HasSuffix(base, ".yaml"),
		base == "Dockerfile.goreleaser", base == ".goreleaser.yaml",
		base == "CLAUDE.md", base == "AGENTS.md":
		return true
	}
	return false
}

func itoaStage3(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

// minInt caps the failure-message slice at the 40 printed lines plus the
// "and N more" trailer.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
