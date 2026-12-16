//go:build linux

package preview

// T-132 — office-preview spec §3.9 (2026-11-21; RS-1, FR-069): under an
// ACTIVE startup record (the confined gateway state), a component file that
// cannot be read because access is refused produces the RS-1 text; the
// same files without an active record produce today's damaged text; a
// refusal that is NOT a permission error stays on today's damaged text
// (guard). The real case is T-128 (f). Oracles are the spec's RS-1 sentences
// and §3.8 BR-2.5-era damaged skeletons, never the code.
//
// Stage 3 (#2054): LibreOffice is gone, so every row here is about the PDF
// renderer, the one registered preview program left. The Office halves of
// these rows are removed with the Office component, not weakened: the renderer
// half of each row is unchanged.
//
// "No start" is observed twice: the testHookRendererStart count (it fires only
// when a sandbox policy applies) and an inotify watch on the renderer
// executable, which counts every open, confined or not (see
// t131ConverterFileOpenCount; TestT132_LaunchObserverPositiveControl proves
// the watch sees a real use).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// RS-1's fixed skeleton (§3.9 RS-1); <reason> is today's damaged reason.
const (
	t132RenderRSPrefix = "PDF renderer cannot read its program files ("
	t132RenderRSTail   = "); if Omnipus was restarted from inside the app after it was installed or registered, stop and start Omnipus (for example with your service manager); otherwise reinstall or re-register it"
)

// t132StageLockedPackagedSlot stages a valid packaged renderer slot at OWN
// whose manifest.json is mode 000, and returns the slot. As root the lock
// cannot hold; the row fails loudly instead of passing vacuously (T-132 runs
// as a non-root user).
func t132StageLockedPackagedSlot(t *testing.T, own string) (pdfiumSlot string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Fatalf("BLOCKED: T-132 runs as a non-root user — required by office-preview spec §3.9 T-132; as root a mode-000 file is still readable and the refused read cannot be produced")
	}
	pdfiumSlot = filepath.Join(own, "pdfium")
	require.NoError(t, os.MkdirAll(pdfiumSlot, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pdfiumSlot, "omnipus-pdfium"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	sum, _, err := component.HashFile(filepath.Join(pdfiumSlot, "omnipus-pdfium"))
	require.NoError(t, err)
	files := map[string]string{"omnipus-pdfium": sum}
	m := component.Manifest{
		Schema: component.ManifestSchema, Component: component.KindPDFRenderer,
		Version: "26.8.0.3", BuildID: "t132-renderer", ProtocolVersion: 1,
		Platform: component.Platform(), Executable: "omnipus-pdfium",
		Files: files, FileListSHA256: component.FileListDigest(files),
		Trust: component.TrustPackaged,
	}
	raw, marshalErr := json.Marshal(m)
	require.NoError(t, marshalErr)
	require.NoError(t, os.WriteFile(filepath.Join(pdfiumSlot, component.ManifestFile), raw, 0o600))

	// The lock: the manifest becomes unreadable. The precondition proves the
	// lock really refuses a read (as root it would not).
	locked := filepath.Join(pdfiumSlot, "manifest.json")
	require.NoError(t, os.Chmod(locked, 0o000))
	_, readErr := os.ReadFile(locked)
	require.ErrorIs(t, readErr, os.ErrPermission,
		"T-132 precondition: %s must be unreadable, or the refused read cannot be distinguished from success", locked)
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
	return pdfiumSlot
}

// t132Reason checks the shared <reason> conditions and returns it.
func t132Reason(t *testing.T, message string) string {
	return t132ReasonWithPrefix(t, message, "packaged manifest unreadable:")
}

// t132ReasonWithPrefix checks the reason conditions against a required
// prefix and returns it (TA-05 adds the registered-manifest and
// fingerprinted-file sources, whose causes name their own site).
func t132ReasonWithPrefix(t *testing.T, message, wantPrefix string) string {
	t.Helper()
	open := strings.Index(message, "(")
	closeIdx := strings.LastIndex(message, ")")
	require.Greater(t, closeIdx, open, "T-132: the reason must be parenthesised")
	reason := message[open+1 : closeIdx]
	require.True(t, strings.HasPrefix(reason, wantPrefix),
		"T-132: the reason must begin with %q; got %q", wantPrefix, reason)
	require.Contains(t, reason, "permission denied",
		"T-132: the refused read must be a permission failure; got %q", reason)
	return reason
}

// t132Service builds the real Service over the staged program world.
func t132Service(t *testing.T, home, bin string) *Service {
	t.Helper()
	resolver := &component.Resolver{Home: home, Executable: bin, GOOS: "linux"}
	svc, err := New(Config{Home: home, Self: bin, Resolver: resolver})
	require.NoError(t, err)
	return svc
}

// t132CountRendererStarts counts renderer starts the sandbox hook can see.
func t132CountRendererStarts(t *testing.T) *int {
	t.Helper()
	starts := new(int)
	testHookRendererStart = func(converterStart) { *starts++ }
	t.Cleanup(func() { testHookRendererStart = nil })
	return starts
}

// TestT132_RefusedReadUnderActiveRecordNamesTheRestart — RS-1 (a): with a
// startup record granting the packaged slot, the refused manifest read
// produces exactly the RS-1 text and no renderer start or open.
func TestT132_RefusedReadUnderActiveRecordNamesTheRestart(t *testing.T) {
	_, bin, own := t131StageProgramWorld(t)
	pdfiumSlot := t132StageLockedPackagedSlot(t, own)
	opens := t131ConverterFileOpenCount(t, filepath.Join(pdfiumSlot, "omnipus-pdfium"))
	home := t.TempDir()
	svc := t132Service(t, home, bin)
	rec := &component.StartupGrantRecord{}
	require.NoError(t, rec.AddGranted(own))
	require.NoError(t, rec.AddGranted(pdfiumSlot))
	component.SetStartupGrants(rec)
	t.Cleanup(func() { component.SetStartupGrants(nil) })
	rendererStarts := t132CountRendererStarts(t)

	res, previewErr := t131PreviewPDF(t, svc)
	require.NoError(t, previewErr, "T-132(a): the renderer denial is a degraded result")
	require.NotNil(t, res)
	require.Equal(t, "renderer_damaged", res.RenderReason, "T-132(a): the renderer reason code")
	require.True(t, strings.HasPrefix(res.RenderDetail, t132RenderRSPrefix) && strings.HasSuffix(res.RenderDetail, t132RenderRSTail),
		"T-132(a): the renderer denial must be the RS-1 sentence; got %q", res.RenderDetail)
	t132Reason(t, res.RenderDetail)
	require.Zero(t, *rendererStarts, "T-132(a): the renderer must never start")
	require.Zero(t, opens(), "T-132/TA-06: the refusal must precede any open of the renderer executable")
}

// TestT132_RefusedReadWithoutRecordKeepsDamagedText — RS-1 (b): the same
// files WITHOUT an active record keep today's damaged text (a refused read
// is an ordinary file-permission problem there), with no restart sentence.
func TestT132_RefusedReadWithoutRecordKeepsDamagedText(t *testing.T) {
	_, bin, own := t131StageProgramWorld(t)
	pdfiumSlot := t132StageLockedPackagedSlot(t, own)
	opens := t131ConverterFileOpenCount(t, filepath.Join(pdfiumSlot, "omnipus-pdfium"))
	home := t.TempDir()
	svc := t132Service(t, home, bin)
	rendererStarts := t132CountRendererStarts(t)

	res, previewErr := t131PreviewPDF(t, svc)
	require.NoError(t, previewErr, "T-132(b): the renderer denial is a degraded result")
	require.NotNil(t, res)
	require.Equal(t, "renderer_damaged", res.RenderReason, "T-132(b): the renderer reason code")
	require.True(t, strings.HasPrefix(res.RenderDetail, "PDF renderer damaged (") && strings.HasSuffix(res.RenderDetail, ")"),
		"T-132(b): today's damaged renderer text must stand; got %q", res.RenderDetail)
	t132Reason(t, res.RenderDetail)
	require.NotContains(t, res.RenderDetail, "stop and start Omnipus",
		"T-132(b): no restart sentence without an active record")
	require.Zero(t, *rendererStarts, "T-132(b): the renderer must never start")
	require.Zero(t, opens(), "T-132/TA-06: the refusal must precede any open of the renderer executable")
}

// TestT132_NonPermissionRefusalKeepsDamagedText — RS-1 (c): under an active
// record, a refusal that is not a permission error (a fingerprint mismatch)
// keeps today's damaged text (guard).
func TestT132_NonPermissionRefusalKeepsDamagedText(t *testing.T) {
	_, bin, own := t131StageProgramWorld(t)
	pdfiumSlot := t132StageLockedPackagedSlot(t, own)
	home := t.TempDir()
	// The manifest is readable; the program file is not what it was
	// fingerprinted as — a non-permission refusal.
	require.NoError(t, os.Chmod(filepath.Join(pdfiumSlot, "manifest.json"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(pdfiumSlot, "omnipus-pdfium"), []byte("#!/bin/sh\nexit 7\n"), 0o755))
	svc := t132Service(t, home, bin)
	rec := &component.StartupGrantRecord{}
	require.NoError(t, rec.AddGranted(own))
	require.NoError(t, rec.AddGranted(pdfiumSlot))
	component.SetStartupGrants(rec)
	t.Cleanup(func() { component.SetStartupGrants(nil) })

	res, previewErr := t131PreviewPDF(t, svc)
	require.NoError(t, previewErr, "T-132(c): the renderer denial is a degraded result")
	require.NotNil(t, res)
	require.Equal(t, "renderer_damaged", res.RenderReason, "T-132(c): the renderer reason code")
	require.Contains(t, res.RenderDetail, "fingerprint mismatch",
		"T-132(c): the reason is the fingerprint mismatch, not a permission failure")
	require.NotContains(t, res.RenderDetail, "cannot read its program files",
		"T-132(c): a non-permission refusal keeps today's damaged text; got %q", res.RenderDetail)
	require.NotContains(t, res.RenderDetail, "stop and start Omnipus",
		"T-132(c): a non-permission refusal carries no restart sentence")
}

// TestT132_RefusedRegisteredReadsNameTheRestart — TA-05 (gate round 2): the
// two permission sources the packaged-manifest rows do not cover, on a
// REGISTERED renderer inside OWN — (i) a fingerprinted file that cannot be
// read (Verify's hash read) and (ii) the registered manifest itself made
// unreadable. Under an ACTIVE startup record each source must produce the
// RS-1 text; without a record, today's damaged text; refusal always stands,
// the cause names its own site with "permission denied", and no renderer
// starts.
func TestT132_RefusedRegisteredReadsNameTheRestart(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatalf("BLOCKED: T-132 runs as a non-root user — required by office-preview spec §3.9 T-132; as root a mode-000 file is still readable and the refused read cannot be produced")
	}
	for _, source := range []string{"fingerprinted-file", "registered-manifest"} {
		for _, record := range []string{"active-startup-record", "no-startup-record"} {
			t.Run(source+"/"+record, func(t *testing.T) {
				_, bin, own := t131StageProgramWorld(t)
				home := t.TempDir()
				rendererRoot := t131PlantedRenderer(t, home, own)
				rendererExe := filepath.Join(rendererRoot, "omnipus-pdfium")
				// Armed BEFORE the lock: a watch needs read access to be added.
				opens := t131ConverterFileOpenCount(t, rendererExe)
				var rendererReason string
				switch source {
				case "fingerprinted-file":
					require.NoError(t, os.Chmod(rendererExe, 0o000))
					t.Cleanup(func() { _ = os.Chmod(rendererExe, 0o600) })
					_, readErr := os.ReadFile(rendererExe)
					require.ErrorIs(t, readErr, os.ErrPermission, "T-132 precondition: the renderer's fingerprinted file must be unreadable")
					rendererReason = "omnipus-pdfium unreadable:"
				case "registered-manifest":
					locked := filepath.Join(component.RegisteredDir(home, component.KindPDFRenderer), component.ManifestFile)
					require.NoError(t, os.Chmod(locked, 0o000))
					t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
					_, readErr := os.ReadFile(locked)
					require.ErrorIs(t, readErr, os.ErrPermission, "T-132 precondition: the registered manifest must be unreadable")
					rendererReason = "registered manifest unreadable:"
				}
				svc := t132Service(t, home, bin)
				if record == "active-startup-record" {
					// The record models the RS-1 premise: the component was in
					// the startup record, and NOW a read is refused. The
					// registered root must therefore be granted too — §3.8
					// BR-2.5 refuses a root the record does not cover with the
					// after-start sentence BEFORE anything in it is read
					// (component.go::Resolve's CheckStartupGrant step), which
					// is that gate's own correct behaviour, not this row's.
					rec := &component.StartupGrantRecord{}
					require.NoError(t, rec.AddGranted(own))
					require.NoError(t, rec.AddGranted(rendererRoot))
					component.SetStartupGrants(rec)
					t.Cleanup(func() { component.SetStartupGrants(nil) })
				}
				rendererStarts := t132CountRendererStarts(t)

				res, previewErr := t131PreviewPDF(t, svc)
				require.NoError(t, previewErr, "T-132/TA-05: the renderer denial is a degraded result")
				require.NotNil(t, res)
				require.Equal(t, "renderer_damaged", res.RenderReason, "T-132/TA-05: the renderer reason code")
				if record == "active-startup-record" {
					require.True(t, strings.HasPrefix(res.RenderDetail, t132RenderRSPrefix) && strings.HasSuffix(res.RenderDetail, t132RenderRSTail),
						"T-132/TA-05: the renderer denial must be the RS-1 sentence under the active record; got %q", res.RenderDetail)
				} else {
					require.True(t, strings.HasPrefix(res.RenderDetail, "PDF renderer damaged (") && strings.HasSuffix(res.RenderDetail, ")"),
						"T-132/TA-05: today's damaged renderer text must stand; got %q", res.RenderDetail)
					require.NotContains(t, res.RenderDetail, "stop and start Omnipus",
						"T-132/TA-05: no restart sentence without an active record")
				}
				t132ReasonWithPrefix(t, res.RenderDetail, rendererReason)
				require.Zero(t, *rendererStarts, "T-132/TA-05: the renderer must never start")
				require.Zero(t, opens(), "T-132/TA-05+TA-06: the refusal must precede any successful open of the renderer executable")
			})
		}
	}
}

// TestT132_LaunchObserverPositiveControl — TA-06: proves the open watch is
// live for the packaged-slot rows. With the manifest made readable the slot
// resolves, the service verifies and really starts the renderer stub, and the
// watch counts the opens.
func TestT132_LaunchObserverPositiveControl(t *testing.T) {
	_, bin, own := t131StageProgramWorld(t)
	pdfiumSlot := t132StageLockedPackagedSlot(t, own)
	require.NoError(t, os.Chmod(filepath.Join(pdfiumSlot, "manifest.json"), 0o600))
	opens := t131ConverterFileOpenCount(t, filepath.Join(pdfiumSlot, "omnipus-pdfium"))
	home := t.TempDir()
	svc := t132Service(t, home, bin)
	rec := &component.StartupGrantRecord{}
	require.NoError(t, rec.AddGranted(own))
	require.NoError(t, rec.AddGranted(pdfiumSlot))
	component.SetStartupGrants(rec)
	t.Cleanup(func() { component.SetStartupGrants(nil) })
	res, previewErr := t131PreviewPDF(t, svc)
	require.Positive(t, opens(),
		"TA-06 control: a real use of the renderer must be seen by the watch — without this the refusal rows zero-open assertions would be vacuous; the call returned %v / %v", res, previewErr)
}
