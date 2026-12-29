package tools

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// An approval that could not be read is not a missing one.
func TestLoginUseForRun_CouldNotBeRead(t *testing.T) {
	store := task.New(filepath.Join(t.TempDir(), "tasks"))
	ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "session"), true)

	noSession := func(string) (string, error) { return "", errors.New("the disk does not answer") }
	require.Equal(t, LoginNotChecked, LoginUseForRun(ctx, store, noSession, "shop.v1"))

	broken := func(string) (string, error) { return "../no-task", nil }
	require.Equal(t, LoginNotChecked, LoginUseForRun(ctx, store, broken, "shop.v1"))

	noTask := func(string) (string, error) { return "", nil }
	require.Equal(t, LoginNotApproved, LoginUseForRun(ctx, store, noTask, "shop.v1"))
}
