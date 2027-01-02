package fspolicy

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRootEscapeMessage(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	defer root.Close()

	file, err := root.Open("..")
	if file != nil {
		defer file.Close()
	}
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	require.NotErrorIs(t, err, syscall.ELOOP)
	require.Equal(t, rootEscapeMessage, pathErr.Err.Error())
}
