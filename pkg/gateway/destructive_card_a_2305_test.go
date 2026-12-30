package gateway

// Rows A1 to A7 (#2305): the card of a destructive shell command, the answer
// refusal for a time choice, the command's one-call yes, a second card for a
// second call, rm outside without the lock, and an operator ask rule.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

const destructiveResetCommand2305 = "git -C judge-fixture reset --hard"
const destructiveUncommitted2305 = "uncommitted fixture change\n"
const destructiveCommitted2305 = "committed fixture\n"

func newDestructiveHarness2305(t *testing.T, worker *l11263Provider, configure ...func(*config.Config)) *l11263Harness {
	t.Helper()
	pinNoKernelSandboxFor2181(t)
	h := newL11263Harness(t, true, config.ToolPolicyAsk,
		map[string]*l11263Provider{l11263Agent: worker}, configure...)
	h.api.approvalReg = h.reg
	return h
}

func postApprovalBody2305(t *testing.T, h *l11263Harness, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	resp := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+id, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h.api.HandleToolApprovals(resp, withUser(r, "mia"))
	return resp
}

func requireApprovalError2305(t *testing.T, resp *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	require.Equal(t, status, resp.Code, "approval answer refusal: %s", resp.Body.String())
	var body gen.ErrorResponse
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
	require.Equal(t, want, body.Error)
}

func requireOnlyPending2305(t *testing.T, h *l11263Harness, wantID string) {
	t.Helper()
	pending := h.reg.pendingApprovals()
	require.Len(t, pending, 1, "exactly one card stays open")
	require.Equal(t, wantID, pending[0].ApprovalID, "the same card stays open")
}

func requireDestructiveCard2305(t *testing.T, h *l11263Harness, chat string, entry *approvalEntry, command string) {
	t.Helper()
	require.Equal(t, "bash", entry.ToolName)
	require.Equal(t, "destructive", entry.Args["adr092_kind"], "the destructive card names its kind")
	require.Equal(t, command, entry.Args["command"])
	note, _ := entry.Args["note"].(string)
	require.NotEmpty(t, note, "the card explains what the command destroys")

	snap := reconnect2305Snapshot(t, h, chat)
	card, ok := snap[entry.ApprovalID]
	require.True(t, ok, "the reloaded chat snapshot holds the card")
	require.Equal(t, "bash", card["tool_name"])
	require.Equal(t, entry.ToolCallID, card["tool_call_id"])
	require.Equal(t, chat, card["session_id"])
	require.Equal(t, []any{"allow_once", "deny", "cancel"}, card["offered_actions"],
		"a destructive card offers no time choice")
	require.Equal(t, []any{}, card["allow_durations"],
		"allow_durations is empty on a card with no time choice")
	args, ok := card["args"].(map[string]any)
	require.True(t, ok, "card args are an object")
	require.Equal(t, "destructive", args["adr092_kind"])
	require.Equal(t, command, args["command"])
}

func requireNoStoredAllowance2305(t *testing.T, h *l11263Harness, chat string, entry *approvalEntry, command string) {
	t.Helper()
	grants := h.api.agentLoop.ApprovalGrants()
	require.False(t, grants.IsAllowedForAgent(l11263Agent, "bash", entry.Args),
		"no allowance may be stored for the card's command")
	require.False(t, grants.IsAllowedForAgent(l11263Agent, "bash", map[string]any{"command": command}),
		"no allowance may be stored for the command")
	require.False(t, grants.IsPrefixAllowed(chat, l11263Agent, "bash", "/usr/bin/git",
		[]string{"-C", "judge-fixture", "reset", "--hard"}, false),
		"no command-family allowance may be stored")
	require.Empty(t, grants.AllPathGrants(), "no path allowance may be stored")
}

func awaitPendingCall2305(t *testing.T, h *l11263Harness, callID string) *approvalEntry {
	t.Helper()
	var entry *approvalEntry
	require.Eventually(t, func() bool {
		for _, pending := range h.reg.pendingApprovals() {
			if pending.ToolCallID == callID {
				entry = pending
				return true
			}
		}
		return false
	}, 15*time.Second, 10*time.Millisecond, "the card for %s did not arrive", callID)
	return entry
}

func readFixtureFile2305(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// A1: a real git reset --hard in a work folder with a changed file raises one
// destructive card with only allow_once, deny, cancel and no durations.
func TestDestructiveCard_A1_GitResetIsOneDestructiveCard(t *testing.T) {
	worker := l11263Script(l11263Call("a1-reset", "bash", map[string]any{"command": destructiveResetCommand2305}))
	h := newDestructiveHarness2305(t, worker)
	path := prepareJudgeScratchRepo2305(t, h.workDir)
	chat := startChatModel2305(t, h, worker, false)
	entry := awaitTaskCard2305(t, h, worker, "a1-reset", "bash")
	h.requireApprovalFrameTargets(t, entry, chat, "A1: the destructive card belongs to the chat")
	requireDestructiveCard2305(t, h, chat, entry, destructiveResetCommand2305)
	require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, path),
		"the changed file stays until the card is answered")
}

// A2: a direct allow_for without scope on the destructive card is refused with
// 409, the same card stays open, the command has not run, nothing is stored.
func TestDestructiveCard_A2_AllowForExactIsRefused(t *testing.T) {
	work := l11263Script(l11263Call("a2-reset", "bash", map[string]any{"command": destructiveResetCommand2305}))
	h := newDestructiveHarness2305(t, work)
	path := prepareJudgeScratchRepo2305(t, h.workDir)
	chat := startChatModel2305(t, h, work, false)
	entry := awaitTaskCard2305(t, h, work, "a2-reset", "bash")
	h.requireApprovalFrameTargets(t, entry, chat, "A2: the destructive card belongs to the chat")

	resp := postApprovalBody2305(t, h, entry.ApprovalID, `{"action":"allow_for","duration":"3h"}`)
	requireApprovalError2305(t, resp, http.StatusConflict, "This choice is not available for this request.")
	requireOnlyPending2305(t, h, entry.ApprovalID)
	require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, path), "the command has not run")
	_, done := work.result("a2-reset")
	require.False(t, done, "the waiting call must not return after the refused choice")
	requireNoStoredAllowance2305(t, h, chat, entry, destructiveResetCommand2305)
	h.requireOneApprovalEntryTotal(t)
}

// A3: the same allow_for with scope prefix is refused the same way.
func TestDestructiveCard_A3_AllowForPrefixIsRefused(t *testing.T) {
	work := l11263Script(l11263Call("a3-reset", "bash", map[string]any{"command": destructiveResetCommand2305}))
	h := newDestructiveHarness2305(t, work)
	path := prepareJudgeScratchRepo2305(t, h.workDir)
	chat := startChatModel2305(t, h, work, false)
	entry := awaitTaskCard2305(t, h, work, "a3-reset", "bash")
	h.requireApprovalFrameTargets(t, entry, chat, "A3: the destructive card belongs to the chat")

	resp := postApprovalBody2305(t, h, entry.ApprovalID, `{"action":"allow_for","duration":"3h","scope":"prefix"}`)
	requireApprovalError2305(t, resp, http.StatusConflict, "This choice is not available for this request.")
	requireOnlyPending2305(t, h, entry.ApprovalID)
	require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, path), "the command has not run")
	_, done := work.result("a3-reset")
	require.False(t, done, "the waiting call must not return after the refused choice")
	requireNoStoredAllowance2305(t, h, chat, entry, destructiveResetCommand2305)
	h.requireOneApprovalEntryTotal(t)
}

// A4: after both refused time choices on the same card, allow_once runs the
// command once.
func TestDestructiveCard_A4_AllowOnceRunsAfterRefusedChoices(t *testing.T) {
	work := l11263Script(l11263Call("a4-reset", "bash", map[string]any{"command": destructiveResetCommand2305}))
	h := newDestructiveHarness2305(t, work)
	path := prepareJudgeScratchRepo2305(t, h.workDir)
	chat := startChatModel2305(t, h, work, false)
	entry := awaitTaskCard2305(t, h, work, "a4-reset", "bash")
	h.requireApprovalFrameTargets(t, entry, chat, "A4: the destructive card belongs to the chat")

	requireApprovalError2305(t,
		postApprovalBody2305(t, h, entry.ApprovalID, `{"action":"allow_for","duration":"3h"}`),
		http.StatusConflict, "This choice is not available for this request.")
	requireApprovalError2305(t,
		postApprovalBody2305(t, h, entry.ApprovalID, `{"action":"allow_for","duration":"3h","scope":"prefix"}`),
		http.StatusConflict, "This choice is not available for this request.")
	requireOnlyPending2305(t, h, entry.ApprovalID)
	require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, path))

	answerTaskCard2305(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
	requireToolReceipt2305(t, work, "a4-reset")
	require.Equal(t, destructiveCommitted2305, readFixtureFile2305(t, path),
		"allow_once runs the git reset once")
	requireNoStoredAllowance2305(t, h, chat, entry, destructiveResetCommand2305)
	h.requireOneApprovalEntryTotal(t)
}

// A5: the same command a second time raises a second card, and the command
// runs only after the second yes.
func TestDestructiveCard_A5_SecondCallRaisesSecondCard(t *testing.T) {
	work := l11263Script(
		l11263Call("a5-reset-1", "bash", map[string]any{"command": destructiveResetCommand2305}),
		l11263Call("a5-reset-2", "bash", map[string]any{"command": destructiveResetCommand2305}),
	)
	h := newDestructiveHarness2305(t, work)
	path := prepareJudgeScratchRepo2305(t, h.workDir)
	chat := startChatModel2305(t, h, work, false)
	first := awaitTaskCard2305(t, h, work, "a5-reset-1", "bash")
	h.requireApprovalFrameTargets(t, first, chat, "A5: the first destructive card")
	answerTaskCard2305(t, h, first.ApprovalID, "allow_once", http.StatusOK)
	requireToolReceipt2305(t, work, "a5-reset-1")
	require.Equal(t, destructiveCommitted2305, readFixtureFile2305(t, path))
	requireNoStoredAllowance2305(t, h, chat, first, destructiveResetCommand2305)

	require.NoError(t, os.WriteFile(path, []byte(destructiveUncommitted2305), 0o600))
	second := awaitPendingCall2305(t, h, "a5-reset-2")
	require.NotEqual(t, first.ApprovalID, second.ApprovalID, "the second call needs its own card")
	h.requireApprovalFrameTargets(t, second, chat, "A5: the second destructive card belongs to the chat")
	requireDestructiveCard2305(t, h, chat, second, destructiveResetCommand2305)
	require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, path),
		"the second command waits for its own yes")
	_, done := work.result("a5-reset-2")
	require.False(t, done, "the second call must not have returned before its card is answered")
	answerTaskCard2305(t, h, second.ApprovalID, "allow_once", http.StatusOK)
	requireToolReceipt2305(t, work, "a5-reset-2")
	require.Equal(t, destructiveCommitted2305, readFixtureFile2305(t, path),
		"the second yes runs the second command")
	requireNoStoredAllowance2305(t, h, chat, second, destructiveResetCommand2305)
	h.reg.mu.Lock()
	entries := len(h.reg.entries)
	h.reg.mu.Unlock()
	require.Equal(t, 2, entries, "two calls raise two cards")
}

// A6: rm on a file outside, full path, without the lock behaves as A1 to A5.
func TestDestructiveCard_A6_RmOutsideFullPathWithoutLock(t *testing.T) {
	outsideDir := t.TempDir()
	path := filepath.Join(outsideDir, "a6-outside.txt")
	require.NoError(t, os.WriteFile(path, []byte("first\n"), 0o600))
	command := "rm " + path
	work := l11263Script(
		l11263Call("a6-rm-1", "bash", map[string]any{"command": command}),
		l11263Call("a6-rm-2", "bash", map[string]any{"command": command}),
	)
	h := newDestructiveHarness2305(t, work)
	chat := startChatModel2305(t, h, work, false)
	first := awaitTaskCard2305(t, h, work, "a6-rm-1", "bash")
	h.requireApprovalFrameTargets(t, first, chat, "A6: the rm card belongs to the chat")
	requireDestructiveCard2305(t, h, chat, first, command)

	requireApprovalError2305(t,
		postApprovalBody2305(t, h, first.ApprovalID, `{"action":"allow_for","duration":"3h"}`),
		http.StatusConflict, "This choice is not available for this request.")
	requireApprovalError2305(t,
		postApprovalBody2305(t, h, first.ApprovalID, `{"action":"allow_for","duration":"3h","scope":"prefix"}`),
		http.StatusConflict, "This choice is not available for this request.")
	requireOnlyPending2305(t, h, first.ApprovalID)
	require.FileExists(t, path, "the refused choices run nothing")
	answerTaskCard2305(t, h, first.ApprovalID, "allow_once", http.StatusOK)
	requireToolReceipt2305(t, work, "a6-rm-1")
	require.NoFileExists(t, path, "the first yes deletes the outside file once")
	requireNoStoredAllowance2305(t, h, chat, first, command)

	require.NoError(t, os.WriteFile(path, []byte("second\n"), 0o600))
	second := awaitPendingCall2305(t, h, "a6-rm-2")
	require.NotEqual(t, first.ApprovalID, second.ApprovalID, "the second rm needs its own card")
	h.requireApprovalFrameTargets(t, second, chat, "A6: the second rm card belongs to the chat")
	requireDestructiveCard2305(t, h, chat, second, command)
	require.FileExists(t, path, "the second rm waits for its own yes")
	answerTaskCard2305(t, h, second.ApprovalID, "allow_once", http.StatusOK)
	requireToolReceipt2305(t, work, "a6-rm-2")
	require.NoFileExists(t, path, "the second yes deletes the file again")
	requireNoStoredAllowance2305(t, h, chat, second, command)
	h.reg.mu.Lock()
	entries := len(h.reg.entries)
	h.reg.mu.Unlock()
	require.Equal(t, 2, entries, "two rm calls raise two cards")
}

// A7: an operator's ask rule shows today's card (kind rule_ask, all four
// answers and 1h/3h/1d), and after a time choice the same command runs
// without another card.
func TestDestructiveCard_A7_OperatorAskRuleKeepsTimeChoice(t *testing.T) {
	const command = "echo rule-ask-a7"
	work := l11263Script(
		l11263Call("a7-rule-1", "bash", map[string]any{"command": command}),
		l11263Call("a7-rule-2", "bash", map[string]any{"command": command}),
	)
	h := newDestructiveHarness2305(t, work, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["bash"] = "allow"
		cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
	})
	chat := startChatModel2305(t, h, work, false)
	entry := awaitTaskCard2305(t, h, work, "a7-rule-1", "bash")
	h.requireApprovalFrameTargets(t, entry, chat, "A7: the rule_ask card belongs to the chat")
	require.Equal(t, "bash", entry.ToolName)
	require.Equal(t, "rule_ask", entry.Args["adr092_kind"])
	require.Equal(t, command, entry.Args["command"])

	snap := reconnect2305Snapshot(t, h, chat)
	card, ok := snap[entry.ApprovalID]
	require.True(t, ok, "the reloaded chat snapshot holds the rule_ask card")
	require.Equal(t, []any{"allow_once", "allow_for", "deny", "cancel"}, card["offered_actions"])
	require.Equal(t, []any{"1h", "3h", "1d"}, card["allow_durations"])

	resp := postApprovalBody2305(t, h, entry.ApprovalID,
		`{"action":"allow_for","duration":"1h","scope":"prefix"}`)
	require.Equal(t, http.StatusOK, resp.Code, "allow_for on the rule_ask card: %s", resp.Body.String())
	var answer gen.ToolApprovalResponse
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &answer))
	require.Equal(t, entry.ApprovalID, answer.ApprovalId)
	require.Equal(t, gen.ToolApprovalResponseActionAllowFor, answer.Action)
	require.NotNil(t, answer.GrantRecorded, "allow_for reports whether the allowance stuck")
	require.True(t, *answer.GrantRecorded)
	require.NotNil(t, answer.Scope, "allow_for reports the recorded scope")
	require.Equal(t, gen.ToolApprovalResponseScopePrefix, *answer.Scope)
	require.NotNil(t, answer.ExpiresAt, "a running allowance has an end")

	firstResult := requireToolReceipt2305(t, work, "a7-rule-1")
	require.Equal(t, "rule-ask-a7", strings.TrimSpace(firstResult))
	secondResult := requireToolReceipt2305(t, work, "a7-rule-2")
	require.Equal(t, "rule-ask-a7", strings.TrimSpace(secondResult),
		"after the time choice the same command runs without another card")
	h.requireOneApprovalEntryTotal(t)
	require.Empty(t, h.reg.pendingApprovals())
}
