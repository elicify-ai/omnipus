package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// scrubSearXNGConfig removes the unsupported search provider from an existing
// config.json during an ordinary load. Raw JSON objects retain every unrelated
// field, including fields this version of the typed config does not know.
// A failed write is returned to the loader so the operator sees a failed load
// instead of running with a silently unpersisted repair.
func scrubSearXNGConfig(cfg *Config, path string, onSelfHeal SelfHealWriteHook) error {
	var cleared []string
	touched := false
	res, err := updateConfigFile(path, func(m map[string]any) error {
		return applyRawEdit(m, func(data []byte) ([]byte, error) {
			out, c, err := scrubSearXNGBytes(cfg, data)
			cleared, touched = c, out != nil
			return out, err
		})
	})
	if err != nil {
		if loadRepairRefused("searxng_removal", path, err) {
			return nil
		}
		return fmt.Errorf("persist SearXNG removal in config.json: %w", err)
	}
	if !touched {
		return nil
	}
	if res.written && onSelfHeal != nil {
		onSelfHeal(res.Bytes)
	}
	message := "removed unsupported SearXNG search provider from config.json"
	if len(cleared) != 0 {
		message += "; cleared " + strings.Join(cleared, ", ") + " because SearXNG is no longer supported"
	}
	logger.WarnF(message, map[string]any{"path": path})
	return nil
}

// scrubSearXNGBytes is the SearXNG removal on one document; out is nil when
// the document holds no SearXNG setting.
func scrubSearXNGBytes(cfg *Config, data []byte) (out []byte, cleared []string, err error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, nil, fmt.Errorf("read config for SearXNG removal: %w", err)
	}
	var tools map[string]json.RawMessage
	if len(root["tools"]) == 0 || bytes.Equal(bytes.TrimSpace(root["tools"]), []byte("null")) {
		return nil, nil, nil
	}
	if err := json.Unmarshal(root["tools"], &tools); err != nil {
		return nil, nil, fmt.Errorf("read tools for SearXNG removal: %w", err)
	}
	if len(tools["web"]) == 0 || bytes.Equal(bytes.TrimSpace(tools["web"]), []byte("null")) {
		return nil, nil, nil
	}
	var web map[string]json.RawMessage
	if err := json.Unmarshal(tools["web"], &web); err != nil {
		return nil, nil, fmt.Errorf("read tools.web for SearXNG removal: %w", err)
	}

	_, hadSection := web["searxng"]
	delete(web, "searxng")
	defaultID, fallbackID := "", ""
	if raw, ok := web["default_provider"]; ok {
		if err := json.Unmarshal(raw, &defaultID); err != nil {
			return nil, nil, fmt.Errorf("read tools.web.default_provider for SearXNG removal: %w", err)
		}
	}
	if raw, ok := web["fallback_provider"]; ok {
		if err := json.Unmarshal(raw, &fallbackID); err != nil {
			return nil, nil, fmt.Errorf("read tools.web.fallback_provider for SearXNG removal: %w", err)
		}
	}

	converted := false
	if defaultID == "searxng" {
		// The saved file's state, not the defaults overlaid in cfg, decides
		// whether the ordinary post-injection roles pass must still run.
		var savedWeb map[string]any
		if err := json.Unmarshal(tools["web"], &savedWeb); err != nil {
			return nil, nil, fmt.Errorf("read saved web-search roles for SearXNG removal: %w", err)
		}
		converted = webRolesAlreadyDecided(savedWeb)
		web["default_provider"] = json.RawMessage(`""`)
		cfg.Tools.Web.DefaultProvider = ""
		cleared = append(cleared, "default_provider")
	}
	if fallbackID == "searxng" || (converted && defaultID == "searxng") {
		web["fallback_provider"] = json.RawMessage(`"none"`)
		cfg.Tools.Web.FallbackProvider = SearchProviderNone
		if fallbackID != SearchProviderNone {
			cleared = append(cleared, "fallback_provider")
		}
	}
	if !hadSection && len(cleared) == 0 {
		return nil, nil, nil
	}

	if tools["web"], err = json.Marshal(web); err != nil {
		return nil, nil, fmt.Errorf("encode tools.web without SearXNG: %w", err)
	}
	if root["tools"], err = json.Marshal(tools); err != nil {
		return nil, nil, fmt.Errorf("encode tools without SearXNG: %w", err)
	}
	written, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("encode config without SearXNG: %w", err)
	}
	return written, cleared, nil
}
