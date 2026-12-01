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
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// Spec §4 item 3, "New" column, verbatim.
const specItem3OfficeSentence = `Office preview is not installed. Re-run the Omnipus installer (without --without-office), or register LibreOffice with "omnipus office register <folder>". PDF preview works without it.`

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
			require.Contains(t, w.message, specItem3OfficeFlag,
				"the Office notice names the Office installer opt-out flag (spec §4 item 3, F2)")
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
