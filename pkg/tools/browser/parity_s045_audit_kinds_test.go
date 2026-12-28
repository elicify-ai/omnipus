package browser

// parity_s045_audit_kinds_test.go — FR-045 / S-045.1, this author's rows
// (REST), the BROWSER-ONLY half. Oracle: FR-045 ("New kinds: browser_download
// (file, size, site, allowed or refused), … browser_recording, … Each action
// writes one entry as today, with host and never contents") and the S-045.1
// row ("the calls of S-002.1, S-023.1, S-024.3, S-026.1, S-051.1 … The new
// kinds with host and name; no password") — never the audit code's own
// behaviour.
//
// This file drives the two kinds whose calls this package can make:
//   - browser_download from S-002.1's call (click "Export", wait download);
//   - browser_recording from S-026.1's call (record start, action, stop).
//
// The rest of the row's calls belong to other authors' rows and are named for
// them, not driven here: browser_login_saved / browser_login_loaded /
// browser_login_cleared / browser_login_deleted and browser_password_filled
// ride S-023.1 and S-024.3 (the logins author's rows); task_login_approved
// and task_login_removed ride S-051.1. REPORT.md carries this split.
//
// RED today: the downloads machinery and the recording are new (FR-002,
// FR-026), so neither new kind can appear in the log yet.
//
// Planted mistake: the actions keep writing only the old browser_action kind,
// the entry misses the host or the name, or an entry carries the file's or
// the page's contents or a password.

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

// parityS045ReadRows closes nothing — the caller closed the logger — and
// decodes the audit log's JSON lines.
func parityS045ReadRows(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		require.NoError(t, err, "the audit log must be readable; err: %v", err)
	}
	var rows []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &row),
			"every audit line must decode; line: %s", line)
		rows = append(rows, row)
	}
	return rows
}

// parityS045FindRow returns the first audit row whose event is kind, failing
// with the kinds that were seen when there is none.
func parityS045FindRow(t *testing.T, rows []map[string]any, kind string) map[string]any {
	t.Helper()
	var seen []string
	for _, row := range rows {
		if e, _ := row["event"].(string); e == kind {
			return row
		}
		if e, _ := row["event"].(string); e != "" {
			seen = append(seen, e)
		}
	}
	require.FailNow(t, "the audit log must carry the new kind "+kind+" (FR-045)",
		"seen kinds: %v", seen)
	return nil
}

// parityS045NoPassword asserts no row carries a password-shaped key (FR-045:
// "no password").
func parityS045NoPassword(t *testing.T, rows []map[string]any) {
	t.Helper()
	for i, row := range rows {
		for _, m := range []map[string]any{row, mapOf(row["details"])} {
			for k := range m {
				require.NotContains(t, strings.ToLower(k), "password",
					"audit row %d carries a password key (FR-045: no password)", i)
			}
		}
	}
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func TestParity_S045_1_AuditKinds_DownloadRecording_HostAndName_NoContents(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)

	auditDir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, RetentionDays: 90})
	require.NoError(t, err)
	registry.SetAuditLogger(logger)

	// S-002.1's call: wait until the download reports completion before
	// closing the audit logger and checking its entry.
	parityNavigate(t, registry, pages.MainURL("/downloads"))
	click := parityExec(t, registry, "browser_click", map[string]any{"selector": "#export"})
	require.NotNil(t, click)
	require.False(t, click.IsError, "the export click must succeed; got: %s", click.ForLLM)
	download, _ := parityWaitDownloadEnd(t, registry, map[string]any{"state": "download"})
	require.False(t, download.IsError, "the audited download must finish successfully; got: %s", download.ForLLM)

	// S-026.1's call: recording started, one action, stopped.
	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.False(t, start.IsError, "record: start must succeed; got: %s", start.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/a"))
	halt := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.NotNil(t, halt)
	require.False(t, halt.IsError, "record: stop must succeed; got: %s", halt.ForLLM)

	require.NoError(t, logger.Close())
	rows := parityS045ReadRows(t, auditDir)
	require.NotEmpty(t, rows, "the actions must have written audit entries (FR-045)")

	// The host the rows must show is the one the addresses were opened with:
	// the pages' first site serves under the "localhost" name, and that is
	// exactly the spelling an entry has to carry (FR-045: with host) — the
	// row's own listener address is not the oracle (the entry said
	// "localhost" and the row demanded the listener's spelling).
	opened, err := url.Parse(pages.MainURL("/downloads"))
	require.NoError(t, err)
	host := opened.Hostname()

	// browser_download: with host and name (file), the allow decision, and
	// never the file's contents.
	dl := parityS045FindRow(t, rows, "browser_download")
	dlJSON, err := json.Marshal(dl)
	require.NoError(t, err)
	require.Contains(t, string(dlJSON), "report.csv",
		"the browser_download entry names the file (FR-045: file, size, site); got: %s", dlJSON)
	require.Contains(t, string(dlJSON), host,
		"the browser_download entry carries the host (FR-045: with host); got: %s", dlJSON)
	if data, readErr := os.ReadFile(filepath.Join(home, "downloads", "report.csv")); readErr == nil {
		require.NotEmpty(t, data)
		require.NotContains(t, string(dlJSON), string(data),
			"the browser_download entry never carries the file's contents (FR-045)")
	}

	// browser_recording: with host and name, and never the page's contents.
	rec := parityS045FindRow(t, rows, "browser_recording")
	recJSON, err := json.Marshal(rec)
	require.NoError(t, err)
	require.Contains(t, string(recJSON), host,
		"the browser_recording entry carries the host (FR-045: with host); got: %s", recJSON)
	require.Contains(t, string(recJSON), "recordings",
		"the browser_recording entry names the recording (FR-045: with name); got: %s", recJSON)
	require.NotContains(t, string(recJSON), "Page A",
		"the browser_recording entry never carries the page's contents (FR-045)")

	// No password anywhere in the log (FR-045).
	parityS045NoPassword(t, rows)
}
