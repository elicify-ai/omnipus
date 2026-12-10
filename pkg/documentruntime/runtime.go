package documentruntime

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

const ManifestRevision = "9a72262121d67efd465dc1a2575a642f81a6b685"
const FinalizeCommand = "omnipus-document-runtime finalize"

var (
	revisionPattern = regexp.MustCompile(`^[a-f0-9]{40,64}$`)
	workerIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:[-_.][a-z0-9]+)*$`)
)

//go:embed probe/omnipus_document_probe/*.py
var probeFiles embed.FS

type Requirement struct {
	Import       string `json:"import"`
	Distribution string `json:"distribution,omitempty"`
	Version      string `json:"version"`
}
type Asset struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Revision           string        `json:"revision"`
	Python             string        `json:"python"`
	Node               string        `json:"node"`
	PythonRequirements []Requirement `json:"python_requirements"`
	Assets             []Asset       `json:"assets"`
	Platforms          []string      `json:"platforms"`
	// PythonTrust is "packaged" when Python names the verified interpreter of
	// the installed "documents" release component, empty otherwise (P8 §7.1).
	PythonTrust string `json:"python_trust,omitempty"`
	// PythonRoot is the verified real path of the packaged component root
	// (= Layout.Packaged.Root); empty when PythonTrust is empty.
	PythonRoot string `json:"python_root,omitempty"`
	// PackagedFingerprint is the component manifest's file_list_sha256
	// (= Layout.Packaged.Fingerprint); empty when PythonTrust is empty.
	PackagedFingerprint string `json:"packaged_fingerprint,omitempty"`
}

// PackagedRuntime is the verified identity of the installed "documents"
// release component. The zero value means "no packaged runtime" (missing
// component, refused component, or a source build).
type PackagedRuntime struct {
	Root        string // verified real path of the component root
	Bin         string // verified real path of Root/bin
	Python      string // verified real path of the interpreter (component.Component.Executable)
	Fingerprint string // the component manifest's file_list_sha256
}

// IsZero reports whether no packaged runtime is selected.
func (p PackagedRuntime) IsZero() bool { return p.Root == "" }

// Layout is the document runtime's folder layout. It stays a comparable value
// type with no pointers, so copies share nothing. ResolveLayout returns
// Packaged as zero; the caller sets it from the verified component (P8 §7.1).
type Layout struct {
	Prefix, Bin, Lib, Manifest, Cache string
	Packaged                          PackagedRuntime // zero = none
	// PackagedRefusal is the person-readable reason an INSTALLED packaged
	// runtime was rejected at start (damaged, unsafe, after-start,
	// outside-own, or an agent can write it). Empty when Packaged is
	// selected or no component is installed. The bash and setup tools repeat
	// it in their results (P8 §3.2), so a rejected installation never looks
	// like a missing one.
	PackagedRefusal string
}

func ResolveLayout(dataRoot, revision, workerID string) (Layout, error) {
	if !filepath.IsAbs(dataRoot) {
		return Layout{}, errors.New("document data root must be absolute")
	}
	if !revisionPattern.MatchString(revision) {
		return Layout{}, errors.New("document manifest revision must be an immutable lowercase hex digest")
	}
	if len(workerID) == 0 || len(workerID) > 128 || !workerIDPattern.MatchString(workerID) {
		return Layout{}, errors.New("document worker ID must be a bounded path-safe identifier")
	}
	prefix := filepath.Join(filepath.Clean(dataRoot), "toolchains", "documents", revision)
	return Layout{Prefix: prefix, Bin: filepath.Join(prefix, "bin"), Lib: filepath.Join(prefix, "lib"), Manifest: filepath.Join(prefix, "manifest.json"), Cache: filepath.Join(filepath.Clean(dataRoot), "cache", "documents", workerID)}, nil
}

func WorkerSandboxRules(layout Layout) (readExec []string, writable []string) {
	return []string{layout.Prefix}, []string{layout.Cache}
}

func ChildEnvironment(base []string, layout Layout) []string {
	out := make([]string, 0, max(len(base), 6))
	for _, kv := range base {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if strings.Contains(upper, "KEY") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "CREDENTIAL") || strings.Contains(upper, "PASSWORD") {
			continue
		}
		switch upper {
		case "PATH", "PYTHONPATH", "NODE_PATH", "XDG_CACHE_HOME", "HOME", "TMPDIR", "OSL_SOCKET_PATH", "LANG", "LC_ALL":
			continue
		}
		out = append(out, kv)
	}
	// A selected packaged runtime (P8 §3.4) puts its verified interpreter
	// folder before both the managed prefix and the host PATH.
	pathValue := layout.Bin
	if !layout.Packaged.IsZero() {
		pathValue = layout.Packaged.Bin + string(os.PathListSeparator) + layout.Bin
	}
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
			pathValue += string(os.PathListSeparator) + strings.TrimPrefix(kv, kv[:5])
			break
		}
	}
	return append(out, "PATH="+pathValue, "PYTHONPATH="+filepath.Join(layout.Lib, "python"), "NODE_PATH="+filepath.Join(layout.Lib, "node_modules"), "XDG_CACHE_HOME="+layout.Cache, "HOME="+layout.Cache, "TMPDIR="+layout.Cache, "OSL_SOCKET_PATH=.")
}

func InstallProbe(layout Layout, manifest Manifest) error {
	if err := installProbeFiles(layout, manifest.Revision); err != nil {
		return err
	}
	return writeManifest(layout, manifest)
}

// probeDir is the folder the compiled probe is installed into.
func probeDir(layout Layout) string {
	return filepath.Join(layout.Lib, "python", "omnipus_document_probe")
}

// installProbeFiles creates the layout's folders and writes the compiled
// probe into probeDir.
func installProbeFiles(layout Layout, revision string) error {
	if layout.Prefix == "" || !filepath.IsAbs(layout.Prefix) {
		return errors.New("document prefix must be absolute")
	}
	if revision != filepath.Base(layout.Prefix) {
		return errors.New("manifest revision does not match prefix")
	}
	for _, dir := range []string{layout.Bin, filepath.Join(layout.Lib, "python"), filepath.Join(layout.Lib, "node_modules"), layout.Cache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	target := probeDir(layout)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	entries, _ := fs.ReadDir(probeFiles, "probe/omnipus_document_probe")
	for _, entry := range entries {
		data, err := probeFiles.ReadFile("probe/omnipus_document_probe/" + entry.Name())
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(target, entry.Name()), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// writeManifest publishes the manifest atomically, assets sorted by path.
func writeManifest(layout Layout, manifest Manifest) error {
	sort.Slice(manifest.Assets, func(i, j int) bool { return manifest.Assets[i].Path < manifest.Assets[j].Path })
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fileutil.WriteFileAtomic(layout.Manifest, data, 0o644)
}

// Ready is the registry-free readiness check behind the bash document layer
// (office-preview spec AD-3): the provisioned manifest must be readable,
// well-formed and belong to this layout's revision. Agents never run a
// converter, so no converter registry takes part in readiness.
func Ready(layout Layout) error {
	data, err := os.ReadFile(layout.Manifest)
	if err != nil {
		return fmt.Errorf("read document manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("parse document manifest: %w", err)
	}
	if manifest.Revision == "" || manifest.Revision != filepath.Base(layout.Prefix) {
		return errors.New("document manifest revision does not match its prefix")
	}
	return nil
}

var DocumentSkillIDs = []string{"elicify-office"}

func IsDocumentSkill(id string) bool {
	for _, candidate := range DocumentSkillIDs {
		if id == candidate {
			return true
		}
	}
	return false
}

func VerifyAssets(prefix string, assets []Asset) error {
	root, err := os.OpenRoot(prefix)
	if err != nil {
		return fmt.Errorf("open managed document prefix: %w", err)
	}
	defer root.Close()
	for _, asset := range assets {
		if filepath.IsAbs(asset.Path) || strings.HasPrefix(filepath.Clean(asset.Path), "..") {
			return fmt.Errorf("asset path escapes prefix: %s", asset.Path)
		}
		data, err := root.ReadFile(filepath.Clean(asset.Path))
		if err != nil {
			return fmt.Errorf("asset %s: %w", asset.Path, err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != asset.SHA256 {
			return fmt.Errorf("asset %s checksum mismatch", asset.Path)
		}
	}
	return nil
}

// ProbeArgv is the published readiness command (P8 H1 ruling D, founder
// Q28 A). It names no path: the probe finds the manifest from its own
// install location, so a retyped or piped variant carries nothing the shell
// guard refuses. -P keeps the working folder off the import path and -s
// skips the user site folder, so neither can shadow the installed probe.
// The bash tool's exact-string exemption matches only this argv.
func ProbeArgv(Layout) []string {
	return []string{"python", "-P", "-s", "-m", "omnipus_document_probe", "--format", "all"}
}
