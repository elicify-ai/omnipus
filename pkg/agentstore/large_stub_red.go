package agentstore

import "errors"

// RED stub (temporary).
func (s *Store) CaptureForExport(id string, read func(recordPath string) error) error {
	return errors.New("not implemented (RED stub)")
}
