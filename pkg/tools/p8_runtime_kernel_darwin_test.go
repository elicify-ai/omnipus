//go:build p8native && darwin

package tools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func p8InstallKernel(t *testing.T, home string) {
	t.Helper()
	backend := sandbox.NewSeatbeltBackend()
	if !backend.Available() {
		t.Fatal("BLOCKED: Seatbelt unavailable — required by P8 T-RT-11/12")
	}
	require.NoError(t, backend.Apply(sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, home, nil, nil, nil, nil)))
}
