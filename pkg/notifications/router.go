package notifications

import (
	"errors"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// AudienceScope selects the §8.1 recipient rule a producer's event follows.
type AudienceScope int

const (
	// AudienceSession is rule R1: the root session's owner. Owner set → that
	// user; owner read but empty → every configured account; owner unreadable
	// → no recipient and one ERROR (never a broadcast).
	AudienceSession AudienceScope = iota + 1
	// AudienceEveryone is rules R2 (workspace objects: task, plan, Calendar
	// schedule) and R3 (system-wide): every configured account. Attribution
	// fields (Task.Owner, Task.CreatedBy, Plan.Owner, job.CreatedBy) are never
	// recipients (FR-005a).
	AudienceEveryone
	// AudienceUser is the one named user in Owner: the person who pressed
	// Stop, for the Stop notice kept until landing 2 (D68). No account list
	// is consulted and nobody else is notified; an empty Owner has no
	// recipient.
	AudienceUser
)

// Audience is the recipient input of one event (§8.2 step 2). Accounts is the
// configured account list at the moment of the call; nothing assumes one user
// (D24).
type Audience struct {
	Scope         AudienceScope
	Owner         string
	OwnerReadable bool
	Accounts      []string
}

// Event is one producer call to the router (§8.2).
type Event struct {
	Kind        string
	Title       string
	Body        string
	Target      Target
	CoalesceKey string
	WorkspaceID string
	AgentID     string
	Audience    Audience
	// Severity is read only for a kind whose producer supplies it
	// (KindInfo.CallerSeverity); every other kind uses its catalogue
	// severity.
	Severity string
}

// Delivery frame types (§7.2).
const (
	FrameCreated = "notification_created"
	FrameChanged = "notification_changed"
	FrameDeleted = "notification_deleted"
	FrameCleared = "notification_cleared"
)

// Change kinds of a notification_changed frame (§7.2, §8.3).
const (
	ChangeUpdated  = "updated"
	ChangeRead     = "read"
	ChangeResolved = "resolved"
)

// Delivery is one frame for one recipient's connections, produced by a saved
// store change (§8.2 step 7). Frames are delivered only to the recipient's
// own connections. Nothing in this package sends to an outbound channel
// (FR-090): a Delivery is a browser frame and nothing else.
type Delivery struct {
	Recipient string
	Frame     string
	// Change is set for FrameChanged.
	Change string
	// Item is set for FrameCreated and FrameChanged.
	Item *Notification
	// Popup is the server's pop-up verdict, set only on FrameCreated (§10.1).
	Popup bool
	// RemovedIDs and Revision are set for FrameDeleted (one id) and
	// FrameCleared (all ids of one operation).
	RemovedIDs []string
	Revision   int64
}

// Notify is the one producer path (§8.2). It rejects a kind outside the
// produced catalogue, resolves the recipients (§8.1), reads each recipient's
// preferences, masks title and body (§15.1), and under the recipient's locks
// coalesces or creates the entry. It returns the frames to deliver for every
// change that was saved. Every failure is handled here as §8.2 prescribes — an
// unknown kind or target, an unreadable owner and a failed write log one
// ERROR, no accounts logs one WARN — and nothing is stored or pushed for it.
func (s *Store) Notify(ev Event) []Delivery {
	info, ok := LookupKind(ev.Kind)
	if !ok {
		logger.ErrorCF("notifications", "notification kind is not in the catalogue; nothing stored or pushed",
			map[string]any{"kind": ev.Kind})
		return nil
	}
	if err := validateTarget(ev.Target); err != nil {
		logger.ErrorCF("notifications", "notification target is incomplete; nothing stored or pushed",
			map[string]any{"kind": ev.Kind, "screen": ev.Target.Screen, "error": err.Error()})
		return nil
	}
	id := generateID() // minted before any branch (FR-005)
	recipients := resolveRecipients(ev, id)
	if len(recipients) == 0 {
		return nil
	}
	title, body := maskEventText(info, ev.Title, ev.Body, id)

	now := time.Now()
	var out []Delivery
	for _, recipient := range recipients {
		notify, popup := s.effectiveSwitches(recipient, info, ev.WorkspaceID)
		if !notify {
			logger.DebugCF("notifications", "notification switched off by the recipient's preferences",
				map[string]any{"kind": ev.Kind, "recipient": recipient, "id": id})
			continue
		}
		target := ev.Target
		res, err := s.upsert(Notification{
			Recipient: recipient, ID: id, Type: info.Kind, Category: info.Category,
			Title: title, Body: body, Severity: eventSeverity(info, ev),
			WorkspaceID: ev.WorkspaceID, Target: &target, CoalesceKey: ev.CoalesceKey,
			SessionID: target.SessionID, AgentID: ev.AgentID,
		}, now)
		if err != nil {
			logger.ErrorCF("notifications", "notification could not be saved; no entry made and nothing pushed",
				map[string]any{"kind": ev.Kind, "recipient": recipient, "id": id, "error": err.Error()})
			continue
		}
		out = append(out, removalDelivery(recipient, res.swept)...)
		item := res.item
		if res.created {
			out = append(out, Delivery{Recipient: recipient, Frame: FrameCreated, Item: &item, Popup: popup})
		} else {
			out = append(out, Delivery{Recipient: recipient, Frame: FrameChanged, Change: ChangeUpdated, Item: &item})
		}
		out = append(out, removalDelivery(recipient, res.evicted)...)
	}
	return out
}

// resolveRecipients applies §8.1 R1–R3 and the no-account rule.
func resolveRecipients(ev Event, id string) []string {
	accounts := uniqueNonEmpty(ev.Audience.Accounts)
	switch ev.Audience.Scope {
	case AudienceSession:
		if !ev.Audience.OwnerReadable {
			logger.ErrorCF("notifications", "session owner could not be read; notification has no recipient",
				map[string]any{"kind": ev.Kind, "id": id, "session_id": ev.Target.SessionID})
			return nil
		}
		if ev.Audience.Owner != "" {
			return []string{ev.Audience.Owner}
		}
	case AudienceEveryone:
	case AudienceUser:
		if ev.Audience.Owner == "" {
			logger.ErrorCF("notifications", "notification names no user; nothing stored or pushed",
				map[string]any{"kind": ev.Kind, "id": id})
			return nil
		}
		return []string{ev.Audience.Owner}
	default:
		logger.ErrorCF("notifications", "notification has no recipient rule; nothing stored or pushed",
			map[string]any{"kind": ev.Kind, "id": id})
		return nil
	}
	if len(accounts) == 0 {
		logger.WarnCF("notifications", "no accounts are configured; notification not stored and no pop-up shown",
			map[string]any{"kind": ev.Kind, "id": id})
		return nil
	}
	return accounts
}

// eventSeverity is the catalogue severity, or the producer's own for a kind
// that takes one; an invalid producer value falls back to the catalogue
// severity with an ERROR so the entry still matches the wire enum.
func eventSeverity(info KindInfo, ev Event) string {
	if !info.CallerSeverity || ev.Severity == "" {
		return info.Severity
	}
	if !validSeverity(ev.Severity) {
		logger.ErrorCF("notifications", "producer severity is not a contract value; catalogue severity used",
			map[string]any{"kind": ev.Kind, "severity": ev.Severity})
		return info.Severity
	}
	return ev.Severity
}

func uniqueNonEmpty(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// maskEventText masks title and body (§15.1). A text whose masking fails is
// dropped and one ERROR is logged without it: the title falls back to the
// kind's centre label, the body is left out.
func maskEventText(info KindInfo, title, body, id string) (string, string) {
	maskedTitle, failure := logger.MaskSecretTextOrFailure(title)
	if failure != nil || maskedTitle == "" {
		if failure != nil {
			logger.ErrorCF("notifications", "notification title could not be masked; the catalogue label is shown instead",
				map[string]any{"kind": info.Kind, "id": id, "panic_type": failure.PanicType, "stack": failure.Stack})
		}
		maskedTitle = info.Label
	}
	maskedBody, failure := logger.MaskSecretTextOrFailure(body)
	if failure != nil {
		logger.ErrorCF("notifications", "notification body could not be masked and was dropped",
			map[string]any{"kind": info.Kind, "id": id, "panic_type": failure.PanicType, "stack": failure.Stack})
		maskedBody = ""
	}
	return maskedTitle, maskedBody
}

// errIncompleteTarget reports a target missing an id its screen requires.
var errIncompleteTarget = errors.New("target is missing an id its screen requires")

// validateTarget enforces §7.6: every entry has a usable screen with the ids
// that screen requires.
func validateTarget(t Target) error {
	switch t.Screen {
	case ScreenChat:
		if t.SessionID == "" {
			return errIncompleteTarget
		}
	case ScreenTask:
		if t.WorkspaceID == "" || t.TaskID == "" {
			return errIncompleteTarget
		}
	case ScreenPlan:
		if t.WorkspaceID == "" || t.PlanID == "" {
			return errIncompleteTarget
		}
	case ScreenAgent:
		if t.AgentID == "" {
			return errIncompleteTarget
		}
	case ScreenKnowledgeBase:
		if t.WorkspaceID == "" || t.RootPath == "" || t.CollectionID == "" {
			return errIncompleteTarget
		}
	default:
		return errors.New("target screen is not one landing 1 produces")
	}
	return nil
}

// removalDelivery turns one removal into its frame: notification_deleted for
// one id, notification_cleared for several (§7.2).
func removalDelivery(recipient string, r removal) []Delivery {
	switch len(r.ids) {
	case 0:
		return nil
	case 1:
		return []Delivery{{Recipient: recipient, Frame: FrameDeleted, RemovedIDs: r.ids, Revision: r.revision}}
	default:
		return []Delivery{{Recipient: recipient, Frame: FrameCleared, RemovedIDs: r.ids, Revision: r.revision}}
	}
}

// Resolve resolves every unresolved entry of kind carrying key, for every
// recipient that holds one (§6 resolve triggers; D19 "handled anywhere =
// resolved everywhere"). It works whatever the recipients' Notify switches
// are now (FR-066). Failures are logged per recipient; the frames returned are
// those of the saved changes.
func (s *Store) Resolve(kind, key string) []Delivery {
	if key == "" {
		return nil
	}
	users, err := s.recipients()
	if err != nil {
		logger.ErrorCF("notifications", "notification files could not be listed; resolve skipped",
			map[string]any{"kind": kind, "key": key, "error": err.Error()})
		return nil
	}
	nowMs := time.Now().UnixMilli()
	var out []Delivery
	for _, user := range users {
		items, swept, rerr := s.resolveIn(user, kind, key, nowMs)
		if rerr != nil {
			logger.ErrorCF("notifications", "notification could not be resolved; it stays open",
				map[string]any{"kind": kind, "key": key, "recipient": user, "error": rerr.Error()})
			continue
		}
		out = append(out, removalDelivery(user, swept)...)
		for i := range items {
			item := items[i]
			out = append(out, Delivery{Recipient: user, Frame: FrameChanged, Change: ChangeResolved, Item: &item})
		}
	}
	return out
}

// Read marks one of the user's entries read. ErrNotFound for an unknown id;
// an entry already read is no change and no frame. An entry the age sweep
// just removed answers like deleting it: the sweep is saved and only its
// removal frame is sent. A failed write returns ErrStoreUnwritable and
// nothing changed.
func (s *Store) Read(username, id string) ([]Delivery, error) {
	item, swept, err := s.markRead(username, id, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	// The sweep's removal goes out first; a target it removed has no read
	// change of its own (markRead), and an already-read one changes nothing.
	out := removalDelivery(username, swept)
	if item == nil {
		return out, nil
	}
	return append(out, Delivery{Recipient: username, Frame: FrameChanged, Change: ChangeRead, Item: item}), nil
}

// ReadAll marks every unread entry of the user read as one store change, one
// notification_changed frame per entry.
func (s *Store) ReadAll(username string) ([]Delivery, error) {
	items, swept, err := s.markAllRead(username, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	out := removalDelivery(username, swept)
	for i := range items {
		item := items[i]
		out = append(out, Delivery{Recipient: username, Frame: FrameChanged, Change: ChangeRead, Item: &item})
	}
	return out, nil
}

// Delete removes one of the user's entries (§8.5, D80: waiting entries too;
// the underlying request is untouched). ErrNotFound for an unknown id.
func (s *Store) Delete(username, id string) ([]Delivery, error) {
	r, swept, err := s.deleteOne(username, id, time.Now())
	if err != nil {
		return nil, err
	}
	return append(removalDelivery(username, swept), removalDeliveryAs(username, r, FrameDeleted)...), nil
}

// Clear removes every entry of the user as one store change, sent as one
// notification_cleared frame (§7.2). Clearing an empty list is no change.
// Every mutation here sweeps aged entries first (§8.5); their removal frame
// precedes the change's frames.
func (s *Store) Clear(username string) ([]Delivery, error) {
	r, swept, err := s.clearAll(username, time.Now())
	if err != nil {
		return nil, err
	}
	return append(removalDelivery(username, swept), removalDeliveryAs(username, r, FrameCleared)...), nil
}

func removalDeliveryAs(recipient string, r removal, frame string) []Delivery {
	if len(r.ids) == 0 {
		return nil
	}
	return []Delivery{{Recipient: recipient, Frame: frame, RemovedIDs: r.ids, Revision: r.revision}}
}

// Sweep applies the age rule to every recipient's file, each as one store
// change with one removal frame, and deletes quarantined files older than 30
// days (§8.5). Run at start-up and every 6 h; writes sweep their own file.
func (s *Store) Sweep(now time.Time) []Delivery {
	users, err := s.recipients()
	if err != nil {
		logger.ErrorCF("notifications", "notification files could not be listed; retention sweep skipped",
			map[string]any{"error": err.Error()})
		return nil
	}
	var out []Delivery
	for _, user := range users {
		r, serr := s.sweepUser(user, now)
		if serr != nil {
			logger.ErrorCF("notifications", "retention sweep could not save a recipient's file; old entries stay until the next sweep",
				map[string]any{"recipient": user, "error": serr.Error()})
			continue
		}
		out = append(out, removalDelivery(user, r)...)
	}
	s.removeOldQuarantines(now)
	return out
}
