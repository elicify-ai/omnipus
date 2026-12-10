package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// HTTPStatusError is a download the server answered with a non-2xx status.
// Body holds at most the first 512 bytes of the answer. Its text is the
// download helpers' historical "HTTP <status>: <body>" form, so callers that
// only print the error see no change; callers that must tell "the server
// answered with an error" from a local failure use errors.As.
type HTTPStatusError struct {
	StatusCode int
	Body       string
}

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body) }

// ErrDownloadTooLarge marks a download whose body exceeded the caller's
// maxBytes limit.
var ErrDownloadTooLarge = errors.New("download too large")

// DownloadToFileWithRetry streams an HTTP response body to a temporary file
// in small chunks (~32KB), keeping peak memory usage constant regardless of
// file size. It behaves exactly like a single-attempt download, except the
// request is issued via DoRequestWithRetry — transient failures (HTTP 429
// and 5xx) are retried with backoff before the response is streamed to disk.
//
// Use this for downloads from registries/services expected to rate-limit or
// occasionally 5xx (e.g. skill-registry ZIP downloads).
func DownloadToFileWithRetry(
	ctx context.Context,
	client *http.Client,
	req *http.Request,
	maxBytes int64,
) (string, error) {
	req = req.WithContext(ctx)

	logger.DebugCF("download", "Starting download (with retry)", map[string]any{
		"url":       req.URL.String(),
		"max_bytes": maxBytes,
	})

	resp, err := DoRequestWithRetry(client, req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}

	return streamResponseToTempFile(resp, maxBytes)
}

// streamResponseToTempFile validates the response status and streams its
// body to a new temp file in small chunks, enforcing maxBytes (0 = no
// limit). It always closes resp.Body. On any error the temp file is cleaned
// up automatically.
func streamResponseToTempFile(resp *http.Response, maxBytes int64) (string, error) {
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Read a small amount for the error message.
		errBody := make([]byte, 512)
		n, _ := io.ReadFull(resp.Body, errBody)
		return "", &HTTPStatusError{StatusCode: resp.StatusCode, Body: string(errBody[:n])}
	}

	// Create temp file.
	tmpFile, err := os.CreateTemp("", "omnipus-dl-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	logger.DebugCF("download", "Streaming to temp file", map[string]any{
		"path": tmpPath,
	})

	// Cleanup helper — removes the temp file on any error.
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}

	// Optionally limit the download size.
	var src io.Reader = resp.Body
	if maxBytes > 0 {
		src = io.LimitReader(resp.Body, maxBytes+1) // +1 to detect overflow
	}

	written, err := io.Copy(tmpFile, src)
	if err != nil {
		cleanup()
		return "", fmt.Errorf("download write failed: %w", err)
	}

	if maxBytes > 0 && written > maxBytes {
		cleanup()
		return "", fmt.Errorf("%w: %d bytes (max %d)", ErrDownloadTooLarge, written, maxBytes)
	}

	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}

	logger.DebugCF("download", "Download complete", map[string]any{
		"path":          tmpPath,
		"bytes_written": written,
	})

	return tmpPath, nil
}
