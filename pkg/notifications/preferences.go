package notifications

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Preference load states (§9.1).
const (
	LoadStateDefaults   = "defaults"
	LoadStateOK         = "ok"
	LoadStateUnreadable = "unreadable"
)

// Workspace override values (§9.1): inherit removes the override.
const (
	OverrideInherit = "inherit"
	OverrideOn      = "on"
	OverrideOff     = "off"
)

// Preference error codes (§9.2, §7.3).
const (
	CodeUnknownKind          = "unknown_notification_kind"
	CodeSwitchLocked         = "notification_switch_locked"
	CodeSystemWideGlobalOnly = "system_wide_kind_global_only"
	CodeUnknownWorkspace     = "unknown_workspace"
)

// Conflicts of a preferences update (§9.2): nothing was written.
var (
	// ErrPreferencesChanged: base_revision is stale. The returned preferences
	// are the current ones.
	ErrPreferencesChanged = errors.New("notification preferences changed since they were read")
	// ErrPreferencesUnreadable: the stored file could not be read and the
	// update did not confirm replacing it.
	ErrPreferencesUnreadable = errors.New("saved notification preferences could not be read")
)

// PreferencesError is a 400 rejection of a whole update (§9.2). Code is one of
// the Code* constants, or empty for a malformed value.
type PreferencesError struct {
	Code    string
	Message string
}

func (e *PreferencesError) Error() string { return e.Message }

// Switches are a kind's two global switches.
type Switches struct {
	Notify bool
	Popup  bool
}

// Override is a kind's per-workspace override; each field is inherit, on or off.
type Override struct {
	Notify string
	Popup  string
}

// Preferences is one user's preferences as the API presents them (§7.3):
// Global holds every produced kind; Workspaces holds only workspaces with at
// least one non-inherit field, and only workspace-overridable kinds.
type Preferences struct {
	Revision   int64
	LoadState  string
	Global     map[string]Switches
	Workspaces map[string]map[string]Override
}

// SwitchPatch is a partial global update of one kind.
type SwitchPatch struct {
	Notify *bool
	Popup  *bool
}

// OverridePatch is a partial workspace update of one kind.
type OverridePatch struct {
	Notify *string
	Popup  *string
}

// PreferencesUpdate is one PATCH (§9.2).
type PreferencesUpdate struct {
	BaseRevision      int64
	ReplaceUnreadable bool
	Global            map[string]SwitchPatch
	Workspaces        map[string]map[string]OverridePatch
}

// prefsDoc is the preferences file (§9.1). An absent field means inherit.
type prefsDoc struct { // not-wire-format: on-disk u_<hex>.prefs.json (§9.1), never sent to a client
	Username   string                               `json:"username"`
	Revision   int64                                `json:"revision"`
	Global     map[string]storedSwitches            `json:"global,omitempty"`
	Workspaces map[string]map[string]storedOverride `json:"workspaces,omitempty"`
}

type storedSwitches struct { // not-wire-format: part of the on-disk preferences file above
	Notify *bool `json:"notify,omitempty"`
	Popup  *bool `json:"popup,omitempty"`
}

type storedOverride struct { // not-wire-format: part of the on-disk preferences file above
	Notify string `json:"notify,omitempty"`
	Popup  string `json:"popup,omitempty"`
}

// readPrefs reads a user's preferences file. state is defaults (no file), ok,
// or unreadable (the file exists but could not be read, parsed, or names a
// different user — §9.1, §15.2); an unreadable file logs one ERROR per read
// and is left in place (it is never overwritten without confirmation).
func (s *Store) readPrefs(username string) (prefsDoc, string) {
	path := s.prefsFile(username)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return prefsDoc{Username: username}, LoadStateDefaults
		}
		logger.ErrorCF("notifications", "notification preferences could not be read; defaults apply",
			map[string]any{"recipient": username, "error": err.Error()})
		return prefsDoc{Username: username}, LoadStateUnreadable
	}
	var doc prefsDoc
	if uerr := json.Unmarshal(data, &doc); uerr != nil || doc.Username != username {
		reason := "the file names a different user"
		if uerr != nil {
			reason = uerr.Error()
		}
		logger.ErrorCF("notifications", "notification preferences could not be read; defaults apply",
			map[string]any{"recipient": username, "reason": reason})
		return prefsDoc{Username: username}, LoadStateUnreadable
	}
	return doc, LoadStateOK
}

// Preferences returns the user's preferences (§9.1).
func (s *Store) Preferences(username string) Preferences {
	s.mu.Lock()
	doc, state := s.readPrefs(username)
	s.mu.Unlock()
	return presentPrefs(doc, state)
}

func presentPrefs(doc prefsDoc, state string) Preferences {
	p := Preferences{
		Revision:   doc.Revision,
		LoadState:  state,
		Global:     make(map[string]Switches, len(landingOneCatalogue)),
		Workspaces: map[string]map[string]Override{},
	}
	for _, info := range landingOneCatalogue {
		p.Global[info.Kind] = globalSwitches(doc, info)
	}
	for ws, kinds := range doc.Workspaces {
		for kind, o := range kinds {
			info, ok := lookupConfigurable(kind)
			if !ok || !info.WorkspaceOverridable() || (o.Notify == "" && o.Popup == "") {
				continue
			}
			if p.Workspaces[ws] == nil {
				p.Workspaces[ws] = map[string]Override{}
			}
			p.Workspaces[ws][kind] = Override{Notify: orInherit(o.Notify), Popup: orInherit(o.Popup)}
		}
	}
	return p
}

func orInherit(v string) string {
	if v == "" {
		return OverrideInherit
	}
	return v
}

// globalSwitches is a kind's global value: the stored one, else the default.
func globalSwitches(doc prefsDoc, info KindInfo) Switches {
	sw := Switches{Notify: info.DefaultNotify, Popup: info.DefaultPopup}
	if info.Locked {
		return Switches{Notify: true, Popup: true}
	}
	if g, ok := doc.Global[info.Kind]; ok {
		if g.Notify != nil {
			sw.Notify = *g.Notify
		}
		if g.Popup != nil {
			sw.Popup = *g.Popup
		}
	}
	return sw
}

// effectiveSwitches resolves Notify and pop-up for one event, each field on its
// own: workspace override → global → catalogue default (§9.1). A pop-up is
// effective only when Notify resolves on (§9.1, §10.1).
func (s *Store) effectiveSwitches(username string, info KindInfo, workspaceID string) (notify, popup bool) {
	if info.Locked {
		return true, true
	}
	if _, configurable := lookupConfigurable(info.Kind); !configurable {
		// No switch exists for this kind (the Stop notice): its fixed
		// behaviour applies whatever the preferences file holds.
		return info.DefaultNotify, info.DefaultPopup && info.DefaultNotify
	}
	s.mu.Lock()
	doc, _ := s.readPrefs(username)
	s.mu.Unlock()
	sw := globalSwitches(doc, info)
	notify, popup = sw.Notify, sw.Popup
	if workspaceID != "" && info.WorkspaceOverridable() {
		if o, ok := doc.Workspaces[workspaceID][info.Kind]; ok {
			notify = applyOverride(notify, o.Notify)
			popup = applyOverride(popup, o.Popup)
		}
	}
	return notify, popup && notify
}

func applyOverride(v bool, o string) bool {
	switch o {
	case OverrideOn:
		return true
	case OverrideOff:
		return false
	default:
		return v
	}
}

// validateUpdate applies every 400 rule of §9.2 before anything is read or
// written; any failure rejects the whole update.
func validateUpdate(upd PreferencesUpdate, workspaceExists func(string) bool) error {
	for _, kind := range sortedKeys(upd.Global) {
		info, ok := lookupConfigurable(kind)
		if !ok {
			return &PreferencesError{Code: CodeUnknownKind, Message: fmt.Sprintf("unknown notification kind %q", kind)}
		}
		sw := upd.Global[kind]
		if info.Locked && ((sw.Notify != nil && !*sw.Notify) || (sw.Popup != nil && !*sw.Popup)) {
			return &PreferencesError{Code: CodeSwitchLocked, Message: fmt.Sprintf("the switches of %q are always on", kind)}
		}
	}
	for _, ws := range sortedKeys(upd.Workspaces) {
		kinds := upd.Workspaces[ws]
		for _, kind := range sortedKeys(kinds) {
			info, ok := lookupConfigurable(kind)
			if !ok {
				return &PreferencesError{Code: CodeUnknownKind, Message: fmt.Sprintf("unknown notification kind %q", kind)}
			}
			if !info.WorkspaceOverridable() {
				return &PreferencesError{Code: CodeSystemWideGlobalOnly, Message: fmt.Sprintf("%q can only be set globally", kind)}
			}
			o := kinds[kind]
			for _, v := range []*string{o.Notify, o.Popup} {
				if v == nil {
					continue
				}
				switch *v {
				case OverrideInherit, OverrideOn:
				case OverrideOff:
					if info.Locked {
						return &PreferencesError{Code: CodeSwitchLocked, Message: fmt.Sprintf("the switches of %q are always on", kind)}
					}
				default:
					return &PreferencesError{Message: fmt.Sprintf("override value %q is not inherit, on or off", *v)}
				}
			}
		}
		if workspaceExists == nil || !workspaceExists(ws) {
			return &PreferencesError{Code: CodeUnknownWorkspace, Message: fmt.Sprintf("unknown workspace %q", ws)}
		}
	}
	return nil
}

// UpdatePreferences applies a field-level partial update (§9.2) under the
// preferences file's locks. It returns *PreferencesError (400),
// ErrPreferencesChanged with the current preferences, ErrPreferencesUnreadable,
// or ErrStoreUnwritable (nothing was written in each case).
func (s *Store) UpdatePreferences(username string, upd PreferencesUpdate, workspaceExists func(string) bool) (Preferences, error) {
	if username == "" {
		return Preferences{}, errors.New("notifications: empty user")
	}
	if err := validateUpdate(upd, workspaceExists); err != nil {
		return Preferences{}, err
	}
	path := s.prefsFile(username)
	var out Preferences
	err := s.withFileLock(path, func() error {
		doc, state := s.readPrefs(username)
		switch {
		case state == LoadStateUnreadable && !upd.ReplaceUnreadable:
			return ErrPreferencesUnreadable
		case state == LoadStateUnreadable:
			// The replaced file's revision is lost: restart above anything
			// it could have held, so a tab still holding an old revision
			// gets preferences_changed instead of saving over this replace.
			doc = prefsDoc{Username: username, Revision: recoveryRevision(0)}
		case upd.BaseRevision != doc.Revision:
			out = presentPrefs(doc, state)
			return ErrPreferencesChanged
		}
		applyUpdate(&doc, upd, workspaceExists)
		doc.Revision++
		data, merr := json.MarshalIndent(doc, "", "  ")
		if merr != nil {
			return fmt.Errorf("%w: encode: %w", ErrStoreUnwritable, merr)
		}
		if werr := fileutil.WriteFileAtomic(path, data, 0o600); werr != nil {
			return fmt.Errorf("%w: %w", ErrStoreUnwritable, werr)
		}
		out = presentPrefs(doc, LoadStateOK)
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrPreferencesChanged) {
			return out, err
		}
		return Preferences{}, err
	}
	return out, nil
}

// applyUpdate writes a validated update into doc: set fields replace, inherit
// removes a workspace field, a workspace left with no field is dropped, and
// overrides for workspaces that no longer exist are dropped (§9.1).
func applyUpdate(doc *prefsDoc, upd PreferencesUpdate, workspaceExists func(string) bool) {
	if doc.Global == nil {
		doc.Global = map[string]storedSwitches{}
	}
	for kind, sw := range upd.Global {
		g := doc.Global[kind]
		if sw.Notify != nil {
			v := *sw.Notify
			g.Notify = &v
		}
		if sw.Popup != nil {
			v := *sw.Popup
			g.Popup = &v
		}
		doc.Global[kind] = g
	}
	if doc.Workspaces == nil {
		doc.Workspaces = map[string]map[string]storedOverride{}
	}
	for ws, kinds := range upd.Workspaces {
		if doc.Workspaces[ws] == nil {
			doc.Workspaces[ws] = map[string]storedOverride{}
		}
		for kind, o := range kinds {
			cur := doc.Workspaces[ws][kind]
			cur.Notify = patchOverride(cur.Notify, o.Notify)
			cur.Popup = patchOverride(cur.Popup, o.Popup)
			if cur.Notify == "" && cur.Popup == "" {
				delete(doc.Workspaces[ws], kind)
				continue
			}
			doc.Workspaces[ws][kind] = cur
		}
	}
	for ws, kinds := range doc.Workspaces {
		if len(kinds) == 0 || workspaceExists == nil || !workspaceExists(ws) {
			delete(doc.Workspaces, ws)
		}
	}
}

func patchOverride(cur string, v *string) string {
	if v == nil {
		return cur
	}
	if *v == OverrideInherit {
		return ""
	}
	return *v
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
