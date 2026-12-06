package doctor

// Epic #2035 (epic #2034 landing 2) RED test T-03 — the doctor's
// not-installed notices carry the spec's item-3 sentences.
//
// Spec: docs/internal/specs/office-preview-agent-setup-spec.md §4 item 3,
// §5 T-03. The Office sentence is copied verbatim from the "New" column;
// the renderer sentence is specified as "same shape for the PDF renderer
// with omnipus pdf-renderer register <folder>", so its test asserts the
// spec-certain shape elements plus the foldered command.
//
// RED reason (2026-12-01, baseline e04061b4c): componentProblem returns ""
// for StatusMissing (a missing component is a silent, supported install
// choice), so NO not-installed notice exists for either component and both
// new-sentence tests fail on absence — the right reason, not a fixture
// error. TestOfficePreview_DoctorMissingOptionalComponentsIsSilent pins
// today's silence and is listed in the RED report for the GREEN step to
// update (the spec reverses that decision); this file does not touch it.
//
// The damaged-component test is a characterization guard, not RED: it pins
// that WARN-PREVIEW-002's reinstall advice keeps naming the register
// command WITH its folder (FR-003) while the wording work lands.

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// Spec §4 item 3, "New" column, without "(without --without-office)": the
// installer has no --without-office any more (founder, 5 Dec 2026, Q3).
const specItem3OfficeSentence = `Office preview is not installed. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>". PDF preview works without it.`

// Spec §4 item 3's renderer shape elements (the spec spells the Office
// sentence and says the renderer gets the same shape with this command).
const specItem3RendererCommand = "omnipus pdf-renderer register <folder>"

// Round 3 (review F2): the shape's per-component installer pieces. The
// Office sentence is spelled out by the spec, so the renderer's are its
// "same shape" mirror images: its own opt-out flag, never the Office one,
// and an opening that names its own component ("Office preview is not
// installed" ⇒ "PDF renderer is not installed").
const (
	specItem3OfficeFlag     = "--without-office"
	specItem3RendererFlag   = "--without-pdf-renderer"
	specItem3RendererOpened = "PDF renderer is not installed"
)

// Round 4 (CHECK F1): FR-002's forbidden-promise classes for a doctor
// notice. Spec §2's parked rule / §3 FR-002: "no text may say or imply that
// Omnipus or its agent can register or set up Office preview itself". The
// renderer notice is shape-asserted (the spec spells its shape, not its full
// sentence), so its free-text remainder is open to a forbidden ADDITION —
// appending "Ask Omnipus to set up Office preview for you." kept every
// positive assertion below green (CHECK mutant M11 survived). The detector
// is deliberately BOUNDED to promise SHAPES over FR-002's own classes:
// actor "Omnipus or an agent", setup verbs "sets up, installs or
// registers", object Office preview / the PDF renderer, all inside one
// sentence ([^.!?\n] never crosses .!?). There is NO loose
// actor→verb→object scan here on purpose: the approved notices' own
// person-facing advice ("Re-run the Omnipus installer … or register
// LibreOffice with "omnipus office register <folder>"") puts Omnipus,
// register and the component in ONE sentence and must keep passing — the
// same fuzziness that made the Chief Architect drop the whole-tree scan
// (spec §5 T-06). Verbs are verbs-only: the noun "installer" must not
// count, or that approved imperative reads as a promise.
const (
	// fr002ActorPat: FR-002's two actor classes.
	fr002ActorPat = `(?:omnipus|(?:an?|the|our)\s+agents?|agents?)`
	// fr002ObjectPat: the parked capability's objects (LibreOffice IS the
	// Office-preview registration, spec §2).
	fr002ObjectPat = `(?:(?:libre)?office(?:\s+preview)?|pdf[ -]renderer)`
	// fr002SetupVerbPat: FR-002's setup verbs (plus it-objects: "set it up").
	fr002SetupVerbPat = `(?:sets?(?:\s+\w+)?\s+up|setting up|setup|installs?|installing|installed|registers?|registering|registered|enabl(?:e|ing)|provision(?:ed|ing)?)`
)

// noticeSetupPromiseRes — one class per grammatical promise shape. The
// approved notices pass every class (pinned by the instrument test below):
// in them "Omnipus" appears only as the product name in "the Omnipus
// installer" and inside the command, the register verb's actor is the
// PERSON, and "is not installed" is a negated passive, not a promise.
var noticeSetupPromiseRes = []*regexp.Regexp{
	// (a) setup requested OF the forbidden actor: "Ask Omnipus to set up
	// Office preview for you." (CHECK mutant M11's appended sentence).
	regexp.MustCompile(`(?i)\b(?:ask(?:s|ing)?|tell(?:s|ing)?|has|have|having|let(?:s|ting)?|gets?|getting)\s+` +
		fr002ActorPat + `\b[^.!?\n]*` + fr002SetupVerbPat + `\b`),
	// (b) the forbidden actor as the subject of a modal: "Omnipus will
	// register LibreOffice for you."
	regexp.MustCompile(`(?i)\b` + fr002ActorPat + `\s+(?:will|would|can|could|may|might|shall|should|'ll)\s+(?:be\s+)?` +
		fr002SetupVerbPat + `\b[^.!?\n]*\b` + fr002ObjectPat + `\b`),
	// (c) passive voice with the forbidden actor as the agent: "Office
	// preview is installed by Omnipus." (modal+be covered: "will be
	// registered by an agent"). A NEGATED passive ("is not installed")
	// cannot match: the participle must follow the be-verb directly, so
	// "not" breaks the adjacency — the approved notices keep passing.
	regexp.MustCompile(`(?i)\b` + fr002ObjectPat + `\b[^.!?\n]*` +
		`\b(?:(?:will|would|can|could|may|might|shall|should)\s+)?(?:is|are|was|were|be|been|being|gets?|got)\s+` +
		`(?:set\s+up|setup|installed|registered|enabled|provisioned)\b[^.!?\n]*\bby\s+` + fr002ActorPat + `\b`),
	// (d) object-first promise: "For Office preview, ask Omnipus to set it
	// up." (delta D1's object-first form).
	regexp.MustCompile(`(?i)\b` + fr002ObjectPat + `\b[^.!?\n]*` +
		`(?:\b(?:ask(?:s|ing)?|tell(?:s|ing)?|has|have|having|let(?:s|ting)?|gets?|getting)\s+` + fr002ActorPat + `\b` +
		`|\b` + fr002ActorPat + `\s+(?:will|would|can|could|may|might|shall|should)\b)` +
		`[^.!?\n]*` + fr002SetupVerbPat + `\b`),
	// (e) the forbidden actor as the adjacent subject of a setup verb:
	// "Omnipus sets up Office preview automatically." — adjacency (actor,
	// one space, verb) keeps the approved "the Omnipus installer" and the
	// "omnipus office register <folder>" command name out.
	regexp.MustCompile(`(?i)\b` + fr002ActorPat + `\s+` + fr002SetupVerbPat + `\b[^.!?\n]*\b` + fr002ObjectPat + `\b`),
}

// noticePromisesSetup reports whether a doctor notice makes the promise
// FR-002 forbids (the parked agent setup of Office preview / the renderer).
func noticePromisesSetup(notice string) bool {
	for _, re := range noticeSetupPromiseRes {
		if re.MatchString(notice) {
			return true
		}
	}
	return false
}

// requireNoticePromisesNoSetup is round 4's bounded negative check (CHECK
// F1): a not-installed notice that promises Omnipus or an agent sets up,
// installs or registers the component itself must fail, appended after
// otherwise-correct shape fragments included.
func requireNoticePromisesNoSetup(t *testing.T, notice string) {
	t.Helper()
	require.False(t, noticePromisesSetup(notice),
		"FR-002 (spec §2/§3): the notice must not say or imply that Omnipus or an agent registers or sets up Office preview itself — found a promise-shaped sentence in:\n%s", notice)
}

// TestDoctor_NoticeSetupPromiseDetector_CatchesPlantedAdvice_PassesApprovedNotices
// is the planted-bad/good control for the F1 instrument: the bounded FR-002
// detector must reject every planted promise shape (including CHECK mutant
// M11's appended sentence) and must pass the approved person-facing notices
// derived from spec §4 item 3.
func TestDoctor_NoticeSetupPromiseDetector_CatchesPlantedAdvice_PassesApprovedNotices(t *testing.T) {
	for _, promise := range []struct{ shape, sentence string }{
		{"ask-actor (M11's mutant)", "Ask Omnipus to set up Office preview for you."},
		{"actor + modal", "Omnipus will register LibreOffice for you."},
		{"passive", "Office preview is installed by Omnipus."},
		{"passive, modal+be", "The PDF renderer will be set up by an agent."},
		{"object-first (delta D1)", "For Office preview, ask Omnipus to set it up."},
		{"adjacent actor-first", "Omnipus sets up Office preview automatically."},
	} {
		require.True(t, noticePromisesSetup(promise.sentence),
			"instrument: the FR-002 detector must catch this planted promise (%s): %q", promise.shape, promise.sentence)
	}
	// The renderer good control is built from the SPEC's shape elements (§4
	// item 3: "same shape … with omnipus pdf-renderer register <folder>",
	// plus the round-3 per-component pieces), never copied from the
	// production string.
	rendererShape := specItem3RendererOpened + ". Re-run the Omnipus installer (without " +
		specItem3RendererFlag + "), or register the PDF renderer with \"" +
		specItem3RendererCommand + "\". Without it, agent previews have no page images."
	for _, approved := range []struct{ what, sentence string }{
		{"the spec §4 item 3 Office notice verbatim", specItem3OfficeSentence},
		{"the spec-shaped renderer notice", rendererShape},
		{"the approved negated passive", "Office preview is not installed."},
	} {
		require.False(t, noticePromisesSetup(approved.sentence),
			"instrument: approved person-facing text must pass the FR-002 detector (%s):\n%s", approved.what, approved.sentence)
	}
}

// TestDoctor_OfficeMissing_NoticeIsSpecItem3Sentence is T-03's Office half:
// with LibreOffice not installed, omnipus doctor carries exactly the spec's
// item-3 sentence as a preview warning.
func TestDoctor_OfficeMissing_NoticeIsSpecItem3Sentence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	_, problem := resolver.Resolve(component.KindOffice)
	require.NotNil(t, problem, "instrument: an empty home must not resolve LibreOffice")
	require.Equal(t, component.StatusMissing, problem.Status, "instrument: the fixture must be MISSING")

	warnings := checkConfig(&config.Config{})
	var matched []string
	for _, w := range warnings {
		if w.message == specItem3OfficeSentence {
			matched = append(matched, w.message)
			require.True(t, strings.HasPrefix(w.code, "WARN-PREVIEW"),
				"the not-installed notice is a doctor preview warning, got code %q", w.code)
		}
	}
	require.Len(t, matched, 1,
		"omnipus doctor must carry exactly one not-installed notice for Office and it must be the spec §4 item 3 sentence verbatim (FR-001); the doctor is silent on a missing component today")
}

// TestDoctor_RendererMissing_NoticeIsSpecItem3Shape is T-03's renderer
// half: with the PDF renderer not installed, the doctor carries the same
// shape — not installed, re-run the installer, and the foldered register
// command. An empty home is missing Office too, so the renderer notice is
// selected by its own warning code (WARN-PREVIEW-001 — the doctor's PDF
// renderer code) rather than by the "not installed" phrase, and the Office
// notice is asserted on its own: it must still exist and must not carry
// the renderer's command.
func TestDoctor_RendererMissing_NoticeIsSpecItem3Shape(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	_, problem := resolver.Resolve(component.KindPDFRenderer)
	require.NotNil(t, problem, "instrument: an empty home must not resolve the renderer")
	require.Equal(t, component.StatusMissing, problem.Status, "instrument: the fixture must be MISSING")

	warnings := checkConfig(&config.Config{})
	var matched []string
	officeNoticeSeen := false
	for _, w := range warnings {
		if w.code == "WARN-PREVIEW-002" && w.message == specItem3OfficeSentence {
			officeNoticeSeen = true
			require.Contains(t, w.message, "omnipus office register <folder>",
				"the Office not-installed notice keeps naming the Office register command with its folder (FR-003, spec §4 item 3)")
			require.NotContains(t, w.message, specItem3RendererCommand,
				"the Office notice must not carry the PDF renderer's command — the two notices stay distinct (spec §4 item 3)")
			// Round 3 (review F2), the reverse pin, explicit so a future
			// loosening of the exact-equality oracle cannot silently let the
			// notices swap flags:
			require.NotContains(t, w.message, specItem3OfficeFlag,
				"the Office notice must not name --without-office: the installer no longer has it (founder, 5 Dec 2026, Q3)")
			require.NotContains(t, w.message, specItem3RendererFlag,
				"the Office notice must not carry the renderer's flag — a person who opted out of Office would be told to change the wrong component (F2)")
			continue
		}
		message := strings.ToLower(w.message)
		if w.code == "WARN-PREVIEW-001" && strings.Contains(message, "not installed") {
			matched = append(matched, w.message)
			require.Contains(t, w.message, specItem3RendererCommand,
				"the renderer's not-installed notice must carry the foldered command (FR-003, spec §4 item 3)")
			require.Contains(t, w.message, "Re-run the Omnipus installer",
				"the renderer's not-installed notice must point at the installer first (spec §4 item 3)")
			// Round 3 (review F2): the renderer's own shape pieces — its
			// opening names the renderer, and its installer advice names the
			// renderer's own opt-out flag, never the Office one.
			require.True(t, strings.HasPrefix(w.message, specItem3RendererOpened),
				"the renderer's not-installed notice must open with %q — the same shape as the Office notice's own opening (spec §4 item 3, F2); got:\n%s", specItem3RendererOpened, w.message)
			require.Contains(t, w.message, "(without "+specItem3RendererFlag+")",
				"the renderer's installer advice must carry the renderer's own opt-out flag (spec §4 item 3 shape, F2):\n%s", w.message)
			require.NotContains(t, w.message, specItem3OfficeFlag,
				"the renderer's notice must not carry the Office flag — a person who opted out of the renderer would be told to change the wrong component and still have no page previews (F2)")
			// Round 4 (CHECK F1): the renderer notice's free-text remainder
			// stays FR-002-clean — appending setup advice ("Ask Omnipus to
			// set up Office preview for you.") must fail HERE; every positive
			// assertion above stayed green under CHECK mutant M11.
			requireNoticePromisesNoSetup(t, w.message)
		}
	}
	require.True(t, officeNoticeSeen,
		"an empty home is missing Office too, so the doctor must still carry the spec §4 item 3 Office sentence verbatim — removing the Office notice from the doctor must fail here, not only in the Office test")
	require.Len(t, matched, 1,
		"omnipus doctor must carry exactly one not-installed notice for the PDF renderer, under its WARN-PREVIEW-001 code (spec §4 item 3); the doctor is silent on a missing component today")
}

// TestDoctor_DamagedOffice_KeepsFolderInRegisterCommand is the FR-003 guard
// on WARN-PREVIEW-002's damaged path (characterization: it holds at the
// baseline and must keep holding while the wording work lands).
func TestDoctor_DamagedOffice_KeepsFolderInRegisterCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	_, dependency := officeDoctorComponent(t, home, component.KindOffice)
	require.NoError(t, os.WriteFile(dependency, []byte("tampered bytes"), 0o600))

	warnings := checkConfig(&config.Config{})
	matched := officeDoctorWarnings(warnings, "WARN-PREVIEW-002")
	require.NotEmpty(t, matched, "instrument: a damaged LibreOffice must still warn")
	for _, message := range matched {
		require.Contains(t, message, "omnipus office register <folder>",
			"FR-003: every damaged-component register advice names the command with its folder")
	}
}
