// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
)

func (a *restAPI) pairingOrderStore() *channels.PairingAttempts {
	if a.agentLoop == nil {
		return nil
	}
	if mgr := a.agentLoop.GetChannelManager(); mgr != nil {
		return mgr.PairingAttempts()
	}
	return nil
}

// decodeChannelWrite applies mutate to doc (the guarded channel mutation and
// the version stamp) and returns doc decoded before and after it. It is
// pure: it reads and writes doc only.
func (a *restAPI) decodeChannelWrite(doc map[string]any, mutate func(map[string]any) error) (*config.Config, *config.Config, error) {
	before, err := decodeConfigDocument(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	// FR-018: the outbound guard runs on every channel save step, before
	// the file is written (T-8).
	if err = guardedProgramsMutate(guardedConfigMutate(mutate, a.outboundDedicatedWrite), a.programsDedicatedWrite)(doc); err != nil {
		return nil, nil, err
	}
	stampConfigVersion(doc)
	candidate, err := decodeConfigDocument(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("parse candidate config: %w", err)
	}
	return before, candidate, nil
}

// decodeConfigDocument decodes a raw config document the way its written
// bytes decode.
func decodeConfigDocument(doc map[string]any) (*config.Config, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var cfg config.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// channelOrderWait bounds how long a write inside the config.json lock
// tries for the order of a channel the live config did not name. Order
// holders keep an order only briefly, so a refusal after this wait means a
// holder is waiting for something this write holds.
const channelOrderWait = 2 * time.Second

// channelOrderBusyError: the write needs a channel order another change holds;
// nothing was saved.
type channelOrderBusyError struct{ channel string }

func (e channelOrderBusyError) Error() string {
	return "Not saved: connector " + e.channel + " is being changed by another request. Save again."
}

// liveChannelIDs names every channel instance of the live config.
func liveChannelIDs(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	ids := make([]string, 0, len(cfg.Channels))
	for id := range cfg.Channels {
		ids = append(ids, id)
	}
	return ids
}

// lockUncoveredChannels takes, without waiting longer than channelOrderWait,
// the order of every channel the write changes (or reserves) that held does
// not cover. It runs inside the config.json lock, so it never blocks on an
// order (Skills & Tools C-19 lock order: that lock is a leaf).
func lockUncoveredChannels(store *channels.PairingAttempts, held []*channels.PairingOrder, before, next *config.Config, reservations map[string]string) ([]*channels.PairingOrder, error) {
	covered := make(map[string]bool, len(held))
	for _, o := range held {
		covered[o.Instance()] = true
	}
	need := channels.ChannelConfigChanges(before, next)
	for id := range reservations {
		need = append(need, id)
	}
	var got []*channels.PairingOrder
	for _, id := range need {
		if covered[id] {
			continue
		}
		order, ok := tryLockChannelFor(store, id, channelOrderWait)
		if !ok {
			return got, channelOrderBusyError{channel: id}
		}
		covered[id] = true
		got = append(got, order)
	}
	return got, nil
}

func tryLockChannelFor(store *channels.PairingAttempts, id string, wait time.Duration) (*channels.PairingOrder, bool) {
	deadline := time.Now().Add(wait)
	for {
		if order, ok := store.TryLockChannel(id); ok {
			return order, true
		}
		if time.Now().After(deadline) {
			return nil, false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (a *restAPI) publishWrittenConfig(candidate, source *config.Config, exactWrite bool) error {
	if exactWrite {
		candidate.CopyChannelWriteFrom(source)
		a.agentLoop.SwapWrittenConfig(candidate)
		return nil
	}
	if store := a.pairingOrderStore(); store != nil {
		// Split-phase non-channel writers also reload actual saved bytes. Bind
		// there, not from a later GetConfig, then validate at publication.
		progress, err := store.BindSavedConfigRead(candidate)
		if err != nil {
			return err
		}
		a.publishPairingAfterConfigUnlock(progress)
		return a.agentLoop.SwapReadConfig(candidate)
	}
	a.agentLoop.SwapWrittenConfig(candidate)
	return nil
}

// orderedConfigJSONLocked is the common local commit for channel settings,
// routing, bulk/cascade writes and single-channel enable/disable. The config
// write lock (a.configMu) is already held. Fixed orders belong to the
// caller's admission.
//
// Skills & Tools C-19 lock order (B14b): the agent-loop read (the live
// channel order, copied) and the channel-order locks are taken here under
// configMu, before config.UpdateConfigFile; inside its change only the
// authoritative disk read, the channel-order check (PreparePairingConfig)
// and the mutation run, so the config.json writer lock stays a leaf. The
// channel commit runs after persistence.
func (a *restAPI) orderedConfigJSONLocked(store *channels.PairingAttempts, fixed []*channels.PairingOrder, reservations map[string]string, mutate func(map[string]any) error, exclusiveDeletes ...string) error {
	return a.orderedConfigJSONLockedWith(store, fixed, reservations, mutate, nil, exclusiveDeletes...)
}

// orderedConfigJSONLockedWith is orderedConfigJSONLocked with
// config.UpdateConfigFile options: a config.BeforeRename step holds the
// credential-store work that belongs to the write (Skills & Tools C-19,
// W5-01).
//
// mutate runs exactly once per write, inside the config.json lock (C-19 one
// writer rule): callers' changes may have effects outside config.json (an
// agent record created or updated), so nothing runs it as a preview. Without
// fixed orders the orders of every channel in the live config are taken
// before the lock, sorted; a channel the write adds that the live config
// did not name is taken inside the change without waiting
// (lockUncoveredChannels).
func (a *restAPI) orderedConfigJSONLockedWith(store *channels.PairingAttempts, fixed []*channels.PairingOrder, reservations map[string]string, mutate func(map[string]any) error, opts []config.UpdateOption, exclusiveDeletes ...string) error {
	if store == nil {
		out, err := a.writeConfigJSONLocked(mutate, opts...)
		if err != nil {
			return err
		}
		return a.applyWrittenConfigLocked(out)
	}
	published := a.agentLoop.GetConfig()
	orderSource := &config.Config{}
	orderSource.CopyChannelOrderFrom(published)
	orders := fixed
	if orders == nil {
		orders = store.LockChannels(liveChannelIDs(a.agentLoop.GetConfig()))
		defer func() {
			for i := len(orders) - 1; i >= 0; i-- {
				orders[i].Unlock()
			}
		}()
	}
	var commit *channels.PairingConfigCommit
	var candidate *config.Config
	out, err := commitConfigUpdate(a.configPath(), func(doc map[string]any) error {
		before, next, err := a.decodeChannelWrite(doc, mutate)
		if err != nil {
			return err
		}
		// Office preview D9: a write that would give agents write access
		// to a document preview program folder is refused, measured against
		// the live config read before the config.json lock (C-19 lock order).
		if err = a.refuseProgramAccessAgainst(published, next); err != nil {
			return err
		}
		next.CopyChannelOrderFrom(orderSource)
		store.CarrySavedConfigOrders(next)
		if fixed == nil {
			extra, lockErr := lockUncoveredChannels(store, orders, before, next, reservations)
			orders = append(orders, extra...)
			if lockErr != nil {
				return lockErr
			}
		}
		prepared, err := channels.PreparePairingConfig(before, next, orders, reservations)
		if err != nil {
			return err
		}
		prepared.ProtectDeletes(exclusiveDeletes...)
		commit, candidate = prepared, next
		return nil
	}, opts...)
	if err != nil {
		return err // not saved: no ready/revoke transition
	}
	err = a.applyWrittenConfigLocked(out, candidate)
	progress := commit.Commit(err == nil)
	a.publishPairingAfterConfigUnlock(progress)
	return err
}

// Some callers compose this helper inside a larger config-locked operation.
// The short handoff waits for that lock to release without holding an order;
// its envelopes have already been accepted/stamped and cannot target successors.
func (a *restAPI) publishPairingAfterConfigUnlock(progress []channels.PairingProgress) {
	if len(progress) == 0 || a.agentLoop == nil {
		return
	}
	go func() {
		a.configMu.Lock()
		publisher := a.agentLoop
		a.configMu.Unlock()
		publisher.PublishPairingProgress(progress)
	}()
}
