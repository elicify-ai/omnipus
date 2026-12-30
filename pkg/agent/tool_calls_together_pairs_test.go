package agent

// B11 (#2486): pairs of built-in tool calls sent together.
//
// Expected values come from docs/internal/specs/2486-tool-calls-together.md:
// the tool table (T / K / O), "Files and notes", B11 and its common-gate
// result-only list. Each overlap case proves two bodies open at once inside
// the real tool bodies and that the second can finish first.

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// startTogetherTurnInWorkspace starts one real turn on a fresh chat session
// bound to the harness workspace, so workspace-scoped tools (knowledge, task,
// plan, memory rooms, mail) resolve that workspace.
func startTogetherTurnInWorkspace(t *testing.T, al *AgentLoop, base context.Context) *togetherTurn {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: the loop must have its shared session store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "SETUP: create the transcript session")
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}),
		"SETUP: bind the transcript session to the test workspace")
	_, err = workspace.EnsureWorkDir(omnipusHome(), ws)
	require.NoError(t, err, "SETUP: prepare the workspace work dir")
	run := &togetherTurn{al: al, inst: inst, store: store, sid: meta.ID, done: make(chan struct{})}
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 60*time.Second)
	go func() {
		defer close(run.done)
		run.resp, run.err = al.runAgentLoop(ctx, inst, processOptions{
			SessionKey:          "together-" + meta.ID,
			Channel:             "webchat",
			ChatID:              meta.ID,
			WorkspaceID:         ws,
			UserMessage:         "run the scripted tool calls",
			DefaultResponse:     defaultResponse,
			TranscriptSessionID: meta.ID,
			TranscriptStore:     store,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.done:
		case <-time.After(15 * time.Second):
			t.Errorf("turn %s did not finish within 15s of cleanup", meta.ID)
		}
	})
	return run
}

// togetherHoldInGate enters the gate on path, marks the body as arrived, and
// holds until the test releases that path or ctx ends.
func togetherHoldInGate(gate *togetherGate, ctx context.Context, path string) {
	gate.arrive(path)
	defer gate.leave(path)
	gate.holdContext(ctx, path)
}

// togetherSlots hands each call the next numbered gate path, for tool bodies
// whose existing dependency callback carries no per-call argument to key on.
type togetherSlots struct {
	prefix string
	gate   *togetherGate
	next   atomic.Int32
}

func newTogetherSlots(t *testing.T, prefix string, count int) (*togetherSlots, *togetherGate) {
	t.Helper()
	s := &togetherSlots{prefix: prefix}
	paths := make([]string, count)
	for i := range paths {
		paths[i] = s.pathAt(i)
	}
	gate := newTogetherGate(paths...)
	t.Cleanup(gate.releaseAll)
	s.gate = gate
	return s, gate
}

func (s *togetherSlots) pathAt(i int) string { return fmt.Sprintf("%s-%d", s.prefix, i) }

func (s *togetherSlots) hold(ctx context.Context) {
	n := int(s.next.Add(1)) - 1
	path := s.pathAt(n)
	s.gate.arrive(path)
	defer s.gate.leave(path)
	s.gate.holdContext(ctx, path)
}

func togetherWaitSlotsOverlap(t *testing.T, gate *togetherGate, slots *togetherSlots, expected string) {
	t.Helper()
	togetherWaitOverlap(t, gate, []string{slots.pathAt(0), slots.pathAt(1)}, expected)
}

// togetherReleaseEnteredSecondFirst releases whichever body entered second,
// waits for it to finish while the first stays open, then releases the first.
func togetherReleaseEnteredSecondFirst(t *testing.T, gate *togetherGate, expected string) {
	t.Helper()
	entered := gate.enteredPaths()
	if len(entered) != 2 {
		gate.releaseAll()
		t.Fatalf("expected 2 %s bodies open at one gate; entered: %v", expected, entered)
	}
	first, second := entered[0], entered[1]
	gate.releaseOne(second)
	if _, ok := waitTogetherFinishedPath(gate, second, togetherSettleWait); !ok {
		gate.releaseAll()
		t.Fatalf("expected the second %s body (%q) to finish first while %q stayed open; finished so far: %v",
			expected, second, first, gate.finishedPaths())
	}
	gate.releaseOne(first)
	if _, ok := waitTogetherFinishedPath(gate, first, togetherSettleWait); !ok {
		gate.releaseAll()
		t.Fatalf("expected the first %s body (%q) to finish after %q; finished so far: %v",
			expected, first, second, gate.finishedPaths())
	}
}

func togetherWaitTurnFinished(t *testing.T, turn *togetherTurn, expected string) {
	t.Helper()
	if !turn.wait(togetherSettleWait) {
		t.Fatalf("expected the turn to finish after the %s bodies were released; it did not end in %s",
			expected, togetherSettleWait)
	}
	require.NoError(t, turn.err, "the turn must finish without an error after the %s bodies were released", expected)
}

func togetherToolResultCount(t *testing.T, provider *testutil.ScenarioProvider, callID string) int {
	t.Helper()
	n := 0
	for _, m := range provider.LastMessages() {
		if m.Role == "tool" && m.ToolCallID == callID {
			n++
		}
	}
	return n
}

// togetherRunGatedPair starts one workspace turn and requires both path-keyed
// bodies to meet, the second to finish first, and each call to receive its
// own distinct fixture value and not its sibling's.
func togetherRunGatedPair(
	t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider,
	gate *togetherGate, paths []string, expected, callA, callB, wantA, wantB string,
) {
	t.Helper()
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitOverlap(t, gate, paths, expected)
	togetherReleaseSecondFirst(t, gate, paths[0], paths[1])
	togetherWaitTurnFinished(t, turn, expected)
	togetherAssertOwnResult(t, provider, callA, wantA, wantB)
	togetherAssertOwnResult(t, provider, callB, wantB, wantA)
}

// togetherRunSlotPair starts one workspace turn and requires two slot-gated
// bodies to meet, the second to finish first, and each call to receive its own
// value.
func togetherRunSlotPair(
	t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider,
	slots *togetherSlots, gate *togetherGate,
	expected, callA, callB, wantA, wantB string,
) {
	t.Helper()
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitSlotsOverlap(t, gate, slots, expected)
	togetherReleaseEnteredSecondFirst(t, gate, expected)
	togetherWaitTurnFinished(t, turn, expected)
	togetherAssertOwnResult(t, provider, callA, wantA, wantB)
	togetherAssertOwnResult(t, provider, callB, wantB, wantA)
}

// togetherRunSlotPairEqual is togetherRunSlotPair for no-argument tools whose
// two calls return identical content; it asserts the expected content on both
// results and that both results are equal.
func togetherRunSlotPairEqual(
	t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider,
	slots *togetherSlots, gate *togetherGate,
	expected, callA, callB string, wants ...string,
) {
	t.Helper()
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitSlotsOverlap(t, gate, slots, expected)
	togetherReleaseEnteredSecondFirst(t, gate, expected)
	togetherWaitTurnFinished(t, turn, expected)
	gotA := toolResultText(t, provider, callA)
	gotB := toolResultText(t, provider, callB)
	for _, want := range wants {
		assert.Contains(t, gotA, want, "call %s must return the expected content %q; got: %s", callA, want, gotA)
		assert.Contains(t, gotB, want, "call %s must return the expected content %q; got: %s", callB, want, gotB)
	}
	assert.Equal(t, gotA, gotB, "no-argument calls %s and %s must return the same content", callA, callB)
}

// runTogetherBuiltinPairs drives the B11 subtests from the named test entry in
// tool_calls_together_test.go.
func runTogetherBuiltinPairs(t *testing.T) {
	t.Run("search_web overlaps and second finishes first", togetherPairOverlapSearchWeb)
	t.Run("fetch_url overlaps and second finishes first", togetherPairOverlapFetchURL)
	t.Run("get_task overlaps and second finishes first", togetherPairOverlapGetTask)
	t.Run("list_jobs overlaps and second finishes first", togetherPairOverlapListJobs)
	t.Run("find_skills overlaps and second finishes first", togetherPairOverlapFindSkills)
	t.Run("knowledge_describe overlaps and second finishes first", togetherPairOverlapKnowledgeDescribe)
	t.Run("read_inbox overlaps and second finishes first", togetherPairOverlapReadInbox)
	t.Run("search_email overlaps and second finishes first", togetherPairOverlapSearchEmail)
	t.Run("list_email_attachments overlaps and second finishes first", togetherPairOverlapListEmailAttachments)
	t.Run("read_email_attachment overlaps and second finishes first", togetherPairOverlapReadEmailAttachment)
	t.Run("inspect_session overlaps and second finishes first", togetherPairOverlapInspectSession)
	t.Run("recall_memory overlaps and second finishes first", togetherPairOverlapRecallMemory)
	t.Run("remember overlaps and second finishes first", togetherPairOverlapRemember)
	t.Run("connected read-only server tool overlaps and second finishes first", togetherPairOverlapMCP)
	t.Run("knowledge_edit append_section on different notes overlaps", togetherPairOverlapKnowledgeEditAppend)
	t.Run("knowledge_edit replace_body on different notes overlaps", togetherPairOverlapKnowledgeEditReplace)
	t.Run("create_image overlaps and each returned picture is its own", togetherBuiltinPairsCreateImage)

	t.Run("list_agents bodies meet", togetherPairOverlapListAgents)
	t.Run("get_agent bodies meet", togetherPairOverlapGetAgent)
	t.Run("get_config bodies meet", togetherPairOverlapGetConfig)
	t.Run("get_usage bodies meet", togetherPairOverlapGetUsage)
	t.Run("list_providers bodies meet", togetherPairOverlapListProviders)
	t.Run("list_channels bodies meet", togetherPairOverlapListChannels)
	t.Run("list_mcp_servers bodies meet", togetherPairOverlapListMCPServers)
	t.Run("run_doctor bodies meet", togetherPairOverlapRunDoctor)
	t.Run("knowledge_list bodies meet", togetherPairOverlapKnowledgeList)
	t.Run("get_goal session goal bodies meet", togetherPairOverlapGetGoalSession)

	t.Run("grep results released from one gate", togetherPairCommonGrep)
	t.Run("read_file results released from one gate", togetherPairCommonReadFile)
	t.Run("list_directory results released from one gate", togetherPairCommonListDirectory)
	t.Run("library_list results released from one gate", togetherPairCommonLibraryList)
	t.Run("library_read results released from one gate", togetherPairCommonLibraryRead)
	t.Run("list_mounts results released from one gate", togetherPairCommonListMounts)
	t.Run("list_tasks results released from one gate", togetherPairCommonListTasks)
	t.Run("get_plan results released from one gate", togetherPairCommonGetPlan)
	t.Run("list_workspaces results released from one gate", togetherPairCommonListWorkspaces)
	t.Run("get_workspace results released from one gate", togetherPairCommonGetWorkspace)
	t.Run("knowledge_find results released from one gate", togetherPairCommonKnowledgeFind)
	t.Run("knowledge_read results released from one gate", togetherPairCommonKnowledgeRead)
	t.Run("write_file independent targets released from one gate", togetherPairCommonWriteFile)
	t.Run("edit_file independent targets released from one gate", togetherPairCommonEditFile)
	t.Run("append_file independent targets released from one gate", togetherPairCommonAppendFile)
	t.Run("get_goal with task_id released from one gate", togetherPairCommonGetGoalTask)
	t.Run("cold index knowledge_find together returns complete results", togetherPairColdIndexKnowledgeFind)
	t.Run("write_file overwrite off same new path one succeeds", togetherPairCommonWriteFileOverwriteOff)
	t.Run("write_file overwrite true same path last wins", togetherPairCommonWriteFileOverwriteOn)
	t.Run("edit_file same target stays ordered", togetherPairCommonEditFileSameTarget)
	t.Run("append_file same target stays ordered", togetherPairCommonAppendFileSameTarget)
	t.Run("knowledge_edit append_section same note second refused", togetherPairCommonKnowledgeEditSameAppend)
	t.Run("knowledge_edit replace_body same note second refused", togetherPairCommonKnowledgeEditSameReplace)
	t.Run("knowledge_edit create pair stays ordered", togetherPairCommonKnowledgeEditCreateOrder)

	t.Run("connected server cancel one call does not cancel sibling", togetherMCPCancelSibling)
	t.Run("connected server shared oversize failure fails each call once", togetherMCPSharedOversize)
}
