// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"fmt"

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
	if err = guardedConfigMutate(mutate, a.outboundDedicatedWrite)(doc); err != nil {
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

// previewChannelWrite runs mutate on the converted view of the stored
// config.json, outside the writer lock, to learn which channel orders the
// write needs. The authoritative read happens again inside the writer lock;
// PreparePairingConfig refuses the save if that read changes a channel the
// held orders do not cover.
func (a *restAPI) previewChannelWrite(mutate func(map[string]any) error) (*config.Config, *config.Config, error) {
	view, err := config.ReadConfigView(a.configPath())
	if err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(view, &doc); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	return a.decodeChannelWrite(doc, mutate)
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
// W5-01). The preview runs mutate only, never a step.
func (a *restAPI) orderedConfigJSONLockedWith(store *channels.PairingAttempts, fixed []*channels.PairingOrder, reservations map[string]string, mutate func(map[string]any) error, opts []config.UpdateOption, exclusiveDeletes ...string) error {
	if store == nil {
		out, err := a.writeConfigJSONLocked(mutate, opts...)
		if err != nil {
			return err
		}
		return a.applyWrittenConfigLocked(out)
	}
	orderSource := &config.Config{}
	orderSource.CopyChannelOrderFrom(a.agentLoop.GetConfig())
	orders := fixed
	if orders == nil {
		previewBefore, previewCandidate, err := a.previewChannelWrite(mutate)
		if err != nil {
			return err
		}
		orders = store.LockChannels(channels.ChannelConfigChanges(previewBefore, previewCandidate))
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
		next.CopyChannelOrderFrom(orderSource)
		store.CarrySavedConfigOrders(next)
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
