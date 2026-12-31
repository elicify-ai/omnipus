//go:build !windows && s1seams

package tools

// B4 (#2486) seam cases: deterministic overwrite-off contenders at the shared
// production file stripe, cancellation while waiting, a waiter whose real
// path changed while it waited, and a stripe collision bound to the production
// lock (keys from tools.FilePathKey and stripes from task.TaskFileLock.Get).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

const fileOrderHookWait = 15 * time.Second

// fileOrderWaitStep waits for a step in the test's own bounded join and names
// the phase that stalled.
func fileOrderWaitStep[T any](t *testing.T, phase, step string, ch <-chan T) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(fileOrderHookWait):
		t.Fatalf("%s: stalled waiting for %s (test harness bound %s)", phase, step, fileOrderHookWait)
	}
}

func fileOrderStripe(realPath string) *sync.Mutex {
	return task.TaskFileLock.Get(FilePathKey(realPath))
}

// TestFilePathKey_NormalizesCaseAndUnicode pins the published key contract:
// case-folded and one Unicode form, including canonically equivalent dotted
// capital I (U+0130 vs ASCII I followed by U+0307), which requires
// normalizing before lowercasing as well as after.
func TestFilePathKey_NormalizesCaseAndUnicode(t *testing.T) {
	cafeNFC := "/work/Caf\u00e9-2486.txt"
	cafeNFD := "/work/Cafe\u0301-2486.txt"
	assert.Equal(t, FilePathKey(cafeNFC), FilePathKey(cafeNFD),
		"NFC and NFD spellings of the same path must map to one lock key")
	dottedCapitalI := "/work/\u0130-2486.txt"
	iPlusDot := "/work/I\u0307-2486.txt"
	assert.Equal(t, FilePathKey(dottedCapitalI), FilePathKey(iPlusDot),
		"U+0130 and ASCII I + U+0307 are canonically equivalent and must share one lock key")
	assert.Equal(t, FilePathKey("/work/CaseAlias-2486.txt"), FilePathKey("/work/casealias-2486.txt"),
		"case spellings of one path must share one lock key")
	assert.NotEqual(t, FilePathKey("/work/a-2486.txt"), FilePathKey("/work/b-2486.txt"),
		"the key must distinguish genuinely different paths; a constant key would serialize every file")
}

// TestFileToolOrder_OverwriteOffSingleWinner stages two overwrite-off writers
// at the production stripe. The first holds the stripe through the file
// change lock; the second cannot complete while it is held; after release the
// winner owns the saved bytes and the loser gets the expected file_exists
// refusal.
func TestFileToolOrder_OverwriteOffSingleWinner(t *testing.T) {
	w := newFileOrderWorld(t)
	target := filepath.Join(w.work, "new-leaf-2486.txt")
	realTarget := filepath.Join(fileOrderRealPath(t, w.work), "new-leaf-2486.txt")
	const contentA, contentB = "writer-A-2486\n", "writer-B-2486\n"

	entered := make(chan string, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var calls atomic.Int32
	var blocked atomic.Bool
	var hookPath atomic.Value
	restore := SetFileChangeLockAcquiredForTest(func(o FileChangeLockObservation) {
		if o.Contended {
			return
		}
		realPath := o.RealPath
		hookPath.Store(realPath)
		if calls.Add(1) == 1 {
			blocked.Store(true)
			entered <- realPath
			<-release
		}
	})
	t.Cleanup(restore)

	var res1, res2 *ToolResult
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		res1 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentA, "overwrite": false})
	}()
	fileOrderWaitStep(t, "overwrite-off", "the first writer inside the lock hook", entered)
	require.True(t, blocked.Load(), "the hook must have staged the first writer")
	loadedPath, ok := hookPath.Load().(string)
	require.True(t, ok, "the hook stored the authorized real path as a string")
	assert.Equal(t, realTarget, loadedPath, "the hook receives the authorized real path")

	stripe := fileOrderStripe(realTarget)
	if stripe.TryLock() {
		stripe.Unlock()
		t.Fatalf("overwrite-off: the first writer must hold the production stripe %q while inside the lock hook", realTarget)
	}

	go func() {
		defer close(secondDone)
		res2 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentB, "overwrite": false})
	}()
	select {
	case <-secondDone:
		unblock()
		t.Fatalf("overwrite-off: the second overwrite-off writer finished while the first held the production stripe")
	case <-time.After(750 * time.Millisecond):
	}
	unblock()
	fileOrderWaitStep(t, "overwrite-off", "the first writer after release", firstDone)
	fileOrderWaitStep(t, "overwrite-off", "the second writer after release", secondDone)

	require.NotNil(t, res1)
	require.NotNil(t, res2)
	require.Falsef(t, res1.IsError, "the writer that held the stripe must succeed: %s", res1.ForLLM)
	saved, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, contentA, string(saved), "the successful writer owns the saved bytes")
	require.Truef(t, res2.IsError, "the second overwrite-off writer must be refused; got: %s", res2.ForLLM)
	var refusal struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
		Path   string `json:"path"`
	}
	require.NoErrorf(t, json.Unmarshal([]byte(res2.ForLLM), &refusal),
		"the overwrite-off refusal must be the structured file_exists payload; got: %s", res2.ForLLM)
	assert.Equal(t, FileExistsRefusalCode, refusal.Error,
		"the loser gets the expected overwrite refusal, not an arbitrary error")
	assert.NotEmpty(t, refusal.Reason, "the refusal carries its human reason")
}

// TestFileToolOrder_CancellationWhileWaiting cancels a writer queued behind a
// held stripe. The holder's change lands; the cancelled waiter returns a
// cancellation error and changes nothing.
func TestFileToolOrder_CancellationWhileWaiting(t *testing.T) {
	w := newFileOrderWorld(t)
	const base = "cancel-base-2486\n"
	target := filepath.Join(w.work, "cancel-2486.txt")
	require.NoError(t, os.WriteFile(target, []byte(base), 0o600))
	realTarget := filepath.Join(fileOrderRealPath(t, w.work), "cancel-2486.txt")

	entered := make(chan string, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var calls atomic.Int32
	restore := SetFileChangeLockAcquiredForTest(func(o FileChangeLockObservation) {
		if o.Contended {
			return
		}
		realPath := o.RealPath
		if calls.Add(1) == 1 {
			entered <- realPath
			<-release
		}
	})
	t.Cleanup(restore)

	var held, cancelled *ToolResult
	heldDone := make(chan struct{})
	waiterDone := make(chan struct{})
	go func() {
		defer close(heldDone)
		held = w.append.Execute(w.ctx, map[string]any{"path": target, "content": "held-first-2486\n"})
	}()
	fileOrderWaitStep(t, "cancellation", "the holder inside the lock hook", entered)
	if stripe := fileOrderStripe(realTarget); stripe.TryLock() {
		stripe.Unlock()
		t.Fatalf("cancellation: the holder must hold the production stripe while inside the lock hook")
	}

	waiterCtx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	go func() {
		defer close(waiterDone)
		cancelled = w.append.Execute(waiterCtx, map[string]any{"path": target, "content": "cancelled-second-2486\n"})
	}()
	select {
	case <-waiterDone:
		unblock()
		t.Fatalf("cancellation: the waiter finished while the holder still held the production stripe")
	case <-time.After(750 * time.Millisecond):
	}
	cancel()
	unblock()
	fileOrderWaitStep(t, "cancellation", "the holder after release", heldDone)
	fileOrderWaitStep(t, "cancellation", "the cancelled waiter after release", waiterDone)

	require.NotNil(t, held)
	require.Falsef(t, held.IsError, "the holder's change must succeed: %s", held.ForLLM)
	require.NotNil(t, cancelled)
	require.Truef(t, cancelled.IsError, "the cancelled waiter must return an error; got: %s", cancelled.ForLLM)
	if cancelled.Err != nil {
		assert.Truef(t, errors.Is(cancelled.Err, context.Canceled) || strings.Contains(cancelled.ForLLM, context.Canceled.Error()),
			"the waiter must report context cancellation, not another failure: err=%v text=%s", cancelled.Err, cancelled.ForLLM)
	} else {
		assert.Contains(t, cancelled.ForLLM, context.Canceled.Error(),
			"the waiter must report context cancellation")
	}
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, base+"held-first-2486\n", string(got),
		"the cancelled waiter must change nothing; the holder's change is the only one saved")
	assert.NotContains(t, string(got), "cancelled-second-2486")
}

// TestFileToolOrder_WaiterWhoseRealPathChangedRefused holds a relative leaf
// link's target steady until a waiter is queued behind the stripe, then points
// the link at another file while the waiter waits. The waiter must refuse,
// change neither file, and leave the link as the link it now is.
func TestFileToolOrder_WaiterWhoseRealPathChangedRefused(t *testing.T) {
	w := newFileOrderWorld(t)
	const base = "base-2486\n"
	targetA := filepath.Join(w.work, "changed-target-a-2486.txt")
	targetB := filepath.Join(w.work, "changed-target-b-2486.txt")
	require.NoError(t, os.WriteFile(targetA, []byte(base), 0o600))
	require.NoError(t, os.WriteFile(targetB, []byte(base), 0o600))
	link := filepath.Join(w.work, "changed-link-2486.txt")
	require.NoError(t, os.Symlink(filepath.Base(targetA), link))
	realA := filepath.Join(fileOrderRealPath(t, w.work), "changed-target-a-2486.txt")

	entered := make(chan string, 1)
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	t.Cleanup(unblock)
	var calls atomic.Int32
	hookPaths := make(chan string, 2)
	var retargetErr atomic.Value
	restore := SetFileChangeLockAcquiredForTest(func(o FileChangeLockObservation) {
		if o.Contended {
			return
		}
		realPath := o.RealPath
		hookPaths <- realPath
		switch calls.Add(1) {
		case 1:
			entered <- realPath
			<-releaseFirst
		case 2:
			// The waiter now holds the first stripe, before reauthorization.
			if err := os.Remove(link); err != nil {
				retargetErr.Store(err)
				return
			}
			if err := os.Symlink(filepath.Base(targetB), link); err != nil {
				retargetErr.Store(err)
			}
		}
	})
	t.Cleanup(restore)

	var first, waiter *ToolResult
	firstDone := make(chan struct{})
	waiterDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		first = w.append.Execute(w.ctx, map[string]any{"path": link, "content": "first-through-link-2486\n"})
	}()
	fileOrderWaitStep(t, "changed-real-path", "the first writer inside the lock hook", entered)
	require.Equal(t, realA, <-hookPaths, "the first writer resolved the link to target A")

	go func() {
		defer close(waiterDone)
		waiter = w.append.Execute(w.ctx, map[string]any{"path": link, "content": "waiter-must-not-write-2486\n"})
	}()
	select {
	case <-waiterDone:
		unblock()
		t.Fatalf("changed-real-path: the waiter finished while the first writer still held target A's stripe")
	case <-time.After(750 * time.Millisecond):
	}
	unblock()
	fileOrderWaitStep(t, "changed-real-path", "the first writer after release", firstDone)
	fileOrderWaitStep(t, "changed-real-path", "the waiter after the link moved", waiterDone)
	require.Nil(t, retargetErr.Load(), "SETUP: retargeting the link inside the waiter's lock hook must succeed")

	require.NotNil(t, first)
	require.Falsef(t, first.IsError, "the first writer through the link must succeed: %s", first.ForLLM)
	require.NotNil(t, waiter)
	require.Truef(t, waiter.IsError, "a waiter whose real path changed must return an error; got: %s", waiter.ForLLM)
	assert.Contains(t, waiter.ForLLM, "leads to a different file now",
		"the refusal is the changed-target error, not a generic write failure")
	assert.Equal(t, realA, <-hookPaths, "SETUP: the waiter resolved the link to target A before waiting on its stripe")

	gotA, err := os.ReadFile(targetA)
	require.NoError(t, err)
	assert.Equal(t, base+"first-through-link-2486\n", string(gotA),
		"target A holds only the first writer's change; the waiter wrote nothing there")
	gotB, err := os.ReadFile(targetB)
	require.NoError(t, err)
	assert.Equal(t, base, string(gotB),
		"target B is unchanged: the waiter refused instead of writing the file it no longer locked")

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must remain a link; mode=%v", info.Mode())
	dest, err := os.Readlink(link)
	require.NoError(t, err)
	assert.Equal(t, filepath.Base(targetB), dest, "the link remains the retargeted link")
}

// TestFileToolOrder_CollisionBindsProductionLock finds two real paths that
// map to the same production stripe through FilePathKey and TaskFileLock.Get.
// The waiter on that stripe must really wait while the first change is held,
// a change on a different stripe must still proceed, and both colliding files
// must keep their own complete change after release.
func TestFileToolOrder_CollisionBindsProductionLock(t *testing.T) {
	w := newFileOrderWorld(t)
	realWork := fileOrderRealPath(t, w.work)
	first := "collide-first-2486.txt"
	firstReal := filepath.Join(realWork, first)
	wantStripe := fileOrderStripe(firstReal)

	second := ""
	var secondReal string
	for i := 0; i < 100000; i++ {
		name := fmt.Sprintf("collide-candidate-%d-2486.txt", i)
		candidate := filepath.Join(realWork, name)
		if fileOrderStripe(candidate) == wantStripe && candidate != firstReal {
			second = name
			secondReal = candidate
			break
		}
	}
	require.NotEmpty(t, second, "SETUP: two distinct paths must share one of the 64 production stripes")
	require.Same(t, wantStripe, fileOrderStripe(secondReal),
		"both paths must map to the same production stripe")

	// B4 (#2486): choose a separate production stripe for the control writer.
	var third, thirdReal string
	for i := 0; i < 100000; i++ {
		name := fmt.Sprintf("collide-other-stripe-%d-2486.txt", i)
		candidate := filepath.Join(realWork, name)
		if candidate != firstReal && candidate != secondReal && fileOrderStripe(candidate) != wantStripe {
			third, thirdReal = name, candidate
			break
		}
	}
	require.NotEmpty(t, third, "SETUP: a third distinct path must map to a different production stripe")
	require.NotSame(t, wantStripe, fileOrderStripe(thirdReal),
		"SETUP: the third path must use a different production stripe")

	firstPath := filepath.Join(w.work, first)
	secondPath := filepath.Join(w.work, second)
	thirdPath := filepath.Join(w.work, third)
	require.NoError(t, os.WriteFile(firstPath, []byte("first-base-2486\n"), 0o600))
	require.NoError(t, os.WriteFile(secondPath, []byte("second-base-2486\n"), 0o600))
	require.NoError(t, os.WriteFile(thirdPath, []byte("third-base-2486\n"), 0o600))

	entered := make(chan string, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var calls atomic.Int32
	var hookFirst atomic.Value
	restore := SetFileChangeLockAcquiredForTest(func(o FileChangeLockObservation) {
		if o.Contended {
			return
		}
		realPath := o.RealPath
		if calls.Add(1) == 1 {
			hookFirst.Store(realPath)
			entered <- realPath
			<-release
		}
	})
	t.Cleanup(restore)

	var resFirst, resSecond, resThird *ToolResult
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	thirdDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		resFirst = w.append.Execute(w.ctx, map[string]any{"path": firstPath, "content": "first-own-2486\n"})
	}()
	fileOrderWaitStep(t, "stripe collision", "the first colliding writer inside the lock hook", entered)
	loadedFirst, ok := hookFirst.Load().(string)
	require.True(t, ok, "the hook stored the first colliding path as a string")
	assert.Equal(t, firstReal, loadedFirst,
		"the hook receives the first colliding path's authorized real path")
	if stripe := fileOrderStripe(firstReal); stripe.TryLock() {
		stripe.Unlock()
		unblock()
		t.Fatalf("stripe collision: the first writer must hold the production stripe %q", firstReal)
	}

	go func() {
		defer close(secondDone)
		resSecond = w.append.Execute(w.ctx, map[string]any{"path": secondPath, "content": "second-own-2486\n"})
	}()
	go func() {
		defer close(thirdDone)
		resThird = w.append.Execute(w.ctx, map[string]any{"path": thirdPath, "content": "third-own-2486\n"})
	}()
	// A change on a different production stripe must proceed while the first
	// colliding change is still held: the collision only delays its peer.
	fileOrderWaitStep(t, "stripe collision", "the different-stripe writer while the collision holder is held", thirdDone)
	require.NotNil(t, resThird)
	require.Falsef(t, resThird.IsError, "a different stripe must not wait for the colliding stripe: %s", resThird.ForLLM)
	gotThird, err := os.ReadFile(thirdPath)
	require.NoError(t, err)
	assert.Equal(t, "third-base-2486\nthird-own-2486\n", string(gotThird))

	select {
	case <-secondDone:
		unblock()
		t.Fatalf("stripe collision: the same-stripe waiter finished while the first writer still held the production stripe")
	case <-time.After(750 * time.Millisecond):
	}
	unblock()
	fileOrderWaitStep(t, "stripe collision", "the first colliding writer after release", firstDone)
	fileOrderWaitStep(t, "stripe collision", "the colliding waiter after release", secondDone)

	require.NotNil(t, resFirst)
	require.NotNil(t, resSecond)
	require.Falsef(t, resFirst.IsError, "first colliding file append failed: %s", resFirst.ForLLM)
	require.Falsef(t, resSecond.IsError, "second colliding file append failed: %s", resSecond.ForLLM)
	gotFirst, err := os.ReadFile(firstPath)
	require.NoError(t, err)
	gotSecond, err := os.ReadFile(secondPath)
	require.NoError(t, err)
	assert.Equal(t, "first-base-2486\nfirst-own-2486\n", string(gotFirst))
	assert.Equal(t, "second-base-2486\nsecond-own-2486\n", string(gotSecond))
}
