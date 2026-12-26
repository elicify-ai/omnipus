// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview"
)

// office_render_enabled_switch_test.go — issue #1302: Office previews use
// their own hidden Chrome (OfficeRenderer, office_render.go) and must not
// change when the operator switches the browser TOOLS family off
// (tools.browser.enabled=false). The only tools.browser keys an Office render
// reads are exec_path, profile_dir, prefer_packaged and trust_path_chrome
// (OfficeRenderBrowserConfig) — enabled is deliberately not among them, and
// this test pins that: flipping the switch must leave the renderer's whole
// configuration untouched, or a document preview would die as a side effect
// of disabling the agent-facing browser tools.

// TestOfficeRenderBrowserConfig_IgnoresEnabledSwitch. Two configs that
// differ ONLY in tools.browser.enabled must yield byte-equal renderer
// configurations — same exec path, same profile root, same packaged/PATH
// trust — and neither may error.
func TestOfficeRenderBrowserConfig_IgnoresEnabledSwitch(t *testing.T) {
	on := &config.Config{}
	on.Tools.Browser.Enabled = true
	on.Tools.Browser.ProfileDir = "/profiles-browsing"
	on.Tools.Browser.ExecPath = "/usr/local/bin/chrome-for-tests"
	on.Tools.Browser.PreferPackaged = true
	on.Tools.Browser.TrustPathChrome = true

	off := &config.Config{}
	off.Tools.Browser.Enabled = false
	off.Tools.Browser.ProfileDir = on.Tools.Browser.ProfileDir
	off.Tools.Browser.ExecPath = on.Tools.Browser.ExecPath
	off.Tools.Browser.PreferPackaged = on.Tools.Browser.PreferPackaged
	off.Tools.Browser.TrustPathChrome = on.Tools.Browser.TrustPathChrome

	cfgOn, err := OfficeRenderBrowserConfig(on)
	if err != nil {
		t.Fatalf("OfficeRenderBrowserConfig(enabled=true): %v", err)
	}
	cfgOff, err := OfficeRenderBrowserConfig(off)
	if err != nil {
		t.Fatalf("OfficeRenderBrowserConfig(enabled=false): %v — an Office preview must keep working while the browser tools are switched off", err)
	}
	if cfgOn != cfgOff {
		t.Fatalf("OfficeRenderBrowserConfig depends on tools.browser.enabled: enabled=true gave %+v, enabled=false gave %+v — the Office renderer runs its own hidden Chrome and must not change with the browser TOOLS switch", cfgOn, cfgOff)
	}
	if cfgOff.ExecPath != on.Tools.Browser.ExecPath {
		t.Fatalf("the renderer lost the operator's exec_path (got %q, want %q)", cfgOff.ExecPath, on.Tools.Browser.ExecPath)
	}
}

// TestOfficeRender_LaunchesWhilePoolGateClosed drives the runtime edge: the
// pool's off gate (SetBrowsingEnabled(false)) must not sit on the office
// path. Office renders launch their own hidden Chrome directly
// (office_render.go's launch seam, never BrowserPool.Acquire) — this drives
// the pool gate to its OFF state and proves the render still reaches its own
// launcher edge with the checked binary. A future edit that routed office
// launches through the pool gate would be refused before the seam and fail
// this test.
func TestOfficeRender_LaunchesWhilePoolGateClosed(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "office-test-chrome")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing the fake office chrome binary: %v", err)
	}
	profile := t.TempDir()
	r := NewOfficeRenderer(func() (BrowserConfig, error) {
		return BrowserConfig{Headless: true, ExecPath: exe, ProfileDir: profile}, nil
	}, http.NewServeMux())

	launches := 0
	r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
		if path != exe {
			t.Errorf("office launch received %q, want the checked %q", path, exe)
		}
		launches++
		// Stop at the launcher edge — the same pattern the AD-4 survivors
		// tests use; the render never reaches CDP in this test.
		return nil, errors.New("stopped at the fake launcher edge")
	}

	// The off state at its strongest: a pool whose launch gate is shut.
	pool := NewBrowserPool(t.TempDir(), BrowserConfig{})
	pool.SetBrowsingEnabled(false)
	defer pool.Shutdown()

	_, err := r.RenderOffice(context.Background(), preview.OfficeRenderRequest{Ext: ".docx"})
	if err == nil {
		t.Fatal("the fake launcher edge must stop the render before CDP")
	}
	if !strings.Contains(err.Error(), "the browser did not start") {
		t.Fatalf("the render must reach its own launcher edge while the pool gate is closed, got: %v", err)
	}
	if strings.Contains(err.Error(), "switched off in the settings") {
		t.Fatalf("the office render must not be refused by the browser-family off switch, got: %v", err)
	}
	if launches != 1 {
		t.Fatalf("the office path must launch through its own edge exactly once while the pool gate is closed (got %d)", launches)
	}
}
