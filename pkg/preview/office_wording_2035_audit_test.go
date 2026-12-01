package preview

// Epic #2035 (epic #2034 landing 2) RED tests T-01 and T-07 — the sentence
// audit and the register-command folder rule.
//
// Spec: docs/internal/specs/office-preview-agent-setup-spec.md §3 (FR-001,
// FR-003, FR-006, FR-007), §4 (the sentence table), §5 (T-01, T-07).
//
// Every expected value here is copied from the spec §4 table, never from
// running code. The only implementation-derived strings are the OLD
// sentences — they are the removal targets, and their exact bytes come from
// the spec's baseline citations and the baseline source itself (each is
// named where it is declared below).
//
// RED reason (2026-12-01, baseline e04061b4c): the §4 new sentences are not
// in the code yet, and the §4 old sentences still are — office_convert.go
// and service.go carry them, the two TS mirror test files carry the old
// capital-form sentence, and several user docs carry bare register-command
// mentions. Both tests fail on those, not on a missing symbol or a compile
// error.
//
// Scan-scope notes (deliberate, per the spec):
//   - docs/internal/ is EXCLUDED: internal specs and architecture records
//     quote the old sentences on purpose (this spec's own Old column among
//     them); FR-007 scopes doc updates to user documentation outside
//     docs/internal/.
//   - src/lib/api/generated/ and pkg/api/generated/ are EXCLUDED: FR-006
//     forbids changing contracts, and the generated error-code description
//     ("the message names \"omnipus office register\"") is contract text.
//   - pkg/gateway/spa/ is excluded: build output, not source.
//   - Comment-only lines are skipped: a Go/TS comment is not a
//     user-visible or agent-visible string, and FR-006 forbids touching
//     files outside the listed strings (e.g. pkg/preview/component's header
//     comment names the register commands on purpose).
//   - This file is excluded from its own walks: its constants below must
//     quote the old sentences to assert their absence, and the scanner's
//     needle literals are bare commands by construction.
//   - Test files: T-01's absence scan INCLUDES them on purpose (the TS
//     mirror tests are exactly what the GREEN step updates with the
//     production strings); T-07's folder scan is production code strings (docs excluded, CA ruling F3)
//     only — a test's string constant is not user-visible, and command-PATH
//     assertions (a cobra CommandPath() comparison) never carry a
//     placeholder. See wordingIsTestFile.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- spec §4 sentences, copied exactly from the spec table ------------------

const (
	// New sentences (§4 "New" column, verbatim).
	wordingN5       = `Office preview is not set up. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>".`
	wordingN2       = `Office preview is not installed. Ask the person to re-run the Omnipus installer, or to run "omnipus office register <folder>". PDF preview works without it.`
	wordingN3Office = `Office preview is not installed. Re-run the Omnipus installer (without --without-office), or register LibreOffice with "omnipus office register <folder>". PDF preview works without it.`
	wordingN1b      = "This document could not be displayed."
	// Item 1c's office sentence carries a <N> the viewer computes from its
	// own clock constant, so the audit pins the two spec-fixed fragments.
	wordingN1cStart = "This document did not finish loading within "
	wordingN1cTail  = "Try again; if it keeps failing, check your connection."

	// Old sentences that must disappear everywhere in the scanned tree.
	// O5a's exact bytes are the baseline constant in office_convert.go (the
	// spec's item-5 Old column describes it in prose); O5b is the baseline
	// TS mirror sentence (library.office-pdf.test.ts / LibraryPdfPreview
	// .test.tsx); O2 is the spec's item-2 Old column verbatim; O3 is the
	// spec's item-3 Old column verbatim.
	wordingO5a = `Office preview is not set up. Re-run the Omnipus installer with the Office preview component, or register LibreOffice with "omnipus office register".`
	wordingO5b = `Office preview is not set up. Register the Office preview component with "omnipus office register".`
	wordingO2  = `Office preview is not installed. Re-run the Omnipus installer with the Office preview component, or register LibreOffice with "omnipus office register" (PDF preview works without it).`
	wordingO3  = `register the Office preview component with "omnipus office register"`

	// Old texts that deliberately STAY: §4 items 1b/1c keep today's text for
	// a plain PDF (and the Team B note pins both exactly for .pdf).
	wordingO1b      = "This PDF could not be displayed."
	wordingO1cStart = "This PDF did not finish downloading within "
	wordingO1cBlame = "That is the network connection, not the PDF parser"
)

// --- the scanned tree --------------------------------------------------------

const wordingAuditSelfFile = "pkg/preview/office_wording_2035_audit_test.go"

// wordingScanExcluded reports whether a path (slash-separated, relative to
// the repo root) is outside the audit's scope, with the reason. The reasons
// are the scope notes in this file's header.
func wordingScanExcluded(rel string) (string, bool) {
	if rel == wordingAuditSelfFile {
		return "this audit file quotes the old sentences on purpose", true
	}
	for _, prefix := range []string{
		"docs/internal/",
		"pkg/api/generated/",
		"src/lib/api/generated/",
		"pkg/gateway/spa/",
	} {
		if strings.HasPrefix(rel, prefix) {
			return "outside the audit's scope (" + prefix + ")", true
		}
	}
	for _, part := range []string{".git/", "node_modules/", "/dist/"} {
		if strings.Contains(rel, part) {
			return "build or vendor output", true
		}
	}
	return "", false
}

func wordingScanExt(name string) bool {
	switch filepath.Ext(name) {
	case ".go", ".ts", ".tsx", ".md":
		return true
	}
	return false
}

// wordingCommentLine reports whether a line is comment-only in its file
// type. Deliberately line-based (no tokenizer): the audit is a text scan,
// and the two doc-comment shapes this skip exists for are `// …` in Go and
// `// …`, `/* …`, ` * …` in TS. A template-literal continuation line that
// starts with these sequences would be skipped too — none of the §4
// sentences is written that way (checked in the plan).
func wordingCommentLine(rel, line string) bool {
	trimmed := strings.TrimSpace(line)
	if rel == "" {
		return false
	}
	switch filepath.Ext(rel) {
	case ".go":
		return strings.HasPrefix(trimmed, "//")
	case ".ts", ".tsx":
		return strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*")
	}
	return false
}

// wordingWalkFiles visits every in-scope file under root's scan dirs and
// calls fn(rel, abs). fn's error, if any, is returned with the file's
// relative path attached.
func wordingWalkFiles(t *testing.T, fn func(rel, abs string) error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("BLOCKED: repo root not found above %s (no go.mod): %v", root, err)
	}
	dirs := []string{"pkg", "cmd", "internal", "src", "docs"}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if e.Name() == "packages" {
				dirs = append(dirs, e.Name())
			}
		}
	}
	for _, dir := range dirs {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			continue // a tree this checkout does not carry (e.g. cmd on a stub) is not a finding
		}
		walkErr := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if _, skip := wordingScanExcluded(rel); skip {
				return nil
			}
			if !wordingScanExt(d.Name()) {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if fnErr := fn(rel, string(data)); fnErr != nil {
				return fnErr
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walking %s: %v", dir, walkErr)
		}
	}
}

// wordingLineAt returns the 1-based line number of the first occurrence of
// needle in content, for failure messages.
func wordingLineAt(content, needle string) int {
	idx := strings.Index(content, needle)
	if idx < 0 {
		return 0
	}
	return 1 + strings.Count(content[:idx], "\n")
}

// --- T-01 --------------------------------------------------------------------

// TestWording2035_NewSentencesPresentOldOnesGone is spec §5 T-01: each §4
// new sentence is present exactly once in its code location, each §4 old
// sentence is gone from Go and TS source, tests and user docs, and the two
// plain-PDF texts the spec keeps are each still present exactly once.
func TestWording2035_NewSentencesPresentOldOnesGone(t *testing.T) {
	read := func(rel string) string {
		t.Helper()
		root, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			t.Fatalf("repo root: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("BLOCKED: %s is not readable: %v", rel, err)
		}
		return string(data)
	}

	// Item 5 — pkg/preview/office_convert.go::OfficeNotSetUpMessage.
	if got := strings.Count(read("pkg/preview/office_convert.go"), wordingN5); got != 1 {
		t.Errorf("item 5 new sentence in pkg/preview/office_convert.go: got %d occurrences, want exactly 1 (spec §4 item 5)", got)
	}
	// Item 2 — pkg/preview/service.go's missing-Office result.
	if got := strings.Count(read("pkg/preview/service.go"), wordingN2); got != 1 {
		t.Errorf("item 2 new sentence in pkg/preview/service.go: got %d occurrences, want exactly 1 (spec §4 item 2)", got)
	}
	// Item 3 — pkg/app/internal/doctor/preview.go, the not-installed notice.
	doctorFile := read("pkg/app/internal/doctor/preview.go")
	if got := strings.Count(doctorFile, wordingN3Office); got != 1 {
		t.Errorf("item 3 new Office sentence in pkg/app/internal/doctor/preview.go: got %d occurrences, want exactly 1 (spec §4 item 3)", got)
	}
	// Item 3's renderer shape: the doctor file must name the renderer
	// register command with its folder (the spec gives the Office sentence
	// verbatim and the renderer "same shape with omnipus pdf-renderer
	// register <folder>").
	if !strings.Contains(doctorFile, "omnipus pdf-renderer register <folder>") {
		t.Error("item 3 renderer shape missing from pkg/app/internal/doctor/preview.go: no \"omnipus pdf-renderer register <folder>\" (spec §4 item 3)")
	}
	// Item 1b — the card heading in LibraryPdfPreview.tsx: the Office
	// heading arrives, and today's PDF heading stays (a plain PDF keeps it).
	previewTsx := read("src/components/library/preview/LibraryPdfPreview.tsx")
	if got := strings.Count(previewTsx, wordingN1b); got != 1 {
		t.Errorf("item 1b Office heading %q in LibraryPdfPreview.tsx: got %d occurrences, want exactly 1 (spec §4 item 1b)", wordingN1b, got)
	}
	if got := strings.Count(previewTsx, wordingO1b); got != 1 {
		t.Errorf("item 1b plain-PDF heading %q in LibraryPdfPreview.tsx: got %d occurrences, want exactly 1 — a plain PDF keeps today's text (spec §4 item 1b)", wordingO1b, got)
	}
	// Item 1c — the download watchdog in LibraryPdfPreview.loadEffect.ts:
	// the Office sentence arrives, today's PDF sentence stays.
	loadEffect := read("src/components/library/preview/LibraryPdfPreview.loadEffect.ts")
	if got := strings.Count(loadEffect, wordingN1cStart); got != 1 {
		t.Errorf("item 1c Office timeout start %q in LibraryPdfPreview.loadEffect.ts: got %d occurrences, want exactly 1 (spec §4 item 1c)", wordingN1cStart, got)
	}
	if got := strings.Count(loadEffect, wordingN1cTail); got != 1 {
		t.Errorf("item 1c Office timeout tail %q in LibraryPdfPreview.loadEffect.ts: got %d occurrences, want exactly 1 (spec §4 item 1c)", wordingN1cTail, got)
	}
	if got := strings.Count(loadEffect, wordingO1cStart); got != 1 {
		t.Errorf("item 1c plain-PDF timeout start %q in LibraryPdfPreview.loadEffect.ts: got %d occurrences, want exactly 1 — a plain PDF keeps today's text (spec §4 item 1c)", wordingO1cStart, got)
	}
	if got := strings.Count(loadEffect, wordingO1cBlame); got != 1 {
		t.Errorf("item 1c plain-PDF network blame %q in LibraryPdfPreview.loadEffect.ts: got %d occurrences, want exactly 1 (spec §4 item 1c)", wordingO1cBlame, got)
	}
	// Item 1a — api-error.ts is NOT changed (Chief Architect ruling, §4 item
	// 1a): its legacy "${status}: ${message}" contract stays.
	apiError := read("src/lib/api-error.ts")
	if !strings.Contains(apiError, "${status}: ${message}") {
		t.Error("item 1a guard: src/lib/api-error.ts no longer carries the legacy \"${status}: ${message}\" contract — api-error.ts must NOT change; only the Library PDF card strips the number (spec §4 item 1a)")
	}

	// The old sentences are gone from the whole scanned tree.
	type target struct {
		name string
		text string
	}
	for _, old := range []target{
		{"item 5 old (OfficeNotSetUpMessage baseline)", wordingO5a},
		{"item 5 old (TS mirror sentence)", wordingO5b},
		{"item 2 old (missing-Office result baseline)", wordingO2},
		{"item 3 old (no-folder register advice)", wordingO3},
	} {
		old := old
		wordingWalkFiles(t, func(rel, content string) error {
			if idx := strings.Index(content, old.text); idx >= 0 {
				line := 1 + strings.Count(content[:idx], "\n")
				t.Errorf("%s still present at %s:%d — spec §4 replaces it (%s)", old.name, rel, line, old.text)
			}
			return nil
		})
	}
}

// --- T-07 --------------------------------------------------------------------

// wordingRegisterCommands are the two operator commands FR-003 governs.
var wordingRegisterCommands = []string{
	"omnipus office register",
	"omnipus pdf-renderer register",
}

// wordingFolderSuffix is what FR-003 requires immediately after every
// mention: the folder placeholder, shown literally. In TSX the placeholder
// is legitimately written as the escaped entity the browser renders as
// <folder> (e.g. PreviewUnavailableCard's <code> block), so that form is
// accepted in .ts/.tsx too.
const wordingFolderSuffix = " <folder>"

const wordingFolderSuffixEntity = "&lt;folder&gt;"

func wordingFolderSatisfied(rel, rest string) bool {
	if strings.HasPrefix(rest, wordingFolderSuffix) {
		return true
	}
	switch filepath.Ext(rel) {
	case ".ts", ".tsx":
		return strings.HasPrefix(rest, " "+wordingFolderSuffixEntity) ||
			strings.HasPrefix(rest, wordingFolderSuffixEntity)
	}
	return false
}

// wordingIsTestFile reports whether rel is a test file. T-07 walks
// production source and user docs only — a test's string constant is not a
// user-visible or agent-visible string, and the command PATH assertions in
// tests (e.g. a cobra CommandPath() comparison, which never carries the
// placeholder) are not advice strings. The mirror sentences inside test
// files stay covered by T-01's absence scan, which does include tests.
func wordingIsTestFile(rel string) bool {
	return strings.HasSuffix(rel, "_test.go") ||
		strings.Contains(rel, ".test.") ||
		strings.HasSuffix(rel, ".spec.ts")
}

// scanRegisterMentions applies FR-003 to one file's content and returns one
// offence per mention that is not immediately followed by the folder
// placeholder (or its TSX entity form).
func scanRegisterMentions(rel, content string) []string {
	var offences []string
	for lineNo, line := range strings.Split(content, "\n") {
		if wordingCommentLine(rel, line) {
			continue
		}
		for _, cmd := range wordingRegisterCommands {
			from := 0
			for {
				idx := strings.Index(line[from:], cmd)
				if idx < 0 {
					break
				}
				idx += from
				end := idx + len(cmd)
				if !wordingFolderSatisfied(rel, line[end:]) {
					offences = append(offences, fmt.Sprintf("%s:%d: %q is not written with its folder — FR-003 requires every mention to be %q",
						rel, lineNo+1, cmd, cmd+wordingFolderSuffix))
				}
				from = end
			}
		}
	}
	return offences
}

// TestWording2035_RegisterCommandAlwaysNamesFolder is spec §5 T-07: every
// user-visible or agent-visible mention of the register commands carries the
// folder placeholder. The check first proves it can fail on a planted bad
// string, then walks the real tree.
func TestWording2035_RegisterCommandAlwaysNamesFolder(t *testing.T) {
	// (a) Failability proof, on planted content inside this test file: the
	// scanner must flag both bare mentions and pass both foldered ones.
	bad := `Run "omnipus office register" to repair it, or omnipus pdf-renderer register.`
	if offences := scanRegisterMentions("planted.go", bad); len(offences) != 2 {
		t.Fatalf("instrument: the scanner must flag the two planted bare mentions, got %d: %v", len(offences), offences)
	}
	good := `Run "omnipus office register <folder>", or omnipus pdf-renderer register <folder>.`
	if offences := scanRegisterMentions("planted.go", good); len(offences) != 0 {
		t.Fatalf("instrument: the scanner must accept foldered mentions, got: %v", offences)
	}
	// The unregister commands are not the register commands: no false hit.
	unregister := `Remove it with "omnipus office unregister" or "omnipus pdf-renderer unregister".`
	if offences := scanRegisterMentions("planted.go", unregister); len(offences) != 0 {
		t.Fatalf("instrument: unregister mentions must not be flagged, got: %v", offences)
	}

	// (b) The real tree: every mention in PRODUCTION source and user docs
	// carries the folder (test files are excluded here — see
	// wordingIsTestFile; their mirror sentences are T-01's absence scan).
	var found []string
	wordingWalkFiles(t, func(rel, content string) error {
		// Code strings only (Chief Architect ruling, 1 Dec 2026, F3): a doc
		// line that merely names the command is not an instruction, so the
		// docs are fixed by the docs update (FR-007), not scanned here.
		if wordingIsTestFile(rel) || strings.HasSuffix(rel, ".md") {
			return nil
		}
		found = append(found, scanRegisterMentions(rel, content)...)
		return nil
	})
	for _, offence := range found {
		t.Error(offence)
	}
	if len(found) == 0 {
		t.Log("no bare register-command mention found — FR-003 holds across the scanned tree")
	}
}
