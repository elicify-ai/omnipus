package tools

import (
	"context"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
)

// A picture has one private handoff from the provider body to either normal
// settlement or terminal cleanup. No folder or byte buffer is shared with
// another call. This lock only transfers ownership; it never covers I/O.
type preparedPicture struct {
	tool  *CreateImageTool
	ctx   context.Context
	store media.MediaStore

	mu      sync.Mutex
	answer  *requestedPicture
	closed  bool
	writing chan struct{}
}

// DeferPictureFinish snapshots the destination media store and selects the
// split body for a reply worker. The legacy registry wrapper remains inline.
func (p *PreparedToolExecution) DeferPictureFinish() {
	if tool, ok := p.tool.(*CreateImageTool); ok {
		p.picture = &preparedPicture{tool: tool, ctx: p.ctx, store: tool.chatStore(p.ctx)}
	}
}

func (p *preparedPicture) offer(answer *requestedPicture) {
	p.mu.Lock()
	if !p.closed {
		p.answer = answer
		p.mu.Unlock()
		return
	}
	// The handoff closed before this worker returned its paid answer.
	// Own the private save before another taker looks for a writer.
	p.writing = make(chan struct{})
	p.mu.Unlock()
	p.finish(answer, false)
}

// take closes provider admission to the handoff. If normal settlement already
// owns a save, done lets private ordered cleanup follow it, not overtake it.
func (p *preparedPicture) take() (*requestedPicture, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, p.writing
	}
	p.closed = true
	answer := p.answer
	p.answer = nil
	if answer != nil {
		p.writing = make(chan struct{})
	}
	return answer, nil
}

func (p *preparedPicture) finish(answer *requestedPicture, show bool) (result *ToolResult) {
	defer recoverToolExecution(p.tool.Name(), &result)
	defer close(p.writing)
	defer func() {
		if err := answer.folder.Close(); err != nil {
			logger.WarnCF(createImageLog, "the picture folder could not be closed",
				map[string]any{"call_id": ToolCallID(p.ctx), "error": err.Error()})
		}
	}()
	if !answer.limit.IsZero() {
		// Waiting for an earlier slot isn't decoding or accounting time.
		answer.limit = answer.limit.Add(time.Since(answer.receivedAt))
	}
	return p.tool.finish(p.ctx, p.store, answer, show)
}

// TakePictureCleanup transfers an already returned paid answer without
// waiting for the provider. Run the returned work outside the Stop deadline:
// it saves and counts the picture, but cannot publish it or write a tool end.
func (p *PreparedToolExecution) TakePictureCleanup() func() {
	if p.picture == nil {
		return nil
	}
	answer, priorWrite := p.picture.take()
	if answer != nil {
		return func() { p.picture.finish(answer, false) }
	}
	if priorWrite != nil {
		return func() { <-priorWrite }
	}
	return nil
}
