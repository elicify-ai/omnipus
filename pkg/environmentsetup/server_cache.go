// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// ServerCache is where a connected (MCP) server started with npx or uvx keeps
// what it downloads. All paths are absolute and lie below the data folder.
type ServerCache struct {
	NPM      string
	UV       string
	UVTools  string
	UVPython string
}

// maxServerNameInFolder bounds the readable part of a cache folder's name.
const maxServerNameInFolder = 40

// serverCacheRel names the cache folder of the server called name, relative to
// the data root. The hash of the exact name gives two servers different folders
// when their names look the same after cleaning or differ only in case; the
// cleaned part is there for people.
func serverCacheRel(name string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, name)
	if len(clean) > maxServerNameInFolder {
		clean = clean[:maxServerNameInFolder]
	}
	sum := sha256.Sum256([]byte(name))
	return fspolicy.ServerCacheRoot + "/" + clean + "-" + hex.EncodeToString(sum[:8])
}

// EnsureServerCache creates the cache folders of the connected server called
// name, readable by the owner only, and returns their paths. The data root is
// created when it is missing. Like EnsureDocumentCache it follows no symlink
// below the data root: a symlink or a file in the way is an error.
func EnsureServerCache(appDataRoot, name string) (ServerCache, error) {
	if err := os.MkdirAll(appDataRoot, 0o700); err != nil {
		return ServerCache{}, fmt.Errorf("create data root: %w", err)
	}
	realData, err := resolveExistingDir("data root", appDataRoot)
	if err != nil {
		return ServerCache{}, err
	}
	root, err := openConfinedRoot("data root", realData)
	if err != nil {
		return ServerCache{}, err
	}
	defer root.Close()

	own := serverCacheRel(name)
	rels := []string{fspolicy.ServerCacheRoot, own, own + "/npm", own + "/uv", own + "/uv-tools", own + "/uv-python"}
	for _, rel := range rels {
		if err := mkdirPlain(root, "server cache", rel); err != nil {
			return ServerCache{}, err
		}
		if err := ownerOnly(root, rel); err != nil {
			return ServerCache{}, fmt.Errorf("create server cache: %w", err)
		}
	}
	abs := func(rel string) string { return filepath.Join(realData, filepath.FromSlash(rel)) }
	return ServerCache{NPM: abs(rels[2]), UV: abs(rels[3]), UVTools: abs(rels[4]), UVPython: abs(rels[5])}, nil
}

// ownerOnly takes all rights on the folder rel away from everybody but its
// owner. rel must be a real folder.
func ownerOnly(root *os.Root, rel string) error {
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if err := requirePlainDir(rel, info); err != nil {
		return err
	}
	if info.Mode().Perm() == fs.FileMode(0o700) {
		return nil
	}
	return root.Chmod(rel, 0o700)
}

// RemoveServerCache removes the cache folder of the connected server called
// name, with everything below it. A folder that was never created is not an
// error. A symlink on the way is refused; a symlink in place of the folder is
// removed as a link and never followed.
func RemoveServerCache(appDataRoot, name string) error {
	realData, err := resolveExistingDir("data root", appDataRoot)
	if err != nil {
		if fsErrorIsNotExist(err) {
			return nil
		}
		return err
	}
	root, err := openConfinedRoot("data root", realData)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := removePlain(root, serverCacheRel(name)); err != nil {
		return fmt.Errorf("remove server cache: %w", err)
	}
	return nil
}

// ClearServerInstall removes what npx installed for the connected server called
// name and reports whether there was anything. The downloaded packages stay, so
// the next start does not load them again. Links are treated as in
// RemoveServerCache.
func ClearServerInstall(appDataRoot, name string) (bool, error) {
	realData, err := resolveExistingDir("data root", appDataRoot)
	if err != nil {
		return false, err
	}
	root, err := openConfinedRoot("data root", realData)
	if err != nil {
		return false, err
	}
	defer root.Close()
	rel := serverCacheRel(name) + "/npm/_npx"
	if present, err := plainParents(root, rel); err != nil || !present {
		return false, err
	}
	if _, err := root.Lstat(rel); err != nil {
		if fsErrorIsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("clear server install: %w", err)
	}
	if err := root.RemoveAll(rel); err != nil {
		return false, fmt.Errorf("clear server install: %w", err)
	}
	return true, nil
}
