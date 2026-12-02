// incident_notify.go — the gateway half of the §14.3 incident tracker: one
// tracker per gateway process, fed by the agent's per-attempt outcomes
// (§14.2), the measured memory state (D74) and the disk observer on
// fileutil.WriteFileAtomic (D73), applying the tracker's actions through the
// centre router with the §13.6 neutral titles. One goroutine owns the feed,
// so no producer blocks on the router's file I/O and the order of a source's
// events is kept. It never writes a chat line.
package gateway

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// incidentFeedQueueSize bounds the agent-side feeds; a full feed drops the
// event and counts it (a dropped success delays a resolution until the next
// observed attempt; it cannot invert one).
const incidentFeedQueueSize = 1024

// incidentNotifier owns one tracker and applies its actions.
type incidentNotifier struct {
	tracker  *notifications.IncidentTracker
	store    *notifications.Store
	emitter  notificationEmitter
	getCfg   func() *config.Config
	dataDir  string
	notifDir string

	attempts chan agent.ProviderAttemptOutcome
	memory   chan agent.MemoryState
	dropped  atomic.Uint64
}

// newIncidentNotifier builds the notifier and seeds its tracker from the
// store's unresolved incident entries (§14.3 "gateway restart"). dataDir is
// the data folder whose writes count for the disk incident; its
// notifications/ subfolder is excluded in both directions.
func newIncidentNotifier(store *notifications.Store, emitter notificationEmitter,
	getCfg func() *config.Config, dataDir string, now func() time.Time,
) *incidentNotifier {
	n := &incidentNotifier{
		tracker: notifications.NewIncidentTracker(now),
		store:   store, emitter: emitter, getCfg: getCfg,
		dataDir:  filepath.Clean(dataDir),
		notifDir: filepath.Join(filepath.Clean(dataDir), "notifications"),
		attempts: make(chan agent.ProviderAttemptOutcome, incidentFeedQueueSize),
		memory:   make(chan agent.MemoryState, incidentFeedQueueSize),
	}
	if store != nil {
		open, err := store.OpenIncidents()
		if err != nil {
			logger.ErrorCF("notifications", "open incident entries could not be read; the tracker starts empty",
				map[string]any{"error": err.Error()})
		} else {
			n.tracker.Seed(open)
		}
	}
	return n
}

// startIncidentTracker wires the tracker into the agent and the disk
// observer and runs its feed until done closes.
func startIncidentTracker(store *notifications.Store, al *agent.AgentLoop,
	getCfg func() *config.Config, dataDir string, done <-chan struct{},
) *incidentNotifier {
	if store == nil || al == nil {
		return nil
	}
	n := newIncidentNotifier(store, al, getCfg, dataDir, nil)
	disk, stopDisk := fileutil.StartDiskObserver()
	al.SetProviderIncidentObserver(n.enqueueAttempt)
	agent.SetMemoryStateObserver(n.enqueueMemory)
	go func() {
		defer func() {
			al.SetProviderIncidentObserver(nil)
			agent.SetMemoryStateObserver(nil)
			stopDisk()
		}()
		n.run(disk, done)
	}()
	return n
}

// enqueueAttempt is the agent's attempt feed: it never blocks a turn.
func (n *incidentNotifier) enqueueAttempt(o agent.ProviderAttemptOutcome) {
	select {
	case n.attempts <- o:
	default:
		n.countDrop("provider attempt")
	}
}

// enqueueMemory is the admission memory feed: it never blocks admission.
func (n *incidentNotifier) enqueueMemory(s agent.MemoryState) {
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
		case o := <-n.attempts:
			n.handleAttempt(o)
		case s := <-n.memory:
			n.handleMemory(s)
		case w := <-disk:
			n.handleWrite(w)
		}
	}
}

// handleAttempt feeds one observed attempt to the tracker.
func (n *incidentNotifier) handleAttempt(o agent.ProviderAttemptOutcome) {
	if o.Succeeded {
		n.apply(n.tracker.ProviderSucceeded(o.ProviderID))
		return
	}
	if o.Kind == "" {
		return
	}
	n.apply(n.tracker.ProviderFailed(notifications.ProviderFailure{
		Kind: o.Kind, ProviderID: o.ProviderID, Reason: o.Reason, ChatID: o.SessionID, Says: o.Says,
	}))
}

// handleMemory feeds a memory-state change (D74): memory opens on
// pressure, concurrency_reduced while the memory cap binds.
func (n *incidentNotifier) handleMemory(s agent.MemoryState) {
	n.apply(n.tracker.ResourceChanged(notifications.ResourceMemory, s.High, 0))
	n.apply(n.tracker.ResourceChanged(notifications.ResourceConcurrency, s.ConcurrencyReduced, s.Limit))
}

// handleWrite feeds one observed write (D73). Only writes under the data
// folder count, and never the notification/preference store's own writes.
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
	return isWithin(p, n.dataDir) && !isWithin(p, n.notifDir)
}

func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// apply turns the tracker's actions into router calls and delivers frames.
func (n *incidentNotifier) apply(actions []notifications.IncidentAction) {
	for _, a := range actions {
		title, body := incidentText(a)
		fields := &notifications.IncidentFields{
			ProviderID: a.ProviderID, AffectedChatCount: a.AffectedChatCount,
			Causes: displayCauses(a.Causes), CausesOmitted: a.CausesOmitted,
		}
		if a.ProviderID != "" {
			fields.Provider = providers.DisplayName(a.ProviderID)
		}
		switch a.Op {
		case notifications.IncidentResolve:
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

// displayCauses names each cause's provider by its display name, as the
// entry's top-level provider field does (§7.1: provider is the display name,
// provider_id the id); the order stays the tracker's (earliest, then id).
func displayCauses(in []notifications.IncidentCause) []notifications.IncidentCause {
	if len(in) == 0 {
		return nil
	}
	out := make([]notifications.IncidentCause, len(in))
	for i, c := range in {
		out[i] = notifications.IncidentCause{Provider: providers.DisplayName(c.Provider), Reason: c.Reason}
	}
	return out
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

// incidentText renders the §13.6 neutral centre title and body.
func incidentText(a notifications.IncidentAction) (title, body string) {
	name := providers.DisplayName(a.ProviderID)
	switch a.Kind {
	case notifications.TypeProviderUnreachable:
		title = name + " can't be reached"
		if words := agent.IncidentReasonWords(a.Reason); words != "" {
			title += ": " + words
		}
		return title, chatsWaiting(a.AffectedChatCount)
	case notifications.TypeProviderError:
		return name + " returned an error", quoted(a.Says)
	case notifications.TypeProviderQuotaExhausted:
		return name + ": account out of credit", quoted(a.Says)
	case notifications.TypeProviderRateLimited:
		return name + " is limiting requests", chatsWaiting(a.AffectedChatCount)
	case notifications.TypeProviderConnectionsFailing:
		lines := make([]string, 0, len(a.Causes)+1)
		for _, c := range a.Causes {
			line := providers.DisplayName(c.Provider)
			if words := agent.IncidentReasonWords(c.Reason); words != "" {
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
		if a.Key == "resources:disk" {
			return "Disk space is running low", "Saving files fails until space is freed"
		}
		return "Memory is running low", "Fewer agents run at once until it recovers"
	case notifications.TypeConcurrencyReduced:
		return "Fewer agents run at once", fmt.Sprintf("Limited to %d because memory is low", a.Limit)
	}
	return "", ""
}

// quoted is the §13.6 "\"{provider_says}\"" body ("" when the provider
// said nothing).
func quoted(says string) string {
	if says == "" {
		return ""
	}
	return "\"" + says + "\""
}

// chatsWaiting is "{affected_chat_count} chats waiting" ("" for none).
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
