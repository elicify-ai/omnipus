//go:build darwin || linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// cpuLimitReportArg makes this test binary answer one preview request with the
// processor-time limit of its own process, as the kernel holds it.
const cpuLimitReportArg = "__cpu-limit-report"

func init() {
	if len(os.Args) == 2 && os.Args[1] == cpuLimitReportArg {
		os.Exit(cpuLimitReportMain())
	}
}

func cpuLimitReportMain() int {
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CPU, &limit); err != nil {
		return 81
	}
	_, n, err := protocol.ReadRequest(os.Stdin)
	if err != nil {
		return 82
	}
	if _, err = io.CopyN(io.Discard, os.Stdin, int64(n)); err != nil {
		return 83
	}
	meta := protocol.Meta{ProtocolVersion: protocol.Version, BuildID: "cpu-limit-report", PageCount: 1}
	return gatefixProtocolReply(meta, nil, fmt.Sprintf("soft=%d hard=%d", limit.Cur, limit.Max))
}

// AD-6 (#1125): the program the app starts really holds 70 s of processor
// time, soft and hard, on Linux and macOS. The start goes through
// protocolProgram.run and the real launcher; only the target program is this
// test binary. The launcher mode is served by the init in
// renderer_fake_test.go.
func TestPreviewCPULimit_StartedProgramHolds70Seconds(t *testing.T) {
	self, err := os.Executable()
	require.NoError(t, err)
	start, err := processStart(os.Getpid())
	require.NoError(t, err)
	c, err := newCall(t.TempDir(), os.Getpid(), start)
	require.NoError(t, err)
	defer c.finish()
	p := protocolProgram{
		self: self, target: self, args: []string{cpuLimitReportArg}, call: c, maxInput: protocol.MaxInputPDF,
		confine: confinement{readExec: []string{filepath.Dir(self)}, readWrite: []string{c.dir}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, _, err := p.run(ctx, protocol.Request{Op: protocol.OpText, FirstPage: 1, LastPage: 1}, previewTestPDF(), nil)
	require.NoError(t, err)
	require.Len(t, resp.Text, 1)
	require.Equal(t, "soft=70 hard=70", resp.Text[0].Text, "processor-time limit of the started program, in seconds")
}
