// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// The one writer of config.json (Skills & Tools C-19 "One writer rule"):
// every write of config.json, whatever its reason, is one
// read-convert-change-heal-replace cycle under the file's ordinary writer
// lock: a process-wide mutex keyed by the cleaned absolute path, then the
// sidecar config.json.lock. Both are taken inside UpdateConfigFile, so every
// caller is covered. The lock is a leaf: while it is held nothing takes
// restAPI.configMu, the agent-loop lock, an entity lock or this lock again,
// and a change callback never loads, reloads or saves the config.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// ConfigWrite is the result of one UpdateConfigFile call. Bytes is the
// stored document after the call: the bytes written, or the stored bytes
// when nothing was written (unchanged, refused or not saved). Committed is
// true once the rename replaced config.json, or, when the document needed no
// write, once a BeforeRename step completed. Deferred is true when the
// file's conversion waits for a complete skill list (C-19 inventory rule).
type ConfigWrite struct {
	Bytes     []byte
	Committed bool
	Deferred  bool
}

// UpdateOption configures one UpdateConfigFile call.
type UpdateOption func(*updateOptions)

type updateOptions struct {
	beforeRename []func(final map[string]any) error
}

// BeforeRename runs step inside the lock after change and the
// skill-list check have passed and before the temp file is created, also
// when the document is unchanged. Its error means not saved. UpdateConfigFile
// never undoes anything step wrote. It is the only place a writer may have
// an effect outside config.json (for example a credential-store write).
func BeforeRename(step func(final map[string]any) error) UpdateOption {
	return func(o *updateOptions) {
		if step != nil {
			o.beforeRename = append(o.beforeRename, step)
		}
	}
}

// SkillListIncompleteError refuses a save that would remove the last old
// value of a file whose conversion is deferred (founder answer Q-UPG1 A).
type SkillListIncompleteError struct {
	// Reason is mount_unavailable, mount_record_unreadable,
	// skills_folder_unreadable or workspace_list_unreadable.
	Reason string
	// WorkspaceID names the workspace when one workspace is the cause.
	WorkspaceID string
	// Place is the workspace's display name, "the installed skills" or
	// "your workspaces".
	Place string
}

// The four reasons of SkillListIncompleteError.
const (
	SkillListMountUnavailable        = "mount_unavailable"
	SkillListMountRecordUnreadable   = "mount_record_unreadable"
	SkillListSkillsFolderUnreadable  = "skills_folder_unreadable"
	SkillListWorkspaceListUnreadable = "workspace_list_unreadable"
)

// Error is the sentence every surface shows (omnipus-voice).
func (e *SkillListIncompleteError) Error() string {
	return "Not saved: the skills in " + e.Place + " can't be read right now (" + skillListCause(e.Reason) +
		"), and saving this change would lose the permission they carried over from before. Save again once they can be read."
}

func skillListCause(reason string) string {
	switch reason {
	case SkillListMountUnavailable:
		return "its folder isn't available"
	case SkillListMountRecordUnreadable:
		return "its folder list can't be read"
	case SkillListSkillsFolderUnreadable:
		return "the skills folder can't be read"
	case SkillListWorkspaceListUnreadable:
		return "the list of workspaces can't be read"
	}
	return "the skill list is incomplete"
}

// SkillMapHeal is the C-2 self-heal of the two skill maps, run inside
// UpdateConfigFile on the converted document. It edits m in place and
// reports whether it changed it. effects, when non-nil, is the heal's work
// outside config.json (known built-ins, agent-record cleanup); it runs after
// UpdateConfigFile released its lock and returned without an error.
type SkillMapHeal func(home string, m map[string]any) (changed bool, effects func() error, err error)

// SkillInventoryReader lists the skills of a home (C-19 inventory rule).
type SkillInventoryReader func(home string) SkillInventory

var (
	skillMapHeal      SkillMapHeal
	skillInventory    SkillInventoryReader
	configFileLocksMu sync.Mutex
	configFileLocks   = map[string]*sync.Mutex{} // cleaned absolute path
)

// RegisterSkillMapHeal installs the heal UpdateConfigFile runs. It is
// called from a package init (pkg/skillperm), before any write.
func RegisterSkillMapHeal(fn SkillMapHeal) { skillMapHeal = fn }

// RegisterSkillInventory installs the inventory reader the conversion uses.
// It is called from a package init (pkg/skillperm), before any write.
func RegisterSkillInventory(fn SkillInventoryReader) { skillInventory = fn }

func readSkillInventory(home string) SkillInventory {
	if skillInventory == nil {
		return SkillInventory{Complete: true}
	}
	return skillInventory(home)
}

func configFileMutex(path string) *sync.Mutex {
	key := filepath.Clean(path)
	if abs, err := filepath.Abs(path); err == nil {
		key = abs
	}
	configFileLocksMu.Lock()
	defer configFileLocksMu.Unlock()
	mu, ok := configFileLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		configFileLocks[key] = mu
	}
	return mu
}

// updateResult is UpdateConfigFile's full result, for the load.
type updateResult struct {
	ConfigWrite
	// view is the converted view the readers decode: the written bytes, or
	// the in-memory conversion of the stored bytes.
	view []byte
	// conversion is what the conversion of this call found.
	conversion ConfigConversion
	// written is true when this call renamed new bytes into place.
	written bool
	// missing is true when config.json did not exist.
	missing bool
}

// UpdateConfigFile is the one entry every config.json writer goes through.
// Inside both locks it reads the stored bytes, converts them (C-19 step B,
// or leaves them as stored when the conversion is deferred), runs change on
// that document, refuses a change that would remove a deferred file's last
// old value, runs the heal (step C, skipped while an old value remains),
// runs the BeforeRename steps, and writes with fileutil.WriteFileAtomic only
// when the document differs from the stored one. A missing config.json is
// treated as an empty document and written only when change adds something.
func UpdateConfigFile(path string, change func(m map[string]any) error, opts ...UpdateOption) (ConfigWrite, error) {
	res, err := updateConfigFile(path, change, opts...)
	return res.ConfigWrite, err
}

func updateConfigFile(path string, change func(m map[string]any) error, opts ...UpdateOption) (updateResult, error) {
	var o updateOptions
	for _, opt := range opts {
		opt(&o)
	}
	var res updateResult
	var effects func() error
	mu := configFileMutex(path)
	mu.Lock()
	lockErr := func() error {
		defer mu.Unlock()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("config: create directory for %s: %w", filepath.Base(path), err)
		}
		return fileutil.WithFlock(fileutil.SidecarLockPath(path), func() error {
			var err error
			effects, err = updateConfigLocked(path, change, &o, &res)
			return err
		})
	}()
	if lockErr != nil {
		if res.Committed {
			logger.ErrorCF("config", "config.json was saved, but releasing its writer lock failed",
				map[string]any{"path": path, "error": lockErr.Error()})
		}
		return res, lockErr
	}
	if effects != nil {
		if err := effects(); err != nil {
			logger.ErrorCF("config", "skill self-heal: work outside config.json did not finish; the next reconcile finishes it",
				map[string]any{"path": path, "error": err.Error()})
		}
	}
	return res, nil
}

func updateConfigLocked(path string, change func(m map[string]any) error, o *updateOptions, res *updateResult) (func() error, error) {
	home := filepath.Dir(path)
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		res.missing = true
		raw = nil
	case err != nil:
		return nil, fmt.Errorf("config: read %s: %w", filepath.Base(path), err)
	}
	res.Bytes = raw

	var stored map[string]any
	var doc map[string]any
	var inv SkillInventory
	if res.missing {
		doc = map[string]any{}
	} else {
		stored, err = decodeConfigObject(raw)
		if err != nil {
			return nil, err
		}
		if hasOldShapeConfig(stored) {
			inv = readSkillInventory(home)
		}
		view, conv, convErr := ConvertConfigJSON(raw, inv)
		if convErr != nil {
			return nil, convErr
		}
		res.conversion = conv
		res.view = view
		res.Deferred = conv.Deferred
		if conv.Deferred {
			logDeferredConfig(path, inv)
			doc = cloneJSONMap(stored)
		} else if doc, err = decodeConfigObject(view); err != nil {
			return nil, err
		}
	}

	if change != nil {
		if err = change(doc); err != nil {
			return nil, err
		}
	}
	if res.Deferred && !hasOldShapeConfig(doc) {
		return nil, inv.incompleteError()
	}

	var effects func() error
	if !res.missing && !res.Deferred && !hasOldShapeConfig(doc) && skillMapHeal != nil {
		var healErr error
		_, effects, healErr = skillMapHeal(home, doc)
		if healErr != nil {
			return nil, fmt.Errorf("config: skill self-heal of %s: %w", filepath.Base(path), healErr)
		}
	}

	for _, step := range o.beforeRename {
		if err = step(doc); err != nil {
			return nil, err
		}
	}

	same := res.missing && len(doc) == 0
	if !res.missing {
		same = reflect.DeepEqual(doc, stored)
	}
	if same {
		if len(o.beforeRename) > 0 {
			res.Committed = true
		}
		if res.view == nil {
			res.view = raw
		}
		return effects, nil
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("config: encode %s: %w", filepath.Base(path), err)
	}
	if err := fileutil.WriteFileAtomic(path, out, 0o600); err != nil {
		if errors.Is(err, fileutil.ErrAfterCommit) {
			res.Committed, res.written, res.Bytes = true, true, out
			res.view = convertedViewOf(out)
		}
		return nil, err
	}
	res.Committed, res.written, res.Bytes = true, true, out
	res.view = convertedViewOf(out)
	return effects, nil
}

// convertedViewOf returns the converted view of bytes just written; they
// hold an old value only when the conversion was deferred, and then the
// view keeps its projection.
func convertedViewOf(b []byte) []byte {
	view, _, err := ConvertConfigJSON(b, SkillInventory{})
	if err != nil {
		return b
	}
	return view
}

func logDeferredConfig(path string, inv SkillInventory) {
	logger.ErrorCF("config", "Skill permissions in "+filepath.Base(path)+" keep their old form because "+
		inv.Incomplete+"; they apply as before until every skill can be listed.",
		map[string]any{"path": path, "reason": inv.Reason, "workspace_id": inv.WorkspaceID})
}

// loadConvertedConfigBytes is the load's pass through the one writer: it
// converts and heals config.json (written when the file can be written) and
// returns the converted view the load decodes, with what the conversion
// found. When the write fails, or the locks cannot be taken, the load goes
// on with config.ReadConfigView of the stored bytes and logs an Error naming
// the file; it never decodes bytes it did not read.
func loadConvertedConfigBytes(path string, onSelfHeal SelfHealWriteHook) ([]byte, ConfigConversion, error) {
	res, err := updateConfigFile(path, nil)
	if err == nil || res.Committed {
		if err != nil {
			logger.ErrorCF("config", "config.json was saved, but an error followed the save",
				map[string]any{"path": path, "error": err.Error()})
		}
		if res.written && onSelfHeal != nil {
			onSelfHeal(res.Bytes)
		}
		return res.view, res.conversion, nil
	}
	view, conv, viewErr := readConfigView(path)
	if viewErr != nil {
		return nil, ConfigConversion{}, errors.Join(err, viewErr)
	}
	logger.ErrorCF("config", filepath.Base(path)+" could not be written; its stored values are used in their converted form, and the next start tries again",
		map[string]any{"path": path, "error": err.Error()})
	// Nothing was stored, so no trust conversion happened in this start.
	conv.TrustFrom, conv.TrustTo = "", ""
	return view, conv, nil
}

// applyLoadConversion keeps what the boot load's conversion found on the
// loaded config, in memory only.
func (c *Config) applyLoadConversion(conv ConfigConversion) {
	c.trustFrom, c.trustTo = conv.TrustFrom, conv.TrustTo
	if conv.Deferred {
		c.Sandbox.keptSkill = ToolPolicy(conv.KeptSkill)
	}
}

// TrustConversion reports the old trust word this load's conversion wrote
// and its translation (C-3). ok is false when the load converted none. It is
// never serialized and never consulted by a later start.
func (c *Config) TrustConversion() (from, to string, ok bool) {
	if c == nil || c.trustFrom == "" {
		return "", "", false
	}
	return c.trustFrom, c.trustTo, true
}

// KeptSkillPolicy is the old global Skill value of a config.json whose
// conversion is deferred: the value of every skill without its own value
// (C-19, W-02). "" when the file is converted.
func (c *OmnipusSandboxConfig) KeptSkillPolicy() ToolPolicy { return c.keptSkill }

// SetKeptSkillPolicy installs the kept old Skill value on a config decoded
// from a converted view (publication of a system-agent save).
func (c *OmnipusSandboxConfig) SetKeptSkillPolicy(v ToolPolicy) { c.keptSkill = v }

// CreateConfigFileIfAbsent writes data as config.json when no file exists,
// under the same locks as UpdateConfigFile, re-checking absence inside them.
// created is true whenever the rename happened, even if releasing the lock
// then failed.
func CreateConfigFileIfAbsent(path string, data []byte) (created bool, err error) {
	mu := configFileMutex(path)
	mu.Lock()
	defer mu.Unlock()
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("config: create directory for %s: %w", filepath.Base(path), err)
	}
	err = fileutil.WithFlock(fileutil.SidecarLockPath(path), func() error {
		if _, statErr := os.Stat(path); statErr == nil {
			return nil
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("config: check %s: %w", filepath.Base(path), statErr)
		}
		if werr := fileutil.WriteFileAtomic(path, data, 0o600); werr != nil {
			if errors.Is(werr, fileutil.ErrAfterCommit) {
				created = true
			}
			return werr
		}
		created = true
		return nil
	})
	return created, err
}

// ReadConfigView returns the converted view of the stored config.json: the
// output of ConvertConfigJSON over the stored bytes, so every reader sees
// the same values as the turns (C-19 "A file that cannot be written"). It
// takes no lock and writes nothing.
func ReadConfigView(path string) ([]byte, error) {
	view, _, err := readConfigView(path)
	return view, err
}

func readConfigView(path string) ([]byte, ConfigConversion, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	stored, err := decodeConfigObject(raw)
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	var inv SkillInventory
	if hasOldShapeConfig(stored) {
		inv = readSkillInventory(filepath.Dir(path))
	}
	return ConvertConfigJSON(raw, inv)
}

// applyRawEdit runs a byte-level edit of an older load-time repair on the
// document read inside the lock: edit receives m encoded and returns the
// edited document, or nil for no change. m is replaced in place.
func applyRawEdit(m map[string]any, edit func(data []byte) ([]byte, error)) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("config: encode config.json for a load-time repair: %w", err)
	}
	out, err := edit(data)
	if err != nil || out == nil {
		return err
	}
	next, err := decodeConfigObject(out)
	if err != nil {
		return err
	}
	for k := range m {
		delete(m, k)
	}
	for k, v := range next {
		m[k] = v
	}
	return nil
}

func decodeConfigObject(raw []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("config: parse config.json: %w", err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func cloneJSONMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneJSONValue(v)
	}
	return out
}

func cloneJSONValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneJSONMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneJSONValue(e)
		}
		return out
	}
	return v
}

// loadRepairRefused reports whether a load-time repair's write was refused
// because the file's skill list is incomplete (Q-UPG1 A); the repair is then
// skipped with an Error and the load goes on with the stored values.
func loadRepairRefused(repair, path string, err error) bool {
	var incomplete *SkillListIncompleteError
	if !errors.As(err, &incomplete) {
		return false
	}
	logger.ErrorCF("config", "a load-time repair of "+filepath.Base(path)+" was skipped: "+incomplete.Error(),
		map[string]any{"repair": repair, "path": path, "reason": incomplete.Reason, "workspace_id": incomplete.WorkspaceID})
	return true
}
