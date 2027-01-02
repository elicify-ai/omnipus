//go:build s1seams

package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	wholeLine  = `{"message":"first"}` + "\n"
	lineStart  = `{"message":"sec`
	lineFinish = `ond"}` + "\n"
)

func writeLogReadFixture(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log-read.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestImageGatewayLogReadWaitsForTheLastLine(t *testing.T) {
	path := writeLogReadFixture(t, wholeLine+lineStart)
	reads := 0
	// The rest of the line arrives after the first read has seen only its start.
	got, err := readWholeLogLines(func() ([]byte, error) {
		b, err := os.ReadFile(path)
		reads++
		if reads == 1 {
			f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			require.NoError(t, openErr)
			_, writeErr := f.WriteString(lineFinish)
			require.NoError(t, writeErr)
			require.NoError(t, f.Close())
		}
		return b, err
	}, 5*time.Second, time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, wholeLine+lineStart+lineFinish, got)
	require.Equal(t, 2, reads)
}

func TestImageGatewayLogReadFailsOnALineNeverFinished(t *testing.T) {
	path := writeLogReadFixture(t, wholeLine+lineStart)
	const limit = 30 * time.Millisecond
	reads := 0
	began := time.Now()
	got, err := readWholeLogLines(func() ([]byte, error) {
		reads++
		return os.ReadFile(path)
	}, limit, time.Millisecond)
	require.EqualError(t, err, `the last log line was still unfinished after 30ms: "{\"message\":\"sec"`)
	assert.Empty(t, got, "no shortened log is handed to the caller")
	assert.GreaterOrEqual(t, time.Since(began), limit)
	assert.Greater(t, reads, 1, "the file was read again before giving up")
}

func TestImageGatewayLogReadKeepsABrokenMiddleLineForTheParserToRefuse(t *testing.T) {
	content := wholeLine + lineStart + "\n" + wholeLine
	path := writeLogReadFixture(t, content)
	got, err := readWholeLogLines(func() ([]byte, error) { return os.ReadFile(path) }, time.Second, time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, content, got, "no line is dropped")
	entries, err := parseImageGatewayLog(got)
	require.Error(t, err)
	require.Nil(t, entries)
}

func TestImageGatewayLogReadReturnsAnEmptyFileAtOnce(t *testing.T) {
	path := writeLogReadFixture(t, "")
	reads := 0
	got, err := readWholeLogLines(func() ([]byte, error) {
		reads++
		return os.ReadFile(path)
	}, time.Second, time.Millisecond)
	require.NoError(t, err)
	require.Empty(t, got)
	require.Equal(t, 1, reads)
	_, err = parseImageGatewayLog(got)
	require.Error(t, err, "an empty log is still not a JSON line")
}
