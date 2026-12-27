package browser

// downloads_publish.go: gives a complete download its name in the working folder.
// folder is what the path check allowed. moveToDownloads checks the finished file
// again afterwards and takes it back when it is refused.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Variables so that a test can act as another disk.
var (
	linkFile   = os.Link
	renameFile = os.Rename
)

// publish gives a complete file the first free name in folder and returns that
// name. It appears there only when the whole file is there, also when the folder
// is on another disk. staged may still be there afterwards.
func publish(staged, folder, name string) (file string, err error) {
	from, give := staged, linkFile
	file = name
	for n := 1; ; {
		err := give(from, filepath.Join(folder, file))
		switch {
		case err == nil:
			return file, nil
		case errors.Is(err, fs.ErrExist):
			file = shortened(name, fmt.Sprintf(" (%d)", n))
			n++
		case from == staged: // another disk, or a file system without links
			if from, err = copyInto(folder, staged); err != nil {
				return "", err
			}
			defer removeCopy(from)
			give = nameCopy
		default:
			return "", err
		}
	}
}

// copyInto copies a file into folder under a hidden name, which it returns.
func copyInto(folder, from string) (hidden string, err error) {
	in, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(folder, ".omnipus-download-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return "", errors.Join(err, os.Remove(out.Name()))
	}
	return out.Name(), nil
}

// nameCopy names a complete file in the folder where it lies. The error is
// fs.ErrExist when the name is taken. Only without links an empty file holds the
// name for a moment, between two calls.
func nameCopy(from, to string) error {
	err := linkFile(from, to)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// A file system without links: take the name and put the file there at once.
	taken, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err = taken.Close(); err == nil {
		err = renameFile(from, to)
	}
	if err != nil {
		return errors.Join(err, os.Remove(to))
	}
	return nil
}

// removeCopy removes the hidden name, which is gone already after a rename.
func removeCopy(hidden string) {
	if err := os.Remove(hidden); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.WarnCF("browser", "The hidden copy of a download could not be removed",
			map[string]any{"error": err.Error()})
	}
}

// unpublish takes back a file that publish has just named.
func unpublish(folder, file string) error {
	return os.Remove(filepath.Join(folder, file))
}
