//go:build linux

package tools

// The linked-folder rows repeated with the kernel lock active.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFolderSpelling_LinkRowsLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	spellingProbeLock(t)
	spellingRunLinkRows(t, true)
}

func spellingProbeLock(t *testing.T) {
	t.Helper()
	t.Setenv("TMPDIR", "")
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		t.Fatal("kernel lock probe ran outside the confined process")
	}
	w := newSpellingWorldAt(t, t.TempDir(), "plain", ShellModeAsk, true)
	marker := filepath.Join(w.outside, "lock-probe")
	script := filepath.Join(w.work, "probe.sh")
	body := fmt.Sprintf("#!/bin/sh\nprintf ok > inside.txt\nprintf x > '%s'\n", marker)
	require.NoError(t, os.WriteFile(script, []byte(body), 0o755))
	res := w.exec(t, "sh probe.sh")
	_, insideErr := os.Lstat(filepath.Join(w.work, "inside.txt"))
	_, markerErr := os.Lstat(marker)
	if insideErr != nil {
		t.Fatalf("kernel lock probe did not run inside the workspace (marker err=%v tool=%s)", insideErr, spellingResultText(res))
	}
	if markerErr == nil {
		t.Fatal("kernel lock is not active: a write outside the workspace succeeded")
	}
	require.ErrorIs(t, markerErr, os.ErrNotExist)
	require.NotNil(t, res)
	require.True(t, res.IsError, "outside write must fail: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Permission denied")
	t.Log("kernel lock probe: inside write succeeded; outside write denied")
}

func spellingResultText(res *ToolResult) string {
	if res == nil {
		return "no result"
	}
	return res.ForLLM
}
