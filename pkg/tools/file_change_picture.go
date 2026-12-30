package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/pathsafe"
	"github.com/elicify-ai/omnipus/pkg/task"
)

const pictureOutputLockLimit = 5 * time.Second
const pictureOutputLockRetry = 10 * time.Millisecond

// savePictureFile runs only after a paid answer. Stop and the accounting
// deadline don't discard that answer, but waiting on a busy stripe is bounded.
func (t *CreateImageTool) savePictureFile(ctx context.Context, folder *PathHandle, name string, data []byte) (string, error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureOutputLockLimit)
	defer cancel()
	return folder.writeNewWithLock(name, newFileContents(data), func(opened *os.Root, candidate string) (func(), error) {
		return t.lockPictureOutput(saveCtx, opened, folder.abs, candidate)
	})
}

func (t *CreateImageTool) lockPictureOutput(ctx context.Context, opened *os.Root, folderPath, candidate string) (func(), error) {
	realPath := filepath.Join(folderPath, candidate)
	unlock, err := waitForPictureStripe(ctx, realPath)
	if err != nil {
		return nil, err
	}
	keepLock := false
	defer func() {
		if !keepLock {
			unlock()
		}
	}()
	fileChangeLockAcquired(realPath)
	if cancelErr := ctx.Err(); cancelErr != nil {
		return nil, cancelErr
	}
	policy, err := ResolveTurnFSPolicy(ctx, t.deps.AgentHome, t.deps.Restrict)
	if err != nil {
		return nil, err
	}
	if checkErr := t.recheckPictureFolder(ctx, policy, opened, folderPath); checkErr != nil {
		return nil, checkErr
	}
	taken, err := newFileNames(opened)
	if err != nil {
		return nil, err
	}
	if _, ok := pathsafe.FindFold(taken, candidate); ok {
		return nil, fs.ErrExist
	}
	file, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpWrite, filepath.Join(createImageFolder, candidate), nil, fspolicy.PathGrantAccessWrite)
	if err != nil {
		return nil, err
	}
	if file.abs != realPath {
		err = errFileTargetChanged
	}
	if checkErr := errors.Join(err, file.checkNewFilesAllowed(), file.Close(), ctx.Err()); checkErr != nil {
		return nil, checkErr
	}
	keepLock = true
	return unlock, nil
}

func (t *CreateImageTool) recheckPictureFolder(ctx context.Context, policy fspolicy.FSPolicy, opened *os.Root, realPath string) error {
	folder, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpWrite, createImageFolder, nil, fspolicy.PathGrantAccessWrite)
	if err != nil {
		return err
	}
	if folder.abs != realPath {
		return errors.Join(errFileTargetChanged, folder.Close())
	}
	if allowErr := folder.checkNewFilesAllowed(); allowErr != nil {
		return errors.Join(allowErr, folder.Close())
	}
	current, err := folder.Stat()
	if closeErr := errors.Join(err, folder.Close()); closeErr != nil {
		return closeErr
	}
	prior, err := opened.Stat(".")
	if err == nil && !os.SameFile(prior, current) {
		err = errFileTargetChanged
	}
	return err
}

func waitForPictureStripe(ctx context.Context, realPath string) (func(), error) {
	stripe := task.TaskFileLock.Get(FilePathKey(realPath))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if stripe.TryLock() {
		return stripe.Unlock, nil
	}
	ticker := time.NewTicker(pictureOutputLockRetry)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			if stripe.TryLock() {
				return stripe.Unlock, nil
			}
		}
	}
}
