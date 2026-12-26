package gateway

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// SetConfigWriteBarrierForTest is the test-only config-writer barrier of
// #1096 ("No config.json writer can bring a removed sign-in back", FR-099
// seam). It plants into home's config.json the field the named writer
// rewrites ("searxng-repair": a tools.web.searxng section; "web-search-roles":
// tools.web without its roles marker), then runs that real writer the way a
// config reload does, holding it after it read config.json and before it
// writes on the channel hold returns; done is called once after the released
// write completed (saved or failed). stop is idempotent. No production path
// calls it.
func SetConfigWriteBarrierForTest(home, writer string, hold func() <-chan struct{}, done func()) (stop func()) {
	path := filepath.Join(home, "config.json")
	if err := plantConfigWriterField(path, writer); err != nil {
		slog.Error("config writer barrier: planting the field failed", "writer", writer, "error", err)
	}
	stopBarrier := config.SetConfigWriterBarrierForTest(writer, hold)
	go func() {
		defer func() {
			if done != nil {
				done()
			}
		}()
		switch writer {
		case config.WriterSearXNGRepair:
			if _, err := config.LoadConfig(path); err != nil {
				slog.Warn("config writer barrier: reload failed", "writer", writer, "error", err)
			}
		case config.WriterWebSearchRoles:
			cfg, err := config.LoadConfig(path)
			if err != nil {
				slog.Warn("config writer barrier: reload failed", "writer", writer, "error", err)
				return
			}
			config.MigrateWebSearchRoles(cfg, path, nil)
		}
	}()
	return stopBarrier
}

func plantConfigWriterField(path, writer string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var m map[string]any
	if err = json.Unmarshal(raw, &m); err != nil {
		return err
	}
	tools, _ := m["tools"].(map[string]any)
	if tools == nil {
		tools = map[string]any{}
		m["tools"] = tools
	}
	web, _ := tools["web"].(map[string]any)
	if web == nil {
		web = map[string]any{}
		tools["web"] = web
	}
	switch writer {
	case config.WriterSearXNGRepair:
		web["searxng"] = map[string]any{"enabled": true}
	case config.WriterWebSearchRoles:
		delete(web, "roles_migrated_at")
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(path, out, 0o600)
}
