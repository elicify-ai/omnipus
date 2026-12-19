// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host_deps.go — what the gateway's omnpkg.Host is built from
// (epic #1094 landing 1; CA rulings 103, 110 with addendum, 115 with
// addendum, 116): packageHostDeps, the runtime deps of a running gateway,
// and the boot Host start-up recovery uses before any service runs. At boot
// api is nil; a method that needs the running gateway answers
// omnpkg.ErrNeedsRunningGateway and start-up recovery runs it again after
// the services start.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// packageHostDeps is everything a packageHost reads or writes through.
type packageHostDeps struct {
	home       string
	configPath string
	// config returns the running config object (never a file reload).
	config func() *config.Config
	// configWriter is the one config writer of the Host's UpdateConfig: the
	// gateway's at runtime, bootConfigWriter at boot.
	configWriter func(fn func(*config.Config) error) (omnpkg.WriteResult, error)
	creds        *credentials.Store
	// mcp reconciles the running MCP manager; nil at boot, where MCP starts
	// later from the config (AgentLoop.Run), so the reconcile is a no-op.
	mcp func(context.Context) error
	// journalDir is the staging folder whose journal Checkpoint writes
	// (boot and start-up recovery only).
	journalDir string
	// run is the Host's one RunContext (boot and start-up recovery only).
	run *omnpkg.RunContext
	// api is the running gateway; nil at boot.
	api *restAPI
}

// runtimeDeps are the deps of the running gateway a. A nil a has no deps.
func runtimeDeps(a *restAPI) packageHostDeps {
	if a == nil {
		return packageHostDeps{}
	}
	return packageHostDeps{
		home:       a.homePath,
		configPath: a.configPath(),
		config: func() *config.Config {
			if a.agentLoop == nil {
				return nil
			}
			return a.agentLoop.GetConfig()
		},
		configWriter: a.packageUpdateConfig,
		creds:        a.credStore,
		mcp: func(ctx context.Context) error {
			if a.agentLoop == nil {
				// No running loop, so no MCP server runs: nothing to
				// reconcile (CA rulings 103 point 4, 110, 113, 115).
				return nil
			}
			return a.agentLoop.ReconcileMCP(ctx)
		},
		api: a,
	}
}

// runningConfig is d.config(), nil when d has none.
func (d packageHostDeps) runningConfig() *config.Config {
	if d.config == nil {
		return nil
	}
	return d.config()
}

// needsRunning answers a step that needs the running gateway: nil when it
// runs, ErrNeedsRunningGateway at boot (CA ruling 110), and
// errWorkspaceAccessNoConfig when there are no deps at all.
func (d packageHostDeps) needsRunning() error {
	switch {
	case d.api != nil:
		return nil
	case d.config == nil:
		return errWorkspaceAccessNoConfig
	}
	return omnpkg.ErrNeedsRunningGateway
}

// newBootPackageHost is the Host start-up recovery uses before the gateway's
// services run (CA rulings 103, 110): deps.api is nil, deps.config returns
// the boot config object, and deps.configWriter is normally bootConfigWriter
// over the same object. A nil deps.run becomes one empty RunContext, so Run
// always returns the same pointer.
func newBootPackageHost(deps packageHostDeps) *packageHost {
	if deps.run == nil {
		deps.run = &omnpkg.RunContext{}
	}
	return &packageHost{d: deps, run: deps.run}
}

// bootConfigWriter is the boot Host's config writer (CA ruling 115
// addendum: the in-memory boot config and config.json change in the same
// step). fn runs once, on a clone of cfg, and never when config.json cannot
// be read or parsed (CA ruling 113). Only the keys fn changed are written
// into config.json, through the one config.json writer
// (config.UpdateConfigFile, Skills & Tools C-19), with the version stamped
// as the runtime writer does; then the same changes are set in place on cfg (the object
// the rest of boot keeps using), at the finest JSON object level, so an
// unchanged neighbour keeps its resolved secrets. The runtime writer's
// refusal checks (program access, dedicated writers) need the running
// gateway and do not run here; recovery only writes undo steps.
//
// Persistence: none when nothing was written; unknown when the write failed
// and config.json no longer has its old bytes; done when config.json holds
// the change (the writer skips a write that changes no byte), also when
// setting the change on cfg then failed (that error is returned too, as the
// runtime writer does when its in-memory refresh fails).
func bootConfigWriter(configPath string, cfg *config.Config) func(func(*config.Config) error) (omnpkg.WriteResult, error) {
	return func(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
		none := omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}
		if cfg == nil {
			return none, errors.New("boot config writer: no boot config")
		}
		// The one config.json writer (Skills & Tools C-19, CA ruling 175
		// addendum): it reads and parses the stored document under the
		// file's locks and refuses an unparsable one before change runs,
		// so fn never runs on a file it could not read (CA ruling 113).
		var raw []byte
		var next *config.Config
		var before, after map[string]any
		_, err := config.UpdateConfigFile(configPath, func(m map[string]any) error {
			b, rerr := os.ReadFile(configPath)
			if rerr != nil {
				// A missing config.json reaches change as an empty document.
				return fmt.Errorf("read config: %w", rerr)
			}
			clone, cerr := cfg.Clone()
			if cerr != nil {
				return cerr
			}
			b0, merr := packageConfigMap(clone)
			if merr != nil {
				return merr
			}
			if ferr := fn(clone); ferr != nil {
				return ferr
			}
			a0, merr := packageConfigMap(clone)
			if merr != nil {
				return merr
			}
			patchConfigMap(m, b0, a0)
			stampConfigVersion(m)
			raw, next, before, after = b, clone, b0, a0
			return nil
		})
		if err != nil {
			// Nothing was written when change never finished, or when
			// config.json still holds the bytes read before the write.
			if raw == nil {
				return none, err
			}
			if now, rerr := os.ReadFile(configPath); rerr == nil && bytes.Equal(now, raw) {
				return none, err
			}
			return omnpkg.WriteResult{Persistence: omnpkg.PersistenceUnknown}, err
		}
		done := omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}
		if err = applyConfigChanges(reflect.ValueOf(cfg).Elem(), reflect.ValueOf(next).Elem(), before, after); err != nil {
			return done, fmt.Errorf("boot config writer: config.json is saved but the running config was not updated: %w", err)
		}
		return done, nil
	}
}

var jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// applyConfigChanges sets on dst every value whose JSON view differs between
// before and after (the views of dst and of src), taking it from src. It
// goes down into a nested struct, a non-nil struct pointer and a string-keyed
// map key by key; any other changed value is set whole. dst must be
// settable. A changed key no exported field carries is an error.
func applyConfigChanges(dst, src reflect.Value, before, after map[string]any) error {
	fields := jsonFieldIndex(dst.Type())
	keys := make(map[string]bool, len(before)+len(after))
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	var errs []error
	for k := range keys {
		bv, av := before[k], after[k]
		if reflect.DeepEqual(bv, av) {
			continue
		}
		idx, ok := fields[k]
		if !ok {
			errs = append(errs, fmt.Errorf("config key %q has no field", k))
			continue
		}
		df, err := dst.FieldByIndexErr(idx)
		if err != nil {
			errs = append(errs, fmt.Errorf("config key %q: %w", k, err))
			continue
		}
		sf, err := src.FieldByIndexErr(idx)
		if err != nil {
			errs = append(errs, fmt.Errorf("config key %q: %w", k, err))
			continue
		}
		if err := applyConfigValue(df, sf, bv, av); err != nil {
			errs = append(errs, fmt.Errorf("config key %q: %w", k, err))
		}
	}
	return errors.Join(errs...)
}

func applyConfigValue(df, sf reflect.Value, bv, av any) error {
	bm, bok := bv.(map[string]any)
	am, aok := av.(map[string]any)
	t := df.Type()
	custom := t.Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(jsonMarshalerType)
	if bok && aok && !custom {
		switch {
		case t.Kind() == reflect.Struct:
			return applyConfigChanges(df, sf, bm, am)
		case t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct && !df.IsNil() && !sf.IsNil():
			return applyConfigChanges(df.Elem(), sf.Elem(), bm, am)
		case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && !df.IsNil() && !sf.IsNil():
			for mk := range unionKeys(bm, am) {
				if reflect.DeepEqual(bm[mk], am[mk]) {
					continue
				}
				key := reflect.ValueOf(mk).Convert(t.Key())
				if _, kept := am[mk]; kept {
					df.SetMapIndex(key, sf.MapIndex(key))
				} else {
					df.SetMapIndex(key, reflect.Value{})
				}
			}
			return nil
		}
	}
	df.Set(sf)
	return nil
}

func unionKeys(a, b map[string]any) map[string]bool {
	out := make(map[string]bool, len(a)+len(b))
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// jsonFieldIndex maps each JSON object key of struct type t to its exported
// field, following embedded structs as encoding/json does.
func jsonFieldIndex(t reflect.Type) map[string][]int {
	out := map[string][]int{}
	var walk func(t reflect.Type, prefix []int)
	walk = func(t reflect.Type, prefix []int) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			idx := append(append([]int(nil), prefix...), i)
			if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
				walk(f.Type, idx)
				continue
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if _, taken := out[name]; !taken || len(idx) < len(out[name]) {
				out[name] = idx
			}
		}
	}
	walk(t, nil)
	return out
}

// journalCheckpoint persists it in the journal of dir: the journal item
// with the same ref and phase is replaced by it (CA rulings 110, 116).
func journalCheckpoint(dir string, it *omnpkg.JournalItem) error {
	if it == nil {
		return errors.New("checkpoint: no item")
	}
	j, err := omnpkg.ReadJournal(dir)
	if err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	for i := range j.Items {
		if j.Items[i].Ref == it.Ref && j.Items[i].Phase == it.Phase {
			j.Items[i] = *it
			return omnpkg.WriteJournal(dir, j)
		}
	}
	return fmt.Errorf("checkpoint: item %s (phase %d) is not in the journal", it.Ref, it.Phase)
}
