package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// registryFile is the persisted form of FileMediaStore. Only fields needed
// to make ResolveWithMeta and ReleaseAll work after a restart are stored —
// path-state refcount and other in-memory bookkeeping is rebuilt on load.
type registryFile struct {
	Version int                       `json:"version"`
	Entries map[string]registryRecord `json:"entries"`
}

type registryRecord struct {
	Path          string    `json:"path"`
	Filename      string    `json:"filename,omitempty"`
	ContentType   string    `json:"content_type,omitempty"`
	Source        string    `json:"source,omitempty"`
	CleanupPolicy string    `json:"cleanup_policy,omitempty"`
	Scope         string    `json:"scope,omitempty"`
	StoredAt      time.Time `json:"stored_at"`
}

const registryVersion = 1

// writeRegistryFile replaces registry.json atomically. It is a package variable
// only so a test can park one save between its snapshot and its write, to prove
// saves on one store reach disk in snapshot order
// (TestSaveRegistry_LaterSaveNeverOverwrittenByEarlierSnapshot). Production code
// never reassigns it.
var writeRegistryFile = fileutil.WriteFileAtomic

// registryPath returns the on-disk path for a persisted registry written
// under mediaDir (the value TempDir() resolves to). Empty mediaDir means
// persistence is disabled. Callers keep a store's path: each FileMediaStore
// captures its own once at construction (#879) instead of re-resolving
// OMNIPUS_HOME when a debounced save happens to fire.
func registryPath(mediaDir string) string {
	if mediaDir == "" {
		return ""
	}
	return filepath.Join(mediaDir, "registry.json")
}

// SaveRegistry serializes the current ref → path/meta mapping to disk so a
// subsequent process can resolve refs that outlived their original
// in-memory store. Best-effort: failures are logged but do not block
// callers.
//
// Saves on one store are serialized by registryMu, and the snapshot is taken
// inside that critical section, so a save that starts later always writes a
// snapshot at least as new as any earlier save's: an older snapshot can never
// replace a newer one on disk. The file is replaced through
// fileutil.WriteFileAtomic (uniquely named temp file, fsync, rename), so
// writers registryMu does not cover — a second store in this process, or
// another process sharing the same OMNIPUS_HOME — can never interleave bytes
// into registry.json; the last complete snapshot renamed into place wins.
// (A fixed "registry.json.tmp" shared by concurrent saves is what produced
// "invalid character 'e' after top-level value" on load.)
//
// A store retired by HandoverTo never writes: its successor owns the file.
//
// Lock order is registryMu, then s.mu. Must not be called while holding
// s.mu: the snapshot takes s.mu.RLock.
func (s *FileMediaStore) SaveRegistry() {
	s.registryMu.Lock()
	defer s.registryMu.Unlock()

	if s.retired {
		// HandoverTo moved this store's state to its successor, which now owns
		// registry.json; this store's snapshot is stale by definition.
		return
	}

	path := s.registryFilePath
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		logger.WarnCF("media", "registry: mkdir failed",
			map[string]any{"path": path, "error": err.Error()})
		return
	}

	s.mu.RLock()
	rf := registryFile{
		Version: registryVersion,
		Entries: make(map[string]registryRecord, len(s.refs)),
	}
	for ref, entry := range s.refs {
		rec := registryRecord{
			Path:          entry.path,
			Filename:      entry.meta.Filename,
			ContentType:   entry.meta.ContentType,
			Source:        entry.meta.Source,
			CleanupPolicy: string(entry.meta.CleanupPolicy),
			Scope:         s.refToScope[ref],
			StoredAt:      entry.storedAt,
		}
		rf.Entries[ref] = rec
	}
	for ref, failed := range s.failedRefs {
		rf.Entries[ref] = failed.rec
	}
	s.mu.RUnlock()

	data, err := json.Marshal(rf)
	if err != nil {
		logger.WarnCF("media", "registry: marshal failed",
			map[string]any{"error": err.Error()})
		return
	}

	if err := writeRegistryFile(path, data, 0o600); err != nil {
		logger.WarnCF("media", "registry: write failed",
			map[string]any{"path": path, "error": err.Error()})
	}
}

// LoadRegistry reads the persisted registry from disk and seeds the
// in-memory maps. Returns nil silently when the file does not exist
// (fresh install). Entries whose underlying file does not exist are dropped
// so stale refs don't accumulate forever. An entry whose file cannot be
// inspected for any other reason (permission, I/O) is not treated as missing:
// it is kept with its cause (failedRefs), so resolving that ref returns the
// cause and SaveRegistry keeps the row, every other entry still loads, and
// the returned error wraps every such cause.
func (s *FileMediaStore) LoadRegistry() error {
	path := s.registryFilePath
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("media registry: read %s: %w", path, err)
	}
	var rf registryFile
	if err := json.Unmarshal(data, &rf); err != nil {
		return fmt.Errorf("media registry: parse %s: %w", path, err)
	}
	if rf.Version != registryVersion {
		logger.WarnCF("media", "registry: unknown version, ignoring",
			map[string]any{"version": rf.Version, "expected": registryVersion})
		return nil
	}

	loaded := 0
	dropped := 0
	var inspectErrs []error

	s.mu.Lock()
	defer s.mu.Unlock()
	for ref, rec := range rf.Entries {
		if _, err := os.Stat(rec.Path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				dropped++
				continue
			}
			if s.failedRefs == nil {
				s.failedRefs = make(map[string]failedRegistryRef)
			}
			s.failedRefs[ref] = failedRegistryRef{rec: rec, err: err}
			inspectErrs = append(inspectErrs, fmt.Errorf("inspect %s: %w", ref, err))
			logger.WarnCF("media", "registry: registered file could not be inspected; its ref fails until a restart after the cause is fixed",
				map[string]any{"ref": ref, "path": rec.Path, "error": err.Error()})
			continue
		}
		policy := CleanupPolicy(rec.CleanupPolicy)
		s.refs[ref] = mediaEntry{
			path: rec.Path,
			meta: MediaMeta{
				Filename:      rec.Filename,
				ContentType:   rec.ContentType,
				Source:        rec.Source,
				CleanupPolicy: normalizeCleanupPolicy(policy),
			},
			storedAt: rec.StoredAt,
		}
		s.refToPath[ref] = rec.Path
		if rec.Scope != "" {
			s.refToScope[ref] = rec.Scope
			if s.scopeToRefs[rec.Scope] == nil {
				s.scopeToRefs[rec.Scope] = make(map[string]struct{})
			}
			s.scopeToRefs[rec.Scope][ref] = struct{}{}
		}
		ps := s.pathStates[rec.Path]
		ps.refCount++
		if rec.CleanupPolicy == string(CleanupPolicyDeleteOnCleanup) && ps.refCount == 1 {
			ps.deleteEligible = true
		}
		s.pathStates[rec.Path] = ps
		loaded++
	}

	// Warn, not info (#1439 step 1): this line is the only place that counts
	// refs the registry DROPPED because their files are gone — the exact
	// counter a "media ref not found" investigation needs, and invisible at
	// the default log level while it was info.
	logger.WarnCF("media", "registry: loaded",
		map[string]any{"loaded": loaded, "dropped_missing": dropped, "failed_inspect": len(inspectErrs), "path": path})
	if len(inspectErrs) > 0 {
		return fmt.Errorf("media registry: %d registered file(s) could not be inspected: %w", len(inspectErrs), errors.Join(inspectErrs...))
	}
	return nil
}
