// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_AutoApproveVerdict_Inside(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "agents", "self")
	if err := os.MkdirAll(agentHome, 0o755); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	t.Setenv(config.EnvHome, home)
	resolvedAgentHome, err := filepath.EvalSymlinks(agentHome)
	if err != nil {
		t.Fatalf("resolve agent home: %v", err)
	}

	tool := &ScreenshotTool{agentHome: agentHome, restrict: true}
	verdict := tools.ClassifyAutoApprove(context.Background(), "browser_screenshot", tool, nil)

	if !verdict.Run {
		t.Fatalf("want Run=true for a destination inside the agent's own work dir, got %+v", verdict)
	}
	if verdict.Class != tools.AutoVerdictClassRuns {
		t.Errorf("Class = %q, want %q", verdict.Class, tools.AutoVerdictClassRuns)
	}
	// The classify-time preview must never touch disk: it only checks
	// whether the write WOULD be permitted.
	entries, err := os.ReadDir(agentHome)
	if err != nil {
		t.Fatalf("read agent home: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("AutoApproveVerdict must not write anything, found %d entries in %q", len(entries), agentHome)
	}
	path, failure := saveInWorkFolder(context.Background(), tool.Name(), fileAccess{agentHome: tool.agentHome, restrict: tool.restrict}, screenshotFilename(), []byte("jpeg bytes"))
	if failure != nil {
		t.Fatalf("save inside configured directory: %+v", failure)
	}
	if filepath.Dir(path) != resolvedAgentHome {
		t.Errorf("saved outside the expected directory: %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "jpeg bytes" {
		t.Fatalf("saved data = %q", data)
	}
}

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_AutoApproveVerdict_Outside(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)

	tool := &ScreenshotTool{agentHome: "", restrict: true}
	verdict := tools.ClassifyAutoApprove(context.Background(), "browser_screenshot", tool, nil)

	if !verdict.Run || verdict.Class != tools.AutoVerdictClassRuns {
		t.Fatalf("destination resolution must not opt out of ordinary Auto: %+v", verdict)
	}
	path, failure := saveInWorkFolder(context.Background(), tool.Name(), fileAccess{agentHome: tool.agentHome, restrict: tool.restrict}, screenshotFilename(), []byte("jpeg bytes"))
	if path != "" || failure == nil || !failure.IsError {
		t.Fatalf("an unresolvable destination must refuse the save, got %q: %+v", path, failure)
	}
}

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_WriteScreenshot_RefusesWhenDestinationMovedOutside(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "agents", "self")
	if err := os.MkdirAll(agentHome, 0o755); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	t.Setenv(config.EnvHome, home)

	tool := &ScreenshotTool{agentHome: agentHome, restrict: true}

	verdict := tools.ClassifyAutoApprove(context.Background(), "browser_screenshot", tool, nil)
	if !verdict.Run {
		t.Fatalf("setup: want Run=true before the environment changes, got %+v", verdict)
	}

	// The environment changes between classify time and the real write.
	if err := os.Rename(agentHome, filepath.Join(home, "moved-home")); err != nil {
		t.Fatalf("move agent home: %v", err)
	}

	// The write moved (the picture write now lives in saveInWorkFolder,
	// page_picture.go); the proof stays the same: saveInWorkFolder resolves
	// the folder again and checks the write boundary before it writes, so a
	// destination that stopped resolving refuses here.
	path, failure := saveInWorkFolder(context.Background(), tool.Name(),
		fileAccess{agentHome: agentHome, restrict: true}, screenshotFilename(), []byte("jpeg bytes"))
	if failure == nil {
		t.Fatalf("want the write to refuse once the destination no longer resolves, got a write to %q", path)
	}
	if !failure.IsError {
		t.Errorf("want an error result, got %+v", failure)
	}
}

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_WriteScreenshot_RefusesUnresolvableDestination(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "agents", "self")
	if err := os.MkdirAll(agentHome, 0o755); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	t.Setenv(config.EnvHome, home)

	tool := &ScreenshotTool{agentHome: agentHome, restrict: true}

	// The real save resolves its destination: a destination that cannot be
	// resolved is refused and nothing is written.
	missing := filepath.Join(agentHome, "missing")
	path, failure := saveInWorkFolder(context.Background(), tool.Name(),
		fileAccess{agentHome: missing, restrict: true}, screenshotFilename(), []byte("jpeg bytes"))
	if failure == nil {
		t.Fatalf("want the real writer to refuse a destination that cannot be resolved, got a write to %q", path)
	}
	if !failure.IsError {
		t.Errorf("want an error result, got %+v", failure)
	}
	entries, err := os.ReadDir(agentHome)
	if err != nil {
		t.Fatalf("read agent home: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("want nothing written after a refused write, found %d entries in %q", len(entries), agentHome)
	}
}

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_WriteScreenshot_AllowsInsideDestination(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "agents", "self")
	if err := os.MkdirAll(agentHome, 0o755); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	t.Setenv(config.EnvHome, home)

	tool := &ScreenshotTool{agentHome: agentHome, restrict: true}

	// A destination inside the configured directory is saved by the ordinary
	// real writer.
	path, failure := saveInWorkFolder(context.Background(), tool.Name(),
		fileAccess{agentHome: agentHome, restrict: true}, screenshotFilename(), []byte("jpeg bytes"))
	if failure != nil {
		t.Fatalf("want the write to succeed inside the configured directory, got %+v", failure)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written file %q: %v", path, err)
	}
	if string(data) != "jpeg bytes" {
		t.Errorf("written content = %q, want %q", data, "jpeg bytes")
	}
}

// #2305 §1: ordinary screenshots run under Auto, with the write boundary checked when saving.
func TestScreenshotTool_AutoApproveVerdict_ImplementsClassifier(t *testing.T) {
	tool := &ScreenshotTool{}
	if v := tools.ClassifyAutoApprove(context.Background(), tool.Name(), tool, nil); !v.Run || v.Class != tools.AutoVerdictClassRuns {
		t.Fatalf("browser_screenshot must be registered as runs, got %+v", v)
	}
}

// TestRecord_Start_RefusesMissingFolderLeavesNoFolder: recording start
// resolves the folder through the ordinary path check before creating it. An
// unresolvable folder is refused and the missing folder itself is never
// created — the same "nothing was written" outcome the picture write
// guarantees.
func TestRecord_Start_RefusesMissingFolderLeavesNoFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	agentHome := filepath.Join(home, "agent-home")
	if err := os.MkdirAll(agentHome, 0o755); err != nil {
		t.Fatalf("make agent home: %v", err)
	}

	mgr, err := NewBrowserManager(BrowserConfig{
		ProfileDir: filepath.Join(home, "profile"),
		ExecPath:   filepath.Join(home, "no-such-chromium-binary"),
	}, security.NewSSRFChecker(nil))
	if err != nil {
		t.Fatalf("NewBrowserManager: %v", err)
	}

	missing := filepath.Join(agentHome, "missing")
	scope := turnScope{
		mgr:   mgr,
		key:   testKey,
		home:  testOwner,
		owner: testOwner,
		sid:   testSessionID,
		files: fileAccess{agentHome: missing, restrict: true},
	}

	rec, failure := startRecording(context.Background(), scope, nil, false)
	if failure == nil {
		t.Fatalf("want record start to refuse an unresolvable folder, got a recording in %q", rec.place)
	}
	if !failure.IsError {
		t.Errorf("want an error result, got %+v", failure)
	}
	if _, statErr := os.Stat(missing); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("record start refused by the path check must not create the missing folder %q (stat err=%v)", missing, statErr)
	}
}
