//go:build linux

package preview_test

// RED2b plan — #2054 AD-4, founder Q1 A, PM 2026-12-05 rows 1 and 2:
//   - same renderer: render, add a writer, refuse with zero additional execs;
//   - a version probe publishes a mount before it exits: refuse the pipe start;
//   - a resource-only writer still overlaps the whole program root;
//   - an exec_path outside the managed layout is the checked/launched program.
// Oracle: office-preview-spec.md AD-4 + the ruled shape 1, not unfixed output.
// Service, write-authority readers, file tools, resolver, renderer/cache and
// launcher stay real. Only Chrome is the existing process-edge double. Its
// script supplies one 2x2 PNG page; no new numeric input boundary is involved.
// Cold-only, snapshotted-authority, executable-only, predicted-root and
// force-managed-only checks must fail the corresponding cases. These runtime
// rows cannot distinguish a copied check supplied with all the correct inputs
// from a shared check. The child log retains the kill-before-print limitation;
// the parent-side observer/structural row is HELD, not implemented here.
// GREEN, mutation runs and the proof-of-failability checklist defer to CHECK.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ad4ReadExecutions(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "execution evidence must be readable, not silently absent")
	return string(data)
}

func ad4RequireRenderedPage(t *testing.T, res *preview.Result, err error) {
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
	require.NoError(t, decodeErr, "the actual renderer must return the fixture's picture")
	require.Equal(t, 2, picture.Bounds().Dx(), "the Chrome double's picture is exactly 2x2")
	require.Equal(t, 2, picture.Bounds().Dy())
}

func ad4RecheckGrantWriter(t *testing.T, f ad4ChromeFixture, root, target, source string) ([]component.WriteRoot, string) {
	t.Helper()
	if source == "configured_writer" {
		pattern := "^" + regexp.QuoteMeta(root) + "(?:/|$)"
		f.settings.Tools.AllowWritePaths = []string{pattern}
		securityWrite(t, t.TempDir(), target, pattern)
		return nil, "operator write allowance " + pattern
	}
	require.Equal(t, "calling_turn_writer", source, "unknown writer fixture")
	securityWrite(t, root, target)
	return preview.TurnWriteRoots(fspolicy.FSPolicy{WorkDir: root}), "this agent's work folder"
}

func ad4RequireWriteOutsideScope(t *testing.T, work, target string, patterns ...string) {
	t.Helper()
	before, err := os.ReadFile(target)
	require.NoError(t, err)
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		compiled = append(compiled, regexp.MustCompile(pattern))
	}
	ctx := tools.WithAgentID(context.Background(), "other-writer")
	result := tools.NewWriteFileTool(work, true, compiled).Execute(ctx, map[string]any{
		"path": target, "content": "this scope must not overwrite the executable", "overwrite": true,
	})
	require.True(t, result.IsError, "resource-only authority must NOT write the executable: %s", result.ForLLM)
	require.ErrorIs(t, result.Err, tools.ErrOutsideScope, "the control must fail for scope, not an unrelated write error")
	after, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, before, after, "the denied executable write must leave the fixture intact")
}

func ad4ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

// Only generated process-edge fixtures are scripted here. afterVersion runs
// synchronously after the double successfully answers --version but before
// the wrapper exits; the real resolver waits for it. No sleep/poll/goroutine.
func ad4RecordChrome(t *testing.T, executable, starts, afterVersion string) {
	t.Helper()
	double := ad4ShellQuote(filepath.Join(filepath.Dir(executable), "chrome-double"))
	wrapper := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"${1-}\" >> " + ad4ShellQuote(starts) + "\n"
	if afterVersion != "" {
		wrapper += "if [ \"${1-}\" = --version ]; then\n" + double + " \"$@\"\n" + afterVersion + "exit 0\nfi\n"
	}
	wrapper += "exec " + double + " \"$@\"\n"
	require.NoError(t, os.WriteFile(executable, []byte(wrapper), 0o700))
}

// ad4DistinctWorkbook is officepreview.StaleWorkbook with the same entries
// and a different zip comment: other bytes (another source SHA-256, so a
// page-cache miss), the same workbook content for the renderer and docextract.
func ad4DistinctWorkbook(t *testing.T, comment string) []byte {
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

// ad4PreviewWorkbookMiss is ad4PreviewWorkbook with ad4DistinctWorkbook bytes.
func ad4PreviewWorkbookMiss(t *testing.T, f ad4ChromeFixture, caller []component.WriteRoot) (*preview.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	adm, err := f.service.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()
	return f.service.Preview(ctx, adm, preview.Request{
		Name: "program-check-miss.xlsx", Ext: ".xlsx", Data: ad4DistinctWorkbook(t, "ad4 cache miss"), Default: true,
		CallerWriteRoots: caller,
	})
}

func TestOfficeChromeProgramCheck_RechecksSameRendererAfterWriterAppears(t *testing.T) {
	double := ad4BuildChromeDouble(t)
	for _, source := range []string{"configured_writer", "calling_turn_writer"} {
		t.Run(source, func(t *testing.T) {
			// Install ONCE. Both previews below use this renderer and its warm
			// executable cache; a new renderer would miss the cold-only hole.
			f := ad4NewChromeFixture(t, double)
			res, err := ad4PreviewWorkbook(t, f, nil)
			ad4RequireRenderedPage(t, res, err)
			before := ad4ReadExecutions(t, f.starts)
			require.Equal(t, 1, strings.Count(before, "--remote-debugging-pipe\n"),
				"control: the first render must really execute Chrome")

			caller, grant := ad4RecheckGrantWriter(t, f, f.root, f.resource, source)
			// CA ruling T (6 Dec 2026): the second preview uses different file
			// bytes, so the AD-9 page cache misses and the call really reaches
			// the Chrome start; a cache hit starts no program (own row).
			res, err = ad4PreviewWorkbookMiss(t, f, caller)
			after := ad4ReadExecutions(t, f.starts)
			assert.Equal(t, before, after,
				"AD-4 row 1: a newly overlapping writer must prevent ALL additional executions, including version probes")
			assert.Nil(t, res, "AD-4 row 1: a cached renderer must refuse, not render or return text-only success")
			preview.AD4AssertChromeWriterRefusal(t, err, grant)
		})
	}
}

func TestOfficeChromeProgramCheck_RechecksAfterVersionProbePublishesWriter(t *testing.T) {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		t.Skip("does not apply on linux/arm64: the version check runs only for a downloaded Chrome and there is no downloadable Chrome build for linux/arm64; #2131, review by 20 Dec 2026 (founder 6 Dec 2026)")
	}
	f := ad4NewChromeFixture(t, ad4BuildChromeDouble(t))
	home := filepath.Dir(f.starts)
	const workspaceID, mountName = "probe-grant", "chrome-program"
	mountPath, err := workspace.MountStorePath(home, workspaceID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(mountPath), 0o700))
	entries, err := os.ReadDir(filepath.Dir(mountPath))
	require.NoError(t, err)
	require.Empty(t, entries, "before the probe there is no recorded mount or unreadable record")
	require.Nil(t, workspace.AllowedMountRoots(home, workspaceID))
	record, err := json.Marshal(map[string]any{
		"workspace_id": workspaceID, "mounts": []workspace.Mount{{Name: mountName, HostPath: f.root}},
	})
	require.NoError(t, err)
	// Model an operator's new authority at an ordered process boundary. This
	// fixture publication is not a claim that Chrome may edit the real store.
	publish := "printf '%s' " + ad4ShellQuote(string(record)) + " > " + ad4ShellQuote(mountPath) + "\n"
	ad4RecordChrome(t, filepath.Join(f.root, "chrome"), f.starts, publish)

	res, previewErr := ad4PreviewWorkbook(t, f, nil)
	require.Equal(t, []string{f.root}, workspace.AllowedMountRoots(home, workspaceID),
		"instrument: the completed version probe must publish a real, readable write authority")
	// The mount must really grant a write through the actual file tool, not
	// merely look like an authority in a mocked list.
	ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "other-writer"), workspaceID)
	written := tools.NewWriteFileTool(t.TempDir(), true).Execute(ctx, map[string]any{
		"path": f.resource, "content": "probe grant really wrote", "overwrite": true,
	})
	require.False(t, written.IsError, "the new mount must authorize the actual write: %s", written.ForLLM)
	data, err := os.ReadFile(f.resource)
	require.NoError(t, err)
	require.Equal(t, "probe grant really wrote", string(data))
	assert.Equal(t, "--version\n", ad4ReadExecutions(t, f.starts),
		"AD-4 row 1: authority appeared before the probe exited; no pipe launch or further probe may follow")
	assert.Nil(t, res, "AD-4 row 1: a mid-call writer must cause refusal, not successful fallback")
	preview.AD4AssertChromeWriterRefusal(t, previewErr, "mount "+mountName+" of workspace "+workspaceID)
}

func TestOfficeChromeProgramCheck_RefusesResourceSubfolderWriter(t *testing.T) {
	double := ad4BuildChromeDouble(t)
	for _, source := range []string{"configured_writer", "calling_turn_writer"} {
		t.Run(source, func(t *testing.T) {
			f := ad4NewChromeFixture(t, double)
			resources := filepath.Join(f.root, "resources", "locales")
			require.NoError(t, os.MkdirAll(resources, 0o700))
			target := filepath.Join(resources, "unhashed-resource.txt")
			caller, grant := ad4RecheckGrantWriter(t, f, resources, target, source)
			// Prove the write root covers a RESOURCE descendant, not the
			// executable. Comparing only the executable path would miss it.
			if source == "configured_writer" {
				pattern := "^" + regexp.QuoteMeta(resources) + "(?:/|$)"
				ad4RequireWriteOutsideScope(t, t.TempDir(), filepath.Join(f.root, "chrome"), pattern)
			} else {
				ad4RequireWriteOutsideScope(t, resources, filepath.Join(f.root, "chrome"))
			}
			res, err := ad4PreviewWorkbook(t, f, caller)
			assert.Equal(t, "", ad4ReadExecutions(t, f.starts),
				"AD-4 row 2a: a resource-only writer overlaps the PROGRAM ROOT; no version probe or launch is allowed")
			assert.Nil(t, res, "AD-4 row 2a: resource write access must refuse, not yield a successful preview")
			preview.AD4AssertChromeWriterRefusal(t, err, grant)
		})
	}
}

func ad4SelectedChrome(t *testing.T, f ad4ChromeFixture) (root, executable, starts string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(officepreview.OwnRoot(t))
	require.NoError(t, err)
	root = filepath.Join(base, "operator-selected")
	require.NoError(t, os.MkdirAll(root, 0o700))
	for _, name := range []string{"chrome-double", "fakechrome.script.json"} {
		data, readErr := os.ReadFile(filepath.Join(f.root, name))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(root, name), data, 0o700))
	}
	starts = filepath.Join(filepath.Dir(f.starts), "selected-executions.log")
	require.NoError(t, os.WriteFile(starts, []byte{}, 0o600))
	executable = filepath.Join(root, "chosen-browser")
	ad4RecordChrome(t, executable, starts, "")
	f.settings.Tools.Browser.ExecPath = executable
	// Unlike the original fixtures, this exercises a selected path without
	// force-managed enabled. ExecPath must win over the intact managed copy.
	t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "0")
	return root, executable, starts
}

func TestOfficeChromeProgramCheck_ConfiguredExecChecksSelectedProgram(t *testing.T) {
	double := ad4BuildChromeDouble(t)
	for _, location := range []string{"nonselected_managed_root", "selected_root"} {
		t.Run(location, func(t *testing.T) {
			f := ad4NewChromeFixture(t, double)
			selectedRoot, executable, selectedStarts := ad4SelectedChrome(t, f)
			require.NotEqual(t, filepath.Join(f.root, "chrome"), executable)
			writerRoot, target := f.root, f.resource
			if location == "selected_root" {
				writerRoot = selectedRoot
				target = filepath.Join(selectedRoot, "unhashed-resource.txt")
			}
			_, grant := ad4RecheckGrantWriter(t, f, writerRoot, target, "configured_writer")
			res, err := ad4PreviewWorkbook(t, f, nil)
			assert.Equal(t, "", ad4ReadExecutions(t, f.starts),
				"AD-4 row 2b: the nonselected managed copy must never execute")
			if location == "nonselected_managed_root" {
				ad4RequireRenderedPage(t, res, err)
				require.Equal(t, 1, strings.Count(ad4ReadExecutions(t, selectedStarts), "--remote-debugging-pipe\n"),
					"control: the configured executable outside the managed layout must actually render")
				return
			}
			assert.Equal(t, "", ad4ReadExecutions(t, selectedStarts),
				"AD-4 row 2b: check the ACTUALLY SELECTED program root, not the safe predicted managed root")
			assert.Nil(t, res, "AD-4 row 2b: selected-program write access must refuse, not succeed")
			preview.AD4AssertChromeWriterRefusal(t, err, grant)
		})
	}
}
