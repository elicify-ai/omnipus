//go:build linux

package preview

// T-131 (b) — office-preview spec §3.9 (2026-11-21, founder decision OF;
// FR-068), through the real Service: a pre-§3.9 registration whose root
// lies outside Omnipus's own folder is refused with the exact OF-4 texts,
// before the startup-record check and before anything inside the root is
// used. Plus the §3.9 risk-point-3 case (team-lead ruling 2026-11-21): a
// registered root inside OWN that becomes an outward LINK after a first
// successful preview must be refused on the next preview — its real
// executable must not even be opened behind a refusal. Stage 3 (#2054): the
// PDF renderer is the only registered preview program left.
//
// The oracles are the spec's OF-4 texts, never the code. RED on the code
// before §3.9: the previews convert (the converter count rises), so every
// refusal and count assertion fails on a real observation.
//
// The tool-layer prefix: the tool result is `preview_document: ` + these
// sentences (pkg/tools/preview_document.go::previewPrefix composition, the
// same wrap the tool's own refusal tests pin); this row pins the sentences
// at the service boundary the tool wraps.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/tests/officepreview/ownfolderlock"
	"github.com/stretchr/testify/require"
)

// t131StageProgramWorld stages P/bin/omnipus and OWN = P/share/omnipus
// around the RUNNING TEST BINARY's default program path, so that the real
// RegisterOffice call (whose program path is still the default, the new
// RegisterOptions field not having landed yet) and the service's resolver
// agree on the same OWN. Everything the rows register lives inside OWN;
// everything they must refuse lives outside it.
func t131StageProgramWorld(t *testing.T) (base, bin, own string) {
	t.Helper()
	ownfolderlock.LockOwnFolder(t)
	self, err := os.Executable()
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(self)
	require.NoError(t, err)
	base = filepath.Clean(filepath.Join(filepath.Dir(resolved), ".."))
	bin = filepath.Join(base, "bin", "omnipus")
	own = filepath.Join(base, "share", "omnipus")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o755))
	// Self must be a real copy of the test binary: the service starts the
	// converter through its launcher shim over Self (the T-126/T-114 shape),
	// and a no-op script would break the spawn pipe before any conversion.
	q1bCopyFile(t, resolved, bin, 0o755)
	require.NoError(t, os.MkdirAll(own, 0o755))
	t.Cleanup(func() {
		_ = os.RemoveAll(filepath.Join(base, "share"))
		_ = os.RemoveAll(filepath.Join(base, "bin"))
	})
	return base, bin, own
}

// t131PlantedRenderer registers — as the pre-§3.9 state did — an operator
// renderer whose root lies OUTSIDE OWN, by writing the manifest directly
// (the same state a registration made before §3.9 left on disk).
func t131PlantedRenderer(t *testing.T, home, outside string) string {
	t.Helper()
	root := filepath.Join(outside, "pdfium-pre9")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "omnipus-pdfium"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	sum, _, err := component.HashFile(filepath.Join(root, "omnipus-pdfium"))
	require.NoError(t, err)
	files := map[string]string{"omnipus-pdfium": sum}
	m := component.Manifest{
		Schema: component.ManifestSchema, Component: component.KindPDFRenderer,
		Version: "26.8.0.3", BuildID: "t131-renderer-pre9", ProtocolVersion: 1,
		Platform: component.Platform(), Executable: "omnipus-pdfium",
		Files: files, FileListSHA256: component.FileListDigest(files),
		Trust: component.TrustOperatorRegistered, Root: root, RegisteredBy: "t131-pre9",
	}
	dir := component.RegisteredDir(home, component.KindPDFRenderer)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, component.ManifestFile), raw, 0o600))
	return root
}

func t131PreviewPDF(t *testing.T, svc *Service) (*Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	adm, err := svc.Admit(ctx, true)
	require.NoError(t, err, "T-131(b): admit")
	defer adm.Release()
	return svc.Preview(ctx, adm, Request{Name: "t131.pdf", Ext: ".pdf", Data: previewTestPDF(), Default: true})
}

// TestT131_ServiceRefusesRegisteredRootOutsideOwn — OF-4 (b): through the
// real Service, the outside-own registration yields the exact OF-4 text with
// no renderer start and no open of the renderer executable, with and without
// an active startup record (the check comes before CheckStartupGrant).
func TestT131_ServiceRefusesRegisteredRootOutsideOwn(t *testing.T) {
	for _, record := range []string{"no-startup-record", "startup-record-grants-packaged"} {
		t.Run(record, func(t *testing.T) {
			base, bin, own := t131StageProgramWorld(t)
			home := t.TempDir()
			outside := filepath.Join(base, "elsewhere")
			rendererRoot := t131PlantedRenderer(t, home, outside)
			t131NotInsideOwnService(t, rendererRoot, own, "the planted renderer root")
			opens := t131ConverterFileOpenCount(t, filepath.Join(rendererRoot, "omnipus-pdfium"))
			resolver := &component.Resolver{Home: home, Executable: bin, GOOS: "linux"}
			svc, err := New(Config{Home: home, Self: bin, Resolver: resolver})
			require.NoError(t, err)
			if record == "startup-record-grants-packaged" {
				rec := &component.StartupGrantRecord{}
				require.NoError(t, rec.AddGranted(own))
				require.NoError(t, rec.AddGranted(rendererRoot))
				component.SetStartupGrants(rec)
				t.Cleanup(func() { component.SetStartupGrants(nil) })
			}
			rendererStarts := 0
			testHookRendererStart = func(converterStart) { rendererStarts++ }
			t.Cleanup(func() { testHookRendererStart = nil })

			wantRenderer := "PDF renderer is disabled: the registered folder " + rendererRoot +
				" is outside Omnipus's own folder (" + own + "); on Linux, Omnipus uses only preview programs inside it. " +
				// D16 (team-lead 2026-11-21): spec line 984's reason text ends
				// "register that folder" with no closing period (the period in
				// the spec line belongs to the enclosing sentence).
				"Remove the registration with \"omnipus pdf-renderer unregister\", or put the renderer in a folder inside " + own + " and register that folder"
			res, previewErr := t131PreviewPDF(t, svc)
			require.NoError(t, previewErr, "T-131(b): the renderer denial is a degraded result, not an error")
			require.NotNil(t, res)
			require.Equal(t, "renderer_damaged", res.RenderReason, "T-131(b): the renderer denial reason code")
			require.Equal(t, wantRenderer, res.RenderDetail,
				"T-131(b): the renderer denial must be the OF-4 sentence word for word; got %q", res.RenderDetail)
			require.Zero(t, rendererStarts, "T-131(b): the renderer must never start")
			require.Zero(t, opens(), "T-131(b)/TA-06: the refusal must precede any open of the renderer executable")
		})
	}
}

func t131NotInsideOwnService(t *testing.T, path, own, what string) {
	t.Helper()
	inside := path == own || (len(path) > len(own) && path[:len(own)] == own && path[len(own)] == filepath.Separator)
	require.False(t, inside, "T-131(b) precondition: %s (%s) must resolve outside Omnipus's own folder %s", what, path, own)
}

// TestT131_LaunchObserverPositiveControl — TA-06: the refusal rows assert "no
// open of the renderer executable" through an inotify watch; this control
// proves the watch really sees a use. The planted renderer sits INSIDE OWN, so
// nothing refuses and the service verifies and starts it (a stub that exits 0).
// Whatever the call returns, the watch must count opens.
func TestT131_LaunchObserverPositiveControl(t *testing.T) {
	_, bin, own := t131StageProgramWorld(t)
	home := t.TempDir()
	root := t131PlantedRenderer(t, home, own)
	opens := t131ConverterFileOpenCount(t, filepath.Join(root, "omnipus-pdfium"))
	resolver := &component.Resolver{Home: home, Executable: bin, GOOS: "linux"}
	svc, err := New(Config{Home: home, Self: bin, Resolver: resolver})
	require.NoError(t, err)
	res, previewErr := t131PreviewPDF(t, svc)
	require.Positive(t, opens(),
		"TA-06 control: a real use of the renderer must be seen by the watch — without this the refusal rows zero-open assertions would be vacuous; the call returned %v / %v", res, previewErr)
}
