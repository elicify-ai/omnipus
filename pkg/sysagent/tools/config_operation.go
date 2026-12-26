// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Skills & Tools C-19 "System-agent saves are named operations": every
// system-agent write of config.json is one config.UpdateConfigFile call whose
// change is the writer's own named operation on the document read inside the
// writer lock. Nothing compares a struct loaded earlier with an edited copy.

// WithConfigOperation runs op as the change of one config.UpdateConfigFile
// call (Deps.UpdateConfigLocked) inside MutateConfig's callback, under the
// agent-loop lock, and publishes the stored result:
//
//   - committed (with or without an error after the rename) or no change:
//     the clone becomes the config decoded from the stored bytes, with the
//     clone's runtime-only state kept, and MutateConfig publishes it, so the
//     live config equals the file;
//   - refused (op's own check, the outbound guard) or not saved: the
//     callback returns the error, MutateConfig discards the
//     clone, and after MutateConfig returned the stored view is installed by
//     a second MutateConfig, carrying the live runtime-only state of that
//     moment, never the rejected clone's. When the live config already
//     equals the stored view, nothing is installed: a refusal changes
//     nothing, on disk or live.
//
// This helper saves and publishes named settings operations; it does not
// carry a caller's audit identity. It uses the contextless MutateConfig
// hook, not MutateConfigContext, so permission writers that need person
// attribution must carry their context to the allowance-ending writer.
//
// op must be pure: it edits m only, never loads, reloads or saves the config
// and never calls an agent-loop accessor. A credential-store read or write
// that belongs to the change goes in a config.BeforeRename option.
func (d *Deps) WithConfigOperation(op func(m map[string]any) error, opts ...config.UpdateOption) error {
	return d.withConfigOperationCarrying(op, nil, opts...)
}

// withConfigOperationCarrying is WithConfigOperation for a channel write: on a
// committed or unchanged save, the channel-order identity of the candidate
// that writeOrder returns (the decoded document the write prepared and
// stamped with PreparePairingConfig) is copied onto the published config, as
// the gateway's channel writer does (pkg/gateway/pairing_config_write.go::
// publishWrittenConfig). Without it the published config keeps the order
// identity it had before the write while the pairing store commits the new
// one, so every later CheckConfigSnapshot of the live config fails and a
// reload of it is skipped. A nil writeOrder, or one returning nil, copies
// nothing.
func (d *Deps) withConfigOperationCarrying(op func(m map[string]any) error, writeOrder func() *config.Config, opts ...config.UpdateOption) error {
	if d.MutateConfig == nil {
		return errors.New("config mutation is not wired (Deps.MutateConfig is nil); nothing was saved")
	}
	if d.UpdateConfigLocked == nil {
		return errors.New("sysagent: UpdateConfigLocked not wired on Deps — gateway must call WithDeps() at boot; nothing was saved")
	}
	store := d.pairingStore()
	var write config.ConfigWrite
	var saveErr error
	attempted := false
	err := d.MutateConfig(func(cfg *config.Config) error {
		if store != nil {
			if err := store.CheckConfigSnapshot(cfg); err != nil {
				return err
			}
		}
		attempted = true
		write, saveErr = d.UpdateConfigLocked(func(m map[string]any) error {
			// FR-018: the outbound guard compares the document decoded before
			// and after the operation; no system-agent tool writes outbound.
			before, err := config.DecodeDocument(m)
			if err != nil {
				return err
			}
			if err = op(m); err != nil {
				return err
			}
			after, err := config.DecodeDocument(m)
			if err != nil {
				return err
			}
			_, err = config.GuardOutbound(outboundSnapshot(before), after, false)
			return err
		}, opts...)
		if saveErr != nil && !write.Committed {
			return saveErr
		}
		if saveErr != nil {
			// C-19 commit point: saved, logged at Error, never rolled back.
			slog.Error("sysagent: config.json was saved, but an error followed the save",
				"path", d.ConfigPath, "error", saveErr)
		}
		if err := d.installStoredView(cfg, write.Bytes); err != nil {
			return err
		}
		if writeOrder != nil {
			cfg.CopyChannelWriteFrom(writeOrder())
		}
		return nil
	})
	if err != nil && attempted && (saveErr == nil || !write.Committed) && write.Bytes != nil {
		if installErr := d.MutateConfig(func(live *config.Config) error {
			// A refusal changes nothing: when the live config already holds
			// what the file holds, nothing is installed and nothing is
			// published. Only a newer stored view (another writer's change)
			// replaces it.
			if storedViewIsLive(d.ConfigPath, live, write.Bytes) {
				return errStoredViewAlreadyLive
			}
			return d.installStoredView(live, write.Bytes)
		}); installErr != nil && !errors.Is(installErr, errStoredViewAlreadyLive) {
			slog.Error("sysagent: the stored settings could not be installed after a refused or failed save",
				"path", d.ConfigPath, "error", installErr)
		}
	}
	return err
}

// errStoredViewAlreadyLive makes MutateConfig discard its copy after a
// refusal when the live config already equals the stored view.
var errStoredViewAlreadyLive = errors.New("sysagent: the live config already holds the stored settings")

// storedViewIsLive reports whether live, read as the load reads a file,
// equals the config decoded from stored: both go through the same decode, so
// the load's defaults and the environment apply to each alike. Any decode
// error answers false, and the stored view is installed as before.
func storedViewIsLive(path string, live *config.Config, stored []byte) bool {
	liveRaw, err := json.Marshal(live)
	if err != nil {
		return false
	}
	liveView, err := config.DecodeConfigView(path, liveRaw)
	if err != nil {
		return false
	}
	storedView, err := config.DecodeConfigView(path, stored)
	if err != nil {
		return false
	}
	a, errA := json.Marshal(liveView)
	b, errB := json.Marshal(storedView)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// installStoredView replaces the JSON-serialized fields of cfg with the
// config decoded from stored, keeping cfg's runtime-only state (agent
// roster, sensitive-value sources, channel-order state).
func (d *Deps) installStoredView(cfg *config.Config, stored []byte) error {
	if stored == nil {
		return nil
	}
	fresh, err := config.DecodeConfigView(d.ConfigPath, stored)
	if err != nil {
		return fmt.Errorf("read back the saved settings: %w", err)
	}
	view, err := json.Marshal(fresh)
	if err != nil {
		return fmt.Errorf("encode the saved settings: %w", err)
	}
	return restoreConfig(cfg, view)
}

// docObject returns the object at the path in m, or nil when a member is
// absent. A member that is present but not an object is an error: the
// operation cannot place its change there.
func docObject(m map[string]any, path ...string) (map[string]any, error) {
	cur := m
	for i, k := range path {
		v, ok := cur[k]
		if !ok || v == nil {
			return nil, nil //nolint:nilnil // An absent member is a normal result (documented above), not an error.
		}
		next, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("config.json: %s is not an object", joinPath(path[:i+1]))
		}
		cur = next
	}
	return cur, nil
}

// docEnsureObject returns the object at the path in m, creating absent
// members (and a member stored as null) as empty objects.
func docEnsureObject(m map[string]any, path ...string) (map[string]any, error) {
	cur := m
	for i, k := range path {
		v, ok := cur[k]
		if !ok || v == nil {
			next := map[string]any{}
			cur[k] = next
			cur = next
			continue
		}
		next, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("config.json: %s is not an object", joinPath(path[:i+1]))
		}
		cur = next
	}
	return cur, nil
}

func joinPath(path []string) string {
	out := ""
	for i, k := range path {
		if i > 0 {
			out += "."
		}
		out += k
	}
	return out
}

// toDocValue encodes v as the JSON value a decoded document holds.
func toDocValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
