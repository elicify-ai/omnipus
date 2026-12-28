package browser

// downloads_publish.go: puts a complete download into downloads/ in the working
// folder. The folder is opened once, after the path check, and everything happens in
// that open folder, whatever its path leads to in the meantime.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Variables so that a test can act as another disk or as one without links.
var (
	linkStaged = linkInto
	linkFile   = (*os.Root).Link
	renameFile = renameToFreeName
)

// moveToDownloads moves a complete file into downloads/ of the owner's working
// folder, through the same path check as the agent's file tools. The file gets the
// first free name, never overwrites another one and appears only when the whole file
// is there, also when the folder is on another disk. Only on a disk without links an
// empty file may hold the name for a moment first (renameOverEmpty). After an error
// nothing of it is left in the folder. path is relative to the working folder, as
// read_file takes it.
func moveToDownloads(owner *downloadOwner, staged, name string) (path string, size int64, err error) {
	info, err := os.Stat(staged)
	if err != nil {
		return "", 0, fmt.Errorf("the browser did not leave the file where it was told to: %w", err)
	}
	policy, err := tools.ResolveTurnFSPolicy(owner.ctx, owner.scope.files.agentHome, owner.scope.files.restrict)
	if err != nil {
		return "", 0, err
	}
	resolve := func(path string) (*tools.PathHandle, error) {
		return tools.ResolvePath(owner.ctx, policy, audit.EventBrowserDownload, "", tools.FSOpWrite, path)
	}
	handle, err := resolve(downloadsFolder)
	if err != nil {
		return "", 0, err
	}
	defer handle.Close()
	if mkdirErr := handle.MkdirAll(0o755); mkdirErr != nil {
		return "", 0, mkdirErr
	}
	folder, err := handle.OpenFolder()
	if err != nil {
		return "", 0, err
	}
	defer folder.Close()
	file, err := nameStaged(folder, staged, name)
	if err != nil {
		return "", 0, err
	}
	path = downloadsFolder + "/" + file
	// First the name in the browser profile goes: the path check refuses a file
	// that has a second name elsewhere in the data folder.
	if err = removeStagedFile(staged); err == nil {
		var check *tools.PathHandle
		if check, err = resolve(path); err == nil {
			err = leadsTo(check, folder, file)
			_ = check.Close()
		}
	}
	if err != nil {
		return "", 0, errors.Join(err, folder.Remove(file))
	}
	return path, info.Size(), nil
}

// leadsTo makes sure that a checked path leads to file in the open folder.
func leadsTo(check *tools.PathHandle, folder *os.Root, file string) error {
	there, err := check.Stat()
	if err != nil {
		return err
	}
	ours, err := folder.Lstat(file)
	if err != nil {
		return err
	}
	if !os.SameFile(there, ours) {
		return fmt.Errorf("the folder was replaced while %s was saved: %w", quoted(file), fs.ErrInvalid)
	}
	return nil
}

// nameStaged gives a complete file the first free name in folder and returns that
// name. staged is still there afterwards.
func nameStaged(folder *os.Root, staged, name string) (file string, err error) {
	give := func(file string) error { return linkStaged(staged, folder, file) }
	hidden := ""
	file = name
	for n := 1; ; {
		err := give(file)
		switch {
		case err == nil:
			return file, nil
		case errors.Is(err, fs.ErrExist):
			file = shortened(name, fmt.Sprintf(" (%d)", n))
			n++
		case hidden == "": // another disk, or a file system without links
			if hidden, err = copyInto(folder, staged); err != nil {
				return "", err
			}
			defer removeCopy(folder, hidden)
			give = func(file string) error { return nameCopy(folder, hidden, file) }
		default:
			return "", err
		}
	}
}

// copyInto copies a file into folder under a hidden name, which it returns.
func copyInto(folder *os.Root, staged string) (hidden string, err error) {
	in, err := openStaged(staged)
	if err != nil {
		return "", err
	}
	defer in.Close()
	hidden = ".omnipus-download-" + rand.Text()
	out, err := folder.OpenFile(hidden, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return "", errors.Join(err, folder.Remove(hidden))
	}
	return hidden, nil
}

// nameCopy names a complete file in the folder where it lies. The error is
// fs.ErrExist when the name is taken.
func nameCopy(folder *os.Root, hidden, file string) error {
	err := linkFile(folder, hidden, file)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return renameFile(folder, hidden, file) // a file system without links
}

// removeCopy removes the hidden name, which is gone already after a rename.
func removeCopy(folder *os.Root, hidden string) {
	if err := folder.Remove(hidden); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.WarnCF("browser", "The hidden copy of a download could not be removed",
			map[string]any{"error": err.Error()})
	}
}

// renameToFreeName renames a file in folder and refuses with fs.ErrExist when the
// new name is taken. Where the system can't do both in one step, an empty file
// holds the name for a moment.
func renameToFreeName(folder *os.Root, from, to string) error {
	err := renameNew(folder, from, to)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return renameOverEmpty(folder, from, to)
}

// renameOverEmpty takes the name with an empty file and puts the other file there.
// Somebody else may write into the empty file in between: then the name counts as
// taken, and what they wrote stays.
func renameOverEmpty(folder *os.Root, from, to string) error {
	empty, err := folder.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ours, err := empty.Stat()
	if err = errors.Join(err, empty.Close()); err != nil {
		return errors.Join(err, folder.Remove(to))
	}
	now, err := folder.Lstat(to)
	if err != nil {
		return err
	}
	if now.Size() != 0 || !os.SameFile(ours, now) {
		return fmt.Errorf("%s was written to meanwhile: %w", quoted(to), fs.ErrExist)
	}
	if err = folder.Rename(from, to); err != nil {
		return errors.Join(err, folder.Remove(to))
	}
	return nil
}
