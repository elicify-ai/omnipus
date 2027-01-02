// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// RemovalCleanup deletes what a server leaves behind once its removal is
// saved: first its stored secrets, then, after the caller disconnected it, its
// download folder. What could not be done is remembered until Omnipus ends, so
// that a repeated removal can finish it.
type RemovalCleanup struct {
	DataFolder string
	ConfigPath string
	Name       string
	// LockSettings takes the lock that every save of the settings holds. Nil
	// takes none.
	LockSettings func() (unlock func())
	DeleteSecret func(ref string) error
	// Exists reports whether a server of this name is configured now.
	Exists func() bool
}

// owedCleanup is what is still to be done for one removed server.
type owedCleanup struct {
	secrets    map[string]string // see DeleteSecrets
	disconnect bool
	downloads  bool
}

func (o owedCleanup) any() bool { return len(o.secrets) > 0 || o.disconnect || o.downloads }

var (
	owedCleanupsMu sync.Mutex
	owedCleanups   = make(map[[2]string]owedCleanup)
)

func (c RemovalCleanup) updateOwed(change func(*owedCleanup)) {
	key := [2]string{filepath.Clean(c.DataFolder), c.Name}
	owedCleanupsMu.Lock()
	defer owedCleanupsMu.Unlock()
	owed := owedCleanups[key]
	change(&owed)
	if !owed.any() {
		delete(owedCleanups, key)
		return
	}
	owedCleanups[key] = owed
}

// Unfinished reports whether an earlier clean-up of this server left something.
func (c RemovalCleanup) Unfinished() (unfinished bool) {
	c.updateOwed(func(owed *owedCleanup) { unfinished = owed.any() })
	return unfinished
}

// Disconnected records how the caller's disconnect of the server went and
// returns err.
func (c RemovalCleanup) Disconnected(err error) error {
	c.updateOwed(func(owed *owedCleanup) { owed.disconnect = err != nil })
	return err
}

// DeleteSecrets deletes the stored secrets named by the keys of refs, and those
// an earlier clean-up of this server left. A value says what the secret is
// for ("env" or "header"). It returns the ones that could not be deleted.
//
// A secret stays when the stored settings still name it: a server added again
// under this name uses the same names, and two servers can share one. The
// settings are locked from that check until it is recorded what is left, and
// for nothing else. When they cannot be read, nothing is deleted.
func (c RemovalCleanup) DeleteSecrets(refs map[string]string) (left map[string]string, err error) {
	if c.LockSettings != nil {
		unlock := c.LockSettings()
		defer unlock()
	}
	all := maps.Clone(refs)
	c.updateOwed(func(owed *owedCleanup) {
		if all == nil {
			all = make(map[string]string, len(owed.secrets))
		}
		maps.Copy(all, owed.secrets)
	})
	if len(all) == 0 {
		return all, nil
	}
	left, err = c.deleteUnusedSecrets(all)
	// Another removal can have left secrets of its own in the meantime.
	c.updateOwed(func(owed *owedCleanup) {
		still := maps.Clone(left)
		for ref, kind := range owed.secrets {
			if _, handled := all[ref]; !handled {
				still[ref] = kind
			}
		}
		owed.secrets = still
	})
	return left, err
}

func (c RemovalCleanup) deleteUnusedSecrets(refs map[string]string) (left map[string]string, err error) {
	used, err := StoredSecretNames(c.ConfigPath)
	if err != nil {
		return refs, fmt.Errorf("find out which stored secrets are still used: %w", err)
	}
	left = make(map[string]string)
	var failed []error
	for ref, kind := range refs {
		if slices.Contains(used, strings.TrimSpace(ref)) {
			continue
		}
		err := c.DeleteSecret(ref)
		var missing *credentials.NotFoundError
		// A secret of a connected program is not the server's to delete.
		if err == nil || errors.As(err, &missing) || errors.Is(err, credentials.ErrProgramOwned) {
			continue
		}
		left[ref] = kind
		failed = append(failed, fmt.Errorf("delete stored secret %q: %w", ref, err))
	}
	return left, errors.Join(failed...)
}

// StoredSecretNames lists the stored secrets that the settings in configPath
// name.
func StoredSecretNames(configPath string) ([]string, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	cfg, err := config.DecodeConfigView(configPath, raw)
	if err != nil {
		return nil, err
	}
	return credentials.ReferencedNames(cfg)
}

// DeleteDownloads deletes the download folder as RemoveServerCache does.
func (c RemovalCleanup) DeleteDownloads(ctx context.Context) error {
	err := RemoveServerCache(ctx, c.DataFolder, c.Name, c.Exists)
	c.updateOwed(func(owed *owedCleanup) { owed.downloads = err != nil })
	return err
}
