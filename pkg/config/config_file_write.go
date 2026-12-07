// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// The one writer of config.json (Skills & Tools C-19 "One writer rule"):
// every write of config.json, whatever its reason, is one
// read-change-heal-replace cycle under the file's ordinary writer
// lock: a process-wide mutex keyed by the cleaned absolute path, then the
// sidecar config.json.lock. Both are taken inside UpdateConfigFile, so every
// caller is covered. The lock is a leaf: while it is held nothing takes
// restAPI.configMu, the agent-loop lock, an entity lock or this lock again,
// and a change callback never loads, reloads or saves the config.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// ConfigWrite is the result of one UpdateConfigFile call. Bytes is the
// stored document after the call: the bytes written, or the stored bytes
// when nothing was written (unchanged, refused or not saved). Committed is
// true once the rename replaced config.json, or, when the document needed no
// write, once a BeforeRename step completed.
type ConfigWrite struct {
	Bytes     []byte
	Committed bool
}

// UpdateOption configures one UpdateConfigFile call.
type UpdateOption func(*updateOptions)

type updateOptions struct {
	beforeRename []func(final map[string]any) error
}

// BeforeRename runs step inside the lock after change has passed and
// before the temp file is created, also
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

// SkillMapHeal is the C-2 self-heal of the two skill maps, run inside
// UpdateConfigFile on the document after the caller's change. It edits m in place and
// reports whether it changed it. effects, when non-nil, is the heal's work
// outside config.json (known built-ins, agent-record cleanup); it runs after
// UpdateConfigFile released its lock and returned without an error.
type SkillMapHeal func(home string, m map[string]any) (changed bool, effects func() error, err error)

var (
	skillMapHeal      SkillMapHeal
	configFileLocksMu sync.Mutex
	configFileLocks   = map[string]*sync.Mutex{} // cleaned absolute path
)

// RegisterSkillMapHeal installs the heal UpdateConfigFile runs. It is
// called from a package init (pkg/skillperm), before any write.
func RegisterSkillMapHeal(fn SkillMapHeal) { skillMapHeal = fn }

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
	// written is true when this call renamed new bytes into place.
	written bool
	// missing is true when config.json did not exist.
	missing bool
}

// UpdateConfigFile is the one entry every config.json writer goes through.
// Inside both locks it reads the stored bytes, runs change on that document
// (it never removes a key the change does not name: the tool-loading keys
// Skills & Tools replaced leave config.json only through a person's save,
// founder Q39 A and the Chief Architect ruling of 2026-12-03), runs the self-heal
// (C-2), runs the BeforeRename steps, and writes with
// fileutil.WriteFileAtomic only when the document differs from the stored
// one. A missing config.json is treated as an empty document and written
// only when change adds something.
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
	lockErr = oneLineError(lockErr)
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
				map[string]any{"path": path, "error": oneLineError(err).Error()})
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
	if res.missing {
		doc = map[string]any{}
	} else {
		if stored, err = decodeConfigObject(raw); err != nil {
			return nil, err
		}
		doc = cloneJSONMap(stored)
	}

	if change != nil {
		if err = change(doc); err != nil {
			return nil, err
		}
		// No-op outside the s1seams test build: a test may hold this writer
		// between its read and its write (signed-in-browsers FR-100,
		// R2-CRIT-001, order 10).
		testseam.BeforeConfigFileWrite(path)
	}

	var effects func() error
	if !res.missing && skillMapHeal != nil {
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

	// Numbers a change or the heal put in as Go values (int, float64) are
	// brought to the stored shape first, so only a real difference writes.
	if doc, err = CanonicalConfigDocument(doc); err != nil {
		return nil, fmt.Errorf("config: encode %s: %w", filepath.Base(path), err)
	}
	same := res.missing && len(doc) == 0
	if !res.missing {
		same = reflect.DeepEqual(doc, stored)
	}
	if same {
		if len(o.beforeRename) > 0 {
			res.Committed = true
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
		}
		return nil, err
	}
	res.Committed, res.written, res.Bytes = true, true, out
	return effects, nil
}

// loadConfigBytes is the load's pass through the one writer: it heals
// config.json (written when the file can be written) and returns the bytes
// the load decodes. When the write fails, or the locks cannot be taken, the
// load goes on with the stored bytes and the heal's result in memory, writes
// nothing and logs one Error naming the file (C-19 "A config.json that
// cannot be written"); it never decodes bytes it did not read.
func loadConfigBytes(path string, onSelfHeal SelfHealWriteHook) ([]byte, error) {
	res, err := updateConfigFile(path, nil)
	if err == nil || res.Committed {
		if err != nil {
			logger.ErrorCF("config", "config.json was saved, but an error followed the save",
				map[string]any{"path": path, "error": err.Error()})
		}
		if res.written && onSelfHeal != nil {
			onSelfHeal(res.Bytes)
		}
		return res.Bytes, nil
	}
	raw, readErr := ReadConfigView(path)
	if readErr != nil {
		// A file that does not parse fails the writer and the read view
		// with the same parse error: name it once (the writer's error keeps
		// the decoder's cause).
		if errors.Is(err, errConfigParse) && errors.Is(readErr, errConfigParse) {
			return nil, err
		}
		return nil, errors.Join(err, readErr)
	}
	logger.ErrorCF("config", path+" could not be written; its stored values are used with the self-heal applied in memory, and the next load tries again",
		map[string]any{"path": path, "error": err.Error()})
	return healInMemory(path, raw), nil
}

// healInMemory runs the self-heal on the stored bytes without writing
// anything, and without the heal's work outside config.json (it never runs
// after a failed write), so the load goes on with the healed view (C-19). A
// heal that fails is logged at Error and the stored bytes are used as they
// are.
func healInMemory(path string, raw []byte) []byte {
	doc, err := decodeConfigObject(raw)
	if err != nil {
		return raw
	}
	changed := false
	if skillMapHeal != nil {
		before := cloneJSONMap(doc)
		healed, _, healErr := skillMapHeal(filepath.Dir(path), doc)
		switch {
		case healErr != nil:
			logger.ErrorCF("config", "the skill self-heal of "+path+" failed; the stored values are used as they are",
				map[string]any{"path": path, "error": healErr.Error()})
			doc = before
		case healed:
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(doc)
	if err != nil {
		logger.ErrorCF("config", "the healed view of "+path+" could not be encoded; the stored values are used as they are",
			map[string]any{"path": path, "error": err.Error()})
		return raw
	}
	return out
}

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
	return created, oneLineError(err)
}

// configWriteError is an error of the config.json writer with its text kept
// on one line. The text can carry a file path or a value from a request
// (through a change or BeforeRename step), and every caller logs it; a CR
// or LF in it would let that text start a forged log line. Unwrap keeps the
// cause, so errors.Is and errors.As see the original error as before.
type configWriteError struct {
	msg string
	err error
}

func (e *configWriteError) Error() string { return e.msg }
func (e *configWriteError) Unwrap() error { return e.err }

// oneLineError returns err with CR and LF in its text shown as the escapes
// \r and \n, so the message stays readable and stays one log line. nil stays
// nil, and an error that is already one line is returned unchanged.
func oneLineError(err error) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	safe := strings.ReplaceAll(strings.ReplaceAll(text, "\r", `\r`), "\n", `\n`)
	if safe == text {
		return err
	}
	return &configWriteError{msg: safe, err: err}
}

// ReadConfigView returns the stored config.json bytes, checked to be one
// JSON object. It takes no lock and writes nothing.
func ReadConfigView(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if _, err := decodeConfigObject(raw); err != nil {
		return nil, err
	}
	return raw, nil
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

// errConfigParse marks an error from decodeConfigObject: config.json is not
// one JSON object. Its text is the start of the error sentence.
var errConfigParse = errors.New("config: parse config.json")

// decodeConfigObject decodes config.json into a document whose numbers are
// json.Number, so every number keeps its stored text exactly: an integer
// beyond float64 precision (for example the int64 "unlimited" marker
// 9223372036854775807) is never rounded, and a rewrite of the document
// writes each untouched number as it was stored.
func decodeConfigObject(raw []byte) (map[string]any, error) {
	m, err := DecodeConfigJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errConfigParse, err)
	}
	return m, nil
}

// DecodeConfigJSONObject decodes one JSON object the way the config.json
// writer reads it: numbers stay json.Number (exact) and a JSON null gives an
// empty map. Malformed JSON (including anything after the object) is
// reported with json.Unmarshal's own error, so a broken file reads as before.
func DecodeConfigJSONObject(raw []byte) (map[string]any, error) {
	var m map[string]any
	if !json.Valid(raw) {
		return nil, json.Unmarshal(raw, &m)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// CanonicalConfigDocument returns m in the writer's own shape: every number
// a json.Number holding its JSON text. A change may put Go numbers (int,
// float64) into the document; after this they compare equal to the same
// stored number, so an unchanged value never causes a write.
func CanonicalConfigDocument(m map[string]any) (map[string]any, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return DecodeConfigJSONObject(data)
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
