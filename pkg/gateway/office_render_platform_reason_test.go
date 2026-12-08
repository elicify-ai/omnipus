// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// RED tests - Stage 3 review item 1 (lane XT1), CA ruling 23:50Z
// (decisions/2026-12-06-ca-2054-stage3-map-and-spec-check.md lines 133-137).
// On Windows the preview must carry the reason platform_unsupported, not
// browser_missing; Linux and macOS keep browser_missing when no browser is
// found. Both rows go through the real preview.Service, so the reason a person
// would see on the card is the reason asserted here.
//
// Note for the developer: TestOfficeRendererPlatform_WindowsStandInExplainsTextOnly
// and TestOfficeRendererPlatform_WindowsPreviewKeepsDOCXText
// (office_render_platform_test.go) still pin the old reason ("browser_missing"
// and *preview.BrowserMissingError) for the Windows stand-in. They contradict
// the ruling and are NOT changed by this lane; they need a ruled change row in
// the fix commit.

// previewOfficeWith runs one real DOCX preview with the given installed
// renderer (nil = none) and returns the result.
func previewOfficeWith(t *testing.T, renderer preview.OfficeRenderer) *preview.Result {
	t.Helper()
	home := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find executable: %v", err)
	}
	svc, err := preview.New(preview.Config{
		Home: home, Self: self,
		Resolver: &component.Resolver{Home: home, Executable: self},
	})
	if err != nil {
		t.Fatalf("create the real preview service: %v", err)
	}
	// Process-global renderer: no t.Parallel in these tests.
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
	if renderer == nil {
		preview.SetOfficeRenderer(nil)
	} else {
		preview.SetOfficeRenderer(renderer)
	}
	ctx := context.Background()
	adm, err := svc.Admit(ctx, true)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	defer adm.Release()
	res, err := svc.Preview(ctx, adm, preview.Request{
		Name: "reason.docx", Ext: ".docx", Data: officePdfData(t, "Reason test paragraph."), Default: true,
	})
	if err != nil {
		t.Fatalf("preview must return text, not an error: %v", err)
	}
	if res == nil {
		t.Fatal("nil preview result")
	}
	return res
}

// noBrowserRenderer stands for the real Linux/macOS renderer when no Chrome can
// be resolved: it returns the same typed error pkg/tools/browser/office_render.go
// returns in that case.
type noBrowserRenderer struct{}

func (noBrowserRenderer) RenderOffice(context.Context, preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	return nil, &preview.BrowserMissingError{Detail: "no Chrome found"}
}

// Windows row (RED on d15181cf5: the reason is browser_missing).
func TestOfficeRendererPlatform_WindowsReasonIsPlatformUnsupported(t *testing.T) {
	res := previewOfficeWith(t, windowsOfficeRenderer{})
	if res.RenderReason != "platform_unsupported" {
		t.Errorf("Windows stand-in RenderReason = %q; want %q (CA ruling 23:50Z item 1)", res.RenderReason, "platform_unsupported")
	}
	if len(res.Pages) != 0 || !res.OfficeText {
		t.Errorf("Windows keeps text only: pages=%d officeText=%t", len(res.Pages), res.OfficeText)
	}
	if !strings.Contains(strings.ToLower(res.RenderDetail), "windows") {
		t.Errorf("Windows detail %q must still name Windows", res.RenderDetail)
	}
}

// Linux/macOS row (guard: green on the head and after the fix). A machine
// without a browser still gets browser_missing, not platform_unsupported.
func TestOfficeRendererPlatform_NoBrowserStillReportsBrowserMissing(t *testing.T) {
	res := previewOfficeWith(t, noBrowserRenderer{})
	if res.RenderReason != "browser_missing" {
		t.Errorf("no-browser RenderReason = %q; want %q (Linux/macOS keep the true cause)", res.RenderReason, "browser_missing")
	}
}

// Guard: no renderer installed at all (lite build) is also browser_missing.
func TestOfficeRendererPlatform_NoRendererInstalledStillReportsBrowserMissing(t *testing.T) {
	res := previewOfficeWith(t, nil)
	if res.RenderReason != "browser_missing" {
		t.Errorf("no-renderer RenderReason = %q; want %q", res.RenderReason, "browser_missing")
	}
}
