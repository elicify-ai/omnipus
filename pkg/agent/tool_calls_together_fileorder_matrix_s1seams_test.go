//go:build s1seams

package agent

// B3 (#2486) seam-backed cases: a read of a different file or note meets a
// change, and every change against every search or list runs in reply order in
// both directions (spec Files and notes, spec 217 tool lists, B3).

import (
	"encoding/json"
	"fmt"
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

func togetherFailTypeEnd(t *testing.T, events *togetherEventLog, id string) togetherEvent {
	t.Helper()
	end, ok := togetherEndEvent(events.snapshot(), id)
	require.True(t, ok, "call %s must produce one end event; events: %s", id, togetherEventsString(events.snapshot()))
	require.False(t, end.isError, "call %s must succeed: %s", id, end.result)
	return end
}

// B3 (#2486): prove the complete second write before the first read is
// released. File bytes prove body overlap; live ends prove settlement order.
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
	source, target := filepath.Join(dir, readName), filepath.Join(dir, writeName)
	require.NoError(t, os.WriteFile(source, []byte(readBody), 0o600))
	require.NoError(t, os.WriteFile(target, []byte(baseB), 0o600))
	entered, unblock := togetherHoldRead(t, source)
	defer unblock()
	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	togetherAwaitHeldRead(t, entered, source)
	togetherRequireWriteWhileHeld(t, target, baseB+addedB)
	togetherRequireNoPublicEnds(t, events, "read-a", "append-b")
	unblock()
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish after the read is released")
	require.NoError(t, turn.err)

	readEnd, appendEnd := togetherRequireOrderedChange(t, events, "read-a", "append-b")
	assert.Contains(t, readEnd.result, readBody, "the read returns the file it opened")
	assert.Contains(t, appendEnd.result, "Appended to "+writeName)
	togetherAssertFileContents(t, source, readBody)
	togetherAssertFileContents(t, target, baseB+addedB)
}

func togetherReadDifferentNoteMeetsChange(t *testing.T) {
	togetherReadNoteAndChange(t, false)
}

func TestToolCallsTogether_KnowledgeCreateStaysOrdered2486(t *testing.T) {
	togetherReadNoteAndChange(t, true)
}

func togetherReadNoteAndChange(t *testing.T, create bool) {
	const (
		readNotePath = "notes/read-note-2486.md"
		editNotePath = "notes/edit-note-2486.md"
		readToken    = "t2486-read-note-2486"
		readBody     = "# Read note 2486\n\n" + readToken + " body\n"
		prior        = "# Edit note 2486\n\nprior-note-2486\n"
		heading      = "Added heading 2486"
		editBody     = "t2486-edit-note-2486 written while the other note was read"
	)
	provider := testutil.NewScenario()
	al, home := togetherHomeLoop(t, provider)
	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb", knowledge.Marker{DisplayName: "TogetherKB"})
	require.NoError(t, err, "SETUP: create the test knowledge base inside the workspace work tree")
	togetherSeedNote(t, col, readNotePath, "Read note 2486", readBody)
	read := autoToolCall("note-read", "read_file", `{"path":"together-kb/notes/read-note-2486.md"}`)
	var change providers.ToolCall
	var wantBody, wantVerb string
	if create {
		// B3 (#2486): keep the original ordered create, with the original input.
		change = autoToolCall("note-edit", "knowledge_edit", `{"op":"create","collection":"TogetherKB","path":"notes/edit-note-2486.md","title":"Edit note 2486","body":"t2486-edit-note-2486 written while the other note was read"}`)
		// D-95: create adds one LF to this ordinary line, which has no terminator.
		wantBody = editBody + "\n"
		wantVerb = fmt.Sprintf("CREATED (%d bytes)", len(wantBody))
	} else {
		// Existing, different target and exact current version make this K.
		version := togetherSeedNote(t, col, editNotePath, "Edit note 2486", prior)
		change = loopFixtureCall("note-edit", "knowledge_edit", map[string]any{
			"op": "append_section", "collection": "TogetherKB", "path": editNotePath,
			"expect_version": version, "heading": heading, "body": editBody,
		})
		wantBody = prior + "\n## " + heading + "\n\n" + editBody + "\n"
		wantVerb = `APPEND_SECTION "Added heading 2486" (appended)`
	}
	provider.WithToolCalls([]providers.ToolCall{read, change}).WithText("done")
	allowToolsForAllAgents(t, al, "read_file", "knowledge_edit")
	source, target := filepath.Join(col.Root(), readNotePath), filepath.Join(col.Root(), editNotePath)
	entered, unblock := togetherHoldRead(t, source)
	defer unblock()
	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	togetherAwaitHeldRead(t, entered, source)
	if create {
		_, err := os.Stat(target)
		require.ErrorIs(t, err, os.ErrNotExist, "ordered create has not run while the read is held")
	} else {
		togetherRequireWriteWhileHeld(t, target, wantBody)
	}
	togetherRequireNoPublicEnds(t, events, "note-read", "note-edit")
	unblock()
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish after the read is released")
	require.NoError(t, turn.err)

	readEnd, editEnd := togetherRequireOrderedChange(t, events, "note-read", "note-edit")
	assert.Contains(t, readEnd.result, readToken, "the read returns the note it opened")
	assert.Contains(t, editEnd.result, editNotePath+" — version "+knowledge.NoteContentVersion([]byte(wantBody)))
	assert.Contains(t, editEnd.result, wantVerb)
	togetherAssertFileContents(t, source, readBody)
	togetherAssertFileContents(t, target, wantBody)
	if create {
		snapshot := events.snapshot()
		assert.Greater(t, togetherEventIndex(snapshot, EventKindToolExecStart, "note-edit"),
			togetherEventIndex(snapshot, EventKindToolExecEnd, "note-read"), "ordered create starts only after the read settled")
	}
}

func togetherHoldRead(t *testing.T, source string) (<-chan string, func()) {
	t.Helper()
	realRead, err := filepath.EvalSymlinks(source)
	require.NoError(t, err)
	entered := make(chan string, 2)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(tools.SetFileReadPauseForTest(func(realPath string) {
		if filepath.Clean(realPath) != realRead {
			return
		}
		entered <- realPath
		select {
		case <-release:
		case <-time.After(20 * time.Second): // Existing read-seam watchdog.
		}
	}))
	t.Cleanup(unblock)
	return entered, unblock
}

func togetherAwaitHeldRead(t *testing.T, entered <-chan string, source string) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(togetherSeamWait):
		t.Fatalf("the read of %s never reached the read seam", source)
	}
}

func togetherRequireWriteWhileHeld(t *testing.T, target, want string) {
	t.Helper()
	require.Eventually(t, func() bool {
		got, err := os.ReadFile(target)
		return err == nil && string(got) == want
	}, togetherSeamWait, 20*time.Millisecond, "B3: second body must write all bytes to %s while the first read is held", target)
}

func togetherRequireNoPublicEnds(t *testing.T, events *togetherEventLog, ids ...string) {
	t.Helper()
	snapshot := events.snapshot()
	for _, id := range ids {
		require.Equal(t, -1, togetherEventIndex(snapshot, EventKindToolExecEnd, id), "no public end for %s while the first read is held", id)
	}
}

func togetherRequireOrderedChange(t *testing.T, events *togetherEventLog, readID, changeID string) (togetherEvent, togetherEvent) {
	t.Helper()
	readEnd := togetherFailTypeEnd(t, events, readID)
	changeEnd := togetherFailTypeEnd(t, events, changeID)
	var ended []string
	for _, event := range events.snapshot() {
		if event.kind == EventKindToolExecEnd {
			ended = append(ended, event.id)
		}
	}
	assert.Equal(t, []string{readID, changeID}, ended, "one end per call in reply order, regardless of body completion order")
	return readEnd, changeEnd
}

func togetherAssertFileContents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(got), "exact final bytes of %s", path)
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
