package gateway

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func b8NoCanary(t *testing.T, sink string, body []byte) {
	t.Helper()
	for _, canary := range []string{"CANARY_MCP_LITERAL", "CANARY_MCP_HEADER"} {
		require.False(t, bytes.Contains(body, []byte(canary)), "DB8-6: no private value in %s", sink)
		leaked := append(append([]byte(nil), body...), []byte(canary)...)
		require.True(t, bytes.Contains(leaked, []byte(canary)), "instrument: the %s scanner catches an intentional leak", sink)
	}
}

// B8T-17 / DB8-6 / B8R-30. These are synthetic canaries, never real keys.
// Real signed-in routes, config writer, encrypted credential store, private
// images, package audit logger and native+slog file sink. No MCP connection
// or paid model call is made; global MCP activation stays off.
func TestB8Canary_RealGatewayAnswersAuditLogsAndPrivateImages(t *testing.T) {
	for _, place := range []string{"env", "headers"} {
		for _, finish := range []string{"undo", "recovery"} {
			t.Run(place+"_"+finish, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				oldLevel, oldSlog := logger.GetLevel(), slog.Default()
				restoreConsole := logger.DisableConsole()
				t.Cleanup(func() {
					logger.DisableFileLogging()
					slog.SetDefault(oldSlog)
					logger.SetLevel(oldLevel)
					restoreConsole()
				})
				logger.SetLevel(logger.DEBUG)
				logPath := filepath.Join(f.api.homePath, "b8-logs", "gateway.log")
				require.NoError(t, os.MkdirAll(filepath.Dir(logPath), 0o700))
				require.NoError(t, logger.EnableFileLogging(logPath))
				installSlogBridge()
				logger.InfoC("b8-instrument", "B8_NATIVE_READER_CONTROL")
				slog.Info("B8_SLOG_READER_CONTROL")
				require.NoError(t, f.api.packageAudit("import", "b8-first-person", "", map[string]string{"instrument": "B8_AUDIT_READER_CONTROL"}))
				checkSinks := func(phase string) {
					audit := []byte(readAudit(t, f.api.homePath))
					require.Contains(t, string(audit), "B8_AUDIT_READER_CONTROL", "real audit path is observable")
					b8NoCanary(t, "audit/"+phase, audit)
					logs := fileBytes(t, logPath)
					require.Contains(t, string(logs), "B8_NATIVE_READER_CONTROL")
					require.Contains(t, string(logs), "B8_SLOG_READER_CONTROL", "both real log entry paths reach this sink")
					b8NoCanary(t, "native+slog/"+phase, logs)
				}
				f.api.credStore = credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
				require.NoError(t, f.api.credStore.UnlockWithKey(bytes.Repeat([]byte{0x42}, 32)))
				t.Cleanup(f.api.credStore.Close)
				require.NoError(t, f.api.credStore.Set("b8-carried-ref", "synthetic referenced key"))
				old := config.MCPServerConfig{Enabled: true, Type: "stdio", Command: "old-b8-command", Env: map[string]string{"KEEP": "CANARY_MCP_LITERAL", "DROPPED": "CANARY_MCP_LITERAL_DROPPED"}, EnvRefs: map[string]string{"KEEP": "b8-carried-ref"}}
				rec := omnpkg.ConnectorRecord{Schema: 1, Name: "b8server", Type: "stdio", Command: "new-b8-command", EnvNames: []string{"KEEP"}, HeaderNames: []string{}}
				if place == "headers" {
					old = config.MCPServerConfig{Enabled: true, Type: "http", URL: "https://example.invalid/old", Headers: map[string]string{"KEEP": "CANARY_MCP_HEADER", "DROPPED": "CANARY_MCP_HEADER_DROPPED"}, HeaderRefs: map[string]string{"KEEP": "b8-carried-ref"}}
					rec = omnpkg.ConnectorRecord{Schema: 1, Name: "b8server", Type: "http", URL: "https://example.invalid/new", EnvNames: []string{}, HeaderNames: []string{"KEEP"}}
				}
				cfg := f.api.agentLoop.GetConfig()
				cfg.Tools.MCP.Enabled = false
				cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"b8server": old}
				require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "config.json"), b8JSON(t, cfg), 0o600))
				sid := omnpkg.ConnectorSourceID("b8server")
				path := "omnipus/connectors/" + sid + ".json"
				bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"}, b8BundleElement{Element: omnpkg.ManifestElement{Type: "connector", SourceID: sid, Name: "b8server"}, Files: map[string][]byte{path: b8JSON(t, rec)}})
				uploaded := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
				b8NoCanary(t, "raw upload preview", uploaded.Body)
				require.Equal(t, http.StatusCreated, uploaded.Code, "actual raw preview scanned before decoding")
				var preview gen.PackageImportPreview
				require.NoError(t, json.Unmarshal(uploaded.Body, &preview))
				require.NotEmpty(t, preview.StagingId)
				f.id = preview.StagingId
				checkSinks("preview")
				replanned := b8Replan(t, f, f.first, "replace", nil)
				b8NoCanary(t, "replan answer", replanned.Body)
				checkSinks("replan")
				p := b8Preview(t, replanned)
				applied := b8Apply(t, f, f.first, "replace", p.PlanDigest, nil)
				b8NoCanary(t, "apply answer", applied.Body)
				checkSinks("apply")
				require.Equal(t, http.StatusOK, applied.Code, "real Replace must execute before private-image claims")
				dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
				private := filepath.Join(dir, "private")
				found := false
				err := filepath.WalkDir(private, func(path string, d fs.DirEntry, walkErr error) error {
					if walkErr != nil {
						return walkErr
					}
					info, err := d.Info()
					if err != nil {
						return err
					}
					if d.IsDir() {
						require.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "private directory mode")
						return nil
					}
					require.True(t, info.Mode().IsRegular(), "private files are ordinary files")
					require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "private before-image mode")
					body, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					if bytes.Contains(body, []byte("CANARY_MCP_")) {
						found = true
					}
					return nil
				})
				require.NoError(t, err)
				require.True(t, found, "positive control: an actual opaque private before-image contains the literal")
				b8NoCanary(t, "journal", fileBytes(t, b2JournalPath(f.api.homePath, f.id)))
				var live config.Config
				require.NoError(t, json.Unmarshal(fileBytes(t, filepath.Join(f.api.homePath, "config.json")), &live))
				entry := live.Tools.MCP.Servers["b8server"]
				require.False(t, entry.Enabled)
				if place == "env" {
					require.Equal(t, map[string]string{"KEEP": "CANARY_MCP_LITERAL"}, entry.Env)
					require.Equal(t, map[string]string{"KEEP": "b8-carried-ref"}, entry.EnvRefs)
				} else {
					require.Equal(t, map[string]string{"KEEP": "CANARY_MCP_HEADER"}, entry.Headers)
					require.Equal(t, map[string]string{"KEEP": "b8-carried-ref"}, entry.HeaderRefs)
				}
				if finish == "undo" {
					answer := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
					b8NoCanary(t, "undo answer", answer.Body)
					checkSinks("undo")
					require.Equal(t, http.StatusOK, answer.Code)
				} else {
					j, err := omnpkg.ReadJournal(dir)
					require.NoError(t, err)
					j.State, j.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
					require.NoError(t, omnpkg.WriteJournal(dir, j), "durable reverse-intent crash input")
					require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
					checkSinks("recovery")
				}
			})
		}
	}
}
