//go:build s1seams

package agent

// B3 (#2486) seam-backed cases: a read of a different file or note meets a
// change, and every change against every search or list runs in reply order in
// both directions (spec Files and notes, spec 217 tool lists, B3).

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func togetherWaitEndWithin(events *togetherEventLog, id string, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if _, ok := togetherEndEvent(events.snapshot(), id); ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func togetherFailTypeEnd(t *testing.T, events *togetherEventLog, id string) togetherEvent {
	t.Helper()
	end, ok := togetherEndEvent(events.snapshot(), id)
	require.True(t, ok, "call %s must produce one end event; events: %s", id, togetherEventsString(events.snapshot()))
	require.False(t, end.isError, "call %s must succeed: %s", id, end.result)
	return end
}

// togetherReadDifferentFileMeetsChange holds a read of one file inside the
// read seam while an append to a different file runs in the same answer. The
// change to a different file must finish while the read is held, each call
// gets its own result, and the change ends before the read ends.
func togetherReadDifferentFileMeetsChange(t *testing.T) {
	const (
		readName  = "read-a-2486.txt"
		writeName = "write-b-2486.txt"
		readBody  = "read-a-body-2486\n"
		baseB     = "write-b-base-2486\n"
		addedB    = "write-b-added-2486\n"
	)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("read-a", "read_file", `{"path":"read-a-2486.txt"}`),
		autoToolCall("append-b", "append_file", `{"path":"write-b-2486.txt","content":"write-b-added-2486\n"}`),
	}).WithText("done")
	al, _ := togetherHomeLoop(t, provider)
	allowToolsForAllAgents(t, al, "read_file", "append_file")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, readName), []byte(readBody), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, writeName), []byte(baseB), 0o600))
	realDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	realRead := filepath.Join(realDir, readName)

	entered := make(chan string, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	restore := tools.SetFileReadPauseForTest(func(realPath string) {
		if filepath.Clean(realPath) != realRead {
			return
		}
		entered <- realPath
		select {
		case <-release:
		case <-time.After(20 * time.Second):
		}
	})
	t.Cleanup(restore)

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	select {
	case <-entered:
	case <-time.After(togetherSeamWait):
		unblock()
		turn.wait(togetherSettleWait)
		t.Fatalf("the read of %s never reached the read seam", readName)
	}
	appendFinished := togetherWaitEndWithin(events, "append-b", togetherSeamWait)
	unblock()
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish after the read is released")
	require.NoError(t, turn.err)

	readEnd := togetherFailTypeEnd(t, events, "read-a")
	_ = togetherFailTypeEnd(t, events, "append-b")
	assert.Contains(t, readEnd.result, readBody, "the read returns the file it opened")
	gotB, err := os.ReadFile(filepath.Join(dir, writeName))
	require.NoError(t, err)
	assert.Equal(t, baseB+addedB, string(gotB), "the change to the other file applied its complete write")
	assert.True(t, appendFinished,
		"a change to a different file must meet the held read of another file; the append had not finished while the read was held")
	snapshot := events.snapshot()
	appendIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, "append-b")
	readIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, "read-a")
	require.GreaterOrEqual(t, appendIdx, 0)
	require.GreaterOrEqual(t, readIdx, 0)
	assert.Less(t, appendIdx, readIdx,
		"the change to a different file finishes while the read is still held; events: %s", togetherEventsString(snapshot))
}

// togetherReadDifferentNoteMeetsChange holds a read of one knowledge note
// while knowledge_edit creates a different note in the same answer. The edit
// must finish while the read is held, and the edit ends before the read ends.
func togetherReadDifferentNoteMeetsChange(t *testing.T) {
	const (
		readNotePath = "notes/read-note-2486.md"
		readToken    = "t2486-read-note-2486"
		editToken    = "t2486-edit-note-2486"
	)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("note-read", "read_file", `{"path":"together-kb/notes/read-note-2486.md"}`),
		autoToolCall("note-edit", "knowledge_edit",
			`{"op":"create","collection":"TogetherKB","path":"notes/edit-note-2486.md","title":"Edit note 2486","body":"t2486-edit-note-2486 written while the other note was read"}`),
	}).WithText("done")
	al, home := togetherHomeLoop(t, provider)
	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb", knowledge.Marker{DisplayName: "TogetherKB"})
	require.NoError(t, err, "SETUP: create the test knowledge base inside the workspace work tree")
	require.NoError(t, os.MkdirAll(filepath.Join(col.Root(), "notes"), 0o700), "SETUP: create the notes folder")
	require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "read-note-2486.md"),
		[]byte("# Read note 2486\n\n"+readToken+" body\n"), 0o600), "SETUP: write the note that is read")
	allowToolsForAllAgents(t, al, "read_file", "knowledge_edit")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	realDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	realRead := filepath.Join(realDir, "together-kb", readNotePath)

	entered := make(chan string, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	restore := tools.SetFileReadPauseForTest(func(realPath string) {
		if filepath.Clean(realPath) != realRead {
			return
		}
		entered <- realPath
		select {
		case <-release:
		case <-time.After(20 * time.Second):
		}
	})
	t.Cleanup(restore)

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	select {
	case <-entered:
	case <-time.After(togetherSeamWait):
		unblock()
		turn.wait(togetherSettleWait)
		t.Fatalf("the read of %s never reached the read seam", readNotePath)
	}
	editFinished := togetherWaitEndWithin(events, "note-edit", togetherSeamWait)
	unblock()
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish after the read is released")
	require.NoError(t, turn.err)

	readEnd := togetherFailTypeEnd(t, events, "note-read")
	editEnd := togetherFailTypeEnd(t, events, "note-edit")
	assert.Contains(t, readEnd.result, readToken, "the read returns the note it opened")
	got, err := os.ReadFile(filepath.Join(col.Root(), "notes", "edit-note-2486.md"))
	require.NoError(t, err, "the edit to the different note must have written it")
	assert.Contains(t, string(got), editToken, "the new note holds the edit's complete body")
	assert.True(t, editFinished,
		"knowledge_edit of a different note must meet the held read of another note; the edit had not finished while the read was held")
	snapshot := events.snapshot()
	editIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, "note-edit")
	readIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, "note-read")
	require.GreaterOrEqual(t, editIdx, 0)
	require.GreaterOrEqual(t, readIdx, 0)
	assert.Less(t, editIdx, readIdx,
		"the edit of a different note finishes while the read is still held; events: %s", togetherEventsString(snapshot))
	_ = editEnd
}

// togetherChangeSearchMatrixCalls returns the six changes and the eight
// search/list calls (the seven kinds, with grep both pathless and on a
// disjoint folder) defined by spec 217.
func togetherChangeSearchMatrixCalls() (changes, searches []providers.ToolCall) {
	changes = []providers.ToolCall{
		loopFixtureCall("mx-write", "write_file", map[string]any{
			"path": "matrix-dir-2486/matrix-write-2486.txt", "content": "t2486-matrix-write-2486\n", "overwrite": true,
		}),
		loopFixtureCall("mx-edit", "edit_file", map[string]any{
			"path": "matrix-dir-2486/matrix-edit-2486.txt", "old_text": "OLD-EDIT-2486", "new_text": "t2486-matrix-edit-2486",
		}),
		loopFixtureCall("mx-append", "append_file", map[string]any{
			"path": "matrix-dir-2486/matrix-append-2486.txt", "content": "t2486-matrix-append-2486\n",
		}),
		loopFixtureCall("mx-knowledge-edit", "knowledge_edit", map[string]any{
			"op": "create", "collection": "TogetherKB", "path": "notes/matrix-2486.md",
			"title": "Matrix 2486", "body": "t2486-matrix-knowledge-2486 matrix-search-2486 written by the matrix",
		}),
		loopFixtureCall("mx-remember", "remember", map[string]any{
			"content": "t2486-matrix-memory-2486 stored decision", "category": "key_decision", "room": "private",
		}),
		loopFixtureCall("mx-create-image", "create_image", map[string]any{
			"prompt": "matrix picture 2486", "name": "matrix-2486.png",
		}),
	}
	searches = []providers.ToolCall{
		loopFixtureCall("mx-grep-pathless", "grep", map[string]any{"pattern": "t2486-matrix-"}),
		loopFixtureCall("mx-grep-disjoint", "grep", map[string]any{"pattern": "t2486-matrix-", "path": "matrix-disjoint-2486"}),
		loopFixtureCall("mx-list", "list_directory", map[string]any{"path": "matrix-dir-2486"}),
		loopFixtureCall("mx-library", "library_list", map[string]any{"path": "libdir-2486"}),
		loopFixtureCall("mx-knowledge-find", "knowledge_find", map[string]any{"words": "matrix-search-2486"}),
		loopFixtureCall("mx-knowledge-list", "knowledge_list", map[string]any{}),
		loopFixtureCall("mx-recall", "recall_memory", map[string]any{"query": "t2486-matrix-memory-2486"}),
		loopFixtureCall("mx-usage", "get_usage", map[string]any{"period": "all", "by": "session"}),
	}
	return changes, searches
}

// togetherChangeSearchMatrixBothDirections runs every change of spec 217
// against every search/list of spec 217 in both directions: once with all
// changes sent before all searches and once with all searches sent before all
// changes. Each pair must run in the order sent, and each search must return a
// real result for its position (not a cold-index refusal or an error).
func togetherChangeSearchMatrixBothDirections(t *testing.T) {
	t.Run("changes then searches", func(t *testing.T) { togetherChangeSearchMatrix(t, true) })
	t.Run("searches then changes", func(t *testing.T) { togetherChangeSearchMatrix(t, false) })
}

func togetherChangeSearchMatrix(t *testing.T, forward bool) {
	pic := imagefixture.Picture(t, color.NRGBA{R: 10, G: 120, B: 200, A: 255})
	_ = loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(pic) })
	changes, searches := togetherChangeSearchMatrixCalls()
	var calls []providers.ToolCall
	if forward {
		calls = append(calls, changes...)
		calls = append(calls, searches...)
	} else {
		calls = append(calls, searches...)
		calls = append(calls, changes...)
	}
	f := newLoopImageFixtureWithConfig(t, func(c *config.Config) {
		c.Agents.Defaults.MaxToolIterations = 30
	}, loopImageStep(calls...), loopImageTerminal())
	home := os.Getenv("OMNIPUS_HOME")
	require.NotEmpty(t, home, "SETUP: the fixture sets OMNIPUS_HOME")

	require.NoError(t, os.MkdirAll(filepath.Join(f.workDir, "matrix-dir-2486"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(f.workDir, "matrix-disjoint-2486"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(f.workDir, ".library", "libdir-2486"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, "matrix-dir-2486", "matrix-edit-2486.txt"),
		[]byte("base OLD-EDIT-2486 end\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, "matrix-dir-2486", "matrix-append-2486.txt"),
		[]byte("base-append-2486\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, ".library", "libdir-2486", "upload-2486.txt"),
		[]byte("library upload 2486\n"), 0o600))
	togetherWarmKnowledgeIndex(t, home)

	usageTool := systools.NewUsageQueryTool(&systools.Deps{ListSessions: func() ([]*session.UnifiedMeta, []error) {
		page, errs := f.loop.ListAllSessions(0, 0, "", true)
		return page.Sessions, errs
	}})
	f.loop.RegisterTool(usageTool)
	allowToolsForAllAgents(t, f.loop,
		"write_file", "edit_file", "append_file", "knowledge_edit", "remember", "create_image",
		"grep", "list_directory", "library_list", "knowledge_find", "knowledge_list", "recall_memory", "get_usage")

	events := newTogetherEventLog(t, f.loop, nil)
	_, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "matrix turn completed with all changes and searches"))

	snapshot := events.snapshot()
	ends := map[string]togetherEvent{}
	for _, c := range calls {
		startIdx := togetherEventIndex(snapshot, EventKindToolExecStart, c.ID)
		endIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, c.ID)
		require.GreaterOrEqual(t, startIdx, 0, "call %s must have a start event; events: %s", c.ID, togetherEventsString(snapshot))
		require.GreaterOrEqual(t, endIdx, 0, "call %s must have an end event; events: %s", c.ID, togetherEventsString(snapshot))
		end, ok := togetherEndEvent(snapshot, c.ID)
		require.True(t, ok, "call %s must have one end event", c.ID)
		require.False(t, end.isError, "call %s must succeed: %s", c.ID, end.result)
		ends[c.ID] = end
	}

	position := map[string]int{}
	for i, c := range calls {
		position[c.ID] = i
	}
	for _, change := range changes {
		for _, search := range searches {
			changeStart := togetherEventIndex(snapshot, EventKindToolExecStart, change.ID)
			changeEnd := togetherEventIndex(snapshot, EventKindToolExecEnd, change.ID)
			searchStart := togetherEventIndex(snapshot, EventKindToolExecStart, search.ID)
			searchEnd := togetherEventIndex(snapshot, EventKindToolExecEnd, search.ID)
			if position[change.ID] < position[search.ID] {
				assert.Less(t, changeEnd, searchStart,
					"change %s sent before search/list %s must end before the search/list starts; events: %s",
					change.Name, search.Name, togetherEventsString(snapshot))
			} else {
				assert.Less(t, searchEnd, changeStart,
					"search/list %s sent before change %s must end before the change starts; events: %s",
					search.Name, change.Name, togetherEventsString(snapshot))
			}
		}
	}

	grepPathless := ends["mx-grep-pathless"].result
	grepDisjoint := ends["mx-grep-disjoint"].result
	listRes := ends["mx-list"].result
	libraryRes := ends["mx-library"].result
	findRes := ends["mx-knowledge-find"].result
	listKB := ends["mx-knowledge-list"].result
	recallRes := ends["mx-recall"].result
	usageRes := ends["mx-usage"].result

	var report struct {
		Total struct {
			Pictures int `json:"pictures"`
		} `json:"total"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(usageRes)), &report), "get_usage returns JSON, got: %s", usageRes)

	if forward {
		for _, name := range []string{"matrix-write-2486.txt", "matrix-edit-2486.txt", "matrix-append-2486.txt"} {
			assert.Contains(t, grepPathless, name,
				"grep sent after the changes must find the file %s; got: %s", name, grepPathless)
			assert.Contains(t, listRes, name,
				"list_directory sent after the changes must list the file %s; got: %s", name, listRes)
		}
		assert.Contains(t, grepDisjoint, "0 match(es)",
			"grep of the disjoint folder succeeds and finds no match there; got: %s", grepDisjoint)
		assert.Contains(t, libraryRes, "upload-2486.txt", "library_list returns the seeded library file; got: %s", libraryRes)
		assert.Contains(t, findRes, "COMPLETE: yes",
			"knowledge_find sent after knowledge_edit must answer from the warm index; got: %s", findRes)
		assert.Contains(t, findRes, "notes/matrix-2486.md",
			"knowledge_find sent after knowledge_edit must return the new note; got: %s", findRes)
		assert.Contains(t, listKB, "TogetherKB", "knowledge_list returns the knowledge base; got: %s", listKB)
		assert.Contains(t, recallRes, "t2486-matrix-memory-2486",
			"recall_memory sent after remember must find the new entry; got: %s", recallRes)
		assert.Equal(t, 1, report.Total.Pictures,
			"get_usage sent after create_image must count that picture; report: %s", usageRes)
	} else {
		assert.Contains(t, grepPathless, "0 match(es)",
			"grep sent before the changes runs on the old tree and finds no match; got: %s", grepPathless)
		assert.NotContains(t, grepPathless, "matrix-write-2486.txt",
			"grep sent before the changes must not name the file written later")
		assert.Contains(t, grepDisjoint, "0 match(es)",
			"grep of the disjoint folder succeeds and finds no match there; got: %s", grepDisjoint)
		assert.NotContains(t, listRes, "matrix-write-2486.txt",
			"list_directory sent before the changes must not list the file written later; got: %s", listRes)
		assert.Contains(t, libraryRes, "upload-2486.txt", "library_list returns the seeded library file; got: %s", libraryRes)
		assert.Contains(t, findRes, "COMPLETE: yes",
			"knowledge_find sent before the edit must answer from the warm index, not fail; got: %s", findRes)
		assert.Contains(t, findRes, "notes/baseline-2486.md",
			"knowledge_find sent before the edit returns the existing matching note; got: %s", findRes)
		assert.NotContains(t, findRes, "notes/matrix-2486.md",
			"knowledge_find sent before knowledge_edit must not return the later note; got: %s", findRes)
		assert.Contains(t, listKB, "TogetherKB", "knowledge_list returns the knowledge base; got: %s", listKB)
		assert.Contains(t, recallRes, "no matching entries",
			"recall_memory sent before remember runs on the old memory store; got: %s", recallRes)
		assert.Equal(t, 0, report.Total.Pictures,
			"get_usage sent before create_image must count no picture; report: %s", usageRes)
	}

	// The changes themselves really ran in both directions.
	gotWrite, err := os.ReadFile(filepath.Join(f.workDir, "matrix-dir-2486", "matrix-write-2486.txt"))
	require.NoError(t, err)
	assert.Equal(t, "t2486-matrix-write-2486\n", string(gotWrite))
	gotEdit, err := os.ReadFile(filepath.Join(f.workDir, "matrix-dir-2486", "matrix-edit-2486.txt"))
	require.NoError(t, err)
	assert.Equal(t, "base t2486-matrix-edit-2486 end\n", string(gotEdit))
	gotAppend, err := os.ReadFile(filepath.Join(f.workDir, "matrix-dir-2486", "matrix-append-2486.txt"))
	require.NoError(t, err)
	assert.Equal(t, "base-append-2486\nt2486-matrix-append-2486\n", string(gotAppend))
	gotNote, err := os.ReadFile(filepath.Join(f.workDir, "together-kb", "notes", "matrix-2486.md"))
	require.NoError(t, err)
	assert.Contains(t, string(gotNote), "t2486-matrix-knowledge-2486")
	f.assertDisk(t, "matrix-2486.png", pic)
}
