//go:build s1seams

package agent

// B3 helpers that use the s1seams image fixture: two real create_image calls
// held inside their provider request prove that changes on distinct stripes
// meet, and get_usage sent after create_image counts that picture.

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// togetherSeamWait bounds how long a seam test waits for a second body to
// arrive or for a real tool call to settle. It is a harness bound, not the
// product timing contract.
const togetherSeamWait = 6 * time.Second

// togetherDistinctStripesMeet runs two real append_file changes on two
// different files in one answer, each held inside the shared file-lock seam
// after it acquired its production stripe. The files are different, so they
// are changes on distinct stripes and their bodies must be open at the same
// time (spec Files and notes, B3).
func togetherDistinctStripesMeet(t *testing.T) {
	const nameA, nameB = "stripe-a-2486.txt", "stripe-b-2486.txt"
	const baseA, baseB = "base-a-2486\n", "base-b-2486\n"
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("stripe-a", "append_file", `{"path":"stripe-a-2486.txt","content":"alpha-2486\n"}`),
		autoToolCall("stripe-b", "append_file", `{"path":"stripe-b-2486.txt","content":"beta-2486\n"}`),
	}).WithText("done")
	al, _ := togetherHomeLoop(t, provider)
	allowToolsForAllAgents(t, al, "append_file")
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, nameA), []byte(baseA), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, nameB), []byte(baseB), 0o600))
	realDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	realA := filepath.Join(realDir, nameA)
	realB := filepath.Join(realDir, nameB)

	entered := make(chan string, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	restore := tools.SetFileChangeLockAcquiredForTest(func(o tools.FileChangeLockObservation) {
		if o.Contended {
			return
		}
		realPath := o.RealPath
		entered <- realPath
		select {
		case <-release:
		case <-time.After(20 * time.Second):
		}
	})
	t.Cleanup(restore)

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	seen := map[string]bool{}
	deadline := time.After(togetherSeamWait)
collect:
	for len(seen) < 2 {
		select {
		case p := <-entered:
			seen[filepath.Clean(p)] = true
		case <-deadline:
			break collect
		}
	}
	if len(seen) < 2 {
		unblock()
		turn.wait(togetherSettleWait)
		require.Failf(t, "changes on distinct stripes must meet",
			"expected two real file changes open at once inside the file lock seam for files %q and %q; paths seen at the seam before the wait expired: %v",
			nameA, nameB, sortedTogetherKeys(seen))
		return
	}
	keyA, keyB := tools.FilePathKey(realA), tools.FilePathKey(realB)
	require.NotEqual(t, keyA, keyB, "two different real paths must have two different file keys")
	lockA := task.TaskFileLock.Get(keyA)
	lockB := task.TaskFileLock.Get(keyB)
	require.NotSame(t, lockA, lockB,
		"two different real paths must map to two different production stripes; both mapped to the same stripe")
	assertStripeHeld(t, "file A", lockA)
	assertStripeHeld(t, "file B", lockB)

	unblock()
	require.True(t, turn.wait(togetherSettleWait), "the scripted turn must finish after both changes are released")
	require.NoError(t, turn.err)

	gotA, err := os.ReadFile(filepath.Join(dir, nameA))
	require.NoError(t, err)
	assert.Equal(t, baseA+"alpha-2486\n", string(gotA), "file A holds its complete change")
	gotB, err := os.ReadFile(filepath.Join(dir, nameB))
	require.NoError(t, err)
	assert.Equal(t, baseB+"beta-2486\n", string(gotB), "file B holds its complete change")
	for _, id := range []string{"stripe-a", "stripe-b"} {
		end, ok := togetherEndEvent(events.snapshot(), id)
		require.True(t, ok, "call %s must produce one end event", id)
		assert.False(t, end.isError, "call %s must succeed: %s", id, end.result)
	}
}

func assertStripeHeld(t *testing.T, label string, lock *sync.Mutex) {
	t.Helper()
	if lock.TryLock() {
		lock.Unlock()
		t.Errorf("the production stripe for %s was not held while its change waited inside the lock seam", label)
	}
}

func sortedTogetherKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// togetherUsageAfterCreateImage asks get_usage for the picture just created by
// create_image in the same answer. The change and the search/list run in the
// order sent, so get_usage counts that picture (spec Files and notes,
// correction 4).
func togetherUsageAfterCreateImage(t *testing.T) {
	const prompt = "together usage picture 2486"
	const name = "together-usage-2486.png"
	pic := imagefixture.Picture(t, color.NRGBA{R: 40, G: 60, B: 220, A: 255})
	_ = loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(pic) })
	f := newLoopImageFixtureWithConfig(t, func(c *config.Config) {
		c.Sandbox.ToolPolicies["get_usage"] = "allow"
		offerToolLevels(c, "get_usage")
	},
		loopImageStep(
			loopImageCall("usage-image", prompt, name),
			loopFixtureCall("usage-query", "get_usage", map[string]any{"period": "all", "by": "session"}),
		),
		loopImageTerminal(),
	)
	usageTool := systools.NewUsageQueryTool(&systools.Deps{ListSessions: func() ([]*session.UnifiedMeta, []error) {
		page, errs := f.loop.ListAllSessions(0, 0, "", true)
		return page.Sessions, errs
	}})
	f.loop.RegisterTool(usageTool)
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"create_image": config.ToolPolicyAllow, "get_usage": config.ToolPolicyAllow,
	}})
	offerToolLevels(f.loop.GetConfig(), "get_usage")

	sid, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "turn completed with create_image then get_usage"))
	f.assertDisk(t, name, pic)
	assert.Equal(t, "success", f.savedCall(t, sid, "usage-image").Status)

	end := f.liveEnd(t, sid, "usage-query")
	require.False(t, end.IsError, "get_usage must succeed: %s", end.Result)
	var report struct {
		Total struct {
			Pictures int `json:"pictures"`
		} `json:"total"`
	}
	text := strings.TrimSpace(end.Result)
	require.NoError(t, json.Unmarshal([]byte(text), &report), "get_usage returns JSON, got: %s", text)
	assert.Equal(t, 1, report.Total.Pictures,
		"get_usage sent after create_image in the same answer must count that picture; report: %s", text)
}

// togetherCreateImageReadsEarlierWrite checks that a create_image call's
// starting picture is a file read under the same-key rule: a write_file to
// that same path sent earlier in the same answer runs first, so create_image
// opens the written content and refuses it as not a picture (spec Files and
// notes, correction 5). It is a guard: a serial loop keeps reply order too.
func togetherCreateImageReadsEarlierWrite(t *testing.T) {
	const (
		startCall = "start-write"
		imageCall = "start-image"
		name      = "start-2486.png"
		outName   = "start-result-2486"
	)
	pic := imagefixture.Picture(t, color.NRGBA{R: 200, G: 180, B: 20, A: 255})
	var providerRequests atomic.Int32
	_ = loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply {
		providerRequests.Add(1)
		return loopImageReply(pic)
	})
	f := newLoopImageFixtureWithConfig(t, func(c *config.Config) {
		c.Sandbox.ToolPolicies["write_file"] = "allow"
		offerToolLevels(c, "write_file")
	},
		loopImageStep(
			loopFixtureCall(startCall, "write_file", map[string]any{
				"path": name, "content": "not a picture 2486", "overwrite": true,
			}),
			loopFixtureCall(imageCall, "create_image", map[string]any{
				"prompt": "change the starting picture", "name": outName, "images": []string{name},
			}),
		),
		loopImageTerminal(),
	)
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, name), pic, 0o600),
		"SETUP: the starting picture exists as a valid PNG before the answer")
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"create_image": config.ToolPolicyAllow, "write_file": config.ToolPolicyAllow,
	}})
	offerToolLevels(f.loop.GetConfig(), "write_file")

	sid, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "turn completed after the write and create_image"))
	end := f.liveEnd(t, sid, imageCall)
	assert.True(t, end.IsError, "create_image opened the written file, which is not a picture: %s", end.Result)
	assert.Contains(t, end.Result, "not a PNG, JPEG or WebP picture",
		"the refusal names the content the earlier write_file put there")
	assert.Zero(t, providerRequests.Load(),
		"no picture request is sent when the starting picture is not a picture; a create_image that read the old PNG first would have sent one")
}

// togetherCreateImageStartingPictureAfterWrite checks the reverse
// starting-picture read: create_image sent before a write_file to its starting
// picture in the same answer reads the old picture first, and the later write
// runs after it (spec Files and notes, correction 5: starting pictures are
// file reads under the same-key rule).
func togetherCreateImageStartingPictureAfterWrite(t *testing.T) {
	const (
		imageCall = "reverse-start-image"
		writeCall = "reverse-start-write"
		name      = "reverse-start-2486.png"
		outName   = "reverse-start-result-2486.png"
		newBody   = "written after the starting picture was read 2486\n"
	)
	pic := imagefixture.Picture(t, color.NRGBA{R: 30, G: 200, B: 120, A: 255})
	var providerRequests atomic.Int32
	_ = loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply {
		providerRequests.Add(1)
		return loopImageReply(pic)
	})
	f := newLoopImageFixtureWithConfig(t, nil,
		loopImageStep(
			loopFixtureCall(imageCall, "create_image", map[string]any{
				"prompt": "use the starting picture then the file changes", "name": outName, "images": []string{name},
			}),
			loopFixtureCall(writeCall, "write_file", map[string]any{
				"path": name, "content": newBody, "overwrite": true,
			}),
		),
		loopImageTerminal(),
	)
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, name), pic, 0o600),
		"SETUP: the starting picture exists as a valid PNG before the answer")
	allowToolsForAllAgents(t, f.loop, "create_image", "write_file")

	events := newTogetherEventLog(t, f.loop, nil)
	sid, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "turn completed after create_image and the later write"))

	imageEnd, ok := togetherEndEvent(events.snapshot(), imageCall)
	require.True(t, ok, "create_image must produce one end event")
	assert.False(t, imageEnd.isError, "create_image read the old picture before the later write: %s", imageEnd.result)
	writeEnd, ok := togetherEndEvent(events.snapshot(), writeCall)
	require.True(t, ok, "write_file must produce one end event")
	assert.False(t, writeEnd.isError, "the later write must succeed: %s", writeEnd.result)
	assert.Equal(t, int32(1), providerRequests.Load(),
		"create_image sent one picture request from the old starting picture")
	f.assertDisk(t, outName, pic)
	got, err := os.ReadFile(filepath.Join(f.workDir, name))
	require.NoError(t, err)
	assert.Equal(t, newBody, string(got), "the later write replaces the starting picture file after create_image read it")
	snapshot := events.snapshot()
	imageEndIdx := togetherEventIndex(snapshot, EventKindToolExecEnd, imageCall)
	writeStartIdx := togetherEventIndex(snapshot, EventKindToolExecStart, writeCall)
	require.GreaterOrEqual(t, imageEndIdx, 0)
	require.GreaterOrEqual(t, writeStartIdx, 0)
	assert.Less(t, imageEndIdx, writeStartIdx,
		"the starting-picture read and the later write to that file run in reply order; events: %s", togetherEventsString(snapshot))
	_ = sid
}
