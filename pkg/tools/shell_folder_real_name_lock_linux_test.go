//go:build linux

package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFolderMountName_ShellPathRowsLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	folderMountNameLockProbe(t)
	folderMountNameShellRows(t, true)
}

func folderMountNameLockProbe(t *testing.T) {
	t.Helper()
	t.Setenv("TMPDIR", "")
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		t.Fatal("kernel lock probe ran outside the confined process")
	}
	w := newFolderMountNameShellWorld(t, folderMountNamePlain, true)
	inside := filepath.Join(w.work, "inside.txt")
	outside := filepath.Join(w.outside, "outside.txt")
	script := filepath.Join(w.work, "probe.sh")
	body := fmt.Sprintf("#!/bin/sh\nprintf in > inside.txt\nprintf out > %s\n", folderMountNameQuote(outside))
	require.NoError(t, os.WriteFile(script, []byte(body), 0o755))
	res := w.exec(t, "sh probe.sh")
	folderMountNameMustRead(t, inside, "in")
	_, err := os.Lstat(outside)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "probe must not write outside, err=%v", err)
	require.Truef(t, res.IsError, "probe write outside workspace must be refused: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "Permission denied", "probe refusal must show kernel refusal: %s", res.ForLLM)
	t.Log("kernel lock probe: inside write succeeded; outside write denied")
}
