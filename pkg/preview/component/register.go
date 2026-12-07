// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package component

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Platform returns the manifest platform string of the running build.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// RegisterOptions carries the operator CLI's inputs.
type RegisterOptions struct {
	Home     string
	Folder   string
	Operator string
	// WriteRoots is every agent write root known from configuration; a
	// folder overlapping one is refused (AD-4 writer exclusion).
	WriteRoots []WriteRoot
	// GOOS overrides the platform layout (tests); empty means runtime.GOOS.
	GOOS string
	// Program is the omnipus program file whose own folder (OwnFolder)
	// bounds Linux registration (office-preview spec §3.9 OF-3); empty
	// means the running program, resolved as NewResolver resolves it.
	Program string
	Now     func() time.Time
}

func (o RegisterOptions) goos() string {
	if o.GOOS != "" {
		return o.GOOS
	}
	return runtime.GOOS
}

func (o RegisterOptions) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// RegisterRenderer registers an unpacked renderer release folder (it carries
// its packaged manifest.json). Every fingerprint is re-computed; the
// registered manifest is written into the protected data directory.
func RegisterRenderer(opts RegisterOptions) (*Manifest, error) {
	program, err := registrationProgram(opts)
	if err != nil {
		return nil, err
	}
	// On Linux only a folder inside Omnipus's own folder is accepted,
	// checked before anything in it is looked at (§3.9 OF-3).
	if outsideErr := registrationOutsideOwn(KindPDFRenderer, opts.Folder, program, opts.goos()); outsideErr != nil {
		return nil, outsideErr
	}
	root, err := realDir(opts.Folder)
	if err != nil {
		return nil, err
	}
	if outsideErr := registeredRootOutsideOwn(KindPDFRenderer, opts.Folder, root, program, opts.goos()); outsideErr != nil {
		return nil, outsideErr
	}
	if overlap := FirstOverlap(root, opts.WriteRoots); overlap != nil {
		return nil, fmt.Errorf("pdf renderer folder is writable by an agent (%s); choose a folder no agent can write", overlap.Grant)
	}
	data, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if err != nil {
		return nil, fmt.Errorf("not an Omnipus PDF renderer release folder (no %s): %w", ManifestFile, err)
	}
	shipped, err := ParseManifest(data, KindPDFRenderer)
	if err != nil {
		return nil, fmt.Errorf("renderer release manifest: %w", err)
	}
	if shipped.Platform != opts.goos()+"-"+runtime.GOARCH && opts.GOOS == "" {
		return nil, fmt.Errorf("renderer is built for %s, this machine is %s", shipped.Platform, Platform())
	}
	for name, want := range shipped.Files {
		got, _, hashErr := HashFile(filepath.Join(root, filepath.FromSlash(name)))
		if hashErr != nil {
			return nil, fmt.Errorf("renderer file %s: %w", name, hashErr)
		}
		if got != want {
			return nil, fmt.Errorf("renderer file %s does not match its release manifest", name)
		}
	}
	m := *shipped
	m.Trust = TrustOperatorRegistered
	m.Root = root
	m.RegisteredBy = opts.Operator
	m.RegisteredAt = opts.now().UTC().Format(time.RFC3339)
	if err := writeRegistered(opts.Home, KindPDFRenderer, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func writeRegistered(home string, kind Kind, m *Manifest) error {
	if home == "" {
		return errors.New("omnipus home is unknown")
	}
	dir := RegisteredDir(home, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(filepath.Join(dir, ManifestFile), append(data, '\n'), 0o600)
}

// Unregister removes kind's registration. Removing a registration that does
// not exist is not an error.
func Unregister(home string, kind Kind) (bool, error) {
	dir := RegisteredDir(home, kind)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return true, os.RemoveAll(dir)
}

func realDir(folder string) (string, error) {
	if folder == "" {
		return "", errors.New("a folder is required")
	}
	abs, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", folder)
	}
	return resolved, nil
}
