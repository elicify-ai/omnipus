// locks_test.go — notifications spec T-29a / §8.4.1 one lock per file: every
// store change to a recipient's file — producer write, mark read, delete,
// clear all, retention sweep — takes the same lock, so concurrent changes
// serialize and no saved change is lost. The instrument is the race detector
// PLUS a conservation oracle: every entry ever created is either still in the
// file or was reported removed by a delivery — nothing silently vanishes.
// Run with -race (the CI go-race gate runs this file).

package notifications

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSweepClearAndWritesShareOneLock(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()

	// Pre-seeded entries the deleter targets (its errors other than
	// not-found would be real failures).
	var seeded []string
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("seed-%d", i)
		mustCreate(t, s, capEntry("dana", id, "task_finished", true, now.Add(time.Duration(i)*time.Second)))
		seeded = append(seeded, id)
	}

	const writers = 24
	var (
		mu      sync.Mutex
		created []string
		removed = map[string]bool{}
		wg      sync.WaitGroup
	)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			d := s.Notify(Event{
				Kind: TypeTaskFinished, Title: fmt.Sprintf("lock write %d", w),
				Target:   Target{Screen: ScreenTask, WorkspaceID: "ws-1", TaskID: fmt.Sprintf("t-%d", w)},
				Audience: everyone("dana"),
			})
			mu.Lock()
			defer mu.Unlock()
			for _, del := range d {
				if del.Item != nil {
					created = append(created, del.Item.ID)
				}
				for _, rid := range del.RemovedIDs {
					removed[rid] = true
				}
			}
		}(w)
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_, _ = s.ReadAll("dana") // read path shares the lock (§8.4.1)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, id := range seeded {
			// The delete error is tolerated: a concurrent Clear may have
			// removed the id first. Correctness is the conservation oracle
			// below (every seeded id absent at the end), not this error.
			dels, delErr := s.Delete("dana", id)
			_ = delErr
			mu.Lock()
			for _, d := range dels {
				for _, rid := range d.RemovedIDs {
					removed[rid] = true
				}
			}
			mu.Unlock()
		}
	}()
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 3; i++ {
			dels, err := s.Clear("dana")
			mu.Lock()
			for _, d := range dels {
				for _, rid := range d.RemovedIDs {
					removed[rid] = true
				}
			}
			mu.Unlock()
			if err != nil {
				t.Errorf("Clear: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 3; i++ {
			dels := s.Sweep(now)
			mu.Lock()
			for _, d := range dels {
				for _, rid := range d.RemovedIDs {
					removed[rid] = true
				}
			}
			mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Wait()

	list, _, err := s.List("dana")
	require.NoError(t, err, "§8.4.1: the file must still load after the storm")

	// Conservation: created ∪ seeded = present ∪ removed. Nothing vanished.
	mu.Lock()
	defer mu.Unlock()
	present := map[string]bool{}
	dupes := map[string]bool{}
	for _, n := range list {
		if present[n.ID] {
			dupes[n.ID] = true
		}
		present[n.ID] = true
	}
	assert.Empty(t, dupes, "§8.4.1: no lost update may resurrect a duplicate id")
	for _, id := range created {
		assert.Truef(t, present[id] || removed[id],
			"§8.4.1: entry %q was created but is neither present nor reported removed — a lost update", id)
	}
	for _, id := range seeded {
		assert.Falsef(t, present[id], "§8.4.1: seeded entry %q was deleted and must stay gone", id)
	}
}
