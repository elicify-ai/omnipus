// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// channelWrite lives for one local transaction. Manager requests, callbacks and
// waits use its captured results only after withChannelWrite releases both locks.
type channelWrite struct {
	deps         *Deps
	store        *channels.PairingAttempts
	orders       []*channels.PairingOrder
	reservations map[string]string
	progress     []channels.PairingProgress
}

// channelWriteLiveNote uses immutable effects from this commit, not a later
// latest-attempt lookup that could describe a different writer or resource.
func channelWriteLiveNote(id string, progress []channels.PairingProgress) string {
	for _, p := range progress {
		if p.Attempt.Instance != id || p.Attempt.Outcome != channels.PairingOutcomeInterrupted {
			continue
		}
		if p.Attempt.Phase == channels.PairingPhaseStopping {
			return "this saved change interrupted the existing pairing and requested cleanup of its captured client; " +
				"cleanup is not confirmed complete; new settings take effect on the next config reload; the live connection was not tested"
		}
		return "this saved change interrupted the existing pairing; " +
			"new settings take effect on the next config reload; the live connection was not tested"
	}
	return channelLiveNote
}

func (d *Deps) pairingStore() *channels.PairingAttempts {
	if d.PairingAttempts != nil {
		return d.PairingAttempts()
	}
	return nil
}

func (d *Deps) withChannelWrite(id, expected string, write func(*channelWrite) error) error {
	store := d.pairingStore()
	unlock := func() {}
	if d.LockConfigWrites != nil {
		unlock = d.LockConfigWrites()
	}
	w := &channelWrite{deps: d, store: store, reservations: make(map[string]string)}
	if store != nil {
		w.orders = store.LockChannels([]string{id})
	}
	err := func() error {
		current := channelRevision(d.GetCfg(), id)
		if current != expected {
			return &revisionConflictError{Kind: sharedChannel, ID: id, Expected: expected, Current: current}
		}
		return write(w)
	}()
	w.release()
	unlock()
	w.publish()
	return err
}

func (w *channelWrite) release() {
	for i := len(w.orders) - 1; i >= 0; i-- {
		w.orders[i].Unlock()
	}
}

func (w *channelWrite) publish() {
	if w.deps.PublishPairingProgress != nil {
		w.deps.PublishPairingProgress(w.progress)
	}
}

func (w *channelWrite) admit(ctx context.Context, id string, kind channels.PairingAdmission, owner *channels.PairingOwner) (string, error) {
	var attemptID string
	var err error
	if w.store != nil {
		rec, admitErr := w.orders[0].AdmitContext(ctx, kind, owner)
		attemptID, err = rec.AttemptID, admitErr
	} else if kind == channels.PairingAdmissionConnect && w.deps.AdmitPairing != nil {
		attemptID, err = w.deps.AdmitPairing(id, owner.RequestID, owner.SessionID)
	} else if kind == channels.PairingAdmissionEnable && w.deps.AdmitEnablePairing != nil {
		attemptID, err = w.deps.AdmitEnablePairing(id)
	}
	if err == nil && attemptID != "" {
		w.reservations[id] = attemptID
	}
	return attemptID, err
}

// withConfig runs a channel write: fn changes channel instances on the
// view decoded from the document read inside the config.json lock, and only
// the instances whose decoded value fn changed are rebuilt in the document,
// member by member (Skills & Tools C-19: channel writes edit only the
// channels.<instance> entries they name).
func (w *channelWrite) withConfig(fn func(*config.Config) error) error {
	return w.withOperation(func(m map[string]any) error {
		view, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		next, err := view.Clone()
		if err != nil {
			return err
		}
		if err := fn(next); err != nil {
			return err
		}
		return writeChangedChannels(m, view, next)
	})
}

// withOperation runs op as one WithConfigOperation call with the channel
// pairing check: the live channel order is copied here, before the
// config.json lock (B14b); inside the change PreparePairingConfig compares
// the typed views decoded from the document before and after op.
func (w *channelWrite) withOperation(op func(m map[string]any) error) error {
	orderSource := &config.Config{}
	if w.store != nil {
		orderSource.CopyChannelOrderFrom(w.deps.GetCfg())
	}
	var commit *channels.PairingConfigCommit
	var written *config.Config
	err := w.deps.withConfigOperationCarrying(func(m map[string]any) error {
		before, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		if err = op(m); err != nil {
			return err
		}
		if w.store == nil {
			return nil
		}
		candidate, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		candidate.CopyChannelOrderFrom(orderSource)
		w.store.CarrySavedConfigOrders(candidate)
		commit, err = channels.PreparePairingConfig(before, candidate, w.orders, w.reservations)
		if err == nil {
			written = candidate
		}
		return err
	}, func() *config.Config { return written })
	if err == nil && commit != nil {
		w.progress = append(w.progress, commit.Commit(true)...)
	} else if err != nil && w.store != nil {
		for _, order := range w.orders {
			for _, attemptID := range w.reservations {
				order.Release(attemptID, channels.PairingOutcomeInterrupted)
			}
		}
	}
	return err
}

// withGenericConfigWrite also covers set_config's whole-channel-section writes.
// The section's prospective keys are known from its input before the mutator;
// mutation runs once, with sorted guards already outside the agent-loop lock.
func (d *Deps) withGenericConfigWrite(key string, value any, op func(m map[string]any) error) error {
	store := d.pairingStore()
	unlock := func() {}
	if d.LockConfigWrites != nil {
		unlock = d.LockConfigWrites()
	}
	w := &channelWrite{deps: d, store: store}
	if store != nil {
		var ids []string
		for id := range d.GetCfg().Channels {
			ids = append(ids, id)
		}
		if strings.EqualFold(key, "channels") {
			raw, _ := json.Marshal(value)
			if text, ok := value.(string); ok {
				raw = []byte(text)
			}
			var entries map[string]json.RawMessage
			if json.Unmarshal(raw, &entries) == nil {
				for id := range entries {
					ids = append(ids, id)
				}
			}
		}
		w.orders = store.LockChannels(ids)
	}
	err := w.withOperation(op)
	w.release()
	unlock()
	w.publish()
	return err
}

// writeChangedChannels rebuilds, in m, the channels.<instance> entries
// whose decoded value differs between before and after, and removes the
// ones after no longer has; every other instance stays as stored.
func writeChangedChannels(m map[string]any, before, after *config.Config) error {
	oldTree, err := channelTree(before)
	if err != nil {
		return err
	}
	nextTree, err := channelTree(after)
	if err != nil {
		return err
	}
	ids := map[string]struct{}{}
	for id := range before.Channels {
		ids[id] = struct{}{}
	}
	for id := range after.Channels {
		ids[id] = struct{}{}
	}
	stored, err := docObject(m, "channels")
	if err != nil {
		return err
	}
	rawTree := map[string]any{"channels": map[string]any{}}
	if stored != nil {
		rawTree["channels"] = stored
	}
	for id := range ids {
		path := []string{"channels", id}
		o, n := memberAt(oldTree, path), memberAt(nextTree, path)
		if o.ok == n.ok && jsonEqual(o.v, n.v) {
			continue
		}
		got, err := rebuildMember("channels."+id, memberAt(rawTree, path), o, n, channelInstanceConfigType)
		if err != nil {
			return err
		}
		if err := placeMember(m, path, got); err != nil {
			return err
		}
	}
	return nil
}

func channelTree(cfg *config.Config) (map[string]any, error) {
	v, err := toDocValue(cfg.Channels)
	if err != nil {
		return nil, err
	}
	channels, _ := v.(map[string]any)
	if channels == nil {
		channels = map[string]any{}
	}
	return map[string]any{"channels": channels}, nil
}
