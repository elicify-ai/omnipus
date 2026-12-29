// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

func listedLastInvoked(t *testing.T, api *restAPI) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))
	out := map[string]any{}
	for _, row := range rows {
		id, ok := row["id"].(string)
		require.True(t, ok)
		out[id] = row["last_invoked"]
	}
	return out
}

func skillsAPIWithAudit(t *testing.T, slugs []string, files map[string]string) *restAPI {
	t.Helper()
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	for _, slug := range slugs {
		seedSkill(t, filepath.Join(api.homePath, "skills"), slug, "name: "+slug+"\ndescription: Fixture skill.", "# "+slug)
	}
	dir := filepath.Join(t.TempDir(), "audit")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for name, content := range files {
		if content == "" { // a folder: every read of it fails
			require.NoError(t, os.Mkdir(filepath.Join(dir, name), 0o700))
			continue
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	lg, err := audit.NewLogger(audit.LoggerConfig{Dir: dir})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lg.Close()) })
	api.auditor = lg
	return api
}

func rotatedAuditName() string {
	return "audit-" + time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02") + ".jsonl"
}

func auditedLoad(at, slug string) string {
	return fmt.Sprintf(`{"timestamp":%q,"event":"skill.call","decision":"allow","details":{"mode":"load","outcome":"loaded","slug":%q}}`, at, slug) + "\n"
}

func TestListSkills_LastInvokedOfEverySkill(t *testing.T) {
	api := skillsAPIWithAudit(t, []string{"alpha", "beta", "gamma", "delta"}, map[string]string{
		rotatedAuditName(): auditedLoad("2026-03-01T08:00:00Z", "alpha") + auditedLoad("2026-03-01T09:00:00Z", "beta"),
		"audit.jsonl":      auditedLoad("2026-03-02T10:00:00Z", "alpha") + auditedLoad("2026-03-02T11:00:00Z", "gamma"),
	})
	require.Equal(t, map[string]any{
		"alpha": "2026-03-02T10:00:00Z",
		"beta":  "2026-03-01T09:00:00Z",
		"gamma": "2026-03-02T11:00:00Z",
		"delta": nil,
	}, listedLastInvoked(t, api))
}

// Every read of the unreadable rotated file is reported once in the log, so
// the number of reports is the number of times the request read the audit files.
func TestListSkills_ReadsTheAuditFilesOnceHoweverManySkills(t *testing.T) {
	for _, n := range []int{1, 12} {
		t.Run(fmt.Sprintf("%d skills", n), func(t *testing.T) {
			slugs := make([]string, n)
			want := map[string]any{}
			for i := range slugs {
				slugs[i] = fmt.Sprintf("skill-%02d", i)
				want[slugs[i]] = nil
			}
			want["skill-00"] = "2026-03-02T10:00:00Z"
			api := skillsAPIWithAudit(t, slugs, map[string]string{
				rotatedAuditName(): "",
				"audit.jsonl":      auditedLoad("2026-03-02T10:00:00Z", "skill-00"),
			})

			var logged bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
			got := listedLastInvoked(t, api)
			slog.SetDefault(previous)

			require.Equal(t, want, got, "the readable file still answers")
			require.Equal(t, 1, strings.Count(logged.String(), "could not scan a file"), logged.String())
		})
	}
}
