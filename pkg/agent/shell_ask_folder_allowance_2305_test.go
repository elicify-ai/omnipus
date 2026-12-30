//go:build linux && goolm && stdjson

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// A folder allowance does not answer the ordinary Ask for a new shell call.
func TestShellAsk_ExistingFolderAllowanceDoesNotAnswer2305(t *testing.T) {
	old, installed := sandbox.RegisteredTurnPolicyBase()
	sandbox.RegisterTurnPolicyBase(nil)
	if installed {
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(&old) })
	}
	outside := t.TempDir()
	path := filepath.Join(outside, "not-created.txt")
	command := "printf unexpected > '" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
	args, err := json.Marshal(map[string]string{"command": command})
	require.NoError(t, err)
	const callID = "folder-allowance-write"
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(callID, "bash", string(args)),
	}).WithText("fixture turn settled")
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies = map[string]string{"bash": "ask"}
		offerToolLevels(cfg, "bash")
	})
	grant := fspolicy.PathGrant{Path: outside, Access: fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite}
	_, recorded := al.ApprovalGrants().RecordPathGrantFor("mia", grant, time.Hour)
	require.True(t, recorded)
	require.Equal(t, []fspolicy.PathGrant{grant}, al.ApprovalGrants().PathGrantsFor("fixture-session", "mia"))
	approver := &autoRecordingApprover{}
	al.SetToolApprover(approver)
	p12305Turn(t, al, "ask-with-folder-allowance")
	cards := approver.requests()
	require.Len(t, cards, 1, "the running allowance must not settle Ask")
	require.Equal(t, callID, cards[0].ToolCallID)
	require.Equal(t, "bash", cards[0].ToolName)
	require.Equal(t, command, cards[0].Args["command"])
	require.Contains(t, toolResultText(t, provider, callID), `"error":"permission_denied"`)
	_, err = os.Lstat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "denying the card must leave the file absent")
}
