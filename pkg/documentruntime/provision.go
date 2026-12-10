package documentruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
)

var provisionMu sync.Mutex

// ProvisionFirstParty materializes the compiled probe, knowledge and helper
// files before external dependencies exist. It publishes an intentionally
// probeable manifest whose fixed paths are the contract Admin must satisfy.
// A worker invoking the probe before setup receives a structured non-zero
// missing-component result rather than falling through to host tooling.
//
// With a packaged runtime selected (layout.Packaged non-zero, P8 §3.4) the
// manifest names the component's verified interpreter, records its trust,
// root and fingerprint, and names no Node (Q1=A: none is shipped). An
// existing manifest is kept only when it already describes exactly this
// identity and its recorded probe assets are the embedded ones; a changed
// component fingerprint, a packaged/unpackaged switch or an older probe
// re-provisions (T-RT-6). Unpackaged before and after, a finalized
// manifest's interpreter paths survive (keepUnpackagedPaths). A manifest that matches but whose files on disk
// no longer match their recorded checksums is an error, never silently
// rewritten.
func ProvisionFirstParty(layout Layout) (Manifest, error) {
	provisionMu.Lock()
	defer provisionMu.Unlock()
	if err := os.MkdirAll(layout.Cache, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("create document worker cache: %w", err)
	}
	manifest := desiredManifest(layout)
	if data, readErr := os.ReadFile(layout.Manifest); readErr == nil {
		var existing Manifest
		if err := json.Unmarshal(data, &existing); err != nil {
			return Manifest{}, err
		}
		if existing.Revision != ManifestRevision {
			return Manifest{}, fmt.Errorf("document manifest revision mismatch: %s", existing.Revision)
		}
		keepUnpackagedPaths(&manifest, existing)
		current, err := existingIsCurrent(existing, manifest)
		if err != nil {
			return Manifest{}, err
		}
		if current {
			if err := VerifyAssets(layout.Prefix, existing.Assets); err != nil {
				return Manifest{}, err
			}
			return existing, nil
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return Manifest{}, readErr
	}
	// Skills spec r15 §11: no skill copy lives under the prefix any more —
	// document skills run from the registry folder. The asset list is the
	// first-party files the prefix holds: the compiled probe.
	if err := installProbeFiles(layout, manifest.Revision); err != nil {
		return Manifest{}, err
	}
	assets, err := inventoryTree(layout.Prefix, probeDir(layout))
	if err != nil {
		return Manifest{}, err
	}
	manifest.Assets = assets
	if err := writeManifest(layout, manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// desiredManifest is the manifest this layout must publish, without assets.
func desiredManifest(layout Layout) Manifest {
	manifest := Manifest{
		Revision:  ManifestRevision,
		Python:    filepath.Join(layout.Bin, "python"),
		Node:      filepath.Join(layout.Bin, "node"),
		Platforms: []string{"darwin", "linux", "windows"},
		PythonRequirements: []Requirement{
			{Import: "docx", Distribution: "python-docx", Version: "1.2.0"},
			{Import: "openpyxl", Version: "3.1.5"},
			{Import: "pptx", Distribution: "python-pptx", Version: "1.0.2"},
			{Import: "reportlab", Version: "5.0.1"},
			{Import: "pypdf", Version: "6.19.0"},
		},
	}
	if p := layout.Packaged; !p.IsZero() {
		manifest.Python = p.Python
		manifest.Node = ""
		manifest.PythonTrust = "packaged"
		manifest.PythonRoot = p.Root
		manifest.PackagedFingerprint = p.Fingerprint
	}
	return manifest
}

// keepUnpackagedPaths keeps today's behaviour for a manifest that is
// unpackaged before and after (AD-3): interpreter paths a finalized manifest
// records are preserved, also across a probe refresh. Only a packaged
// identity — selected, changed or removed — replaces Python and Node.
func keepUnpackagedPaths(want *Manifest, existing Manifest) {
	if want.PythonTrust != "" || existing.PythonTrust != "" || existing.Python == "" {
		return
	}
	want.Python, want.Node = existing.Python, existing.Node
}

// existingIsCurrent reports whether a same-revision manifest already
// describes want's interpreter identity and records every embedded probe
// file with its embedded checksum. A matching revision without checksummed
// assets is incomplete cache state, not completed first-party provisioning:
// it is rebuilt.
func existingIsCurrent(existing, want Manifest) (bool, error) {
	if len(existing.Assets) == 0 {
		return false, nil
	}
	if existing.Python != want.Python || existing.Node != want.Node ||
		existing.PythonTrust != want.PythonTrust || existing.PythonRoot != want.PythonRoot ||
		existing.PackagedFingerprint != want.PackagedFingerprint {
		return false, nil
	}
	embedded, err := embeddedProbeAssets()
	if err != nil {
		return false, err
	}
	for _, asset := range embedded {
		if !slices.Contains(existing.Assets, asset) {
			return false, nil
		}
	}
	return true, nil
}

// embeddedProbeAssets is the asset list the compiled-in probe would record,
// sorted by path like every published manifest.
func embeddedProbeAssets() ([]Asset, error) {
	const dir = "probe/omnipus_document_probe"
	entries, err := fs.ReadDir(probeFiles, dir)
	if err != nil {
		return nil, fmt.Errorf("read embedded document probe: %w", err)
	}
	assets := make([]Asset, 0, len(entries))
	for _, entry := range entries {
		data, err := probeFiles.ReadFile(dir + "/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read embedded document probe: %w", err)
		}
		sum := sha256.Sum256(data)
		assets = append(assets, Asset{Path: "lib/python/omnipus_document_probe/" + entry.Name(), SHA256: hex.EncodeToString(sum[:])})
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	return assets, nil
}

func inventoryTree(prefix, root string) ([]Asset, error) {
	var assets []Asset
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, err := filepath.Rel(prefix, path)
		if err != nil {
			return err
		}
		assets = append(assets, Asset{Path: filepath.ToSlash(rel), SHA256: hex.EncodeToString(sum[:])})
		return nil
	})
	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	return assets, err
}
