// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// Layout beneath the data root for what belongs to ONE work folder (ADR-090
// environment-setup spec, ES-FR-03). Installed programs and the document
// cache live beside the work folder, never in it: the kernel sandbox can only
// grant, so a read-only folder inside the writable work folder would cost the
// shell the right to create files directly in that work folder.
//
//	toolchains/environment/local/<key>/env            installed programs
//	toolchains/environment/local/<key>/.install.lock  prefix lifetime lock
//	cache/documents/<key>                             document cache
//
// The lock sits beside env, OUTSIDE the installer-writable prefix, so a
// generic installer that clears and recreates its prefix cannot unlink the
// lock while it runs. All paths are data-root-relative and slash-separated.
const (
	localStoreRelative    = fspolicy.InstalledProgramsRoot
	documentCacheRelative = fspolicy.DocumentCacheRoot
	envSubdirName         = "env"
	externalKeyDir        = "external"
)

// WorkdirKey names the folder that holds what belongs to workDir. It is the
// ONLY place that computes this name from a work folder.
//
// A work folder inside the data root is keyed by its real path relative to
// the real data root, slash-separated ("workspaces/<id>/work",
// "agents/<id>"). Any other work folder is keyed "external/<lowercase hex
// sha256 of its real path>". A missing work folder, or one that is not a
// directory, is an error: there is no real path to name.
func WorkdirKey(appDataRoot, workDir string) (string, error) {
	realData, err := resolveExistingDir("data root", appDataRoot)
	if err != nil {
		return "", err
	}
	realWork, err := resolveExistingDir("work folder", workDir)
	if err != nil {
		return "", err
	}
	rel, relErr := filepath.Rel(realData, realWork)
	if relErr == nil && rel != "." && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel), nil
	}
	// Outside the data root (another drive included), or the data root
	// itself, which must never be keyed as the base folder.
	sum := sha256.Sum256([]byte(realWork))
	return externalKeyDir + "/" + hex.EncodeToString(sum[:]), nil
}

// realDataAndKey returns the real data root and the key of workDir in it.
func realDataAndKey(appDataRoot, workDir string) (realData, key string, err error) {
	if realData, err = resolveExistingDir("data root", appDataRoot); err != nil {
		return "", "", err
	}
	key, err = WorkdirKey(realData, workDir)
	return realData, key, err
}

// WorkspaceKey is the folder that the keys of all work folders of workspace id
// share, also when the workspace folder itself is already gone.
func WorkspaceKey(id string) string { return "workspaces/" + id }

// AgentKey is the key of agent id's own folder, also when it is already gone.
func AgentKey(id string) string { return "agents/" + id }

// InstalledProgramsRel is the folder of the programs installed for the work
// folder with this key, relative to the data root and slash-separated.
func InstalledProgramsRel(key string) string {
	return localStoreRelative + "/" + key + "/" + envSubdirName
}

// WorkFolderPlaces are the absolute, real locations that belong to one work
// folder. They are names only: nothing here says that they exist.
type WorkFolderPlaces struct {
	Env           string // installed programs: a turn reads and runs them
	Cache         string // inside Env, writable for a turn
	Tmp           string // inside Env, writable for a turn
	DocumentCache string // writable for a turn
}

// WorkdirPlaces resolves the places of workDir. It creates nothing.
func WorkdirPlaces(appDataRoot, workDir string) (WorkFolderPlaces, error) {
	realData, key, err := realDataAndKey(appDataRoot, workDir)
	if err != nil {
		return WorkFolderPlaces{}, err
	}
	return placesForKey(realData, key), nil
}

func placesForKey(realData, key string) WorkFolderPlaces {
	env := filepath.Join(realData, filepath.FromSlash(InstalledProgramsRel(key)))
	return WorkFolderPlaces{
		Env:           env,
		Cache:         filepath.Join(env, cacheSubdirName),
		Tmp:           filepath.Join(env, tmpSubdirName),
		DocumentCache: filepath.Join(realData, filepath.FromSlash(documentCacheRelative), filepath.FromSlash(key)),
	}
}

// EnsureBaseFolders creates the two folders that hold every work folder's
// places. It runs at start, before any agent does, so that the sandbox rules
// of every child find both folders in place.
func EnsureBaseFolders(appDataRoot string) error {
	realData, err := resolveExistingDir("data root", appDataRoot)
	if err != nil {
		return err
	}
	root, err := openConfinedRoot("data root", realData)
	if err != nil {
		return err
	}
	defer root.Close()
	return errors.Join(
		mkdirPlain(root, "folder for installed programs", localStoreRelative),
		mkdirPlain(root, "folder for document caches", documentCacheRelative),
	)
}

// EnsureDocumentCache creates workDir's document cache and returns its path.
// The caller grants read and write on exactly this folder, so no symlink is
// followed on the way: a symlink (or a file) at any step below the data root
// is refused, also when it points elsewhere inside the data root.
func EnsureDocumentCache(appDataRoot, workDir string) (string, error) {
	realData, key, err := realDataAndKey(appDataRoot, workDir)
	if err != nil {
		return "", err
	}
	root, err := openConfinedRoot("data root", realData)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := mkdirPlain(root, "document cache", documentCacheRelative+"/"+key); err != nil {
		return "", err
	}
	return placesForKey(realData, key).DocumentCache, nil
}

// ErrPlacesRemain marks an error after which installed programs or a document
// cache are still there.
var ErrPlacesRemain = errors.New("installed programs or document cache remain")

// RemoveWorkdirPlaces removes the program folder and the document cache kept
// for key, with everything below them. key is a WorkdirKey, or the folder all
// keys of one owner share ("workspaces/<id>"), and may name a work folder
// that is already gone. Places that were never created are not an error.
//
// A key that does not name one owner's folder (empty, a whole class such as
// "workspaces", an absolute or ".." path) is refused, so the two base folders
// can never be left or removed. Removal runs through a handle confined to the
// data root and refuses a symlink on the way. Both removals are always tried;
// every failure is returned, names its folder and wraps ErrPlacesRemain.
//
// While an installation runs into one of the program folders, none of them is
// removed and the error also wraps ErrInstallRunning. A workspace's work folder
// must be removed before its places: an installation that starts meanwhile
// then finds it gone (confirmInstallTarget). An agent's own folder stays.
func RemoveWorkdirPlaces(appDataRoot, key string) error {
	if err := removeWorkdirPlaces(appDataRoot, key); err != nil {
		return fmt.Errorf("%w: %w", ErrPlacesRemain, err)
	}
	return nil
}

func removeWorkdirPlaces(appDataRoot, key string) error {
	if err := validateRemovableKey(key); err != nil {
		return err
	}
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
	var errs []error
	for _, base := range []string{localStoreRelative, documentCacheRelative} {
		rel, remove := base+"/"+key, removePlain
		if base == localStoreRelative {
			remove = removeUnused
		}
		if err := remove(root, rel); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w (first left over: %s)",
				filepath.Join(realData, filepath.FromSlash(rel)), err,
				filepath.Join(realData, filepath.FromSlash(firstLeftOver(root, rel)))))
		}
	}
	return errors.Join(errs...)
}

// RemainingWorkdirPlaces returns those of key's two folders that still exist,
// so a delete can prove that RemoveWorkdirPlaces left nothing.
func RemainingWorkdirPlaces(appDataRoot, key string) ([]string, error) {
	if err := validateRemovableKey(key); err != nil {
		return nil, err
	}
	var left []string
	for _, base := range []string{localStoreRelative, documentCacheRelative} {
		full := filepath.Join(appDataRoot, filepath.FromSlash(base), filepath.FromSlash(key))
		if _, err := os.Lstat(full); err == nil {
			left = append(left, full)
		} else if !fsErrorIsNotExist(err) {
			return nil, err
		}
	}
	return left, nil
}

// firstLeftOver names the first deepest entry still below rel after a failed
// removal: os.Root.RemoveAll reports only the path it was given.
func firstLeftOver(root *os.Root, rel string) string {
	for {
		entries, err := fs.ReadDir(root.FS(), rel)
		if err != nil || len(entries) == 0 {
			return rel
		}
		rel += "/" + entries[0].Name()
		if !entries[0].IsDir() {
			return rel
		}
	}
}

// validateRemovableKey accepts only a key that names one owner's folder.
func validateRemovableKey(key string) error {
	if !strings.Contains(key, "/") || path.Clean(key) != key ||
		!filepath.IsLocal(filepath.FromSlash(key)) || strings.ContainsAny(key, "\\\x00") {
		return fmt.Errorf("environmentsetup: refusing to remove %q: it does not name the folders of one work folder", key)
	}
	return nil
}

// removeUnused is removePlain for program folders, with the install locks below
// rel held. It never waits: when one of them is taken, nothing is removed.
func removeUnused(root *os.Root, rel string) error {
	present, err := plainParents(root, rel)
	if err != nil || !present {
		return err
	}
	info, err := root.Lstat(rel)
	if fsErrorIsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return removePlain(root, rel)
	}
	var held []*installLock
	defer func() {
		for _, lock := range held {
			lock.release()
		}
	}()
	err = fs.WalkDir(root.FS(), rel, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if fsErrorIsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			if name != rel && entry.Name() == envSubdirName {
				return fs.SkipDir // installed programs; the lock lies beside them
			}
			return nil
		}
		if entry.Name() != installLockName {
			return nil
		}
		lock, lockErr := acquireInstallLock(root, name)
		if lockErr != nil {
			return lockErr
		}
		held = append(held, lock)
		return nil
	})
	if err != nil {
		return err
	}
	return removePlain(root, rel)
}

// removeEmptyKeyFolder removes the lock file of key and then the key's folders,
// up to the one of its owner ("workspaces/<id>"), as far as they are empty.
func removeEmptyKeyFolder(root *os.Root, key string) error {
	if err := root.Remove(localStoreRelative + "/" + key + "/" + installLockName); err != nil && !fsErrorIsNotExist(err) {
		return err
	}
	for dir := key; strings.Contains(dir, "/"); dir = path.Dir(dir) {
		rel := localStoreRelative + "/" + dir
		entries, err := fs.ReadDir(root.FS(), rel)
		if err != nil && !fsErrorIsNotExist(err) {
			return err
		}
		if len(entries) > 0 {
			return nil
		}
		if err := root.Remove(rel); err != nil && !fsErrorIsNotExist(err) {
			return err
		}
	}
	return nil
}

// removePlain removes rel below root. A symlink among rel's parents is
// refused; a symlink at rel itself is removed as a link.
func removePlain(root *os.Root, rel string) error {
	present, err := plainParents(root, rel)
	if err != nil || !present {
		return err
	}
	return root.RemoveAll(rel)
}

// plainParents reports whether every parent folder of rel exists as a real
// directory below root. A missing one means rel cannot exist (false, no
// error); a symlink or a file in the way is an error.
func plainParents(root *os.Root, rel string) (bool, error) {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		info, err := root.Lstat(dir)
		if err != nil {
			if fsErrorIsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		if err := requirePlainDir(dir, info); err != nil {
			return false, err
		}
	}
	return true, nil
}

func requirePlainDir(rel string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", rel)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", rel)
	}
	return nil
}

// mkdirPlain creates rel (with parents) beneath root and refuses any symlink
// on the way, one that stays inside root included.
func mkdirPlain(root *os.Root, what, rel string) error {
	parts := strings.Split(rel, "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		if err := root.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("create %s: %w", what, err)
		}
		info, err := root.Lstat(dir)
		if err != nil {
			return fmt.Errorf("create %s: %w", what, err)
		}
		if err := requirePlainDir(dir, info); err != nil {
			return fmt.Errorf("create %s: %w", what, err)
		}
	}
	return nil
}
