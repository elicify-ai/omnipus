//go:build linux

package previewprocess

import "golang.org/x/sys/unix"

// Signal sends a signal only to the fixture process pinned by this handle.
func (p *Process) Signal(sig unix.Signal) error {
	return unix.PidfdSendSignal(p.fd, sig, nil, 0)
}
