//go:build linux

package browser

// RED row 3 — #2054 AD-4, founder Q1 A; CA observer addendum 2026-12-05
// 06:30Z; PM GO 06:38Z. Refusal must precede EVERY program start, including
// the version probe and a warm renderer's pipe launch. Expected sequences
// derive from the CA's before-start observer contract, not unfixed output.
// Real: preview service, authorities/file tools, renderer/cache, resolver,
// launcher and CDP client. Only Chrome is the existing process-edge double.
// The observer records in the PARENT, never in the child or from child logs.
// A silent fixture exits 0 for the probe, then kills its own pipe process
// before printing; a late check cannot hide that start from this oracle.
// No new numeric input boundaries. GREEN, production mutation runs and the
// Proof-of-failability checklist are deferred to independent CHECK.
// This kind-only observer cannot prove executable identity, one shared check
// or full authority-input parity. Correctly supplied copied checks can pass.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ad4ParentStarts struct {
	mu    sync.Mutex
	kinds []string
}

func (s *ad4ParentStarts) record(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = append(s.kinds, kind)
}

func (s *ad4ParentStarts) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.kinds...)
}

func ad4ParentObserve(t *testing.T) *ad4ParentStarts {
	t.Helper()
	previous := chromeStartObserver
	starts := &ad4ParentStarts{}
	chromeStartObserver = starts.record
	t.Cleanup(func() { chromeStartObserver = previous })
	return starts
}

type ad4ParentFixture struct {
	service  *preview.Service
	settings *config.Config
	home     string
	root     string
	resource string
	starts   *ad4ParentStarts
}

func ad4ParentBuildDouble(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	require.NoError(t, err)
	bin := filepath.Join(t.TempDir(), "chrome-double")
	// The outer plain-heavy test job owns this process-edge fixture build;
	// no second test process, heavy job or private cache is started.
	cmd := exec.Command("go", "build", "-p", "1", "-o", bin, filepath.Join(cwd, "testdata", "fakechrome_office"))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, buildErr := cmd.CombinedOutput()
	require.NoError(t, buildErr, "building the existing process-edge Chrome double failed:\n%s", out)
	return bin
}

func ad4ParentQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

// ad4ParentManagedLayoutIsRuntimeTier says whether the managed-download layout
// is a place the runtime looks for Chrome on this machine. Chrome-for-testing
// ships a Linux build for amd64 only (installer.go::cftPlatform refuses
// linux/arm64). A fixed platform fact, independent of the product, so a break
// of managed discovery on amd64 still fails these tests.
func ad4ParentManagedLayoutIsRuntimeTier() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

func ad4ParentNewFixture(t *testing.T, double string) ad4ParentFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "1")
	base, err := filepath.EvalSymlinks(officepreview.OwnRoot(t))
	require.NoError(t, err)
	profile := filepath.Join(base, "browser", "profiles", "default")
	// The existing Linux managed-double layout, preinstalled without network.
	root := filepath.Join(InstallRootForProfileDir(profile), "131.0.6778.108", "chrome-linux64")
	require.NoError(t, os.MkdirAll(root, 0o700))
	data, err := os.ReadFile(double)
	require.NoError(t, err)
	bin := filepath.Join(root, "chrome-double")
	require.NoError(t, os.WriteFile(bin, data, 0o700))
	wrapper := "#!/bin/sh\nset -eu\nexec " + ad4ParentQuote(bin) + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "chrome"), []byte(wrapper), 0o700))
	script, err := json.Marshal(map[string]any{
		"hostPage": true, "format": "xlsx", "pages": 1, "validateZip": true,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "fakechrome.script.json"), script, 0o600))
	resource := filepath.Join(root, "unhashed-resource.txt")
	require.NoError(t, os.WriteFile(resource, []byte("original resource"), 0o600))

	settings := &config.Config{}
	settings.Tools.Browser.ProfileDir = profile
	if !ad4ParentManagedLayoutIsRuntimeTier() {
		// Chrome-for-testing has no linux/arm64 build, so the runtime never
		// scans the managed layout there. Point the documented
		// tools.browser.exec_path at the same wrapper in the same folder: the
		// program folder under test (root) and every assertion stay the same.
		settings.Tools.Browser.ExecPath = filepath.Join(root, "chrome")
	}
	previousShared := preview.Shared()
	t.Cleanup(func() { preview.SetShared(previousShared) })
	service, _, err := preview.StartGateway(home, preview.WriteAuthority{
		Config: func() *config.Config { return settings },
	})
	require.NoError(t, err)
	host := http.FileServer(http.FS(fstest.MapFS{
		"office-render.html": &fstest.MapFile{Data: []byte("<!doctype html><title>Office renderer fixture</title>")},
	}))
	// This package has no other preview-renderer installer. Each serial case
	// owns its renderer and uninstalls it; no preview-test helper is exported.
	renderer := NewOfficeRenderer(func() (BrowserConfig, error) {
		return OfficeRenderBrowserConfig(settings)
	}, host)
	preview.SetOfficeRenderer(renderer)
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
	return ad4ParentFixture{
		service: service, settings: settings, home: home, root: root,
		resource: resource, starts: ad4ParentObserve(t),
	}
}

func ad4ParentPreview(t *testing.T, f ad4ParentFixture, caller []component.WriteRoot) (*preview.Result, error) {
	t.Helper()
	return ad4ParentPreviewData(t, f, caller, officepreview.StaleWorkbook(t))
}

// ad4ParentDistinctWorkbook is officepreview.StaleWorkbook with the same
// entries and a different zip comment: other bytes (another source SHA-256,
// so a page-cache miss), the same workbook content.
func ad4ParentDistinctWorkbook(t *testing.T, comment string) []byte {
	t.Helper()
	original := officepreview.StaleWorkbook(t)
	in, err := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	require.NoError(t, err)
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range in.File {
		r, openErr := entry.Open()
		require.NoError(t, openErr)
		data, readErr := io.ReadAll(r)
		require.NoError(t, r.Close())
		require.NoError(t, readErr)
		dst, createErr := w.Create(entry.Name)
		require.NoError(t, createErr)
		_, writeErr := dst.Write(data)
		require.NoError(t, writeErr)
	}
	require.NoError(t, w.SetComment(comment))
	require.NoError(t, w.Close())
	distinct := out.Bytes()
	require.NotEqual(t, sha256.Sum256(original), sha256.Sum256(distinct),
		"instrument: the miss workbook must have another source digest, or the page cache answers")
	return distinct
}

func ad4ParentPreviewData(t *testing.T, f ad4ParentFixture, caller []component.WriteRoot, data []byte) (*preview.Result, error) {
	t.Helper()
	// A safety deadline, not a timing oracle; assertions count parent events.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	adm, err := f.service.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()
	return f.service.Preview(ctx, adm, preview.Request{
		Name: "parent-start.xlsx", Ext: ".xlsx", Data: data, Default: true,
		CallerWriteRoots: caller,
	})
}

func ad4ParentWrite(t *testing.T, ctx context.Context, work, target string, patterns ...*regexp.Regexp) {
	t.Helper()
	written := tools.NewWriteFileTool(work, true, patterns).Execute(ctx, map[string]any{
		"path": target, "content": "row 3 authority really wrote", "overwrite": true,
	})
	require.False(t, written.IsError, "instrument: the REAL file tool must be able to write: %s", written.ForLLM)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "row 3 authority really wrote", string(data))
}

func ad4ParentGrantWriter(t *testing.T, f ad4ParentFixture, source string) ([]component.WriteRoot, string) {
	t.Helper()
	ctx := tools.WithAgentID(context.Background(), "other-writer")
	if source == "configured_writer" {
		pattern := "^" + regexp.QuoteMeta(f.root) + "(?:/|$)"
		f.settings.Tools.AllowWritePaths = []string{pattern}
		ad4ParentWrite(t, ctx, t.TempDir(), f.resource, regexp.MustCompile(pattern))
		return nil, "operator write allowance " + pattern
	}
	require.Equal(t, "calling_turn_writer", source)
	ad4ParentWrite(t, ctx, f.root, f.resource)
	return preview.TurnWriteRoots(fspolicy.FSPolicy{WorkDir: f.root}), "this agent's work folder"
}

func ad4ParentRequireRefusal(t *testing.T, res *preview.Result, err error, grant string) {
	t.Helper()
	assert.Nil(t, res, "AD-4 row 3: refusal must not become rendered/text-only success")
	require.Error(t, err, "AD-4 row 3: program-folder write authority must REFUSE the preview")
	// preview.failure/failDocument are private to preview. Assert the public
	// refusal semantics here; rows 1/2 separately pin its exact private kind.
	require.Contains(t, err.Error(), "agent can write")
	require.Contains(t, err.Error(), grant)
	require.Contains(t, err.Error(), "disabled until that access is removed")
}

func ad4ParentRequireRendered(t *testing.T, res *preview.Result, err error) {
	t.Helper()
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Equal(t, "rendered", res.Validity)
	require.Empty(t, res.RenderReason)
	require.Equal(t, 1, res.PageCount, "the process-edge fixture supplies one sheet")
	require.Equal(t, 1, res.First)
	require.Equal(t, 1, res.Last)
	require.Len(t, res.Pages, 1)
	require.Equal(t, 1, res.Pages[0].Number)
	picture, decodeErr := png.Decode(bytes.NewReader(res.Pages[0].PNG))
	require.NoError(t, decodeErr)
	require.Equal(t, 2, picture.Bounds().Dx(), "the existing Chrome double draws a 2x2 PNG")
	require.Equal(t, 2, picture.Bounds().Dy())
}

func ad4ParentPublishMountOnProbe(t *testing.T, f ad4ParentFixture) (workspaceID, grant string) {
	t.Helper()
	const id, name = "parent-probe-grant", "chrome-program"
	path, err := workspace.MountStorePath(f.home, id)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	require.Empty(t, entries, "the probe starts with no mount or unreadable record")
	require.Nil(t, workspace.AllowedMountRoots(f.home, id))
	record, err := json.Marshal(map[string]any{
		"workspace_id": id, "mounts": []workspace.Mount{{Name: name, HostPath: f.root}},
	})
	require.NoError(t, err)
	bin := ad4ParentQuote(filepath.Join(f.root, "chrome-double"))
	// Publish only AFTER the double successfully answers --version, and
	// BEFORE this wrapper exits and the real resolver can try the pipe.
	// This simulates operator authority, not a Chrome permission to edit it.
	wrapper := "#!/bin/sh\nset -eu\nif [ \"${1-}\" = --version ]; then\n" + bin + " \"$@\"\n" +
		"printf '%s' " + ad4ParentQuote(string(record)) + " > " + ad4ParentQuote(path) + "\nexit 0\nfi\n" +
		"exec " + bin + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "chrome"), []byte(wrapper), 0o700))
	return id, "mount " + name + " of workspace " + id
}

func TestOfficeChromeProgramCheck_ParentStartObserver(t *testing.T) {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		t.Skip("does not apply on linux/arm64: the version check runs only for a downloaded Chrome and there is no downloadable Chrome build for linux/arm64; #2131, review by 20 Dec 2026 (founder 6 Dec 2026)")
	}
	// Do NOT parallelise: this test owns the package observer and preview's
	// process-global service/renderer. Each subtest restores the observer.
	double := ad4ParentBuildDouble(t)
	t.Run("allowed_control_observes_probe_then_launch", func(t *testing.T) {
		f := ad4ParentNewFixture(t, double)
		require.Equal(t, []string{}, f.starts.snapshot(), "instrument: initially zero parent starts")
		res, err := ad4ParentPreview(t, f, nil)
		ad4ParentRequireRendered(t, res, err)
		require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot(),
			"instrument: the real Office path must observe BOTH starts exactly once and in order")
	})

	for _, stage := range []string{"cold", "warm"} {
		for _, source := range []string{"configured_writer", "calling_turn_writer"} {
			t.Run(stage+"_"+source, func(t *testing.T) {
				f := ad4ParentNewFixture(t, double)
				want := []string{}
				if stage == "warm" {
					res, err := ad4ParentPreview(t, f, nil)
					ad4ParentRequireRendered(t, res, err)
					want = []string{"probe", "launch"}
					require.Equal(t, want, f.starts.snapshot(), "warm-up must execute both real start paths")
				}
				caller, grant := ad4ParentGrantWriter(t, f, source)
				// CA ruling T (6 Dec 2026): other file bytes, so the AD-9 page
				// cache misses and the warm call really reaches the Chrome start.
				res, err := ad4ParentPreviewData(t, f, caller, ad4ParentDistinctWorkbook(t, "ad4 parent cache miss"))
				assert.Equal(t, want, f.starts.snapshot(),
					"AD-4 row 3: refusal must precede EVERY parent start; no new probe/launch even if the child dies silently")
				ad4ParentRequireRefusal(t, res, err, grant)
			})
		}
	}

	t.Run("cache_hit_starts_no_program", func(t *testing.T) {
		// CA ruling T, new row: the same bytes again are answered from the
		// AD-9 page cache, and the parent observes ZERO further starts.
		f := ad4ParentNewFixture(t, double)
		res, err := ad4ParentPreview(t, f, nil)
		ad4ParentRequireRendered(t, res, err)
		require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot(), "instrument: the first preview really starts Chrome")
		res, err = ad4ParentPreview(t, f, nil)
		ad4ParentRequireRendered(t, res, err)
		assert.Equal(t, []string{"probe", "launch"}, f.starts.snapshot(),
			"AD-9 / ruling T: a page-cache hit must start no program at all (no probe, no launch)")
	})

	t.Run("silent_killed_child_cannot_hide_a_late_check", func(t *testing.T) {
		f := ad4ParentNewFixture(t, double)
		// Neither branch prints ANY output. The probe succeeds silently;
		// the pipe process kills only itself, deterministically before any
		// child log could exist. The parent observer remains the sole oracle.
		wrapper := "#!/bin/sh\nif [ \"${1-}\" = --version ]; then\nexit 0\nfi\nkill -KILL \"$$\"\n"
		require.NoError(t, os.WriteFile(filepath.Join(f.root, "chrome"), []byte(wrapper), 0o700))
		caller, grant := ad4ParentGrantWriter(t, f, "configured_writer")
		res, err := ad4ParentPreview(t, f, caller)
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"AD-4 row 3: a parent-recorded start is forbidden even when the child is killed before its first print")
		ad4ParentRequireRefusal(t, res, err, grant)
	})

	t.Run("writer_between_probe_and_launch", func(t *testing.T) {
		f := ad4ParentNewFixture(t, double)
		id, grant := ad4ParentPublishMountOnProbe(t, f)
		res, err := ad4ParentPreview(t, f, nil)
		require.Equal(t, []string{f.root}, workspace.AllowedMountRoots(f.home, id),
			"instrument: version completion publishes a real mount before the next start")
		ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "other-writer"), id)
		ad4ParentWrite(t, ctx, t.TempDir(), f.resource)
		assert.Equal(t, []string{"probe"}, f.starts.snapshot(),
			"AD-4 row 3: checking only the first start is insufficient; the newly unsafe pipe must never reach its start")
		ad4ParentRequireRefusal(t, res, err, grant)
	})
}
