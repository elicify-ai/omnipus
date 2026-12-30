//go:build s1seams

package agent

// B11 (#2486): create_image pair overlap and returned picture content.
//
// Spec tool table: create_image is T. Two create_image calls in one answer
// must have their provider work open at once, the second may finish first,
// and each call gets its own saved file, returned path and handed-over
// picture bytes. The gate sits in the image provider's reply body; the real
// create_image tool, loop and media handover stay in place.

import (
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func togetherBuiltinPairsCreateImage(t *testing.T) {
	const (
		callA   = "pair-img-a"
		callB   = "pair-img-b"
		promptA = "together pair image alpha 2486"
		promptB = "together pair image beta 2486"
		nameA   = "together-pair-image-a-2486.png"
		nameB   = "together-pair-image-b-2486.png"
	)
	picA := imagefixture.Picture(t, color.NRGBA{R: 210, G: 40, A: 255})
	picB := imagefixture.Picture(t, color.NRGBA{B: 210, G: 90, A: 255})

	entered := make(chan string, 4)
	var releaseMu sync.Mutex
	released := map[string]bool{}
	release := map[string]chan struct{}{
		promptA: make(chan struct{}),
		promptB: make(chan struct{}),
	}
	releasePrompt := func(prompt string) {
		releaseMu.Lock()
		defer releaseMu.Unlock()
		if released[prompt] {
			return
		}
		released[prompt] = true
		if ch, ok := release[prompt]; ok {
			close(ch)
		}
	}
	t.Cleanup(func() {
		releasePrompt(promptA)
		releasePrompt(promptB)
	})

	loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		prompt, _ := req.Fields["prompt"].(string)
		entered <- prompt
		if ch, ok := release[prompt]; ok {
			<-ch
		}
		if prompt == promptA {
			return loopImageReply(picA)
		}
		return loopImageReply(picB)
	})
	f := newLoopImageFixtureWithConfig(t, nil,
		loopImageStep(
			loopImageCall(callA, promptA, nameA),
			loopImageCall(callB, promptB, nameB),
		),
		loopImageTerminal(),
	)
	sid, done := f.start(t, loopImageChat)

	// Both create_image bodies must meet inside the image provider. Allow
	// turn start-up time for the first prompt, then the overlap wait for the
	// second.
	var order []string
	seen := map[string]bool{}
	wait := time.NewTimer(togetherSettleWait)
	defer wait.Stop()
	afterFirst := false
	for len(order) < 2 {
		select {
		case p := <-entered:
			if seen[p] {
				continue
			}
			seen[p] = true
			order = append(order, p)
			if !afterFirst {
				afterFirst = true
				if !wait.Stop() {
					<-wait.C
				}
				wait.Reset(togetherOverlapWait)
			}
		case <-wait.C:
			releasePrompt(promptA)
			releasePrompt(promptB)
			t.Fatalf("expected two create_image bodies open at once at the image provider (different output files %q and %q); prompts entered before the wait expired: %v",
				nameA, nameB, order)
		}
	}
	if !wait.Stop() {
		<-wait.C
	}
	if !seen[promptA] || !seen[promptB] {
		releasePrompt(promptA)
		releasePrompt(promptB)
		t.Fatalf("expected the two scripted create_image prompts %q and %q; entered: %v", promptA, promptB, order)
	}

	first, second := order[0], order[1]
	nameFor := map[string]string{promptA: nameA, promptB: nameB}
	picFor := map[string][]byte{promptA: picA, promptB: picB}
	releasePrompt(second)
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(f.workDir, "images", nameFor[second]))
		return err == nil
	}, togetherSettleWait, 10*time.Millisecond,
		"expected the second create_image body (%q) to finish and save %q while %q stayed open at the provider",
		second, nameFor[second], first)
	if _, err := os.Stat(filepath.Join(f.workDir, "images", nameFor[first])); !errors.Is(err, os.ErrNotExist) {
		releasePrompt(first)
		t.Fatalf("expected %q not to be saved while its body is still open at the provider; stat error: %v",
			nameFor[first], err)
	}

	releasePrompt(first)
	require.NoError(t, loopImageAwait(t, done, "turn completed after both image bodies were released"))

	f.assertDisk(t, nameA, picA)
	f.assertDisk(t, nameB, picB)
	assert.Equal(t, "success", f.savedCall(t, sid, callA).Status, "call A must be saved as a success")
	assert.Equal(t, "success", f.savedCall(t, sid, callB).Status, "call B must be saved as a success")

	endA := f.liveEnd(t, sid, callA)
	endB := f.liveEnd(t, sid, callB)
	require.False(t, endA.IsError, "call A must end without an error; result: %s", endA.Result)
	require.False(t, endB.IsError, "call B must end without an error; result: %s", endB.Result)
	resA := loopImageResult(t, endA.Result)
	resB := loopImageResult(t, endB.Result)
	assert.Equal(t, "images/"+nameA, resA.Path, "call A must return its own picture path")
	assert.NotContains(t, resA.Path, nameB)
	assert.Equal(t, "images/"+nameB, resB.Path, "call B must return its own picture path")
	assert.NotContains(t, resB.Path, nameA)

	msgs := f.mediaFor(t, sid)
	require.Len(t, msgs, 2, "one picture handover per created image")
	byID := make(map[string]bus.OutboundMediaMessage, len(msgs))
	for _, m := range msgs {
		byID[m.ToolCallID] = m
	}
	msgA, okA := byID[callA]
	require.True(t, okA, "call A must hand over its own picture; handovers: %v", msgs)
	msgB, okB := byID[callB]
	require.True(t, okB, "call B must hand over its own picture; handovers: %v", msgs)
	f.assertHandedOver(t, msgA, callA, nameA, picFor[promptA])
	f.assertHandedOver(t, msgB, callB, nameB, picFor[promptB])
	f.assertCount(t, sid, 2)
}
