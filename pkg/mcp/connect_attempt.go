package mcp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// connectCutGrace is how long the requests of a failed connection attempt may
// still run after its context has ended.
const connectCutGrace = 2 * time.Second

// closeRequestLimit is how long the request that closes a session may take.
const closeRequestLimit = 2 * time.Second

// connectAttempt bounds the HTTP requests of one attempt to connect a remote
// server. When the caller's context ends, the MCP library still sends a cancel
// message and a closing request, both detached from that context. A server that
// accepts connections and never answers would keep them, and the caller, waiting
// without an end. The attempt cuts them off connectCutGrace after the context
// has ended.
//
// It is settled exactly once: by stand (connected, no limit from then on) or by
// end (cut off). A nil attempt has no limit.
type connectAttempt struct {
	cut     context.Context
	cancel  context.CancelFunc
	settle  sync.Once
	settled chan struct{}
	stands  bool // written inside settle
}

func newConnectAttempt(ctx context.Context) *connectAttempt {
	a := &connectAttempt{settled: make(chan struct{})}
	a.cut, a.cancel = context.WithCancel(context.WithoutCancel(ctx))
	go a.watch(ctx)
	return a
}

// watch ends the attempt connectCutGrace after ctx has ended, unless it is
// settled before.
func (a *connectAttempt) watch(ctx context.Context) {
	select {
	case <-a.settled:
		return
	case <-ctx.Done():
	}
	grace := time.NewTimer(connectCutGrace)
	defer grace.Stop()
	select {
	case <-a.settled:
	case <-grace.C:
		a.end()
	}
}

// stand lifts the limit for good. It reports false when the attempt has been
// cut off already.
func (a *connectAttempt) stand() bool {
	if a == nil {
		return true
	}
	a.settle.Do(func() {
		a.stands = true
		close(a.settled)
	})
	return a.stands
}

// end cuts off every request of the attempt, running or later. After stand it
// does nothing.
func (a *connectAttempt) end() {
	a.settle.Do(func() {
		close(a.settled)
		a.cancel()
	})
}

// connectAttemptTransport ends its requests, including the reading of their
// answers, when the attempt is cut off. The request that closes a session has a
// limit of its own, also once the connection stands.
type connectAttemptTransport struct {
	base      http.RoundTripper
	closeIdle func() // closes the unused connections of this server
	attempt   *connectAttempt
	server    string
}

func (t *connectAttemptTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	closing := req.Method == http.MethodDelete // the library's request to close a session
	defer func() {
		// Nothing follows, so no connection may stay open unused.
		if closing || t.attempt.cut.Err() != nil {
			t.closeIdle()
		}
	}()
	if err := t.attempt.cut.Err(); err != nil {
		// Too late for any request, also for the closing one: it would need more
		// time and open a new connection.
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return cutOff(req, err)
	}
	parent := req.Context()
	if closing {
		// The library waits for the answer without a limit and does not read its body.
		var done context.CancelFunc
		parent, done = context.WithTimeout(parent, closeRequestLimit)
		defer done()
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(t.attempt.cut, cancel)
	release := func() {
		stop()
		cancel()
	}
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		ended := ctx.Err() != nil && req.Context().Err() == nil // by a limit from here
		release()
		if !ended {
			return nil, err
		}
		if closing {
			logger.WarnCF("mcp", "MCP server did not answer the request to close its connection",
				map[string]any{"server": t.server})
		}
		return cutOff(req, err)
	}
	resp.Body = &connectAttemptBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}

// cutOff is what the library gets for a request that a limit has ended.
func cutOff(req *http.Request, err error) (*http.Response, error) {
	switch req.Method {
	case http.MethodDelete:
		// The connection is given up either way, so this is no failure.
		return ownAnswer(req, http.StatusNoContent), nil
	case http.MethodGet:
		// After an error the library would wait and ask for the event stream
		// again, several times. 405 means that there is none.
		return ownAnswer(req, http.StatusMethodNotAllowed), nil
	}
	return nil, err
}

// ownAnswer is an answer without a body that did not come from the server.
func ownAnswer(req *http.Request, status int) *http.Response {
	return &http.Response{
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		StatusCode: status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       http.NoBody,
		Request:    req,
	}
}

// connectAttemptBody releases the request's context once the answer is closed.
type connectAttemptBody struct {
	io.ReadCloser
	release func()
}

func (b *connectAttemptBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}
