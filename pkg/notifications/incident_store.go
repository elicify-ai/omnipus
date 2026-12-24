// incident_store.go — the store operations the §14.3 incident tracker needs
// beyond create, coalesce and resolve: re-opening a recently resolved entry
// and listing the unresolved incident entries that seed the tracker at
// start-up.
package notifications

import (
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// IncidentCause is one listed cause of provider_connections_failing (§7.1).
// Provider is the failing provider's display name.
type IncidentCause struct { // not-wire-format: on-disk form; the wire form is gen.Notification.Causes (wire.go)
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
}

// withIncident copies an event's incident fields onto the entry.
func (n Notification) withIncident(f *IncidentFields) Notification {
	if f == nil {
		return n
	}
	n.ProviderID, n.Provider = f.ProviderID, f.Provider
	n.AffectedChatCount, n.Causes, n.CausesOmitted = f.AffectedChatCount, f.Causes, f.CausesOmitted
	return n
}

// Reopen re-opens, for every recipient, the most recently resolved entry of
// kind with coalesce key key (§14.3 "resolved → open (re-opened)", §8.3
// "re-opened"): resolution cleared, marked unread, content refreshed from
// title, body and fields, no pop-up. It returns one notification_changed
// "updated" frame per re-opened entry, after the removal frame of any aged
// entries the same write swept (§8.5). A recipient with no such entry is
// skipped; a failed write logs one ERROR and leaves that entry resolved.
// Title and body are masked like every router text (§15.1).
func (s *Store) Reopen(kind, key, title, body string, fields *IncidentFields) []Delivery {
	if key == "" {
		return nil
	}
	info, ok := LookupKind(kind)
	if !ok {
		logger.ErrorCF("notifications", "notification kind is not in the catalogue; nothing re-opened",
			map[string]any{"kind": kind, "key": key})
		return nil
	}
	users, err := s.recipients()
	if err != nil {
		logger.ErrorCF("notifications", "notification files could not be listed; nothing re-opened",
			map[string]any{"kind": kind, "key": key, "error": err.Error()})
		return nil
	}
	mTitle, mBody := maskEventText(info, title, body, key)
	now := time.Now()
	nowMs := now.UnixMilli()
	var out []Delivery
	for _, user := range users {
		var reopened *Notification
		swept, werr := s.mutate(user, now, func(doc *recipientDoc, _ removal) (bool, error) {
			idx := -1
			for i := range doc.Items {
				it := &doc.Items[i]
				if it.Type == kind && it.CoalesceKey == key && it.ResolvedAtMs != 0 &&
					(idx < 0 || it.ResolvedAtMs > doc.Items[idx].ResolvedAtMs) {
					idx = i
				}
			}
			if idx < 0 {
				return false, nil
			}
			doc.Revision++
			it := doc.Items[idx].withIncident(fields)
			it.Title, it.Body = mTitle, mBody
			it.ResolvedAtMs, it.Read, it.UpdatedAtMs, it.Revision = 0, false, nowMs, doc.Revision
			doc.Items[idx] = it
			reopened = &it
			return true, nil
		})
		if werr != nil {
			logger.ErrorCF("notifications", "notification could not be re-opened; it stays resolved",
				map[string]any{"kind": kind, "key": key, "recipient": user, "error": werr.Error()})
			continue
		}
		out = append(out, removalDelivery(user, swept)...)
		if reopened != nil {
			out = append(out, Delivery{Recipient: user, Frame: FrameChanged, Change: ChangeUpdated, Item: reopened})
		}
	}
	return out
}

// OpenIncident is one unresolved incident entry found in the store.
type OpenIncident struct {
	Kind        string
	CoalesceKey string
	ProviderID  string
	OpenedAt    time.Time
}

// OpenIncidents lists the distinct (kind, coalesce key) pairs of every
// unresolved entry of an incident kind, across all recipients, earliest
// first: the start-up seed of the tracker (§14.3 "gateway restart").
func (s *Store) OpenIncidents() ([]OpenIncident, error) {
	users, err := s.recipients()
	if err != nil {
		return nil, err
	}
	seen := map[string]int{}
	var out []OpenIncident
	for _, user := range users {
		items, _, lerr := s.list(user)
		if lerr != nil {
			return nil, lerr
		}
		for _, it := range items {
			if it.ResolvedAtMs != 0 || it.CoalesceKey == "" || !IsIncidentKind(it.Type) {
				continue
			}
			k := it.Type + "\x00" + it.CoalesceKey
			opened := time.UnixMilli(it.CreatedAtMs)
			if i, ok := seen[k]; ok {
				if opened.Before(out[i].OpenedAt) {
					out[i].OpenedAt = opened
				}
				continue
			}
			seen[k] = len(out)
			out = append(out, OpenIncident{Kind: it.Type, CoalesceKey: it.CoalesceKey, ProviderID: it.ProviderID, OpenedAt: opened})
		}
	}
	sortOpenIncidents(out)
	return out, nil
}
