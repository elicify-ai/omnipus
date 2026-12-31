package agent

// B3 (#2486): file and note order, and the change-versus-search rule.
//
// Expected values come from docs/internal/specs/2486-tool-calls-together.md:
//   - same-key calls in one answer run in reply order, including a read and a
//     change;
//   - a change and a search or list run in the order sent, without comparing
//     their targets;
//   - changes on distinct stripes meet (proved in the s1seams helper with two
//     real file changes held at the shared file lock seam);
//   - remember then recall_memory finds the new entry, and knowledge_edit then
//     knowledge_find finds the new text; the reverse order does not see it.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// togetherHomeLoop builds a real loop over a private OMNIPUS_HOME so the
// memory and knowledge stores resolve for this test alone.
func togetherHomeLoop(t *testing.T, provider providers.LLMProvider) (*AgentLoop, string) {
	t.Helper()
	return togetherHomeLoopAt(t, t.TempDir(), provider)
}

func togetherHomeLoopAt(t *testing.T, home string, provider providers.LLMProvider) (*AgentLoop, string) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", home)
	workDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workDir, 0o700))
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              workDir,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 60,
			},
			List: []config.AgentConfig{{ID: "mia", Home: workDir}},
		},
		Sandbox: config.OmnipusSandboxConfig{AuditLog: true},
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(al.Close)
	return al, home
}

// testTogetherSameKeyOrder checks that two changes to one file and the reads
// around them keep reply order and see the matching version.
func testTogetherSameKeyOrder(t *testing.T) {
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("sk-append-1", "append_file", `{"path":"same-key-2486.txt","content":"one-2486\n"}`),
		autoToolCall("sk-read-1", "read_file", `{"path":"same-key-2486.txt"}`),
		autoToolCall("sk-append-2", "append_file", `{"path":"same-key-2486.txt","content":"two-2486\n"}`),
		autoToolCall("sk-read-2", "read_file", `{"path":"same-key-2486.txt"}`),
	}).WithText("done")
	al, _ := togetherHomeLoop(t, provider)
	allowToolsForAllAgents(t, al, "append_file", "read_file")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	target := filepath.Join(dir, "same-key-2486.txt")
	require.NoError(t, os.WriteFile(target, []byte("start-2486\n"), 0o600))

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
	require.NoError(t, turn.err)

	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "start-2486\none-2486\ntwo-2486\n", string(got),
		"same-key changes must both survive in reply order")

	firstRead := toolResultText(t, provider, "sk-read-1")
	assert.Contains(t, firstRead, "start-2486\none-2486",
		"a same-key read after the first change sees the first change")
	assert.NotContains(t, firstRead, "two-2486",
		"a same-key read before the second change must not see the second change")
	secondRead := toolResultText(t, provider, "sk-read-2")
	assert.Contains(t, secondRead, "start-2486\none-2486\ntwo-2486",
		"a same-key read after both changes sees both")
}

// testTogetherSameKeyAliasOrder checks that a same-key read and change given
// through a symlink and the real file keep reply order in both directions, so
// each read sees exactly the changes sent before it and both changes survive.
func testTogetherSameKeyAliasOrder(t *testing.T) {
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("alias-append-1", "append_file", `{"path":"alias-2486.txt","content":"via-link-2486\n"}`),
		autoToolCall("alias-read-real", "read_file", `{"path":"target-2486.txt"}`),
		autoToolCall("alias-append-2", "append_file", `{"path":"target-2486.txt","content":"via-real-2486\n"}`),
		autoToolCall("alias-read-link", "read_file", `{"path":"alias-2486.txt"}`),
	}).WithText("done")
	al, _ := togetherHomeLoop(t, provider)
	allowToolsForAllAgents(t, al, "append_file", "read_file")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	target := filepath.Join(dir, "target-2486.txt")
	require.NoError(t, os.WriteFile(target, []byte("start-2486\n"), 0o600))
	link := filepath.Join(dir, "alias-2486.txt")
	require.NoError(t, os.Symlink("target-2486.txt", link), "SETUP: relative in-workspace leaf link")

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
	require.NoError(t, turn.err)

	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "start-2486\nvia-link-2486\nvia-real-2486\n", string(got),
		"a change through a symlink alias and a change to the real file must both survive in reply order")
	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.True(t, info.Mode()&os.ModeSymlink != 0, "writing through the alias must keep the link a link")
	dest, err := os.Readlink(link)
	require.NoError(t, err)
	assert.Equal(t, "target-2486.txt", dest, "the link still points at the real file")

	firstRead := toolResultText(t, provider, "alias-read-real")
	assert.Contains(t, firstRead, "via-link-2486",
		"the real-path read after the alias change sees the alias change")
	assert.NotContains(t, firstRead, "via-real-2486",
		"the real-path read before the direct change must not see it")
	secondRead := toolResultText(t, provider, "alias-read-link")
	assert.Contains(t, secondRead, "via-link-2486",
		"the alias read after both changes sees the alias change")
	assert.Contains(t, secondRead, "via-real-2486",
		"the alias read after both changes sees the direct change")

	// Same key across two spellings: all four calls run in reply order.
	assertTogetherSerialEvents(t, events.snapshot(),
		[]string{"alias-append-1", "alias-read-real", "alias-append-2", "alias-read-link"})
}

// testTogetherChangeAndSearchOrder checks that a change and a search or list
// run in the order sent, even outside the scanned folder.
func testTogetherChangeAndSearchOrder(t *testing.T) {
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("cs-grep-before", "grep", `{"pattern":"order-needle-2486"}`),
		autoToolCall("cs-write", "write_file", `{"path":"notes-order/order-2486.txt","content":"order-needle-2486\n","overwrite":true}`),
		autoToolCall("cs-grep-after", "grep", `{"pattern":"order-needle-2486"}`),
		autoToolCall("cs-write-outside", "write_file", `{"path":"outside-scan/outside-2486.txt","content":"outside-2486\n","overwrite":true}`),
		autoToolCall("cs-grep-scanned", "grep", `{"pattern":"outside-2486","path":"notes-order"}`),
		autoToolCall("cs-list-after", "list_directory", `{"path":"notes-order"}`),
	}).WithText("done")
	al, _ := togetherHomeLoop(t, provider)
	allowToolsForAllAgents(t, al, "write_file", "grep", "list_directory")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "notes-order"), 0o700))

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
	require.NoError(t, turn.err)

	before := toolResultText(t, provider, "cs-grep-before")
	assert.Contains(t, before, "0 match(es)",
		"a search sent before a change must find no match; got: %s", before)
	assert.NotContains(t, before, "order-2486.txt",
		"a search sent before a change must not list the file the change later writes")
	after := toolResultText(t, provider, "cs-grep-after")
	assert.Contains(t, after, "1 match(es)",
		"a search sent after a change must find the written line; got: %s", after)
	assert.Contains(t, after, "order-2486.txt",
		"the search sent after the change names the written file")
	scanned := toolResultText(t, provider, "cs-grep-scanned")
	assert.Contains(t, scanned, "0 match(es)",
		"the search scanned only notes-order, so it finds nothing; got: %s", scanned)
	assert.NotContains(t, scanned, "outside-2486.txt",
		"the outside file is not part of the scanned folder's matches")
	listAfter := toolResultText(t, provider, "cs-list-after")
	assert.Contains(t, listAfter, "order-2486.txt",
		"a list sent after the change sees the new file")

	// The change to a folder outside the search still runs strictly before the
	// search sent after it: no overlap, and the change's start/end precede the
	// search's start.
	snapshot := events.snapshot()
	writeEnd := togetherEventIndex(snapshot, EventKindToolExecEnd, "cs-write-outside")
	searchStart := togetherEventIndex(snapshot, EventKindToolExecStart, "cs-grep-scanned")
	require.GreaterOrEqual(t, writeEnd, 0, "the outside change must have an end event")
	require.GreaterOrEqual(t, searchStart, 0, "the search must have a start event")
	assert.Less(t, writeEnd, searchStart,
		"a change and a search run in the order sent even when the search scans another folder; events: %s", togetherEventsString(snapshot))
}

// testTogetherRememberAndRecall checks that remember then recall_memory sees
// the new entry, and a recall sent before remember does not.
func testTogetherRememberAndRecall(t *testing.T) {
	t.Run("remember then recall finds the new entry", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall("mem-remember", "remember",
				`{"content":"t2486-remember-token stored decision","category":"key_decision","room":"private"}`),
			autoToolCall("mem-recall", "recall_memory", `{"query":"t2486-remember-token"}`),
		}).WithText("done")
		al, _ := togetherHomeLoop(t, provider)
		allowToolsForAllAgents(t, al, "remember", "recall_memory")
		turn := startTogetherTranscriptTurn(t, al, nil, nil)
		require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
		require.NoError(t, turn.err)
		recalled := toolResultText(t, provider, "mem-recall")
		assert.Contains(t, recalled, "t2486-remember-token",
			"recall_memory sent after remember must find the new entry")
	})

	t.Run("recall before remember does not see it", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall("rev-recall-first", "recall_memory", `{"query":"t2486-reverse-token"}`),
			autoToolCall("rev-remember", "remember",
				`{"content":"t2486-reverse-token stored later","category":"key_decision","room":"private"}`),
		}).WithText("done")
		al, _ := togetherHomeLoop(t, provider)
		allowToolsForAllAgents(t, al, "remember", "recall_memory")
		turn := startTogetherTranscriptTurn(t, al, nil, nil)
		require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
		require.NoError(t, turn.err)
		recalled := toolResultText(t, provider, "rev-recall-first")
		assert.NotContains(t, recalled, "t2486-reverse-token",
			"recall_memory sent before remember must not see the later entry")
		assert.Equal(t, "no matching entries", strings.TrimSpace(recalled),
			"the memory store starts empty for this unique token")
	})
}

// togetherKnowledgeBase creates one knowledge base in this test's workspace
// work tree and returns its display name.
func togetherKnowledgeBase(t *testing.T, home string) string {
	t.Helper()
	const name = "TogetherKB"
	_, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb", knowledge.Marker{DisplayName: name})
	require.NoError(t, err, "SETUP: create the test knowledge base inside the workspace work tree")
	return name
}

// togetherWarmKnowledgeIndex creates the test knowledge base with a baseline
// note and builds its text index, so a knowledge_find before any edit answers
// from a warm index instead of a cold-index refusal.
func togetherWarmKnowledgeIndex(t *testing.T, home string) {
	t.Helper()
	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb", knowledge.Marker{DisplayName: "TogetherKB"})
	require.NoError(t, err, "SETUP: create the test knowledge base inside the workspace work tree")
	require.NoError(t, os.MkdirAll(filepath.Join(col.Root(), "notes"), 0o700), "SETUP: create the notes folder")
	require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "baseline-2486.md"),
		[]byte("# Baseline 2486\n\nt2486-baseline-2486 t2486-knowledge-reverse matrix-search-2486 baseline body\n"), 0o600), "SETUP: write the baseline note")
	ix, err := knowledge.OpenIndex(home, col.Root())
	require.NoError(t, err, "SETUP: open the text index")
	_, err = knowledge.SyncTracked(context.Background(), ix, knowledge.SharedProgressTracker(col.Root()), knowledge.SyncOptions{})
	require.NoError(t, err, "SETUP: build the text index")
	require.NoError(t, ix.Close(), "SETUP: close the text index")
}

// testTogetherKnowledgeEditAndFind checks knowledge_edit then knowledge_find
// finds the new text, and a find sent before the edit does not.
func testTogetherKnowledgeEditAndFind(t *testing.T) {
	t.Run("knowledge_edit then knowledge_find finds the new text", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall("kf-edit", "knowledge_edit",
				`{"op":"create","collection":"TogetherKB","path":"notes/order-2486.md","title":"Order 2486","body":"t2486-knowledge-token written by the edit"}`),
			autoToolCall("kf-find", "knowledge_find", `{"words":"t2486-knowledge-token"}`),
		}).WithText("done")
		al, home := togetherHomeLoop(t, provider)
		togetherKnowledgeBase(t, home)
		allowToolsForAllAgents(t, al, "knowledge_edit", "knowledge_find")
		events := newTogetherEventLog(t, al, nil)
		turn := startTogetherTranscriptTurn(t, al, nil, nil)
		require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
		require.NoError(t, turn.err)
		editResult := toolResultText(t, provider, "kf-edit")
		require.NotContains(t, editResult, "error", "the edit must succeed first: %s", editResult)
		found := toolResultText(t, provider, "kf-find")
		assert.Contains(t, found, "notes/order-2486.md",
			"knowledge_find sent after knowledge_edit must return the new note; got: %s", found)
		end, ok := togetherEndEvent(events.snapshot(), "kf-find")
		require.True(t, ok, "knowledge_find must produce one end event")
		assert.False(t, end.isError, "knowledge_find must succeed after the edit: %s", end.result)
	})

	t.Run("knowledge_find before knowledge_edit does not see it", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall("kr-find-first", "knowledge_find", `{"words":"t2486-knowledge-reverse"}`),
			autoToolCall("kr-edit", "knowledge_edit",
				`{"op":"create","collection":"TogetherKB","path":"notes/reverse-2486.md","title":"Reverse 2486","body":"t2486-knowledge-reverse written after the find"}`),
		}).WithText("done")
		al, home := togetherHomeLoop(t, provider)
		togetherWarmKnowledgeIndex(t, home)
		allowToolsForAllAgents(t, al, "knowledge_edit", "knowledge_find")
		events := newTogetherEventLog(t, al, nil)
		turn := startTogetherTranscriptTurn(t, al, nil, nil)
		require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish")
		require.NoError(t, turn.err)
		found := toolResultText(t, provider, "kr-find-first")
		end, ok := togetherEndEvent(events.snapshot(), "kr-find-first")
		require.True(t, ok, "knowledge_find must produce one end event")
		require.False(t, end.isError, "knowledge_find must answer from the warm index, not fail; result: %s", end.result)
		assert.Contains(t, found, "COMPLETE: yes",
			"the warm index must report a complete search, not a cold-index refusal; got: %s", found)
		assert.Contains(t, found, "notes/baseline-2486.md",
			"the warm search before the edit returns the existing matching note; got: %s", found)
		assert.NotContains(t, found, "notes/reverse-2486.md",
			"knowledge_find sent before knowledge_edit must not return the later note; got: %s", found)
		assert.NotContains(t, found, "Reverse 2486",
			"knowledge_find sent before knowledge_edit must not name the later note's title")
		editEnd, ok := togetherEndEvent(events.snapshot(), "kr-edit")
		require.True(t, ok, "knowledge_edit must produce one end event")
		assert.False(t, editEnd.isError, "the later edit must still succeed: %s", editEnd.result)
	})
}

// runTogetherFileOrderAndOverlap drives the B3 subtests from the named test
// entry in tool_calls_together_test.go.
func runTogetherFileOrderAndOverlap(t *testing.T) {
	t.Helper()
	t.Run("changes on distinct stripes meet", togetherDistinctStripesMeet)
	t.Run("same key changes and reads keep reply order", testTogetherSameKeyOrder)
	t.Run("same key alias changes and reads keep reply order", testTogetherSameKeyAliasOrder)
	t.Run("change and search or list keep reply order", testTogetherChangeAndSearchOrder)
	t.Run("every change against every search or list orders in both directions", togetherChangeSearchMatrixBothDirections)
	t.Run("a read of a different file meets a change", togetherReadDifferentFileMeetsChange)
	t.Run("a read of a different note meets a change", togetherReadDifferentNoteMeetsChange)
	t.Run("remember then recall finds the new entry and reverse does not", testTogetherRememberAndRecall)
	t.Run("knowledge edit then find finds the new text and reverse does not", testTogetherKnowledgeEditAndFind)
	t.Run("get usage after create image counts that picture", togetherUsageAfterCreateImage)
	t.Run("create image starting picture sees an earlier write to that file", togetherCreateImageReadsEarlierWrite)
	t.Run("create image reads its starting picture before a later write to that file", togetherCreateImageStartingPictureAfterWrite)
}
