package gateway

// Notification centre REST surface and delivery glue (notifications spec §7.3,
// §8, §9). The router itself lives in pkg/notifications; this file maps its
// results onto HTTP and onto the live WebSocket push.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// notificationEmitter is the live-push half: *agent.AgentLoop satisfies it.
type notificationEmitter interface {
	EmitNotification(p agent.NotificationPayload)
}

// deliverNotifications pushes every router frame to its recipient's
// connections (§8.2 step 7). A nil emitter (a test harness, or a gateway still
// booting) drops the frames: the entries are saved and the next list read
// shows them.
func deliverNotifications(emitter notificationEmitter, deliveries []notifications.Delivery) {
	if emitter == nil {
		return
	}
	for _, d := range deliveries {
		emitter.EmitNotification(notificationPayload(d))
	}
}

// notificationPayload carries one router frame on the event bus.
func notificationPayload(d notifications.Delivery) agent.NotificationPayload {
	p := agent.NotificationPayload{
		Recipient:  d.Recipient,
		Frame:      d.Frame,
		Change:     d.Change,
		Popup:      d.Popup,
		RemovedIDs: d.RemovedIDs,
		Revision:   d.Revision,
	}
	if d.Item != nil {
		wire := d.Item.Wire()
		p.Notification = &wire
		// The flat fields mirror the stored entry for in-process consumers of
		// the event bus; the forwarder sends the generated entry above.
		p.ID = d.Item.ID
		p.NotificationType = d.Item.Type
		p.Title = d.Item.Title
		p.Body = d.Item.Body
		p.Severity = d.Item.Severity
		p.Read = d.Item.Read
		p.CreatedAtMs = d.Item.CreatedAtMs
		p.SessionID = d.Item.SessionID
		p.AgentID = d.Item.AgentID
	}
	return p
}

// configuredAccounts is the account list of §8.1 R1-empty, R2 and R3: every
// configured user, in config order, without duplicates.
func configuredAccounts(getCfg func() *config.Config) []string {
	if getCfg == nil {
		return nil
	}
	cfg := getCfg()
	if cfg == nil {
		return nil
	}
	out := make([]string, 0, len(cfg.Gateway.Users))
	seen := make(map[string]bool, len(cfg.Gateway.Users))
	for _, u := range cfg.Gateway.Users {
		if u.Username == "" || seen[u.Username] {
			continue
		}
		seen[u.Username] = true
		out = append(out, u.Username)
	}
	return out
}

// sessionAudienceMaxHops bounds the parent walk to the root session.
const sessionAudienceMaxHops = 16

// sessionAudience builds the §8.1 R1 input for a session-scoped event: the
// root session's owner, read by walking ParentSessionID. resolve returns the
// store holding a session id. A session, store or parent that cannot be read
// leaves the owner unreadable, so the router notifies nobody and logs one
// ERROR — an unreadable owner is never widened to every account (D24).
func sessionAudience(resolve func(string) *session.UnifiedStore, sessionID string, accounts []string) notifications.Audience {
	aud := notifications.Audience{Scope: notifications.AudienceSession, Accounts: accounts}
	if resolve == nil {
		return aud
	}
	id := sessionID
	for hop := 0; hop < sessionAudienceMaxHops && id != ""; hop++ {
		store := resolve(id)
		if store == nil {
			return aud
		}
		meta, err := store.GetMeta(id)
		if err != nil || meta == nil {
			return aud
		}
		if meta.ParentSessionID == "" {
			aud.Owner, aud.OwnerReadable = meta.Owner, true
			return aud
		}
		id = meta.ParentSessionID
	}
	return aud
}

// singleStore resolves every session id to one store (nil: none).
func singleStore(store *session.UnifiedStore) func(string) *session.UnifiedStore {
	if store == nil {
		return nil
	}
	return func(string) *session.UnifiedStore { return store }
}

// notificationRetentionInterval is the periodic age sweep (§8.5: every 6 h).
const notificationRetentionInterval = 6 * time.Hour

// startNotificationRetention runs the §8.5 age sweep once now (start-up) and
// then every 6 h until stop closes. Removals are pushed like any other change.
func startNotificationRetention(store *notifications.Store, emitter notificationEmitter, stop <-chan struct{}) {
	if store == nil {
		return
	}
	deliverNotifications(emitter, store.Sweep(time.Now()))
	go func() {
		ticker := time.NewTicker(notificationRetentionInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				deliverNotifications(emitter, store.Sweep(now))
			}
		}
	}()
}

// notificationEmitterOrNil returns the agent loop as the push target, or nil.
func (a *restAPI) notificationEmitterOrNil() notificationEmitter {
	if a.agentLoop == nil {
		return nil
	}
	return a.agentLoop
}

// HandleNotifications serves /api/v1/notifications (GET list, DELETE clear
// all), /api/v1/notifications/read-all (POST), /api/v1/notifications/{id}
// (DELETE) and /api/v1/notifications/{id}/read (POST) — §7.3.
func (a *restAPI) HandleNotifications(w http.ResponseWriter, r *http.Request) {
	if a.notifStore == nil {
		jsonErr(w, http.StatusServiceUnavailable, "notifications unavailable")
		return
	}
	user, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || user == nil {
		jsonErr(w, http.StatusUnauthorized, "invalid token")
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/notifications"), "/")
	parts := strings.Split(rest, "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		a.handleListNotifications(w, user)
	case rest == "" && r.Method == http.MethodDelete:
		a.notificationMutation(w, "clear notifications", func() ([]notifications.Delivery, error) {
			return a.notifStore.Clear(user.Username)
		})
	case rest == "read-all" && r.Method == http.MethodPost:
		a.notificationMutation(w, "mark all notifications read", func() ([]notifications.Delivery, error) {
			return a.notifStore.ReadAll(user.Username)
		})
	case len(parts) == 1 && rest != "" && rest != "read-all" && r.Method == http.MethodDelete:
		a.notificationMutation(w, "delete notification", func() ([]notifications.Delivery, error) {
			return a.notifStore.Delete(user.Username, parts[0])
		})
	case len(parts) == 2 && parts[1] == "read" && r.Method == http.MethodPost:
		a.notificationMutation(w, "mark notification read", func() ([]notifications.Delivery, error) {
			return a.notifStore.Read(user.Username, parts[0])
		})
	case rest == "" || rest == "read-all" || len(parts) == 1 || (len(parts) == 2 && parts[1] == "read"):
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	default:
		jsonErr(w, http.StatusNotFound, "endpoint not found")
	}
}

// notificationMutation runs one centre mutation, pushes its frames and maps
// its errors onto §7.3: 204, 404 for an unknown id, 500
// notification_store_unwritable when nothing could be written.
func (a *restAPI) notificationMutation(w http.ResponseWriter, what string, run func() ([]notifications.Delivery, error)) {
	deliveries, err := run()
	switch {
	case err == nil:
		deliverNotifications(a.notificationEmitterOrNil(), deliveries)
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, notifications.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "notification not found")
	case errors.Is(err, notifications.ErrStoreUnwritable):
		slog.Error("rest: notification change could not be saved", "action", what, "error", err)
		jsonErrCode(w, http.StatusInternalServerError, "The notification change could not be saved.", "notification_store_unwritable")
	default:
		slog.Error("rest: notification change failed", "action", what, "error", err)
		jsonErr(w, http.StatusInternalServerError, "notification change failed")
	}
}

func (a *restAPI) handleListNotifications(w http.ResponseWriter, user *config.UserConfig) {
	list, revision, err := a.notifStore.List(user.Username)
	if err != nil {
		logsafeError("rest: notifications could not be listed", "error", err)
		jsonErr(w, http.StatusInternalServerError, "failed to list notifications")
		return
	}
	unread := 0
	items := make([]gen.Notification, 0, len(list))
	for _, n := range list {
		if !n.Read {
			unread++
		}
		items = append(items, n.Wire())
	}
	jsonOK(w, gen.NotificationList{Items: items, UnreadCount: unread, Revision: revision})
}

// HandleNotificationPreferences serves GET and PATCH
// /api/v1/notification-preferences (§7.3, §9). A user reads and writes only
// their own record.
func (a *restAPI) HandleNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	if a.notifStore == nil {
		jsonErr(w, http.StatusServiceUnavailable, "notifications unavailable")
		return
	}
	user, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || user == nil {
		jsonErr(w, http.StatusUnauthorized, "invalid token")
		return
	}
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, preferencesWire(a.notifStore.Preferences(user.Username)))
	case http.MethodPatch:
		a.patchNotificationPreferences(w, r, user.Username)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *restAPI) patchNotificationPreferences(w http.ResponseWriter, r *http.Request, username string) {
	// Always schema-validated, whatever gateway.validate_inbound says: the
	// required base_revision is the update's lost-update guard (§9.2), and a
	// plain decode would read a missing one as 0 — a fresh file's revision —
	// and apply the update. Unknown members are refused the same way.
	var body gen.NotificationPreferencesUpdate
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	// ADR-013 Mechanism §8, condition 1: base_revision's absence reads as 0.
	if !decodeAndValidate(w, r, "NotificationPreferencesUpdate", &body, true) {
		return
	}
	upd := preferencesUpdateFromWire(body)
	exists, ok := a.workspaceExistence(w, upd)
	if !ok {
		return
	}
	prefs, err := a.notifStore.UpdatePreferences(username, upd, exists)
	var perr *notifications.PreferencesError
	switch {
	case err == nil:
		jsonOK(w, preferencesWire(prefs))
	case errors.As(err, &perr):
		if perr.Code == "" {
			jsonErr(w, http.StatusBadRequest, perr.Message)
			return
		}
		jsonErrCode(w, http.StatusBadRequest, perr.Message, perr.Code)
	case errors.Is(err, notifications.ErrPreferencesChanged):
		a.writePreferencesConflict(w, "These settings changed in another tab.",
			gen.NotificationPreferencesConflictCodePreferencesChanged, &prefs)
	case errors.Is(err, notifications.ErrPreferencesUnreadable):
		a.writePreferencesConflict(w, "Your saved notification settings could not be read.",
			gen.NotificationPreferencesConflictCodePreferencesUnreadable, nil)
	default:
		logsafeError("rest: notification preferences could not be saved", "error", err)
		jsonErr(w, http.StatusInternalServerError, "notification preferences could not be saved")
	}
}

func (a *restAPI) writePreferencesConflict(w http.ResponseWriter, msg string, code gen.NotificationPreferencesConflictCode, current *notifications.Preferences) {
	body, err := preferencesConflict(msg, code, current)
	if err != nil {
		slog.Error("rest: notification preferences conflict body could not be built", "error", err)
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusConflict, body)
}

// workspaceExistence checks every workspace an update names before the store
// sees it: a workspace that cannot be read for another reason is a 500, never
// a false unknown_workspace. Stored overrides of workspaces not in the update
// are checked on demand; one that cannot be read is kept.
func (a *restAPI) workspaceExistence(w http.ResponseWriter, upd notifications.PreferencesUpdate) (func(string) bool, bool) {
	known := make(map[string]bool, len(upd.Workspaces))
	for id := range upd.Workspaces {
		_, err := readWorkspaceFile(a.homePath, id)
		switch {
		case err == nil:
			known[id] = true
		case errors.Is(err, errWorkspaceNotFound):
			known[id] = false
		default:
			slog.Error("rest: workspace could not be read for a notification preferences update", "workspace_id", id, "error", err)
			jsonErr(w, http.StatusInternalServerError, "internal server error")
			return nil, false
		}
	}
	return func(id string) bool {
		if v, ok := known[id]; ok {
			return v
		}
		_, err := readWorkspaceFile(a.homePath, id)
		if err != nil && !errors.Is(err, errWorkspaceNotFound) {
			slog.Warn("rest: workspace could not be read; its notification overrides are kept", "workspace_id", id, "error", err)
			return true
		}
		return err == nil
	}, true
}

// preferencesUpdateFromWire converts the generated PATCH body.
func preferencesUpdateFromWire(body gen.NotificationPreferencesUpdate) notifications.PreferencesUpdate {
	upd := notifications.PreferencesUpdate{BaseRevision: body.BaseRevision}
	if body.ReplaceUnreadable != nil {
		upd.ReplaceUnreadable = *body.ReplaceUnreadable
	}
	if body.Global != nil {
		upd.Global = make(map[string]notifications.SwitchPatch, len(*body.Global))
		for kind, sw := range *body.Global {
			upd.Global[kind] = notifications.SwitchPatch{Notify: sw.Notify, Popup: sw.Popup}
		}
	}
	if body.Workspaces != nil {
		upd.Workspaces = make(map[string]map[string]notifications.OverridePatch, len(*body.Workspaces))
		for ws, kinds := range *body.Workspaces {
			m := make(map[string]notifications.OverridePatch, len(kinds))
			for kind, o := range kinds {
				var p notifications.OverridePatch
				if o.Notify != nil {
					v := string(*o.Notify)
					p.Notify = &v
				}
				if o.Popup != nil {
					v := string(*o.Popup)
					p.Popup = &v
				}
				m[kind] = p
			}
			upd.Workspaces[ws] = m
		}
	}
	return upd
}

// preferencesWire builds the generated GET/PATCH response (§7.3). The
// generated type nests anonymous structs; the generic helpers below allocate
// them by inference, so no hand-written copy of the wire shape exists.
func preferencesWire(p notifications.Preferences) gen.NotificationPreferences {
	var out gen.NotificationPreferences
	out.Revision = p.Revision
	out.LoadState = gen.NotificationPreferencesLoadState(p.LoadState)
	for _, info := range notifications.Catalogue() {
		cat, e := appendZero(out.Catalogue)
		out.Catalogue = cat
		e.Kind = gen.NotificationPreferencesCatalogueKind(info.Kind)
		e.Category = gen.NotificationPreferencesCatalogueCategory(info.Category)
		e.DefaultNotify, e.DefaultPopup = info.DefaultNotify, info.DefaultPopup
		e.NotifyLocked, e.PopupLocked = info.Locked, info.Locked
		e.WorkspaceOverridable = info.WorkspaceOverridable()
	}
	out.Global = makeMapOf(out.Global, len(p.Global))
	for kind, sw := range p.Global {
		v := zeroValueOf(out.Global)
		v.Notify, v.Popup = sw.Notify, sw.Popup
		out.Global[kind] = v
	}
	out.Workspaces = makeMapOf(out.Workspaces, len(p.Workspaces))
	for ws, kinds := range p.Workspaces {
		inner := makeInnerMapOf(out.Workspaces, len(kinds))
		for kind, o := range kinds {
			v := zeroValueOf(inner)
			v.Notify = gen.NotificationPreferencesWorkspacesNotify(o.Notify)
			v.Popup = gen.NotificationPreferencesWorkspacesPopup(o.Popup)
			inner[kind] = v
		}
		out.Workspaces[ws] = inner
	}
	return out
}

// appendZero appends a zero element to s and returns the slice and a pointer
// to the new element.
func appendZero[S ~[]E, E any](s S) (S, *E) {
	var e E
	s = append(s, e)
	return s, &s[len(s)-1]
}

// makeMapOf returns a new map of m's type.
func makeMapOf[M ~map[K]V, K comparable, V any](_ M, n int) M {
	return make(M, n)
}

// makeInnerMapOf returns a new map of the value type of m.
func makeInnerMapOf[M ~map[K]IM, K comparable, IM ~map[K2]V, K2 comparable, V any](_ M, n int) IM {
	return make(IM, n)
}

// zeroValueOf returns the zero value of m's value type.
func zeroValueOf[M ~map[K]V, K comparable, V any](_ M) V {
	var v V
	return v
}

// preferencesConflict builds the one 409 body (§7.3): current is present for
// preferences_changed and absent for preferences_unreadable. The conflict's
// current shape is structurally the preferences shape, so it is filled by
// encoding the generated preferences value into it.
func preferencesConflict(msg string, code gen.NotificationPreferencesConflictCode, current *notifications.Preferences) (gen.NotificationPreferencesConflict, error) {
	out := gen.NotificationPreferencesConflict{Error: msg, Code: code}
	if current == nil {
		return out, nil
	}
	raw, err := json.Marshal(preferencesWire(*current))
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out.Current); err != nil {
		return out, err
	}
	return out, nil
}
