// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func systemGitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func isFullHexHash(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

type restoreLimits struct {
	entries     int
	fileBytes   int64
	totalBytes  int64
	recordBytes int64
	depth       int
	duration    time.Duration
}

var restoreAtCommitLimits = restoreLimits{
	entries: 50000, fileBytes: 200 << 20, totalBytes: 1 << 30,
	recordBytes: 16 << 20, depth: 64, duration: 30 * time.Second,
}

var restoreRemoveAll = os.RemoveAll
var restoreNow = time.Now

const linkTargetLimit = 4096

// IsolatedCheckout holds the restored folder and its removal function.
type IsolatedCheckout struct {
	Dir     string
	Cleanup func() error
}

type commitRestore struct {
	start   time.Time
	storage *filesystem.Storage
	root    *os.Root
	entries int
	total   int64
}

// OpenIsolatedCheckoutAtCommit restores a commit into an absent or empty folder.
func OpenIsolatedCheckoutAtCommit(baseDir, targetDir, hash string) (*IsolatedCheckout, error) {
	start := restoreNow()
	if err := restoreCommitFiles(baseDir, targetDir, hash, start); err != nil {
		return nil, fmt.Errorf("restore commit %s into %q: %w", hash, targetDir, err)
	}
	return &IsolatedCheckout{
		Dir:     targetDir,
		Cleanup: func() error { return RemoveIsolatedCheckout(baseDir, targetDir) },
	}, nil
}

func restoreCommitFiles(baseDir, targetDir, hash string, start time.Time) (err error) {
	if !isFullHexHash(hash) {
		return errors.New("expected a 40-character hexadecimal commit hash")
	}
	history := filepath.Join(baseDir, ".git")
	info, err := os.Lstat(history)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("history %q is not a folder", history)
	}
	marker, err := os.Lstat(markerPath(baseDir))
	if err != nil {
		return err
	}
	if !marker.Mode().IsRegular() {
		return errors.New("history marker is not a regular file")
	}
	repo, err := git.PlainOpen(baseDir)
	if err != nil {
		return err
	}
	store, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return errors.New("expected filesystem history")
	}
	storage := filesystem.NewStorageWithOptions(store.Filesystem(), cache.NewObjectLRUDefault(),
		filesystem.Options{LargeObjectThreshold: 1 << 20})

	parent := filepath.Dir(targetDir)
	if _, parentErr := existingFolder(parent); parentErr != nil {
		return parentErr
	}
	exists, err := existingFolder(targetDir)
	if err != nil {
		return err
	}
	if exists {
		entries, readErr := os.ReadDir(targetDir)
		if readErr != nil {
			return readErr
		}
		if len(entries) != 0 {
			return errors.New("target folder is not empty")
		}
	}
	if mkdirErr := os.MkdirAll(parent, 0o700); mkdirErr != nil {
		return mkdirErr
	}
	partial := filepath.Join(parent, "."+filepath.Base(targetDir)+".partial")
	if removeErr := RemoveIsolatedCheckout(baseDir, partial); removeErr != nil {
		return removeErr
	}
	if mkdirErr := os.Mkdir(partial, 0o700); mkdirErr != nil {
		return mkdirErr
	}
	defer func() {
		if err != nil {
			if cleanupErr := restoreRemoveAll(partial); cleanupErr != nil {
				logger.WarnCF("gitevidence", "could not remove partial restore",
					map[string]any{"dir": partial, "error": cleanupErr.Error()})
				err = errors.Join(err, cleanupErr)
			}
		}
	}()

	root, err := os.OpenRoot(partial)
	if err != nil {
		return err
	}
	restore := commitRestore{start: start, storage: storage, root: root}
	if err := errors.Join(restore.restore(plumbing.NewHash(hash)), root.Close()); err != nil {
		return err
	}
	if exists {
		if err := os.Remove(targetDir); err != nil {
			return err
		}
	}
	return os.Rename(partial, targetDir)
}

func existingFolder(name string) (bool, error) {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%q is not a folder", name)
	}
	return true, nil
}

// RemoveIsolatedCheckout removes a checkout while preserving the history folder.
func RemoveIsolatedCheckout(baseDir, targetDir string) error {
	if baseDir != "" {
		base, err := filepath.Abs(baseDir)
		if err != nil {
			return err
		}
		target, err := filepath.Abs(targetDir)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(target, base)
		if err != nil {
			return err
		}
		if filepath.IsLocal(rel) {
			return fmt.Errorf("refusing to remove %q containing the history", targetDir)
		}
	}
	exists, err := existingFolder(filepath.Dir(targetDir))
	if err != nil || !exists {
		return err
	}
	return os.RemoveAll(targetDir)
}

func (r *commitRestore) checkTime() error {
	limit := restoreAtCommitLimits.duration
	if restoreNow().Sub(r.start) > limit {
		return fmt.Errorf("restore time limit of %s exceeded", limit)
	}
	return nil
}

func (r *commitRestore) readRecord(
	dst io.Writer, kind plumbing.ObjectType, hash plumbing.Hash, maxBytes int64, bound func(int64) error,
) (err error) {
	id := hash.String()
	file, err := r.storage.Filesystem().Open(path.Join("objects", id[:2], id[2:]))
	if errors.Is(err, os.ErrNotExist) {
		size, sizeErr := r.storage.EncodedObjectSize(hash)
		if sizeErr != nil {
			return sizeErr
		}
		if boundErr := bound(size); boundErr != nil {
			return boundErr
		}
		obj, objectErr := r.storage.EncodedObject(kind, hash)
		if objectErr != nil {
			return objectErr
		}
		reader, readerErr := obj.Reader()
		if readerErr != nil {
			return readerErr
		}
		return errors.Join(r.copyRecord(dst, reader, size, maxBytes, bound), reader.Close())
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	z, err := zlib.NewReader(file)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, z.Close()) }()
	reader := bufio.NewReader(z)
	header, err := reader.ReadSlice(0)
	if err != nil {
		return err
	}
	name, length, ok := strings.Cut(string(header[:len(header)-1]), " ")
	if !ok || name != kind.String() {
		return fmt.Errorf("expected %s record, found %q", kind, name)
	}
	size, err := strconv.ParseInt(length, 10, 64)
	if err != nil || size < 0 {
		return fmt.Errorf("invalid %s size %q", kind, length)
	}
	if boundErr := bound(size); boundErr != nil {
		return boundErr
	}
	return r.copyRecord(dst, reader, size, maxBytes, bound)
}

// CopyN can hide a read error returned with the last bytes of a full chunk.
type recordReader struct {
	io.Reader
	restore *commitRestore
	err     error
}

func (r *recordReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if timeErr := r.restore.checkTime(); timeErr != nil && (err == nil || errors.Is(err, io.EOF)) {
		err = timeErr
	}
	r.err = err
	return n, err
}

func (r *commitRestore) copyRecord(dst io.Writer, src io.Reader, size, maxBytes int64, bound func(int64) error) error {
	reader := &recordReader{Reader: io.LimitReader(src, maxBytes+1), restore: r}
	var read int64
	for {
		n, err := io.CopyN(dst, reader, 1<<20)
		read += n
		if limitErr := bound(read); limitErr != nil {
			return limitErr
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if errors.Is(reader.err, io.EOF) {
			break
		}
		if reader.err != nil {
			return reader.err
		}
	}
	if read != size {
		return fmt.Errorf("record size mismatch: read %d bytes, expected %d", read, size)
	}
	return nil
}

func (r *commitRestore) metadata(hash plumbing.Hash, decoded object.Object) ([]byte, error) {
	var data bytes.Buffer
	limit := restoreAtCommitLimits.recordBytes
	err := r.readRecord(&data, decoded.Type(), hash, limit, func(size int64) error {
		if size > limit {
			return fmt.Errorf("record limit of %d bytes exceeded", limit)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var record plumbing.MemoryObject
	record.SetType(decoded.Type())
	if _, err := record.Write(data.Bytes()); err != nil {
		return nil, err
	}
	if err := decoded.Decode(&record); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func (r *commitRestore) restore(hash plumbing.Hash) error {
	var commit object.Commit
	if _, err := r.metadata(hash, &commit); err != nil {
		return err
	}
	return r.walk(commit.TreeHash, ".", 0)
}

func (r *commitRestore) walk(hash plumbing.Hash, folder string, depth int) error {
	var tree object.Tree
	raw, err := r.metadata(hash, &tree)
	if err != nil {
		return fmt.Errorf("folder %q: %w", folder, err)
	}
	seen := make(map[string]bool)
	for _, entry := range tree.Entries {
		if timeErr := r.checkTime(); timeErr != nil {
			return timeErr
		}
		if !validRestoreName(entry.Name) {
			return fmt.Errorf("invalid entry name %q in folder %q", entry.Name, folder)
		}
		if seen[entry.Name] {
			return fmt.Errorf("duplicate entry %q in folder %q", entry.Name, folder)
		}
		seen[entry.Name] = true
		r.entries++
		if r.entries > restoreAtCommitLimits.entries {
			return fmt.Errorf("more than %d entries", restoreAtCommitLimits.entries)
		}

		// Tree.Decode normalizes unknown modes to submodules. Check the original mode.
		mode, rest, _ := bytes.Cut(raw, []byte(" "))
		raw = rest[len(entry.Name)+1+len(entry.Hash):]
		entry.Mode, err = filemode.New(string(mode))
		if err != nil {
			return err
		}
		name := path.Join(folder, entry.Name)
		switch entry.Mode {
		case filemode.Dir:
			if depth >= restoreAtCommitLimits.depth {
				return fmt.Errorf("folder depth limit of %d levels exceeded", restoreAtCommitLimits.depth)
			}
			if err := r.walk(entry.Hash, name, depth+1); err != nil {
				return err
			}
		case filemode.Submodule:
			continue
		case filemode.Regular, filemode.Executable, filemode.Symlink:
			if err := r.writeEntry(name, entry); err != nil {
				return fmt.Errorf("restore %q: %w", name, err)
			}
		default:
			return fmt.Errorf("unsupported mode %o for %q", entry.Mode, name)
		}
	}
	return nil
}

func (r *commitRestore) writeEntry(name string, entry object.TreeEntry) error {
	if err := r.root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	var dst io.Writer
	var target strings.Builder
	var file *os.File
	kind, limit := "file", restoreAtCommitLimits.fileBytes
	if entry.Mode == filemode.Symlink {
		kind, limit = "link", linkTargetLimit
		dst = &target
	} else {
		perm := os.FileMode(0o600)
		if entry.Mode == filemode.Executable {
			perm = 0o700
		}
		var err error
		file, err = r.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		dst = file
	}
	var size int64
	remaining := restoreAtCommitLimits.totalBytes - r.total
	err := r.readRecord(dst, plumbing.BlobObject, entry.Hash, min(limit, remaining), func(n int64) error {
		if n > limit {
			return fmt.Errorf("%s limit of %d bytes exceeded", kind, limit)
		}
		if n > remaining {
			return fmt.Errorf("total size limit of %d bytes exceeded", restoreAtCommitLimits.totalBytes)
		}
		size = n
		return nil
	})
	if err == nil {
		r.total += size
	}
	if file != nil {
		return errors.Join(err, file.Close())
	}
	if err != nil {
		return err
	}
	return r.root.Symlink(target.String(), name)
}

func validRestoreName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return false
	}
	if runtime.GOOS == "windows" && strings.ContainsAny(name, "\\:") {
		return false
	}
	for i := range len(name) {
		if name[i] < 0x20 || name[i] == 0x7f {
			return false
		}
	}

	// Restate go-git's IsDotGitName, IsNTFSDotGit and IsHFSDotGit for one path part.
	prefix, _, _ := strings.Cut(name, ":")
	prefix = strings.TrimRight(prefix, ". ")
	if strings.EqualFold(prefix, ".git") || strings.EqualFold(prefix, "git~1") {
		return false
	}
	hfs := strings.Map(func(c rune) rune {
		if c >= 0x200c && c <= 0x200f || c >= 0x202a && c <= 0x202e ||
			c >= 0x206a && c <= 0x206f || c == 0xfeff {
			return -1
		}
		return c
	}, name)
	return !strings.EqualFold(hfs, ".git")
}
