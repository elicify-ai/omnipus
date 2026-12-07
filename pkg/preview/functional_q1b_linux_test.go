//go:build linux

package preview

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func q1bCopyFile(t *testing.T, from, to string, mode os.FileMode) {
	t.Helper()
	in, err := os.Open(from)
	require.NoError(t, err)
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	require.NoError(t, err)
	_, copyErr := out.ReadFrom(in)
	closeErr := out.Close()
	require.NoError(t, copyErr)
	require.NoError(t, closeErr)
}
