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

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// togetherDistinctStripesMeet holds two real create_image bodies at the image
// provider at once. They write two different output files, so they are
// changes on distinct stripes and must meet (spec Files and notes, B3).
func togetherDistinctStripesMeet(t *testing.T) {
	const promptA, promptB = "together stripe alpha 2486", "together stripe beta 2486"
	const nameA, nameB = "together-stripe-a-2486.png", "together-stripe-b-2486.png"
	picA := imagefixture.Picture(t, color.NRGBA{R: 210, G: 30, B: 20, A: 255})
	picB := imagefixture.Picture(t, color.NRGBA{R: 20, G: 180, B: 60, A: 255})

	entered := make(chan string, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	_ = loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		prompt, _ := req.Fields["prompt"].(string)
		entered <- prompt
		<-release
		if prompt == promptA {
			return loopImageReply(picA)
		}
		return loopImageReply(picB)
	})
	f := newLoopImageFixtureWithConfig(t, nil,
		loopImageStep(loopImageCall("stripe-a", promptA, nameA), loopImageCall("stripe-b", promptB, nameB)),
		loopImageTerminal())

	sid, done := f.start(t, loopImageChat)
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case prompt := <-entered:
			seen[prompt] = true
		case <-time.After(togetherOverlapWait):
			unblock()
			require.Failf(t, "changes on distinct stripes must meet",
				"expected two create_image bodies open at once at the image provider (different output files %q and %q); requests seen before the wait expired: %v",
				nameA, nameB, sortedTogetherKeys(seen))
			return
		}
	}
	unblock()
	require.NoError(t, loopImageAwait(t, done, "turn completed after both image bodies were released"))

	f.assertDisk(t, nameA, picA)
	f.assertDisk(t, nameB, picB)
	assert.Equal(t, "success", f.savedCall(t, sid, "stripe-a").Status)
	assert.Equal(t, "success", f.savedCall(t, sid, "stripe-b").Status)
	assert.ElementsMatch(t, []string{promptA, promptB}, enteredPrompts(seen))
}

func sortedTogetherKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func enteredPrompts(m map[string]bool) []string { return sortedTogetherKeys(m) }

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
