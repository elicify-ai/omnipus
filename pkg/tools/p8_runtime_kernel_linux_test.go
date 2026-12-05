//go:build p8native && linux

package tools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func p8InstallKernel(t *testing.T, home string) {
	t.Helper()
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		t.Fatal("BLOCKED: Landlock unavailable — required by P8 T-RT-11/12")
	}
	require.NoError(t, backend.Apply(sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, home, nil, nil, nil, nil)))
}
