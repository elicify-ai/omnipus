//go:build s1seams

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocumentAttachmentNoticeAndReadableDocument(t *testing.T) {
	const missing, readable = "missing.txt", "readable.txt"
	const payload = "The appointment is on Thursday at nine."
	const again = "[attached file can't be used: " + missing + ". Ask the user to attach it again.]"
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		offerToolLevels(cfg, "read_file")
		cfg.Sandbox.ToolPolicies["read_file"] = "allow"
		cfg.Agents.Defaults.RestrictToWorkspace = true
		cfg.Agents.Defaults.AllowReadOutsideWorkspace = false
	}, loopImageStep(loopFixtureCall("read-document", "read_file", map[string]any{"path": readable})), loopImageTerminal())
	readablePath := filepath.Join(f.workDir, readable)
	require.NoError(t, os.WriteFile(readablePath, []byte(payload), 0o600))
	missingPath := filepath.Join(f.workDir, missing)
	require.NoError(t, os.WriteFile(missingPath, []byte("A document that is no longer here."), 0o600))
	gone := loopImageAttachmentRef(t, f, missingPath, missing, "text/plain")
	require.NoError(t, os.Rename(missingPath, missingPath+".moved"))
	kept := loopImageAttachmentRef(t, f, readablePath, readable, "text/plain")
	sid := loopImageAttachmentTurn(t, f, gone, kept)
	requests := f.provider.Requests()
	require.Len(t, requests, 2, "the turn reached the real document reader and model follow-up")
	var userParts []string
	for _, msg := range requests[0] {
		if msg.Role == "user" {
			userParts = append(userParts, msg.Content)
		}
	}
	// The model request can also carry a separate user-role runtime message.
	// Count notices across every user-role part, not just the original prompt.
	userText := strings.Join(userParts, "\n")
	require.Equal(t, 1, strings.Count(userText, "Read the attached file using the announced path."), "the attachment prompt reached the model once")
	assert.Equal(t, 1, strings.Count(userText, again), "exactly one attach-again notice")
	assert.Equal(t, 1, strings.Count(userText, "Ask the user to attach it again."), "no duplicate notice")
	assert.NotContains(t, userText, "[attachment unavailable:")
	assert.Equal(t, 1, strings.Count(userText, "[user uploaded: "+readable+"]"), "the readable document is announced")
	assert.Equal(t, "success", f.savedCall(t, sid, "read-document").Status)
	assert.Contains(t, loopImageModelText(t, f, "read-document"), payload, "the readable document can actually be opened")
}
