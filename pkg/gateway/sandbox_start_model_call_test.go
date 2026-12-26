//go:build linux

// Issue #2357 — helpers for the model-call test. The program's real model
// call is the OpenAI-compatible provider client; the test points it at a
// small local model server it controls. No expected value here comes from
// the implementation: the reply body is the documented plain-reply shape,
// and the assertions (success on the first attempt, one request per call,
// latency under the first retry-ladder step) come from the issue and the
// retry ladder in pkg/providers/retry_plan.go.
package gateway

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

// omni2357CountingListener wraps the local model server's listener and
// counts the connections it really accepts. A call that succeeds on its
// first attempt consumes exactly one accepted connection when every call
// gets its own client. The counts catch a repeat that reached the server —
// it shows up as a number, not as a stopwatch guess; a first attempt the
// kernel refuses never reaches the server and adds nothing here (the
// 2-second limit is what catches that case).
type omni2357CountingListener struct {
	net.Listener
	mu *sync.Mutex
	n  *int
}

func (l *omni2357CountingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		*l.n++
		l.mu.Unlock()
	}
	return c, err
}

// newOmni2357ModelProvider builds the program's real provider client against
// the local model server.
func newOmni2357ModelProvider(apiBase string) (*openai_compat.Provider, error) {
	return openai_compat.NewProvider("omni2357-test-key", apiBase, "")
}

// omni2357CallModel performs one real model call and returns its error. The
// onChunk callback is recorded nowhere — what the test judges is the call
// outcome, not the reply text.
func omni2357CallModel(p *openai_compat.Provider) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := p.ChatStream(ctx,
		[]openai_compat.Message{{Role: "user", Content: "2357"}},
		nil, "omni2357-test-model", nil,
		func(string) {}, nil)
	return err
}

// omni2357DialModelAddr opens one TCP connection to addr and closes it,
// with the connect syscall on the calling goroutine's own OS thread —
// net.Dialer dials on the caller, unlike an HTTP client, whose connection
// setup runs in its own goroutine on whatever thread the scheduler picks.
// The model-call test's fixed-order leg needs exactly that: the connect on
// the thread the start step ran on, which a plain model call through the
// HTTP client cannot reliably provide.
func omni2357DialModelAddr(ctx context.Context, addr string) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}
