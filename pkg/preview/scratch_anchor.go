// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"errors"
	"os"
)

// removeScratch removes the call's folders in the order of spec §3.4 D2:
// empty work through its handle, close that handle, remove work through the
// call folder's handle (§3.4 D5), remove the record, close the call folder's
// handle and remove the call folder (Windows will not delete an open folder).
// Any failure before the record goes keeps the record, so startup recovery
// retries. RemoveAll removes a link itself, never what it points to.
func (c *call) removeScratch() error {
	err := errors.Join(c.clearScratch(), c.root.Close())
	if err == nil {
		err = c.callRoot.RemoveAll(workName)
	}
	if err == nil {
		err = c.callRoot.Remove(ownerFile)
	}
	if err = errors.Join(err, c.callRoot.Close()); err != nil {
		return err
	}
	return os.Remove(c.callDir)
}

func (c *call) clearScratch() error {
	top, err := c.root.Open(".")
	if err != nil {
		return err
	}
	names, err := top.Readdirnames(-1)
	if closeErr := top.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	var failed error
	for _, name := range names {
		failed = errors.Join(failed, c.root.RemoveAll(name))
	}
	return failed
}
