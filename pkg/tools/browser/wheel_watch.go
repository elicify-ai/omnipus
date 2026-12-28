package browser

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

const (
	// wheelHeldTimeout is what all watchers together get when a person takes the
	// browser, wheelFreeTimeout when they give it back.
	wheelHeldTimeout = 2 * time.Second
	wheelFreeTimeout = 5 * time.Second
)

// wheelWatcher is told when a person takes the browser (held) or gives it back.
// A feature registers one in its own file:
//
//	var _ = watchWheel(wheelWatcher{name: "phone view", changed: ...})
//
// changed must end when ctx ends, and must leave the person's typing, cursor and
// front tab alone. It runs beside the person's input, never before it.
type wheelWatcher struct {
	name    string
	changed func(ctx context.Context, m *BrowserManager, tabSet string, held bool) error
}

var wheelWatchers []wheelWatcher

func watchWheel(w wheelWatcher) struct{} {
	wheelWatchers = append(wheelWatchers, w)
	return struct{}{}
}

// wheelChangeKey is the key of the time of the change, in the ctx of a watcher.
type wheelChangeKey struct{}

// wheelNews is one announced change. done closes when every watcher has returned.
type wheelNews struct {
	done chan struct{}

	mu      sync.Mutex
	waiting []string // names of the watchers that have not returned
	gaveUp  bool     // an agent call went on without waiting any longer
}

// announceWheelLocked tells the watchers if the browser went from free to held or
// back since the last time. A wheel that moves from one person or window to
// another is no change. The caller holds lv.mu; the watchers run without it, and
// one change is finished before the next one starts.
func (lv *LiveView) announceWheelLocked() {
	held := lv.isStoodDownLocked()
	if held == lv.wheelAnnounced {
		return
	}
	lv.wheelAnnounced = held
	if lv.mgr != nil {
		if held {
			lv.mgr.heldTabSets.Store(lv.sessionID, true)
		} else {
			lv.mgr.heldTabSets.Delete(lv.sessionID)
		}
	}
	watchers := slices.Clone(wheelWatchers)
	if len(watchers) == 0 || lv.mgr == nil {
		return
	}
	before, news := lv.wheelNews, &wheelNews{done: make(chan struct{})}
	for _, w := range watchers {
		news.waiting = append(news.waiting, w.name)
	}
	lv.wheelNews = news
	at := time.Now()
	go func() {
		defer close(news.done)
		if before != nil {
			<-before.done
		}
		news.deliver(watchers, lv.mgr, lv.sessionID, held, at)
	}()
}

func (n *wheelNews) deliver(watchers []wheelWatcher, m *BrowserManager, tabSet string, held bool, at time.Time) {
	limit := wheelFreeTimeout
	if held {
		limit = wheelHeldTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), wheelChangeKey{}, at), limit)
	defer cancel()
	var wg sync.WaitGroup
	for _, w := range watchers {
		wg.Go(func() {
			err := w.changed(ctx, m, tabSet, held)
			n.mu.Lock()
			n.waiting = slices.DeleteFunc(n.waiting, func(name string) bool { return name == w.name })
			n.mu.Unlock()
			if err != nil {
				logger.WarnCF("browser", "A change of who drives the browser was not fully handled",
					map[string]any{"watcher": w.name, "tab_set": tabSet, "held": held, "error": err.Error()})
			}
		})
	}
	wg.Wait()
}

// waitForWheelNews lets an agent's call wait until the watchers have handled that
// the browser is free again, at most wheelFreeTimeout. After that the call, and
// the ones after it, go on, and the log names what did not finish.
func (r *LiveViewRegistry) waitForWheelNews(ctx context.Context, tabSet, toolName string) {
	lv, ok := r.lookup(tabSet)
	if !ok {
		return
	}
	lv.mu.Lock()
	lv.announceWheelLocked() // a hold can also end because its window is gone
	news, held := lv.wheelNews, lv.wheelAnnounced
	lv.mu.Unlock()
	if news == nil || held {
		return
	}
	news.mu.Lock()
	gaveUp := news.gaveUp
	news.mu.Unlock()
	if gaveUp {
		return
	}
	limit := time.NewTimer(wheelFreeTimeout)
	defer limit.Stop()
	select {
	case <-news.done:
	case <-ctx.Done():
	case <-limit.C:
		news.mu.Lock()
		news.gaveUp = true
		names := strings.Join(news.waiting, ", ")
		news.mu.Unlock()
		logger.WarnCF("browser", "An agent's call went on before a change of who drives the browser was handled",
			map[string]any{"watchers": names, "tab_set": tabSet, "tool": toolName})
	}
}
