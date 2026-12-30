package fspolicy

import (
	"cmp"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// BeforeOpenComponent is a test hook, nil in production.
var BeforeOpenComponent func(string)

// ErrRefused identifies a policy refusal. The concrete error gives its reason.
var ErrRefused = errors.New("file read refused")

type refusalError string

func (e refusalError) Error() string        { return string(e) }
func (e refusalError) Is(target error) bool { return target == ErrRefused }

const (
	ErrConfinedTooLarge refusalError = "file exceeds byte limit"
	ErrUnsafePath       refusalError = "link or path outside allowed folder"
	ErrInsideHome       refusalError = "path inside home directory"
)

// ReadConfinedFile returns an error matching ErrRefused for refused files.
// A non-nil home selects mount rules. Product folders use nil.
func ReadConfinedFile(root, name string, maxBytes int64, home *string) ([]byte, error) {
	return ReadConfinedFileWithWarning(root, name, maxBytes, home, "Text read declined")
}

// ReadConfinedFileWithWarning preserves a caller's existing diagnostic.
func ReadConfinedFileWithWarning(root, name string, maxBytes int64, home *string, message string) ([]byte, error) {
	data, err := readPrefix(root, name, maxBytes, home)
	if err == nil && int64(len(data)) > maxBytes {
		data = nil
		err = ErrConfinedTooLarge
	}
	return data, warnDecline(root, name, message, err)
}

// ReadConfinedPrefix returns up to maxBytes+1 for callers that report truncation.
func ReadConfinedPrefix(root, name string, maxBytes int64, home *string) ([]byte, error) {
	data, err := readPrefix(root, name, maxBytes, home)
	return data, warnDecline(root, name, "Text read declined", err)
}

func readPrefix(root, name string, maxBytes int64, home *string) ([]byte, error) {
	if maxBytes < 0 || maxBytes == math.MaxInt64 {
		return nil, errors.New("invalid byte limit")
	}
	f, err := openConfined(root, name, home, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, refusalError("not a regular file")
	}
	return io.ReadAll(io.LimitReader(f, maxBytes+1))
}

// ReadConfinedDir lists a shelf through the same confined handles as reads.
func ReadConfinedDir(root, name string, home *string) ([]os.DirEntry, error) {
	f, err := openConfined(root, name, home, true)
	if err != nil {
		return nil, warnDecline(root, name, "Directory read declined", err)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		return cmp.Compare(a.Name(), b.Name())
	})
	return entries, err
}

func warnDecline(root, name, message string, err error) error {
	var reason refusalError
	if !errors.As(err, &reason) {
		return err
	}
	logger.WarnCF("fspolicy", message, map[string]any{
		"path": filepath.Join(root, name), "reason": reason.Error(),
	})
	return reason
}

func openConfined(root, name string, home *string, directory bool) (*os.File, error) {
	if !filepath.IsLocal(name) || root == "" {
		return nil, ErrUnsafePath
	}
	if home != nil {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return nil, ErrUnsafePath
		}
		var info os.FileInfo
		var h string
		if *home != "" {
			h = homeFolder(*home)
			if h != "" {
				info, _ = os.Stat(h)
				if PathCoversFold(h, root) && PathCoversFold(root, h) {
					return nil, ErrInsideHome
				}
			}
		}
		f, err := openMount(root, name, h, info, directory)
		return checkedOpen(f, err)
	}
	resolved, err := resolvedFolder(root)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(resolved + string(os.PathSeparator) + ".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	return checkedOpen(f, err)
}

func mountContainsHome(root string, actual os.FileInfo, home string, info os.FileInfo) (bool, error) {
	if home == "" {
		return false, refusalError("cannot resolve home directory")
	}
	if os.SameFile(actual, info) {
		return false, ErrInsideHome
	}
	if PathCoversFold(root, home) {
		return true, nil
	}
	for ancestor := filepath.Dir(home); ; ancestor = filepath.Dir(ancestor) {
		entry, err := os.Stat(ancestor)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err == nil && os.SameFile(actual, entry) {
			return true, nil
		}
		if filepath.Dir(ancestor) == ancestor {
			return false, nil
		}
	}
}

// homeFolder names home by its physical path. A home that does not exist yet is
// its nearest existing parent, resolved, plus the missing rest. "" means unknown.
func homeFolder(home string) string {
	resolved, err := resolvedFolder(home)
	if err == nil {
		return resolved
	}
	if slices.Contains(strings.Split(filepath.ToSlash(home), "/"), "..") {
		return ""
	}
	path, absErr := filepath.Abs(home)
	if absErr != nil {
		return ""
	}
	rest := ""
	for err != nil {
		// Step up only past an absent entry: a dangling link, a loop or a denied
		// lookup leaves the answer unknown.
		if _, lerr := os.Lstat(path); !errors.Is(lerr, os.ErrNotExist) || path == filepath.Dir(path) {
			return ""
		}
		path, rest = filepath.Dir(path), filepath.Join(filepath.Base(path), rest)
		resolved, err = resolvedFolder(path)
	}
	return filepath.Join(resolved, rest)
}

func resolvedFolder(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// os.Root reports an escape as a PathError with an unexported cause.
const rootEscapeMessage = "path escapes from parent"

func checkedOpen(f *os.File, err error) (*os.File, error) {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) && pathErr.Err.Error() == rootEscapeMessage ||
		errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) {
		return nil, ErrUnsafePath
	}
	return f, err
}
