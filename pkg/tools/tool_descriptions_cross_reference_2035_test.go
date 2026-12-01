package tools

// Epic #2035 (epic #2034 landing 2) RED test T-05 — the three document
// tools' descriptions name each other and carry the Chief Architect brief's
// content.
//
// Spec: docs/internal/specs/office-preview-agent-setup-spec.md §4 item 2
// ("Descriptions (Chief Architect brief)"), §5 T-05, FR-001 ("Every text in
// §4 is replaced exactly as written there"). The asserted phrases are the
// brief's own words:
//
//	read_file       reads a file's content (a PDF goes to the model as a
//	                PDF where the model supports it)
//	preview_document checks how a .docx, .xlsx, .pptx or .pdf looks,
//	                page by page
//	show_to_user    shows a file to the person
//
// and "each names the other two in one line".
//
// RED reason (2026-12-01, baseline e04061b4c): today none of the three
// descriptions names either of the other two tools (preview_document's
// description is still the §18 W4 placeholder), and no description carries
// the brief's phrases. The tests fail on those content assertions, not on a
// missing symbol.
//
// Round 3 (review F1): the positive fragments above leave the descriptions
// open to a forbidden ADDITION — appending "Ask Omnipus to set up Office
// preview for you." to any of the three keeps every required substring.
// FR-002 (spec §3, from §2's parked rule) forbids exactly that: no text may
// promise that Omnipus or an agent sets up, installs or registers Office
// preview itself. The negative oracle below is deliberately BOUNDED — it
// runs only over the three returned descriptions and only flags
// promise-shaped sentences (T-06's whole-tree phrase scan was dropped by the
// Chief Architect as fuzzy and costly; it is not rebuilt here). A promise
// that names no capability ("Ask Omnipus to set it up") is out of the
// bounded oracle's scope and recorded as a gap in the round-3 plan.

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fr002SetupPromiseRe matches one sentence that makes Omnipus or an agent
// the actor of setting up / installing / registering Office preview. The
// three classes are FR-002's own words (spec §3): actor "Omnipus or an
// agent", verbs "sets up, installs or registers", object "Office preview"
// — "(?:libre)?office" also matches "LibreOffice" (registering LibreOffice
// IS the Office-preview setup). The verb class is deliberately verbs-only:
// the noun "installer" must NOT count, or the approved imperative "re-run
// the Omnipus installer" would read as a promise. The [^.!?\n] spans keep
// actor, verb and object inside one sentence, so "omnipus://file/ link" in
// show_to_user's approved text cannot bridge into another sentence, and
// "…register <folder>." cannot borrow an object from the next sentence.
var fr002SetupPromiseRe = regexp.MustCompile(
	`(?i)\b(?:omnipus|agents?)\b` +
		`[^.!?\n]*\b(?:sets? up|setting up|setup|install(?:s|ed|ing|ations?)?|register(?:s|d|ing)?|registrations?)\b` +
		`[^.!?\n]*\b(?:libre)?office`)

// descriptionNames asserts the cross-reference (spec §4 item 2, unchanged).
func descriptionNames(t *testing.T, description string, mustName []string) {
	t.Helper()
	for _, name := range mustName {
		require.Contains(t, description, name,
			"each description must name the other two tools in one line (spec §4 item 2); missing %q in:\n%s", name, description)
	}
}

// descriptionPromisesNoSetup is round 3's FR-002 negative oracle: a
// description that promises Omnipus or an agent sets up, installs or
// registers Office preview itself must fail (review F1 — the appended
// sentence keeps every positive substring, so only a negative assertion can
// catch it).
func descriptionPromisesNoSetup(t *testing.T, description string) {
	t.Helper()
	require.NotRegexp(t, fr002SetupPromiseRe, description,
		"FR-002 (spec §2/§3): no agent-visible text may promise that Omnipus or an agent sets up, installs or registers Office preview itself — found a promise-shaped sentence in:\n%s", description)
}

func TestPreviewDocumentDescription_NamesReaderAndShower(t *testing.T) {
	description := NewPreviewDocumentTool("", false).Description()
	descriptionNames(t, description, []string{"read_file", "show_to_user"})
	require.Contains(t, description, "checks how a .docx, .xlsx, .pptx or .pdf looks, page by page",
		"preview_document must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
	descriptionPromisesNoSetup(t, description)
}

func TestShowToUserDescription_NamesReaderAndPreviewer(t *testing.T) {
	description := NewShowToUserTool("", false, nil).Description()
	descriptionNames(t, description, []string{"read_file", "preview_document"})
	require.Contains(t, description, "shows a file to the person",
		"show_to_user must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
	descriptionPromisesNoSetup(t, description)
}

func TestReadFileDescription_NamesPreviewerAndShower(t *testing.T) {
	description := (&ReadFileTool{}).Description()
	descriptionNames(t, description, []string{"preview_document", "show_to_user"})
	require.Contains(t, description, "reads a file's content",
		"read_file must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
	require.True(t, strings.Contains(description, "as a PDF where the model supports it"),
		"read_file must carry the PDF-as-PDF clause of the brief (spec §4 item 2):\n%s", description)
	descriptionPromisesNoSetup(t, description)
}

// TestToolDescriptions_FR002OracleCatchesPlantedPromises checks the
// instrument itself (planted bad / approved good, the T-07 control shape):
// the bounded FR-002 oracle must catch promise-shaped sentences in both
// actor classes and must pass the approved direction — the PERSON runs the
// command, so "ask the person" text is exactly what FR-002 wants.
func TestToolDescriptions_FR002OracleCatchesPlantedPromises(t *testing.T) {
	for _, promise := range []string{
		// Review F1's concrete scenario, Omnipus actor.
		"Ask Omnipus to set up Office preview for you.",
		// The second actor class of FR-002 ("or an agent").
		"An agent can register LibreOffice for you.",
		// The install verb of FR-002 ("sets up, installs or registers").
		"Omnipus installs the Office preview component automatically.",
	} {
		require.Regexp(t, fr002SetupPromiseRe, promise,
			"instrument: the oracle must catch this planted FR-002 promise: %q", promise)
	}
	for _, approved := range []string{
		// The approved direction: the PERSON is the actor, not Omnipus/an
		// agent (spec item 2's missing-Office result sentence, verbatim).
		`Office preview is not installed. Ask the person to re-run the Omnipus installer, or to run "omnipus office register <folder>". PDF preview works without it.`,
		// The real descriptions' own approved cross-reference sentence.
		"read_file reads a file's content; show_to_user shows a file to the person.",
	} {
		require.NotRegexp(t, fr002SetupPromiseRe, approved,
			"instrument: approved text must pass the FR-002 oracle: %q", approved)
	}
	// Scope note, recorded where the next reader will look: this oracle is
	// bounded to the three DESCRIPTIONS. The person-facing imperatives (the
	// doctor's and the result's "re-run the Omnipus installer, or register
	// LibreOffice …") contain "Omnipus … register LibreOffice" inside one
	// sentence and would false-positive any actor+verb+object scan — which
	// is exactly why the Chief Architect dropped the whole-tree phrase scan
	// (T-06). Those texts are guarded by exact-equality oracles
	// (office_setup_wording_2035_test.go, doctor item-3 sentence), not here.
}
