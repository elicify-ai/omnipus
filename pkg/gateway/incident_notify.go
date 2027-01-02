// incident_notify.go — the gateway half of the §14.3 incident tracker. One
// tracker per gateway process (notifications.IncidentTracker). This file
// seeds it at start-up from the unresolved incident entries in the store,
// takes three feeds — the agent's finished provider attempts (§14.2,
// EnqueueProviderAttempt), the measured memory state (D74) and the disk observer on
// fileutil.WriteFileAtomic (D73) — and applies every action through the
// centre router with the §13.6 neutral titles. One goroutine applies
// everything, so no producer waits on the router's file I/O and each feed's
// order is kept. It never writes a chat line (FR-L2-4).
package gateway

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// incidentFeedQueueSize bounds the agent and memory feeds. A full feed drops
// the batch and counts it: the tracker's state is already updated, so a drop
// loses one delivery, never the state, and the next action of the same
// entry carries the current content.
const incidentFeedQueueSize = 1024

// incidentNotifier applies one tracker's actions.
type incidentNotifier struct {
	tracker  *notifications.IncidentTracker
	store    *notifications.Store
	emitter  notificationEmitter
	getCfg   func() *config.Config
	dataDir  string
	notifDir string

	attempts chan notifications.ProviderAttempt
	actions  chan []notifications.IncidentAction
	memory   chan notifications.MemoryState
	dropped  atomic.Uint64
}

// providerSaysDisplayMax is the display cap on the provider's words in an
// incident entry (§13.3: at most 300 code points, then "…").
const providerSaysDisplayMax = 300

// newIncidentTracker is the process's tracker: provider names are the
// catalog display names (§7.1, FR-L2-7).
func newIncidentTracker() *notifications.IncidentTracker {
	return notifications.NewIncidentTracker(nil, providers.DisplayName)
}

// newIncidentNotifier builds the notifier over tracker and seeds the tracker
// from the store's unresolved incident entries (§14.3 "gateway restart").
// dataDir is the data folder whose writes count for the disk incident; its
// notifications/ subfolder is excluded in both directions.
func newIncidentNotifier(store *notifications.Store, emitter notificationEmitter,
	getCfg func() *config.Config, dataDir string, tracker *notifications.IncidentTracker,
) *incidentNotifier {
	n := &incidentNotifier{
		tracker: tracker,
		store:   store, emitter: emitter, getCfg: getCfg,
		attempts: make(chan notifications.ProviderAttempt, incidentFeedQueueSize),
		actions:  make(chan []notifications.IncidentAction, incidentFeedQueueSize),
		memory:   make(chan notifications.MemoryState, incidentFeedQueueSize),
	}
	if dataDir != "" {
		n.dataDir = filepath.Clean(dataDir)
		n.notifDir = filepath.Join(n.dataDir, "notifications")
	}
	open, err := store.OpenIncidents()
	if err != nil {
		logger.ErrorCF("notifications", "open incident entries could not be read; the tracker starts empty",
			map[string]any{"error": err.Error()})
	} else {
		n.tracker.Seed(open)
	}
	return n
}

// startIncidentTracker seeds tracker, installs the disk observer and runs
// the feeds until done closes. onStop runs once when the feeds stop (the
// caller removes the agent and memory feeds it installed there). It returns
// nil, with one ERROR, when store or tracker is missing.
func startIncidentTracker(store *notifications.Store, emitter notificationEmitter,
	getCfg func() *config.Config, dataDir string, tracker *notifications.IncidentTracker,
	done <-chan struct{}, onStop ...func(),
) *incidentNotifier {
	if store == nil || tracker == nil {
		logger.ErrorCF("notifications", "incident tracker not started: the notification store or tracker is missing",
			map[string]any{"store": store != nil, "tracker": tracker != nil})
		return nil
	}
	n := newIncidentNotifier(store, emitter, getCfg, dataDir, tracker)
	disk, stopDisk := fileutil.StartDiskObserver()
	go func() {
		defer func() {
			stopDisk()
			for _, f := range onStop {
				if f != nil {
					f()
				}
			}
		}()
		n.run(disk, done)
	}()
	return n
}

// EnqueueProviderAttempt is the agent's per-attempt feed (§14.2), installed
// with AgentLoop.SetIncidentFeed. It never blocks a turn: when the queue is
// full the attempt is dropped and counted.
func (n *incidentNotifier) EnqueueProviderAttempt(a notifications.ProviderAttempt) {
	if n == nil {
		return
	}
	select {
	case n.attempts <- a:
	default:
		n.countDrop("provider attempt")
	}
}

// handleAttempt turns one observed attempt into tracker actions. The kind
// comes only from notifications.IncidentKindFor.
func (n *incidentNotifier) handleAttempt(a notifications.ProviderAttempt) {
	if a.ProviderID == "" {
		return
	}
	if a.OK {
		n.apply(n.tracker.ProviderSucceeded(a.ProviderID))
		return
	}
	kind := notifications.IncidentKindFor(a)
	if kind == "" {
		return
	}
	n.apply(n.tracker.ProviderFailed(notifications.ProviderFailure{
		Kind: kind, ProviderID: a.ProviderID, Reason: a.Reason, ChatID: a.ChatID,
		Says: capProviderSays(a.ProviderSays),
	}))
}

// capProviderSays cuts the provider's (already masked) words to the §13.3
// display cap and adds "…". A cut never splits a mask marker: when the cap
// falls inside one, the cut moves to the marker's start.
func capProviderSays(s string) string {
	r := []rune(s)
	if len(r) <= providerSaysDisplayMax {
		return s
	}
	cut := providerSaysDisplayMax
	marker := []rune(logger.MaskReplacement)
	for i := 0; i < cut && i+len(marker) <= len(r); i++ {
		if i+len(marker) > cut && string(r[i:i+len(marker)]) == logger.MaskReplacement {
			cut = i
			break
		}
	}
	return string(r[:cut]) + "…"
}

// EnqueueActions feeds ready tracker actions to the notifier. It never
// blocks.
func (n *incidentNotifier) EnqueueActions(actions []notifications.IncidentAction) {
	if n == nil || len(actions) == 0 {
		return
	}
	select {
	case n.actions <- actions:
	default:
		n.countDrop("provider incident")
	}
}

// EnqueueMemory is the admission memory feed (D74). It never blocks
// admission.
func (n *incidentNotifier) EnqueueMemory(s notifications.MemoryState) {
	if n == nil {
		return
	}
	select {
	case n.memory <- s:
	default:
		n.countDrop("memory state")
	}
}

func (n *incidentNotifier) countDrop(feed string) {
	total := n.dropped.Add(1)
	logger.WarnCF("notifications", "incident feed full; event dropped",
		map[string]any{"feed": feed, "dropped_total": total})
}

// run drains every feed on one goroutine until done closes.
func (n *incidentNotifier) run(disk <-chan fileutil.WriteOutcome, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case a := <-n.attempts:
			n.handleAttempt(a)
		case actions := <-n.actions:
			n.apply(actions)
		case s := <-n.memory:
			n.apply(n.tracker.MemoryChanged(s))
		case w := <-disk:
			n.handleWrite(w)
		}
	}
}

// handleWrite feeds one observed write (D73). Only writes under the data
// folder count, and never the notification and preference stores' own
// writes, in either direction.
func (n *incidentNotifier) handleWrite(w fileutil.WriteOutcome) {
	if !n.countsForDisk(w.Path) {
		return
	}
	switch {
	case w.NoSpace:
		n.apply(n.tracker.ResourceChanged(notifications.ResourceDisk, true, 0))
	case w.OK:
		n.apply(n.tracker.ResourceChanged(notifications.ResourceDisk, false, 0))
	}
}

// countsForDisk reports whether a write path is inside the data folder and
// outside its notifications/ folder.
func (n *incidentNotifier) countsForDisk(path string) bool {
	if path == "" || n.dataDir == "" || n.dataDir == "." {
		return false
	}
	p := filepath.Clean(path)
	return isWithinDir(p, n.dataDir) && !isWithinDir(p, n.notifDir)
}

func isWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// apply turns the tracker's actions into router calls and delivers frames.
func (n *incidentNotifier) apply(actions []notifications.IncidentAction) {
	for _, a := range actions {
		title, body := incidentText(a)
		fields := &notifications.IncidentFields{
			ProviderID: a.ProviderID, Provider: a.Provider, AffectedChatCount: a.AffectedChatCount,
			Causes: a.Causes, CausesOmitted: a.CausesOmitted,
		}
		switch a.Op {
		case notifications.IncidentResolve:
			// Resolution is emitted even for a recipient who has since
			// switched Notify off: the entry exists and must not stay open
			// (§14.3).
			deliverNotifications(n.emitter, n.store.Resolve(a.Kind, a.Key))
		case notifications.IncidentReopen:
			reopened := n.store.Reopen(a.Kind, a.Key, title, body, fields)
			if len(reopened) == 0 {
				// The resolved entry is gone (deleted or swept): a new entry.
				reopened = n.notify(a, title, body, fields)
			}
			deliverNotifications(n.emitter, reopened)
		default:
			deliverNotifications(n.emitter, n.notify(a, title, body, fields))
		}
	}
}

// notify creates or coalesces the action's entry for every configured
// account (§8.1 R3: system-wide).
func (n *incidentNotifier) notify(a notifications.IncidentAction, title, body string,
	fields *notifications.IncidentFields,
) []notifications.Delivery {
	return n.store.Notify(notifications.Event{
		Kind: a.Kind, Title: title, Body: body,
		Target:      incidentTarget(a),
		CoalesceKey: a.Key,
		Audience: notifications.Audience{
			Scope: notifications.AudienceEveryone, Accounts: configuredAccounts(n.getCfg),
		},
		Incident: fields,
	})
}

// incidentTarget is the entry's destination (§7.6): providers settings for
// the provider kinds, performance settings for the resource kinds.
func incidentTarget(a notifications.IncidentAction) notifications.Target {
	if a.Kind == notifications.TypeResourcesLow || a.Kind == notifications.TypeConcurrencyReduced {
		return notifications.Target{Screen: notifications.ScreenPerformanceSettings}
	}
	return notifications.Target{Screen: notifications.ScreenProvidersSettings, ProviderID: a.ProviderID}
}

// incidentText renders the §13.6 neutral centre title and body. A slot
// whose fact is missing uses the form without it (§11.4): no reason words,
// no quote, no chat count.
func incidentText(a notifications.IncidentAction) (title, body string) {
	name := a.Provider
	switch a.Kind {
	case notifications.TypeProviderUnreachable:
		title = name + " can't be reached"
		if words := providers.FailureReasonWords(a.Reason); words != "" {
			title += ": " + words
		}
		return title, chatsWaiting(a.AffectedChatCount)
	case notifications.TypeProviderError:
		return name + " returned an error", quotedSays(a.Says)
	case notifications.TypeProviderQuotaExhausted:
		// Missing credit and a used-up plan share this kind (issue #2548).
		return name + ": balance or quota exhausted", quotedSays(a.Says)
	case notifications.TypeProviderRateLimited:
		return name + " is limiting requests", chatsWaiting(a.AffectedChatCount)
	case notifications.TypeProviderConnectionsFailing:
		lines := make([]string, 0, len(a.Causes)+1)
		for _, c := range a.Causes {
			line := c.Provider
			if words := providers.FailureReasonWords(c.Reason); words != "" {
				line += ": " + words
			}
			lines = append(lines, line)
		}
		if a.CausesOmitted > 0 {
			lines = append(lines, fmt.Sprintf("and %d more", a.CausesOmitted))
		}
		return "Connections to AI providers are failing", strings.Join(lines, "\n")
	case notifications.TypeConnectionRestored:
		title = "Connections to AI providers restored"
		if a.ProviderID != "" {
			title = name + " reachable again"
		}
		return title, "after " + humanDuration(a.Duration)
	case notifications.TypeResourcesLow:
		if a.Key == notifications.DiskIncidentKey {
			return "Disk space is running low", "Saving files fails until space is freed"
		}
		return "Memory is running low", "Fewer agents run at once until it recovers"
	case notifications.TypeConcurrencyReduced:
		return "Fewer agents run at once", fmt.Sprintf("Limited to %d because memory is low", a.Limit)
	}
	return "", ""
}

// quotedSays is the §13.6 "\"{provider_says}\"" body; "" when the provider
// said nothing.
func quotedSays(says string) string {
	if says == "" {
		return ""
	}
	return "\"" + says + "\""
}

// chatsWaiting is "{affected_chat_count} chats waiting"; "" for none.
func chatsWaiting(n int) string {
	switch {
	case n <= 0:
		return ""
	case n == 1:
		return "1 chat waiting"
	}
	return fmt.Sprintf("%d chats waiting", n)
}

// humanDuration renders a duration in whole units: "45 s", "3 min",
// "2 h 5 min".
func humanDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	h := int(d.Hours())
	if m := int(d.Minutes()) - h*60; m > 0 {
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d h", h)
}
