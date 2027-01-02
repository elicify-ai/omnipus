// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// AD-6 (docs/internal/specs/office-preview-spec.md) and the Chief Architect
// ruling of 2 January 2027 13:54Z (#1125): a preview program is started with
// 70 s of processor time on Linux and macOS and with 60 s on Windows. The
// numbers are literals on purpose: they must not follow the product constants.
// Each system row is checked only by a run on that system.
func TestPreviewCPULimit_ValuePerSystem(t *testing.T) {
	want, ok := map[string]uint64{"linux": 70, "darwin": 70, "windows": 60}[runtime.GOOS]
	require.True(t, ok, "no processor-time rule for %s", runtime.GOOS)
	require.Equal(t, want, programCPULimit(), "processor seconds a program is started with on %s", runtime.GOOS)
}
