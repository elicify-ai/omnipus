//go:build linux

package preview

// Standalone PDF halves of M1-M3/M6/M8 (spec3.9 RS-1, OF-4, SF-R2-1).
// Originals are unchanged: no preceding Office require can hide these cases.
// Real Service, resolver, permissions and startup records. The external PDF
// executable is a fixture; this file does not claim real PDF layout or an
// enforced-kernel/re-exec run. Inotify watches THAT PDF executable's inode,
// never the old converter's work-folder marker.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

func reaimPDFWorld(t *testing.T, registered bool) (home, bin, own, root string) {
	t.Helper()
	component.SetStartupGrants(nil)
	t.Cleanup(func() { component.SetStartupGrants(nil) })
	_, bin, own = t131StageProgramWorld(t)
	home = t.TempDir()
	if registered {
		return home, bin, own, t131PlantedRenderer(t, home, own)
	}
	root = filepath.Join(own, "pdfium")
	require.NoError(t, os.MkdirAll(root, 0o755))
	exe := filepath.Join(root, "omnipus-pdfium")
	require.NoError(t, os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	sum, _, err := component.HashFile(exe)
	require.NoError(t, err)
	files := map[string]string{"omnipus-pdfium": sum}
	manifest := component.Manifest{
		Schema: component.ManifestSchema, Component: component.KindPDFRenderer,
		Version: "26.8.0.3", BuildID: "reaim-pdf-observer", ProtocolVersion: 1,
		Platform: component.Platform(), Executable: "omnipus-pdfium",
		Files: files, FileListSHA256: component.FileListDigest(files), Trust: component.TrustPackaged,
	}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, component.ManifestFile), raw, 0o600))
	return home, bin, own, root
}

// reaimPDFWorldRoot stages the same world as reaimPDFWorld and returns only
// the renderer root, for the positive controls that need nothing else.
func reaimPDFWorldRoot(t *testing.T, registered bool) string {
	t.Helper()
	home, bin, own, root := reaimPDFWorld(t, registered)
	_ = home
	_ = bin
	_ = own
	return root
}

func reaimPDFNonRoot(t *testing.T) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Fatal("BLOCKED: a non-root account is required to produce the real refused read — required by office-preview-spec3.9 RS-1/T-132 and SF-R2-1")
	}
}

func reaimPDFGrantedRecord(t *testing.T, roots ...string) {
	t.Helper()
	record := &component.StartupGrantRecord{}
	for _, root := range roots {
		require.NoError(t, record.AddGranted(root), "grant must be constructed before the refused-read premise")
	}
	component.SetStartupGrants(record)
	t.Cleanup(func() { component.SetStartupGrants(nil) })
}

func reaimPDFObserveKnownExec(t *testing.T, root string) func() int {
	t.Helper()
	exe := filepath.Join(root, "omnipus-pdfium")
	// The existing helper observes inode opens, despite its converter name.
	// Direct exec is an independent known-start control, not a fingerprint
	// read or a confined-only Go hook that could miss an unconfined launch.
	observe := t131ConverterFileOpenCount(t, exe)
	before := observe()
	require.NoError(t, exec.Command(exe).Run(), "instrument: the staged PDF executable actually runs")
	require.Greater(t, observe(), before, "instrument: a real PDF exec must be visible on its own inode")
	return observe
}

func reaimPDFLock(t *testing.T, path string, restore os.FileMode) {
	t.Helper()
	require.NoError(t, os.Chmod(path, 0o000))
	t.Cleanup(func() { require.NoError(t, os.Chmod(path, restore), "restore test permissions before folder cleanup") })
	_, err := os.ReadFile(path)
	require.ErrorIs(t, err, os.ErrPermission, "instrument: %s really denies a read, not a missing file", path)
}

func reaimPDFService(t *testing.T, home, bin string) *Service {
	t.Helper()
	resolver := &component.Resolver{Home: home, Executable: bin, GOOS: "linux"}
	svc, err := New(Config{Home: home, Self: bin, Resolver: resolver})
	require.NoError(t, err)
	return svc
}

func reaimPDFRefusal(t *testing.T, svc *Service, observe func() int) *Result {
	t.Helper()
	starts := 0
	testHookRendererStart = func(converterStart) { starts++ }
	t.Cleanup(func() { testHookRendererStart = nil })
	before := observe()
	res, err := t131PreviewPDF(t, svc)
	require.NoError(t, err, "PDF program refusal degrades honestly rather than refusing the document")
	require.NotNil(t, res)
	require.Equal(t, "renderer_damaged", res.RenderReason, "spec3.9 PDF refusal reason")
	require.Empty(t, res.Pages, "a refused component may not supply page pictures")
	require.Zero(t, starts, "no confined renderer start")
	require.Equal(t, before, observe(), "no additional PDF executable opens, including an unconfined exec")
	return res
}

func reaimPDFPermissionText(t *testing.T, detail, site string, active bool) {
	t.Helper()
	// RS-1 fixes the skeleton/site and permission cause, not the incidental
	// OS error string. Assert that whole structure without copying the
	// Service's dynamic reason into an expected value.
	prefix, tail := "PDF renderer damaged (", ")"
	if active {
		prefix = "PDF renderer cannot read its program files ("
		tail = "); if Omnipus was restarted from inside the app after it was installed or registered, stop and start Omnipus (for example with your service manager); otherwise reinstall or re-register it"
	}
	pattern := "^" + regexp.QuoteMeta(prefix+site) + `[^\n]*permission denied[^\n]*` + regexp.QuoteMeta(tail) + "$"
	require.Regexp(t, pattern, detail, "exact RS-1/damaged sentence skeleton, correct source and actual permission cause")
	if !active {
		require.NotContains(t, detail, "stop and start Omnipus", "no restart instruction without an active record")
	}
}

func TestPDFPreview_RefusedRegisteredReadsKeepRecordSpecificReason(t *testing.T) {
	reaimPDFNonRoot(t)
	for _, source := range []string{"fingerprinted-file", "registered-manifest"} {
		for _, active := range []bool{false, true} {
			label := "no-record"
			if active {
				label = "active-record"
			}
			t.Run(source+"/"+label, func(t *testing.T) {
				home, bin, own, root := reaimPDFWorld(t, true)
				observe := reaimPDFObserveKnownExec(t, root)
				if active {
					reaimPDFGrantedRecord(t, own, root)
				}
				locked := filepath.Join(root, "omnipus-pdfium")
				site := "omnipus-pdfium unreadable:"
				restore := os.FileMode(0o755)
				if source == "registered-manifest" {
					locked = filepath.Join(component.RegisteredDir(home, component.KindPDFRenderer), component.ManifestFile)
					site, restore = "registered manifest unreadable:", 0o600
				}
				reaimPDFLock(t, locked, restore)
				res := reaimPDFRefusal(t, reaimPDFService(t, home, bin), observe)
				reaimPDFPermissionText(t, res.RenderDetail, site, active)
			})
		}
	}
}

func reaimPDFPackagedRefusal(t *testing.T, active bool) {
	t.Helper()
	reaimPDFNonRoot(t)
	home, bin, own, root := reaimPDFWorld(t, false)
	observe := reaimPDFObserveKnownExec(t, root)
	if active {
		reaimPDFGrantedRecord(t, own, root)
	}
	reaimPDFLock(t, filepath.Join(root, component.ManifestFile), 0o600)
	res := reaimPDFRefusal(t, reaimPDFService(t, home, bin), observe)
	reaimPDFPermissionText(t, res.RenderDetail, "packaged manifest unreadable:", active)
}

func TestPDFPreview_RefusedPackagedReadWithRecordNamesRestart(t *testing.T) {
	reaimPDFPackagedRefusal(t, true)
}

func TestPDFPreview_RefusedPackagedReadWithoutRecordStaysDamaged(t *testing.T) {
	reaimPDFPackagedRefusal(t, false)
}

func TestPDFPreview_OutsideOwnRegistrationStillRefused(t *testing.T) {
	for _, active := range []bool{false, true} {
		label := "no-record"
		if active {
			label = "active-record"
		}
		t.Run(label, func(t *testing.T) {
			base, bin, own := t131StageProgramWorld(t)
			home := t.TempDir()
			root := t131PlantedRenderer(t, home, filepath.Join(base, "elsewhere"))
			t131NotInsideOwnService(t, root, own, "the staged PDF root")
			observe := reaimPDFObserveKnownExec(t, root)
			if active {
				// Grant even the outside root: OF-4, not a missing startup grant,
				// must be the discriminator in this case.
				reaimPDFGrantedRecord(t, own, root)
			}
			res := reaimPDFRefusal(t, reaimPDFService(t, home, bin), observe)
			want := "PDF renderer is disabled: the registered folder " + root +
				" is outside Omnipus's own folder (" + own + "); on Linux, Omnipus uses only preview programs inside it. " +
				"Remove the registration with \"omnipus pdf-renderer unregister\", or put the renderer in a folder inside " + own + " and register that folder"
			require.Equal(t, want, res.RenderDetail, "OF-4's exact PDF sentence, with independently staged paths")
		})
	}
}

func TestPDFPreview_UnreadableOwnAncestorKeepsPermissionCause(t *testing.T) {
	reaimPDFNonRoot(t)
	component.SetStartupGrants(nil)
	t.Cleanup(func() { component.SetStartupGrants(nil) })
	home := t.TempDir()
	_, bin, own := stagePrivateOwnWorld(t)
	q1bCopyFile(t, resolvedSelfExecutable(t), bin, 0o755)
	root := t131PlantedRenderer(t, home, own)
	observe := reaimPDFObserveKnownExec(t, root)
	reaimPDFGrantedRecord(t, own, root)
	share := filepath.Dir(own)
	require.NoError(t, os.Chmod(share, 0o000))
	t.Cleanup(func() { require.NoError(t, os.Chmod(share, 0o700)) })
	_, err := filepath.EvalSymlinks(own)
	require.ErrorIs(t, err, os.ErrPermission, "SF-R2-1 premise: the own ancestor genuinely denies traversal")
	_, err = os.ReadFile(filepath.Join(component.RegisteredDir(home, component.KindPDFRenderer), component.ManifestFile))
	require.NoError(t, err, "instrument: the registration is still readable; this is the own-folder cause")
	res := reaimPDFRefusal(t, reaimPDFService(t, home, bin), observe)
	reaimPDFPermissionText(t, res.RenderDetail, "component folder unreadable: ", true)
	require.Contains(t, res.RenderDetail, own, "the retained permission cause names the own folder")
	require.NotContains(t, res.RenderDetail, "outside Omnipus's own folder", "permission is never reclassified as outside-own")
}

func TestPDFPreview_PackagedLaunchObserverPositiveControl(t *testing.T) {
	root := reaimPDFWorldRoot(t, false)
	reaimPDFObserveKnownExec(t, root)
}

func TestPDFPreview_RegisteredLaunchObserverPositiveControl(t *testing.T) {
	root := reaimPDFWorldRoot(t, true)
	reaimPDFObserveKnownExec(t, root)
}
