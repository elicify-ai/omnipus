package preview

// Epic #2035 (epic #2034 landing 2) RED tests T-02 and T-04 — the two
// fixed missing-Office sentences.
//
// Spec: docs/internal/specs/office-preview-agent-setup-spec.md §4 items 5
// and 2, §5 (T-02, T-04).
//
// Oracles: the two "New" sentences copied verbatim from the §4 table —
// never from code output. T-02's component half (the Library viewer showing
// the sentence for office_preview_not_set_up) lives in
// src/components/library/preview/LibraryPdfPreview.office-wording-2035.test.tsx
// and is referenced there.
//
// RED reason (2026-12-01, baseline e04061b4c): OfficeNotSetUpMessage
// (office_convert.go) still tells the person to register without a folder,
// and officeProblem's StatusMissing branch (service.go) still answers the
// old agent-facing sentence — both tests fail on exact-equality against the
// spec sentences, not on a missing symbol.

import (
	"context"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// Spec §4 item 5, "New" column, verbatim.
const specItem5Sentence = `Office preview is not set up. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>".`

// Spec §4 item 2, "New" column, verbatim.
const specItem2Sentence = `Office preview is not installed. Ask the person to re-run the Omnipus installer, or to run "omnipus office register <folder>". PDF preview works without it.`

// newMissingOfficeService builds a real service over an empty home: no
// packaged slot, no registration, so the Office component resolves as
// StatusMissing (the same fixture shape the doctor tests use).
func newMissingOfficeService(t *testing.T) *Service {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	home := t.TempDir()
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	_, problem := resolver.Resolve(component.KindOffice)
	require.NotNil(t, problem, "instrument: an empty home must not resolve an Office component")
	require.Equal(t, component.StatusMissing, problem.Status, "instrument: the fixture must be MISSING, not damaged")
	svc, err := New(Config{Home: home, Self: self, Resolver: resolver})
	require.NoError(t, err)
	return svc
}

// TestOfficeNotSetUpMessage_IsSpecItem5Sentence is spec §5 T-02's unit half:
// the fixed person-facing sentence is exactly the spec's item-5 sentence,
// folder placeholder included.
func TestOfficeNotSetUpMessage_IsSpecItem5Sentence(t *testing.T) {
	require.Equal(t, specItem5Sentence, OfficeNotSetUpMessage,
		"OfficeNotSetUpMessage must be the spec §4 item 5 sentence verbatim (FR-001)")
}

// TestConvertOffice_NotSetUpCarriesSpecItem5Sentence is T-02's route-facing
// half: the not-set-up conversion outcome reports exactly that sentence —
// this is the string the Library office-PDF route answers a 503 with, and
// the sentence the viewer card must show.
func TestConvertOffice_NotSetUpCarriesSpecItem5Sentence(t *testing.T) {
	svc := newMissingOfficeService(t)
	res, err := svc.ConvertOffice(context.Background(), nil, []byte("docx-bytes"), ".docx")
	require.NoError(t, err, "a not-set-up Office component is an outcome, not a wrapper error")
	require.NotNil(t, res)
	require.Equal(t, ConvertNotSetUp, res.Outcome, "instrument: a missing component classifies as not set up")
	require.Equal(t, specItem5Sentence, res.SafeMessage,
		"the 503 sentence the Library card shows must be the spec §4 item 5 sentence verbatim (FR-001)")
}

// TestPreviewDocument_MissingOfficeResult_IsSpecItem2Sentence is spec §5
// T-04: the agent-visible preview_document result when Office is missing is
// exactly the spec's item-2 sentence. failure.Error() returns Message
// verbatim, so the equality holds for the tool result too, which prefixes
// only "preview_document: ".
func TestPreviewDocument_MissingOfficeResult_IsSpecItem2Sentence(t *testing.T) {
	// G1 re-aim (CA 2026-12-06): check the LibreOffice rollback path.
	prevDocx := officeChromeFormats[".docx"]
	officeChromeFormats[".docx"] = false
	t.Cleanup(func() { officeChromeFormats[".docx"] = prevDocx })
	svc := newMissingOfficeService(t)
	ctx := context.Background()
	adm, err := svc.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()

	_, err = svc.Preview(ctx, adm, Request{
		Name:  "report.docx",
		Ext:   ".docx",
		Data:  []byte("docx-bytes"),
		First: 1,
		Last:  1,
	})
	require.Error(t, err, "a missing Office component must refuse the preview")
	require.Equal(t, specItem2Sentence, err.Error(),
		"the agent-visible missing-Office result must be the spec §4 item 2 sentence verbatim (FR-001)")
}

// TestPreviewDocument_MissingOfficeResult_SameSentenceForEachOfficeExt pins
// the equivalence class: every Office extension gets the SAME one sentence.
func TestPreviewDocument_MissingOfficeResult_SameSentenceForEachOfficeExt(t *testing.T) {
	// G1 re-aim (CA 2026-12-06): check the LibreOffice rollback path.
	for _, ext := range []string{".docx", ".xlsx", ".pptx"} {
		prev := officeChromeFormats[ext]
		officeChromeFormats[ext] = false
		t.Cleanup(func() { officeChromeFormats[ext] = prev })
	}
	svc := newMissingOfficeService(t)
	ctx := context.Background()
	for _, ext := range []string{".docx", ".xlsx", ".pptx"} {
		adm, err := svc.Admit(ctx, true)
		require.NoError(t, err)
		_, err = svc.Preview(ctx, adm, Request{Name: "sheet" + ext, Ext: ext, Data: []byte("bytes"), First: 1, Last: 1})
		adm.Release()
		require.Error(t, err, "ext %s must be refused while Office is missing", ext)
		require.Equal(t, specItem2Sentence, err.Error(),
			"ext %s must answer the same one spec §4 item 2 sentence", ext)
	}
}
