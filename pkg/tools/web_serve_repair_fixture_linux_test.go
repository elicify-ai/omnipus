//go:build linux

package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

type repairPreviewStart struct {
	*previewStartupCall
	tool    *WebServeTool
	ctx     context.Context
	command string
}

func prepareRepairPreview(t *testing.T, reg *sandbox.DevServerRegistry, work, home, agentID, invocation, mode, gate, output string) *repairPreviewStart {
	t.Helper()
	p := &previewStartupCall{port: previewprocess.FreePort(t), done: make(chan struct{})}
	t.Cleanup(func() {
		if p.start.IsZero() {
			return
		}
		select {
		case <-p.done:
		case <-time.After(7 * time.Second):
			t.Error("preview tool call did not finish during cleanup")
		}
	})
	p.fixture = previewprocess.New(t, filepath.Join(work, invocation))
	cmd := p.fixture.Command(mode, "PORT", gate, output)
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	script := invocation + ".sh"
	cacheToolWrite(t, filepath.Join(work, script), "exec "+strings.Join(quoted, " ")+"\n")
	command := "sh " + script
	tool := NewWebServeTool(home, agentID, testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{p.port, p.port}, MaxConcurrent: 4, Tier3Commands: []string{command}}, nil, nil, 60, 86400)
	ctx, cancel := context.WithCancel(WithAgentID(cacheToolContext(work), agentID))
	p.cancel = cancel
	t.Cleanup(cancel)
	return &repairPreviewStart{previewStartupCall: p, tool: tool, ctx: ctx, command: command}
}

func (p *repairPreviewStart) launch() {
	p.fixture.TrackLauncher(p.done)
	p.start = time.Now()
	go func() {
		p.result = p.tool.Execute(p.ctx, map[string]any{"path": ".", "command": p.command, "port": float64(p.port)})
		p.elapsed = time.Since(p.start)
		close(p.done)
	}()
}
