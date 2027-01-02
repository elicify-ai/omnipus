//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// #2305 part one: with Auto off, sending a file with scp or rsync from a folder
// that is not connected is refused, and a yes on a card does not change that.
// This is deliberate behaviour of this change: the way to send such a file is
// to connect its folder.
//
// The call goes through the real loop in the default setup (workspace limit on,
// the shell set to Ask, Auto off). Every card that appears is answered yes. The
// test neither expects nor counts one. scp and rsync are stand-in scripts on
// PATH and the host name can never resolve, so nothing can connect.

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

const upload2305Started = "upload-2305-program-started"

// upload2305Run lets the model make one shell call, answers yes to whatever is
// asked, and returns the result of the call as the model read it.
func upload2305Run(t *testing.T, command string) string {
	t.Helper()
	args, err := json.Marshal(map[string]string{"command": command})
	require.NoError(t, err)
	const callID = "upload-2305-call"
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(callID, "bash", string(args)),
	}).WithText("fixture turn settled")
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Agents.Defaults.RestrictToWorkspace = true
		cfg.Sandbox.ToolPolicies = map[string]string{"bash": "ask"}
		offerToolLevels(cfg, "bash")
	})
	al.SetToolApprover(&autoRecordingApprover{approve: true})
	_, err = al.processDirectPrimaryForTest(context.Background(), "Use the prescribed fixture tool.", "upload-2305")
	require.NoError(t, err)
	return toolResultText(t, provider, callID)
}

func TestShellUploadAskedWithAutoOff_NotConnectedStaysRefused(t *testing.T) {
	stubs := t.TempDir()
	for _, name := range []string{"scp", "rsync"} {
		require.NoError(t, os.WriteFile(filepath.Join(stubs, name),
			[]byte("#!/bin/sh\necho "+upload2305Started+"\n"), 0o755))
	}
	t.Setenv("PATH", stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	source := filepath.Join(t.TempDir(), "report.txt")
	require.NoError(t, os.WriteFile(source, []byte("made-up report"), 0o600))

	for _, upload := range []struct{ name, program string }{
		{"scp", "scp"},
		{"rsync", "rsync -av"},
	} {
		t.Run(upload.name, func(t *testing.T) {
			// The control shows that a start would be seen in the result.
			inside := upload2305Run(t, upload.program+" inside.txt user@host.invalid:file")
			require.Contains(t, inside, upload2305Started, "control: an upload from the workspace starts")

			outside := upload2305Run(t, upload.program+" "+source+" user@host.invalid:file")
			assert.NotContains(t, outside, upload2305Started, "nothing may start")
			assert.Regexp(t, `(?i)folder[^.]*\bconnect|\bconnect[^.]*folder`, outside,
				"the refusal must say that the folder can be connected")
		})
	}
}
