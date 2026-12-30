// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// #920 RED pack — US-3 unit level. Tests 11 and 12 of
// read-boundary-consistency-spec.md, plus DS-2 R1 checked through the real
// write tool.
//
// #2305 §1 removed the Auto-approve pin (AutoPin, RecheckAutoPin,
// AutoPinForVerdict); real tools resolve their path at execution. The read
// tools are class "runs"; the write and send tools are class "runs" too. DS-2
// rows R1, R4, R5 and 13 stay as direct tool checks.
package tools

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rbPNG writes a 1x1 PNG.
func rbPNG(t *testing.T, p string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
}

// #2305 §1: ordinary reads, inspection, and the protected-file boundary do
// not depend on a prior Auto decision on the context.
func TestReadBoundary_ReadsAndInspectionDoNotNeedAnAutoDecision(t *testing.T) {
	f := newRBFixture(t)
	outsideFile := filepath.Join(f.ext, "ext", "notes.txt")

	t.Run("R4 through the tool: read_file under a runs-class Auto decision returns the content", func(t *testing.T) {
		ctx := f.ctx
		res := f.read.Execute(ctx, map[string]any{"path": outsideFile})
		if res.IsError {
			t.Fatalf("D8: read_file under a runs-class Auto decision must return the content; got %s (err %v)", res.ForLLM, res.Err)
		}
		if !strings.Contains(res.ForLLM, "needle outside") {
			t.Fatalf("read_file under a runs-class Auto decision did not return the content:\n%s", res.ForLLM)
		}
		lr := f.list.Execute(f.ctx,
			map[string]any{"path": filepath.Join(f.ext, "ext")})
		if lr.IsError || !strings.Contains(lr.ForLLM, "notes.txt") {
			t.Fatalf("D8: list_directory under a runs-class Auto decision must list <EXT>/ext; IsError=%v: %s", lr.IsError, lr.ForLLM)
		}
	})

	t.Run("DS-2 row 13 image inspection passes both authorisation steps under a runs-class Auto decision", func(t *testing.T) {
		pic := filepath.Join(f.ext, "pic.png")
		rbPNG(t, pic)
		ctx := f.ctx
		res := f.read.Execute(ctx, map[string]any{"path": pic})
		if res.IsError {
			t.Fatalf("S-3.3: image inspection outside the workspace under a runs-class Auto decision failed: %s", res.ForLLM)
		}
		if !strings.Contains(res.ForLLM, "[image: ") || len(res.InspectionImages) != 1 {
			t.Fatalf("S-3.3: want one inspection image and an image marker, got %d images:\n%s", len(res.InspectionImages), res.ForLLM)
		}
		if rerr := res.InspectionImages[0].Reauthorize(ctx); rerr != nil {
			t.Fatalf("S-3.3: the second authorisation step must also pass, got %v", rerr)
		}
	})

	t.Run("a runs-class Auto decision never reopens the secret set", func(t *testing.T) {
		secret := filepath.Join(f.home, "master.key")
		rbWrite(t, secret, "MASTER-KEY-MATERIAL\n")
		res := f.read.Execute(f.ctx, map[string]any{"path": secret})
		if !res.IsError || strings.Contains(res.ForLLM, "MASTER-KEY-MATERIAL") {
			t.Fatalf("DS-2 row 8: master.key must stay refused under a runs-class Auto decision; IsError=%v: %s", res.IsError, res.ForLLM)
		}
	})
}

// TestWriteFile_WriteStillCatchesSwap is DS-2 R1 (S-3.5) at the tool level:
// write_file is class "runs" under Auto, then <WS>/out is swapped for a
// symlink to <EXT> before the write — the tool resolves its path at execution
// and refuses as outside scope, nothing written.
//
// Traces: S-3.5; FR-018.
func TestWriteFile_WriteStillCatchesSwap(t *testing.T) {
	f := newRBFixture(t)
	outDir := filepath.Join(f.ws, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := NewWriteFileTool(f.ws, true)
	v := ClassifyAutoApprove(f.ctx, "write_file", tool, map[string]any{"path": "out/x.txt", "content": "x"})
	if !v.Run || v.Class != AutoVerdictClassRuns {
		t.Fatalf("precondition: write_file inside the workspace must be class runs approved, got %+v", v)
	}
	if err := os.Remove(outDir); err != nil {
		t.Fatal(err)
	}
	rbSymlink(t, f.ext, outDir)

	res := tool.Execute(f.ctx,
		map[string]any{"path": "out/x.txt", "content": "PWNED"})
	if !res.IsError {
		t.Fatalf("S-3.5: the swapped write must be refused, got success: %s", res.ForLLM)
	}
	if !errors.Is(res.Err, ErrOutsideScope) {
		t.Errorf("S-3.5: refusal must be an outside-scope refusal, got err %v", res.Err)
	}
	if _, err := os.Stat(filepath.Join(f.ext, "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("S-3.5: nothing may be written under <EXT>; stat err = %v", err)
	}
}

// TestAutoApproveClasses_ReadToolsRun is test 12 (MV-5, S-3.1
// classification): the three reading tools are class "runs"; the write and
// send tools are also class "runs" (#2305 §1); ClassifyAutoApprove runs
// read_file outside the workspace with class "runs".
//
// Traces: S-3.1; FR-017.
func TestAutoApproveClasses_ReadToolsRun(t *testing.T) {
	for _, name := range []string{"read_file", "list_directory", "grep"} {
		if got := AutoApproveClassOf(name); got != AutoRuns {
			t.Errorf("AutoApproveClassOf(%q) = %s, want runs (D3, MV-5)", name, got)
		}
	}
	for _, name := range []string{"write_file", "edit_file", "append_file", "send_file", "browser_screenshot"} {
		if got := AutoApproveClassOf(name); got != AutoRuns {
			t.Errorf("AutoApproveClassOf(%q) = %s, want runs (#2305 §1)", name, got)
		}
	}

	f := newRBFixture(t)
	outside := filepath.Join(f.ext, "ext", "notes.txt")
	for _, tc := range []struct {
		name string
		tool Tool
		args map[string]any
	}{
		{"read_file", f.read, map[string]any{"path": outside}},
		{"list_directory", f.list, map[string]any{"path": filepath.Dir(outside)}},
	} {
		v := ClassifyAutoApprove(f.ctx, tc.name, tc.tool, tc.args)
		if !v.Run || v.Class != AutoVerdictClassRuns {
			t.Errorf("ClassifyAutoApprove(%s, outside the workspace) = %+v, want Run=true Class=%q (DS-2 row 7)", tc.name, v, AutoVerdictClassRuns)
		}
	}
}
