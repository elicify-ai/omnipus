package utils

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

const maxZipEntryBytes int64 = 5 * 1024 * 1024

// ZipExtractionLimits bounds the resources consumed while extracting an archive.
type ZipExtractionLimits struct {
	MaxEntries       int
	MaxExpandedBytes int64
	// OwnerExecDir, when set, names one top-level folder of the archive
	// (for example "scripts"): a regular file under it whose entry carries
	// the owner exec bit keeps that one bit after extraction. No other bit
	// is copied and no other file gains an exec bit.
	OwnerExecDir string
}

// ErrZipRejected marks an extraction failure caused by the archive itself (a
// broken limit, an unsafe or impossible entry, corrupt data), as opposed to a
// storage fault on this machine. Such an error names the rule and the entry,
// never entry content or a server path.
var ErrZipRejected = errors.New("ZIP rejected")

// zipRejectedError is an ErrZipRejected that keeps the text of err.
type zipRejectedError struct{ err error }

func (e *zipRejectedError) Error() string        { return e.err.Error() }
func (e *zipRejectedError) Unwrap() error        { return e.err }
func (e *zipRejectedError) Is(target error) bool { return target == ErrZipRejected }

func rejectZip(format string, args ...any) error {
	return &zipRejectedError{err: fmt.Errorf(format, args...)}
}

// isCorruptZip reports whether err comes from the archive's own bytes; any
// other read or write error is a storage fault.
func isCorruptZip(err error) bool {
	var corrupt flate.CorruptInputError
	return errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, zip.ErrChecksum) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &corrupt)
}

// entryPathError classifies a failure to create an entry's file or folder. A
// name that no disk could hold, or that needs another entry to be both a file
// and a folder, is the archive's fault; anything else stays a storage fault.
func entryPathError(name string, err error) error {
	for _, errno := range []error{syscall.ENOTDIR, syscall.EISDIR, syscall.ENAMETOOLONG, syscall.EINVAL} {
		if errors.Is(err, errno) {
			return rejectZip("zip entry %q has a path that cannot be created", entryLabel(name))
		}
	}
	return fmt.Errorf("failed to create zip entry %q: %w", entryLabel(name), err)
}

// maxEntryLabelBytes bounds an entry name in an error text: a ZIP allows names
// of 64 KiB, and the text reaches the caller, the log and the audit log.
const maxEntryLabelBytes = 200

func entryLabel(name string) string {
	if len(name) <= maxEntryLabelBytes {
		return name
	}
	return strings.ToValidUTF8(name[:maxEntryLabelBytes], "") + "..."
}

// ExtractZipFile extracts a ZIP archive from disk to targetDir.
// It reads entries one at a time from disk, keeping memory usage minimal.
//
// Security: rejects path traversal attempts and symlinks.
func ExtractZipFile(zipPath string, targetDir string) error {
	return ExtractZipFileWithLimits(zipPath, targetDir, ZipExtractionLimits{
		MaxEntries:       10_000,
		MaxExpandedBytes: 250 * 1024 * 1024,
	})
}

// ExtractZipFileWithLimits extracts an archive while bounding both entry count
// and cumulative uncompressed bytes. Each individual file retains the existing
// 5 MiB ceiling.
func ExtractZipFileWithLimits(zipPath string, targetDir string, limits ZipExtractionLimits) error {
	if limits.MaxEntries <= 0 || limits.MaxExpandedBytes <= 0 {
		return errors.New("invalid ZIP extraction limits")
	}
	reader, err := zip.OpenReader(zipPath)
	// With GODEBUG=zipinsecurepath=0 an unsafe entry name comes back as
	// ErrInsecurePath plus a usable reader: ignore only that error, so the path
	// check below decides on the entry, by name, the same way in both modes.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		if isCorruptZip(err) {
			return rejectZip("invalid ZIP: %w", err)
		}
		return fmt.Errorf("failed to open ZIP: %w", err)
	}
	defer reader.Close()
	if len(reader.File) > limits.MaxEntries {
		return rejectZip("ZIP has too many entries: %d exceeds %d", len(reader.File), limits.MaxEntries)
	}
	var declaredTotal uint64
	for _, f := range reader.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > uint64(maxZipEntryBytes) {
			return rejectZip("zip entry %q is too large (%d bytes)", entryLabel(f.Name), f.UncompressedSize64)
		}
		if f.UncompressedSize64 > uint64(limits.MaxExpandedBytes)-declaredTotal {
			return rejectZip("ZIP expanded size exceeds %d bytes", limits.MaxExpandedBytes)
		}
		declaredTotal += f.UncompressedSize64
	}

	logger.DebugCF("zip", "Extracting ZIP", map[string]any{
		"zip_path":   zipPath,
		"target_dir": targetDir,
		"entries":    len(reader.File),
	})

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("failed to create target dir: %w", err)
	}

	var expandedBytes int64
	for _, f := range reader.File {
		// Path traversal protection.
		cleanName := filepath.Clean(f.Name)
		if strings.HasPrefix(cleanName, "..") || filepath.IsAbs(cleanName) {
			return rejectZip("zip entry has unsafe path: %q", entryLabel(f.Name))
		}

		destPath := filepath.Join(targetDir, cleanName)

		// Double-check the resolved path is within target directory (defense-in-depth).
		targetDirClean := filepath.Clean(targetDir)
		if !strings.HasPrefix(filepath.Clean(destPath), targetDirClean+string(filepath.Separator)) &&
			filepath.Clean(destPath) != targetDirClean {
			return rejectZip("zip entry escapes target dir: %q", entryLabel(f.Name))
		}

		mode := f.FileInfo().Mode()

		// Reject any symlink.
		if mode&os.ModeSymlink != 0 {
			return rejectZip("zip contains symlink %q; symlinks are not allowed", entryLabel(f.Name))
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(destPath, 0o755); err != nil {
				return entryPathError(f.Name, err)
			}
			continue
		}

		// Ensure parent directory exists.
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return entryPathError(f.Name, err)
		}

		written, err := extractSingleFile(f, destPath, limits.MaxExpandedBytes-expandedBytes)
		if err != nil {
			return err
		}
		expandedBytes += written
		if keepsOwnerExec(cleanName, mode, limits.OwnerExecDir) {
			info, statErr := os.Stat(destPath)
			if statErr != nil {
				return fmt.Errorf("failed to read mode of %q: %w", f.Name, statErr)
			}
			if err := os.Chmod(destPath, info.Mode().Perm()|0o100); err != nil {
				return fmt.Errorf("failed to keep the exec bit of %q: %w", f.Name, err)
			}
		}
	}

	return nil
}

// keepsOwnerExec reports whether the extracted regular file cleanName keeps
// its entry's owner exec bit: only under the OwnerExecDir folder.
func keepsOwnerExec(cleanName string, mode os.FileMode, dir string) bool {
	if dir == "" || mode&0o100 == 0 || !mode.IsRegular() {
		return false
	}
	return strings.HasPrefix(filepath.ToSlash(cleanName), dir+"/")
}

// extractSingleFile extracts one zip.File entry to destPath, with a size check.
func extractSingleFile(f *zip.File, destPath string, remainingExpandedBytes int64) (int64, error) {
	// Check the uncompressed size from the header, if available.
	if f.UncompressedSize64 > uint64(maxZipEntryBytes) {
		return 0, rejectZip("zip entry %q is too large (%d bytes)", entryLabel(f.Name), f.UncompressedSize64)
	}

	rc, err := f.Open()
	if err != nil {
		if isCorruptZip(err) {
			return 0, rejectZip("failed to read zip entry %q: %w", entryLabel(f.Name), err)
		}
		return 0, fmt.Errorf("failed to open zip entry %q: %w", f.Name, err)
	}
	defer rc.Close()

	outFile, err := os.Create(destPath)
	if err != nil {
		return 0, entryPathError(f.Name, err)
	}
	// We don't return the close error via return, since it's not a named error return.
	// Instead, we log to stderr and remove the partially written file as defensive cleanup.
	defer func() {
		if cerr := outFile.Close(); cerr != nil {
			_ = os.Remove(destPath)
			logger.ErrorCF("zip", "Failed to close file", map[string]any{
				"dest_path": destPath,
				"error":     cerr.Error(),
			})
		}
	}()

	// Streamed size check: prevent overruns and malicious/corrupt headers.
	written, err := copyZipEntry(outFile, rc, f.Name, remainingExpandedBytes)
	if err != nil {
		_ = os.Remove(destPath)
		return 0, err
	}

	return written, nil
}

func copyZipEntry(dst io.Writer, src io.Reader, name string, remainingExpandedBytes int64) (int64, error) {
	readLimit := min(maxZipEntryBytes, remainingExpandedBytes) + 1
	written, err := io.CopyN(dst, src, readLimit)
	if err != nil && !errors.Is(err, io.EOF) {
		if isCorruptZip(err) {
			return 0, rejectZip("failed to extract %q: %w", entryLabel(name), err)
		}
		return 0, fmt.Errorf("failed to extract %q: %w", name, err)
	}
	if written > remainingExpandedBytes {
		return 0, rejectZip("ZIP expanded size exceeds configured limit")
	}
	if written > maxZipEntryBytes {
		return 0, rejectZip("zip entry %q exceeds max size (%d bytes)", entryLabel(name), written)
	}
	return written, nil
}
