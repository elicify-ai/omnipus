package agent

// parity_s001_upload_card_test.go — S-001.11, the approval card for
// browser_upload_file (FR-036's finished-but-held-back upload tool, shipped
// registered with the global permission "ask" — FR-043).
//
// Oracle: the spec's scenario row —
//
//	S-001.11: "permission 'ask', a person in the chat, Auto-approve off |
//	upload `cat.png` | The usual approval card with the path; after 'yes'
//	attached; after 'no' nothing reached the page."
//
// The row lives in pkg/agent because the card is DECIDED here: the ask gate
// (loop_policy.go::CheckGrantOrRequestApproval) raises the request and the
// person's answer lets the call run or refuses it before the browser package
// is reached. The rest
// is real: the loop, the policy compositor, a real headless Chrome through
// the loop's own factory (parity_s022's shape), the shared /upload page, and
// a real cat.png in the workspace's work dir. The model is a script.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// s001UploadPath is the shared fixture's upload page with ?auto: the page
// sends the chosen file to the server the moment the field changes, so
// "the file reached the page" is answered by the server's own receipt, not
// by reading the tool's prose.
const s001UploadPath = "/upload?auto"

// s001UploadCardRun drives one S-001.11 turn: ToolSearch loads the two tools
// the way a real agent takes them, the page is opened, and the scripted model
// calls browser_upload_file with cat.png. It returns the upload call's answer
// text and the fixture server (for the page's and the server's own records).
// The card assertions — exactly one request, the upload's name, the path on
// it — run here, common to both answers.
func s001UploadCardRun(t *testing.T, approve bool) (string, *browserpages.Server) {
	t.Helper()
	srv := browserpages.Start(t)

	provider := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["browser_navigate","browser_upload_file"]}`).
		WithToolCall("browser_navigate", fmt.Sprintf(`{"url":%q}`, srv.MainURL(s001UploadPath))).
		WithToolCall("browser_upload_file", `{"path":"cat.png","selector":"#photo"}`).
		WithText("done")
	al, _ := parityS022Loop(t, provider, false, true, nil) // Auto-approve OFF, real Chrome
	parityS043SetAskPolicies(t, al)                        // upload on "ask" (S-001.11's given)
	// The page must open for the row to run at all: a loop built straight
	// from a config carries no global ceiling entries, so an agent map with
	// only the ask tools leaves the navigate with no entry anywhere and the
	// run fails it closed (/upload never opened, the upload found no
	// field). Give the navigate its explicit allow beside the four asks —
	// storing a policy map replaces the whole one, so the ask entries go in
	// again with it.
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	policies := map[string]config.ToolPolicy{"browser_navigate": config.ToolPolicyAllow}
	for _, name := range parityS043FourNames {
		policies[name] = config.ToolPolicyAsk
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})

	// cat.png in the workspace's work dir — the turn's file tools are rooted
	// there (resolveTurnWorkDirOrRefuse), so the relative path resolves like
	// read_file. Written into BOTH fixture workspaces: the turn's own
	// workspace is FindForAgentPreferring's pick among mia's memberships and
	// is not pinned from the outside, and the file is the same either way.
	for _, wsID := range []string{testHarnessWorkspaceMembershipID} {
		workDir, err := workspace.EnsureWorkDir(omnipusHome(), wsID)
		require.NoError(t, err, "fixture: the work dir of %s must exist", wsID)
		require.NoError(t, os.WriteFile(filepath.Join(workDir, "cat.png"), parityS022PNG, 0o600),
			"fixture: write cat.png into %s", wsID)
	}

	approver := &autoRecordingApprover{approve: approve}
	al.SetToolApprover(approver)

	_, err := al.processDirectPrimaryForTest(context.Background(), "attach cat.png to the page", "s001-11")
	require.NoError(t, err, "the turn must run to its end")

	reqs := approver.requests()
	require.Len(t, reqs, 1, "S-001.11: exactly one approval card for the upload; got %v", reqs)
	require.Equal(t, "browser_upload_file", reqs[0].ToolName, "the card is for the upload")
	require.Equal(t, "mia", reqs[0].AgentID, "the card names the agent")
	path, _ := reqs[0].Args["path"].(string)
	require.Equal(t, "cat.png", path, "S-001.11: the usual card shows the path")

	return toolResultText(t, provider, "browser_upload_file-0"), srv
}

// TestParity_S001_11_UploadCard_YesAttaches — after "yes" the file is
// attached: the answer names it, the page chose it, and the server received
// exactly cat.png once (the page's ?auto send).
func TestParity_S001_11_UploadCard_YesAttaches(t *testing.T) {
	text, srv := s001UploadCardRun(t, true)

	require.NotContains(t, text, "permission_denied",
		"after 'yes' the upload runs; got: %s", text)
	require.Contains(t, text, "cat.png",
		"S-001.11: after 'yes' attached — the answer names the file; got: %s", text)

	// The page chose the file (its own change record), and the server
	// received exactly cat.png once — the fetch lands after the answer,
	// like every beacon.
	require.Len(t, srv.Of("file-chosen"), 1, "the page saw the file chosen")
	require.Eventually(t, func() bool {
		return len(srv.UploadsReceived()) == 1
	}, 5*time.Second, 50*time.Millisecond, "the page sent the file to the server")
	received := srv.UploadsReceived()[0]
	require.Equal(t, "cat.png", received["name"], "the server received cat.png")
	require.Equal(t, len(parityS022PNG), received["bytes"], "the server received the whole file")
}

// TestParity_S001_11_UploadCard_NoNothingReachesThePage — after "no" the
// call is refused before the browser package is reached: the answer is the
// permission denial, the page never saw a file, the server received nothing.
func TestParity_S001_11_UploadCard_NoNothingReachesThePage(t *testing.T) {
	text, srv := s001UploadCardRun(t, false)

	require.Contains(t, text, "permission_denied",
		"S-001.11: after 'no' the call is refused; got: %s", text)
	require.Empty(t, srv.Of("file-chosen"),
		"nothing reached the page: the page never saw a file chosen")
	require.Empty(t, srv.UploadsReceived(),
		"nothing reached the page: the server received no file")
}
