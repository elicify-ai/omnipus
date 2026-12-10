// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_stage.go: the upload's disk side (epic #1094 large files
// LJ-13, DLJ-6, DLJ-20, A5): the data folder's one disk ledger and the
// staged package's checked payload (omnpkg.StageUpload unpacked it into the
// staging folder's payload/).

package gateway

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// packageLedgers holds one omnpkg.DiskLedger per data folder for the life of
// the process (DLJ-20: one ledger, one mutex per folder), shared by every
// restAPI on that folder.
var packageLedgers = struct {
	sync.Mutex
	byDir map[string]*omnpkg.DiskLedger // absolute data folder -> ledger
}{byDir: map[string]*omnpkg.DiskLedger{}}

// packageLedger returns the disk ledger of this gateway's data folder.
func (a *restAPI) packageLedger() *omnpkg.DiskLedger {
	key := filepath.Clean(a.homePath)
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	packageLedgers.Lock()
	defer packageLedgers.Unlock()
	l, ok := packageLedgers.byDir[key]
	if !ok {
		l = omnpkg.NewDiskLedger(a.homePath)
		packageLedgers.byDir[key] = l
	}
	return l
}

// openStagedPayload reads the staged package's manifest (bounded; StageUpload
// already ran every check on it) and opens the checked payload source over
// the staging folder's payload/ (DLJ-18: every read re-hashes). The caller
// closes the source.
func openStagedPayload(dir string) (*omnpkg.Manifest, *omnpkg.DiskPayloadSource, error) {
	f, err := os.Open(filepath.Join(dir, omnpkg.StagedPackageName))
	if err != nil {
		return nil, nil, fmt.Errorf("open staged package: %w", err)
	}
	defer f.Close()
	m, err := omnpkg.ReadManifest(f)
	if err != nil {
		return nil, nil, err
	}
	src, err := omnpkg.OpenDiskPayload(filepath.Join(dir, omnpkg.StagedPayloadDir), m)
	if err != nil {
		return nil, nil, err
	}
	return m, src, nil
}

// stagedAgentFiles reads every agent element's files through src (each at
// most the agent file cap, checked at upload; a changed file is
// payload_changed). The landed agent path plans from these bytes.
func stagedAgentFiles(m *omnpkg.Manifest, src *omnpkg.DiskPayloadSource) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, el := range omnpkg.AgentElements(m) {
		for _, name := range el.Files {
			r, err := src.Open(name)
			if err != nil {
				return nil, err
			}
			body, err := io.ReadAll(r)
			if cerr := r.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return nil, err
			}
			out[name] = body
		}
	}
	return out, nil
}
