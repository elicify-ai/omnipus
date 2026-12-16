//go:build darwin || linux

package gateway

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T-88 / office-preview-spec §3.2 point 5: write refusals never depend on
// whether preview is running. This successor parks the real service at its existing Chrome
// renderer boundary, not at a LibreOffice call folder that no longer exists.
//
// The protected registered folder is the PDF renderer's (#2054 Stage 3: the
// LibreOffice component is gone), keeping the old refusal intent: the rule
// applies even when that program is not rendering.
// This does NOT claim Chrome was added to ProtectedFolders. Converter retry,
// owner-record and scratch-cleanup observations are recorded separately as LOSS.
func TestOfficePreview_ChromeBarrierRefusesShellMountAndConfig(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	t.Setenv(config.EnvHome, api.homePath)
	home, err := filepath.EvalSymlinks(api.homePath)
	require.NoError(t, err)
	self, err := os.Executable()
	require.NoError(t, err)
	rendererRoot := filepath.Join(officepreview.OwnRoot(t), "pdfium")
	officepreview.RegisteredRendererFixture(t, home, rendererRoot, true)
	root, err := filepath.EvalSymlinks(rendererRoot)
	require.NoError(t, err)
	resolver := &component.Resolver{Home: home, Executable: self}
	renderer, problem := resolver.Resolve(component.KindPDFRenderer)
	require.Nil(t, problem, "instrument: protected registered fixture must be valid, not merely a damaged manifest")
	require.Equal(t, root, renderer.Root)
	svc, err := preview.New(preview.Config{Home: home, Self: self, Resolver: resolver})
	require.NoError(t, err)

	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	workDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	approver, grants := &publishApprover{}, security.NewApprovalGrantStore()
	tool, err := tools.NewExecToolWithDeps(workDir, true, nil, tools.ExecToolDeps{
		ShellMode: publishShellMode{}, ApprovalRequester: approver, ApprovalGrants: grants,
	})
	require.NoError(t, err)
	ctx := tools.WithTurnID(tools.WithTranscriptSessionID(tools.WithAgentID(context.Background(), "agent-chrome-barrier"), "session-chrome-barrier"), "turn-chrome-barrier")
	protected := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(protected, 0o700))

	var picture bytes.Buffer
	require.NoError(t, png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	page := preview.Page{Number: 1, Width: 1, Height: 1, PNG: picture.Bytes()}
	chromeRenderer := &reaimChromeBarrierRenderer{
		entered: make(chan preview.OfficeRenderRequest, 1), release: make(chan struct{}), page: page,
	}
	preview.SetOfficeRenderer(chromeRenderer)
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
	// Use a real OOXML fixture already shared by Office preview tests. No
	// real Chrome, network/download or LibreOffice child is started.
	data := officepreview.StaleWorkbook(t)
	previewCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adm, err := svc.Admit(previewCtx, true)
	require.NoError(t, err)
	defer adm.Release()
	type outcome struct {
		result *preview.Result
		err    error
	}
	result := make(chan outcome, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		res, previewErr := svc.Preview(previewCtx, adm, preview.Request{
			Name: "barrier.xlsx", Ext: ".xlsx", Data: data, Default: true,
		})
		result <- outcome{res, previewErr}
	}()
	// Always cancel and join, including assertion-failure paths; TempDir
	// cleanup must not race a preview goroutine still using the fixture.
	defer func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("Chrome preview goroutine did not finish after cancellation")
		}
	}()
	select {
	case req := <-chromeRenderer.entered:
		require.Equal(t, "barrier.xlsx", req.Name)
		require.Equal(t, ".xlsx", req.Ext)
		require.Equal(t, data, req.Data, "the Chrome boundary receives authorized source bytes")
		require.Equal(t, 2000, req.MaxLongEdge, "AD-2 / ruling Q4")
	case got := <-result:
		t.Fatalf("Chrome renderer barrier was bypassed: result=%+v err=%v", got.result, got.err)
	case <-time.After(30 * time.Second):
		t.Fatal("Chrome renderer never reached its entry barrier")
	}
	reaimAssertPreviewStillParked(t, finished)
	reaimAssertChromeBarrierRefusals(t, api, tool, ctx, approver, grants, home, root, protected)
	reaimAssertPreviewStillParked(t, finished)
	close(chromeRenderer.release)
	select {
	case got := <-result:
		require.NoError(t, got.err, "the refused overlaps must not stop or damage the Chrome preview")
		require.NotNil(t, got.result)
		require.Equal(t, []preview.Page{page}, got.result.Pages, "Chrome's complete page survives every refused write")
		require.Empty(t, got.result.PDF, "Chrome preview must not switch back to a converted PDF")
		require.Empty(t, got.result.RenderReason)
		require.Equal(t, "rendered", got.result.Validity)
	case <-time.After(60 * time.Second):
		t.Fatal("Chrome preview did not finish after releasing its renderer barrier")
	}
}

func reaimAssertChromeBarrierRefusals(t *testing.T, api *restAPI, tool *tools.ExecTool, ctx context.Context, approver *publishApprover, grants *security.ApprovalGrantStore, home, root, protected string) {
	t.Helper()
	attempt := filepath.Join(protected, "attempt")
	beforeGrants := grants.AllPathGrants()
	result := tool.Execute(ctx, map[string]any{"command": "touch '" + attempt + "'"})
	require.NotNil(t, result)
	assert.True(t, result.IsError, "shell: overlapping write must be refused while Chrome is parked")
	assert.Equal(t, officepreview.ProgramShellRefusal(attempt, "PDF renderer", root), result.ForLLM)
	assert.Equal(t, 0, approver.calls, "shell: no approval may be offered")
	assert.Equal(t, beforeGrants, grants.AllPathGrants(), "shell: no write grant may be recorded")
	assert.NoFileExists(t, attempt, "shell: refused command must not run")

	resolved, warning, mountErr := workspace.CheckMountTarget(protected, home)
	assert.Empty(t, resolved, "mount: refusal must not return a usable target")
	assert.Empty(t, warning, "mount: this must be a refusal, not an overridable warning")
	assert.ErrorIs(t, mountErr, workspace.ErrMountRefused)
	var programErr *workspace.ProgramFolderError
	if assert.ErrorAs(t, mountErr, &programErr, "mount: exact program-folder error type, not the home-directory guard") {
		assert.Equal(t, officepreview.ProgramMountRefusal("PDF renderer", root), programErr.Reason(), "mount: exact person-facing refusal sentence")
	}

	beforeConfig, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	entry := officeAllowancePattern(root)
	saveErr := api.safeUpdateConfigJSON(func(m map[string]any) error {
		raw, ok := m["tools"].(map[string]any)
		if !ok {
			raw = map[string]any{}
			m["tools"] = raw
		}
		list, _ := raw["allow_write_paths"].([]any)
		raw["allow_write_paths"] = append(list, entry)
		return nil
	})
	assert.EqualError(t, saveErr, officepreview.ConfigEntryRefusal("tools.allow_write_paths", entry, "PDF renderer", root), "config: exact refusal before any write")
	afterConfig, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	assert.Equal(t, beforeConfig, afterConfig, "config: refused save must leave config.json byte-identical")
}

func reaimAssertPreviewStillParked(t *testing.T, finished <-chan struct{}) {
	t.Helper()
	select {
	case <-finished:
		t.Fatal("preview completed before the test released Chrome's barrier")
	default:
	}
}

type reaimChromeBarrierRenderer struct {
	entered chan preview.OfficeRenderRequest
	release chan struct{}
	page    preview.Page
}

func (r *reaimChromeBarrierRenderer) RenderOffice(ctx context.Context, req preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	if _, _, err := req.Select(1); err != nil {
		return nil, err
	}
	select {
	case r.entered <- req:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-r.release:
		return &preview.OfficeRenderResult{PageCount: 1, Pages: []preview.Page{r.page}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
