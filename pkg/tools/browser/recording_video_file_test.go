package browser

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The file of a video grows in the recording's own folder, and one without a
// picture goes again.
func TestRecordingVideo_FileGrowsAndIsRemoved(t *testing.T) {
	_, scope, ctx, h := recordingAuditFixture(t)
	rec, refusal := startRecording(ctx, scope, h.log, false)
	require.Nil(t, refusal)
	place := filepath.Join(rec.place, recordingVideoFile)

	file, err := rec.createFile(recordingVideoFile)
	require.NoError(t, err)
	for _, piece := range []string{"first ", "second"} {
		_, err = file.WriteString(piece)
		require.NoError(t, err)
	}
	require.NoError(t, file.Close())
	require.Equal(t, "first second", string(parityReadFile(t, place)))

	require.NoError(t, rec.remove(rec.folder+"/"+recordingVideoFile))
	require.NoFileExists(t, place)
	require.DirExists(t, rec.place)
	require.False(t, stopRecording(ctx, scope).IsError)
}
