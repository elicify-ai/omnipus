// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
)

// DevServerChild owns one started dev-server program from the moment it has
// started: it notices the program's end, it is the only place that signals
// the program or its process group, and it collects the program.
//
// The order is what keeps a signal from reaching anything else. The end of
// the program is noticed without collecting it (awaitChildEnded), so the
// program's process number, and with it the number of its group, stays taken.
// While it is taken the group can be signalled. Collect gives the number
// back, and from then on this owner sends no signal at all.
//
// Where the end can't be noticed without collecting (not on this platform,
// or the wait was refused), the number is not held: the program is collected
// as soon as it ends, and until then only the program itself is signalled,
// through its handle, never its group by number.
type DevServerChild struct {
	cmd   *exec.Cmd
	pid   int
	group bool // the program leads its own process group

	ended chan struct{} // closed when the program has been seen to end
	done  chan struct{} // closed when the program has been collected

	mu        sync.Mutex // guards collected and unheld; held while a signal goes out
	collected bool
	unheld    bool // the number is not held until the collection (see above)
	collect   sync.Once

	state   *os.ProcessState // set before done is closed
	waitErr error            // set before done is closed

	// byItself is set by the DevServerRegistry, in the step that removes the
	// program's registration, when that happens because the program ended.
	byItself atomic.Bool

	// The startup caller may still need this outcome after its token has
	// fallen out of the registry's recent failures. It already holds this
	// child, so the outcome does not lengthen the registry's retention.
	stop atomic.Pointer[devServerStop]

	logIssue BackgroundLogIssue // fixed before StartDevServerChild returns
}

// errDevServerChildCollected: the program has been collected, so nothing is
// signalled any more.
var errDevServerChildCollected = errors.New("the program has already been collected")

// errDevServerChildNotHeld: the program's number is not held, so nothing is
// signalled by number.
var errDevServerChildNotHeld = errors.New("the program's process number is not held")

// ownDevServerChild takes over cmd, which has been started and which nobody
// waits for yet.
func ownDevServerChild(cmd *exec.Cmd) *DevServerChild {
	c := &DevServerChild{
		cmd:    cmd,
		pid:    cmd.Process.Pid,
		group:  childLeadsGroup(cmd),
		ended:  make(chan struct{}),
		done:   make(chan struct{}),
		unheld: !devServerChildHeld,
	}
	go c.watch()
	return c
}

// watch waits for the program's end.
func (c *DevServerChild) watch() {
	err := awaitChildEnded(c.pid)
	if err == nil {
		close(c.ended)
		return
	}
	// The end can't be seen while the number stays taken (not on this
	// platform, or the wait was refused): collect, which waits for the end.
	if !errors.Is(err, errors.ErrUnsupported) {
		slog.Warn("dev_servers: waiting for the program's end without collecting it failed; "+
			"it is collected as soon as it ends", "pid", c.pid, "error", err)
	}
	c.mu.Lock()
	c.unheld = true
	c.mu.Unlock()
	c.collectNow()
	close(c.ended)
}

// PID is the program's process number, for records. It says nothing about
// whether the program still runs.
func (c *DevServerChild) PID() int { return c.pid }

// LogIssue reports a known reason this start has no diagnostic reader.
func (c *DevServerChild) LogIssue() BackgroundLogIssue { return c.logIssue }

// Ended is closed when the program has been seen to end.
func (c *DevServerChild) Ended() <-chan struct{} { return c.ended }

// EndedByItself reports that the program ended while its dev server was still
// registered: nobody had stopped it. It is false when the registration was
// taken away first (its agent removed, the registry closed, a stop), whatever
// became of the program then.
func (c *DevServerChild) EndedByItself() bool { return c.byItself.Load() }

// Collected is closed when the program has been collected. State is valid
// from then on.
func (c *DevServerChild) Collected() <-chan struct{} { return c.done }

// Collect waits for the program's end and collects it. It returns when the
// program has been collected, whoever did it. Call it only when the stop of
// the program's group is over: nothing is signalled afterwards.
func (c *DevServerChild) Collect() {
	<-c.ended
	c.collectNow()
	<-c.done
}

func (c *DevServerChild) collectNow() {
	c.collect.Do(func() {
		c.mu.Lock()
		unheld := c.unheld
		// A held program has ended: from here on its number may be given
		// away, so no signal goes out by number any more.
		c.collected = !unheld
		c.mu.Unlock()
		// For a program that is not held this waits for its end.
		c.waitErr = c.cmd.Wait()
		c.state = c.cmd.ProcessState
		if unheld {
			c.mu.Lock()
			c.collected = true
			c.mu.Unlock()
		}
		close(c.done)
	})
}

// State returns how the program ended: its process state, and the error of
// collecting it when that is more than the program's own exit status. Both
// are zero until Collected is closed.
func (c *DevServerChild) State() (*os.ProcessState, error) {
	select {
	case <-c.done:
	default:
		return nil, nil //nolint:nilnil // The program has not been collected yet: no state to report, not an error.
	}
	var exit *exec.ExitError
	if c.waitErr == nil || errors.As(c.waitErr, &exit) {
		return c.state, nil
	}
	return c.state, c.waitErr
}

// whileHeld runs fn while the program's number is held and the program is not
// collected, so the process number fn uses is still the program's. After the
// collection it returns errDevServerChildCollected, and for a program whose
// number is not held errDevServerChildNotHeld; fn does not run then.
func (c *DevServerChild) whileHeld(fn func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.collected:
		return errDevServerChildCollected
	case c.unheld:
		return errDevServerChildNotHeld
	}
	return fn()
}

// signalAlone signals the program itself through its handle, which refuses
// once the program has been collected. It is the way for a program whose
// number is not held.
func (c *DevServerChild) signalAlone(sig os.Signal) error {
	err := c.cmd.Process.Signal(sig)
	if errors.Is(err, os.ErrProcessDone) {
		return errDevServerChildCollected
	}
	return err
}
