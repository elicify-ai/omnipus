//go:build darwin || linux

package gateway

// T-88 / §3.2 point 5 (FR-049, B-62, R4 closure), rebuilt for #2054 Stage 3 on
// a live PDF renderer call: a refusal never depends on whether a preview
// runs. While a REAL preview.Service call is live, the three refusal surfaces
// (shell write approval, mount, configuration save) are attempted at three
// deterministic barriers of the renderer program's life, and each attempt
// must be refused with the §3.2 sentence naming the PDF renderer. The call
// itself must complete: pages and text reach the result and nothing is killed.
//
// Barriers (the exit-81 restart of the old LibreOffice call is gone; the
// renderer is started once per operation, so the barriers follow its starts):
//
//	a: the info start is parked before its first instruction, after the
//	   owner record says "running" (the component check is behind us)
//	c: the info start has ended; the render start is parked at entry
//	b: the render start is working (it has read its request)
//
// Only the external renderer is fake: it is a copy of this test binary
// installed as omnipus-pdfium in a registered renderer folder, speaking
// protocol v1 through pkg/preview/protocol. The launcher, scratch record,
// owner record, component check, confinement and the protocol reader run for
// real. Barrier timing is file-driven: every wait polls a file the child or
// the parent owns, with a deadline, never a fixed sleep.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

const (
	barrierRendererName = "omnipus-pdfium"
	barrierCoordFile    = "barrier-coord"
	barrierStart1       = "start-1"
	barrierStart2       = "start-2"
	barrierWorking      = "working"
	barrierReleaseA     = "release-a"
	barrierReleaseC     = "release-c"
	barrierReleaseB     = "release-b"
	barrierPageText     = "barrier page text"
)

// barrierPagePNG is the one picture the fake renderer returns, built the same
// way on both sides so the parent can compare bytes.
func barrierPagePNG() []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// The fake renderer is this test binary started under its installed name.
func init() {
	exe, err := os.Executable()
	if err != nil || filepath.Base(exe) != barrierRendererName {
		return
	}
	os.Exit(barrierRendererMain(filepath.Dir(exe)))
}

func barrierWaitFor(path string) bool {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return true
		} else if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func barrierMark(coord, name string) bool {
	return os.WriteFile(filepath.Join(coord, name), []byte("x"), 0o600) == nil
}

func barrierRendererMain(rootDir string) int {
	raw, err := os.ReadFile(filepath.Join(rootDir, barrierCoordFile))
	if err != nil {
		return 70
	}
	coord := strings.TrimSpace(string(raw))
	exists := func(name string) bool {
		_, statErr := os.Stat(filepath.Join(coord, name))
		return statErr == nil
	}
	// The renderer is started once per operation, in the order info, render,
	// text: the marker files say which start this is.
	var want protocol.Op
	switch {
	case !exists(barrierStart1):
		want = protocol.OpInfo
		if !barrierMark(coord, barrierStart1) || !barrierWaitFor(filepath.Join(coord, barrierReleaseA)) {
			return 71
		}
	case !exists(barrierStart2):
		want = protocol.OpRender
		if !barrierMark(coord, barrierStart2) || !barrierWaitFor(filepath.Join(coord, barrierReleaseC)) {
			return 72
		}
	default:
		want = protocol.OpText
	}
	req, n, err := protocol.ReadRequest(os.Stdin)
	if err != nil {
		return 73
	}
	if _, err := io.CopyN(io.Discard, os.Stdin, n); err != nil {
		return 74
	}
	fw := protocol.NewFrameWriter(os.Stdout)
	if req.Op != want {
		_ = fw.Error("unexpected_op", "barrier renderer: operation out of order")
		return 0
	}
	if fw.Meta(protocol.Meta{ProtocolVersion: protocol.Version, BuildID: "barrier-fake", PageCount: 1}) != nil {
		return 75
	}
	switch req.Op {
	case protocol.OpInfo:
		if fw.Done() != nil {
			return 76
		}
	case protocol.OpRender:
		if !barrierMark(coord, barrierWorking) || !barrierWaitFor(filepath.Join(coord, barrierReleaseB)) {
			return 77
		}
		pic := barrierPagePNG()
		payload := make([]byte, 12, 12+len(pic))
		binary.LittleEndian.PutUint32(payload[0:4], 1)
		binary.LittleEndian.PutUint32(payload[4:8], 1)
		binary.LittleEndian.PutUint32(payload[8:12], 1)
		payload = append(payload, pic...)
		if barrierRawFrame(protocol.FramePage, payload) != nil {
			return 78
		}
		// META and PAGE were written; DONE counts itself.
		var count [4]byte
		binary.LittleEndian.PutUint32(count[:], 3)
		if barrierRawFrame(protocol.FrameDone, count[:]) != nil {
			return 79
		}
	case protocol.OpText:
		if _, err := fw.Text(1, barrierPageText); err != nil || fw.Done() != nil {
			return 80
		}
	}
	return 0
}

func barrierRawFrame(typ byte, payload []byte) error {
	var h [5]byte
	h[0] = typ
	binary.LittleEndian.PutUint32(h[1:5], uint32(len(payload)))
	if _, err := os.Stdout.Write(h[:]); err != nil {
		return err
	}
	_, err := os.Stdout.Write(payload)
	return err
}

// barrierRegisterRenderer installs a copy of this test binary as the
// registered renderer's program, with a harmless library beside it, and writes
// the operator-registered manifest the resolver verifies (every file
// fingerprinted). It returns the resolved root.
func barrierRegisterRenderer(t *testing.T, home, root, self string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0o700))
	realRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	installed := filepath.Join(realRoot, barrierRendererName)
	if linkErr := os.Link(self, installed); linkErr != nil {
		in, openErr := os.Open(self)
		require.NoError(t, openErr)
		defer in.Close()
		out, createErr := os.OpenFile(installed, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
		require.NoError(t, createErr)
		_, copyErr := io.Copy(out, in)
		require.NoError(t, copyErr)
		require.NoError(t, out.Close())
	}
	lib := "libpdfium.so"
	if runtime.GOOS == "darwin" {
		lib = "libpdfium.dylib"
	}
	require.NoError(t, os.WriteFile(filepath.Join(realRoot, lib), []byte("harmless fixture, never executed: "+lib), 0o700))
	files := map[string]string{}
	for _, name := range []string{barrierRendererName, lib} {
		sum, _, hashErr := component.HashFile(filepath.Join(realRoot, name))
		require.NoError(t, hashErr)
		files[name] = sum
	}
	m := component.Manifest{
		Schema: 1, Component: component.KindPDFRenderer, Version: "test-fixture", BuildID: "test-fixture-v1", ProtocolVersion: 1,
		Platform: runtime.GOOS + "-" + runtime.GOARCH, Executable: barrierRendererName, Files: files,
		FileListSHA256: component.FileListDigest(files), Trust: component.TrustOperatorRegistered, Root: realRoot,
	}
	dir := component.RegisteredDir(home, component.KindPDFRenderer)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, component.ManifestFile), raw, 0o600))
	return realRoot
}

func waitForBarrierFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if !time.Now().Before(deadline) {
			require.FailNow(t, "barrier wait", "the renderer never reached %s", filepath.Base(path))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestRendererPreviewRefusesOverlapsPublishedDuringPreview(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	t.Setenv(config.EnvHome, api.homePath)
	home, err := filepath.EvalSymlinks(api.homePath)
	require.NoError(t, err)
	self, err := os.Executable()
	require.NoError(t, err)

	// The renderer root lives OUTSIDE Omnipus's home, inside the own folder
	// (registered manifests are discovered from home, but a root under home
	// would be refused by the older data-directory guard instead of the §3.2
	// refusal under test). It is not a packaged slot, so only the REGISTERED
	// root protects it.
	root := barrierRegisterRenderer(t, home, filepath.Join(officepreview.OwnRoot(t), "barrier-renderer"), self)
	resolver := &component.Resolver{Home: home, Executable: self}
	renderer, problem := resolver.Resolve(component.KindPDFRenderer)
	require.Nil(t, problem, "instrument: the registered fixture verifies cleanly before the preview")
	require.Equal(t, root, renderer.Root, "instrument: the protected folder is the resolved renderer root")
	svc, err := preview.New(preview.Config{Home: home, Self: self, Resolver: resolver})
	require.NoError(t, err)

	coord := filepath.Join(t.TempDir(), "coord")
	require.NoError(t, os.MkdirAll(coord, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, barrierCoordFile), []byte(coord), 0o600))

	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	workDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	approver, grants := &publishApprover{}, security.NewApprovalGrantStore()
	tool, err := tools.NewExecToolWithDeps(workDir, true, nil, tools.ExecToolDeps{
		ShellMode: publishShellMode{}, ApprovalRequester: approver, ApprovalGrants: grants,
	})
	require.NoError(t, err)
	ctx := tools.WithTurnID(tools.WithTranscriptSessionID(tools.WithAgentID(context.Background(), "agent-t88"), "session-t88"), "turn-t88")
	protected := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(protected, 0o700))

	attempts := func(barrier string) {
		t.Run(barrier, func(t *testing.T) {
			reaimAssertChromeBarrierRefusals(t, api, tool, ctx, approver, grants, home, root, protected)
		})
	}

	previewCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adm, err := svc.Admit(previewCtx, false)
	require.NoError(t, err)
	defer adm.Release()
	type outcome struct {
		result *preview.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		res, previewErr := svc.Preview(previewCtx, adm, preview.Request{Name: "barrier.pdf", Ext: ".pdf", Data: officepreview.PDF(1), Default: true})
		done <- outcome{res, previewErr}
	}()

	// Barrier a: the info start is parked before its first instruction, and the
	// owner record already says "running" (published before the go-byte).
	waitForBarrierFile(t, filepath.Join(coord, barrierStart1))
	callDir := ""
	require.Eventually(t, func() bool {
		entries, readErr := os.ReadDir(filepath.Join(home, "tmp", "preview-calls"))
		if readErr != nil {
			return false
		}
		for _, e := range entries {
			dir := filepath.Join(home, "tmp", "preview-calls", e.Name())
			raw, ownerErr := os.ReadFile(filepath.Join(dir, "owner.json"))
			if ownerErr == nil && strings.Contains(string(raw), `"state":"running"`) {
				callDir = dir
				return true
			}
		}
		return false
	}, 10*time.Second, 2*time.Millisecond, "the call must reach its running record (component check done)")
	attempts("barrier a (info start parked at entry)")
	require.NoError(t, os.WriteFile(filepath.Join(coord, barrierReleaseA), []byte("go"), 0o600))

	// Barrier c: the info start has ended; the render start is parked at entry.
	waitForBarrierFile(t, filepath.Join(coord, barrierStart2))
	attempts("barrier c (render start parked at entry)")
	require.NoError(t, os.WriteFile(filepath.Join(coord, barrierReleaseC), []byte("go"), 0o600))

	// Barrier b: the render start is working.
	waitForBarrierFile(t, filepath.Join(coord, barrierWorking))
	attempts("barrier b (render start working)")
	require.NoError(t, os.WriteFile(filepath.Join(coord, barrierReleaseB), []byte("go"), 0o600))

	select {
	case got := <-done:
		require.NoError(t, got.err, "R4: the preview must complete untouched by the refused overlaps")
		require.Equal(t, "rendered", got.result.Validity)
		require.Len(t, got.result.Pages, 1)
		require.Equal(t, barrierPagePNG(), got.result.Pages[0].PNG, "the page picture must be exactly the renderer's output")
		require.Len(t, got.result.Text, 1)
		require.Equal(t, barrierPageText, got.result.Text[0].Text)
	case <-time.After(60 * time.Second):
		t.Fatal("the preview never finished after all barriers were released")
	}
	require.Eventually(t, func() bool {
		_, statErr := os.Stat(callDir)
		return errors.Is(statErr, os.ErrNotExist)
	}, 10*time.Second, 2*time.Millisecond, "AD-8: the call's scratch folder is removed at the end")
}

// publishShellMode resolves Auto for every call — the T-88 shell attempt must
// reach the D7 pre-flight exactly as an agent's Auto-mode call would.
type publishShellMode struct{}

func (publishShellMode) ResolveShellMode(context.Context, string, string) tools.ShellMode {
	return tools.ShellModeAuto
}

// publishApprover counts every consultation: the §3.2 rule is that an
// overlapping write is NEVER offered for approval, with either answer.
type publishApprover struct {
	calls int
}

func (a *publishApprover) RequestShellApproval(_ context.Context, _, _, _, _, _ string, _ map[string]any) (bool, string, time.Duration) {
	a.calls++
	return true, "", 0 // scripted "Allow"; zero duration = approve once (loop_policy requestApprovalFor)
}
